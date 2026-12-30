// Package auth implements the account system for the light service: users,
// password-based login, cookie sessions, and admin-controlled registration.
// It exists only to keep calls private to invited friends and to sync a
// user's personal settings across devices -- it is deliberately not a full
// social layer (that belongs to the deferred "heavy" version).
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrRegistrationClosed    = errors.New("registration is closed")
	ErrUsernameTaken         = errors.New("username is already taken")
	ErrInvalidUsername       = errors.New("username must be 3-32 characters: letters, digits, underscore, dot")
	ErrWeakPassword          = errors.New("password must be at least 8 characters")
	ErrInvalidCredentials    = errors.New("invalid username or password")
	ErrInvalidSession        = errors.New("invalid or expired session")
	ErrInvalidToken          = errors.New("invalid, expired, or already used invite link")
	ErrEmailUsedForTwoFactor = errors.New("Отключите получение кода по почте или в чате перед отвязкой почты")
	ErrEmailNotVerified      = errors.New("Сначала привяжите и подтвердите почту")
)

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9_.]{3,32}$`)

const (
	sessionTTL      = 90 * 24 * time.Hour
	registrationKey = "registration_open"
)

type User struct {
	ID           int64
	Username     string
	DisplayName  string
	IsAdmin      bool
	SettingsJSON string
	// Avatar is a data: URI (client-side resized before upload) or empty
	// if the user hasn't set one -- stored as a plain TEXT column same as
	// settings_json, no separate file storage.
	Avatar string
	// PublicKey is the base64-encoded raw ECDH public key generated
	// client-side for E2E-encrypted chat -- empty until the client uploads
	// one (first login after this feature shipped, or a fresh account).
	// The matching private key never leaves the browser.
	PublicKey string
	// Email is empty until the account links and verifies one (see
	// verification_codes / purposeLinkEmail) -- linking is optional, not
	// every account has one.
	Email         string
	EmailVerified bool
	// TwoFactorEnabled enables email codes. VerificationChannel records whether
	// chat delivery is also enabled.
	TwoFactorEnabled    bool
	VerificationChannel string
	// AvatarsJSON is a JSON array of extra avatar data URIs (H1b) -- Avatar
	// above stays the "primary" one shown everywhere by default, this is
	// the rest of the scrollable set. Kept as a raw JSON string end to end
	// (like SettingsJSON) since the server never needs to inspect it, only
	// pass it through.
	AvatarsJSON string
	// Bio is a short user-controlled "about me" text shown on the profile
	// view -- empty until set, length-capped server-side (see
	// UpdateProfile), rendered as plain text on the client (never {@html}).
	Bio       string
	CreatedAt time.Time
	// IsBot marks an account created via CreateBot (H30) -- it has no
	// usable password (Authenticate always fails for it) and instead
	// authenticates Bot API requests with a bearer token, checked
	// separately by UserForBotToken so the token itself never rides along
	// on the general user-scanning path below.
	IsBot bool
	// TOTP is an independent second-factor method. TOTPSecret is returned
	// only during setup, before TOTPEnabled flips on.
	TOTPSecret  string
	TOTPEnabled bool
}

func (u *User) ChatTwoFactorEnabled() bool {
	return u.VerificationChannel == "chat" && (u.TOTPEnabled || u.TwoFactorEnabled && u.EmailVerified)
}

type Service struct {
	db *sql.DB

	// AI: optional -- set via SetGeoIPLookup when MAXMIND_LICENSE_KEY is
	// configured (see cmd/server/main.go). nil means city lookups are
	// simply skipped, same as if the column were never populated.
	geoCity func(ip string) string
}

func NewService(db *sql.DB) *Service {
	return &Service{db: db}
}

// SetGeoIPLookup wires in a city lookup (server/internal/geoip.Service.City)
// used by CreateSession to fill sessions.city best-effort. Not part of
// NewService's signature so callers that don't configure GeoIP (no license
// key set) don't need to pass anything.
func (s *Service) SetGeoIPLookup(lookup func(ip string) string) {
	s.geoCity = lookup
}

func hashPassword(plain string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

func randomToken(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func validateNewAccount(username, password string) error {
	if !usernameRe.MatchString(username) {
		return ErrInvalidUsername
	}
	if len(password) < 8 {
		return ErrWeakPassword
	}
	return nil
}

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	var isAdmin, twoFactorEnabled, isBot, totpEnabled int
	var createdAt int64
	var avatar, publicKey, email, totpSecret, bio sql.NullString
	var emailVerifiedAt sql.NullInt64
	var avatarsJSON sql.NullString
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &isAdmin, &u.SettingsJSON, &avatar, &publicKey, &createdAt, &email, &emailVerifiedAt, &twoFactorEnabled, &u.VerificationChannel, &avatarsJSON, &isBot, &totpSecret, &totpEnabled, &bio); err != nil {
		return nil, err
	}
	u.IsAdmin = isAdmin != 0
	u.Avatar = avatar.String
	u.PublicKey = publicKey.String
	u.CreatedAt = time.Unix(createdAt, 0)
	u.Email = email.String
	u.EmailVerified = emailVerifiedAt.Valid
	u.TwoFactorEnabled = twoFactorEnabled != 0
	u.AvatarsJSON = avatarsJSON.String
	if u.AvatarsJSON == "" {
		u.AvatarsJSON = "[]"
	}
	u.IsBot = isBot != 0
	u.TOTPSecret = totpSecret.String
	u.TOTPEnabled = totpEnabled != 0
	u.Bio = bio.String
	return &u, nil
}

const userColumns = "id, username, display_name, is_admin, settings_json, avatar, public_key, created_at, email, email_verified_at, two_factor_enabled, verification_channel, avatars_json, is_bot, totp_secret, totp_enabled, bio"

// SeedAdmin creates the first admin account if the users table is empty.
// It is a no-op (not an error) if any user already exists.
func (s *Service) SeedAdmin(username, password, displayName string) error {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return fmt.Errorf("count users: %w", err)
	}
	if count > 0 {
		return nil
	}
	if username == "" || password == "" {
		return fmt.Errorf("no users exist yet and no admin credentials were provided (set ADMIN_USERNAME/ADMIN_PASSWORD)")
	}
	if err := validateNewAccount(username, password); err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	if displayName == "" {
		displayName = username
	}
	_, err = s.db.Exec(
		`INSERT INTO users (username, password_hash, display_name, is_admin, settings_json, created_at)
		 VALUES ($1, $2, $3, 1, '{}', $4)`,
		username, hash, displayName, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("insert admin user: %w", err)
	}
	return nil
}

func (s *Service) IsRegistrationOpen() (bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM app_settings WHERE key = $1`, registrationKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read registration setting: %w", err)
	}
	return value == "true", nil
}

