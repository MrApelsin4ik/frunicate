package chat

import (
	"database/sql"
	"encoding/json"
)

type sidebarChat struct {
	archived     bool
	markedUnread bool
	pinOrder     sql.NullInt64
	mutedUntil   sql.NullInt64
	folders      map[string]int
}

func (s *Service) sidebarChats(userID int64) (map[int64]*sidebarChat, error) {
	rows, err := s.db.Query(`
		SELECT chat_id, archived, marked_unread, pin_order, muted_until, '' FROM chat_members
		WHERE user_id = $1 AND (archived <> 0 OR marked_unread <> 0 OR pin_order IS NOT NULL OR muted_until IS NOT NULL)
		UNION ALL
		SELECT chat_id, 0, 0, pin_order, NULL, folder FROM chat_folder_pins WHERE user_id = $2`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chats := make(map[int64]*sidebarChat)
	for rows.Next() {
		var chatID int64
		var archived, markedUnread bool
		var order, mutedUntil sql.NullInt64
		var folder string
		if err := rows.Scan(&chatID, &archived, &markedUnread, &order, &mutedUntil, &folder); err != nil {
			return nil, err
		}
		entry := chats[chatID]
		if entry == nil {
			entry = &sidebarChat{folders: make(map[string]int)}
			chats[chatID] = entry
		}
		if folder == "" {
			entry.archived, entry.markedUnread, entry.pinOrder, entry.mutedUntil = archived, markedUnread, order, mutedUntil
		} else {
			entry.folders[folder] = int(order.Int64)
		}
	}
	return chats, rows.Err()
}

func (s *Service) setArchived(userID, chatID int64, archived bool) (bool, error) {
	result, err := s.db.Exec(`
		UPDATE chat_members SET archived = CASE WHEN $1 THEN 1 ELSE 0 END WHERE user_id = $2 AND chat_id = $3
		AND EXISTS (SELECT 1 FROM chats WHERE id = $4 AND type <> 'saved')`, archived, userID, chatID, chatID)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows != 0, err
}

func (s *Service) setMarkedUnread(userID, chatID int64, unread bool) (bool, error) {
	result, err := s.db.Exec(`
		UPDATE chat_members SET marked_unread = CASE WHEN $1 THEN 1 ELSE 0 END WHERE user_id = $2 AND chat_id = $3`, unread, userID, chatID)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows != 0, err
}

func (s *Service) setMutedUntil(userID, chatID, until int64, importing bool) (int64, error) {
	var saved int64
	err := s.db.QueryRow(`
		UPDATE chat_members SET muted_until = CASE WHEN $4 THEN COALESCE(muted_until, $1) ELSE $1 END
		WHERE user_id = $2 AND chat_id = $3 RETURNING muted_until`, until, userID, chatID, importing).Scan(&saved)
	return saved, err
}

func (s *Service) setSidebarPin(userID, chatID int64, folder string, pinned bool) error {
	if folder == "" {
		if !pinned {
			_, err := s.db.Exec(`UPDATE chat_members SET pin_order = NULL WHERE chat_id = $1 AND user_id = $2`, chatID, userID)
			return err
		}
		_, err := s.db.Exec(`
			UPDATE chat_members SET pin_order = (SELECT COALESCE(MAX(pin_order), -1) + 1 FROM chat_members WHERE user_id = $1)
			WHERE chat_id = $2 AND user_id = $3 AND pin_order IS NULL`, userID, chatID, userID)
		return err
	}

	if !pinned {
		_, err := s.db.Exec(`DELETE FROM chat_folder_pins WHERE chat_id = $1 AND user_id = $2 AND folder = $3`, chatID, userID, folder)
		return err
	}
	_, err := s.db.Exec(`
		INSERT INTO chat_folder_pins (chat_id, user_id, folder, pin_order)
		SELECT chat_id, user_id, $1, (
			SELECT COALESCE(MAX(pin_order), -1) + 1 FROM chat_folder_pins WHERE user_id = $2 AND folder = $3
		) FROM chat_members WHERE chat_id = $4 AND user_id = $5 ON CONFLICT DO NOTHING`, folder, userID, folder, chatID, userID)
	return err
}

func (s *Service) reorderSidebarPins(userID int64, folder string, chatIDs []int64) error {
	encoded, err := json.Marshal(chatIDs)
	if err != nil {
		return err
	}

	// Reuse the selected pins' slots. Filtered, concurrently added and archived
	// pins elsewhere in the list keep their positions.
	table := "chat_members"
	scope := "user_id = $2"
	if folder != "" {
		table = "chat_folder_pins"
		scope = "user_id = $2 AND folder = $3"
	}
	args := []any{string(encoded), userID}
	if folder != "" {
		args = append(args, folder)
	}
	_, err = s.db.Exec(`
		WITH eligible AS MATERIALIZED (
			SELECT p.chat_id, p.pin_order, MIN(r.key) AS requested
			FROM `+table+` p JOIN `+jsonIDRows(s.db, "$1")+` AS r ON CAST(r.value AS BIGINT) = p.chat_id
			WHERE `+scope+` AND p.pin_order IS NOT NULL GROUP BY p.chat_id, p.pin_order
		),
		requested AS (
			SELECT chat_id, ROW_NUMBER() OVER (ORDER BY requested) AS index_no FROM eligible
		),
		positions AS (
			SELECT pin_order, ROW_NUMBER() OVER (ORDER BY pin_order, chat_id) AS index_no FROM eligible
		)
		UPDATE `+table+`
		SET pin_order = (SELECT positions.pin_order FROM requested JOIN positions USING (index_no) WHERE requested.chat_id = `+table+`.chat_id)
		WHERE `+scope+` AND chat_id IN (SELECT chat_id FROM eligible)`, args...)
	return err
}
