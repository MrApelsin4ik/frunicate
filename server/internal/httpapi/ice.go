package httpapi

import (
	"fmt"
	"net/http"

	"p2pcalls/server/internal/signaling"
	"p2pcalls/server/internal/turnserver"
)

// buildICEServers mints a fresh STUN + time-limited TURN credential set for
// the given label (a participant or user identifier baked into the TURN
// username so credentials can't be replayed past their TTL). If TURN isn't
// configured (empty TURNPublicHost -- e.g. local dev without TURN_PUBLIC_IP
// set), it returns an empty list rather than a malformed "stun::0" URL:
// RTCPeerConnection rejects the *entire* iceServers array if even one entry
// is malformed, which would break direct P2P too, not just the TURN
// fallback.
func (s *Server) buildICEServers(label string) ([]signaling.ICEServer, error) {
	if s.cfg.TURNPublicHost == "" {
		return []signaling.ICEServer{}, nil
	}

	stunURL := fmt.Sprintf("stun:%s", s.cfg.TURNPublicHost)
	turnURL := fmt.Sprintf("turn:%s", s.cfg.TURNPublicHost)

	username, password, err := turnserver.Credentials(s.cfg.TURNSecret, label, s.cfg.TURNCredentialTTL)
	if err != nil {
		return nil, fmt.Errorf("mint turn credentials: %w", err)
	}

	// Only UDP is advertised -- the embedded TURN server listens on UDP only
	// for now (see internal/turnserver). TCP/TLS TURN for UDP-hostile
	// networks is a possible future addition, not needed for M1.
	return []signaling.ICEServer{
		{URLs: []string{stunURL}},
		{URLs: []string{turnURL}, Username: username, Credential: password},
	}, nil
}

func (s *Server) participantICE(room string, account int64, participant string) ([]signaling.ICEServer, error) {
	return s.buildICEServers(turnserver.ParticipantLabel(account, room, participant))
}

func (s *Server) handleICE(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	w.Header().Set("Cache-Control", "no-store")
	room := r.URL.Query().Get("room")
	participant := s.hub.TURNParticipant(room, user.ID, sessionBinding(r))
	if participant == "" {
		writeError(w, http.StatusForbidden, "active call required")
		return
	}
	servers, err := s.participantICE(room, user.ID, participant)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not mint ice credentials")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"iceServers": servers})
}
