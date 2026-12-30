package broadcast

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"

	"p2pcalls/server/internal/netpolicy"
)

type MediaSource struct {
	Room        string
	Participant string
	Role        string
}

type MediaFeed struct {
	Participant string `json:"participant"`
	Role        string `json:"role"`
	Session     string `json:"session"`
}

type MediaAccess func(room, participant string) (present bool, username string)
type MediaPermission func(source MediaSource) bool

type ConferenceMedia struct {
	mu         sync.Mutex
	sources    map[MediaSource]*publisher
	watchers   map[string]mediaViewer
	access     MediaAccess
	permitted  MediaPermission
	config     Config
	publicOnly bool
}

type mediaViewer struct {
	viewer
	source      MediaSource
	participant string
	publisher   *publisher
}

func NewConferenceMedia(access MediaAccess, permitted MediaPermission, config Config, publicOnly bool) *ConferenceMedia {
	s := &ConferenceMedia{
		sources: make(map[MediaSource]*publisher), watchers: make(map[string]mediaViewer),
		access: access, permitted: permitted, config: config, publicOnly: publicOnly,
	}
	go s.sweep()
	return s
}

func mediaKind(role string) webrtc.RTPCodecType {
	switch role {
	case "audio":
		return webrtc.RTPCodecTypeAudio
	case "camera", "screen":
		return webrtc.RTPCodecTypeVideo
	}
	return 0
}

// Only the media section assigned to the requested source can negotiate.
func validMediaOffer(offer string, kind webrtc.RTPCodecType, direction string) bool {
	if kind == 0 {
		return false
	}
	mediaLines, directions := 0, 0
	for line := range strings.SplitSeq(offer, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "m=") {
			mediaLines++
			if !strings.HasPrefix(line, "m="+kind.String()+" ") {
				return false
			}
		}
		switch line {
		case "a=sendonly", "a=recvonly", "a=sendrecv", "a=inactive":
			if line != "a="+direction || mediaLines != 1 {
				return false
			}
			directions++
		}
	}
	return mediaLines == 1 && directions == 1
}

func newMediaPeer(config Config, publicOnly bool) (*webrtc.PeerConnection, error) {
	servers, err := config()
	if err != nil {
		return nil, err
	}
	configuration := webrtc.Configuration{ICEServers: servers, BundlePolicy: webrtc.BundlePolicyMaxBundle}
	if !publicOnly {
		return webrtc.NewPeerConnection(configuration)
	}
	var settings webrtc.SettingEngine
	settings.SetRemoteIPFilter(netpolicy.PublicIP)
	if len(servers) > 0 {
		configuration.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	} else {
		settings.SetIPFilter(netpolicy.PublicIP)
	}
	return webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(configuration)
}

func (s *ConferenceMedia) Publish(ctx context.Context, source MediaSource, offer string) (string, string, error) {
	kind := mediaKind(source.Role)
	if !validMediaOffer(offer, kind, "sendonly") || !s.permitted(source) {
		return "", "", ErrUnavailable
	}
	id, err := randomToken(16)
	if err != nil {
		return "", "", err
	}
	peer, err := newMediaPeer(s.config, s.publicOnly)
	if err != nil {
		return "", "", err
	}
	p := &publisher{id: id, peer: peer, tracks: make(map[webrtc.RTPCodecType]*webrtc.TrackLocalStaticRTP), created: time.Now()}
	s.mu.Lock()
	if !s.permitted(source) || s.sources[source] != nil {
		s.mu.Unlock()
		_ = peer.Close()
		return "", "", ErrBusy
	}
	s.sources[source] = p
	s.mu.Unlock()

	peer.OnTrack(func(input *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if input.Kind() != kind || !s.permitted(source) {
			s.Stop(source, id)
			return
		}
		output, err := webrtc.NewTrackLocalStaticRTP(input.Codec().RTPCodecCapability, source.Role, source.Participant)
		if err != nil {
			s.Stop(source, id)
			return
		}
		s.mu.Lock()
		if s.sources[source] != p || p.tracks[kind] != nil {
			s.mu.Unlock()
			return
		}
		p.tracks[kind] = output
		if kind == webrtc.RTPCodecTypeVideo {
			p.videoSSRC = uint32(input.SSRC())
		}
		s.mu.Unlock()

		for {
			packet, _, err := input.ReadRTP()
			if err != nil {
				break
			}
			_ = output.WriteRTP(packet)
		}
		s.Stop(source, id)
	})
	peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			s.Stop(source, id)
		}
	})
	answer, err := answerOffer(ctx, peer, offer, nil, 4*time.Second)
	if err != nil {
		s.Stop(source, id)
		return "", "", err
	}
	return id, answer, nil
}

func (s *ConferenceMedia) Status(room string) []MediaFeed {
	feeds := make([]MediaFeed, 0)
	s.mu.Lock()
	defer s.mu.Unlock()
	for source, p := range s.sources {
		if source.Room == room && len(p.tracks) != 0 && s.permitted(source) {
			feeds = append(feeds, MediaFeed{Participant: source.Participant, Role: source.Role, Session: p.id})
		}
	}
	return feeds
}

