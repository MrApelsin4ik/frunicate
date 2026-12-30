package chat

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"p2pcalls/server/internal/httpjson"
)

type androidMediaFile struct {
	ID     int64  `json:"id"`
	ChatID int64  `json:"chatId"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	MIME   string `json:"mime"`
	Bytes  int64  `json:"bytes"`
}

func mediaKind(mime, kind string) string {
	switch {
	case kind == "sticker":
		return "sticker"
	case strings.HasPrefix(mime, "image/"):
		return "photo"
	case strings.HasPrefix(mime, "video/"):
		return "video"
	case strings.HasPrefix(mime, "audio/"):
		return "audio"
	default:
		return "document"
	}
}

func envelopeMedia(text string) (files []androidMediaFile, safe bool) {
	type file struct {
		ID   int64  `json:"attachmentId"`
		Name string `json:"filename"`
		MIME string `json:"mimeType"`
		Kind string `json:"kind"`
	}
	for range 8 {
		var body struct {
			file
			Type      string `json:"type"`
			Inner     string `json:"inner"`
			Sensitive bool   `json:"sensitive"`
			Spoiler   bool   `json:"spoiler"`
			Files     []file `json:"files"`
		}
		if json.Unmarshal([]byte(text), &body) != nil || body.Sensitive || body.Spoiler {
			return nil, false
		}
		switch body.Type {
		case "forward":
			text = body.Inner
			continue
		case "file":
			body.Files = []file{body.file}
		case "album":
		default:
			return nil, body.Type != "sensitive" && body.Type != "service-otp"
		}
		for _, item := range body.Files {
			files = append(files, androidMediaFile{ID: item.ID, Name: item.Name, MIME: item.MIME, Kind: mediaKind(item.MIME, item.Kind)})
		}
		return files, true
	}
	return nil, false
}

func (h *Handlers) androidMedia(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := h.chat.db.QueryContext(r.Context(), `SELECT a.id, a.chat_id, a.plain_size, m.ciphertext, m.nonce
			FROM attachments a
			JOIN messages m ON m.id=a.published_message_id AND m.chat_id=a.chat_id
			JOIN chats c ON c.id=a.chat_id AND c.type IN ('direct_cloud','group','channel','conference','saved')
			JOIN chat_members cm ON cm.chat_id=c.id AND cm.user_id=$1
			WHERE a.pending=0 AND a.plain_size BETWEEN 1 AND 67108864 AND m.created_at >= $2
				AND m.deleted_at IS NULL AND COALESCE(c.auto_delete_seconds,0)=0
				AND NOT EXISTS (SELECT 1 FROM view_limited_attachments v WHERE v.attachment_id=a.id)
				AND NOT EXISTS (SELECT 1 FROM message_view_once v WHERE v.message_id=m.id)
			ORDER BY m.id DESC, a.id DESC LIMIT 300`, currentUser(r).ID, time.Now().AddDate(0, 0, -7).Unix())
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not list media")
			return
		}
		defer rows.Close()

		files := make([]androidMediaFile, 0)
		for rows.Next() {
			var id, chatID, size int64
			var ciphertext, nonce string
			if err := rows.Scan(&id, &chatID, &size, &ciphertext, &nonce); err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "could not list media")
				return
			}
			text, err := h.cloud.Decrypt(ciphertext, nonce)
			if err != nil {
				continue
			}
			items, safe := envelopeMedia(text)
			if !safe {
				continue
			}
			for _, file := range items {
				if file.ID == id {
					file.ChatID, file.Bytes = chatID, size
					files = append(files, file)
					break
				}
			}
		}
		if rows.Err() != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not list media")
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		httpjson.Write(w, http.StatusOK, files)
	}
}
