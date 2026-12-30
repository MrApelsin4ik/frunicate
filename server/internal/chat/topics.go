package chat

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"p2pcalls/server/internal/httpjson"
)

var (
	errTopicMissing = errors.New("topic not found")
	errTopicClosed  = errors.New("topic is closed")
	errTopicReply   = errors.New("reply must refer to a message in the same topic")
)

type Topic struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	General     bool   `json:"general"`
	Closed      bool   `json:"closed"`
	Unread      int    `json:"unreadCount"`
	LastMessage int64  `json:"lastMessageId,omitempty"`
	Preview     string `json:"preview,omitempty"`
}

func findTopic(conn interface{ QueryRow(string, ...any) *sql.Row }, chatID, requested int64) (id int64, closed bool, err error) {
	err = conn.QueryRow(`SELECT id,closed FROM chat_topics WHERE chat_id = $1
		AND ((CAST($2 AS BIGINT) = 0 AND is_general = 1) OR id = $2)`, chatID, requested).Scan(&id, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		if requested != 0 {
			return 0, false, errTopicMissing
		}
		return 0, false, nil
	}
	return
}

func writableTopic(tx *sql.Tx, chatID, userID, requested, replyTo int64) (int64, error) {
	id, closed, err := findTopic(tx, chatID, requested)
	if err != nil || id == 0 {
		return id, err
	}
	var member bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM chat_members WHERE chat_id=$1 AND user_id=$2)`, chatID, userID).Scan(&member); err != nil {
		return 0, err
	}
	if !member {
		return 0, errTopicMissing
	}
	if closed {
		return 0, errTopicClosed
	}
	if replyTo != 0 {
		var valid bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE id=$1 AND chat_id=$2 AND topic_id=$3 AND deleted_at IS NULL)`,
			replyTo, chatID, id).Scan(&valid)
		if err != nil {
			return 0, err
		}
		if !valid {
			return 0, errTopicReply
		}
	}
	return id, nil
}

func (s *Service) topicLists(userID int64) (map[int64][]Topic, error) {
	rows, err := s.db.Query(`SELECT t.chat_id,t.id,t.title,t.is_general,t.closed,
		(SELECT COUNT(*) FROM messages m WHERE m.topic_id=t.id AND m.deleted_at IS NULL
			AND m.sender_id<>$1 AND m.id>COALESCE(r.last_message_id,0)),
		COALESCE((SELECT MAX(id) FROM messages WHERE topic_id=t.id AND deleted_at IS NULL),0)
		FROM chat_topics t JOIN chat_members cm ON cm.chat_id=t.chat_id AND cm.user_id=$2
		LEFT JOIN chat_topic_reads r ON r.topic_id=t.id AND r.user_id=cm.user_id
		ORDER BY t.is_general DESC,t.id`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[int64][]Topic)
	for rows.Next() {
		var chatID int64
		var t Topic
		if err := rows.Scan(&chatID, &t.ID, &t.Title, &t.General, &t.Closed, &t.Unread, &t.LastMessage); err != nil {
			return nil, err
		}
		result[chatID] = append(result[chatID], t)
	}
	return result, rows.Err()
}

