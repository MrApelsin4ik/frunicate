package remote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Relay carries WebRTC signalling (SDP and ICE) between the two ends of a
// remote session. It never sees media or input: the peer connection is direct
// (or through TURN), so the server cannot inject input even if it wanted to.
//
// Exactly one host and one controller may be attached; a second connection for
// a role takes the place of the previous one, which is how a reconnecting
// controller recovers after a dropped network.
type Relay struct {
	mu       sync.Mutex
	sessions map[string]*relayState
}

type relayState struct {
	host       *wsPeer
	controller *wsPeer
}

type wsPeer struct {
	conn   *websocket.Conn
	writeM sync.Mutex
}

type signalFrame struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

func NewRelay() *Relay {
	return &Relay{sessions: make(map[string]*relayState)}
}

// Serve attaches one end of a session and blocks until it disconnects.
func (r *Relay) Serve(ctx context.Context, conn *websocket.Conn, sessionID, role string) {
	peer := &wsPeer{conn: conn}
	previous := r.attach(sessionID, role, peer)
	if previous != nil {
		// The old end is told why it is being dropped instead of just closing:
		// a silent close looks like a network fault.
		previous.send(ctx, signalFrame{Type: "replaced"})
		// Closing waits for the close handshake; doing it inline would stall
		// the new connection behind a peer that is slow to answer.
		go func() {
			_ = previous.conn.Close(websocket.StatusNormalClosure, "replaced by a new connection")
		}()
	}
	defer func() {
		if r.detach(sessionID, role, peer) {
			if other := r.other(sessionID, role); other != nil {
				other.send(context.Background(), signalFrame{Type: "peer-left"})
			}
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}()

	if other := r.other(sessionID, role); other != nil {
		peer.send(ctx, signalFrame{Type: "peer-joined"})
		other.send(ctx, signalFrame{Type: "peer-joined"})
	}

	for {
		frame, err := readFrame(ctx, conn)
		if err != nil {
			return
		}
		if frame.Type != "signal" {
			// Only signalling is relayed; anything else is ignored rather than
			// forwarded, so a future client cannot smuggle commands through.
			continue
		}
		target := r.other(sessionID, role)
		if target == nil {
			peer.send(ctx, signalFrame{Type: "peer-absent"})
			continue
		}
		if err := target.send(ctx, frame); err != nil {
			return
		}
	}
}

func (r *Relay) attach(sessionID, role string, peer *wsPeer) *wsPeer {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.sessions[sessionID]
	if state == nil {
		state = &relayState{}
		r.sessions[sessionID] = state
	}
	if role == "host" {
		previous := state.host
		state.host = peer
		return previous
	}
	previous := state.controller
	state.controller = peer
	return previous
}

// detach removes the peer and reports whether it was the current one.
func (r *Relay) detach(sessionID, role string, peer *wsPeer) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.sessions[sessionID]
	if state == nil {
		return false
	}
	current := &state.controller
	if role == "host" {
		current = &state.host
	}
	if *current != peer {
		return false
	}
	*current = nil
	if state.host == nil && state.controller == nil {
		delete(r.sessions, sessionID)
	}
	return true
}

func (r *Relay) other(sessionID, role string) *wsPeer {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.sessions[sessionID]
	if state == nil {
		return nil
	}
	if role == "host" {
		return state.controller
	}
	return state.host
}

func (p *wsPeer) send(ctx context.Context, frame signalFrame) error {
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	// One writer at a time: coder/websocket does not allow concurrent writes.
	p.writeM.Lock()
	defer p.writeM.Unlock()
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return p.conn.Write(writeCtx, websocket.MessageText, data)
}

func readFrame(ctx context.Context, conn *websocket.Conn) (signalFrame, error) {
	_, data, err := conn.Read(ctx)
	if err != nil {
		return signalFrame{}, err
	}
	if len(data) > 64<<10 {
		// SDP bodies are a few KiB; anything much larger is not signalling.
		return signalFrame{}, errors.New("signalling frame too large")
	}
	var frame signalFrame
	if err := json.Unmarshal(data, &frame); err != nil {
		return signalFrame{}, err
	}
	return frame, nil
}

// Joined reports whether userID has already authenticated against the session.
// The relay trusts this instead of asking for the password again on the socket,
// because the join already proved it and wrote the event.
func (s *Service) Joined(ctx context.Context, id string, userID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM remote_session_events e
		JOIN remote_sessions r ON r.id=e.session_id
		WHERE e.session_id=$1 AND e.user_id=$2 AND e.kind='joined'
		  AND r.closed_at IS NULL AND r.expires_at>$3)`,
		id, userID, time.Now().Unix()).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return exists, err
}