// GetAppSetting reads a generic app_settings row, or fallback if unset.
// registration_open (above) predates this and keeps its own typed
// accessors; this is the general-purpose version for anything added since
// (currently just max_idle_rooms).
func (s *Service) GetAppSetting(key, fallback string) (string, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM app_settings WHERE key = $1`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return fallback, nil
	}
	if err != nil {
		return "", fmt.Errorf("read app setting %s: %w", key, err)
	}
	return value, nil
}

func (s *Service) SetAppSetting(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO app_settings (key, value) VALUES ($1, $2)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("write app setting %s: %w", key, err)
	}
	return nil
}

func (s *Service) SetRegistrationOpen(open bool) error {
	value := "false"
	if open {
		value = "true"
	}
	_, err := s.db.Exec(
		`INSERT INTO app_settings (key, value) VALUES ($1, $2)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		registrationKey, value,
	)
	if err != nil {
		return fmt.Errorf("write registration setting: %w", err)
	}
	return nil
}

func (s *Service) createUser(username, password, displayName string) (*User, error) {
	if err := validateNewAccount(username, password); err != nil {
		return nil, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	if displayName == "" {
		displayName = username
	}
	now := time.Now().Unix()
	var id int64
	if err := s.db.QueryRow(
		`INSERT INTO users (username, password_hash, display_name, is_admin, settings_json, created_at)
		 VALUES ($1, $2, $3, 0, '{}', $4) RETURNING id`,
		username, hash, displayName, now,
	).Scan(&id); err != nil {
		if isUniqueConstraintErr(err) {
			return nil, ErrUsernameTaken
		}
		return nil, fmt.Errorf("insert user: %w", err)
	}
	return &User{ID: id, Username: username, DisplayName: displayName, CreatedAt: time.Unix(now, 0), SettingsJSON: "{}"}, nil
}

// Register creates a new account via open (self-serve) registration.
// It fails with ErrRegistrationClosed unless an admin has enabled it.
func (s *Service) Register(username, password, displayName string) (*User, error) {
	open, err := s.IsRegistrationOpen()
	if err != nil {
		return nil, err
	}
	if !open {
		return nil, ErrRegistrationClosed
	}
	return s.createUser(username, password, displayName)
}

// Authenticate verifies a username/password pair.
func (s *Service) Authenticate(username, password string) (*User, error) {
	row := s.db.QueryRow(
		`SELECT `+userColumns+`, password_hash FROM users WHERE username = $1`, username,
	)
	var u User
	var isAdmin, twoFactorEnabled, isBot, totpEnabled int
	var createdAt int64
	var avatar, publicKey, email, avatarsJSON, totpSecret, bio sql.NullString
	var emailVerifiedAt sql.NullInt64
	var hash string
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &isAdmin, &u.SettingsJSON, &avatar, &publicKey, &createdAt, &email, &emailVerifiedAt, &twoFactorEnabled, &u.VerificationChannel, &avatarsJSON, &isBot, &totpSecret, &totpEnabled, &bio, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("lookup user: %w", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return nil, ErrInvalidCredentials
	}
	u.IsAdmin = isAdmin != 0
	u.Avatar = avatar.String
	u.PublicKey = publicKey.String
	u.CreatedAt = time.Unix(createdAt, 0)
	u.Email = email.String
	u.EmailVerified = emailVerifiedAt.Valid
	u.TwoFactorEnabled = twoFactorEnabled != 0
	u.IsBot = isBot != 0
	u.AvatarsJSON = avatarsJSON.String
	if u.AvatarsJSON == "" {
		u.AvatarsJSON = "[]"
	}
	u.TOTPSecret = totpSecret.String
	u.TOTPEnabled = totpEnabled != 0
	u.Bio = bio.String
	return &u, nil
}

// AuthenticateByLogin resolves login as a username, or -- if it looks like
// an email address -- the account whose verified linked email matches it,
// then checks password the same way Authenticate does. A login typed as an
// email that doesn't resolve to any verified account fails the same way a
// wrong username would, without revealing which case it was.
func (s *Service) AuthenticateByLogin(login, password string) (*User, error) {
	username := login
	if strings.Contains(login, "@") {
		u, err := s.GetUserByEmail(login)
		if err != nil {
			return nil, fmt.Errorf("lookup user by email: %w", err)
		}
		if u == nil || !u.EmailVerified {
			return nil, ErrInvalidCredentials
		}
		username = u.Username
	}
	return s.Authenticate(username, password)
}

func (s *Service) CreateSession(userID int64, userAgent, ip string) (id string, expiresAt time.Time, err error) {
	id, err = randomToken(32)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now()
	expiresAt = now.Add(sessionTTL)
	var city string
	if s.geoCity != nil {
		city = s.geoCity(ip)
	}
	_, err = s.db.Exec(
		`INSERT INTO sessions (id, user_id, created_at, expires_at, last_active_at, user_agent, ip, city) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		id, userID, now.Unix(), expiresAt.Unix(), now.Unix(), userAgent, ip, city,
	)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("insert session: %w", err)
	}
	return id, expiresAt, nil
}

func (s *Service) DeleteSession(sessionID string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id = $1`, sessionID)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// touchThrottle limits how often a session's last_active_at is rewritten --
// every authenticated request would otherwise mean a write per request; a
// user actively using the app doesn't need a truer resolution than this.
const touchThrottle = 60 * time.Second

// TouchSession bumps a session's last_active_at to now, throttled so a
// burst of requests (chat polling, WS traffic) doesn't turn into a write
// storm. Errors are deliberately swallowed by callers -- this is a
// best-effort freshness signal for the sessions UI, not load-bearing.
func (s *Service) TouchSession(sessionID string) error {
	now := time.Now()
	_, err := s.db.Exec(
		`UPDATE sessions SET last_active_at = $1 WHERE id = $2 AND (last_active_at IS NULL OR last_active_at < $3)`,
		now.Unix(), sessionID, now.Add(-touchThrottle).Unix(),
	)
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

type Session struct {
	ID           string
	UserID       int64
	CreatedAt    time.Time
	LastActiveAt time.Time
	UserAgent    string
	IP           string
	City         string
	ExpiresAt    time.Time
}

// SessionPublicID identifies a browser session without revealing its cookie.
func SessionPublicID(id string) string {
	digest := sha256.Sum256([]byte(id))
	return hex.EncodeToString(digest[:])
}

func scanSession(row interface{ Scan(...any) error }) (*Session, error) {
	var sess Session
	var createdAt, expiresAt int64
	var lastActiveAt sql.NullInt64
	var userAgent, ip, city sql.NullString
	if err := row.Scan(&sess.ID, &sess.UserID, &createdAt, &expiresAt, &lastActiveAt, &userAgent, &ip, &city); err != nil {
		return nil, err
	}
	sess.CreatedAt = time.Unix(createdAt, 0)
	sess.ExpiresAt = time.Unix(expiresAt, 0)
	sess.UserAgent = userAgent.String
	sess.IP = ip.String
	sess.City = city.String
	if lastActiveAt.Valid {
		sess.LastActiveAt = time.Unix(lastActiveAt.Int64, 0)
	} else {
		sess.LastActiveAt = sess.CreatedAt
	}
	return &sess, nil
}

// ListSessions returns userID's non-expired sessions, most recently active
// first.
func (s *Service) ListSessions(userID int64) ([]*Session, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, created_at, expires_at, last_active_at, user_agent, ip, city
		 FROM sessions WHERE user_id = $1 AND expires_at > $2 ORDER BY COALESCE(last_active_at, created_at) DESC`,
		userID, time.Now().Unix(),
	)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()
	var sessions []*Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		sessions = append(sessions, sess)
	}
	return sessions, rows.Err()
}

func (s *Service) GetSession(sessionID string) (*Session, error) {
	row := s.db.QueryRow(`SELECT id, user_id, created_at, expires_at, last_active_at, user_agent, ip, city FROM sessions WHERE id = $1`, sessionID)
	sess, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}
	return sess, nil
}

// RevokeSession deletes sessionID if it belongs to userID -- returns false
// (not an error) if it doesn't exist or isn't theirs, same "not found or not
// yours" shape as the chat package's ownership-gated deletes.
func (s *Service) RevokeSession(userID int64, sessionID string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM sessions WHERE id = $1 AND user_id = $2`, sessionID, userID)
	if err != nil {
		return false, fmt.Errorf("revoke session: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("revoke session rows affected: %w", err)
	}
	return n > 0, nil
}

// RevokeAllSessions deletes every session for userID -- used after a
// password reset, where there's no "current" session to keep (the reset
// happens unauthenticated) and every existing login should be forced to
// re-authenticate with the new password.
func (s *Service) RevokeAllSessions(userID int64) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = $1`, userID)
	if err != nil {
		return fmt.Errorf("revoke all sessions: %w", err)
	}
	return nil
}

// RevokeOtherSessions deletes every session for userID except
// exceptSessionID -- used by the "log out everywhere else" action.
func (s *Service) RevokeOtherSessions(userID int64, exceptSessionID string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = $1 AND id != $2`, userID, exceptSessionID)
	if err != nil {
		return fmt.Errorf("revoke other sessions: %w", err)
	}
	return nil
}

// UserForSession resolves a session cookie value to its user, or
// ErrInvalidSession if the session doesn't exist or has expired.
func (s *Service) UserForSession(sessionID string) (*User, error) {
	if sessionID == "" {
		return nil, ErrInvalidSession
	}
	row := s.db.QueryRow(`
		SELECT u.id, u.username, u.display_name, u.is_admin, u.settings_json, u.avatar, u.public_key, u.created_at, u.email, u.email_verified_at, u.two_factor_enabled, u.verification_channel, u.avatars_json, u.is_bot, u.totp_secret, u.totp_enabled, u.bio, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.id = $1`, sessionID,
	)
	var u User
	var isAdmin, twoFactorEnabled, isBot, totpEnabled int
	var createdAt, expiresAt int64
	var avatar, publicKey, email, avatarsJSON, totpSecret, bio sql.NullString
	var emailVerifiedAt sql.NullInt64
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &isAdmin, &u.SettingsJSON, &avatar, &publicKey, &createdAt, &email, &emailVerifiedAt, &twoFactorEnabled, &u.VerificationChannel, &avatarsJSON, &isBot, &totpSecret, &totpEnabled, &bio, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInvalidSession
	}
	if err != nil {
		return nil, fmt.Errorf("lookup session: %w", err)
	}
	if time.Now().After(time.Unix(expiresAt, 0)) {
		_ = s.DeleteSession(sessionID)
		return nil, ErrInvalidSession
	}
	u.IsAdmin = isAdmin != 0
	u.Avatar = avatar.String
	u.PublicKey = publicKey.String
	u.CreatedAt = time.Unix(createdAt, 0)
	u.Email = email.String
	u.IsBot = isBot != 0
	u.EmailVerified = emailVerifiedAt.Valid
	u.TwoFactorEnabled = twoFactorEnabled != 0
	u.AvatarsJSON = avatarsJSON.String
	if u.AvatarsJSON == "" {
		u.AvatarsJSON = "[]"
	}
	u.TOTPSecret = totpSecret.String
	u.TOTPEnabled = totpEnabled != 0
	u.Bio = bio.String
	return &u, nil
}

