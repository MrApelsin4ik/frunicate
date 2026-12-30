// Package broadcast relays OBS and conference media to WebRTC viewers.
package broadcast

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

var (
	ErrToken         = errors.New("invalid stream key")
	ErrBusy          = errors.New("broadcast already active")
	ErrUnavailable   = errors.New("broadcast unavailable")
	ErrCapacity      = errors.New("viewer limit reached")
	ErrStreamLimit   = errors.New("broadcast limit reached")
	ErrICECandidates = errors.New("no ICE candidates gathered")
)

const tokenLifetime = 30 * time.Minute
const maxViewers = 25

type Access func(room, username, session string) (present, host bool)
type Config func() ([]webrtc.ICEServer, error)

type Service struct {
	mu         sync.Mutex
	rooms      map[string]map[string]*streamKey
	access     Access
	config     Config
	limit      func(room string) int
	publicOnly bool
}

type streamKey struct {
	session   string
	token     [sha256.Size]byte
	expires   time.Time
	publisher *publisher
}

type publisher struct {
	id        string
	peer      *webrtc.PeerConnection
	tracks    map[webrtc.RTPCodecType]*webrtc.TrackLocalStaticRTP
	viewers   map[string]viewer
	videoSSRC uint32
	revision  int
	created   time.Time
	// session records which device actually started publishing. The stream
	// key's session is not enough: a later Key() call from another device
	// overwrites it, and then "broadcasting from another device" would be
	// attributed to the wrong session.
	session string
}

type viewer struct {
	username string
	session  string
	peer     *webrtc.PeerConnection
	created  time.Time
}

type Stream struct {
	Username    string `json:"username"`
	Session     string `json:"session"`
	Publication string `json:"publication"`
	HasAudio    bool   `json:"hasAudio"`
	HasVideo    bool   `json:"hasVideo"`
}

type Status struct {
	CanPublish bool     `json:"canPublish"`
	Publishing bool     `json:"publishing"`
	Session    string   `json:"session,omitempty"`
	Streams    []Stream `json:"streams"`
	// EgressMbps is filled by the HTTP layer from the admin setting: it caps
	// total server-mediated egress, so the UI only offers profiles that fit.
	EgressMbps int64 `json:"egressMbps,omitempty"`
	// PublishingElsewhere is set when this account already broadcasts from a
	// different device/session -- one broadcast per account by design.
	PublishingElsewhere bool `json:"publishingElsewhere,omitempty"`
}

func New(access Access, config Config, limit func(string) int, publicOnly bool) *Service {
	s := &Service{rooms: make(map[string]map[string]*streamKey), access: access, config: config, limit: limit, publicOnly: publicOnly}
	go s.sweep()
	return s
}

func randomToken(bytes int) (string, error) {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Service) Key(code, host, session string) (string, error) {
	key, err := randomToken(32)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	streams := s.rooms[code]
	if _, mayPublish := s.access(code, host, session); !mayPublish {
		return "", ErrUnavailable
	}
	if entry := streams[host]; entry != nil {
		// A live publication owns the slot regardless of which device asks:
		// one broadcast per account, and the running one keeps its session.
		if entry.publisher != nil {
			return "", ErrBusy
		}
		// An outstanding key from another device must not be silently
		// replaced -- that would let the second device steal the slot and
		// lose the first device's claim to "publishing".
		if entry.session != session && time.Now().Before(entry.expires) {
			return "", ErrBusy
		}
	}
	if streams == nil {
		streams = make(map[string]*streamKey)
		s.rooms[code] = streams
	}
	streams[host] = &streamKey{session: session, token: sha256.Sum256([]byte(key)), expires: time.Now().Add(tokenLifetime)}
	return key, nil
}

func (s *Service) Status(code, username, session string) Status {
	_, mayPublish := s.access(code, username, session)
	status := Status{CanPublish: mayPublish, Streams: make([]Stream, 0)}
	s.mu.Lock()
	defer s.mu.Unlock()
	for author, entry := range s.rooms[code] {
		pub := entry.publisher
		if pub == nil {
			continue
		}
		if author == username {
			// Ownership is the publisher's session, not the key's: a stale key
			// from a third device must not misattribute the running stream.
			if pub.session == session {
				status.Publishing = true
			} else {
				status.PublishingElsewhere = true
			}
		}
		if len(pub.tracks) > 0 {
			status.Streams = append(status.Streams, Stream{
				Username: author, Session: pub.id + "-" + strconv.Itoa(pub.revision), Publication: pub.id,
				HasAudio: pub.tracks[webrtc.RTPCodecTypeAudio] != nil,
				HasVideo: pub.tracks[webrtc.RTPCodecTypeVideo] != nil,
			})
		}
	}
	sort.Slice(status.Streams, func(i, j int) bool { return status.Streams[i].Username < status.Streams[j].Username })
	if len(status.Streams) > 0 {
		status.Session = status.Streams[0].Session
	}
	return status
}

func (s *Service) Active(code string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.rooms[code] {
		if entry.publisher != nil && len(entry.publisher.tracks) != 0 {
			return true
		}
	}
	return false
}

