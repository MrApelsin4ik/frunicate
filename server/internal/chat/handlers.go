package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/sync/semaphore"

	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/httpjson"
	"p2pcalls/server/internal/storagequota"
)

type Handlers struct {
	chat              *Service
	auth              *auth.Service
	presence          *Presence
	attachments       *AttachmentStore
	maxAttachmentSz   func() int64
	chunkSz           func() int64
	cloud             *CloudCipher
	cloudBuffers      *semaphore.Weighted
	messageIndex      messageIndex
	canPostConference func(room string, userID int64) (bool, error)
}

func New(chatSvc *Service, authSvc *auth.Service, presence *Presence, attachments *AttachmentStore, maxAttachmentSize func() int64, chunkSize func() int64, cloud *CloudCipher, canPostConference func(string, int64) (bool, error)) *Handlers {
	return &Handlers{chat: chatSvc, auth: authSvc, presence: presence, attachments: attachments, maxAttachmentSz: maxAttachmentSize, chunkSz: chunkSize,
		cloud: cloud, cloudBuffers: semaphore.NewWeighted(cloudBufferBudget), canPostConference: canPostConference}
}

// UserContextFunc mirrors admin.UserContextFunc -- the caller's requireAuth
// middleware attaches the user to the request context, this reads it back
// without a second session lookup.
type UserContextFunc func(r *http.Request) *auth.User

