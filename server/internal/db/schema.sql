CREATE TABLE IF NOT EXISTS users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    display_name TEXT NOT NULL,
    is_admin INTEGER NOT NULL DEFAULT 0,
    settings_json TEXT NOT NULL DEFAULT '{}',
    avatar TEXT,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    id TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id);

CREATE TABLE IF NOT EXISTS registration_tokens (
    token TEXT PRIMARY KEY,
    created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER,
    used_at INTEGER,
    used_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
    max_uses INTEGER NOT NULL DEFAULT 1,
    use_count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS app_settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- A chat is a conversation -- direct (cloud or secret), group, or tied to a
-- conference room. Membership is chat_members, not implied by sender/
-- recipient columns, so the same shape covers 2-party and N-party chats.
CREATE TABLE IF NOT EXISTS chats (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    -- direct_cloud | direct_secret | group | conference
    type TEXT NOT NULL,
    title TEXT,
    conference_room_code TEXT,
    created_at INTEGER NOT NULL,
    -- 0 disables auto-delete; otherwise messages older than this many
    -- seconds are swept away periodically (see chat.SweepAutoDelete).
    auto_delete_seconds INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS chat_members (
    chat_id INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role TEXT NOT NULL DEFAULT 'member',
    joined_at INTEGER NOT NULL,
    PRIMARY KEY (chat_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_chat_members_user ON chat_members(user_id);

CREATE TABLE IF NOT EXISTS chat_folder_pins (
    chat_id INTEGER NOT NULL,
    user_id INTEGER NOT NULL,
    folder TEXT NOT NULL,
    pin_order INTEGER NOT NULL,
    PRIMARY KEY (user_id, folder, chat_id),
    FOREIGN KEY (chat_id, user_id) REFERENCES chat_members(chat_id, user_id) ON DELETE CASCADE
);


CREATE TABLE IF NOT EXISTS direct_calls (
    id TEXT PRIMARY KEY,
    chat_id INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    caller_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    callee_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    state TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    answered_at INTEGER,
    ended_at INTEGER
);

CREATE INDEX IF NOT EXISTS idx_direct_calls_caller ON direct_calls(caller_id, state);
CREATE INDEX IF NOT EXISTS idx_direct_calls_callee ON direct_calls(callee_id, state);
CREATE INDEX IF NOT EXISTS idx_direct_calls_expiry ON direct_calls(state, expires_at);

CREATE TABLE IF NOT EXISTS sticker_packs (
    code TEXT PRIMARY KEY,
    owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_sticker_packs_owner ON sticker_packs(owner_id);

CREATE TABLE IF NOT EXISTS sticker_pack_members (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    pack_code TEXT NOT NULL REFERENCES sticker_packs(code) ON DELETE CASCADE,
    PRIMARY KEY (user_id, pack_code)
);

CREATE TABLE IF NOT EXISTS stickers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    pack_code TEXT NOT NULL REFERENCES sticker_packs(code) ON DELETE CASCADE,
    label TEXT NOT NULL,
    mime TEXT NOT NULL,
    data BLOB NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_stickers_pack ON stickers(pack_code, id);

CREATE TABLE IF NOT EXISTS chat_topics (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    chat_id INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    is_general INTEGER NOT NULL DEFAULT 0,
    closed INTEGER NOT NULL DEFAULT 0
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_chat_topics_general ON chat_topics(chat_id) WHERE is_general = 1;
CREATE INDEX IF NOT EXISTS idx_chat_topics_chat ON chat_topics(chat_id, id);

CREATE TABLE IF NOT EXISTS chat_topic_reads (
    topic_id INTEGER NOT NULL REFERENCES chat_topics(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    last_message_id INTEGER NOT NULL,
    PRIMARY KEY (topic_id, user_id)
);

-- Messages belong to a chat. Ciphertext + nonce hold different things
-- depending on chats.type: for direct_secret, they're end-to-end
-- encrypted client-side (the server never has a key that can read them --
-- see users.public_key). For direct_cloud/group/conference, they're
-- encrypted server-side at rest with a key the server itself holds (see
-- chat.CloudCipher) -- readable by the server by design, so history is
-- recoverable from any device on login, unlike a secret chat.
CREATE TABLE IF NOT EXISTS messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    chat_id INTEGER REFERENCES chats(id) ON DELETE CASCADE,
    sender_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    recipient_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    ciphertext TEXT NOT NULL,
    nonce TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    read_at INTEGER,
    edited_at INTEGER,
    deleted_at INTEGER,
    topic_id INTEGER REFERENCES chat_topics(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_messages_pair ON messages(sender_id, recipient_id, id);
CREATE INDEX IF NOT EXISTS idx_messages_pair_rev ON messages(recipient_id, sender_id, id);
-- idx_messages_chat is created in Go, after migrate() adds messages.chat_id
-- -- on an existing database this CREATE TABLE is a no-op (the table
-- already exists without that column), so an index referencing it here
-- would fail until the ALTER TABLE in migrate() has run.

-- Per-user address book. Adding a contact does not add the reverse relationship.
CREATE TABLE IF NOT EXISTS contacts (
    owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    contact_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (owner_id, contact_id)
);

-- A blocks B: B can no longer message or call A. One-directional (unlike
-- contacts, blocking isn't mutual) and independent of the contacts table --
-- blocking doesn't remove a contact, it just gates messaging/calling.
CREATE TABLE IF NOT EXISTS blocked_users (
    blocker_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    blocked_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (blocker_id, blocked_id)
);

-- One row per (message, user, emoji) -- the same user can react to one
-- message with several different emoji, but not stack the same emoji
-- twice (the primary key enforces that; toggling just deletes the row).
CREATE TABLE IF NOT EXISTS message_reactions (
    message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    emoji TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (message_id, user_id, emoji)
);

CREATE INDEX IF NOT EXISTS idx_message_reactions_message ON message_reactions(message_id);

-- Poll votes (H2): the poll question/options themselves live in the
-- message's ciphertext/text like any other envelope, but who voted for
-- what has to stay outside it (see message_reactions) so anyone in the
-- chat can vote, not just the poll's author.
CREATE TABLE IF NOT EXISTS message_poll_votes (
    message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    option_index INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (message_id, user_id, option_index)
);

CREATE INDEX IF NOT EXISTS idx_message_poll_votes_message ON message_poll_votes(message_id);

-- Stable retries for encrypted messages sent from a device's offline queue.
CREATE TABLE IF NOT EXISTS secret_outbox_deliveries (
    chat_id INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    sender_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    nonce TEXT NOT NULL,
    PRIMARY KEY (chat_id, sender_id, nonce)
);

-- Private pins are scoped to an account and removed with the message.
CREATE TABLE IF NOT EXISTS personal_message_pins (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    pinned_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, message_id)
);

CREATE INDEX IF NOT EXISTS idx_personal_message_pins_message ON personal_message_pins(message_id);

-- Checklist item state (H2): shared, not per-user -- any chat member can
-- check/uncheck any item, same as a real shared to-do list. One row per
-- checked item; an absent row means unchecked.
CREATE TABLE IF NOT EXISTS message_checklist_state (
    message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    item_index INTEGER NOT NULL,
    checked_by_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    checked_at INTEGER NOT NULL,
    PRIMARY KEY (message_id, item_index)
);

CREATE INDEX IF NOT EXISTS idx_message_checklist_state_message ON message_checklist_state(message_id);

-- View-once messages (D.3): a real, one-time-viewable message that's
-- hard-deleted once its view budget is used up -- a third, separate
-- mechanism from spoilers (D.1, formatting only) and sensitive/vault
-- (D.2, password-gated but never deleted). One shared row, not
-- Message-level budget. The original shared counts remain as a baseline
-- for messages sent before recipient tracking was introduced.
CREATE TABLE IF NOT EXISTS message_view_once (
    message_id INTEGER PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    max_views INTEGER,
    seconds INTEGER,
    views INTEGER NOT NULL DEFAULT 0,
    first_viewed_at INTEGER
);

CREATE TABLE IF NOT EXISTS message_view_receipts (
    message_id INTEGER NOT NULL REFERENCES message_view_once(message_id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    views INTEGER NOT NULL,
    first_viewed_at INTEGER NOT NULL,
    last_viewed_at INTEGER NOT NULL,
    PRIMARY KEY (message_id, user_id)
);

-- Passkeys (H20, WebAuthn). Each row is one registered authenticator --
-- data_json is the go-webauthn library's own Credential struct, stored
-- opaquely (same "raw JSON pass-through" pattern as settings_json/
-- avatars_json) since it already round-trips cleanly and this app never
-- needs to query into its fields, only load-modify-save it whole.
-- credential_id is the base64url form of Credential.ID, indexed so a
-- discoverable (passwordless) login can look up the owning account by the
-- credential the browser presents, before any username is known.
CREATE TABLE IF NOT EXISTS webauthn_credentials (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL DEFAULT '',
    data_json TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used_at INTEGER
);

CREATE INDEX IF NOT EXISTS idx_webauthn_credentials_user ON webauthn_credentials(user_id);

-- Short-lived server-side storage for the challenge/session state a
-- WebAuthn ceremony needs between its Begin and Finish calls -- the
-- browser only round-trips an opaque token, never the session data
-- itself. user_id is NULL for a discoverable (passwordless) login
-- attempt, where the account isn't known until the assertion comes back.
CREATE TABLE IF NOT EXISTS webauthn_sessions (
    token TEXT PRIMARY KEY,
    user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
    purpose TEXT NOT NULL,
    data_json TEXT NOT NULL,
    created_at INTEGER NOT NULL
);

-- Short-lived codes for anything that needs to prove control of an email
-- address or confirm an already-authenticated action by a second factor --
-- linking an email, resetting a forgotten password, email 2FA. `purpose`
-- keeps these uses from being interchangeable (a code minted for one can't
-- be replayed for another) even though they share one table.
CREATE TABLE IF NOT EXISTS verification_codes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose TEXT NOT NULL,
    code TEXT NOT NULL,
    -- Only meaningful for purpose = 'link_email': the not-yet-verified
    -- address the code was sent to, applied to users.email once the code
    -- is confirmed. Other purposes (password reset, 2FA) act on the
    -- account's already-verified email and leave this NULL.
    target TEXT,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at INTEGER
);

CREATE INDEX IF NOT EXISTS idx_verification_codes_user ON verification_codes(user_id, purpose);

-- Encrypted file/media attachments -- deliberately holds NO filename or
-- mime type. Those travel client-side only, inside the encrypted message
-- envelope that references an attachment (see chat.FileEnvelope on the
-- frontend), so the server never learns what a file is called or what kind
-- of file it is, only who sent how many bytes to whom and when. The
-- ciphertext itself lives on disk (attachmentsDir/<id>.bin), not in SQLite.
CREATE TABLE IF NOT EXISTS attachments (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    chat_id INTEGER REFERENCES chats(id) ON DELETE CASCADE,
    sender_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    recipient_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    size INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);


-- Keep the restriction even after message expiry while the file exists.
CREATE TABLE IF NOT EXISTS view_limited_attachments (
    attachment_id INTEGER PRIMARY KEY REFERENCES attachments(id) ON DELETE CASCADE,
    message_id INTEGER REFERENCES message_view_once(message_id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_attachments_sender ON attachments(sender_id);

CREATE TABLE IF NOT EXISTS conference_history (
    room_code TEXT PRIMARY KEY,
    owner_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    last_joined_at INTEGER NOT NULL,
    limited_mode INTEGER NOT NULL DEFAULT 0,
    title TEXT NOT NULL DEFAULT '',
    participant_permissions INTEGER NOT NULL DEFAULT 71,
    broadcast_limit INTEGER NOT NULL DEFAULT 1,
    suppress_other_video INTEGER NOT NULL DEFAULT 0,
    p2p_broadcast INTEGER NOT NULL DEFAULT 0,
    p2p_max_height INTEGER NOT NULL DEFAULT 720,
    p2p_max_fps INTEGER NOT NULL DEFAULT 30,
    local_recording INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS conference_permissions (
    room_code TEXT NOT NULL REFERENCES conference_history(room_code) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    permissions INTEGER NOT NULL,
    PRIMARY KEY (room_code, user_id)
);

CREATE TABLE IF NOT EXISTS conference_invites (
    token_hash TEXT PRIMARY KEY,
    room_code TEXT NOT NULL REFERENCES conference_history(room_code) ON DELETE CASCADE,
    created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    secret TEXT NOT NULL,
    password_hash BLOB,
    expires_at INTEGER
);

CREATE TABLE IF NOT EXISTS conference_attendees (
    room_code TEXT NOT NULL REFERENCES conference_history(room_code) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    display_name TEXT NOT NULL,
    personal_name TEXT NOT NULL DEFAULT '',
    joined_at INTEGER NOT NULL,
    PRIMARY KEY (room_code, user_id)
);
CREATE INDEX IF NOT EXISTS idx_conference_attendees_user ON conference_attendees(user_id);

CREATE TABLE IF NOT EXISTS conference_recordings (
    id TEXT PRIMARY KEY,
    room_code TEXT NOT NULL REFERENCES conference_history(room_code) ON DELETE CASCADE,
    owner_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
    started_at INTEGER NOT NULL,
    heartbeat_at INTEGER NOT NULL DEFAULT 0,
    finished_at INTEGER,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    session_id TEXT,
    creator_session TEXT,
    source_started_at BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_conference_recordings_room ON conference_recordings(room_code, started_at);
CREATE INDEX IF NOT EXISTS idx_conference_recordings_owner ON conference_recordings(owner_id);

CREATE TABLE IF NOT EXISTS conference_recording_access (
    recording_id TEXT NOT NULL REFERENCES conference_recordings(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    display_name TEXT NOT NULL,
    PRIMARY KEY (recording_id, user_id)
);

CREATE TABLE IF NOT EXISTS conference_recording_tracks (
    recording_id TEXT NOT NULL REFERENCES conference_recordings(id) ON DELETE CASCADE,
    id TEXT NOT NULL,
    file_key TEXT NOT NULL UNIQUE,
    username TEXT NOT NULL,
    display_name TEXT NOT NULL,
    kind TEXT NOT NULL,
    offset_ms INTEGER NOT NULL,
    duration_ms INTEGER NOT NULL,
    mime_type TEXT NOT NULL,
    chunks INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (recording_id, id)
);

CREATE TABLE IF NOT EXISTS conference_recording_links (
    token TEXT PRIMARY KEY,
    recording_id TEXT NOT NULL REFERENCES conference_recordings(id) ON DELETE CASCADE,
    secret TEXT NOT NULL,
    password_hash BLOB,
    expires_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS saved_gifs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    credit TEXT NOT NULL DEFAULT '',
    content_hash BLOB NOT NULL,
    ciphertext BLOB NOT NULL,
    UNIQUE (user_id, content_hash)
);
CREATE INDEX IF NOT EXISTS idx_saved_gifs_user ON saved_gifs(user_id, id DESC);

CREATE TABLE IF NOT EXISTS location_device_profiles (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    icon TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, device_id)
);

CREATE TABLE IF NOT EXISTS live_locations (
    message_id INTEGER PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    chat_id INTEGER NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    creator_device TEXT NOT NULL,
    allowed_devices TEXT NOT NULL,
    all_devices INTEGER NOT NULL DEFAULT 0,
    show_devices INTEGER NOT NULL DEFAULT 0,
    expires_at INTEGER,
    stopped_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_live_locations_user ON live_locations(user_id);

CREATE TABLE IF NOT EXISTS live_location_fixes (
    message_id INTEGER NOT NULL REFERENCES live_locations(message_id) ON DELETE CASCADE,
    device_id TEXT NOT NULL,
    payload BLOB NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (message_id, device_id)
);

CREATE TABLE IF NOT EXISTS interactive_messages (
    message_id INTEGER PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    root_id INTEGER REFERENCES messages(id) ON DELETE SET NULL,
    forwarded INTEGER NOT NULL DEFAULT 0,
    kind TEXT NOT NULL CHECK (kind IN ('poll','checklist')),
    allow_others INTEGER NOT NULL,
    allow_add INTEGER NOT NULL DEFAULT 0,
    allow_forward INTEGER NOT NULL,
    anonymous INTEGER NOT NULL,
    multiple INTEGER NOT NULL,
    item_keys TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_interactive_root ON interactive_messages(root_id);

CREATE TABLE IF NOT EXISTS checklist_additions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    item_key INTEGER NOT NULL,
    payload BLOB NOT NULL,
    UNIQUE(message_id,item_key)
);

CREATE TABLE IF NOT EXISTS login_challenges (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_hash BLOB NOT NULL UNIQUE,
    totp INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    attempts INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS security_attempts (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL,
    attempts INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS security_confirmations (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    token_hash BLOB NOT NULL,
    action TEXT NOT NULL,
    method TEXT NOT NULL,
    code_hash BLOB NOT NULL,
    security_version INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    verified INTEGER NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    prepared INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS attachment_message_refs (
    attachment_id INTEGER NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    message_id INTEGER NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    PRIMARY KEY (attachment_id, message_id)
);
CREATE INDEX IF NOT EXISTS idx_attachment_message_refs_message ON attachment_message_refs(message_id);

CREATE TABLE IF NOT EXISTS android_push_tokens (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    token TEXT NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS chat_folder_preferences (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    folders TEXT NOT NULL DEFAULT '[]'
);

CREATE TABLE IF NOT EXISTS remote_sessions (
    id TEXT PRIMARY KEY,
    host_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    password_hash BLOB,
    permissions INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    closed_at INTEGER,
    last_seen_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_remote_sessions_host ON remote_sessions(host_user_id, closed_at, expires_at);

CREATE TABLE IF NOT EXISTS remote_session_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL REFERENCES remote_sessions(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL,
    kind TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_remote_session_events_session ON remote_session_events(session_id, created_at);