func (s *Service) UpdateSettings(userID int64, settingsJSON string) error {
	_, err := s.db.Exec(`UPDATE users SET settings_json = $1 WHERE id = $2`, settingsJSON, userID)
	if err != nil {
		return fmt.Errorf("update settings: %w", err)
	}
	return nil
}

// MaxBioLength caps the "about me" text (bio) -- 200 chars is generous
// compared to Telegram's 70 but keeps rows from growing unbounded; the
// settings UI enforces the same limit client-side (maxlength + counter) but
// this is the check that actually matters since the client can't be trusted.
const MaxBioLength = 200

// UpdateProfile partially updates display name, avatar, and/or bio -- nil
// means leave that field unchanged.
func (s *Service) UpdateProfile(userID int64, displayName, avatar, bio *string) error {
	if displayName != nil {
		trimmed := strings.TrimSpace(*displayName)
		if trimmed == "" || len(trimmed) > 64 {
			return fmt.Errorf("display name must be 1-64 characters")
		}
		if _, err := s.db.Exec(`UPDATE users SET display_name = $1 WHERE id = $2`, trimmed, userID); err != nil {
			return fmt.Errorf("update display name: %w", err)
		}
	}
	if avatar != nil {
		if _, err := s.db.Exec(`UPDATE users SET avatar = $1 WHERE id = $2`, *avatar, userID); err != nil {
			return fmt.Errorf("update avatar: %w", err)
		}
	}
	if bio != nil {
		trimmed := strings.TrimSpace(*bio)
		if utf8.RuneCountInString(trimmed) > MaxBioLength {
			return fmt.Errorf("bio must be at most %d characters", MaxBioLength)
		}
		if _, err := s.db.Exec(`UPDATE users SET bio = $1 WHERE id = $2`, trimmed, userID); err != nil {
			return fmt.Errorf("update bio: %w", err)
		}
	}
	return nil
}