func (s *Service) changeTopic(chatID, actor, topicID int64, enable bool, title string, closed *bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role string
	err = tx.QueryRow(`SELECT m.role FROM chat_members m JOIN chats c ON c.id=m.chat_id
		WHERE c.id=$1 AND c.type='group' AND m.user_id=$2`, chatID, actor).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && role != "owner" && role != "admin") {
		return errTopicMissing
	}
	if err != nil {
		return err
	}
	general, _, err := findTopic(tx, chatID, 0)
	if err != nil {
		return err
	}
	switch {
	case enable && general == 0:
		var id int64
		if err := tx.QueryRow(`INSERT INTO chat_topics(chat_id,title,is_general) VALUES ($1, 'Общее', 1) RETURNING id`, chatID).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE messages SET topic_id=$1 WHERE chat_id=$2 AND topic_id IS NULL`, id, chatID); err != nil {
			return err
		}
		// Existing history is the starting point for the new unread counters.
		if _, err := tx.Exec(`INSERT INTO chat_topic_reads(topic_id,user_id,last_message_id)
			SELECT $1, user_id, COALESCE((SELECT MAX(id) FROM messages WHERE topic_id=$2),0)
			FROM chat_members WHERE chat_id=$3`, id, id, chatID); err != nil {
			return err
		}
	case enable:
	case general == 0:
		return errTopicMissing
	case topicID == 0:
		if _, err := tx.Exec(`INSERT INTO chat_topics(chat_id,title) VALUES ($1,$2)`, chatID, title); err != nil {
			return err
		}
	default:
		if _, _, err := findTopic(tx, chatID, topicID); err != nil {
			return err
		}
		if topicID == general && closed != nil && *closed {
			return errTopicClosed
		}
		if _, err := tx.Exec(`UPDATE chat_topics SET title=COALESCE(NULLIF($1,''),title),closed=CASE WHEN $2 THEN 1 WHEN NOT $2 THEN 0 ELSE closed END WHERE id=$3`,
			title, closed, topicID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) readTopic(chatID, topicID, userID, through int64) error {
	res, err := s.db.Exec(`INSERT INTO chat_topic_reads(topic_id,user_id,last_message_id)
		SELECT $1,$2,id FROM messages WHERE id=$3 AND chat_id=$4 AND topic_id=$5
		  AND EXISTS(SELECT 1 FROM chat_members WHERE chat_id=$6 AND user_id=$7)
		ON CONFLICT(topic_id,user_id) DO UPDATE SET last_message_id=CASE WHEN chat_topic_reads.last_message_id > excluded.last_message_id THEN chat_topic_reads.last_message_id ELSE excluded.last_message_id END`,
		topicID, userID, through, chatID, topicID, chatID, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return errTopicMissing
	}
	return err
}

func writeTopicError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, errTopicMissing):
		status = http.StatusNotFound
	case errors.Is(err, errTopicClosed):
		status = http.StatusConflict
	case errors.Is(err, errTopicReply):
		status = http.StatusBadRequest
	}
	if status == http.StatusInternalServerError {
		httpjson.WriteError(w, status, "could not process topic")
		return
	}
	httpjson.WriteError(w, status, err.Error())
}

func (h *Handlers) scopedTopic(w http.ResponseWriter, r *http.Request, chatID int64) (int64, bool) {
	var requested int64
	if value := r.URL.Query().Get("topic"); value != "" {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid topic")
			return 0, false
		}
		requested = id
	}
	id, _, err := findTopic(h.chat.db, chatID, requested)
	if err != nil {
		writeTopicError(w, err)
		return 0, false
	}
	return id, true
}

func (h *Handlers) topics(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || chatID <= 0 {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid chat id")
			return
		}
		self := currentUser(r)
		role, err := h.chat.MemberRole(chatID, self.ID)
		if err != nil || role == "" {
			writeTopicError(w, errTopicMissing)
			return
		}
		if r.Method != http.MethodGet {
			var req struct {
				Title   string `json:"title"`
				Enable  bool   `json:"enable"`
				Closed  *bool  `json:"closed"`
				Through int64  `json:"through"`
			}
			if httpjson.Decode(r, &req) != nil {
				httpjson.WriteError(w, http.StatusBadRequest, "invalid topic request")
				return
			}
			var topicID int64
			if value := r.PathValue("topic"); value != "" {
				topicID, err = strconv.ParseInt(value, 10, 64)
				if err != nil || topicID <= 0 {
					httpjson.WriteError(w, http.StatusBadRequest, "invalid topic id")
					return
				}
			}
			if req.Through > 0 && r.Method == http.MethodPut && topicID != 0 {
				if err = h.chat.readTopic(chatID, topicID, self.ID, req.Through); err != nil {
					writeTopicError(w, err)
				} else {
					h.presence.Push(self.Username, map[string]any{"type": "chat-topic-read", "chatId": chatID})
					w.WriteHeader(http.StatusNoContent)
				}
				return
			}
			if role != "owner" && role != "admin" {
				httpjson.WriteError(w, http.StatusForbidden, "only group owners can manage topics")
				return
			}
			title := strings.TrimSpace(req.Title)
			if utf8.RuneCountInString(title) > 100 || (!req.Enable && title == "" && (topicID == 0 || req.Closed == nil)) ||
				(req.Enable && (r.Method != http.MethodPost || topicID != 0)) {
				httpjson.WriteError(w, http.StatusBadRequest, "invalid topic title or action")
				return
			}
			if err = h.chat.changeTopic(chatID, self.ID, topicID, req.Enable, title, req.Closed); err != nil {
				writeTopicError(w, err)
				return
			}
			h.pushToChat(chatID, map[string]any{"type": "chat-topics-changed", "chatId": chatID})
		}
		list, err := h.chat.topicLists(self.ID)
		if err != nil {
			writeTopicError(w, err)
			return
		}
		items := list[chatID]
		if items == nil {
			items = []Topic{}
		}
		for i := range items {
			if items[i].LastMessage == 0 {
				continue
			}
			m, err := h.chat.GetMessage(items[i].LastMessage)
			if err != nil || m == nil {
				continue
			}
			if limited, err := h.chat.IsViewLimited(m.ID); limited || err != nil {
				items[i].Preview = "Сообщение с ограниченным просмотром"
				continue
			}
			text, err := h.cloud.Decrypt(m.Ciphertext, m.Nonce)
			if err == nil {
				items[i].Preview = inlineSpoiler.ReplaceAllString(searchableMessageText(text, 0), "▧")
			}
		}
		httpjson.Write(w, http.StatusOK, items)
	}
}

func (h *Handlers) pushToChat(chatID int64, payload map[string]any) {
	members, err := h.chat.ListMembers(chatID)
	if err != nil {
		return
	}
	for _, member := range members {
		if user, err := h.auth.GetUserByID(member.UserID); err == nil && user != nil {
			h.presence.Push(user.Username, payload)
		}
	}
}
