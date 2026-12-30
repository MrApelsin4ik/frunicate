// Package chat implements storage and delivery for end-to-end encrypted
// direct messages between accounts. The server only ever handles
// ciphertext + nonce -- it has no key capable of reading a message, that's
// derived client-side per conversation from each user's ECDH keypair (see
// users.public_key in the auth package; the private half never leaves the
// browser). This package's job is just: store the encrypted blob, hand back
// history, and push new ones to the recipient live if they're connected.
package chat

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type Message struct {
	replayed    bool
	interaction *interaction
	unarchived  map[int64]bool
	ID          int64
	ChatID      int64
	TopicID     int64
	SenderID    int64
	RecipientID int64
	Ciphertext  string
	Nonce       string
	CreatedAt   time.Time
	ReadAt      *time.Time
	EditedAt    *time.Time
	DeletedAt   *time.Time
	PinnedAt    *time.Time
	ReplyToID   *int64
}

// Chat types. direct_cloud and direct_secret are both 2-member chats with
// the same contact -- see cloudcipher.go for what actually differs between
// them. group/conference aren't created anywhere yet (later phases).
const (
	ChatTypeDirectCloud  = "direct_cloud"
	ChatTypeDirectSecret = "direct_secret"
	ChatTypeGroup        = "group"
	ChatTypeConference   = "conference"
	// ChatTypeSaved is a "message yourself" chat, exactly one member (no
	// second party) -- unlike a direct chat, sender and recipient are the
	// same account.
	ChatTypeSaved   = "saved"
	ChatTypeService = "service"
	// ChatTypeChannel is broadcast-only (H11): every member can read, but
	// only chat_members rows with role 'owner' or 'admin' may post --
	// enforced in sendChatMessage, not here. Everyone else is a read-only
	// subscriber (role 'member').
	ChatTypeChannel = "channel"
)

type Chat struct {
	ID                 int64
	Type               string
	Title              string
	ConferenceRoomCode string
	CreatedAt          time.Time
	AutoDeleteSeconds  int
	// Background is a shared-with-everyone chat background choice (see
	// SetChatBackground) -- empty means "no shared background set", which
	// the frontend falls back to its own per-device default for. A
	// "for me only" background is purely a frontend localStorage
	// preference, never written here.
	Background string
}

type Service struct {
	db *sql.DB
}

func NewService(db *sql.DB) *Service {
	return &Service{db: db}
}

func scanChat(row interface{ Scan(...any) error }) (*Chat, error) {
	var c Chat
	var title, roomCode, background sql.NullString
	var createdAt int64
	if err := row.Scan(&c.ID, &c.Type, &title, &roomCode, &createdAt, &c.AutoDeleteSeconds, &background); err != nil {
		return nil, err
	}
	c.Title = title.String
	c.ConferenceRoomCode = roomCode.String
	c.CreatedAt = time.Unix(createdAt, 0)
	c.Background = background.String
	return &c, nil
}

const chatColumns = "id, type, title, conference_room_code, created_at, auto_delete_seconds, background"

func (s *Service) SetChatBackground(chatID int64, background string) error {
	var arg any
	if background != "" {
		arg = background
	}
	if _, err := s.db.Exec(`UPDATE chats SET background = $1 WHERE id = $2`, arg, chatID); err != nil {
		return fmt.Errorf("set chat background: %w", err)
	}
	return nil
}

var errSecretChatContactsOnly = errors.New("secret chats from contacts only")

// GetOrCreateDirectChat returns the existing 2-member chat of chatType
// between userA and userB, creating it (plus both chat_members rows) if
// this is their first message of that kind.
func (s *Service) GetOrCreateDirectChat(userA, userB int64, chatType string) (*Chat, error) {
	return s.openDirectChat(userA, userB, chatType, true)
}

