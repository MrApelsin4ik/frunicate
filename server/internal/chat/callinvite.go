package chat

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/httpjson"
)

const (
	callRoomPrefix = "call-"
	ringDuration   = 45 * time.Second
)

var (
	errCallMissing = errors.New("call not found")
	errCallBusy    = errors.New("caller is busy")
	errCallAction  = errors.New("call action is not allowed")
)

type directCall struct {
	id         string
	chatID     int64
	caller     int64
	callee     int64
	state      string
	reason     string
	createdAt  int64
	expiresAt  int64
	answeredAt sql.NullInt64
	endedAt    sql.NullInt64
}

const callColumns = "id,chat_id,caller_id,callee_id,state,reason,created_at,expires_at,answered_at,ended_at"

func scanDirectCall(row interface{ Scan(...any) error }) (directCall, error) {
	var c directCall
	err := row.Scan(&c.id, &c.chatID, &c.caller, &c.callee, &c.state, &c.reason, &c.createdAt, &c.expiresAt, &c.answeredAt, &c.endedAt)
	return c, err
}

type directCallView struct {
	ID        string `json:"id"`
	ChatID    int64  `json:"chatId"`
	RoomCode  string `json:"roomCode,omitempty"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
	Outgoing  bool   `json:"outgoing"`
	Peer      string `json:"peer"`
	Name      string `json:"name"`
	Avatar    string `json:"avatar,omitempty"`
	ExpiresAt int64  `json:"expiresAt"`
}

func (c directCall) view(userID int64, peer *auth.User) directCallView {
	view := directCallView{ID: c.id, ChatID: c.chatID, State: c.state, Reason: c.reason, Outgoing: userID == c.caller,
		Peer: peer.Username, Name: peer.DisplayName, Avatar: peer.Avatar, ExpiresAt: c.expiresAt}
	if c.state == "accepted" {
		view.RoomCode = callRoomPrefix + c.id
	}
	return view
}

func writeCallError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errCallMissing), errors.Is(err, sql.ErrNoRows):
		httpjson.WriteError(w, http.StatusNotFound, "call not found")
	case errors.Is(err, errCallBusy), errors.Is(err, errCallAction):
		httpjson.WriteError(w, http.StatusConflict, err.Error())
	default:
		slog.Error("direct call", "error", err)
		httpjson.WriteError(w, http.StatusInternalServerError, "could not process call")
	}
}

func (h *Handlers) startDirectCall(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Username string `json:"username"`
		}
		self := currentUser(r)
		if err := httpjson.Decode(r, &req); err != nil || req.Username == "" || req.Username == self.Username {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid call recipient")
			return
		}
		target, err := h.auth.GetUserByUsername(req.Username)
		if err != nil {
			writeCallError(w, err)
			return
		}
		if target == nil || target.IsBot {
			writeCallError(w, errCallMissing)
			return
		}
		blocked, err := h.chat.IsBlocked(target.ID, self.ID)
		if err != nil {
			writeCallError(w, err)
			return
		}
		if blocked {
			httpjson.WriteError(w, http.StatusForbidden, "recipient is unavailable")
			return
		}
		thread, err := h.chat.GetOrCreateDirectChat(self.ID, target.ID, ChatTypeDirectCloud)
		if err != nil {
			writeCallError(w, err)
			return
		}
		c, note, err := h.createDirectCall(thread.ID, self.ID, target)
		if err != nil {
			writeCallError(w, err)
			return
		}
		h.publishCall(c, self, target, note)
		httpjson.Write(w, http.StatusCreated, c.view(self.ID, target))
	}
}

func (h *Handlers) createDirectCall(chatID, callerID int64, callee *auth.User) (directCall, *Message, error) {
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return directCall{}, nil, err
	}
	now := time.Now()
	c := directCall{id: hex.EncodeToString(key[:]), chatID: chatID, caller: callerID, callee: callee.ID,
		state: "ringing", createdAt: now.Unix(), expiresAt: now.Add(ringDuration).Unix()}
	tx, err := h.chat.db.Begin()
	if err != nil {
		return c, nil, err
	}
	defer tx.Rollback()

	isBusy := func(userID int64) (bool, error) {
		var busy bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM direct_calls WHERE
			(caller_id=$1 OR callee_id=$2) AND state IN ('accepted','ringing') AND (expires_at=0 OR expires_at>$3))`,
			userID, userID, now.Unix()).Scan(&busy)
		return busy, err
	}
	if busy, err := isBusy(callerID); err != nil {
		return c, nil, err
	} else if busy {
		return c, nil, errCallBusy
	}
	busy, err := isBusy(callee.ID)
	if err != nil {
		return c, nil, err
	}

	switch {
	case busy:
		c.state = "busy"
	case !h.presence.IsOnline(callee.Username):
		c.state, c.reason = "missed", "offline"
	}
	_, err = tx.Exec(`INSERT INTO direct_calls(id,chat_id,caller_id,callee_id,state,reason,created_at,expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, c.id, c.chatID, c.caller, c.callee, c.state, c.reason, c.createdAt, c.expiresAt)
	if err != nil {
		return c, nil, err
	}
	var note *Message
	if c.state != "ringing" {
		note, err = h.finalizeCall(tx, &c, c.state, c.reason, now)
		if err != nil {
			return c, nil, err
		}
	}
	return c, note, tx.Commit()
}

func (h *Handlers) activeDirectCall(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		c, err := scanDirectCall(h.chat.db.QueryRow(`SELECT `+callColumns+` FROM direct_calls WHERE
			(caller_id=$1 OR callee_id=$2) AND state IN ('accepted','ringing') AND (expires_at=0 OR expires_at>$3)
			ORDER BY created_at DESC LIMIT 1`, self.ID, self.ID, time.Now().Unix()))
		if errors.Is(err, sql.ErrNoRows) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err != nil {
			writeCallError(w, err)
			return
		}
		peerID := c.caller
		if self.ID == c.caller {
			peerID = c.callee
		}
		peer, err := h.auth.GetUserByID(peerID)
		if err != nil || peer == nil {
			writeCallError(w, errCallMissing)
			return
		}
		httpjson.Write(w, http.StatusOK, c.view(self.ID, peer))
	}
}

func (h *Handlers) changeDirectCall(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action string `json:"action"`
		}
		if err := httpjson.Decode(r, &req); err != nil || req.Action == "" {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid call action")
			return
		}
		self := currentUser(r)
		c, note, err := h.transitionCall(r.PathValue("call"), self.ID, req.Action)
		if err != nil {
			writeCallError(w, err)
			return
		}
		caller, callee, err := h.callUsers(c)
		if err != nil {
			writeCallError(w, err)
			return
		}
		if note != nil || c.state == "accepted" {
			h.publishCall(c, caller, callee, note)
		}
		peer := caller
		if self.ID == c.caller {
			peer = callee
		}
		httpjson.Write(w, http.StatusOK, c.view(self.ID, peer))
	}
}

func (h *Handlers) transitionCall(id string, actor int64, action string) (directCall, *Message, error) {
	tx, err := h.chat.db.Begin()
	if err != nil {
		return directCall{}, nil, err
	}
	defer tx.Rollback()
	c, err := scanDirectCall(tx.QueryRow(`SELECT `+callColumns+` FROM direct_calls WHERE id=$1`, id))
	if err != nil {
		return c, nil, err
	}
	if actor != 0 && actor != c.caller && actor != c.callee {
		return c, nil, errCallMissing
	}
	if c.state != "ringing" && c.state != "accepted" {
		return c, nil, nil
	}

	now := time.Now()
	var state, reason string
	switch {
	case c.state == "ringing" && c.expiresAt <= now.Unix():
		state, reason = "missed", "timeout"
	case c.state == "ringing" && action == "accept" && actor == c.callee:
		_, err := tx.Exec(`UPDATE direct_calls SET state='accepted',answered_at=$1,expires_at=$2 WHERE id=$3`, now.Unix(), now.Add(time.Minute).Unix(), id)
		if err != nil {
			return c, nil, err
		}
		c.state, c.answeredAt = "accepted", sql.NullInt64{Int64: now.Unix(), Valid: true}
		c.expiresAt = now.Add(time.Minute).Unix()
		return c, nil, tx.Commit()
	case c.state == "ringing" && action == "decline" && actor == c.callee:
		state = "declined"
	case c.state == "ringing" && action == "cancel" && actor == c.caller:
		state = "cancelled"
	case c.state == "accepted" && (action == "end" || (action == "expiry" && actor == 0 && c.expiresAt > 0 && c.expiresAt <= now.Unix()) || (action == "restart" && actor == 0)):
		state = "ended"
	default:
		return c, nil, errCallAction
	}
	note, err := h.finalizeCall(tx, &c, state, reason, now)
	if err != nil {
		return c, nil, err
	}
	return c, note, tx.Commit()
}

type callNote struct {
	Type     string `json:"type"`
	State    string `json:"state"`
	Duration int64  `json:"duration"`
}

func isCallNote(text string) bool {
	var note struct {
		Type string `json:"type"`
	}
	return json.Unmarshal([]byte(text), &note) == nil && note.Type == "phone-call"
}

func (c directCall) note() callNote {
	var duration int64
	if c.answeredAt.Valid && c.endedAt.Valid {
		duration = max(0, c.endedAt.Int64-c.answeredAt.Int64)
	}
	return callNote{Type: "phone-call", State: c.state, Duration: duration}
}

func (h *Handlers) finalizeCall(tx *sql.Tx, c *directCall, state, reason string, now time.Time) (*Message, error) {
	c.state, c.reason, c.endedAt = state, reason, sql.NullInt64{Int64: now.Unix(), Valid: true}
	if _, err := tx.Exec(`UPDATE direct_calls SET state=$1,reason=$2,ended_at=$3 WHERE id=$4`, state, reason, c.endedAt.Int64, c.id); err != nil {
		return nil, err
	}
	data, err := json.Marshal(c.note())
	if err != nil {
		return nil, err
	}
	ciphertext, nonce, err := h.cloud.Encrypt(string(data))
	if err != nil {
		return nil, err
	}
	var id int64
	if err := tx.QueryRow(`INSERT INTO messages(chat_id,sender_id,recipient_id,ciphertext,nonce,created_at)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, c.chatID, c.caller, c.callee, ciphertext, nonce, now.Unix()).Scan(&id); err != nil {
		return nil, err
	}
	return &Message{ID: id, ChatID: c.chatID, SenderID: c.caller, RecipientID: c.callee, CreatedAt: now}, nil
}

