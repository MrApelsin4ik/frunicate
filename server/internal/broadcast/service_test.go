package broadcast

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestAnswerUsesHostCandidatesWhenTURNDoesNotRespond(t *testing.T) {
	// A bound socket that never responds makes TURN allocation stall without
	// relying on the real network or an external STUN/TURN service.
	turn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer turn.Close()

	settings := webrtc.SettingEngine{}
	settings.SetIncludeLoopbackCandidate(true)
	api := webrtc.NewAPI(webrtc.WithSettingEngine(settings))
	offerer, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer offerer.Close()
	if _, err := offerer.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo,
		webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly}); err != nil {
		t.Fatal(err)
	}
	offer, err := offerer.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := offerer.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}

	receiver, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: []webrtc.ICEServer{{
		URLs: []string{"turn:" + turn.LocalAddr().String()}, Username: "test", Credential: "test",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	answer, err := answerOffer(ctx, receiver, offer.SDP, nil, 250*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, " typ host") {
		t.Fatalf("expected a host candidate in the answer")
	}
}