// SetAvatars replaces the extra-avatars array (H1b) -- avatarsJSON is
// trusted to already be a valid JSON array string (the handler decodes and
// re-encodes it, see handleUpdateAvatars), this just stores it.
func (s *Service) SetAvatars(userID int64, avatarsJSON string) error {
	if _, err := s.db.Exec(`UPDATE users SET avatars_json = $1 WHERE id = $2`, avatarsJSON, userID); err != nil {
		return fmt.Errorf("update avatars: %w", err)
	}
	return nil
}

// SetPublicKey stores the client-generated ECDH public key used for E2E
// chat -- base64-encoded raw key bytes, opaque to the server.
func (s *Service) SetPublicKey(userID int64, publicKey string) error {
	_, err := s.db.Exec(`UPDATE users SET public_key = $1 WHERE id = $2`, publicKey, userID)
	if err != nil {
		return fmt.Errorf("update public key: %w", err)
	}
	return nil
}

// ChangePassword verifies currentPassword against the stored hash before
// replacing it -- the one path that doesn't require re-authenticating via a
// fresh login, so it re-checks the password itself instead of trusting the
// caller's session.
func (s *Service) ChangePassword(userID int64, currentPassword, newPassword, currentSession string) error {
	var hash string
	if err := s.db.QueryRow(`SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&hash); err != nil {
		return fmt.Errorf("lookup password hash: %w", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(currentPassword)); err != nil {
		return ErrInvalidCredentials
	}
	if len(newPassword) < 8 {
		return ErrWeakPassword
	}
	newHash, err := hashPassword(newPassword)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE users SET password_hash = $1, security_version=security_version+1 WHERE id = $2 AND password_hash = $3`, newHash, userID, hash)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrInvalidCredentials
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = $1 AND id <> $2`, userID, currentSession); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM login_challenges WHERE user_id = $1`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) GetUserByEmail(email string) (*User, error) {
	row := s.db.QueryRow(`SELECT `+userColumns+` FROM users WHERE email = $1`, email)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup user by email: %w", err)
	}
	return u, nil
}

