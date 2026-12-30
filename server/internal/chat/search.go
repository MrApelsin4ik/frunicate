package chat

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"p2pcalls/server/internal/httpjson"
)

var inlineSpoiler = regexp.MustCompile(`(?s)\|\|.*?\|\|`)

type messageSearchHit struct {
	ID        int64     `json:"id"`
	TopicID   int64     `json:"topicId,omitempty"`
	ChatID    int64     `json:"chatId"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
	Rank      int       `json:"rank"`
	From      string    `json:"from"`
	Kinds     []string  `json:"kinds,omitempty"`
}

func (h *Handlers) searchAllChatMessages(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		params := r.URL.Query()
		query := normalizeSearchText(params.Get("q"))
		scope := messageSearchScope{}
		scope.chatID, _ = strconv.ParseInt(params.Get("chat"), 10, 64)
		scope.sender = strings.ToLower(strings.TrimSpace(params.Get("sender")))
		scope.start, _ = strconv.ParseInt(params.Get("start"), 10, 64)
		scope.end, _ = strconv.ParseInt(params.Get("end"), 10, 64)
		scope.kind = params.Get("kind")
		if length := len([]rune(query)); length > 200 || length < 2 && (length != 0 || !scope.filtered()) {
			httpjson.Write(w, http.StatusOK, []messageSearchHit{})
			return
		}

		hits, err := h.indexedMessageSearch(r.Context(), currentUser(r).ID, query, scope)
		if err != nil {
			if r.Context().Err() == nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "could not search messages")
			}
			return
		}
		httpjson.Write(w, http.StatusOK, hits)
	}
}

// Private vault content and messages with a reveal condition are excluded from
// global previews. Extract visible fields so matches never depend on JSON keys.
func searchableMessageText(plaintext string, depth int) string {
	if depth >= 8 {
		return ""
	}
	var body struct {
		Type      string   `json:"type"`
		Text      string   `json:"text"`
		Caption   string   `json:"caption"`
		Name      string   `json:"name"`
		Title     string   `json:"title"`
		Question  string   `json:"question"`
		Items     []string `json:"items"`
		Options   []string `json:"options"`
		Inner     string   `json:"inner"`
		Label     string   `json:"label"`
		Sensitive bool     `json:"sensitive"`
		Spoiler   bool     `json:"spoiler"`
	}
	if err := json.Unmarshal([]byte(plaintext), &body); err != nil {
		if body.Type != "" {
			return ""
		}
		return plaintext
	}
	if body.Type == "" {
		return plaintext
	}
	if body.Sensitive || body.Spoiler {
		return ""
	}
	switch body.Type {
	case "sensitive", "service-otp":
		return ""
	case "forward":
		if body.Inner != "" {
			return searchableMessageText(body.Inner, depth+1)
		}
		return body.Text
	case "quoted-reply":
		return body.Text
	case "poll":
		return strings.Join(append([]string{body.Question}, body.Options...), " · ")
	case "checklist":
		return strings.Join(append([]string{body.Title}, body.Items...), " · ")
	case "location":
		return body.Label
	case "album":
		return body.Caption
	case "file":
		return strings.TrimSpace(body.Caption + " " + body.Name)
	case "system":
		if strings.HasPrefix(body.Text, "Frunicate: код входа\n") {
			return ""
		}
		return body.Text
	case "phone-call":
		return "Звонок"
	default:
		return ""
	}
}

// secretSearchHistory provides encrypted history without marking messages read.
// Search terms and decrypted content stay in the browser.
func (h *Handlers) secretSearchHistory(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
		scopedChat, _ := strconv.ParseInt(r.URL.Query().Get("chat"), 10, 64)
		sender := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sender")))
		start, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
		end, _ := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64)
		query := `SELECT m.id,m.chat_id,m.ciphertext,m.nonce,m.created_at,u.username,COALESCE(m.topic_id,0) FROM messages m
			JOIN users u ON u.id=m.sender_id
			JOIN chats c ON c.id=m.chat_id AND c.type='direct_secret'
			JOIN chat_members cm ON cm.chat_id=c.id AND cm.user_id=$1
			WHERE m.deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM message_view_once v WHERE v.message_id=m.id)
			AND (CAST($2 AS BIGINT) <= 0 OR m.id < $2) AND (CAST($3 AS BIGINT) <= 0 OR m.chat_id = $3)
			AND ($4 = '' OR LOWER(u.username) = $4)
			AND (CAST($5 AS BIGINT) <= 0 OR m.created_at >= $5)
			AND (CAST($6 AS BIGINT) <= 0 OR m.created_at < $6)
			ORDER BY m.id DESC LIMIT 200`
		rows, err := h.chat.db.QueryContext(r.Context(), query, currentUser(r).ID, before, scopedChat, sender, start, end)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not load encrypted history")
			return
		}
		defer rows.Close()
		type item struct {
			ID         int64     `json:"id"`
			ChatID     int64     `json:"chatId"`
			Ciphertext string    `json:"ciphertext"`
			Nonce      string    `json:"nonce"`
			From       string    `json:"from"`
			TopicID    int64     `json:"topicId,omitempty"`
			CreatedAt  time.Time `json:"createdAt"`
		}
		found := make([]item, 0, 200)
		for rows.Next() {
			var entry item
			var timestamp int64
			if err := rows.Scan(&entry.ID, &entry.ChatID, &entry.Ciphertext, &entry.Nonce, &timestamp, &entry.From, &entry.TopicID); err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "could not load encrypted history")
				return
			}
			entry.CreatedAt = time.Unix(timestamp, 0).UTC()
			found = append(found, entry)
		}
		if err := rows.Err(); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not load encrypted history")
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		httpjson.Write(w, http.StatusOK, found)
	}
}
