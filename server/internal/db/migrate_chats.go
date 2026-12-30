package db

import (
	"database/sql"
	"fmt"
	"time"
)

// migrateMessagesIntoChats backfills the chats/chat_members model
// introduced alongside cloud vs secret chats. It's idempotent -- only
// messages with chat_id still NULL are touched, so it's cheap and safe to
// run on every startup, including on a database that was never on the old
// schema at all (nothing to do).
//
// Every pre-existing message was end-to-end encrypted with the sender's
// device-bound key (there was no other kind yet), so each distinct
// sender/recipient pair becomes one direct_secret chat -- that's not a
// downgrade, it's just naming what those messages already were. A brand
// new direct_cloud chat with the same contact starts empty; the server has
// no way to retroactively decrypt history it was never able to read.
func migrateMessagesIntoChats(sqlDB *sql.DB) error {
	rows, err := sqlDB.Query(`
		SELECT DISTINCT sender_id, recipient_id FROM messages
		WHERE chat_id IS NULL AND sender_id < recipient_id
		UNION
		SELECT DISTINCT recipient_id, sender_id FROM messages
		WHERE chat_id IS NULL AND recipient_id < sender_id
	`)
	if err != nil {
		return fmt.Errorf("find unmigrated pairs: %w", err)
	}
	type pair struct{ a, b int64 }
	var pairs []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.a, &p.b); err != nil {
			rows.Close()
			return fmt.Errorf("scan pair: %w", err)
		}
		pairs = append(pairs, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()

	for _, p := range pairs {
		if err := migrateOnePair(sqlDB, p.a, p.b); err != nil {
			return fmt.Errorf("migrate pair (%d,%d): %w", p.a, p.b, err)
		}
	}
	return nil
}

func migrateOnePair(sqlDB *sql.DB, userA, userB int64) error {
	tx, err := sqlDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().Unix()
	res, err := tx.Exec(`INSERT INTO chats (type, created_at) VALUES ('direct_secret', ?)`, now)
	if err != nil {
		return fmt.Errorf("insert chat: %w", err)
	}
	chatID, err := res.LastInsertId()
	if err != nil {
		return err
	}

	for _, uid := range [2]int64{userA, userB} {
		if _, err := tx.Exec(
			`INSERT INTO chat_members (chat_id, user_id, role, joined_at) VALUES (?, ?, 'member', ?)`,
			chatID, uid, now,
		); err != nil {
			return fmt.Errorf("insert chat member: %w", err)
		}
	}

	if _, err := tx.Exec(
		`UPDATE messages SET chat_id = ?
		 WHERE chat_id IS NULL AND ((sender_id = ? AND recipient_id = ?) OR (sender_id = ? AND recipient_id = ?))`,
		chatID, userA, userB, userB, userA,
	); err != nil {
		return fmt.Errorf("backfill chat_id: %w", err)
	}

	return tx.Commit()
}