// SetVerifiedEmail marks email as linked+verified for userID -- called only
// after a verification code round-trip succeeds (see ConsumeVerificationCode).
func (s *Service) SetVerifiedEmail(userID int64, email string) error {
	_, err := s.db.Exec(`UPDATE users SET email = $1, email_verified_at = $2, security_version=security_version+1 WHERE id = $3`, email, time.Now().Unix(), userID)
	if err != nil {
		return fmt.Errorf("set verified email: %w", err)
	}
	return nil
}

func (s *Service) UnlinkEmail(userID int64) error {
	result, err := s.db.Exec(`UPDATE users SET email = NULL, email_verified_at = NULL, security_version=security_version+1
		WHERE id = $1 AND two_factor_enabled = 0`, userID)
	if err != nil {
		return fmt.Errorf("unlink email: %w", err)
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrEmailUsedForTwoFactor
	}
	return err
}

// Delivery-based 2FA requires a confirmed email even when using the service chat.
func (s *Service) SetTwoFactorEnabled(userID int64, enabled bool) error {
	n := 0
	if enabled {
		n = 1
	}
	result, err := s.db.Exec(`UPDATE users SET two_factor_enabled = $1, security_version=security_version+1,
		verification_channel = CASE WHEN $1 = 0 AND totp_enabled = 0 THEN 'email' ELSE verification_channel END
		WHERE id = $2 AND ($1 = 0 OR email_verified_at IS NOT NULL)`, n, userID)
	if err != nil {
		return fmt.Errorf("set two-factor enabled: %w", err)
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrEmailNotVerified
	}
	return err
}

