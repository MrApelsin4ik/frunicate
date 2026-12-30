// Package db opens application storage and applies the schema.
package db

import (
	"database/sql"
	_ "embed"
	"fmt"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

//go:embed message_search.sql
var messageSearchSQL string

// Open opens (creating if needed) the SQLite database at path and applies the schema.
func Open(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)", path)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite handles one writer at a time; a single connection avoids
	// "database is locked" errors under the WAL journal mode above.
	sqlDB.SetMaxOpenConns(1)

	if _, err := sqlDB.Exec(schemaSQL); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := migrate(sqlDB); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	// Only safe to create once migrate() above has added messages.chat_id.
	if _, err := sqlDB.Exec(messageIndexesSQL); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("create chat_id index: %w", err)
	}
	if err := migrateMessagesIntoChats(sqlDB); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("migrate messages into chats: %w", err)
	}
	if _, err := sqlDB.Exec(messageSearchSQL); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("create search change log: %w", err)
	}
	return sqlDB, nil
}

const messageIndexesSQL = `CREATE INDEX IF NOT EXISTS idx_messages_chat ON messages(chat_id, id);
	CREATE INDEX IF NOT EXISTS idx_messages_topic ON messages(topic_id, id);
	CREATE INDEX IF NOT EXISTS idx_messages_unread_chat ON messages(recipient_id, chat_id) WHERE read_at IS NULL`

