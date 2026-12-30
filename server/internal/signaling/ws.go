package signaling

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"p2pcalls/server/internal/conference"
)

// ICEServer mirrors the RTCIceServer shape the browser's RTCPeerConnection expects.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// Identity is the authenticated account joining a room; it comes from the
// session cookie, never from client-supplied data, so a room can't be
// impersonated.
type Identity struct {
	ID          int64
	Session     string
	Username    string
	DisplayName string
	Avatar      string
}

type inboundMessage struct {
	Type        string `json:"type"`
	Room        string `json:"room,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	// Create distinguishes "make a brand-new room" (always allowed) from
	// "join this exact code" (rejected if nobody has created it yet) --
	// without this, any typo'd or made-up code silently created a fresh,
	// empty room instead of erroring, which looked like a connection
	// failure (the other person is alone in a different room and never
	// finds out).
	Create     bool            `json:"create,omitempty"`
	Limited    bool            `json:"limited,omitempty"`
	Title      string          `json:"title,omitempty"`
	Invitation string          `json:"invitation,omitempty"`
	To         string          `json:"to,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
	Emoji      string          `json:"emoji,omitempty"`
	Raised     bool            `json:"raised,omitempty"`
}

var conferenceCode = regexp.MustCompile(`^[A-Z0-9]{1,32}$`)

type participantView struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Avatar      string `json:"avatar,omitempty"`
	// Hand lets a late joiner see who already has a hand raised.
	Hand bool `json:"hand,omitempty"`
}

func toView(p *Participant) participantView {
	return participantView{ID: p.ID, Username: p.Username, DisplayName: p.DisplayName, Avatar: p.Avatar,
		Hand: p.hand.Load()}
}

// ICEServersFunc mints a fresh ICE server list (STUN + time-limited TURN
// credentials) for a given participant label.
type ICEServersFunc func(room string, account int64, participant string) ([]ICEServer, error)

type RoomAccess func(roomCode string, userID int64) (private, allowed bool)
type PrivateRoomEvent func(roomCode string, userID int64)