// AJ: TOTP setup is two steps -- SetPendingTOTPSecret stores a freshly
// generated secret with totp_enabled still 0 (so it can't be used to log in
// yet), then EnableTOTP flips it on once the account proves it actually
// scanned the QR code by submitting a valid code back. DisableTOTP clears
// the secret entirely rather than just flipping the flag, so a disabled-then
// re-enabled setup always starts from a fresh secret.
func (s *Service) SetPendingTOTPSecret(userID int64, secret string) error {
	result, err := s.db.Exec(`UPDATE users SET totp_secret = $1 WHERE id = $2 AND totp_enabled = 0`, secret, userID)
	if err != nil {
		return fmt.Errorf("set pending totp secret: %w", err)
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return errors.New("authenticator already enabled")
	}
	return err
}

func (s *Service) EnableTOTP(userID int64) error {
	if _, err := s.db.Exec(`UPDATE users SET totp_enabled = 1, security_version=security_version+1 WHERE id = $1`, userID); err != nil {
		return fmt.Errorf("enable totp: %w", err)
	}
	return nil
}

func (s *Service) DisableTOTP(userID int64) error {
	if _, err := s.db.Exec(`UPDATE users SET totp_secret = NULL, totp_enabled = 0, security_version=security_version+1,
		verification_channel = CASE WHEN two_factor_enabled = 0 OR email_verified_at IS NULL THEN 'email' ELSE verification_channel END
		WHERE id = $1`, userID); err != nil {
		return fmt.Errorf("disable totp: %w", err)
	}
	return nil
}

