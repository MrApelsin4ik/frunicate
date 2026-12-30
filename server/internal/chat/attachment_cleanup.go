package chat

import (
	"database/sql"
	"errors"
	"time"
)

const detachedAttachment = `published_message_id > 0 AND pending=0
	AND NOT EXISTS(SELECT 1 FROM attachment_message_refs WHERE attachment_id=attachments.id)`

// SweepDetached reclaims files formerly published in deleted or edited cloud
// messages. A saved or forwarded copy with a live reference keeps its file.
func (a *AttachmentStore) SweepDetached(before time.Time) error {
	rows, err := a.db.Query(`SELECT id FROM attachments WHERE created_at<$1 AND `+detachedAttachment+` ORDER BY id LIMIT 250`, before.Unix())
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		unlock := a.lock(id)
		err := a.collectDetached(id)
		unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func (a *AttachmentStore) collectDetached(id int64) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A write locks the row on PostgreSQL and acquires the write transaction
	// on SQLite. Recheck the references in a separate statement.
	if _, err := tx.Exec(`UPDATE attachments SET size=size WHERE id=$1`, id); err != nil {
		return err
	}
	var deleted int64
	err = tx.QueryRow(`DELETE FROM attachments WHERE id=$1 AND `+detachedAttachment+` RETURNING id`, id).Scan(&deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return a.removeFiles(deleted)
}