// Columns added after a database might already have been created.
var columns = []struct{ table, column, ddl string }{
	{"users", "security_version", "ALTER TABLE users ADD COLUMN security_version BIGINT NOT NULL DEFAULT 0"},
	{"users", "avatar", "ALTER TABLE users ADD COLUMN avatar TEXT"},
	{"users", "public_key", "ALTER TABLE users ADD COLUMN public_key TEXT"},
	{"registration_tokens", "max_uses", "ALTER TABLE registration_tokens ADD COLUMN max_uses INTEGER NOT NULL DEFAULT 1"},
	{"registration_tokens", "use_count", "ALTER TABLE registration_tokens ADD COLUMN use_count INTEGER NOT NULL DEFAULT 0"},
	{"messages", "chat_id", "ALTER TABLE messages ADD COLUMN chat_id INTEGER REFERENCES chats(id) ON DELETE CASCADE"},
	{"messages", "edited_at", "ALTER TABLE messages ADD COLUMN edited_at INTEGER"},
	{"messages", "deleted_at", "ALTER TABLE messages ADD COLUMN deleted_at INTEGER"},
	{"attachments", "chat_id", "ALTER TABLE attachments ADD COLUMN chat_id INTEGER REFERENCES chats(id) ON DELETE CASCADE"},
	{"attachments", "pending", "ALTER TABLE attachments ADD COLUMN pending INTEGER NOT NULL DEFAULT 0"},
	{"attachments", "plain_size", "ALTER TABLE attachments ADD COLUMN plain_size BIGINT NOT NULL DEFAULT -1"},
	{"attachments", "published_message_id", "ALTER TABLE attachments ADD COLUMN published_message_id BIGINT DEFAULT 0"},
	{"chats", "auto_delete_seconds", "ALTER TABLE chats ADD COLUMN auto_delete_seconds INTEGER NOT NULL DEFAULT 0"},
	{"messages", "pinned_at", "ALTER TABLE messages ADD COLUMN pinned_at INTEGER"},
	{"sessions", "last_active_at", "ALTER TABLE sessions ADD COLUMN last_active_at INTEGER"},
	{"sessions", "user_agent", "ALTER TABLE sessions ADD COLUMN user_agent TEXT"},
	{"users", "email", "ALTER TABLE users ADD COLUMN email TEXT"},
	{"users", "email_verified_at", "ALTER TABLE users ADD COLUMN email_verified_at INTEGER"},
	{"users", "two_factor_enabled", "ALTER TABLE users ADD COLUMN two_factor_enabled INTEGER NOT NULL DEFAULT 0"},
	{"users", "verification_channel", "ALTER TABLE users ADD COLUMN verification_channel TEXT NOT NULL DEFAULT 'email'"},
	{"messages", "topic_id", "ALTER TABLE messages ADD COLUMN topic_id INTEGER REFERENCES chat_topics(id) ON DELETE CASCADE"},
	{"messages", "reply_to_id", "ALTER TABLE messages ADD COLUMN reply_to_id INTEGER REFERENCES messages(id) ON DELETE SET NULL"},
	{"chats", "background", "ALTER TABLE chats ADD COLUMN background TEXT"},
	{"users", "avatars_json", "ALTER TABLE users ADD COLUMN avatars_json TEXT NOT NULL DEFAULT '[]'"},
	{"users", "is_bot", "ALTER TABLE users ADD COLUMN is_bot INTEGER NOT NULL DEFAULT 0"},
	{"users", "bot_token", "ALTER TABLE users ADD COLUMN bot_token TEXT"},
	{"sessions", "ip", "ALTER TABLE sessions ADD COLUMN ip TEXT"},
	{"users", "totp_secret", "ALTER TABLE users ADD COLUMN totp_secret TEXT"},
	{"users", "totp_enabled", "ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0"},
	{"chat_members", "pin_order", "ALTER TABLE chat_members ADD COLUMN pin_order INTEGER"},
	{"chat_members", "archived", "ALTER TABLE chat_members ADD COLUMN archived INTEGER NOT NULL DEFAULT 0"},
	{"chat_members", "marked_unread", "ALTER TABLE chat_members ADD COLUMN marked_unread INTEGER NOT NULL DEFAULT 0"},
	{"chat_members", "muted_until", "ALTER TABLE chat_members ADD COLUMN muted_until BIGINT"},
	{"conference_history", "limited_mode", "ALTER TABLE conference_history ADD COLUMN limited_mode INTEGER NOT NULL DEFAULT 0"},
	{"conference_history", "title", "ALTER TABLE conference_history ADD COLUMN title TEXT NOT NULL DEFAULT ''"},
	{"conference_history", "participant_permissions", "ALTER TABLE conference_history ADD COLUMN participant_permissions INTEGER NOT NULL DEFAULT 71"},
	{"conference_history", "broadcast_limit", "ALTER TABLE conference_history ADD COLUMN broadcast_limit INTEGER NOT NULL DEFAULT 1"},
	{"conference_history", "suppress_other_video", "ALTER TABLE conference_history ADD COLUMN suppress_other_video INTEGER NOT NULL DEFAULT 0"},
	// P2P broadcasting: disallowed by default in owner-run conferences, with a
	// ceiling the owner sets once for everyone (participants may go lower).
	{"conference_history", "p2p_broadcast", "ALTER TABLE conference_history ADD COLUMN p2p_broadcast INTEGER NOT NULL DEFAULT 0"},
	{"conference_history", "p2p_max_height", "ALTER TABLE conference_history ADD COLUMN p2p_max_height INTEGER NOT NULL DEFAULT 720"},
	{"conference_history", "p2p_max_fps", "ALTER TABLE conference_history ADD COLUMN p2p_max_fps INTEGER NOT NULL DEFAULT 30"},
	// Local recording on the participant's own device; in an equal conference
	// it is always allowed, in an owner-run one only when enabled here.
	{"conference_history", "local_recording", "ALTER TABLE conference_history ADD COLUMN local_recording INTEGER NOT NULL DEFAULT 0"},
	{"sessions", "city", "ALTER TABLE sessions ADD COLUMN city TEXT"},
	{"users", "bio", "ALTER TABLE users ADD COLUMN bio TEXT"},
	{"interactive_messages", "allow_add", "ALTER TABLE interactive_messages ADD COLUMN allow_add INTEGER NOT NULL DEFAULT 0"},
	{"conference_recordings", "heartbeat_at", "ALTER TABLE conference_recordings ADD COLUMN heartbeat_at INTEGER NOT NULL DEFAULT 0"},
	{"conference_recordings", "stop_requested_at", "ALTER TABLE conference_recordings ADD COLUMN stop_requested_at INTEGER"},
	{"conference_recordings", "session_id", "ALTER TABLE conference_recordings ADD COLUMN session_id TEXT"},
	{"conference_recordings", "creator_session", "ALTER TABLE conference_recordings ADD COLUMN creator_session TEXT"},
	// Imported local recordings are stored with started_at = import time (so the
	// upload window applies) while the original recording time is kept here for
	// display and chat alignment.
	{"conference_recordings", "source_started_at", "ALTER TABLE conference_recordings ADD COLUMN source_started_at BIGINT NOT NULL DEFAULT 0"},
	{"conference_recording_tracks", "size_bytes", "ALTER TABLE conference_recording_tracks ADD COLUMN size_bytes BIGINT NOT NULL DEFAULT 0"},
	{"conference_recording_tracks", "chunks", "ALTER TABLE conference_recording_tracks ADD COLUMN chunks INTEGER NOT NULL DEFAULT 0"},
	{"login_challenges", "delivery_claimed", "ALTER TABLE login_challenges ADD COLUMN delivery_claimed INTEGER NOT NULL DEFAULT 0"},
	{"verification_codes", "attempts", "ALTER TABLE verification_codes ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0"},
}

const copyConferenceTitlesSQL = `
	UPDATE conference_history SET title=(
		SELECT c.title FROM chats c WHERE c.type='conference' AND c.conference_room_code=conference_history.room_code
	) WHERE title='' AND EXISTS (
		SELECT 1 FROM chats c WHERE c.type='conference' AND c.conference_room_code=conference_history.room_code
		AND c.title<>'' AND c.title<>'Конференция ' || conference_history.room_code
	)`

func migrate(sqlDB *sql.DB) error {
	for _, c := range columns {
		exists, err := hasColumn(sqlDB, c.table, c.column)
		if err != nil {
			return fmt.Errorf("check column %s.%s: %w", c.table, c.column, err)
		}
		if exists {
			continue
		}
		if _, err := sqlDB.Exec(c.ddl); err != nil {
			return fmt.Errorf("add column %s.%s: %w", c.table, c.column, err)
		}
	}
	if _, err := sqlDB.Exec(copyConferenceTitlesSQL); err != nil {
		return fmt.Errorf("copy conference titles: %w", err)
	}
	return nil
}

func hasColumn(sqlDB *sql.DB, table, column string) (bool, error) {
	rows, err := sqlDB.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dfltValue any
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}