func (s *Service) openDirectChat(userA, userB int64, chatType string, allowCreate bool) (*Chat, error) {
	row := s.db.QueryRow(`
		SELECT `+chatColumns+` FROM chats c
		WHERE c.type = $1
		  AND EXISTS (SELECT 1 FROM chat_members m WHERE m.chat_id = c.id AND m.user_id = $2)
		  AND EXISTS (SELECT 1 FROM chat_members m WHERE m.chat_id = c.id AND m.user_id = $3)
		  AND (SELECT COUNT(*) FROM chat_members m WHERE m.chat_id = c.id) = 2
		LIMIT 1`,
		chatType, userA, userB,
	)
	chat, err := scanChat(row)
	if err == nil {
		return chat, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("lookup direct chat: %w", err)
	}

	if !allowCreate {
		return nil, errSecretChatContactsOnly
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	now := time.Now()
	// V: secret chats default to 1-day auto-delete (not cloud ones) --
	// still just the chat's usual auto_delete_seconds, changeable/off-able
	// the same way as any other chat, just a different starting value.
	autoDeleteDefault := 0
	if chatType == ChatTypeDirectSecret {
		autoDeleteDefault = 86400
	}
	var chatID int64
	if err := tx.QueryRow(
		`INSERT INTO chats (type, created_at, auto_delete_seconds) VALUES ($1, $2, $3) RETURNING id`,
		chatType, now.Unix(), autoDeleteDefault,
	).Scan(&chatID); err != nil {
		return nil, fmt.Errorf("insert chat: %w", err)
	}
	for _, uid := range [2]int64{userA, userB} {
		if _, err := tx.Exec(
			`INSERT INTO chat_members (chat_id, user_id, role, joined_at) VALUES ($1, $2, 'member', $3)`,
			chatID, uid, now.Unix(),
		); err != nil {
			return nil, fmt.Errorf("insert chat member: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return &Chat{ID: chatID, Type: chatType, CreatedAt: now, AutoDeleteSeconds: autoDeleteDefault}, nil
}

// GetOrCreateSavedChat returns the account's private Saved Messages chat.
func (s *Service) GetOrCreateSavedChat(userID int64) (*Chat, error) {
	return s.getOrCreateAccountChat(userID, ChatTypeSaved, "Избранное", "owner")
}

// GetOrCreateServiceChat returns Frunicate's notification history for a single account.
func (s *Service) GetOrCreateServiceChat(userID int64) (*Chat, error) {
	return s.getOrCreateAccountChat(userID, ChatTypeService, "Frunicate", "member")
}

func (s *Service) getOrCreateAccountChat(userID int64, chatType, title, role string) (*Chat, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin account chat transaction: %w", err)
	}
	defer tx.Rollback()

	chat, err := scanChat(tx.QueryRow(`
		SELECT `+chatColumns+` FROM chats c
		WHERE c.type = $1
		  AND EXISTS (SELECT 1 FROM chat_members m WHERE m.chat_id = c.id AND m.user_id = $2)
		  AND (SELECT COUNT(*) FROM chat_members m WHERE m.chat_id = c.id) = 1
		LIMIT 1`, chatType, userID))
	if err == nil {
		return chat, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("lookup account chat: %w", err)
	}

	now := time.Now()
	var chatID int64
	if err := tx.QueryRow(`INSERT INTO chats (type, title, created_at) VALUES ($1, $2, $3) RETURNING id`, chatType, title, now.Unix()).Scan(&chatID); err != nil {
		return nil, fmt.Errorf("insert account chat: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO chat_members (chat_id, user_id, role, joined_at) VALUES ($1, $2, $3, $4)`,
		chatID, userID, role, now.Unix(),
	); err != nil {
		return nil, fmt.Errorf("insert account chat member: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return &Chat{ID: chatID, Type: chatType, Title: title, CreatedAt: now}, nil
}

// ConferenceChat looks up the chat tied to a persistent conference room.
func (s *Service) ConferenceChat(roomCode string) (*Chat, error) {
	row := s.db.QueryRow(`SELECT `+chatColumns+` FROM chats WHERE type = $1 AND conference_room_code = $2 LIMIT 1`, ChatTypeConference, roomCode)
	chat, err := scanChat(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return chat, err
}

func (s *Service) GetOrCreateConferenceChat(roomCode string) (*Chat, error) {
	chat, err := s.ConferenceChat(roomCode)
	if err != nil || chat != nil {
		return chat, err
	}

	now := time.Now()
	var title string
	var id int64
	if err := s.db.QueryRow(
		`INSERT INTO chats (type, title, conference_room_code, created_at)
		SELECT $1, COALESCE(NULLIF(title,''), 'Конференция ' || room_code), room_code, $3
		FROM conference_history WHERE room_code=$2 RETURNING id,title`,
		ChatTypeConference, roomCode, now.Unix(),
	).Scan(&id, &title); err != nil {
		return nil, fmt.Errorf("insert conference chat: %w", err)
	}
	return &Chat{ID: id, Type: ChatTypeConference, Title: title, ConferenceRoomCode: roomCode, CreatedAt: now}, nil
}

// EnsureChatMember adds userID to chatID's membership if not already there
// -- idempotent, safe to call on every room join.
func (s *Service) EnsureChatMember(chatID, userID int64) error {
	_, err := s.db.Exec(
		`INSERT INTO chat_members (chat_id, user_id, role, joined_at) VALUES ($1, $2, 'member', $3)
		 ON CONFLICT(chat_id, user_id) DO NOTHING`,
		chatID, userID, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("ensure chat member: %w", err)
	}
	return nil
}

// MembersExcept returns every member of chatID other than selfID -- for
// broadcast delivery in N-party chats (conference/group), where (unlike a
// direct chat) there's no single "other" member.
func (s *Service) MembersExcept(chatID, selfID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT user_id FROM chat_members WHERE chat_id = $1 AND user_id != $2`, chatID, selfID)
	if err != nil {
		return nil, fmt.Errorf("list other members: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan member id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// CoMemberUsernames returns the usernames of every other user who shares at
// least one chat (direct, group, channel or conference) with userID,
// deduplicated and excluding userID itself. Used to scope presence
// broadcasts (see Handlers.broadcastPresence): a status change only needs
// to reach people who actually share a chat with this user, not everyone --
// one query instead of ListChatsForUser + MembersExcept per chat.
func (s *Service) CoMemberUsernames(userID int64) ([]string, error) {
	rows, err := s.db.Query(`
		SELECT DISTINCT u.username
		FROM chat_members m1
		JOIN chat_members m2 ON m2.chat_id = m1.chat_id AND m2.user_id != m1.user_id
		JOIN users u ON u.id = m2.user_id
		WHERE m1.user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("list co-members: %w", err)
	}
	defer rows.Close()
	var usernames []string
	for rows.Next() {
		var username string
		if err := rows.Scan(&username); err != nil {
			return nil, fmt.Errorf("scan co-member username: %w", err)
		}
		usernames = append(usernames, username)
	}
	return usernames, rows.Err()
}

// CreateGroup creates a new group chat with creatorID as its owner plus
// memberIDs as regular members (any creatorID duplicate in memberIDs is
// harmless -- ON CONFLICT DO NOTHING).
func (s *Service) CreateGroup(title string, creatorID int64, memberIDs []int64) (*Chat, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	now := time.Now()
	var chatID int64
	if err := tx.QueryRow(`INSERT INTO chats (type, title, created_at) VALUES ($1, $2, $3) RETURNING id`, ChatTypeGroup, title, now.Unix()).Scan(&chatID); err != nil {
		return nil, fmt.Errorf("insert group chat: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO chat_members (chat_id, user_id, role, joined_at) VALUES ($1, $2, 'owner', $3)`,
		chatID, creatorID, now.Unix(),
	); err != nil {
		return nil, fmt.Errorf("insert group owner: %w", err)
	}
	for _, uid := range memberIDs {
		if uid == creatorID {
			continue
		}
		if _, err := tx.Exec(
			`INSERT INTO chat_members (chat_id, user_id, role, joined_at) VALUES ($1, $2, 'member', $3)
			 ON CONFLICT(chat_id, user_id) DO NOTHING`,
			chatID, uid, now.Unix(),
		); err != nil {
			return nil, fmt.Errorf("insert group member: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return &Chat{ID: chatID, Type: ChatTypeGroup, Title: title, CreatedAt: now}, nil
}

// CreateChannel is CreateGroup's twin for broadcast chats -- same shape,
// different chat type and default subscriber role ('member', read-only
// until promoted -- see ChatTypeChannel).
func (s *Service) CreateChannel(title string, creatorID int64, memberIDs []int64) (*Chat, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	now := time.Now()
	var chatID int64
	if err := tx.QueryRow(`INSERT INTO chats (type, title, created_at) VALUES ($1, $2, $3) RETURNING id`, ChatTypeChannel, title, now.Unix()).Scan(&chatID); err != nil {
		return nil, fmt.Errorf("insert channel chat: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO chat_members (chat_id, user_id, role, joined_at) VALUES ($1, $2, 'owner', $3)`,
		chatID, creatorID, now.Unix(),
	); err != nil {
		return nil, fmt.Errorf("insert channel owner: %w", err)
	}
	for _, uid := range memberIDs {
		if uid == creatorID {
			continue
		}
		if _, err := tx.Exec(
			`INSERT INTO chat_members (chat_id, user_id, role, joined_at) VALUES ($1, $2, 'member', $3)
			 ON CONFLICT(chat_id, user_id) DO NOTHING`,
			chatID, uid, now.Unix(),
		); err != nil {
			return nil, fmt.Errorf("insert channel subscriber: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return &Chat{ID: chatID, Type: ChatTypeChannel, Title: title, CreatedAt: now}, nil
}

// RemoveChatMember removes userID from chatID -- used both for a member
// leaving a group and for an owner removing someone else.
func (s *Service) RemoveChatMember(chatID, userID int64) error {
	if _, err := s.db.Exec(`DELETE FROM chat_members WHERE chat_id = $1 AND user_id = $2`, chatID, userID); err != nil {
		return fmt.Errorf("remove chat member: %w", err)
	}
	return nil
}

const memberRolesSQL = `SELECT m.user_id, CASE
	WHEN c.type='conference' AND (COALESCE(h.limited_mode,0)=0 OR h.owner_id=m.user_id) THEN 'admin'
	WHEN c.type='conference' THEN 'member'
	ELSE m.role END
	FROM chat_members m JOIN chats c ON c.id=m.chat_id
	LEFT JOIN conference_history h ON c.type='conference' AND h.room_code=c.conference_room_code
	WHERE m.chat_id=$1`

// MemberRole reports userID's role in chatID ("owner"/"admin"/"member"),
// or "" if they're not a member.
func (s *Service) MemberRole(chatID, userID int64) (string, error) {
	var role string
	var id int64
	err := s.db.QueryRow(memberRolesSQL+` AND m.user_id=$2`, chatID, userID).Scan(&id, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("member role: %w", err)
	}
	return role, nil
}

// SetMemberRole promotes/demotes a channel subscriber between 'admin' and
// 'member' -- ownership itself never transfers through this path (see
// setMemberRole's handler, which also refuses to touch the owner's row).
func (s *Service) SetMemberRole(chatID, userID int64, role string) error {
	if _, err := s.db.Exec(`UPDATE chat_members SET role = $1 WHERE chat_id = $2 AND user_id = $3`, role, chatID, userID); err != nil {
		return fmt.Errorf("set member role: %w", err)
	}
	return nil
}

type ChatMember struct {
	UserID int64
	Role   string
}

func (s *Service) ListMembers(chatID int64) ([]ChatMember, error) {
	rows, err := s.db.Query(memberRolesSQL, chatID)
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	defer rows.Close()
	var members []ChatMember
	for rows.Next() {
		var m ChatMember
		if err := rows.Scan(&m.UserID, &m.Role); err != nil {
			return nil, fmt.Errorf("scan member: %w", err)
		}
		members = append(members, m)
	}
	return members, rows.Err()
}

func (s *Service) GetChat(chatID int64) (*Chat, error) {
	row := s.db.QueryRow(`SELECT `+chatColumns+` FROM chats WHERE id = $1`, chatID)
	chat, err := scanChat(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup chat: %w", err)
	}
	return chat, nil
}

// ListChatsForUser returns every chat userID belongs to, most recently
// created first (a real "most recent activity" ordering is Phase B's job,
// once the UI actually needs it).
func (s *Service) ListChatsForUser(userID int64) ([]*Chat, error) {
	rows, err := s.db.Query(`
		SELECT `+chatColumns+` FROM chats c
		JOIN chat_members m ON m.chat_id = c.id
		WHERE m.user_id = $1
		ORDER BY c.id DESC`, userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}
	defer rows.Close()

	var chats []*Chat
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat: %w", err)
		}
		chats = append(chats, c)
	}
	return chats, rows.Err()
}

// AA: "common groups" tab -- every group/channel both userA and userB
// belong to. Deliberately excludes conference/direct/saved (a "shared
// conference" or "you're both in this direct chat" isn't a meaningful
// concept the way a shared group membership is).
func (s *Service) CommonGroups(userA, userB int64) ([]*Chat, error) {
	rows, err := s.db.Query(`
		SELECT `+chatColumns+` FROM chats c
		WHERE c.type IN ('group', 'channel')
		  AND EXISTS (SELECT 1 FROM chat_members m WHERE m.chat_id = c.id AND m.user_id = $1)
		  AND EXISTS (SELECT 1 FROM chat_members m WHERE m.chat_id = c.id AND m.user_id = $2)
		ORDER BY c.id DESC`,
		userA, userB,
	)
	if err != nil {
		return nil, fmt.Errorf("list common groups: %w", err)
	}
	defer rows.Close()

	var chats []*Chat
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, fmt.Errorf("scan chat: %w", err)
		}
		chats = append(chats, c)
	}
	return chats, rows.Err()
}

func (s *Service) IsMember(chatID, userID int64) (bool, error) {
	var exists int
	err := s.db.QueryRow(`SELECT 1 FROM chat_members WHERE chat_id = $1 AND user_id = $2`, chatID, userID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check membership: %w", err)
	}
	return true, nil
}

// OtherDirectMember returns the other member of a 2-person chat -- only
// meaningful for direct_cloud/direct_secret chats.
func (s *Service) OtherDirectMember(chatID, selfID int64) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT user_id FROM chat_members WHERE chat_id = $1 AND user_id != $2 LIMIT 1`, chatID, selfID).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("find other member: %w", err)
	}
	return id, nil
}

// SendMessage inserts a message. replyToID is the id of the message being
// replied to, or 0 for none -- it's stored as a plain column (not inside
// the ciphertext) since which message replies to which is structural
// metadata the server already keeps for every message (sender, recipient,
// timestamps), the same way it does for secret chats too.
func (s *Service) SendMessage(chatID, senderID, recipientID int64, ciphertext, nonce string, replyToID int64) (*Message, error) {
	return s.sendMessage(chatID, senderID, recipientID, ciphertext, nonce, replyToID, nil, false, 0, nil, nil)
}

func (s *Service) sendMessage(chatID, senderID, recipientID int64, ciphertext, nonce string, replyToID int64, view *ViewOnce, deferred bool, requestedTopic int64, interaction *interaction, publishedIDs []int64) (*Message, error) {
	now := time.Now()
	var replyToArg any
	if replyToID > 0 {
		replyToArg = replyToID
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	topicID, err := writableTopic(tx, chatID, senderID, requestedTopic, replyToID)
	if err != nil {
		return nil, err
	}
	if deferred {
		receipt, err := tx.Exec(`
			INSERT INTO secret_outbox_deliveries (chat_id, sender_id, nonce) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING`, chatID, senderID, nonce)
		if err != nil {
			return nil, err
		}
		count, err := receipt.RowsAffected()
		if err != nil {
			return nil, err
		}
		if count == 0 {
			return &Message{replayed: true}, nil
		}
	}
	var id int64
	if err := tx.QueryRow(
		`INSERT INTO messages (chat_id, sender_id, recipient_id, ciphertext, nonce, created_at, reply_to_id, topic_id) VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF(CAST($8 AS BIGINT), 0)) RETURNING id`,
		chatID, senderID, recipientID, ciphertext, nonce, now.Unix(), replyToArg, topicID,
	).Scan(&id); err != nil {
		return nil, fmt.Errorf("insert message: %w", err)
	}
	if err := publishMessageAttachments(tx, publishedIDs, id, chatID, senderID); err != nil {
		return nil, err
	}
	if view != nil {
		if _, err := tx.Exec(`INSERT INTO message_view_once (message_id, max_views, seconds) VALUES ($1, $2, $3)`,
			id, view.MaxViews, view.Seconds); err != nil {
			return nil, fmt.Errorf("set view limit: %w", err)
		}
		for _, attachmentID := range view.attachmentIDs {
			result, err := tx.Exec(`
				INSERT INTO view_limited_attachments (attachment_id, message_id)
				SELECT id, $1 FROM attachments WHERE id = $2 AND chat_id = $3 AND sender_id = $4 AND size > 0 AND pending = 0`,
				id, attachmentID, chatID, senderID)
			if err != nil {
				return nil, fmt.Errorf("restrict attachment: %w", err)
			}
			if count, err := result.RowsAffected(); err != nil || count != 1 {
				return nil, fmt.Errorf("attachment is not a finalized upload in this chat")
			}
		}
	}
	policy, err := saveInteraction(tx, id, senderID, interaction, false)
	if err != nil {
		return nil, err
	}
	unarchived, err := unarchiveRecipients(tx, chatID, senderID, now.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("return chat from archive: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	m := &Message{interaction: policy, unarchived: unarchived, ID: id, ChatID: chatID, TopicID: topicID, SenderID: senderID, RecipientID: recipientID, Ciphertext: ciphertext, Nonce: nonce, CreatedAt: now}
	if replyToID > 0 {
		m.ReplyToID = &replyToID
	}
	return m, nil
}

func unarchiveRecipients(tx *sql.Tx, chatID, senderID, now int64) (map[int64]bool, error) {
	rows, err := tx.Query(`
		UPDATE chat_members SET archived = 0
		WHERE chat_id = $1 AND user_id <> $2 AND archived <> 0
			AND (muted_until IS NULL OR (muted_until >= 0 AND muted_until <= $3))
		RETURNING user_id`, chatID, senderID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users map[int64]bool
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if users == nil {
			users = make(map[int64]bool)
		}
		users[id] = true
	}
	return users, rows.Err()
}

func (m *Message) UnarchivedFor(userID int64) bool {
	return m.unarchived[userID]
}

// AddContact is idempotent -- adding an existing contact is a no-op, not
// an error.
func (s *Service) AddContact(ownerID, contactID int64) error {
	_, err := s.db.Exec(
		`INSERT INTO contacts (owner_id, contact_id, created_at) VALUES ($1, $2, $3)
		 ON CONFLICT(owner_id, contact_id) DO NOTHING`,
		ownerID, contactID, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("add contact: %w", err)
	}
	return nil
}

func (s *Service) BlockUser(blockerID, blockedID int64) error {
	_, err := s.db.Exec(
		`INSERT INTO blocked_users (blocker_id, blocked_id, created_at) VALUES ($1, $2, $3)
		 ON CONFLICT(blocker_id, blocked_id) DO NOTHING`,
		blockerID, blockedID, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("block user: %w", err)
	}
	return nil
}

func (s *Service) UnblockUser(blockerID, blockedID int64) error {
	_, err := s.db.Exec(`DELETE FROM blocked_users WHERE blocker_id = $1 AND blocked_id = $2`, blockerID, blockedID)
	if err != nil {
		return fmt.Errorf("unblock user: %w", err)
	}
	return nil
}

// IsBlocked reports whether blockedID has been blocked by blockerID
// specifically (one-directional -- see blocked_users' schema comment).
func (s *Service) IsBlocked(blockerID, blockedID int64) (bool, error) {
	var exists int
	err := s.db.QueryRow(
		`SELECT 1 FROM blocked_users WHERE blocker_id = $1 AND blocked_id = $2`,
		blockerID, blockedID,
	).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check blocked: %w", err)
	}
	return true, nil
}

// ListBlockedIDs returns the set of user ids blockerID has blocked.
func (s *Service) ListBlockedIDs(blockerID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT blocked_id FROM blocked_users WHERE blocker_id = $1`, blockerID)
	if err != nil {
		return nil, fmt.Errorf("list blocked ids: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan blocked id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) RemoveContact(ownerID, contactID int64) error {
	_, err := s.db.Exec(`DELETE FROM contacts WHERE owner_id = $1 AND contact_id = $2`, ownerID, contactID)
	if err != nil {
		return fmt.Errorf("remove contact: %w", err)
	}
	return nil
}

// ListContactIDs returns the set of user ids ownerID has added as contacts.
func (s *Service) ListContactIDs(ownerID int64) (map[int64]bool, error) {
	rows, err := s.db.Query(`SELECT contact_id FROM contacts WHERE owner_id = $1`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list contact ids: %w", err)
	}
	defer rows.Close()

	ids := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan contact id: %w", err)
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

const messageColumns = "id, chat_id, sender_id, recipient_id, ciphertext, nonce, created_at, read_at, edited_at, deleted_at, pinned_at, reply_to_id, topic_id"

// ListMessages returns up to limit messages exchanged between the two
// users, oldest-first, optionally only those before beforeID (paging
// backwards through history -- pass 0 for the most recent page).
//
// Deprecated: pair-based, predates chats -- kept only for the old
// /api/chat/messages/{username} endpoint (secret chats). New code should
// use ListMessagesByChat.
func (s *Service) ListMessages(userA, userB int64, beforeID int64, limit int) ([]*Message, error) {
	query := `SELECT ` + messageColumns + `
	          FROM messages
	          WHERE ((sender_id = $1 AND recipient_id = $2) OR (sender_id = $2 AND recipient_id = $1))
			  AND (CAST($3 AS BIGINT) <= 0 OR id < $3)
			  AND NOT EXISTS (SELECT 1 FROM message_view_once v WHERE v.message_id = messages.id)
	          ORDER BY id DESC LIMIT $4`
	return s.queryMessages(query, userA, userB, beforeID, limit)
}

// ListMessagesByChat returns up to limit messages in chatID, oldest-first,
// optionally only those before beforeID.
func (s *Service) ListMessagesByChat(chatID int64, beforeID int64, limit int, topic ...int64) ([]*Message, error) {
	var topicID int64
	if len(topic) > 0 {
		topicID = topic[0]
	}
	query := `SELECT ` + messageColumns + ` FROM messages WHERE chat_id = $1
		AND (CAST($2 AS BIGINT) <= 0 OR id < $2) AND (CAST($3 AS BIGINT) = 0 OR topic_id = $3)
		ORDER BY id DESC LIMIT $4`
	return s.queryMessages(query, chatID, beforeID, topicID, limit)
}

// ListMessagesForRecipientAfter returns up to limit messages addressed to
// recipientID with id > afterID, oldest-first -- the Bot API's getUpdates
// poll (H30), where afterID is the last update_id the bot already
// consumed and messages.id doubles as that sequence, same as everywhere
// else in this schema. Doesn't use queryMessages: that helper always
// flips its result to chronological order under the assumption it queried
// DESC for a LIMIT-from-the-end page: this query is already ASC (a
// LIMIT-from-a-cursor page), so reversing it would undo the ordering.
func (s *Service) ListMessagesForRecipientAfter(recipientID, afterID int64, limit int) ([]*Message, error) {
	rows, err := s.db.Query(
		`SELECT `+messageColumns+` FROM messages WHERE recipient_id = $1 AND id > $2 AND deleted_at IS NULL
		 AND NOT EXISTS (SELECT 1 FROM message_view_once v WHERE v.message_id = messages.id) ORDER BY id ASC LIMIT $3`,
		recipientID, afterID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list messages for recipient: %w", err)
	}
	defer rows.Close()
	var messages []*Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		messages = append(messages, m)
	}
	return messages, rows.Err()
}

// GetLastMessage returns the most recent message in chatID, or nil if the
// chat has none -- used to build a preview line for the chat list.
func (s *Service) GetLastMessage(chatID int64) (*Message, error) {
	row := s.db.QueryRow(`SELECT `+messageColumns+` FROM messages WHERE chat_id = $1 AND deleted_at IS NULL ORDER BY id DESC LIMIT 1`, chatID)
	m, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get last message: %w", err)
	}
	return m, nil
}

func (s *Service) queryMessages(query string, args ...any) ([]*Message, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	defer rows.Close()

	var messages []*Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Queried newest-first (so LIMIT keeps the most recent page); flip back
	// to chronological order for display.
	for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
		messages[i], messages[j] = messages[j], messages[i]
	}
	return messages, nil
}

func scanMessage(row interface{ Scan(...any) error }) (*Message, error) {
	var m Message
	var chatID, topicID sql.NullInt64
	var createdAt int64
	var readAt, editedAt, deletedAt, pinnedAt, replyToID sql.NullInt64
	if err := row.Scan(&m.ID, &chatID, &m.SenderID, &m.RecipientID, &m.Ciphertext, &m.Nonce, &createdAt, &readAt, &editedAt, &deletedAt, &pinnedAt, &replyToID, &topicID); err != nil {
		return nil, err
	}
	m.ChatID = chatID.Int64
	m.TopicID = topicID.Int64
	m.CreatedAt = time.Unix(createdAt, 0)
	if readAt.Valid {
		t := time.Unix(readAt.Int64, 0)
		m.ReadAt = &t
	}
	if editedAt.Valid {
		t := time.Unix(editedAt.Int64, 0)
		m.EditedAt = &t
	}
	if deletedAt.Valid {
		t := time.Unix(deletedAt.Int64, 0)
		m.DeletedAt = &t
	}
	if pinnedAt.Valid {
		t := time.Unix(pinnedAt.Int64, 0)
		m.PinnedAt = &t
	}
	if replyToID.Valid {
		id := replyToID.Int64
		m.ReplyToID = &id
	}
	return &m, nil
}

// MarkRead marks every unread message from senderID to recipientID as read
// -- called when the recipient opens/refreshes that conversation.
//
// Deprecated: pair-based, kept for the old endpoint -- see MarkReadByChat.
func (s *Service) MarkRead(recipientID, senderID int64) error {
	_, err := s.db.Exec(
		`UPDATE messages SET read_at = $1 WHERE recipient_id = $2 AND sender_id = $3 AND read_at IS NULL`,
		time.Now().Unix(), recipientID, senderID,
	)
	if err != nil {
		return fmt.Errorf("mark messages read: %w", err)
	}
	return nil
}

func (s *Service) MarkReadByChat(chatID, recipientID int64) error {
	_, err := s.db.Exec(
		`UPDATE messages SET read_at = $1 WHERE chat_id = $2 AND recipient_id = $3 AND read_at IS NULL`,
		time.Now().Unix(), chatID, recipientID,
	)
	if err != nil {
		return fmt.Errorf("mark messages read: %w", err)
	}
	return nil
}

// UnreadCounts returns, for the given user, how many unread messages they
// have from each sender (keyed by sender user id).
//
// Deprecated: kept for the old /api/chat/contacts endpoint -- see
// UnreadCountsByChat.
func (s *Service) UnreadCounts(userID int64) (map[int64]int, error) {
	rows, err := s.db.Query(
		`SELECT sender_id, COUNT(*) FROM messages WHERE recipient_id = $1 AND read_at IS NULL GROUP BY sender_id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("count unread messages: %w", err)
	}
	defer rows.Close()

	counts := make(map[int64]int)
	for rows.Next() {
		var senderID int64
		var count int
		if err := rows.Scan(&senderID, &count); err != nil {
			return nil, fmt.Errorf("scan unread count: %w", err)
		}
		counts[senderID] = count
	}
	return counts, rows.Err()
}

// EditMessage updates a message's ciphertext/nonce and stamps edited_at, but
// only if senderID actually owns it and it hasn't been deleted. Returns nil
// (no error) if the message doesn't exist, isn't theirs, or is already
// deleted, so the handler can tell that apart from a real failure.
func (s *Service) EditMessage(chatID, messageID, senderID int64, ciphertext, nonce string, interaction *interaction, attachmentIDs []int64) (*Message, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(
		`UPDATE messages SET ciphertext = $1, nonce = $2, edited_at = $3
		 WHERE id = $4 AND chat_id = $5 AND sender_id = $6 AND deleted_at IS NULL
		   AND EXISTS (
		     SELECT 1 FROM chat_members member JOIN chats c ON c.id = member.chat_id
		     WHERE c.id = $5 AND member.user_id = $6
		       AND (c.type <> 'channel' OR member.role IN ('owner', 'admin'))
		   )`,
		ciphertext, nonce, time.Now().Unix(), messageID, chatID, senderID,
	)
	if err != nil {
		return nil, fmt.Errorf("edit message: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("edit message rows affected: %w", err)
	}
	if n == 0 {
		return nil, nil
	}
	if attachmentIDs != nil {
		if _, err := tx.Exec(`DELETE FROM attachment_message_refs WHERE message_id=$1`, messageID); err != nil {
			return nil, err
		}
		if err := publishMessageAttachments(tx, attachmentIDs, messageID, chatID, senderID); err != nil {
			return nil, err
		}
	}
	policy, err := saveInteraction(tx, messageID, senderID, interaction, true)
	if err != nil {
		return nil, err
	}
	row := tx.QueryRow(`SELECT `+messageColumns+` FROM messages WHERE id = $1`, messageID)
	m, err := scanMessage(row)
	if err != nil {
		return nil, fmt.Errorf("reload edited message: %w", err)
	}
	m.interaction = policy
	return m, tx.Commit()
}

// DeleteMessage removes a message outright (not a tombstone -- deleting a
// message means it's gone, not replaced by a "message deleted" placeholder)
// if senderID owns it. Returns false if it doesn't exist or isn't theirs.
func (s *Service) DeleteMessage(chatID, messageID, senderID int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM messages WHERE id = $1 AND sender_id = $2 AND chat_id = $3`, messageID, senderID, chatID)
	if err != nil {
		return false, fmt.Errorf("delete message: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete message rows affected: %w", err)
	}
	return n > 0, nil
}

// GetMessage returns a single message by id, or nil if it doesn't exist.
func (s *Service) GetMessage(messageID int64) (*Message, error) {
	row := s.db.QueryRow(`SELECT `+messageColumns+` FROM messages WHERE id = $1`, messageID)
	m, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get message: %w", err)
	}
	return m, nil
}

// PinMessage marks a message as pinned (idempotent -- re-pinning just bumps
// pinned_at to now, which also moves it to the top of ListPinnedMessages).
// Any chat member can pin/unpin, not just the owner -- there's no separate
// admin-role gate for this yet.
func (s *Service) PinMessage(messageID int64) error {
	if _, err := s.db.Exec(`UPDATE messages SET pinned_at = $1 WHERE id = $2 AND deleted_at IS NULL`, time.Now().Unix(), messageID); err != nil {
		return fmt.Errorf("pin message: %w", err)
	}
	return nil
}

func (s *Service) UnpinMessage(messageID int64) error {
	if _, err := s.db.Exec(`UPDATE messages SET pinned_at = NULL WHERE id = $1`, messageID); err != nil {
		return fmt.Errorf("unpin message: %w", err)
	}
	return nil
}

func (s *Service) SetPersonalMessagePin(userID, messageID int64, pin bool) error {
	var err error
	if pin {
		_, err = s.db.Exec(
			`INSERT INTO personal_message_pins (user_id, message_id, pinned_at) VALUES ($1, $2, $3)
			 ON CONFLICT(user_id, message_id) DO UPDATE SET pinned_at = excluded.pinned_at`,
			userID, messageID, time.Now().Unix(),
		)
	} else {
		_, err = s.db.Exec(`DELETE FROM personal_message_pins WHERE user_id = $1 AND message_id = $2`, userID, messageID)
	}
	return err
}

// ListPinnedMessages returns a chat's pinned messages, most-recently-pinned
// first (unlike ListMessagesByChat, which is chronological by send time --
// pin order is its own thing here).
func (s *Service) ListPinnedMessages(chatID, userID int64, topic ...int64) ([]*Message, error) {
	var topicID int64
	if len(topic) > 0 {
		topicID = topic[0]
	}
	rows, err := s.db.Query(
		`SELECT `+messageColumns+` FROM messages
		 LEFT JOIN (
			SELECT message_id, pinned_at AS personal_pinned_at FROM personal_message_pins WHERE user_id = $1
		 ) personal ON personal.message_id = messages.id
		 WHERE chat_id = $2 AND (CAST($3 AS BIGINT) = 0 OR topic_id = $3) AND deleted_at IS NULL AND (pinned_at IS NOT NULL OR personal_pinned_at IS NOT NULL)
		 ORDER BY CASE WHEN COALESCE(pinned_at, 0) >= COALESCE(personal_pinned_at, 0) THEN COALESCE(pinned_at, 0) ELSE COALESCE(personal_pinned_at, 0) END DESC, id DESC`,
		userID, chatID, topicID,
	)
	if err != nil {
		return nil, fmt.Errorf("list pinned messages: %w", err)
	}
	defer rows.Close()
	var messages []*Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("scan pinned message: %w", err)
		}
		messages = append(messages, m)
	}
	return messages, rows.Err()
}

type Reaction struct {
	MessageID int64
	UserID    int64
	Emoji     string
}

// AddReaction is idempotent -- reacting with the same emoji twice is a
// no-op (see message_reactions' primary key), not an error.
func (s *Service) AddReaction(messageID, userID int64, emoji string) error {
	_, err := s.db.Exec(
		`INSERT INTO message_reactions (message_id, user_id, emoji, created_at) VALUES ($1, $2, $3, $4)
		 ON CONFLICT(message_id, user_id, emoji) DO NOTHING`,
		messageID, userID, emoji, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("add reaction: %w", err)
	}
	return nil
}

func (s *Service) RemoveReaction(messageID, userID int64, emoji string) error {
	_, err := s.db.Exec(
		`DELETE FROM message_reactions WHERE message_id = $1 AND user_id = $2 AND emoji = $3`,
		messageID, userID, emoji,
	)
	if err != nil {
		return fmt.Errorf("remove reaction: %w", err)
	}
	return nil
}

func (s *Service) listMessageReactions(ids string) (map[int64][]Reaction, error) {
	rows, err := s.db.Query(
		`SELECT message_id, user_id, emoji FROM message_reactions
		  WHERE message_id IN (SELECT CAST(value AS BIGINT) FROM `+jsonIDRows(s.db, "$1")+`)`, ids,
	)
	if err != nil {
		return nil, fmt.Errorf("list reactions: %w", err)
	}
	defer rows.Close()
	byMessage := make(map[int64][]Reaction)
	for rows.Next() {
		var r Reaction
		if err := rows.Scan(&r.MessageID, &r.UserID, &r.Emoji); err != nil {
			return nil, fmt.Errorf("scan reaction: %w", err)
		}
		byMessage[r.MessageID] = append(byMessage[r.MessageID], r)
	}
	return byMessage, rows.Err()
}

type PollVote struct {
	MessageID   int64
	UserID      int64
	OptionIndex int
}

func (s *Service) listMessagePollVotes(ids string) (map[int64][]PollVote, error) {
	rows, err := s.db.Query(
		`SELECT m.id, v.user_id, v.option_index FROM messages m
		 LEFT JOIN interactive_messages i ON i.message_id=m.id
		 JOIN message_poll_votes v ON v.message_id=COALESCE(i.root_id,m.id)
		 WHERE m.id IN (SELECT CAST(value AS BIGINT) FROM `+jsonIDRows(s.db, "$1")+`)`, ids,
	)
	if err != nil {
		return nil, fmt.Errorf("list poll votes: %w", err)
	}
	defer rows.Close()
	byMessage := make(map[int64][]PollVote)
	for rows.Next() {
		var v PollVote
		if err := rows.Scan(&v.MessageID, &v.UserID, &v.OptionIndex); err != nil {
			return nil, fmt.Errorf("scan poll vote: %w", err)
		}
		byMessage[v.MessageID] = append(byMessage[v.MessageID], v)
	}
	return byMessage, rows.Err()
}

type ChecklistState struct {
	MessageID       int64
	ItemIndex       int
	CheckedByUserID int64
}

func (s *Service) listMessageChecklistState(ids string) (map[int64][]ChecklistState, error) {
	rows, err := s.db.Query(
		`SELECT m.id, c.item_index, c.checked_by_user_id FROM messages m
		 LEFT JOIN interactive_messages i ON i.message_id=m.id
		 JOIN message_checklist_state c ON c.message_id=COALESCE(i.root_id,m.id)
		 WHERE m.id IN (SELECT CAST(value AS BIGINT) FROM `+jsonIDRows(s.db, "$1")+`)`, ids,
	)
	if err != nil {
		return nil, fmt.Errorf("list checklist state: %w", err)
	}
	defer rows.Close()
	byMessage := make(map[int64][]ChecklistState)
	for rows.Next() {
		var c ChecklistState
		if err := rows.Scan(&c.MessageID, &c.ItemIndex, &c.CheckedByUserID); err != nil {
			return nil, fmt.Errorf("scan checklist state: %w", err)
		}
		byMessage[c.MessageID] = append(byMessage[c.MessageID], c)
	}
	return byMessage, rows.Err()
}

// ClearChat removes every message in chatID -- a hard delete, not a
// tombstone, since "clear history" is meant to reclaim the space, not leave
// placeholders. The caller is responsible for also removing any attachment
// files those messages referenced (see AttachmentStore.DeleteByChat).
func (s *Service) ClearChat(chatID int64) error {
	if _, err := s.db.Exec(`DELETE FROM messages WHERE chat_id = $1`, chatID); err != nil {
		return fmt.Errorf("clear chat: %w", err)
	}
	return nil
}

// DeleteChat removes the chat itself -- chat_members/messages/attachments
// rows all cascade via their chat_id foreign keys (ON DELETE CASCADE), so
// this alone makes the chat and its history disappear for both members. The
// caller should still remove attachment files from disk first (see
// AttachmentStore.DeleteByChat) since cascading only cleans up SQLite rows,
// not the ciphertext blobs sitting next to them.
func (s *Service) DeleteChat(chatID int64) error {
	if _, err := s.db.Exec(`DELETE FROM chats WHERE id = $1`, chatID); err != nil {
		return fmt.Errorf("delete chat: %w", err)
	}
	return nil
}

func (s *Service) SetChatTitle(chatID int64, title string) error {
	if _, err := s.db.Exec(`UPDATE chats SET title = $1 WHERE id = $2`, title, chatID); err != nil {
		return fmt.Errorf("set chat title: %w", err)
	}
	return nil
}

func (s *Service) SetChatAutoDelete(chatID int64, seconds int) error {
	if _, err := s.db.Exec(`UPDATE chats SET auto_delete_seconds = $1 WHERE id = $2`, seconds, chatID); err != nil {
		return fmt.Errorf("set auto-delete: %w", err)
	}
	return nil
}

// ViewOnce (D.3) -- see message_view_once in schema.sql for the shape and
// why it's a separate table rather than columns on messages (same reason as
// poll votes/checklist state: it's optional per-message metadata, and this
// keeps the shared messageColumns/scanMessage path -- used by ~8 call sites
// -- untouched).
type ViewOnce struct {
	MessageID     int64
	MaxViews      *int
	Seconds       *int
	Views         int
	FirstViewedAt *time.Time
	attachmentIDs []int64
}

func scanViewOnce(row interface{ Scan(...any) error }) (*ViewOnce, error) {
	var v ViewOnce
	var maxViews, seconds, firstViewedAt sql.NullInt64
	if err := row.Scan(&v.MessageID, &maxViews, &seconds, &v.Views, &firstViewedAt); err != nil {
		return nil, err
	}
	if maxViews.Valid {
		n := int(maxViews.Int64)
		v.MaxViews = &n
	}
	if seconds.Valid {
		n := int(seconds.Int64)
		v.Seconds = &n
	}
	if firstViewedAt.Valid {
		t := time.Unix(firstViewedAt.Int64, 0)
		v.FirstViewedAt = &t
	}
	return &v, nil
}

func (s *Service) IsViewLimited(messageID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM message_view_once WHERE message_id = $1)`, messageID).Scan(&exists)
	return exists, err
}

const viewOnceColumns = `v.message_id, v.max_views, v.seconds,
	COALESCE(r.views, v.views), COALESCE(r.first_viewed_at, v.first_viewed_at)`

func (v *ViewOnce) unavailable(now time.Time) bool {
	return (v.MaxViews != nil && v.Views >= *v.MaxViews) ||
		(v.Seconds != nil && v.FirstViewedAt != nil && !now.Before(v.FirstViewedAt.Add(time.Duration(*v.Seconds)*time.Second)))
}

// listMessageViewOnce combines the message policy with this viewer's receipt.
func (s *Service) listMessageViewOnce(ids string, userID int64) (map[int64]*ViewOnce, error) {
	rows, err := s.db.Query(
		`SELECT `+viewOnceColumns+`
		 FROM message_view_once v
		 LEFT JOIN message_view_receipts r ON r.message_id = v.message_id AND r.user_id = $1
		 WHERE v.message_id IN (SELECT CAST(value AS BIGINT) FROM `+jsonIDRows(s.db, "$2")+`)`, userID, ids,
	)
	if err != nil {
		return nil, fmt.Errorf("list view-once: %w", err)
	}
	defer rows.Close()
	byMessage := make(map[int64]*ViewOnce)
	for rows.Next() {
		v, err := scanViewOnce(rows)
		if err != nil {
			return nil, fmt.Errorf("scan view-once: %w", err)
		}
		byMessage[v.MessageID] = v
	}
	return byMessage, rows.Err()
}

// A protected attachment is available to recipients only after a grant
// and while that grant's download window remains valid.
func (s *Service) CanDownloadAttachment(attachmentID, viewerID int64) (bool, error) {
	now := time.Now().Unix()
	var allowed bool
	err := s.db.QueryRow(`
		SELECT EXISTS (SELECT 1 FROM attachments a WHERE a.id = $1 AND (
			a.published_message_id = 0 OR EXISTS (
				SELECT 1 FROM attachment_message_refs ref JOIN messages m ON m.id=ref.message_id
				WHERE ref.attachment_id=a.id AND m.deleted_at IS NULL
			)
		)) AND NOT EXISTS (
			SELECT 1 FROM view_limited_attachments a
			WHERE a.attachment_id = $1 AND NOT EXISTS (
				SELECT 1 FROM message_view_once v
				JOIN message_view_receipts r ON r.message_id = v.message_id
				WHERE v.message_id = a.message_id AND r.user_id = $2
				  AND (v.seconds IS NULL OR r.first_viewed_at + v.seconds > $3)
				  AND r.last_viewed_at + $4 > $5
			)
		)`, attachmentID, viewerID, now, finalViewGraceSeconds, now).Scan(&allowed)
	return allowed, err
}

const finalViewGraceSeconds = 600

// RegisterView grants one open, atomically charging only that recipient.
func (s *Service) RegisterView(messageID, userID int64) (*ViewOnce, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	v, err := scanViewOnce(tx.QueryRow(`SELECT `+viewOnceColumns+`
		FROM message_view_once v LEFT JOIN message_view_receipts r ON r.message_id = v.message_id AND r.user_id = $1
		WHERE v.message_id = $2`, userID, messageID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	now := time.Now().Truncate(time.Second)
	if v.unavailable(now) {
		return v, false, nil
	}
	v.Views++
	if v.FirstViewedAt == nil {
		v.FirstViewedAt = &now
	}
	if _, err := tx.Exec(`
		INSERT INTO message_view_receipts (message_id, user_id, views, first_viewed_at, last_viewed_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (message_id, user_id) DO UPDATE SET views = excluded.views, last_viewed_at = excluded.last_viewed_at`,
		messageID, userID, v.Views, v.FirstViewedAt.Unix(), now.Unix()); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return v, true, nil
}

// The existing auto-delete sweep removes a message once all its current
// recipients have exhausted their budget. The last count-limited view has a
// short grace period so the granted viewer can finish loading its media.
func (s *Service) SweepViewOnce() error {
	now := time.Now().Unix()
	_, err := s.db.Exec(`
		DELETE FROM messages WHERE id IN (
			SELECT v.message_id FROM message_view_once v JOIN messages m ON m.id = v.message_id
			WHERE EXISTS (
				SELECT 1 FROM chat_members cm WHERE cm.chat_id = m.chat_id AND cm.user_id != m.sender_id
			) AND NOT EXISTS (
				SELECT 1 FROM chat_members cm
				LEFT JOIN message_view_receipts r ON r.message_id = v.message_id AND r.user_id = cm.user_id
				WHERE cm.chat_id = m.chat_id AND cm.user_id != m.sender_id
				  AND NOT (
					(v.seconds IS NOT NULL AND COALESCE(r.first_viewed_at, v.first_viewed_at, $1) + v.seconds <= $2)
					OR (v.max_views IS NOT NULL AND COALESCE(r.views, v.views) >= v.max_views
						AND COALESCE(r.last_viewed_at, v.first_viewed_at, $3) + $4 <= $5)
				  )
			)
		)`, now, now, now, finalViewGraceSeconds, now)
	if err != nil {
		return fmt.Errorf("sweep view-once: %w", err)
	}
	return nil
}

// SweepAutoDelete hard-deletes messages older than each chat's configured
// auto_delete_seconds. Called periodically (see StartAutoDeleteSweeper). Like
// ClearChat, it doesn't touch attachment files on disk -- an auto-deleted
// message's attachment becomes orphaned ciphertext, a known low-cost
// limitation (leftover bytes nobody can decrypt, not a functional bug).
func (s *Service) SweepAutoDelete() error {
	_, err := s.db.Exec(`
		DELETE FROM messages
		WHERE chat_id IN (SELECT id FROM chats WHERE auto_delete_seconds > 0)
		  AND created_at < $1 - (
		        SELECT auto_delete_seconds FROM chats WHERE chats.id = messages.chat_id
		      )`, time.Now().Unix())
	if err != nil {
		return fmt.Errorf("sweep auto-delete: %w", err)
	}
	return nil
}

// UnreadCountsByChat returns, for the given user, how many unread messages
// they have in each chat (keyed by chat id).
func (s *Service) UnreadCountsByChat(userID int64) (map[int64]int, error) {
	rows, err := s.db.Query(
		`SELECT chat_id, COUNT(*) FROM messages WHERE recipient_id = $1 AND read_at IS NULL AND chat_id IS NOT NULL GROUP BY chat_id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("count unread messages: %w", err)
	}
	defer rows.Close()

	counts := make(map[int64]int)
	for rows.Next() {
		var chatID int64
		var count int
		if err := rows.Scan(&chatID, &count); err != nil {
			return nil, fmt.Errorf("scan unread count: %w", err)
		}
		counts[chatID] = count
	}
	return counts, rows.Err()
}