// Handle drives one WebSocket connection end-to-end: the join handshake,
// signal relaying between peers in the room, and cleanup on disconnect. It
// blocks until the connection closes.
func (h *Hub) Handle(ctx context.Context, conn *websocket.Conn, identity Identity, iceServers ICEServersFunc, access RoomAccess, onPrivateConnect, onPrivateLeave PrivateRoomEvent) {
	defer conn.CloseNow()

	// A closed tab normally sends a clean WS close frame, but a laptop
	// sleeping, wifi dropping mid-call, or a browser process just dying
	// doesn't -- and nginx's proxy_read_timeout for /ws is intentionally
	// huge (see deploy/nginx-calls.conf) so it won't notice for hours.
	// Without this, a "ghost" participant lingers in the room, which is
	// exactly what showed up as a duplicate tile after refreshing and
	// rejoining. Pinging periodically and cancelling ctx on failure
	// unblocks the readJSON below (coder/websocket selects on ctx),
	// running the normal leave/cleanup path within one interval.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go pingLoop(ctx, conn, cancel)

	first, err := readJSON[inboundMessage](ctx, conn)
	if err != nil {
		return
	}
	if first.Type != "join" || first.Room == "" {
		_ = writeJSON(ctx, conn, map[string]string{"type": "error", "message": "expected join message with room"})
		return
	}

	private, allowed := access(first.Room, identity.ID)
	if !allowed {
		_ = writeJSON(ctx, conn, map[string]string{"type": "error", "message": "звонок недоступен"})
		return
	}
	if !private && !conferenceCode.MatchString(first.Room) {
		_ = writeJSON(ctx, conn, map[string]string{"type": "error", "message": "комната не найдена"})
		return
	}

	displayName := first.DisplayName
	if displayName == "" {
		displayName = identity.DisplayName
	}

	id, err := newParticipantID()
	if err != nil {
		slog.Error("generate participant id", "err", err)
		return
	}
	self := &Participant{ID: id, UserID: identity.ID, Session: identity.Session, Username: identity.Username, DisplayName: displayName, Avatar: identity.Avatar, conn: conn}

	room := h.roomFor(first.Room)

	room.joinMu.Lock()
	existing := room.snapshot()
	if private {
		_, allowed := access(first.Room, identity.ID)
		if !allowed {
			room.joinMu.Unlock()
			h.finishJoin(room)
			_ = writeJSON(ctx, conn, map[string]string{"type": "error", "message": "звонок недоступен"})
			return
		}
		for _, member := range existing {
			if member.Username == identity.Username {
				room.joinMu.Unlock()
				h.finishJoin(room)
				_ = writeJSON(ctx, conn, map[string]string{"type": "error", "message": "звонок уже открыт на другом устройстве"})
				return
			}
		}
	}
	if !private {
		canJoin := false
		if first.Invitation != "" {
			canJoin = h.archive.CheckAdmission(first.Invitation, first.Room, identity.ID)
		} else {
			canJoin = h.canJoin(first.Room, identity.ID, first.Create)
		}
		if !canJoin {
			room.joinMu.Unlock()
			h.finishJoin(room)
			message := "комната не найдена"
			if first.Invitation != "" {
				message = "Приглашение недействительно или истёк срок его действия"
			}
			_ = writeJSON(ctx, conn, map[string]string{"type": "error", "message": message})
			return
		}
		title := ""
		if first.Create {
			var valid bool
			title, valid = conference.NormalizeTitle(first.Title)
			if !valid {
				room.joinMu.Unlock()
				h.finishJoin(room)
				_ = writeJSON(ctx, conn, map[string]string{"type": "error", "message": "Название конференции должно быть не длиннее 100 символов"})
				return
			}
		}
		err := h.archive.JoinNamed(first.Room, identity.ID, displayName, len(existing) == 0, first.Create && first.Limited, title)
		if err == nil {
			policy, policyErr := h.archive.Policy(first.Room)
			if policyErr == nil {
				room.mu.Lock()
				room.policy = policy
				room.mu.Unlock()
				err = h.prepareChat(first.Room, identity.ID)
			} else {
				err = policyErr
			}
		}
		if err != nil {
			room.joinMu.Unlock()
			h.finishJoin(room)
			slog.Error("prepare conference join", "err", err)
			_ = writeJSON(ctx, conn, map[string]string{"type": "error", "message": "Не удалось войти в конференцию"})
			return
		}
	}
	if len(existing) == 0 {
		room.sessionID = self.ID
	}
	room.add(self)
	servers, err := iceServers(first.Room, self.UserID, self.ID)
	if err != nil {
		slog.Error("mint ice servers", "err", err)
	}
	var policy *PolicyView
	if !private {
		view := room.policyView(self.UserID)
		policy = &view
	}
	err = writeJSON(ctx, conn, joinedMessage{
		Type: "joined", SelfID: self.ID, ICEServers: servers, Participants: viewsOf(existing), Policy: policy,
	})
	if err != nil {
		room.remove(self.ID)
		room.joinMu.Unlock()
		h.finishJoin(room)
		return
	}
	if !private {
		if err := h.archive.AddRecordingMember(first.Room, room.sessionID, identity.ID, displayName); err != nil {
			slog.Error("register recording participant", "err", err)
		}
	}
	if private && len(existing) == 1 && onPrivateConnect != nil {
		onPrivateConnect(first.Room, identity.ID)
	}
	room.joinMu.Unlock()
	h.finishJoin(room)
	room.broadcastExcept(ctx, self.ID, peerJoinedMessage{Type: "peer-joined", participantView: toView(self)})
	if !private {
		room.announcePolicy(ctx)
	}
	slog.Info("participant joined", "id", self.ID, "roomSize", room.size())

	defer func() {
		room.joinMu.Lock()
		room.remove(self.ID)
		room.joinMu.Unlock()
		if private && onPrivateLeave != nil {
			go onPrivateLeave(first.Room, identity.ID)
		}
		// The departing request context can already be canceled.
		leaveCtx, leaveCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer leaveCancel()
		room.broadcastExcept(leaveCtx, self.ID, peerLeftMessage{Type: "peer-left", ID: self.ID})
		if !private {
			room.announcePolicy(leaveCtx)
		}
		// The room itself is deliberately left in the hub even at size 0 --
		// see Hub.roomFor for why (rooms persist by the same link/code
		// until pruned in bulk once the total count crosses a threshold).
		slog.Info("participant left", "id", self.ID, "roomSize", room.size())
	}()

	for {
		msg, err := readJSON[inboundMessage](ctx, conn)
		if err != nil {
			return
		}
		switch msg.Type {
		case "signal":
			if policy != nil && policy.Limited {
				continue
			}
			if msg.To == "" {
				continue
			}
			target, ok := room.get(msg.To)
			if !ok {
				// The most common cause: the two ends aren't actually in the
				// same room (or the target already disconnected) -- this is
				// the first thing to check when a call fails to connect.
				slog.Warn("signal target not in room", "from", self.ID, "to", msg.To)
				continue
			}
			slog.Debug("signal relayed", "from", self.ID, "to", msg.To, "signalType", signalTypeOf(msg.Data))
			_ = target.send(ctx, signalMessage{Type: "signal", From: self.ID, Data: msg.Data})
		case "reaction":
			emoji := strings.TrimSpace(msg.Emoji)
			// Reactions are one emoji: a short rune count keeps out anything
			// that is not, including multi-codepoint sequences like flags.
			if emoji == "" || len(emoji) > 64 || utf8.RuneCountInString(emoji) > 12 {
				continue
			}
			room.broadcastExcept(ctx, self.ID, reactionMessage{Type: "reaction", From: self.ID, Emoji: emoji})
		case "hand":
			self.hand.Store(msg.Raised)
			room.broadcastExcept(ctx, self.ID, handMessage{Type: "hand", From: self.ID, Raised: msg.Raised})
		case "leave":
			return
		}
	}
}

