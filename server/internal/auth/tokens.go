package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type InviteToken struct {
	Token     string
	CreatedBy int64
	CreatedAt time.Time
	ExpiresAt *time.Time
	UsedAt    *time.Time
	UsedBy    *int64
	// MaxUses is how many times the link can be redeemed; 0 means
	// unlimited (same convention as ttl==0 meaning "never expires").
	MaxUses  int
	UseCount int
}

// CreateInviteToken generates a registration link token. ttl==0 means it
// never expires on its own; maxUses==0 means unlimited redemptions.
func (s *Service) CreateInviteToken(createdBy int64, ttl time.Duration, maxUses int) (string, error) {
	token, err := randomToken(24)
	if err != nil {
		return "", err
	}
	var expiresAt sql.NullInt64
	if ttl > 0 {
		expiresAt = sql.NullInt64{Int64: time.Now().Add(ttl).Unix(), Valid: true}
	}
	_, err = s.db.Exec(
		`INSERT INTO registration_tokens (token, created_by, created_at, expires_at, max_uses) VALUES ($1, $2, $3, $4, $5)`,
		token, createdBy, time.Now().Unix(), expiresAt, maxUses,
	)
	if err != nil {
		return "", fmt.Errorf("insert invite token: %w", err)
	}
	return token, nil
}

// RevokeInviteToken deletes the token regardless of use_count -- a partially
// redeemed multi-use link can still be revoked to stop further signups.
func (s *Service) RevokeInviteToken(token string) error {
	res, err := s.db.Exec(`DELETE FROM registration_tokens WHERE token = $1`, token)
	if err != nil {
		return fmt.Errorf("revoke invite token: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrInvalidToken
	}
	return nil
}

func (s *Service) ListInviteTokens() ([]*InviteToken, error) {
	rows, err := s.db.Query(`
		SELECT token, created_by, created_at, expires_at, used_at, used_by, max_uses, use_count
		FROM registration_tokens ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list invite tokens: %w", err)
	}
	defer rows.Close()
	var tokens []*InviteToken
	for rows.Next() {
		var t InviteToken
		var createdAt int64
		var expiresAt, usedAt sql.NullInt64
		var usedBy sql.NullInt64
		if err := rows.Scan(&t.Token, &t.CreatedBy, &createdAt, &expiresAt, &usedAt, &usedBy, &t.MaxUses, &t.UseCount); err != nil {
			return nil, fmt.Errorf("scan invite token: %w", err)
		}
		t.CreatedAt = time.Unix(createdAt, 0)
		if expiresAt.Valid {
			et := time.Unix(expiresAt.Int64, 0)
			t.ExpiresAt = &et
		}
		if usedAt.Valid {
			ut := time.Unix(usedAt.Int64, 0)
			t.UsedAt = &ut
		}
		if usedBy.Valid {
			t.UsedBy = &usedBy.Int64
		}
		tokens = append(tokens, &t)
	}
	return tokens, rows.Err()
}

// RegisterWithToken creates an account by redeeming a one-time invite token.
// The token check-and-consume happens inside a transaction so two concurrent
// requests can't both redeem the same token.
func (s *Service) RegisterWithToken(token, username, password, displayName string) (*User, error) {
	if err := validateNewAccount(username, password); err != nil {
		return nil, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	var expiresAt sql.NullInt64
	var maxUses, useCount int
	err = tx.QueryRow(
		`SELECT expires_at, max_uses, use_count FROM registration_tokens WHERE token = $1`, token,
	).Scan(&expiresAt, &maxUses, &useCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInvalidToken
	}
	if err != nil {
		return nil, fmt.Errorf("lookup invite token: %w", err)
	}
	if maxUses != 0 && useCount >= maxUses {
		return nil, ErrInvalidToken
	}
	if expiresAt.Valid && time.Now().After(time.Unix(expiresAt.Int64, 0)) {
		return nil, ErrInvalidToken
	}

	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	if displayName == "" {
		displayName = username
	}
	now := time.Now().Unix()
	var userID int64
	if err := tx.QueryRow(
		`INSERT INTO users (username, password_hash, display_name, is_admin, settings_json, created_at)
		 VALUES ($1, $2, $3, 0, '{}', $4) RETURNING id`,
		username, hash, displayName, now,
	).Scan(&userID); err != nil {
		if isUniqueConstraintErr(err) {
			return nil, ErrUsernameTaken
		}
		return nil, fmt.Errorf("insert user: %w", err)
	}

	// used_at/used_by record the first redemption for display purposes;
	// use_count is the real gate for multi-use tokens (COALESCE keeps
	// used_at/used_by pinned to whoever redeemed it first).
	if _, err := tx.Exec(
		`UPDATE registration_tokens
		 SET use_count = use_count + 1, used_at = COALESCE(used_at, $1), used_by = COALESCE(used_by, $2)
		 WHERE token = $3`,
		now, userID, token,
	); err != nil {
		return nil, fmt.Errorf("consume invite token: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	return &User{ID: userID, Username: username, DisplayName: displayName, CreatedAt: time.Unix(now, 0), SettingsJSON: "{}"}, nil
}
