package chat

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/coder/websocket"
	"p2pcalls/server/internal/androidpush"
)

// Presence tracks which usernames currently have a chat WebSocket open, so
// a freshly sent message can be pushed to the recipient immediately instead
// of waiting for them to poll. Multiple tabs/devices for the same user are
// all tracked and all get the push -- there's no single "the" connection.
type Presence struct {
	mu            sync.Mutex
	conns         map[string]map[*websocket.Conn]struct{}
	androidNotify func(androidpush.Event)
}

func NewPresence() *Presence {
	return &Presence{conns: make(map[string]map[*websocket.Conn]struct{})}
}

// add registers conn under username and reports whether this was the
// user's *first* open connection (true) or an additional tab/device on top
// of one already open (false). Online-status broadcast (handleWS) only
// fires on that transition -- without the distinction, closing one of two
// open tabs would falsely announce the user going offline, and opening a
// second tab would send a redundant "online" nobody needed.
func (p *Presence) add(username string, conn *websocket.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	first := len(p.conns[username]) == 0
	if p.conns[username] == nil {
		p.conns[username] = make(map[*websocket.Conn]struct{})
	}
	p.conns[username][conn] = struct{}{}
	return first
}

// remove unregisters conn and reports whether that was the user's *last*
// open connection (true, meaning they just went offline) as opposed to one
// of several still open (false). See add for why this transition -- not
// every disconnect -- is what matters to callers.
func (p *Presence) remove(username string, conn *websocket.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.conns[username], conn)
	if len(p.conns[username]) == 0 {
		delete(p.conns, username)
		return true
	}
	return false
}

// IsOnline reports whether username has at least one open chat WebSocket.
func (p *Presence) IsOnline(username string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.conns[username]) > 0
}

// OnlineUsernames returns a snapshot of every currently-online username.
// Callers that need to annotate a whole list (listChats, listContacts) take
// the mutex once here and then do plain map lookups against the result,
// instead of calling IsOnline per row (each of which would re-lock).
func (p *Presence) OnlineUsernames() map[string]struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]struct{}, len(p.conns))
	for u := range p.conns {
		out[u] = struct{}{}
	}
	return out
}

// Push sends v as JSON to every open connection for username, best-effort
// (the recipient just won't get a live update if they're offline -- they'll
// see it on next fetch).
func (p *Presence) Push(username string, v any) {
	p.PushContext(context.Background(), username, v)
}

func (p *Presence) SetAndroidNotify(notify func(androidpush.Event)) {
	p.androidNotify = notify
}

func (p *Presence) sendAndroidNotice(username string, payload any) {
	if p.androidNotify == nil {
		return
	}
	obj, ok := payload.(map[string]any)
	if !ok {
		return
	}
	switch obj["type"] {
	case "direct-call":
		call, ok := obj["call"].(directCallView)
		if ok && !call.Outgoing && call.State == "ringing" {
			p.androidNotify(androidpush.Event{Username: username, Kind: "call", ChatID: call.ChatID,
				CallID: call.ID, Expires: time.Unix(call.ExpiresAt, 0)})
		}
	case "message", "chat-message":
		message, _ := obj["message"].(map[string]any)
		chatID, _ := obj["chatId"].(int64)
		if chatID > 0 && message["from"] != username {
			p.androidNotify(androidpush.Event{Username: username, Kind: "message", ChatID: chatID,
				Expires: time.Now().Add(2 * time.Minute)})
		}
	}
}

func (p *Presence) PushContext(ctx context.Context, username string, v any) {
	p.sendAndroidNotice(username, v)
	p.mu.Lock()
	conns := make([]*websocket.Conn, 0, len(p.conns[username]))
	for c := range p.conns[username] {
		conns = append(conns, c)
	}
	p.mu.Unlock()
	if len(conns) == 0 {
		return
	}

	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	for _, c := range conns {
		_ = c.Write(ctx, websocket.MessageText, b)
	}
}