func (h *Handlers) callUsers(c directCall) (*auth.User, *auth.User, error) {
	caller, err := h.auth.GetUserByID(c.caller)
	if err != nil || caller == nil {
		return nil, nil, errCallMissing
	}
	callee, err := h.auth.GetUserByID(c.callee)
	if err != nil || callee == nil {
		return nil, nil, errCallMissing
	}
	return caller, callee, nil
}

func (h *Handlers) publishCall(c directCall, caller, callee *auth.User, note *Message) {
	h.presence.Push(caller.Username, map[string]any{"type": "direct-call", "call": c.view(caller.ID, callee)})
	if c.state != "busy" {
		h.presence.Push(callee.Username, map[string]any{"type": "direct-call", "call": c.view(callee.ID, caller)})
	}
	if note != nil {
		data, _ := json.Marshal(c.note())
		payload := map[string]any{"type": "chat-message", "chatId": c.chatID, "message": cloudMessageView(note, string(data), caller.Username, callee.Username)}
		h.presence.Push(caller.Username, payload)
		h.presence.Push(callee.Username, payload)
	}
}

// AuthorizeCallRoom reserves the call prefix and limits accepted calls to their two accounts.
func (s *Service) AuthorizeCallRoom(roomCode string, userID int64) (private, allowed bool) {
	id, private := strings.CutPrefix(roomCode, callRoomPrefix)
	if !private {
		return false, true
	}
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM direct_calls WHERE id=$1 AND state='accepted'
		AND (caller_id=$2 OR callee_id=$3) AND (expires_at=0 OR expires_at>$4))`, id, userID, userID, time.Now().Unix()).Scan(&allowed)
	return true, err == nil && allowed
}

func (s *Service) ConnectCallRoom(roomCode string, userID int64) {
	id, private := strings.CutPrefix(roomCode, callRoomPrefix)
	if !private {
		return
	}
	if _, err := s.db.Exec(`UPDATE direct_calls SET expires_at=0 WHERE id=$1 AND state='accepted'
		AND (caller_id=$2 OR callee_id=$3) AND expires_at>$4`, id, userID, userID, time.Now().Unix()); err != nil {
		slog.Error("connect direct call", "error", err)
	}
}

func (h *Handlers) FinishDisconnectedCall(roomCode string, userID int64) {
	id, ok := strings.CutPrefix(roomCode, callRoomPrefix)
	if !ok {
		return
	}
	c, note, err := h.transitionCall(id, userID, "end")
	if err == nil && note != nil {
		if caller, callee, err := h.callUsers(c); err == nil {
			h.publishCall(c, caller, callee, note)
		}
	}
}

func (h *Handlers) StartCallSweeper(ctx context.Context) {
	h.sweepCalls(true)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.sweepCalls(false)
			}
		}
	}()
}

func (h *Handlers) sweepCalls(restart bool) {
	rows, err := h.chat.db.Query(`SELECT id,state FROM direct_calls WHERE state IN ('ringing','accepted') AND
		((expires_at>0 AND expires_at<=$1) OR (state='accepted' AND $2))`, time.Now().Unix(), restart)
	if err != nil {
		slog.Error("list expired calls", "error", err)
		return
	}
	type expiredCall struct{ id, state string }
	var expired []expiredCall
	for rows.Next() {
		var call expiredCall
		if err := rows.Scan(&call.id, &call.state); err != nil {
			break
		}
		expired = append(expired, call)
	}
	rows.Close()
	for _, call := range expired {
		action := "expiry"
		if restart && call.state == "accepted" {
			action = "restart"
		}
		c, note, err := h.transitionCall(call.id, 0, action)
		if err != nil || note == nil {
			continue
		}
		if caller, callee, err := h.callUsers(c); err == nil {
			h.publishCall(c, caller, callee, note)
		}
	}
}