func (s *ConferenceMedia) Watch(ctx context.Context, source MediaSource, session, participant, offer string) (string, string, error) {
	kind := mediaKind(source.Role)
	present, sessionKey := s.access(source.Room, participant)
	if !present || (participant == source.Participant && source.Role != "screen") || !validMediaOffer(offer, kind, "recvonly") {
		return "", "", ErrUnavailable
	}
	id, err := randomToken(16)
	if err != nil {
		return "", "", err
	}
	peer, err := newMediaPeer(s.config, s.publicOnly)
	if err != nil {
		return "", "", err
	}
	s.mu.Lock()
	p := s.sources[source]
	if p == nil || p.id != session || p.tracks[kind] == nil || !s.permitted(source) {
		s.mu.Unlock()
		_ = peer.Close()
		return "", "", ErrUnavailable
	}
	watching := 0
	for _, other := range s.watchers {
		if other.publisher == p {
			watching++
		}
		if other.participant == participant && other.publisher == p {
			s.mu.Unlock()
			_ = peer.Close()
			return "", "", ErrBusy
		}
	}
	if watching >= maxViewers {
		s.mu.Unlock()
		_ = peer.Close()
		return "", "", ErrCapacity
	}
	s.watchers[id] = mediaViewer{viewer{session: sessionKey, peer: peer, created: time.Now()}, source, participant, p}
	output, videoSSRC := p.tracks[kind], p.videoSSRC
	s.mu.Unlock()

	requestKeyframe := func() {
		if videoSSRC != 0 {
			_ = p.peer.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: videoSSRC}})
		}
	}
	peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateConnected:
			requestKeyframe()
		case webrtc.PeerConnectionStateClosed, webrtc.PeerConnectionStateFailed:
			s.StopWatching(source.Room, sessionKey, id)
		}
	})
	answer, err := answerOffer(ctx, peer, offer, func() error {
		sender, err := peer.AddTrack(output)
		if err != nil {
			return err
		}
		go func() {
			for {
				packets, _, err := sender.ReadRTCP()
				if err != nil {
					return
				}
				for _, packet := range packets {
					if _, ok := packet.(*rtcp.PictureLossIndication); ok {
						requestKeyframe()
					}
				}
			}
		}()
		return nil
	}, 4*time.Second)
	if err != nil {
		s.StopWatching(source.Room, sessionKey, id)
		return "", "", err
	}
	return id, answer, nil
}

func (s *ConferenceMedia) Stop(source MediaSource, id string) {
	s.mu.Lock()
	p := s.sources[source]
	if p == nil || p.id != id {
		s.mu.Unlock()
		return
	}
	delete(s.sources, source)
	var closePeers []*webrtc.PeerConnection
	for id, watcher := range s.watchers {
		if watcher.publisher == p {
			closePeers = append(closePeers, watcher.peer)
			delete(s.watchers, id)
		}
	}
	s.mu.Unlock()
	_ = p.peer.Close()
	for _, peer := range closePeers {
		_ = peer.Close()
	}
}

func (s *ConferenceMedia) StopWatching(room, sessionKey, id string) {
	s.mu.Lock()
	watcher, ok := s.watchers[id]
	if ok && watcher.source.Room == room && watcher.session == sessionKey {
		delete(s.watchers, id)
		s.mu.Unlock()
		_ = watcher.peer.Close()
		return
	}
	s.mu.Unlock()
}

func (s *ConferenceMedia) Reconcile(room string) {
	s.reconcile(room, time.Now(), false)
}

func (s *ConferenceMedia) sweep() {
	for now := range time.NewTicker(time.Second).C {
		s.reconcile("", now, true)
	}
}

func (s *ConferenceMedia) reconcile(room string, now time.Time, sweep bool) {
	type publication struct {
		source  MediaSource
		session string
	}
	var stop []publication
	s.mu.Lock()
	for source, p := range s.sources {
		if room != "" && source.Room != room {
			continue
		}
		if !s.permitted(source) || (sweep && now.Sub(p.created) > 20*time.Second && p.peer.ConnectionState() != webrtc.PeerConnectionStateConnected) {
			stop = append(stop, publication{source, p.id})
		}
	}
	var closePeers []*webrtc.PeerConnection
	for id, watcher := range s.watchers {
		if room != "" && watcher.source.Room != room {
			continue
		}
		present, _ := s.access(watcher.source.Room, watcher.participant)
		if !present || (sweep && now.Sub(watcher.created) > 20*time.Second && watcher.peer.ConnectionState() != webrtc.PeerConnectionStateConnected) {
			closePeers = append(closePeers, watcher.peer)
			delete(s.watchers, id)
		}
	}
	s.mu.Unlock()
	for _, change := range stop {
		s.Stop(change.source, change.session)
	}
	for _, peer := range closePeers {
		_ = peer.Close()
	}
}