var ErrPrimaryTwoFactorRequired = errors.New("Сначала включите код на почту или приложение-аутентификатор")

func (s *Service) SetVerificationChannel(userID int64, channel string) error {
	if channel != "email" && channel != "chat" {
		return fmt.Errorf("invalid verification channel: %q", channel)
	}
	result, err := s.db.Exec(`UPDATE users SET verification_channel = $1, security_version=security_version+1 WHERE id = $2
		AND ($1 = 'email' OR totp_enabled = 1 OR (two_factor_enabled = 1 AND email_verified_at IS NOT NULL))`, channel, userID)
	if err != nil {
		return fmt.Errorf("set verification channel: %w", err)
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrPrimaryTwoFactorRequired
	}
	return err
}

const verificationCodeTTL = 15 * time.Minute

var ErrVerificationRateLimited = errors.New("Слишком много запросов кода. Повторите позже.")

// verificationCode generates a 6-digit numeric code -- short enough to type
// from a phone screen showing a linked email, long enough (1 in a million)
// that the expiry + used_at + rate limiting around it matters more than the
// length for brute-force resistance.
func verificationCode() (string, error) {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate verification code: %w", err)
	}
	n := (uint32(buf[0])<<24 | uint32(buf[1])<<16 | uint32(buf[2])<<8 | uint32(buf[3])) % 1000000
	return fmt.Sprintf("%06d", n), nil
}

