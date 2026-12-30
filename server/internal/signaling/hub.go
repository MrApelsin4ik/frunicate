package signaling

import (
	"p2pcalls/server/internal/conference"
	"sync"
)

// Hub owns every active room. Rooms are in-memory (not persisted to SQLite
// -- calls themselves are still ephemeral by design) but, unlike the
// original design, are NOT deleted the instant they empty: the same
// room code/link keeps working for whoever has it. To keep the room count
// from growing forever, roomFor mass-prunes every currently-empty room
// once the total count crosses maxIdleRooms (an admin-configurable
// app_settings value) -- not a slow LRU trim, a bulk cleanup, matching what
// was actually asked for.
type Hub struct {
	mu    sync.Mutex
	rooms map[string]*Room
	// maxIdleRooms reads the current threshold on every call rather than
	// being fixed at Hub creation, so an admin changing the setting takes
	// effect immediately without a restart.
	maxIdleRooms func() int
	prepareChat  func(roomCode string, userID int64) error
	archive      *conference.Service
}

func NewHub(maxIdleRooms func() int, prepareChat func(string, int64) error, archive *conference.Service) *Hub {
	return &Hub{rooms: make(map[string]*Room), maxIdleRooms: maxIdleRooms, prepareChat: prepareChat, archive: archive}
}

func (h *Hub) roomFor(code string) *Room {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.rooms[code]
	if !ok {
		h.pruneEmptyLocked()
		r = newRoom(code)
		h.rooms[code] = r
	}
	r.pendingJoins++
	return r
}

func (h *Hub) finishJoin(room *Room) {
	h.mu.Lock()
	room.pendingJoins--
	h.mu.Unlock()
}

func (h *Hub) canJoin(code string, userID int64, create bool) bool {
	h.mu.Lock()
	room := h.rooms[code]
	h.mu.Unlock()
	if room != nil && room.size() > 0 {
		return true
	}
	known, attended := h.archive.RoomAdmission(code, userID)
	if known {
		return attended
	}
	return create
}

// pruneEmptyLocked deletes every currently-empty room once the total count
// is at or over the configured threshold. Caller must hold h.mu. A
// threshold <= 0 means no limit (pruning disabled).
func (h *Hub) pruneEmptyLocked() {
	threshold := h.maxIdleRooms()
	if threshold <= 0 || len(h.rooms) < threshold {
		return
	}
	for code, r := range h.rooms {
		if r.pendingJoins == 0 && r.size() == 0 {
			delete(h.rooms, code)
		}
	}
}

// BroadcastRole implements the access callback for the OBS transport.
func (h *Hub) BroadcastRole(code, username, session string) (present, mayPublish bool) {
	present, rights := h.Permissions(code, username, session)
	return present, rights&conference.Broadcast != 0
}

func (h *Hub) HasTURNParticipant(code string, account int64, participant string) bool {
	h.mu.Lock()
	room := h.rooms[code]
	h.mu.Unlock()
	if room == nil {
		return false
	}
	member, ok := room.get(participant)
	return ok && member.UserID == account
}

func (h *Hub) TURNParticipant(code string, account int64, session string) string {
	if session == "" {
		return ""
	}
	h.mu.Lock()
	room := h.rooms[code]
	h.mu.Unlock()
	if room == nil {
		return ""
	}
	room.mu.RLock()
	defer room.mu.RUnlock()
	for _, member := range room.participants {
		if member.UserID == account && member.Session == session {
			return member.ID
		}
	}
	return ""
}
