// The Bot API (H30): a bot account (see auth.CreateBot) can send messages
// to any user and poll for messages sent to it, authenticating with a
// bearer token instead of a session cookie (see requireBot in
// context.go). Deliberately simple long-polling, not webhooks -- getUpdates
// mirrors the Telegram Bot API's simplest mode: pass the last updateId you
// saw back as offset and you get everything newer. A bot conversation is
// otherwise just a normal direct_cloud chat, so it shows up in the human
// side's chat list/UI with zero client changes.
package httpapi

import (
	"net/http"
	"strconv"

	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/chat"
)

func botView(u *auth.User) map[string]any {
	return map[string]any{"id": u.ID, "username": u.Username, "displayName": u.DisplayName, "isBot": true}
}

func (s *Server) handleBotMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, botView(userFromContext(r)))
}

type botSendMessageRequest struct {
	Username string `json:"username"`
	Text     string `json:"text"`
}

func (s *Server) handleBotSendMessage(w http.ResponseWriter, r *http.Request) {
	bot := userFromContext(r)
	var req botSendMessageRequest
	if err := decodeJSON(r, &req); err != nil || req.Username == "" || req.Text == "" {
		writeError(w, http.StatusBadRequest, "invalid request body: username and text are required")
		return
	}
	target, err := s.auth.GetUserByUsername(req.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if target == nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if blocked, err := s.chat.IsBlocked(target.ID, bot.ID); err == nil && blocked {
		writeError(w, http.StatusForbidden, "this user has blocked the bot")
		return
	}

	chatRow, err := s.chat.GetOrCreateDirectChat(bot.ID, target.ID, chat.ChatTypeDirectCloud)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not open chat")
		return
	}
	ciphertext, nonce, err := s.chatCloud.Encrypt(req.Text)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not encrypt message")
		return
	}
	m, err := s.chat.SendMessage(chatRow.ID, bot.ID, target.ID, ciphertext, nonce, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not send message")
		return
	}
	if s.chatPresence != nil {
		s.chatPresence.Push(target.Username, map[string]any{
			"type":       "chat-message",
			"chatId":     chatRow.ID,
			"unarchived": m.UnarchivedFor(target.ID),
			"message": map[string]any{
				"id": m.ID, "chatId": chatRow.ID, "from": bot.Username, "to": target.Username,
				"text": req.Text, "createdAt": m.CreatedAt,
			},
		})
	}
	writeJSON(w, http.StatusCreated, map[string]any{"messageId": m.ID, "chatId": chatRow.ID})
}

func (s *Server) handleBotGetUpdates(w http.ResponseWriter, r *http.Request) {
	bot := userFromContext(r)
	offset, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	limit := 100
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 100 {
		limit = v
	}
	messages, err := s.chat.ListMessagesForRecipientAfter(bot.ID, offset, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	usernames := map[int64]string{}
	updates := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		from, ok := usernames[m.SenderID]
		if !ok {
			u, err := s.auth.GetUserByID(m.SenderID)
			if err != nil || u == nil {
				continue
			}
			from = u.Username
			usernames[m.SenderID] = from
		}
		text, err := s.chatCloud.Decrypt(m.Ciphertext, m.Nonce)
		if err != nil {
			continue
		}
		updates = append(updates, map[string]any{
			"updateId": m.ID, "chatId": m.ChatID, "from": from, "text": text, "createdAt": m.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"updates": updates})
}