func (s *Service) Publisher(code, token, id string) (*webrtc.PeerConnection, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	digest := sha256.Sum256([]byte(token))
	for _, entry := range s.rooms[code] {
		pub := entry.publisher
		if pub != nil && pub.id == id && subtle.ConstantTimeCompare(entry.token[:], digest[:]) == 1 {
			return pub.peer, true
		}
	}
	return nil, false
}

func (s *Service) newPeer() (*webrtc.PeerConnection, error) {
	return newMediaPeer(s.config, s.publicOnly)
}

// HasPublishKey allows the WHIP handler to reject an invalid key before it
// reads an SDP offer. Publish rechecks the key and permissions after the read.
func (s *Service) HasPublishKey(code, token string) bool {
	if token == "" {
		return false
	}
	digest := sha256.Sum256([]byte(token))
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.rooms[code] {
		if subtle.ConstantTimeCompare(entry.token[:], digest[:]) == 1 && now.Before(entry.expires) {
			return true
		}
	}
	return false
}

func (s *Service) Publish(ctx context.Context, code, token, offer string) (string, string, error) {
	s.mu.Lock()
	var entry *streamKey
	var author string
	active := 0
	digest := sha256.Sum256([]byte(token))
	for name, candidate := range s.rooms[code] {
		if candidate.publisher != nil {
			active++
		}
		if subtle.ConstantTimeCompare(candidate.token[:], digest[:]) == 1 {
			entry, author = candidate, name
		}
	}
	if entry == nil || time.Now().After(entry.expires) {
		s.mu.Unlock()
		return "", "", ErrToken
	}
	if _, mayPublish := s.access(code, author, entry.session); !mayPublish {
		s.mu.Unlock()
		return "", "", ErrUnavailable
	}
	if entry.publisher != nil {
		s.mu.Unlock()
		return "", "", ErrBusy
	}
	if active >= s.limit(code) {
		s.mu.Unlock()
		return "", "", ErrStreamLimit
	}
	id, err := randomToken(16)
	if err != nil {
		s.mu.Unlock()
		return "", "", err
	}
	peer, err := s.newPeer()
	if err != nil {
		s.mu.Unlock()
		return "", "", err
	}
	pub := &publisher{id: id, peer: peer, tracks: make(map[webrtc.RTPCodecType]*webrtc.TrackLocalStaticRTP), viewers: make(map[string]viewer), created: time.Now(), session: entry.session}
	entry.publisher = pub
	s.mu.Unlock()

	peer.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		s.forward(code, author, pub, track)
	})
	peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			s.stopPublisher(code, id)
		}
	})
	answer, err := answerOffer(ctx, peer, offer, nil, 4*time.Second)
	if err != nil {
		s.stopPublisher(code, id)
		return "", "", err
	}
	return id, answer, nil
}

func (s *Service) forward(code, author string, pub *publisher, input *webrtc.TrackRemote) {
	output, err := webrtc.NewTrackLocalStaticRTP(input.Codec().RTPCodecCapability, input.Kind().String(), "conference-broadcast")
	if err != nil {
		return
	}
	s.mu.Lock()
	entry := s.rooms[code][author]
	if entry == nil || entry.publisher != pub || pub.tracks[input.Kind()] != nil {
		s.mu.Unlock()
		return
	}
	pub.tracks[input.Kind()] = output
	pub.revision++
	if input.Kind() == webrtc.RTPCodecTypeVideo {
		pub.videoSSRC = uint32(input.SSRC())
	}
	s.mu.Unlock()
	for {
		packet, _, err := input.ReadRTP()
		if err != nil {
			break
		}
		_ = output.WriteRTP(packet)
	}
}

func (s *Service) Watch(ctx context.Context, code, username, session, publication, offer string) (string, string, error) {
	s.mu.Lock()
	if present, _ := s.access(code, username, session); !present {
		s.mu.Unlock()
		return "", "", ErrUnavailable
	}
	var pub *publisher
	for _, entry := range s.rooms[code] {
		candidate := entry.publisher
		if candidate != nil && len(candidate.tracks) > 0 && (publication == "" || candidate.id == publication) {
			pub = candidate
			break
		}
	}
	if pub == nil {
		s.mu.Unlock()
		return "", "", ErrUnavailable
	}
	owned := 0
	for _, v := range pub.viewers {
		if v.username == username {
			owned++
		}
	}
	if len(pub.viewers) >= maxViewers || owned >= 2 {
		s.mu.Unlock()
		return "", "", ErrCapacity
	}
	id, err := randomToken(16)
	if err != nil {
		s.mu.Unlock()
		return "", "", err
	}
	peer, err := s.newPeer()
	if err != nil {
		s.mu.Unlock()
		return "", "", err
	}
	pub.viewers[id] = viewer{username: username, session: session, peer: peer, created: time.Now()}
	var tracks []*webrtc.TrackLocalStaticRTP
	for _, track := range pub.tracks {
		tracks = append(tracks, track)
	}
	videoSSRC := pub.videoSSRC
	s.mu.Unlock()
	peer.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateConnected && videoSSRC != 0 {
			_ = pub.peer.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: videoSSRC}})
		}
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			s.StopWatching(code, session, id)
		}
	})
	answer, err := answerOffer(ctx, peer, offer, func() error {
		for _, track := range tracks {
			sender, err := peer.AddTrack(track)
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
						if _, ok := packet.(*rtcp.PictureLossIndication); ok && track.Kind() == webrtc.RTPCodecTypeVideo {
							_ = pub.peer.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: videoSSRC}})
						}
					}
				}
			}()
		}
		return nil
	}, 8*time.Second)
	if err != nil {
		s.StopWatching(code, session, id)
		return "", "", err
	}
	return id, answer, nil
}

