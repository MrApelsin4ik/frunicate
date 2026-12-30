// Passkey (WebAuthn, H20) storage. The actual ceremony logic (challenge
// generation/verification) lives in the go-webauthn library and is driven
// from httpapi/webauthn_handlers.go -- this file is just the persistence
// side: credentials owned by an account, and the short-lived session state
// a ceremony needs between its Begin and Finish calls.
package auth

import (
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

// WebAuthnUser adapts *User to the webauthn.User interface go-webauthn's
// ceremony functions expect. WebAuthnID is the account's numeric id as an
// 8-byte big-endian handle -- opaque to the client, stable across renames.
type WebAuthnUser struct {
	AccountUser *User
	Credentials []webauthn.Credential
}

func (u *WebAuthnUser) WebAuthnID() []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(u.AccountUser.ID))
	return b
}

func (u *WebAuthnUser) WebAuthnName() string                       { return u.AccountUser.Username }
func (u *WebAuthnUser) WebAuthnDisplayName() string                { return u.AccountUser.DisplayName }
func (u *WebAuthnUser) WebAuthnCredentials() []webauthn.Credential { return u.Credentials }

// WebAuthnCredentialInfo is what the client sees when listing an account's
// registered passkeys -- never the raw credential record.
type WebAuthnCredentialInfo struct {
	ID         int64
	Name       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

func credentialIDKey(rawID []byte) string {
	return base64.RawURLEncoding.EncodeToString(rawID)
}

// WebAuthnUserFor loads userID's registered credentials and wraps them for
// use in a ceremony (registration exclusion list, login allow-list, etc).
func (s *Service) WebAuthnUserFor(userID int64) (*WebAuthnUser, error) {
	u, err := s.GetUserByID(userID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, nil
	}
	creds, err := s.webAuthnCredentialsRaw(userID)
	if err != nil {
		return nil, err
	}
	return &WebAuthnUser{AccountUser: u, Credentials: creds}, nil
}

func (s *Service) webAuthnCredentialsRaw(userID int64) ([]webauthn.Credential, error) {
	rows, err := s.db.Query(`SELECT data_json FROM webauthn_credentials WHERE user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("list webauthn credentials: %w", err)
	}
	defer rows.Close()
	var creds []webauthn.Credential
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan webauthn credential: %w", err)
		}
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, fmt.Errorf("decode webauthn credential: %w", err)
		}
		creds = append(creds, c)
	}
	return creds, rows.Err()
}

// SaveWebAuthnCredential persists a newly-registered passkey.
func (s *Service) SaveWebAuthnCredential(userID int64, name string, cred *webauthn.Credential) error {
	raw, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("encode webauthn credential: %w", err)
	}
	_, err = s.db.Exec(
		`INSERT INTO webauthn_credentials (user_id, credential_id, name, data_json, created_at) VALUES ($1, $2, $3, $4, $5)`,
		userID, credentialIDKey(cred.ID), name, string(raw), time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("save webauthn credential: %w", err)
	}
	return nil
}

// UpdateWebAuthnCredential re-persists a credential after a successful
// login -- the library bumps the authenticator's clone-detection sign
// counter on every use, so the stored record has to move forward with it.
func (s *Service) UpdateWebAuthnCredential(cred *webauthn.Credential) error {
	raw, err := json.Marshal(cred)
	if err != nil {
		return fmt.Errorf("encode webauthn credential: %w", err)
	}
	_, err = s.db.Exec(
		`UPDATE webauthn_credentials SET data_json = $1, last_used_at = $2 WHERE credential_id = $3`,
		string(raw), time.Now().Unix(), credentialIDKey(cred.ID),
	)
	if err != nil {
		return fmt.Errorf("update webauthn credential: %w", err)
	}
	return nil
}

func (s *Service) ListWebAuthnCredentials(userID int64) ([]WebAuthnCredentialInfo, error) {
	rows, err := s.db.Query(
		`SELECT id, name, created_at, last_used_at FROM webauthn_credentials WHERE user_id = $1 ORDER BY created_at`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list webauthn credential info: %w", err)
	}
	defer rows.Close()
	var out []WebAuthnCredentialInfo
	for rows.Next() {
		var info WebAuthnCredentialInfo
		var createdAt int64
		var lastUsedAt sql.NullInt64
		if err := rows.Scan(&info.ID, &info.Name, &createdAt, &lastUsedAt); err != nil {
			return nil, fmt.Errorf("scan webauthn credential info: %w", err)
		}
		info.CreatedAt = time.Unix(createdAt, 0)
		if lastUsedAt.Valid {
			t := time.Unix(lastUsedAt.Int64, 0)
			info.LastUsedAt = &t
		}
		out = append(out, info)
	}
	return out, rows.Err()
}

func (s *Service) DeleteWebAuthnCredential(userID, credentialRowID int64) error {
	_, err := s.db.Exec(`DELETE FROM webauthn_credentials WHERE id = $1 AND user_id = $2`, credentialRowID, userID)
	if err != nil {
		return fmt.Errorf("delete webauthn credential: %w", err)
	}
	return nil
}

// FindWebAuthnCredentialOwner resolves the account a raw credential ID
// (as sent back by the browser) belongs to -- the entry point for a
// discoverable (passwordless) login, where no username is known yet.
func (s *Service) FindWebAuthnCredentialOwner(rawID []byte) (*WebAuthnUser, error) {
	var userID int64
	err := s.db.QueryRow(`SELECT user_id FROM webauthn_credentials WHERE credential_id = $1`, credentialIDKey(rawID)).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find webauthn credential owner: %w", err)
	}
	return s.WebAuthnUserFor(userID)
}

// webauthnSessionTTL bounds how long a Begin call's challenge stays valid
// -- generous enough for a user to pick an authenticator and complete a
// biometric/PIN prompt, short enough that a stale token isn't a lingering
// replay surface.
const webauthnSessionTTL = 5 * time.Minute

// SaveWebAuthnSession stores a ceremony's session data under a fresh
// random token and returns it -- the client round-trips the token (not
// the session data itself) between the Begin and Finish calls.
func (s *Service) SaveWebAuthnSession(userID *int64, purpose string, data *webauthn.SessionData) (string, error) {
	token, err := randomToken(32)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return "", fmt.Errorf("encode webauthn session: %w", err)
	}
	if _, err := s.db.Exec(
		`DELETE FROM webauthn_sessions WHERE created_at < $1`, time.Now().Add(-webauthnSessionTTL).Unix(),
	); err != nil {
		return "", fmt.Errorf("prune webauthn sessions: %w", err)
	}
	if _, err := s.db.Exec(
		`INSERT INTO webauthn_sessions (token, user_id, purpose, data_json, created_at) VALUES ($1, $2, $3, $4, $5)`,
		token, userID, purpose, string(raw), time.Now().Unix(),
	); err != nil {
		return "", fmt.Errorf("save webauthn session: %w", err)
	}
	return token, nil
}

// ConsumeWebAuthnSession retrieves and deletes a ceremony's session data
// -- one-shot, like a verification code, since a challenge is only ever
// meant to be answered once.
func (s *Service) ConsumeWebAuthnSession(token, purpose string) (*webauthn.SessionData, *int64, error) {
	var raw string
	var userID sql.NullInt64
	var createdAt int64
	var gotPurpose string
	err := s.db.QueryRow(
		`SELECT data_json, user_id, purpose, created_at FROM webauthn_sessions WHERE token = $1`, token,
	).Scan(&raw, &userID, &gotPurpose, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("consume webauthn session: %w", err)
	}
	if _, err := s.db.Exec(`DELETE FROM webauthn_sessions WHERE token = $1`, token); err != nil {
		return nil, nil, fmt.Errorf("delete webauthn session: %w", err)
	}
	if gotPurpose != purpose || time.Since(time.Unix(createdAt, 0)) > webauthnSessionTTL {
		return nil, nil, nil
	}
	var data webauthn.SessionData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, nil, fmt.Errorf("decode webauthn session: %w", err)
	}
	var uid *int64
	if userID.Valid {
		uid = &userID.Int64
	}
	return &data, uid, nil
}
