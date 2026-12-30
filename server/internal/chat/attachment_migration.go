package chat

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"slices"
)

const attachmentMigrationKey = "cloud_attachment_message_refs_v1"
const cloudChatTypes = "'direct_cloud', 'conference', 'group', 'saved', 'channel', 'service'"

// MigrateLegacyAttachmentReferences rebuilds links from the same envelopes
// rendered by clients. It uses bounded batches and commits the migration
// marker only after all links are recoverable. Unreferenced files are kept
// on disk; the migration changes only recipient access.
func (s *Service) MigrateLegacyAttachmentReferences(ctx context.Context, cipher *CloudCipher) error {
	var done bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM app_settings WHERE key=$1)`, attachmentMigrationKey).Scan(&done); err != nil || done {
		return err
	}

	// Preserve links created by the previous release before reading older
	// envelopes, including attachments referenced from forwarded messages.
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO attachment_message_refs (attachment_id, message_id)
		SELECT a.id, m.id FROM attachments a JOIN messages m ON m.id=a.published_message_id
		WHERE a.pending=0 AND m.deleted_at IS NULL
		ON CONFLICT DO NOTHING`); err != nil {
		return err
	}

	var cursor int64
	var unreadable int
	for {
		batch, err := s.legacyAttachmentMessages(ctx, cursor)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		skipped, err := s.migrateAttachmentBatch(ctx, cipher, batch)
		if err != nil {
			return err
		}
		unreadable += skipped
		cursor = batch[len(batch)-1].id
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE attachments SET published_message_id=NULL
		WHERE published_message_id=0 AND chat_id IN
		  (SELECT id FROM chats WHERE type IN (`+cloudChatTypes+`))`)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE attachments SET published_message_id=refs.message_id
		FROM (SELECT attachment_id, MAX(message_id) AS message_id FROM attachment_message_refs GROUP BY attachment_id) refs
		WHERE attachments.id=refs.attachment_id AND attachments.published_message_id IS NULL`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value) VALUES ($1,'1') ON CONFLICT DO NOTHING`, attachmentMigrationKey); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	slog.Info("cloud attachment references migrated", "legacy_rows", count, "unreadable_messages", unreadable)
	return nil
}

type legacyAttachmentMessage struct {
	id, chatID, senderID int64
	ciphertext, nonce    string
}

func (s *Service) legacyAttachmentMessages(ctx context.Context, after int64) ([]legacyAttachmentMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.id,m.chat_id,m.sender_id,m.ciphertext,m.nonce
		FROM messages m JOIN chats c ON c.id=m.chat_id
		WHERE m.id>$1 AND m.deleted_at IS NULL AND c.type IN (`+cloudChatTypes+`)
		  AND EXISTS(SELECT 1 FROM attachments a WHERE a.chat_id=m.chat_id AND a.sender_id=m.sender_id
		    AND a.published_message_id=0 AND a.pending=0)
		ORDER BY m.id LIMIT 250`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []legacyAttachmentMessage
	for rows.Next() {
		var item legacyAttachmentMessage
		if err := rows.Scan(&item.id, &item.chatID, &item.senderID, &item.ciphertext, &item.nonce); err != nil {
			return nil, err
		}
		batch = append(batch, item)
	}
	return batch, rows.Err()
}

func (s *Service) migrateAttachmentBatch(ctx context.Context, cipher *CloudCipher, batch []legacyAttachmentMessage) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var unreadable int
	for _, item := range batch {
		text, err := cipher.Decrypt(item.ciphertext, item.nonce)
		if err != nil {
			unreadable++
			continue
		}
		for _, attachmentID := range cloudAttachmentIDs(text) {
			if err := linkAttachment(tx, attachmentID, item.id, item.chatID, item.senderID); err != nil {
				return 0, err
			}
		}
	}
	return unreadable, tx.Commit()
}

func linkAttachment(tx *sql.Tx, attachmentID, messageID, chatID, senderID int64) error {
	_, err := tx.Exec(`INSERT INTO attachment_message_refs (attachment_id,message_id)
		SELECT id,$1 FROM attachments WHERE id=$2 AND chat_id=$3 AND sender_id=$4 AND pending=0
		ON CONFLICT DO NOTHING`, messageID, attachmentID, chatID, senderID)
	if err != nil {
		return fmt.Errorf("link attachment to message: %w", err)
	}
	return nil
}

// Publication and collection take the same attachment row lock. A file can
// have several live references while storing just one publication marker.
func publishMessageAttachments(tx *sql.Tx, attachmentIDs []int64, messageID, chatID, senderID int64) error {
	ids := slices.Clone(attachmentIDs)
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		if _, err := tx.Exec(`UPDATE attachments SET published_message_id=$1
			WHERE id=$2 AND chat_id=$3 AND sender_id=$4 AND pending=0`, messageID, id, chatID, senderID); err != nil {
			return err
		}
		if err := linkAttachment(tx, id, messageID, chatID, senderID); err != nil {
			return err
		}
	}
	return nil
}