func (h *Handlers) Register(mux *http.ServeMux, requireAuth, requireSocket func(http.HandlerFunc) http.HandlerFunc, currentUser UserContextFunc) {
	mux.HandleFunc("PUT /api/me/public-key", requireAuth(h.setPublicKey(currentUser)))
	mux.HandleFunc("GET /api/chat/contacts", requireAuth(h.listContacts(currentUser)))
	mux.HandleFunc("GET /api/chat/users/search", requireAuth(h.searchUsers(currentUser)))
	mux.HandleFunc("GET /api/chat/users/{username}/common-groups", requireAuth(h.commonGroups(currentUser)))
	mux.HandleFunc("POST /api/chat/contacts", requireAuth(h.addContact(currentUser)))
	mux.HandleFunc("DELETE /api/chat/contacts/{username}", requireAuth(h.removeContact(currentUser)))
	mux.HandleFunc("GET /api/chat/blocked", requireAuth(h.listBlocked(currentUser)))
	mux.HandleFunc("POST /api/chat/blocked/{username}", requireAuth(h.blockUser(currentUser)))
	mux.HandleFunc("DELETE /api/chat/blocked/{username}", requireAuth(h.unblockUser(currentUser)))
	mux.HandleFunc("GET /api/chat/messages/{username}", requireAuth(h.listMessages(currentUser)))
	mux.HandleFunc("POST /api/chat/messages", requireAuth(h.sendMessage(currentUser)))
	mux.HandleFunc("GET /api/chats", requireAuth(h.listChats(currentUser)))
	mux.HandleFunc("POST /api/chats", requireAuth(h.createChat(currentUser)))
	// Not /api/chats/{code}/... -- that collides with /api/chats/{id}/messages
	// (Go's mux considers "conference" vs a numeric {id} at the same path
	// segment ambiguous, since {id} matches any string), hence the separate
	// prefix.
	mux.HandleFunc("GET /api/conference-chats/{code}", requireAuth(h.getConferenceChat(currentUser)))
	mux.HandleFunc("GET /api/chats/saved", requireAuth(h.getSavedChat(currentUser)))
	mux.HandleFunc("POST /api/groups", requireAuth(h.createGroup(currentUser)))
	mux.HandleFunc("POST /api/channels", requireAuth(h.createChannel(currentUser)))
	mux.HandleFunc("GET /api/chats/{id}/members", requireAuth(h.listChatMembers(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/members", requireAuth(h.addChatMember(currentUser)))
	mux.HandleFunc("DELETE /api/chats/{id}/members/{username}", requireAuth(h.removeChatMember(currentUser)))
	mux.HandleFunc("PUT /api/chats/{id}/members/{username}/role", requireAuth(h.setMemberRole(currentUser)))
	mux.HandleFunc("DELETE /api/chats/{id}", requireAuth(h.deleteChat(currentUser)))
	mux.HandleFunc("PATCH /api/chats/{id}/title", requireAuth(h.renameChat(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/clear", requireAuth(h.clearChat(currentUser)))
	mux.HandleFunc("PUT /api/chats/{id}/auto-delete", requireAuth(h.setChatAutoDelete(currentUser)))
	mux.HandleFunc("PUT /api/chats/{id}/background", requireAuth(h.setChatBackground(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/pin", requireAuth(h.pinChat(currentUser)))
	mux.HandleFunc("DELETE /api/chats/{id}/pin", requireAuth(h.unpinChat(currentUser)))
	mux.HandleFunc("PUT /api/chats/pinned-order", requireAuth(h.reorderPinnedChats(currentUser)))
	mux.HandleFunc("PUT /api/chats/{id}/archive", requireAuth(h.archiveChat(currentUser)))
	mux.HandleFunc("PUT /api/chats/{id}/unread", requireAuth(h.markChatUnread(currentUser)))
	mux.HandleFunc("PUT /api/chats/{id}/mute", requireAuth(h.muteChat(currentUser)))
	h.registerStickers(mux, requireAuth, currentUser)
	mux.HandleFunc("GET /api/saved-gifs", requireAuth(h.savedGIFs(currentUser)))
	mux.HandleFunc("POST /api/saved-gifs", requireAuth(h.savedGIFs(currentUser)))
	mux.HandleFunc("GET /api/saved-gifs/{id}", requireAuth(h.savedGIFFile(currentUser)))
	mux.HandleFunc("DELETE /api/saved-gifs/{id}", requireAuth(h.savedGIFFile(currentUser)))
	mux.HandleFunc("GET /api/chats/{id}/topics", requireAuth(h.topics(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/topics", requireAuth(h.topics(currentUser)))
	mux.HandleFunc("PUT /api/chats/{id}/topics/{topic}", requireAuth(h.topics(currentUser)))
	mux.HandleFunc("GET /api/chats/{id}/messages", requireAuth(h.listChatMessages(currentUser)))
	mux.HandleFunc("GET /api/chats/{id}/messages/search", requireAuth(h.searchChatMessages(currentUser)))
	mux.HandleFunc("GET /api/message-search", requireAuth(h.searchAllChatMessages(currentUser)))
	mux.HandleFunc("GET /api/android-media", requireAuth(h.androidMedia(currentUser)))
	mux.HandleFunc("GET /api/me/chat-folders", requireAuth(h.customFolders(currentUser)))
	mux.HandleFunc("PUT /api/me/chat-folders", requireAuth(h.customFolders(currentUser)))
	mux.HandleFunc("GET /api/message-search/secret", requireAuth(h.secretSearchHistory(currentUser)))
	mux.HandleFunc("GET /api/live-location/active", requireAuth(h.activeLiveLocations(currentUser)))
	mux.HandleFunc("GET /api/live-location/devices", requireAuth(h.locationDevices(currentUser)))
	mux.HandleFunc("PUT /api/live-location/devices", requireAuth(h.locationDevices(currentUser)))
	mux.HandleFunc("GET /api/chats/{id}/messages/{msgId}/live-location", requireAuth(h.liveLocationMessage(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/messages/{msgId}/live-location", requireAuth(h.liveLocationMessage(currentUser)))
	mux.HandleFunc("PATCH /api/chats/{id}/messages/{msgId}/live-location", requireAuth(h.liveLocationMessage(currentUser)))
	mux.HandleFunc("PUT /api/chats/{id}/messages/{msgId}/live-location", requireAuth(h.liveLocationMessage(currentUser)))
	mux.HandleFunc("DELETE /api/chats/{id}/messages/{msgId}/live-location", requireAuth(h.liveLocationMessage(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/messages", requireAuth(h.sendChatMessage(currentUser)))
	mux.HandleFunc("PATCH /api/chats/{id}/messages/{msgId}", requireAuth(h.editChatMessage(currentUser)))
	mux.HandleFunc("DELETE /api/chats/{id}/messages/{msgId}", requireAuth(h.deleteChatMessage(currentUser)))
	mux.HandleFunc("GET /api/chats/{id}/pinned", requireAuth(h.listPinnedMessages(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/messages/{msgId}/pin", requireAuth(h.pinChatMessage(currentUser)))
	mux.HandleFunc("DELETE /api/chats/{id}/messages/{msgId}/pin", requireAuth(h.unpinChatMessage(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/messages/{msgId}/view", requireAuth(h.viewChatMessage(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/messages/{msgId}/reactions", requireAuth(h.addReaction(currentUser)))
	mux.HandleFunc("DELETE /api/chats/{id}/messages/{msgId}/reactions/{emoji}", requireAuth(h.removeReaction(currentUser)))
	mux.HandleFunc("GET /api/chats/{id}/messages/{msgId}/interaction", requireAuth(h.getInteractionState(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/messages/{msgId}/poll/vote", requireAuth(h.changeInteraction(currentUser, "poll")))
	mux.HandleFunc("POST /api/chats/{id}/messages/{msgId}/checklist/items", requireAuth(h.appendChecklistItem(currentUser)))
	mux.HandleFunc("POST /api/chats/{id}/messages/{msgId}/checklist/toggle", requireAuth(h.changeInteraction(currentUser, "checklist")))
	mux.HandleFunc("GET /api/chat/attachment-limit", requireAuth(h.getAttachmentLimit))
	mux.HandleFunc("POST /api/chat/attachments", requireAuth(h.uploadAttachment(currentUser)))
	mux.HandleFunc("POST /api/chat/attachments/init", requireAuth(h.initAttachmentUpload(currentUser)))
	mux.HandleFunc("PUT /api/chat/attachments/{id}/chunk", requireAuth(h.uploadAttachmentChunk(currentUser)))
	mux.HandleFunc("DELETE /api/chat/attachments/{id}/upload", requireAuth(h.cancelAttachmentUpload(currentUser)))
	mux.HandleFunc("POST /api/chat/attachments/{id}/complete", requireAuth(h.completeAttachmentUpload(currentUser)))
	mux.HandleFunc("GET /api/chat/attachments/{id}", requireAuth(h.downloadAttachment(currentUser)))
	mux.HandleFunc("GET /api/chat/ws", requireSocket(h.handleWS(currentUser)))
	mux.HandleFunc("POST /api/calls", requireAuth(h.startDirectCall(currentUser)))
	mux.HandleFunc("GET /api/calls/active", requireAuth(h.activeDirectCall(currentUser)))
	mux.HandleFunc("PUT /api/calls/{call}", requireAuth(h.changeDirectCall(currentUser)))
}

type setPublicKeyRequest struct {
	PublicKey string `json:"publicKey"`
}

func (h *Handlers) setPublicKey(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req setPublicKeyRequest
		if err := httpjson.Decode(r, &req); err != nil || req.PublicKey == "" {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		user := currentUser(r)
		if err := h.auth.SetPublicKey(user.ID, req.PublicKey); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not save public key")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// jsonArrayOrEmpty mirrors httpapi.jsonRawArrayOrEmpty -- separate copy
// since this package doesn't import httpapi (and shouldn't, to avoid a
// cycle: httpapi already imports chat).
func jsonArrayOrEmpty(raw string) json.RawMessage {
	if raw == "" || !json.Valid([]byte(raw)) {
		return json.RawMessage("[]")
	}
	return json.RawMessage(raw)
}

func contactView(u *auth.User, unreadCount int, online bool) map[string]any {
	return map[string]any{
		"username":    u.Username,
		"displayName": u.DisplayName,
		"avatar":      u.Avatar,
		"avatars":     jsonArrayOrEmpty(u.AvatarsJSON),
		"publicKey":   u.PublicKey,
		"unreadCount": unreadCount,
		"isBot":       u.IsBot,
		"bio":         u.Bio,
		// Binary online/offline only (first iteration -- see presence.go: no
		// "last seen", no users.last_seen column, deliberately, to avoid the
		// userColumns/scanUser/Authenticate/UserForSession triple-edit trap).
		// Client hides this for bots/self-chat regardless of the value here.
		"online": online,
	}
}

func (h *Handlers) listContacts(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		users, err := h.auth.ListUsers()
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		contactIDs, err := h.chat.ListContactIDs(self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		unread, err := h.chat.UnreadCounts(self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		online := h.presence.OnlineUsernames()
		views := make([]map[string]any, 0, len(contactIDs))
		for _, u := range users {
			if !contactIDs[u.ID] {
				continue
			}
			_, isOnline := online[u.Username]
			views = append(views, contactView(u, unread[u.ID], isOnline))
		}
		httpjson.Write(w, http.StatusOK, views)
	}
}

type addContactRequest struct {
	Username string `json:"username"`
}

func (h *Handlers) addContact(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req addContactRequest
		if err := httpjson.Decode(r, &req); err != nil || req.Username == "" {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		self := currentUser(r)
		if req.Username == self.Username {
			httpjson.WriteError(w, http.StatusBadRequest, "cannot add yourself")
			return
		}
		target, err := h.auth.GetUserByUsername(req.Username)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if target == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}
		if err := h.chat.AddContact(self.ID, target.ID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not add contact")
			return
		}
		unread, err := h.chat.UnreadCounts(self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		httpjson.Write(w, http.StatusCreated, contactView(target, unread[target.ID], h.presence.IsOnline(target.Username)))
	}
}

func userSearchView(u *auth.User) map[string]any {
	return map[string]any{
		"username":    u.Username,
		"displayName": u.DisplayName,
		"avatar":      u.Avatar,
		"isBot":       u.IsBot,
	}
}

// searchUsers backs the "add contact" search box (O: search/add by display
// name as well as username, not username-only exact match). A blank or very
// short query returns nothing rather than dumping the whole user table.
func (h *Handlers) searchUsers(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if len(q) < 2 {
			httpjson.Write(w, http.StatusOK, []map[string]any{})
			return
		}
		self := currentUser(r)
		users, err := h.auth.SearchUsers(q, self.ID, 20)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		views := make([]map[string]any, 0, len(users))
		for _, u := range users {
			views = append(views, userSearchView(u))
		}
		httpjson.Write(w, http.StatusOK, views)
	}
}

// AA: "common groups" tab in the profile viewer -- every group/channel
// both accounts belong to.
func (h *Handlers) commonGroups(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		target, err := h.auth.GetUserByUsername(r.PathValue("username"))
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if target == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}
		chats, err := h.chat.CommonGroups(self.ID, target.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		views := make([]map[string]any, 0, len(chats))
		for _, c := range chats {
			views = append(views, chatView(c))
		}
		httpjson.Write(w, http.StatusOK, views)
	}
}

func (h *Handlers) removeContact(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		target, err := h.auth.GetUserByUsername(r.PathValue("username"))
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if target == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}
		if err := h.chat.RemoveContact(self.ID, target.ID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not remove contact")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// listBlocked returns the usernames the caller has blocked.
func (h *Handlers) listBlocked(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		ids, err := h.chat.ListBlockedIDs(self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		usernames := make([]string, 0, len(ids))
		for _, id := range ids {
			u, err := h.auth.GetUserByID(id)
			if err == nil && u != nil {
				usernames = append(usernames, u.Username)
			}
		}
		httpjson.Write(w, http.StatusOK, usernames)
	}
}

func (h *Handlers) blockUser(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		target, err := h.auth.GetUserByUsername(r.PathValue("username"))
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if target == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}
		if target.ID == self.ID {
			httpjson.WriteError(w, http.StatusBadRequest, "cannot block yourself")
			return
		}
		if err := h.chat.BlockUser(self.ID, target.ID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not block user")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) unblockUser(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		target, err := h.auth.GetUserByUsername(r.PathValue("username"))
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if target == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}
		if err := h.chat.UnblockUser(self.ID, target.ID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not unblock user")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func messageView(m *Message, senderUsername, recipientUsername string) map[string]any {
	return map[string]any{
		"id":         m.ID,
		"from":       senderUsername,
		"to":         recipientUsername,
		"ciphertext": m.Ciphertext,
		"nonce":      m.Nonce,
		"createdAt":  m.CreatedAt,
	}
}

// listMessages/sendMessage (username-addressed) are the original secret-chat
// endpoints, predating chats as an entity -- kept as-is so the existing
// frontend E2E flow needs no changes. Internally they now just address the
// direct_secret chat for that pair, auto-created on first message exactly
// like before.
func (h *Handlers) listMessages(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		other, err := h.auth.GetUserByUsername(r.PathValue("username"))
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if other == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}

		var beforeID int64
		if v := r.URL.Query().Get("before"); v != "" {
			beforeID, _ = strconv.ParseInt(v, 10, 64)
		}
		limit := 50
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
				limit = n
			}
		}

		messages, err := h.chat.ListMessages(self.ID, other.ID, beforeID, limit)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if err := h.chat.MarkRead(self.ID, other.ID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}

		views := make([]map[string]any, len(messages))
		for i, m := range messages {
			from, to := other.Username, self.Username
			if m.SenderID == self.ID {
				from, to = self.Username, other.Username
			}
			views[i] = messageView(m, from, to)
		}
		httpjson.Write(w, http.StatusOK, views)
	}
}

type sendMessageRequest struct {
	To         string `json:"to"`
	Ciphertext string `json:"ciphertext"`
	Nonce      string `json:"nonce"`
}

func (h *Handlers) sendMessage(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req sendMessageRequest
		if err := httpjson.Decode(r, &req); err != nil || req.To == "" || req.Ciphertext == "" || req.Nonce == "" {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		self := currentUser(r)
		if req.To == self.Username {
			httpjson.WriteError(w, http.StatusBadRequest, "cannot message yourself")
			return
		}
		recipient, err := h.auth.GetUserByUsername(req.To)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if recipient == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}
		if blocked, err := h.chat.IsBlocked(recipient.ID, self.ID); err == nil && blocked {
			httpjson.WriteError(w, http.StatusForbidden, "you have been blocked by this user")
			return
		}

		chat, err := h.openDirectChat(self, recipient, ChatTypeDirectSecret)
		if errors.Is(err, errSecretChatContactsOnly) {
			httpjson.WriteError(w, http.StatusForbidden, "Пользователь принимает новые секретные чаты только от своих контактов")
			return
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not open chat")
			return
		}
		m, err := h.chat.SendMessage(chat.ID, self.ID, recipient.ID, req.Ciphertext, req.Nonce, 0)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not send message")
			return
		}

		view := messageView(m, self.Username, recipient.Username)
		h.presence.Push(recipient.Username, map[string]any{"type": "message", "chatId": chat.ID, "unarchived": m.UnarchivedFor(recipient.ID), "message": view})
		httpjson.Write(w, http.StatusCreated, view)
	}
}

func chatView(c *Chat) map[string]any {
	return map[string]any{
		"id":                 c.ID,
		"type":               c.Type,
		"title":              c.Title,
		"conferenceRoomCode": c.ConferenceRoomCode,
		"createdAt":          c.CreatedAt,
		"autoDeleteSeconds":  c.AutoDeleteSeconds,
		"background":         c.Background,
	}
}

// listChats returns every chat the user belongs to, each annotated with the
// other member's info (for direct chats) and unread count. Group/conference
// chats don't exist yet (later phases) so "peer" is always populated here.
func (h *Handlers) listChats(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		chats, err := h.chat.ListChatsForUser(self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		unread, err := h.chat.UnreadCountsByChat(self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		sidebar, err := h.chat.sidebarChats(self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}

		online := h.presence.OnlineUsernames()
		topicLists, err := h.chat.topicLists(self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not load topics")
			return
		}
		views := make([]map[string]any, 0, len(chats))
		for _, c := range chats {
			view := chatView(c)
			view["unreadCount"] = unread[c.ID]
			if topics := topicLists[c.ID]; len(topics) > 0 {
				count := 0
				for _, topic := range topics {
					count += topic.Unread
				}
				view["topicsEnabled"] = true
				view["unreadCount"] = count
			}
			if c.Type == ChatTypeGroup || c.Type == ChatTypeConference {
				if role, err := h.chat.MemberRole(c.ID, self.ID); err == nil {
					view["role"] = role
				}
			}
			if entry := sidebar[c.ID]; entry != nil {
				if entry.pinOrder.Valid {
					view["pinOrder"] = entry.pinOrder.Int64
				}
				if entry.archived {
					view["archived"] = true
				}
				if entry.markedUnread {
					view["markedUnread"] = true
				}
				if entry.mutedUntil.Valid {
					view["mutedUntil"] = entry.mutedUntil.Int64
				}
				if len(entry.folders) > 0 {
					view["folderPins"] = entry.folders
				}
			}
			if c.Type == ChatTypeChannel {
				if role, err := h.chat.MemberRole(c.ID, self.ID); err == nil {
					view["role"] = role
				}
			}
			if c.Type == ChatTypeDirectCloud || c.Type == ChatTypeDirectSecret {
				otherID, err := h.chat.OtherDirectMember(c.ID, self.ID)
				if err != nil {
					continue
				}
				other, err := h.auth.GetUserByID(otherID)
				if err != nil || other == nil {
					continue
				}
				_, isOnline := online[other.Username]
				view["peer"] = map[string]any{
					"username":    other.Username,
					"displayName": other.DisplayName,
					"avatar":      other.Avatar,
					"avatars":     jsonArrayOrEmpty(other.AvatarsJSON),
					"publicKey":   other.PublicKey,
					"isBot":       other.IsBot,
					"bio":         other.Bio,
					"online":      isOnline,
				}
			}
			if preview := h.lastMessagePreview(c.ID, c.Type); preview != nil {
				view["lastMessage"] = preview
			}
			views = append(views, view)
		}
		httpjson.Write(w, http.StatusOK, views)
	}
}

func (h *Handlers) lastMessagePreview(chatID int64, chatType string) map[string]any {
	last, err := h.chat.GetLastMessage(chatID)
	if err != nil || last == nil {
		return nil
	}

	var from string
	if u, err := h.auth.GetUserByID(last.SenderID); err == nil && u != nil {
		from = u.Username
	}
	preview := map[string]any{
		"id":        last.ID,
		"from":      from,
		"createdAt": last.CreatedAt,
	}
	if limited, err := h.chat.IsViewLimited(last.ID); limited || err != nil {
		preview["viewLimited"] = true
	} else if isServerEncrypted(chatType) {
		if pt, err := h.cloud.Decrypt(last.Ciphertext, last.Nonce); err == nil {
			if chatType == ChatTypeService {
				pt = serviceOTPText(pt, last.CreatedAt, true)
			}
			preview["text"] = pt
		}
	} else {
		preview["ciphertext"] = last.Ciphertext
		preview["nonce"] = last.Nonce
	}
	return preview
}

type createChatRequest struct {
	Username string `json:"username"`
	Type     string `json:"type"`
}

func (h *Handlers) openDirectChat(sender, recipient *auth.User, chatType string) (*Chat, error) {
	allowCreate := true
	if chatType == ChatTypeDirectSecret {
		var settings struct {
			SecretChatsContactsOnly *bool `json:"secretChatsContactsOnly"`
		}
		if json.Unmarshal([]byte(recipient.SettingsJSON), &settings) != nil ||
			settings.SecretChatsContactsOnly == nil || *settings.SecretChatsContactsOnly {
			contacts, err := h.chat.ListContactIDs(recipient.ID)
			if err != nil {
				return nil, err
			}
			allowCreate = contacts[sender.ID]
		}
	}
	return h.chat.openDirectChat(sender.ID, recipient.ID, chatType, allowCreate)
}

func (h *Handlers) createChat(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createChatRequest
		if err := httpjson.Decode(r, &req); err != nil || req.Username == "" {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if req.Type != ChatTypeDirectCloud && req.Type != ChatTypeDirectSecret {
			httpjson.WriteError(w, http.StatusBadRequest, "type must be direct_cloud or direct_secret")
			return
		}
		self := currentUser(r)
		if req.Username == self.Username {
			httpjson.WriteError(w, http.StatusBadRequest, "cannot chat with yourself")
			return
		}
		target, err := h.auth.GetUserByUsername(req.Username)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if target == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}
		// Starting a chat no longer implies adding a contact (O/contact
		// restructuring) -- those are separate actions now: you can open a
		// chat with anyone found via search, and "add to contacts" is an
		// explicit opt-in (the chat-header banner or the profile modal).
		chat, err := h.openDirectChat(self, target, req.Type)
		if errors.Is(err, errSecretChatContactsOnly) {
			httpjson.WriteError(w, http.StatusForbidden, "Пользователь принимает новые секретные чаты только от своих контактов")
			return
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not open chat")
			return
		}
		view := chatView(chat)
		view["peer"] = map[string]any{
			"username":    target.Username,
			"displayName": target.DisplayName,
			"avatar":      target.Avatar,
			"avatars":     jsonArrayOrEmpty(target.AvatarsJSON),
			"publicKey":   target.PublicKey,
			"isBot":       target.IsBot,
			"bio":         target.Bio,
			"online":      h.presence.IsOnline(target.Username),
		}
		httpjson.Write(w, http.StatusCreated, view)
	}
}

// getConferenceChat reads the chat for a participant already admitted by signaling.
func (h *Handlers) getConferenceChat(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		code := r.PathValue("code")
		if code == "" || strings.HasPrefix(code, callRoomPrefix) {
			httpjson.WriteError(w, http.StatusBadRequest, "missing room code")
			return
		}
		chatRow, err := h.chat.ConferenceChat(code)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not open conference chat")
			return
		}
		if chatRow == nil {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		role, err := h.chat.MemberRole(chatRow.ID, currentUser(r).ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not open conference chat")
			return
		}
		if role == "" {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		view := chatView(chatRow)
		view["role"] = role
		httpjson.Write(w, http.StatusOK, view)
	}
}

// getSavedChat returns (creating on first use) the caller's "Избранное"
// self-chat -- a single-member chat used to store notes/files for later.
func (h *Handlers) getSavedChat(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		chatRow, err := h.chat.GetOrCreateSavedChat(self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not open saved chat")
			return
		}
		httpjson.Write(w, http.StatusOK, chatView(chatRow))
	}
}

type createGroupRequest struct {
	Title     string   `json:"title"`
	Usernames []string `json:"usernames"`
}

// createGroup makes a new group chat, the creator as owner plus whichever
// of req.Usernames resolve to real accounts as members. Every added member
// is pushed a "chat-created" notification so their chat list picks up the
// group without a manual refresh.
func (h *Handlers) createGroup(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createGroupRequest
		if err := httpjson.Decode(r, &req); err != nil || req.Title == "" {
			httpjson.WriteError(w, http.StatusBadRequest, "title is required")
			return
		}
		self := currentUser(r)

		var members []*auth.User
		for _, uname := range req.Usernames {
			if uname == self.Username {
				continue
			}
			u, err := h.auth.GetUserByUsername(uname)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			if u == nil {
				httpjson.WriteError(w, http.StatusNotFound, "user not found: "+uname)
				return
			}
			members = append(members, u)
		}
		memberIDs := make([]int64, len(members))
		for i, u := range members {
			memberIDs[i] = u.ID
		}

		chatRow, err := h.chat.CreateGroup(req.Title, self.ID, memberIDs)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not create group")
			return
		}

		view := chatView(chatRow)
		for _, u := range members {
			h.presence.Push(u.Username, map[string]any{"type": "chat-created", "chat": view})
		}
		view["role"] = "owner"
		httpjson.Write(w, http.StatusCreated, view)
	}
}

// createChannel is createGroup's twin (H11): same request shape, but
// subscribers start read-only (see ChatTypeChannel) instead of full peers.
func (h *Handlers) createChannel(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createGroupRequest
		if err := httpjson.Decode(r, &req); err != nil || req.Title == "" {
			httpjson.WriteError(w, http.StatusBadRequest, "title is required")
			return
		}
		self := currentUser(r)

		var members []*auth.User
		for _, uname := range req.Usernames {
			if uname == self.Username {
				continue
			}
			u, err := h.auth.GetUserByUsername(uname)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			if u == nil {
				httpjson.WriteError(w, http.StatusNotFound, "user not found: "+uname)
				return
			}
			members = append(members, u)
		}
		memberIDs := make([]int64, len(members))
		for i, u := range members {
			memberIDs[i] = u.ID
		}

		chatRow, err := h.chat.CreateChannel(req.Title, self.ID, memberIDs)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not create channel")
			return
		}

		view := chatView(chatRow)
		for _, u := range members {
			h.presence.Push(u.Username, map[string]any{"type": "chat-created", "chat": view})
		}
		httpjson.Write(w, http.StatusCreated, view)
	}
}

type setMemberRoleRequest struct {
	Role string `json:"role"`
}

// setMemberRole promotes/demotes a channel subscriber between 'member' and
// 'admin' -- only the channel's owner can do this, and the owner's own row
// is never a valid target (ownership doesn't transfer through this path).
func (h *Handlers) setMemberRole(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		chatRow, err := h.chat.GetChat(chatID)
		if err != nil || chatRow == nil {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		if chatRow.Type != ChatTypeChannel {
			httpjson.WriteError(w, http.StatusBadRequest, "roles only apply to channel chats")
			return
		}
		selfRole, err := h.chat.MemberRole(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if selfRole != "owner" {
			httpjson.WriteError(w, http.StatusForbidden, "only the owner can change roles")
			return
		}

		var req setMemberRoleRequest
		if err := httpjson.Decode(r, &req); err != nil || (req.Role != "admin" && req.Role != "member") {
			httpjson.WriteError(w, http.StatusBadRequest, "role must be admin or member")
			return
		}

		target, err := h.auth.GetUserByUsername(r.PathValue("username"))
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if target == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}
		targetRole, err := h.chat.MemberRole(chatID, target.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if targetRole == "" {
			httpjson.WriteError(w, http.StatusNotFound, "user is not a member of this channel")
			return
		}
		if targetRole == "owner" {
			httpjson.WriteError(w, http.StatusBadRequest, "cannot change the owner's role")
			return
		}

		if err := h.chat.SetMemberRole(chatID, target.ID, req.Role); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not update role")
			return
		}
		h.presence.Push(target.Username, map[string]any{"type": "chat-member-role-changed", "chatId": chatID})
		httpjson.Write(w, http.StatusOK, memberView(target, req.Role))
	}
}

func memberView(u *auth.User, role string) map[string]any {
	return map[string]any{
		"username":    u.Username,
		"displayName": u.DisplayName,
		"avatar":      u.Avatar,
		"avatars":     jsonArrayOrEmpty(u.AvatarsJSON),
		"role":        role,
	}
}

func (h *Handlers) listChatMembers(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}

		members, err := h.chat.ListMembers(chatID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		views := make([]map[string]any, 0, len(members))
		for _, m := range members {
			u, err := h.auth.GetUserByID(m.UserID)
			if err != nil || u == nil {
				continue
			}
			views = append(views, memberView(u, m.Role))
		}
		httpjson.Write(w, http.StatusOK, views)
	}
}

type addChatMemberRequest struct {
	Username string `json:"username"`
}

func (h *Handlers) addChatMember(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		chatRow, err := h.chat.GetChat(chatID)
		if err != nil || chatRow == nil {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		if chatRow.Type != ChatTypeGroup && chatRow.Type != ChatTypeChannel {
			httpjson.WriteError(w, http.StatusBadRequest, "can only add members to a group or channel chat")
			return
		}
		if chatRow.Type == ChatTypeChannel {
			role, err := h.chat.MemberRole(chatID, self.ID)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			if role != "owner" && role != "admin" {
				httpjson.WriteError(w, http.StatusForbidden, "only channel admins can add subscribers")
				return
			}
		}

		var req addChatMemberRequest
		if err := httpjson.Decode(r, &req); err != nil || req.Username == "" {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		target, err := h.auth.GetUserByUsername(req.Username)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if target == nil {
			httpjson.WriteError(w, http.StatusNotFound, "user not found")
			return
		}
		if err := h.chat.EnsureChatMember(chatID, target.ID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not add member")
			return
		}
		h.presence.Push(target.Username, map[string]any{"type": "chat-created", "chat": chatView(chatRow)})
		httpjson.Write(w, http.StatusCreated, memberView(target, "member"))
	}
}

// removeChatMember doubles as "leave group" when username is the caller's
// own -- anyone can remove themselves, but only the owner can remove
// someone else.
func (h *Handlers) removeChatMember(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}

		targetUsername := r.PathValue("username")
		target := self
		if targetUsername != self.Username {
			t, err := h.auth.GetUserByUsername(targetUsername)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			if t == nil {
				httpjson.WriteError(w, http.StatusNotFound, "user not found")
				return
			}
			members, err := h.chat.ListMembers(chatID)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			isOwner := false
			for _, m := range members {
				if m.UserID == self.ID && m.Role == "owner" {
					isOwner = true
				}
			}
			if !isOwner {
				httpjson.WriteError(w, http.StatusForbidden, "only the owner can remove other members")
				return
			}
			target = t
		}

		if err := h.chat.RemoveChatMember(chatID, target.ID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not remove member")
			return
		}
		h.presence.Push(target.Username, map[string]any{"type": "chat-deleted", "chatId": chatID})
		w.WriteHeader(http.StatusNoContent)
	}
}

// cloudMessageView decrypts a cloud message server-side and returns
// plaintext directly -- there's no client-side crypto for cloud chats, so
// there's no reason to hand back ciphertext/nonce the client can't do
// anything with.
func viewOnceView(v *ViewOnce) map[string]any {
	out := map[string]any{"views": v.Views, "unavailable": v.unavailable(time.Now())}
	if v.MaxViews != nil {
		out["maxViews"] = *v.MaxViews
	}
	if v.Seconds != nil {
		out["seconds"] = *v.Seconds
	}
	if v.FirstViewedAt != nil {
		out["firstViewedAt"] = v.FirstViewedAt.Unix()
	}
	return out
}

// A recipient gets the policy on the timeline and the payload only on open.
func limitedMessagePreview(view map[string]any) map[string]any {
	preview := make(map[string]any, len(view))
	for key, value := range view {
		switch key {
		case "text", "ciphertext", "nonce":
		default:
			preview[key] = value
		}
	}
	return preview
}

func serviceOTPText(plaintext string, createdAt time.Time, preview bool) string {
	var payload struct {
		Type      string `json:"type"`
		Text      string `json:"text"`
		ExpiresAt int64  `json:"expiresAt"`
	}
	if json.Unmarshal([]byte(plaintext), &payload) != nil {
		return plaintext
	}
	if payload.Type == "system" && strings.HasPrefix(payload.Text, "Frunicate: код входа\n") {
		payload.Type = "service-otp"
		payload.ExpiresAt = createdAt.Add(5 * time.Minute).UnixMilli()
	}
	if payload.Type != "service-otp" {
		return plaintext
	}
	if preview {
		payload.Text = "Код входа в Frunicate"
	} else if payload.ExpiresAt <= time.Now().UnixMilli() {
		payload.Text = "Срок действия кода входа истёк"
	}
	data, _ := json.Marshal(payload)
	return string(data)
}

func cloudMessageView(m *Message, plaintext, senderUsername, recipientUsername string) map[string]any {
	view := map[string]any{
		"id":        m.ID,
		"chatId":    m.ChatID,
		"from":      senderUsername,
		"to":        recipientUsername,
		"text":      plaintext,
		"createdAt": m.CreatedAt,
		"editedAt":  m.EditedAt,
		"deletedAt": m.DeletedAt,
		"replyToId": m.ReplyToID,
	}
	if m.TopicID > 0 {
		view["topicId"] = m.TopicID
	}
	return view
}

func secretMessageView(m *Message, senderUsername, recipientUsername string) map[string]any {
	return map[string]any{
		"id":         m.ID,
		"chatId":     m.ChatID,
		"from":       senderUsername,
		"to":         recipientUsername,
		"ciphertext": m.Ciphertext,
		"nonce":      m.Nonce,
		"createdAt":  m.CreatedAt,
		"editedAt":   m.EditedAt,
		"deletedAt":  m.DeletedAt,
		"replyToId":  m.ReplyToID,
	}
}

// isServerEncrypted reports whether chatType's messages are encrypted at
// rest by the server (CloudCipher) rather than end-to-end by the client.
// direct_secret is the only E2E type -- conference and group chats involve
// more than two parties, so there's no single peer to E2E-encrypt against
// and they're server-encrypted like a cloud direct chat.
func isServerEncrypted(chatType string) bool {
	return chatType == ChatTypeDirectCloud || chatType == ChatTypeConference || chatType == ChatTypeGroup || chatType == ChatTypeSaved || chatType == ChatTypeChannel || chatType == ChatTypeService
}

func (h *Handlers) chatMessageView(chat *Chat, m *Message, senderUsername, recipientUsername string) (map[string]any, error) {
	if isServerEncrypted(chat.Type) {
		plaintext, err := h.cloud.Decrypt(m.Ciphertext, m.Nonce)
		if err != nil {
			// A single malformed/legacy row (bad nonce, corrupt ciphertext)
			// must not 500 the whole chat's message list -- render it as an
			// undecryptable placeholder instead, same idea as the client's
			// own "не удалось расшифровать" fallback for E2E messages.
			return cloudMessageView(m, "⚠ не удалось расшифровать", senderUsername, recipientUsername), nil
		}
		if chat.Type == ChatTypeService {
			plaintext = serviceOTPText(plaintext, m.CreatedAt, false)
		}
		return cloudMessageView(m, plaintext, senderUsername, recipientUsername), nil
	}
	return secretMessageView(m, senderUsername, recipientUsername), nil
}

// messagesToViews resolves from/to usernames for each message and builds
// its view -- shared between listChatMessages and listPinnedMessages so the
// N-party-vs-direct branching (see isServerEncrypted's doc comment for why
// N-party chats don't have a single "other" member) only lives in one place.
// reactionView is what a message's "reactions" field is built from: one
// entry per emoji used on that message, with every username that used it
// (not per-reaction rows -- the frontend wants "who reacted 👍", not a flat
// list it has to group itself).
type reactionEntry struct {
	Emoji     string   `json:"emoji"`
	Usernames []string `json:"usernames"`
}

func (h *Handlers) messagesToViews(chatRow *Chat, self *auth.User, messages []*Message) ([]map[string]any, error) {
	views := make([]map[string]any, 0, len(messages))
	if len(messages) == 0 {
		return views, nil
	}
	ids := make([]int64, len(messages))
	for i, message := range messages {
		ids[i] = message.ID
	}
	// A single SQLite parameter also supports pinned lists larger than a page.
	encodedIDs, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	pageIDs := string(encodedIDs)
	usernames := map[int64]string{self.ID: self.Username}
	resolve := func(userID int64) string {
		if name, ok := usernames[userID]; ok {
			return name
		}
		u, err := h.auth.GetUserByID(userID)
		if err != nil || u == nil {
			return ""
		}
		usernames[userID] = u.Username
		return u.Username
	}

	reactionsByMessage, err := h.chat.listMessageReactions(pageIDs)
	if err != nil {
		return nil, err
	}
	attachReactions := func(view map[string]any, messageID int64) {
		raw := reactionsByMessage[messageID]
		if len(raw) == 0 {
			return
		}
		byEmoji := make(map[string][]string)
		var order []string
		for _, r := range raw {
			name := resolve(r.UserID)
			if name == "" {
				continue
			}
			if _, ok := byEmoji[r.Emoji]; !ok {
				order = append(order, r.Emoji)
			}
			byEmoji[r.Emoji] = append(byEmoji[r.Emoji], name)
		}
		entries := make([]reactionEntry, 0, len(order))
		for _, emoji := range order {
			entries = append(entries, reactionEntry{Emoji: emoji, Usernames: byEmoji[emoji]})
		}
		view["reactions"] = entries
	}

	pollVotesByMessage, err := h.chat.listMessagePollVotes(pageIDs)
	if err != nil {
		return nil, err
	}
	checklistByMessage, err := h.chat.listMessageChecklistState(pageIDs)
	if err != nil {
		return nil, err
	}
	policies, err := loadMessageInteractions(h.chat.db, pageIDs)
	if err != nil {
		return nil, err
	}
	people := make(map[int64]interactionPerson)
	attachInteraction := func(view map[string]any, m *Message) {
		p := policies[m.ID]
		if p == nil && isServerEncrypted(chatRow.Type) {
			if text, ok := view["text"].(string); ok {
				p = cloudInteraction(text, nil)
				if p != nil {
					p.owner = m.SenderID
				}
			}
		}
		access, root, err := interactionAccess(h.chat.db, m.ID, p, self.ID)
		if err != nil {
			return
		}
		if p != nil && p.Kind == "checklist" && !p.Forwarded {
			if additions, err := h.checklistAdditions(m.ID); err == nil && len(additions) > 0 {
				view["checklistAdditions"] = additions
			}
		}
		if root == 0 {
			h.attachInteractionState(view, self, access, nil, nil, people)
		} else {
			h.attachInteractionState(view, self, access, pollVotesByMessage[m.ID], checklistByMessage[m.ID], people)
		}
	}

	viewOnceByMessage, err := h.chat.listMessageViewOnce(pageIDs, self.ID)
	if err != nil {
		return nil, err
	}
	attachViewOnce := func(view map[string]any, m *Message) map[string]any {
		if v := viewOnceByMessage[m.ID]; v != nil {
			view["viewOnce"] = viewOnceView(v)
			if m.SenderID != self.ID {
				return limitedMessagePreview(view)
			}
		}
		return view
	}

	if chatRow.Type != ChatTypeDirectCloud && chatRow.Type != ChatTypeDirectSecret {
		for _, m := range messages {
			from := resolve(m.SenderID)
			if from == "" {
				continue
			}
			view, err := h.chatMessageView(chatRow, m, from, "")
			if err != nil {
				continue
			}
			attachReactions(view, m.ID)
			attachInteraction(view, m)
			views = append(views, attachViewOnce(view, m))
		}
		return views, nil
	}

	otherID, err := h.chat.OtherDirectMember(chatRow.ID, self.ID)
	if err != nil {
		return nil, err
	}
	other, err := h.auth.GetUserByID(otherID)
	if err != nil || other == nil {
		return nil, fmt.Errorf("resolve other member")
	}
	usernames[other.ID] = other.Username
	for _, m := range messages {
		from, to := other.Username, self.Username
		if m.SenderID == self.ID {
			from, to = self.Username, other.Username
		}
		view, err := h.chatMessageView(chatRow, m, from, to)
		if err != nil {
			continue
		}
		attachReactions(view, m.ID)
		attachInteraction(view, m)
		views = append(views, attachViewOnce(view, m))
	}
	return views, nil
}

func (h *Handlers) listChatMessages(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		chatRow, err := h.chat.GetChat(chatID)
		if err != nil || chatRow == nil {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}

		var beforeID int64
		if v := r.URL.Query().Get("before"); v != "" {
			beforeID, _ = strconv.ParseInt(v, 10, 64)
		}
		limit := 50
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
				limit = n
			}
		}

		topicID, ok := h.scopedTopic(w, r, chatID)
		if !ok {
			return
		}
		messages, err := h.chat.ListMessagesByChat(chatID, beforeID, limit, topicID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if r.URL.Query().Get("peek") != "1" {
			if topicID == 0 && beforeID == 0 {
				err = h.chat.MarkReadByChat(chatID, self.ID)
			} else if topicID != 0 && r.URL.Query().Get("topic") == "" && beforeID == 0 && len(messages) > 0 {
				err = h.chat.readTopic(chatID, topicID, self.ID, messages[len(messages)-1].ID)
			}
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not mark messages read")
			return
		}

		views, err := h.messagesToViews(chatRow, self, messages)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		httpjson.Write(w, http.StatusOK, views)
	}
}

func (h *Handlers) searchChatMessages(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		chatRow, err := h.chat.GetChat(chatID)
		if err != nil || chatRow == nil {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		if !isServerEncrypted(chatRow.Type) {
			httpjson.WriteError(w, http.StatusBadRequest, "search not available for end-to-end encrypted chats")
			return
		}

		q := normalizeSearchText(r.URL.Query().Get("q"))
		if q == "" || len([]rune(q)) > 200 {
			httpjson.Write(w, http.StatusOK, []map[string]any{})
			return
		}

		topicID, ok := h.scopedTopic(w, r, chatID)
		if !ok {
			return
		}
		hits, err := h.indexedMessageSearch(r.Context(), self.ID, q, messageSearchScope{chatID: chatID, topicID: topicID})
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not search messages")
			return
		}
		matched := make([]*Message, 0, len(hits))
		for _, hit := range hits {
			m, err := h.chat.GetMessage(hit.ID)
			if err == nil && m != nil && m.ChatID == chatID && m.DeletedAt == nil {
				matched = append(matched, m)
			}
		}

		views, err := h.messagesToViews(chatRow, self, matched)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		httpjson.Write(w, http.StatusOK, views)
	}
}

func (h *Handlers) listPinnedMessages(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		chatRow, err := h.chat.GetChat(chatID)
		if err != nil || chatRow == nil {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		topicID, ok := h.scopedTopic(w, r, chatID)
		if !ok {
			return
		}
		messages, err := h.chat.ListPinnedMessages(chatID, self.ID, topicID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		views, err := h.messagesToViews(chatRow, self, messages)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		personalPins := make(map[int64]bool, len(messages))
		for _, message := range messages {
			personalPins[message.ID] = message.PinnedAt == nil
		}
		for _, view := range views {
			if id, ok := view["id"].(int64); ok {
				view["personalPin"] = personalPins[id]
			}
		}
		httpjson.Write(w, http.StatusOK, views)
	}
}

// setPinned is shared by pinChatMessage/unpinChatMessage -- same
// membership/lookup dance, differing only in which Service method flips
// pinned_at and which push event type gets broadcast.
func (h *Handlers) setPinned(currentUser UserContextFunc, pin bool, pushType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		msgID, err := strconv.ParseInt(r.PathValue("msgId"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid message id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		m, err := h.chat.GetMessage(msgID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if m == nil || m.ChatID != chatID {
			httpjson.WriteError(w, http.StatusNotFound, "message not found")
			return
		}
		personal := r.URL.Query().Get("scope") == "me"
		if personal {
			err = h.chat.SetPersonalMessagePin(self.ID, msgID, pin)
		} else if pin {
			err = h.chat.PinMessage(msgID)
		} else {
			err = h.chat.UnpinMessage(msgID)
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not update pin")
			return
		}
		if personal {
			h.presence.Push(self.Username, map[string]any{"type": pushType, "chatId": chatID, "messageId": msgID})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if memberIDs, err := h.chat.MembersExcept(chatID, self.ID); err == nil {
			for _, uid := range memberIDs {
				if member, err := h.auth.GetUserByID(uid); err == nil && member != nil {
					h.presence.Push(member.Username, map[string]any{"type": pushType, "chatId": chatID, "messageId": msgID})
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) pinChatMessage(currentUser UserContextFunc) http.HandlerFunc {
	return h.setPinned(currentUser, true, "chat-message-pinned")
}

func (h *Handlers) unpinChatMessage(currentUser UserContextFunc) http.HandlerFunc {
	return h.setPinned(currentUser, false, "chat-message-unpinned")
}

// viewChatMessage consumes one recipient-specific view on explicit open.
func (h *Handlers) viewChatMessage(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		msgID, err := strconv.ParseInt(r.PathValue("msgId"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid message id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		m, err := h.chat.GetMessage(msgID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if m == nil || m.ChatID != chatID {
			httpjson.WriteError(w, http.StatusNotFound, "message not found")
			return
		}
		if m.SenderID == self.ID {
			httpjson.WriteError(w, http.StatusForbidden, "sender does not consume views")
			return
		}
		chatRow, err := h.chat.GetChat(chatID)
		sender, senderErr := h.auth.GetUserByID(m.SenderID)
		if err != nil || chatRow == nil || senderErr != nil || sender == nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not resolve message")
			return
		}
		view, err := h.chatMessageView(chatRow, m, sender.Username, self.Username)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not open message")
			return
		}

		v, granted, err := h.chat.RegisterView(msgID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not register view")
			return
		}
		if v == nil {
			httpjson.WriteError(w, http.StatusNotFound, "view limit not configured")
			return
		}
		response := map[string]any{"deleted": false, "granted": granted, "viewOnce": viewOnceView(v)}
		if granted {
			view["viewOnce"] = viewOnceView(v)
			response["message"] = view
			if v.MaxViews != nil && v.Views >= *v.MaxViews {
				response["openUntil"] = time.Now().Unix() + finalViewGraceSeconds
			}
		}
		httpjson.Write(w, http.StatusOK, response)
	}
}

type reactionRequest struct {
	Emoji string `json:"emoji"`
}

// setReaction is shared by add/remove -- membership check, message
// ownership-by-chat check, then flip the reaction and broadcast to
// everyone else in the chat so their message list re-renders with it.
func (h *Handlers) setReaction(currentUser UserContextFunc, add bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		msgID, err := strconv.ParseInt(r.PathValue("msgId"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid message id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}

		var emoji string
		if add {
			var req reactionRequest
			if err := httpjson.Decode(r, &req); err != nil || req.Emoji == "" {
				httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
				return
			}
			emoji = req.Emoji
		} else {
			emoji = r.PathValue("emoji")
		}

		m, err := h.chat.GetMessage(msgID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if m == nil || m.ChatID != chatID {
			httpjson.WriteError(w, http.StatusNotFound, "message not found")
			return
		}

		if add {
			err = h.chat.AddReaction(msgID, self.ID, emoji)
		} else {
			err = h.chat.RemoveReaction(msgID, self.ID, emoji)
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not update reaction")
			return
		}

		if memberIDs, err := h.chat.MembersExcept(chatID, self.ID); err == nil {
			for _, uid := range memberIDs {
				if member, err := h.auth.GetUserByID(uid); err == nil && member != nil {
					h.presence.Push(member.Username, map[string]any{
						"type": "chat-reaction-changed", "chatId": chatID, "messageId": msgID,
					})
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) addReaction(currentUser UserContextFunc) http.HandlerFunc {
	return h.setReaction(currentUser, true)
}

func (h *Handlers) removeReaction(currentUser UserContextFunc) http.HandlerFunc {
	return h.setReaction(currentUser, false)
}

func (h *Handlers) getInteractionState(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		msgID, msgErr := strconv.ParseInt(r.PathValue("msgId"), 10, 64)
		if err != nil || msgErr != nil {
			httpjson.WriteError(w, http.StatusNotFound, "message not found")
			return
		}
		self := currentUser(r)
		member, err := h.chat.IsMember(chatID, self.ID)
		if err != nil || !member {
			httpjson.WriteError(w, http.StatusNotFound, "message not found")
			return
		}
		chatRow, err := h.chat.GetChat(chatID)
		m, msgErr := h.chat.GetMessage(msgID)
		if err != nil || msgErr != nil || chatRow == nil || m == nil || m.ChatID != chatID || m.DeletedAt != nil {
			httpjson.WriteError(w, http.StatusNotFound, "message not found")
			return
		}
		views, err := h.messagesToViews(chatRow, self, []*Message{m})
		if err != nil || len(views) != 1 {
			httpjson.WriteError(w, http.StatusNotFound, "message not found")
			return
		}
		result := make(map[string]any)
		for _, key := range []string{"interaction", "pollVotes", "pollVoterCount", "checklistState", "checklistAdditions"} {
			if value, ok := views[0][key]; ok {
				result[key] = value
			}
		}
		w.Header().Set("Cache-Control", "private, no-store")
		httpjson.Write(w, http.StatusOK, result)
	}
}

func (h *Handlers) changeInteraction(currentUser UserContextFunc, kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		msgID, msgErr := strconv.ParseInt(r.PathValue("msgId"), 10, 64)
		var req struct {
			OptionIndex *int `json:"optionIndex"`
			ItemIndex   *int `json:"itemIndex"`
			Multiple    bool `json:"multiple"`
		}
		if err != nil || msgErr != nil || httpjson.Decode(r, &req) != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request")
			return
		}
		pos := req.ItemIndex
		if kind == "poll" {
			pos = req.OptionIndex
		}
		if pos == nil || *pos < 0 || *pos >= 30 {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid option")
			return
		}

		self := currentUser(r)
		member, err := h.chat.IsMember(chatID, self.ID)
		if err != nil || !member {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		chatRow, err := h.chat.GetChat(chatID)
		m, msgErr := h.chat.GetMessage(msgID)
		if err != nil || msgErr != nil || chatRow == nil || m == nil || m.ChatID != chatID || m.DeletedAt != nil {
			httpjson.WriteError(w, http.StatusNotFound, "message not found")
			return
		}
		var legacy *interaction
		if isServerEncrypted(chatRow.Type) {
			text, err := h.cloud.Decrypt(m.Ciphertext, m.Nonce)
			if err != nil {
				httpjson.WriteError(w, http.StatusBadRequest, "message cannot be opened")
				return
			}
			legacy = cloudInteraction(text, nil)
			if legacy == nil {
				httpjson.WriteError(w, http.StatusBadRequest, "message has no interactive content")
				return
			}
			legacy.owner = m.SenderID
		}
		selected, root, err := h.chat.toggleInteraction(chatID, msgID, self.ID, legacy, kind, *pos, req.Multiple)
		if errors.Is(err, errInteractiveForbidden) {
			httpjson.WriteError(w, http.StatusForbidden, err.Error())
			return
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not update message")
			return
		}
		h.publishInteraction(root, kind)
		if kind == "poll" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		httpjson.Write(w, http.StatusOK, map[string]bool{"checked": selected})
	}
}

func (h *Handlers) interactionForSend(view map[string]any, m *Message, userID int64) map[string]any {
	if m.interaction == nil {
		return view
	}
	policy, _, err := interactionAccess(h.chat.db, m.ID, m.interaction, userID)
	if err != nil {
		return view
	}
	copyView := maps.Clone(view)
	copyView["interaction"] = policy
	return copyView
}

type sendChatMessageRequest struct {
	Interaction          *interaction `json:"interaction"`
	TopicID              int64        `json:"topicId"`
	Text                 string       `json:"text"`
	Ciphertext           string       `json:"ciphertext"`
	Nonce                string       `json:"nonce"`
	ReplyToID            int64        `json:"replyToId"`
	DeferredRecipientKey string       `json:"deferredRecipientKey"`
	// D.3: optional view-once budget -- at least one of these must be set
	// (validated below) for the message to become view-once at all.
	ViewOnce *struct {
		MaxViews      *int    `json:"maxViews"`
		Seconds       *int    `json:"seconds"`
		AttachmentIDs []int64 `json:"attachmentIds"`
	} `json:"viewOnce"`
}

func (h *Handlers) sendChatMessage(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		chatRow, err := h.chat.GetChat(chatID)
		if err != nil || chatRow == nil {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		if !h.allowConferencePost(w, chatRow, self.ID) {
			return
		}
		if chatRow.Type == ChatTypeService {
			httpjson.WriteError(w, http.StatusForbidden, "service chat is read-only")
			return
		}
		if chatRow.Type == ChatTypeChannel {
			role, err := h.chat.MemberRole(chatID, self.ID)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			if role != "owner" && role != "admin" {
				httpjson.WriteError(w, http.StatusForbidden, "only channel admins can post here")
				return
			}
		}

		var req sendChatMessageRequest
		if err := httpjson.Decode(r, &req); err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if req.TopicID < 0 || (req.TopicID > 0 && chatRow.Type != ChatTypeGroup) {
			httpjson.WriteError(w, http.StatusBadRequest, "topics require a group chat")
			return
		}
		if v := req.ViewOnce; v != nil {
			if (v.MaxViews == nil && v.Seconds == nil) ||
				(v.MaxViews != nil && (*v.MaxViews <= 0 || *v.MaxViews > 2_147_483_647)) ||
				(v.Seconds != nil && (*v.Seconds <= 0 || *v.Seconds > 2_147_483_647)) {
				httpjson.WriteError(w, http.StatusBadRequest, "invalid view budget")
				return
			}
		}

		if req.DeferredRecipientKey != "" && chatRow.Type != ChatTypeDirectSecret {
			httpjson.WriteError(w, http.StatusBadRequest, "deferred sending is only for secret chats")
			return
		}

		cloudChat := isServerEncrypted(chatRow.Type)
		var publishedIDs []int64
		if cloudChat {
			publishedIDs = cloudAttachmentIDs(req.Text)
			if len(publishedIDs) > 100 {
				httpjson.WriteError(w, http.StatusBadRequest, "too many attachments")
				return
			}
		}
		var budget *ViewOnce
		if req.ViewOnce != nil {
			ids := req.ViewOnce.AttachmentIDs
			if cloudChat {
				ids = publishedIDs
			}
			if len(ids) > 100 {
				httpjson.WriteError(w, http.StatusBadRequest, "too many limited attachments")
				return
			}
			budget = &ViewOnce{MaxViews: req.ViewOnce.MaxViews, Seconds: req.ViewOnce.Seconds, attachmentIDs: ids}
		}
		var ciphertext, nonce string
		if isServerEncrypted(chatRow.Type) {
			if isCallNote(req.Text) {
				httpjson.WriteError(w, http.StatusBadRequest, "call records are created by the server")
				return
			}
			if req.Text == "" {
				httpjson.WriteError(w, http.StatusBadRequest, "text is required")
				return
			}
			ciphertext, nonce, err = h.cloud.Encrypt(req.Text)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "could not encrypt message")
				return
			}
		} else {
			if req.Ciphertext == "" || req.Nonce == "" {
				httpjson.WriteError(w, http.StatusBadRequest, "ciphertext and nonce are required")
				return
			}
			ciphertext, nonce = req.Ciphertext, req.Nonce
		}

		policy := req.Interaction
		if isServerEncrypted(chatRow.Type) {
			policy = cloudInteraction(req.Text, policy)
		}
		if policy != nil && budget != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "interactive messages cannot have limited views")
			return
		}
		if chatRow.Type == ChatTypeConference || chatRow.Type == ChatTypeGroup || chatRow.Type == ChatTypeSaved || chatRow.Type == ChatTypeChannel {
			// Conference/group chats have no single recipient, and a Saved
			// chat has no "other" member at all -- recipient_id only exists
			// to satisfy the messages table's NOT NULL/FK constraint here,
			// delivery is membership-based (MembersExcept), not column-based
			// (MembersExcept is simply empty for a Saved chat, so nothing
			// gets pushed, which is correct: nobody else is in it).
			m, err := h.chat.sendMessage(chatID, self.ID, self.ID, ciphertext, nonce, req.ReplyToID, budget, false, req.TopicID, policy, publishedIDs)
			if errors.Is(err, errInteractiveForbidden) {
				httpjson.WriteError(w, http.StatusForbidden, err.Error())
				return
			}
			if err != nil {
				writeTopicError(w, err)
				return
			}
			view := cloudMessageView(m, req.Text, self.Username, "")
			if budget != nil {
				view["viewOnce"] = viewOnceView(budget)
			}
			recipientView := view
			if req.ViewOnce != nil {
				recipientView = limitedMessagePreview(view)
			}
			if memberIDs, err := h.chat.MembersExcept(chatID, self.ID); err == nil {
				for _, uid := range memberIDs {
					if member, err := h.auth.GetUserByID(uid); err == nil && member != nil {
						h.presence.Push(member.Username, map[string]any{"type": "chat-message", "chatId": chatID, "unarchived": m.UnarchivedFor(uid), "message": h.interactionForSend(recipientView, m, uid)})
					}
				}
			}
			httpjson.Write(w, http.StatusCreated, h.interactionForSend(view, m, self.ID))
			return
		}

		recipientID, err := h.chat.OtherDirectMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		recipient, err := h.auth.GetUserByID(recipientID)
		if err != nil || recipient == nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if blocked, err := h.chat.IsBlocked(recipient.ID, self.ID); err == nil && blocked {
			httpjson.WriteError(w, http.StatusForbidden, "you have been blocked by this user")
			return
		}

		deferred := req.DeferredRecipientKey != ""
		if deferred {
			if req.DeferredRecipientKey != recipient.PublicKey {
				httpjson.WriteError(w, http.StatusUnprocessableEntity, "recipient encryption key changed")
				return
			}
			if !h.presence.IsOnline(recipient.Username) {
				httpjson.WriteError(w, http.StatusConflict, "recipient is offline")
				return
			}
		}
		m, err := h.chat.sendMessage(chatID, self.ID, recipientID, ciphertext, nonce, req.ReplyToID, budget, deferred, 0, policy, publishedIDs)
		if errors.Is(err, errInteractiveForbidden) {
			httpjson.WriteError(w, http.StatusForbidden, err.Error())
			return
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not send message")
			return
		}

		if m.replayed {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var view map[string]any
		if chatRow.Type == ChatTypeDirectCloud {
			view = cloudMessageView(m, req.Text, self.Username, recipient.Username)
		} else {
			view = secretMessageView(m, self.Username, recipient.Username)
		}
		if budget != nil {
			view["viewOnce"] = viewOnceView(budget)
		}
		recipientView := view
		if req.ViewOnce != nil {
			recipientView = limitedMessagePreview(view)
		}
		h.presence.Push(recipient.Username, map[string]any{"type": "chat-message", "chatId": chatID, "unarchived": m.UnarchivedFor(recipient.ID), "message": h.interactionForSend(recipientView, m, recipient.ID)})
		httpjson.Write(w, http.StatusCreated, h.interactionForSend(view, m, self.ID))
	}
}

type editChatMessageRequest struct {
	Interaction *interaction `json:"interaction"`
	Text        string       `json:"text"`
	Ciphertext  string       `json:"ciphertext"`
	Nonce       string       `json:"nonce"`
}

func (h *Handlers) editChatMessage(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		msgID, err := strconv.ParseInt(r.PathValue("msgId"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid message id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		chatRow, err := h.chat.GetChat(chatID)
		if err != nil || chatRow == nil {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		if !h.allowConferencePost(w, chatRow, self.ID) {
			return
		}
		if chatRow.Type == ChatTypeService {
			httpjson.WriteError(w, http.StatusForbidden, "service chat is read-only")
			return
		}
		if chatRow.Type == ChatTypeDirectCloud {
			message, err := h.chat.GetMessage(msgID)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "could not read message")
				return
			}
			if message != nil && message.ChatID == chatID && message.SenderID == self.ID {
				if text, err := h.cloud.Decrypt(message.Ciphertext, message.Nonce); err == nil && isCallNote(text) {
					httpjson.WriteError(w, http.StatusForbidden, "call records cannot be edited")
					return
				}
			}
		}
		if limited, err := h.chat.IsViewLimited(msgID); err != nil || limited {
			httpjson.WriteError(w, http.StatusBadRequest, "cannot edit a limited-view message")
			return
		}

		var managedLocation bool
		if err := h.chat.db.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM live_locations WHERE message_id=$1 AND chat_id=$2)`, msgID, chatID).Scan(&managedLocation); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not check live location")
			return
		}
		if managedLocation {
			httpjson.WriteError(w, http.StatusForbidden, "live location must be updated by a permitted device")
			return
		}

		var req editChatMessageRequest
		if err := httpjson.Decode(r, &req); err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		var ciphertext, nonce string
		if isServerEncrypted(chatRow.Type) {
			if isCallNote(req.Text) {
				httpjson.WriteError(w, http.StatusBadRequest, "call records are created by the server")
				return
			}
			if req.Text == "" {
				httpjson.WriteError(w, http.StatusBadRequest, "text is required")
				return
			}
			ciphertext, nonce, err = h.cloud.Encrypt(req.Text)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "could not encrypt message")
				return
			}
		} else {
			if req.Ciphertext == "" || req.Nonce == "" {
				httpjson.WriteError(w, http.StatusBadRequest, "ciphertext and nonce are required")
				return
			}
			ciphertext, nonce = req.Ciphertext, req.Nonce
		}

		policy := req.Interaction
		var attachmentIDs []int64
		if isServerEncrypted(chatRow.Type) {
			policy = cloudInteraction(req.Text, policy)
			attachmentIDs = append([]int64{}, cloudAttachmentIDs(req.Text)...)
			if len(attachmentIDs) > 100 {
				httpjson.WriteError(w, http.StatusBadRequest, "too many attachments")
				return
			}
		}
		m, err := h.chat.EditMessage(chatID, msgID, self.ID, ciphertext, nonce, policy, attachmentIDs)
		if errors.Is(err, errInteractiveForbidden) {
			httpjson.WriteError(w, http.StatusForbidden, err.Error())
			return
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not edit message")
			return
		}
		if m == nil {
			httpjson.WriteError(w, http.StatusForbidden, "cannot edit this message")
			return
		}

		var view map[string]any
		switch chatRow.Type {
		case ChatTypeSaved:
			view = cloudMessageView(m, req.Text, self.Username, self.Username)
		case ChatTypeConference, ChatTypeGroup, ChatTypeChannel:
			view = cloudMessageView(m, req.Text, self.Username, "")
			if memberIDs, err := h.chat.MembersExcept(chatID, self.ID); err == nil {
				for _, uid := range memberIDs {
					if member, err := h.auth.GetUserByID(uid); err == nil && member != nil {
						h.presence.Push(member.Username, map[string]any{"type": "chat-message-edited", "chatId": chatID, "message": view})
					}
				}
			}
		default:
			recipientID, err := h.chat.OtherDirectMember(chatID, self.ID)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			recipient, err := h.auth.GetUserByID(recipientID)
			if err != nil || recipient == nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			if chatRow.Type == ChatTypeDirectCloud {
				view = cloudMessageView(m, req.Text, self.Username, recipient.Username)
			} else {
				view = secretMessageView(m, self.Username, recipient.Username)
			}
			h.presence.Push(recipient.Username, map[string]any{"type": "chat-message-edited", "chatId": chatID, "message": view})
		}
		httpjson.Write(w, http.StatusOK, h.interactionForSend(view, m, self.ID))
		if m.interaction != nil {
			h.publishInteraction(m.ID, m.interaction.Kind)
		}
	}
}

func (h *Handlers) deleteChatMessage(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		msgID, err := strconv.ParseInt(r.PathValue("msgId"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid message id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}

		chat, err := h.chat.GetChat(chatID)
		if err != nil || chat == nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not load chat")
			return
		}
		deleted, err := h.chat.DeleteMessage(chatID, msgID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not delete message")
			return
		}
		if !deleted {
			httpjson.WriteError(w, http.StatusForbidden, "cannot delete this message")
			return
		}

		preview := h.lastMessagePreview(chatID, chat.Type)
		event := map[string]any{
			"type": "chat-message-deleted", "chatId": chatID, "messageId": msgID, "lastMessage": preview,
		}
		h.pushToChatMembers(chatID, event)
		if r.URL.Query().Get("preview") == "1" {
			httpjson.Write(w, http.StatusOK, map[string]any{"lastMessage": preview})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) pushToChatMembers(chatID int64, event map[string]any) {
	if memberIDs, err := h.chat.MembersExcept(chatID, 0); err == nil {
		for _, uid := range memberIDs {
			if member, err := h.auth.GetUserByID(uid); err == nil && member != nil {
				h.presence.Push(member.Username, event)
			}
		}
	}
}

func (h *Handlers) allowConferencePost(w http.ResponseWriter, chat *Chat, userID int64) bool {
	if chat.Type != ChatTypeConference {
		return true
	}
	allowed, err := h.canPostConference(chat.ConferenceRoomCode, userID)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось проверить права участника")
		return false
	}
	if !allowed {
		httpjson.WriteError(w, http.StatusForbidden, "У вас нет разрешения писать в чате конференции")
	}
	return allowed
}

func (h *Handlers) canChangeSharedHistory(w http.ResponseWriter, chatID, userID int64) bool {
	role, err := h.chat.MemberRole(chatID, userID)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return false
	}
	if role == "" {
		httpjson.WriteError(w, http.StatusNotFound, "chat not found")
		return false
	}
	chat, err := h.chat.GetChat(chatID)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return false
	}
	if chat == nil {
		httpjson.WriteError(w, http.StatusNotFound, "chat not found")
		return false
	}
	if (chat.Type == ChatTypeGroup || chat.Type == ChatTypeChannel || chat.Type == ChatTypeConference) && role != "owner" && role != "admin" {
		httpjson.WriteError(w, http.StatusForbidden, "only chat administrators can change shared history")
		return false
	}
	return true
}

// clearChat wipes every message (and their attachments) in a chat but keeps
// the chat and its membership -- the conversation stays open, just empty.
func (h *Handlers) clearChat(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		if !h.canChangeSharedHistory(w, chatID, self.ID) {
			return
		}

		if err := h.attachments.DeleteByChat(chatID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not clear attachments")
			return
		}
		if err := h.chat.ClearChat(chatID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not clear chat")
			return
		}

		h.pushToChatMembers(chatID, map[string]any{"type": "chat-cleared", "chatId": chatID})
		w.WriteHeader(http.StatusNoContent)
	}
}

// deleteChat removes the chat itself, for both members -- there's a single
// shared history here, not a per-user copy, so unlike some chat apps this
// isn't a "delete for me" -- the confirmation dialog on the frontend should
// say so plainly.
func (h *Handlers) deleteChat(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		if !h.canChangeSharedHistory(w, chatID, self.ID) {
			return
		}

		// Fetched before DeleteChat cascades chat_members away -- covers
		// direct/group/conference alike (was direct-chat-only before, so
		// group/conference members never heard about a deletion).
		memberIDs, _ := h.chat.MembersExcept(chatID, self.ID)

		if err := h.attachments.DeleteByChat(chatID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not delete attachments")
			return
		}
		if err := h.chat.DeleteChat(chatID); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not delete chat")
			return
		}

		for _, uid := range memberIDs {
			if member, err := h.auth.GetUserByID(uid); err == nil && member != nil {
				h.presence.Push(member.Username, map[string]any{"type": "chat-deleted", "chatId": chatID})
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type renameChatRequest struct {
	Title string `json:"title"`
}

// renameChat updates a group's title. Direct/conference/saved chats don't
// have an editable title here (direct chats show the peer's name, a
// conference's is derived from its room code, and Saved is always
// "Избранное") -- only group chats accept this.
func (h *Handlers) renameChat(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		chatRow, err := h.chat.GetChat(chatID)
		if err != nil || chatRow == nil {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		if chatRow.Type != ChatTypeGroup && chatRow.Type != ChatTypeChannel {
			httpjson.WriteError(w, http.StatusBadRequest, "only group or channel chats can be renamed")
			return
		}

		role, err := h.chat.MemberRole(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		// Groups stay owner-only; a channel's admins (promoted via
		// setMemberRole) may also manage its title, same as a real channel.
		allowed := role == "owner" || (chatRow.Type == ChatTypeChannel && role == "admin")
		if !allowed {
			httpjson.WriteError(w, http.StatusForbidden, "only the owner can rename this chat")
			return
		}

		var req renameChatRequest
		title := ""
		if err := httpjson.Decode(r, &req); err == nil {
			title = req.Title
		}
		title = strings.TrimSpace(title)
		if title == "" {
			httpjson.WriteError(w, http.StatusBadRequest, "title is required")
			return
		}

		if err := h.chat.SetChatTitle(chatID, title); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not rename chat")
			return
		}

		if memberIDs, err := h.chat.MembersExcept(chatID, self.ID); err == nil {
			for _, uid := range memberIDs {
				if member, err := h.auth.GetUserByID(uid); err == nil && member != nil {
					h.presence.Push(member.Username, map[string]any{"type": "chat-renamed", "chatId": chatID, "title": title})
				}
			}
		}
		httpjson.Write(w, http.StatusOK, map[string]string{"title": title})
	}
}

type setAutoDeleteRequest struct {
	Seconds int `json:"seconds"`
}

func (h *Handlers) setChatAutoDelete(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		if !h.canChangeSharedHistory(w, chatID, self.ID) {
			return
		}

		var req setAutoDeleteRequest
		if err := httpjson.Decode(r, &req); err != nil || req.Seconds < 0 {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		if err := h.chat.SetChatAutoDelete(chatID, req.Seconds); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not update chat")
			return
		}

		if memberIDs, err := h.chat.MembersExcept(chatID, self.ID); err == nil {
			for _, uid := range memberIDs {
				if member, err := h.auth.GetUserByID(uid); err == nil && member != nil {
					h.presence.Push(member.Username, map[string]any{"type": "chat-auto-delete", "chatId": chatID, "seconds": req.Seconds})
				}
			}
		}
		httpjson.Write(w, http.StatusOK, map[string]int{"seconds": req.Seconds})
	}
}

type setChatBackgroundRequest struct {
	Background string `json:"background"`
}

// setChatBackground sets the chat's shared-with-everyone background choice.
// Any member can set it (no owner-only gate, matching this app's lightweight
// permission model elsewhere) -- a "for me only" background never reaches
// here, it's a frontend-only localStorage preference layered on top.
func (h *Handlers) setChatBackground(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		isMember, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !isMember {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}

		var req setChatBackgroundRequest
		if err := httpjson.Decode(r, &req); err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		if err := h.chat.SetChatBackground(chatID, req.Background); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not update chat")
			return
		}

		if memberIDs, err := h.chat.MembersExcept(chatID, self.ID); err == nil {
			for _, uid := range memberIDs {
				if member, err := h.auth.GetUserByID(uid); err == nil && member != nil {
					h.presence.Push(member.Username, map[string]any{
						"type": "chat-background-changed", "chatId": chatID, "background": req.Background,
					})
				}
			}
		}
		httpjson.Write(w, http.StatusOK, map[string]string{"background": req.Background})
	}
}

func validSidebarFolder(folder string) bool {
	return len(folder) <= 64 && strings.IndexFunc(folder, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) == -1
}

func (h *Handlers) pinChat(currentUser UserContextFunc) http.HandlerFunc {
	return h.setSidebarPin(currentUser, true)
}

func (h *Handlers) unpinChat(currentUser UserContextFunc) http.HandlerFunc {
	return h.setSidebarPin(currentUser, false)
}

func (h *Handlers) setSidebarPin(currentUser UserContextFunc, pinned bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		folder := r.URL.Query().Get("folder")
		if err != nil || !validSidebarFolder(folder) {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id or folder")
			return
		}
		self := currentUser(r)
		member, err := h.chat.IsMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !member {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		if err := h.chat.setSidebarPin(self.ID, chatID, folder, pinned); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not change pin")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) reorderPinnedChats(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 128*1024)
		var req struct {
			ChatIDs []int64 `json:"chatIds"`
			Folder  string  `json:"folder"`
		}
		if err := httpjson.Decode(r, &req); err != nil || !validSidebarFolder(req.Folder) {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := h.chat.reorderSidebarPins(currentUser(r).ID, req.Folder, req.ChatIDs); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not reorder pinned chats")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) archiveChat(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var req struct {
			Archived *bool `json:"archived"`
		}
		if err != nil || httpjson.Decode(r, &req) != nil || req.Archived == nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id or request body")
			return
		}
		self := currentUser(r)
		ok, err := h.chat.setArchived(self.ID, chatID, *req.Archived)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not change archive")
			return
		}
		if !ok {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		h.presence.Push(self.Username, map[string]any{"type": "chat-archive", "chatId": chatID, "archived": *req.Archived})
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) markChatUnread(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var req struct {
			Unread *bool `json:"unread"`
		}
		if err != nil || httpjson.Decode(r, &req) != nil || req.Unread == nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id or request body")
			return
		}
		self := currentUser(r)
		ok, err := h.chat.setMarkedUnread(self.ID, chatID, *req.Unread)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not mark chat unread")
			return
		}
		if !ok {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		h.presence.Push(self.Username, map[string]any{"type": "chat-unread", "chatId": chatID, "unread": *req.Unread})
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) muteChat(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var req struct {
			MutedUntil *int64 `json:"mutedUntil"`
			Import     bool   `json:"import"`
		}
		if err != nil || httpjson.Decode(r, &req) != nil || req.MutedUntil == nil ||
			*req.MutedUntil < -1 || *req.MutedUntil > 9_007_199_254_740_991 {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id or mute duration")
			return
		}
		self := currentUser(r)
		until, err := h.chat.setMutedUntil(self.ID, chatID, *req.MutedUntil, req.Import)
		if errors.Is(err, sql.ErrNoRows) {
			httpjson.WriteError(w, http.StatusNotFound, "chat not found")
			return
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not change chat notifications")
			return
		}
		h.presence.Push(self.Username, map[string]any{"type": "chat-mute", "chatId": chatID, "mutedUntil": until})
		httpjson.Write(w, http.StatusOK, map[string]int64{"mutedUntil": until})
	}
}

func (h *Handlers) getAttachmentLimit(w http.ResponseWriter, r *http.Request) {
	httpjson.Write(w, http.StatusOK, map[string]int64{"maxBytes": h.maxAttachmentSz(), "chunkBytes": h.chunkSz()})
}

// resolveAttachmentTarget validates chat membership for an attachment
// upload and derives the recipient_id the attachments table's NOT
// NULL/FK constraint needs (see uploadAttachment's doc comment) -- shared
// by every upload entry point (single-shot and chunked). Writes the error
// response itself and returns ok=false when unauthorized.
func (h *Handlers) resolveAttachmentTarget(w http.ResponseWriter, r *http.Request, chatID int64, self *auth.User) (chatRow *Chat, recipientID int64, ok bool) {
	isMember, err := h.chat.IsMember(chatID, self.ID)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return nil, 0, false
	}
	if !isMember {
		httpjson.WriteError(w, http.StatusNotFound, "chat not found")
		return nil, 0, false
	}
	chatRow, err = h.chat.GetChat(chatID)
	if err != nil || chatRow == nil {
		httpjson.WriteError(w, http.StatusNotFound, "chat not found")
		return nil, 0, false
	}
	recipientID = self.ID
	if chatRow.Type == ChatTypeDirectCloud || chatRow.Type == ChatTypeDirectSecret {
		recipientID, err = h.chat.OtherDirectMember(chatID, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return nil, 0, false
		}
	}
	return chatRow, recipientID, true
}

// uploadAttachment accepts a file body associated with a chat (filename/mime
// type never appear here -- see the schema.sql note on the attachments
// table, they travel client-side only inside the encrypted message
// envelope). For a secret chat the body is already E2E ciphertext from the
// client, stored as-is; for a cloud chat the client sends plaintext bytes
// and the server encrypts them at rest with CloudCipher, mirroring how cloud
// text messages work. The request body is capped by http.MaxBytesReader so
// an oversized upload is rejected mid-stream, not after fully writing it.
func (h *Handlers) uploadAttachment(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.URL.Query().Get("chatId"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "missing or invalid 'chatId' query parameter")
			return
		}
		self := currentUser(r)
		chatRow, recipientID, ok := h.resolveAttachmentTarget(w, r, chatID, self)
		if !ok {
			return
		}

		maxBytes := h.maxAttachmentSz()
		if r.ContentLength > maxBytes {
			httpjson.WriteError(w, http.StatusRequestEntityTooLarge, "file too large")
			return
		}
		encrypted := isServerEncrypted(chatRow.Type)
		allowed, release, err := h.reserveUpload(self.ID, r.ContentLength, maxBytes, encrypted, true)
		if err != nil {
			writeAttachmentUploadError(w, err)
			return
		}
		defer release()
		if encrypted {
			releaseBuffers, err := reserveCloudBuffers(r.Context(), h.cloudBuffers, attachmentBlockSize)
			if err != nil {
				writeAttachmentUploadError(w, err)
				return
			}
			defer releaseBuffers()
		}
		body := http.MaxBytesReader(w, r.Body, allowed)
		att, err := h.attachments.Save(chatID, self.ID, recipientID, encrypted, body, r.ContentLength)
		if err != nil {
			writeAttachmentUploadError(w, uploadBodyError(err, allowed < maxBytes && r.ContentLength < 0))
			return
		}
		httpjson.Write(w, http.StatusCreated, map[string]any{
			"id":        att.ID,
			"size":      att.Size,
			"createdAt": att.CreatedAt,
		})
	}
}

// initAttachmentUpload starts the chunked-upload alternative to
// uploadAttachment: the client picks it once a file is bigger than the
// admin-configured chunk size (GET /api/chat/attachment-limit), streams
// ordered pieces to uploadAttachmentChunk, then seals it with
// completeAttachmentUpload.
func (h *Handlers) initAttachmentUpload(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.URL.Query().Get("chatId"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "missing or invalid 'chatId' query parameter")
			return
		}
		self := currentUser(r)
		chat, recipientID, ok := h.resolveAttachmentTarget(w, r, chatID, self)
		if !ok {
			return
		}
		id, err := h.attachments.Init(chatID, self.ID, recipientID, isServerEncrypted(chat.Type))
		if err != nil {
			writeAttachmentUploadError(w, err)
			return
		}
		httpjson.Write(w, http.StatusCreated, map[string]any{"id": id})
	}
}

func (h *Handlers) uploadAttachmentChunk(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid attachment id")
			return
		}
		defer h.attachments.lock(id)()
		att := h.ownedUpload(w, id, currentUser(r).ID)
		if att == nil {
			return
		}
		if !att.Pending {
			httpjson.WriteError(w, http.StatusConflict, "upload is already complete")
			return
		}
		plainSize := att.Size
		encrypted := att.PlainSize >= 0
		if encrypted {
			plainSize = att.PlainSize
		}
		remaining := min(h.chunkSz()+(1<<20), h.maxAttachmentSz()-plainSize)
		allowed, release, err := h.reserveUpload(att.SenderID, r.ContentLength, remaining, encrypted, plainSize == 0)
		if err != nil {
			writeAttachmentUploadError(w, err)
			return
		}
		defer release()
		if encrypted {
			releaseBuffers, err := reserveCloudBuffers(r.Context(), h.cloudBuffers, attachmentBlockSize)
			if err != nil {
				writeAttachmentUploadError(w, err)
				return
			}
			defer releaseBuffers()
		}
		body := http.MaxBytesReader(w, r.Body, allowed)
		if err := h.attachments.AppendChunk(att, body, r.ContentLength); err != nil {
			writeAttachmentUploadError(w, uploadBodyError(err, allowed < remaining && r.ContentLength < 0))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) completeAttachmentUpload(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid attachment id")
			return
		}
		defer h.attachments.lock(id)()
		att := h.ownedUpload(w, id, currentUser(r).ID)
		if att == nil {
			return
		}
		if att.Pending {
			att, err = h.finalizeUpload(att)
			if errors.Is(err, errAttachmentTooLarge) {
				_ = h.attachments.Delete(id)
				httpjson.WriteError(w, http.StatusRequestEntityTooLarge, "file too large")
				return
			}
			if err != nil {
				writeAttachmentUploadError(w, err)
				return
			}
		}
		httpjson.Write(w, http.StatusOK, map[string]any{
			"id": att.ID, "size": att.Size, "createdAt": att.CreatedAt,
		})
	}
}

func (h *Handlers) cancelAttachmentUpload(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid attachment id")
			return
		}
		defer h.attachments.lock(id)()
		att := h.ownedUpload(w, id, currentUser(r).ID)
		if att == nil {
			return
		}
		if !att.Pending {
			httpjson.WriteError(w, http.StatusConflict, "upload is already complete")
			return
		}
		if err := h.attachments.Delete(id); err != nil {
			writeAttachmentUploadError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) ownedUpload(w http.ResponseWriter, id, userID int64) *Attachment {
	attachment, err := h.attachments.Get(id)
	if err == nil && attachment != nil && attachment.SenderID == userID && attachment.ChatID.Valid {
		member, checkErr := h.chat.IsMember(attachment.ChatID.Int64, userID)
		if checkErr == nil && member {
			return attachment
		}
		err = checkErr
	}
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not load upload")
	} else {
		httpjson.WriteError(w, http.StatusNotFound, "attachment not found")
	}
	return nil
}

func (h *Handlers) finalizeUpload(att *Attachment) (*Attachment, error) {
	plainSize := att.Size
	if att.PlainSize >= 0 {
		plainSize = att.PlainSize
	}
	if plainSize == 0 {
		return nil, errEmptyAttachment
	}
	if plainSize > h.maxAttachmentSz() {
		return nil, errAttachmentTooLarge
	}
	info, err := os.Stat(h.attachments.uploadPath(att.ID))
	if err != nil {
		return nil, err
	}
	if info.Size() != att.Size {
		return nil, errors.New("staged attachment size mismatch")
	}
	if err := h.attachments.linkStagedFile(att.ID); err != nil {
		return nil, err
	}
	return h.attachments.Finalize(att.ID, att.PlainSize)
}

func (h *Handlers) reserveUpload(userID, contentLength, limit int64, encrypted, header bool) (int64, func(), error) {
	if limit < 0 || contentLength > limit {
		return 0, nil, errAttachmentTooLarge
	}
	if contentLength == 0 {
		return 0, nil, errEmptyAttachment
	}
	requested := limit
	if contentLength >= 0 {
		requested = contentLength
	}
	stored := requested
	if encrypted {
		stored = encryptedAttachmentSize(requested, header)
	}
	granted, release, err := h.attachments.quota.Reserve(userID, stored, contentLength >= 0)
	if err != nil {
		return 0, nil, err
	}
	if granted == stored || !encrypted {
		return min(requested, granted), release, nil
	}
	// An unknown-length request may be partially admitted. Translate the
	// granted disk bytes back to a safe plaintext limit.
	low, high := int64(0), requested
	for low < high {
		mid := high - (high-low)/2
		if encryptedAttachmentSize(mid, header) <= granted {
			low = mid
		} else {
			high = mid - 1
		}
	}
	if low == 0 {
		release()
		return 0, nil, storagequota.ErrExceeded
	}
	return low, release, nil
}

func uploadBodyError(err error, limitedByQuota bool) error {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) || errors.Is(err, errAttachmentTooLarge) {
		if limitedByQuota {
			return storagequota.ErrExceeded
		}
		return errAttachmentTooLarge
	}
	return err
}

func writeAttachmentUploadError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storagequota.ErrExceeded):
		httpjson.WriteError(w, http.StatusRequestEntityTooLarge, storagequota.ErrExceeded.Error())
	case errors.Is(err, errAttachmentTooLarge):
		httpjson.WriteError(w, http.StatusRequestEntityTooLarge, "file too large")
	case errors.Is(err, errEmptyAttachment):
		httpjson.WriteError(w, http.StatusBadRequest, "file is empty")
	case errors.Is(err, errTooManyUploads):
		httpjson.WriteError(w, http.StatusTooManyRequests, errTooManyUploads.Error())
	case errors.Is(err, errCloudBuffersBusy):
		w.Header().Set("Retry-After", "5")
		httpjson.WriteError(w, http.StatusServiceUnavailable, errCloudBuffersBusy.Error())
	default:
		httpjson.WriteError(w, http.StatusInternalServerError, "could not save attachment")
	}
}

func (h *Handlers) downloadAttachment(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid attachment id")
			return
		}
		att, err := h.attachments.Get(id)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
			return
		}
		self := currentUser(r)
		if att == nil || att.Pending {
			httpjson.WriteError(w, http.StatusNotFound, "attachment not found")
			return
		}

		isCloud := false
		var chatRow *Chat
		if att.ChatID.Valid {
			chatRow, _ = h.chat.GetChat(att.ChatID.Int64)
		}
		if chatRow != nil {
			isCloud = isServerEncrypted(chatRow.Type)
		}

		// Conference/group attachments authorize by chat membership (there's
		// no single sender/recipient pair); everything else falls back to
		// the sender/recipient columns, including pre-chat-membership
		// legacy attachments (chat_id NULL).
		authorized := att.SenderID == self.ID || att.RecipientID == self.ID
		if chatRow != nil && (chatRow.Type == ChatTypeConference || chatRow.Type == ChatTypeGroup || chatRow.Type == ChatTypeChannel) {
			isMember, err := h.chat.IsMember(chatRow.ID, self.ID)
			authorized = err == nil && isMember
		}
		if !authorized {
			httpjson.WriteError(w, http.StatusNotFound, "attachment not found")
			return
		}

		if att.SenderID != self.ID {
			allowed, err := h.chat.CanDownloadAttachment(id, self.ID)
			if err != nil || !allowed {
				httpjson.WriteError(w, http.StatusNotFound, "attachment not found")
				return
			}
		}
		w.Header().Set("Cache-Control", "private, no-store")

		f, err := h.attachments.Open(id)
		if err != nil {
			httpjson.WriteError(w, http.StatusNotFound, "attachment not found")
			return
		}
		defer f.Close()

		if isCloud && att.PlainSize >= 0 {
			releaseBuffers, err := reserveCloudBuffers(r.Context(), h.cloudBuffers, attachmentBlockSize)
			if err != nil {
				writeAttachmentUploadError(w, err)
				return
			}
			defer releaseBuffers()
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.FormatInt(att.PlainSize, 10))
			if r.Method != http.MethodHead {
				if _, err := h.cloud.readAttachment(w, f, id, att.PlainSize); err != nil {
					slog.Warn("could not read encrypted attachment", "id", id, "error", err)
				}
			}
			return
		}
		if isCloud {
			info, err := f.Stat()
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			freeBuffer, err := reserveCloudBuffers(r.Context(), h.cloudBuffers, info.Size())
			if err != nil {
				writeAttachmentUploadError(w, err)
				return
			}
			defer freeBuffer()
			blob, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
				return
			}
			plain, err := h.cloud.DecryptBytes(blob)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "could not decrypt attachment")
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(len(plain)))
			_, _ = w.Write(plain)
			return
		}

		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(att.Size, 10))
		_, _ = io.Copy(w, f)
	}
}

// broadcastPresence tells every user who shares at least one chat with u
// that their online state just changed. Scoped to co-members (not a
// global fan-out) -- there's no reason to hand someone's online status to
// an account they've never shared a chat with.
func (h *Handlers) broadcastPresence(u *auth.User, online bool) {
	peers, err := h.chat.CoMemberUsernames(u.ID)
	if err != nil {
		return
	}
	msg := map[string]any{"type": "presence", "username": u.Username, "online": online}
	for _, peer := range peers {
		h.presence.Push(peer, msg)
	}
}

// handleWS keeps a WebSocket open purely for live message pushes (see
// Presence) -- it ignores whatever the client sends, the read loop only
// exists to detect disconnect, same idiom as admin.Handlers.handleWS.
func (h *Handlers) handleWS(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := currentUser(r)
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		// add/remove report a *transition* (first conn in / last conn out),
		// not every connect/disconnect -- broadcasting only on that edge is
		// what makes multi-tab correct (see Presence.add/remove).
		if h.presence.add(user.Username, conn) {
			h.broadcastPresence(user, true)
		}
		defer func() {
			if h.presence.remove(user.Username, conn) {
				h.broadcastPresence(user, false)
			}
		}()

		// A laptop sleeping or wifi dropping doesn't send a clean close
		// frame -- without this, the connection can look open (and stay in
		// Presence, so pushes to it silently vanish) long after it's
		// actually dead. Same idiom as signaling.pingLoop.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go chatPingLoop(ctx, conn, cancel)

		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}
}

const (
	chatPingInterval = 20 * time.Second
	chatPingTimeout  = 10 * time.Second
)

func chatPingLoop(ctx context.Context, conn *websocket.Conn, cancel context.CancelFunc) {
	ticker := time.NewTicker(chatPingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, pingCancel := context.WithTimeout(ctx, chatPingTimeout)
			err := conn.Ping(pingCtx)
			pingCancel()
			if err != nil {
				cancel()
				return
			}
		}
	}
}