const (
	pingInterval = 20 * time.Second
	pingTimeout  = 10 * time.Second
)

// pingLoop detects dead connections that never sent a clean close frame.
func pingLoop(ctx context.Context, conn *websocket.Conn, cancel context.CancelFunc) {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, pingCancel := context.WithTimeout(ctx, pingTimeout)
			err := conn.Ping(pingCtx)
			pingCancel()
			if err != nil {
				cancel()
				return
			}
		}
	}
}

// signalTypeOf peeks the inner signal payload's "type" field (offer/answer/
// ice-candidate/video-role) purely for logging -- never fails the relay if
// the payload doesn't parse as expected.
func signalTypeOf(data json.RawMessage) string {
	var v struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return "?"
	}
	return v.Type
}

func viewsOf(participants []*Participant) []participantView {
	views := make([]participantView, len(participants))
	for i, p := range participants {
		views[i] = toView(p)
	}
	return views
}

type joinedMessage struct {
	Type         string            `json:"type"`
	SelfID       string            `json:"selfId"`
	ICEServers   []ICEServer       `json:"iceServers"`
	Participants []participantView `json:"participants"`
	Policy       *PolicyView       `json:"policy,omitempty"`
}

type peerJoinedMessage struct {
	Type string `json:"type"`
	participantView
}

type peerLeftMessage struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type reactionMessage struct {
	Type  string `json:"type"`
	From  string `json:"from"`
	Emoji string `json:"emoji"`
}

type handMessage struct {
	Type   string `json:"type"`
	From   string `json:"from"`
	Raised bool   `json:"raised"`
}

type signalMessage struct {
	Type string          `json:"type"`
	From string          `json:"from"`
	Data json.RawMessage `json:"data"`
}