// CreateVerificationCode mints a fresh code for userID/purpose, invalidating
// any earlier unused codes for that same purpose first (only the most
// recent one a user requested should ever be accepted). target is the
// pending email address for purpose "link_email"; pass "" for other
// purposes (see verification_codes' schema comment).
func (s *Service) CreateVerificationCode(userID int64, purpose, target string) (string, error) {
	code, err := verificationCode()
	if err != nil {
		return "", err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	now := time.Now()
	if !strings.HasPrefix(purpose, "2fa_login_") {
		var issued int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM verification_codes
			WHERE user_id=$1 AND purpose=$2 AND created_at>$3`,
			userID, purpose, now.Add(-verificationCodeTTL).Unix()).Scan(&issued); err != nil {
			return "", err
		}
		if issued >= 4 {
			return "", ErrVerificationRateLimited
		}
	}
	if _, err := tx.Exec(
		`UPDATE verification_codes SET used_at = $1 WHERE user_id = $2 AND purpose = $3 AND used_at IS NULL`,
		now.Unix(), userID, purpose,
	); err != nil {
		return "", fmt.Errorf("invalidate old codes: %w", err)
	}
	if _, err := tx.Exec(
		`INSERT INTO verification_codes (user_id, purpose, code, target, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		userID, purpose, code, target, now.Unix(), now.Add(verificationCodeTTL).Unix(),
	); err != nil {
		return "", fmt.Errorf("insert verification code: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return code, nil
}

// ConsumeVerificationCode checks code against the newest unused,
// unexpired code for userID/purpose and marks it used if it matches,
// returning its target (see CreateVerificationCode). ok is false (not an
// error) for any kind of mismatch -- wrong code, expired, already used, or
// none requested -- the caller can't distinguish these anyway without
// leaking information to an attacker guessing codes.
func (s *Service) ConsumeVerificationCode(userID int64, purpose, code string) (ok bool, target string, err error) {
	if len(code) != 6 {
		return false, "", nil
	}
	var value sql.NullString
	now := time.Now().Unix()
	err = s.db.QueryRow(`UPDATE verification_codes
		SET attempts=attempts+1, used_at=CASE WHEN code=$4 THEN $1 ELSE NULL END
		WHERE id=(SELECT id FROM verification_codes WHERE user_id=$2 AND purpose=$3 ORDER BY id DESC LIMIT 1)
		  AND used_at IS NULL AND expires_at>$1 AND attempts<5 RETURNING code=$4, target`,
		now, userID, purpose, code).Scan(&ok, &value)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("consume verification code: %w", err)
	}
	if !ok {
		return false, "", nil
	}
	return true, value.String, nil
}

func (s *Service) GetUserByUsername(username string) (*User, error) {
	row := s.db.QueryRow(`SELECT `+userColumns+` FROM users WHERE username = $1`, username)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup user by username: %w", err)
	}
	return u, nil
}

// SearchUsers finds users whose username or display name contains query
// (case-insensitive substring),
// excluding the searching user themselves. Used by the "add contact" search
// (O: search/add by name as well as username, not username-only exact match).
func (s *Service) SearchUsers(query string, excludeUserID int64, limit int) ([]*User, error) {
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
	like := "%" + esc + "%"
	rows, err := s.db.Query(
		`SELECT `+userColumns+` FROM users WHERE id != $1 AND (LOWER(username) LIKE LOWER($2) ESCAPE '\' OR LOWER(display_name) LIKE LOWER($3) ESCAPE '\') ORDER BY username ASC LIMIT $4`,
		excludeUserID, like, like, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	defer rows.Close()
	var users []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func (s *Service) GetUserByID(id int64) (*User, error) {
	row := s.db.QueryRow(`SELECT `+userColumns+` FROM users WHERE id = $1`, id)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup user by id: %w", err)
	}
	return u, nil
}

func (s *Service) ListUsers() ([]*User, error) {
	rows, err := s.db.Query(`SELECT ` + userColumns + ` FROM users ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()
	var users []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func isUniqueConstraintErr(err error) bool {
	// modernc.org/sqlite wraps the sqlite error message; a substring check
	// is the portable way to detect a UNIQUE constraint violation.
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		return pgError.Code == "23505"
	}
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