func answerOffer(ctx context.Context, peer *webrtc.PeerConnection, offer string, addTracks func() error, gatheringBudget time.Duration) (string, error) {
	if err := peer.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", err
	}
	if addTracks != nil {
		if err := addTracks(); err != nil {
			return "", err
		}
	}
	answer, err := peer.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	gathered := webrtc.GatheringCompletePromise(peer)
	if err := peer.SetLocalDescription(answer); err != nil {
		return "", err
	}
	// OBS 30.1 stops waiting for the HTTP response after eight seconds.
	// Send candidates already gathered if an optional relay is slow.
	timer := time.NewTimer(gatheringBudget)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-gathered:
	case <-timer.C:
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	description := peer.LocalDescription()
	if description == nil || !strings.Contains(description.SDP, "\na=candidate:") {
		return "", ErrICECandidates
	}
	return description.SDP, nil
}

func (s *Service) StopWatching(code, session, id string) {
	s.mu.Lock()
	var v viewer
	for _, entry := range s.rooms[code] {
		if entry.publisher == nil {
			continue
		}
		if watching, ok := entry.publisher.viewers[id]; ok && watching.session == session {
			v = watching
			delete(entry.publisher.viewers, id)
			break
		}
	}
	s.mu.Unlock()
	if v.peer != nil {
		_ = v.peer.Close()
	}
}

func (s *Service) stopPublisher(code, id string) {
	s.mu.Lock()
	var pub *publisher
	for _, entry := range s.rooms[code] {
		if entry.publisher != nil && entry.publisher.id == id {
			pub = entry.publisher
			entry.publisher = nil
			break
		}
	}
	s.mu.Unlock()
	closePublisher(pub)
}

func closePublisher(pub *publisher) {
	if pub == nil {
		return
	}
	_ = pub.peer.Close()
	for _, v := range pub.viewers {
		_ = v.peer.Close()
	}
}

func (s *Service) Stop(code, username, session string) {
	s.mu.Lock()
	entry := s.rooms[code][username]
	if entry == nil || entry.session != session {
		s.mu.Unlock()
		return
	}
	delete(s.rooms[code], username)
	if len(s.rooms[code]) == 0 {
		delete(s.rooms, code)
	}
	s.mu.Unlock()
	if entry != nil {
		closePublisher(entry.publisher)
	}
}

func (s *Service) StopSession(code, id string) {
	s.stopPublisher(code, id)
}

func (s *Service) Reconcile(code string) {
	s.reconcile(code, time.Now())
}

func (s *Service) sweep() {
	for now := range time.NewTicker(4 * time.Second).C {
		s.reconcile("", now)
	}
}

func (s *Service) reconcile(roomCode string, now time.Time) {
	var publishers []struct{ code, id string }
	var viewers []struct{ code, session, id string }
	s.mu.Lock()
	for code, streams := range s.rooms {
		if roomCode != "" && code != roomCode {
			continue
		}
		var active []*publisher
		for username, entry := range streams {
			_, mayPublish := s.access(code, username, entry.session)
			pub := entry.publisher
			if pub == nil {
				if !mayPublish || now.After(entry.expires) {
					delete(streams, username)
				}
				continue
			}
			if !mayPublish || (now.Sub(pub.created) > 25*time.Second && pub.peer.ConnectionState() != webrtc.PeerConnectionStateConnected) {
				publishers = append(publishers, struct{ code, id string }{code, pub.id})
			} else {
				active = append(active, pub)
			}
			for id, v := range pub.viewers {
				present, _ := s.access(code, v.username, v.session)
				if !present || (now.Sub(v.created) > 25*time.Second && v.peer.ConnectionState() != webrtc.PeerConnectionStateConnected) {
					viewers = append(viewers, struct{ code, session, id string }{code, v.session, id})
				}
			}
		}
		if len(streams) == 0 {
			delete(s.rooms, code)
		}
		if limit := s.limit(code); len(active) > limit {
			sort.Slice(active, func(i, j int) bool { return active[i].created.Before(active[j].created) })
			for _, pub := range active[limit:] {
				publishers = append(publishers, struct{ code, id string }{code, pub.id})
			}
		}
	}
	s.mu.Unlock()
	for _, key := range publishers {
		s.stopPublisher(key.code, key.id)
	}
	for _, key := range viewers {
		s.StopWatching(key.code, key.session, key.id)
	}
}
