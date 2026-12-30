package admin

import (
	"context"
	"sync"

	"github.com/coder/websocket"
)

// Broadcaster fans out "something changed" pings to every open admin
// WebSocket connection. The protocol is deliberately dumb: any message means
// "refetch your lists" -- no diff protocol, the client just refetches
// whatever it's showing whenever a message arrives.
type Broadcaster struct {
	mu    sync.Mutex
	conns map[*websocket.Conn]struct{}
}

func NewBroadcaster() *Broadcaster {
	return &Broadcaster{conns: make(map[*websocket.Conn]struct{})}
}

func (b *Broadcaster) add(conn *websocket.Conn) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.conns[conn] = struct{}{}
}

func (b *Broadcaster) remove(conn *websocket.Conn) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.conns, conn)
}

// Notify pings every currently-connected admin client.
func (b *Broadcaster) Notify(event string) {
	b.mu.Lock()
	conns := make([]*websocket.Conn, 0, len(b.conns))
	for c := range b.conns {
		conns = append(conns, c)
	}
	b.mu.Unlock()

	ctx := context.Background()
	for _, c := range conns {
		_ = c.Write(ctx, websocket.MessageText, []byte(event))
	}
}
