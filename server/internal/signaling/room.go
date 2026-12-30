// Package signaling implements the WebSocket relay that lets participants in
// a room exchange SDP offers/answers and ICE candidates to set up a mesh
// WebRTC call. It never touches media itself -- only signaling messages.
package signaling

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/coder/websocket"
	"p2pcalls/server/internal/conference"
)

// Participant is one connected WebSocket client inside a Room.
type Participant struct {
	ID          string
	UserID      int64
	Session     string
	Username    string
	DisplayName string
	Avatar      string
	// Hand is raised state for the conference hand-raise: it outlives a single
	// animation, so it lives on the participant instead of being a one-off
	// message. Atomic because the view is read outside the room lock.
	hand atomic.Bool
	conn *websocket.Conn
}

func (p *Participant) send(ctx context.Context, v any) error {
	return writeJSON(ctx, p.conn, v)
}

type Room struct {
	Code string

	joinMu       sync.Mutex
	mu           sync.RWMutex
	participants map[string]*Participant
	joinOrder    []int64
	sessionID    string
	policy       conference.Policy
	pendingJoins int
}

func newRoom(code string) *Room {
	return &Room{Code: code, participants: make(map[string]*Participant)}
}

func (r *Room) snapshot() []*Participant {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Participant, 0, len(r.participants))
	for _, p := range r.participants {
		out = append(out, p)
	}
	return out
}

func (r *Room) get(id string) (*Participant, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.participants[id]
	return p, ok
}

func (r *Room) add(p *Participant) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Contains(r.joinOrder, p.UserID) {
		r.joinOrder = append(r.joinOrder, p.UserID)
	}
	r.participants[p.ID] = p
}

func (r *Room) remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.participants[id]
	if !ok {
		return
	}
	delete(r.participants, id)
	if !r.hasAccountLocked(p.UserID) {
		r.joinOrder = slices.DeleteFunc(r.joinOrder, func(userID int64) bool { return userID == p.UserID })
	}
}

func (r *Room) hasAccount(id int64) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.hasAccountLocked(id)
}

func (r *Room) hasAccountLocked(id int64) bool {
	for _, member := range r.participants {
		if member.UserID == id {
			return true
		}
	}
	return false
}

func (r *Room) size() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.participants)
}

// broadcastExcept sends v to every participant except the one with excludeID.
func (r *Room) broadcastExcept(ctx context.Context, excludeID string, v any) {
	for _, p := range r.snapshot() {
		if p.ID == excludeID {
			continue
		}
		_ = p.send(ctx, v)
	}
}

func newParticipantID() (string, error) {
	buf := make([]byte, 9)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
