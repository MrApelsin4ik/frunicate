package chat

import (
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"p2pcalls/server/internal/httpjson"
)

type interactionStore interface {
	interactionReader
	Query(string, ...any) (*sql.Rows, error)
}

type checklistAddition struct {
	Key        int    `json:"key"`
	Text       string `json:"text,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
}

func loadChecklistAdditionKeys(db interactionStore, id int64) ([]int, error) {
	rows, err := db.Query(`SELECT item_key FROM checklist_additions WHERE message_id=$1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []int
	for rows.Next() {
		var key int
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		found = append(found, key)
	}
	return found, rows.Err()
}

func (h *Handlers) checklistAdditions(id int64) ([]checklistAddition, error) {
	rows, err := h.chat.db.Query(`SELECT item_key,payload FROM checklist_additions WHERE message_id=$1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []checklistAddition
	for rows.Next() {
		var encrypted []byte
		var key int
		if err := rows.Scan(&key, &encrypted); err != nil {
			return nil, err
		}
		data, err := h.cloud.DecryptBytes(encrypted)
		if err != nil {
			return nil, err
		}
		var item checklistAddition
		if err := json.Unmarshal(data, &item); err != nil {
			return nil, err
		}
		item.Key = key
		found = append(found, item)
	}
	return found, rows.Err()
}

func (h *Handlers) appendChecklistItem(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		id, msgErr := strconv.ParseInt(r.PathValue("msgId"), 10, 64)
		var item checklistAddition
		if err != nil || msgErr != nil || httpjson.Decode(r, &item) != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "Некорректный пункт чеклиста")
			return
		}
		err = h.saveChecklistAddition(chatID, id, currentUser(r).ID, item)
		switch {
		case errors.Is(err, errInteractiveForbidden):
			httpjson.WriteError(w, http.StatusForbidden, "Добавление пунктов недоступно")
		case err != nil:
			httpjson.WriteError(w, http.StatusBadRequest, "Не удалось добавить пункт")
		default:
			h.publishInteraction(id, "checklist")
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func (h *Handlers) saveChecklistAddition(chatID, id, userID int64, item checklistAddition) error {
	tx, err := h.chat.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var chatType string
	err = tx.QueryRow(`SELECT c.type FROM messages m JOIN chats c ON c.id=m.chat_id
		JOIN chat_members cm ON cm.chat_id=c.id AND cm.user_id=$1
		WHERE m.id=$2 AND m.chat_id=$3 AND m.deleted_at IS NULL`, userID, id, chatID).Scan(&chatType)
	if errors.Is(err, sql.ErrNoRows) {
		return errInteractiveForbidden
	}
	if err != nil {
		return err
	}
	policy, err := loadInteraction(tx, id)
	if err != nil {
		return err
	}
	if policy == nil || policy.Forwarded || policy.Kind != "checklist" || !policy.AllowAdd {
		return errInteractiveForbidden
	}
	added, err := loadChecklistAdditionKeys(tx, id)
	if err != nil {
		return err
	}
	if len(policy.Keys)+len(added) >= 30 {
		return errInteractiveForbidden
	}

	item.Key = 0
	item.Text = strings.TrimSpace(item.Text)
	if chatType == ChatTypeDirectSecret {
		if item.Text != "" || item.Ciphertext == "" || len(item.Ciphertext) > 12000 || item.Nonce == "" || len(item.Nonce) > 100 {
			return errors.New("invalid encrypted item")
		}
	} else if item.Text == "" || len([]rune(item.Text)) > 500 || item.Ciphertext != "" || item.Nonce != "" {
		return errors.New("invalid item")
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	payload, err := h.cloud.EncryptBytes(raw)
	if err != nil {
		return err
	}
	for {
		var idBytes [4]byte
		if _, err := rand.Read(idBytes[:]); err != nil {
			return err
		}
		key := int(binary.BigEndian.Uint32(idBytes[:]) & 0x7fffffff)
		if slices.Contains(policy.Keys, key) || slices.Contains(added, key) {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO checklist_additions(message_id,item_key,payload) VALUES($1,$2,$3)`, id, key, payload); err != nil {
			return err
		}
		return tx.Commit()
	}
}
