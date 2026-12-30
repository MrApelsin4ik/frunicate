package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

const passwordResetPurpose = "reset_password"

func resetDigest(code string) string {
	hash := sha256.Sum256([]byte(code))
	return hex.EncodeToString(hash[:])
}

func (s *Service) CreatePasswordReset(userID int64) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// Lock the account before checking the cooldown so concurrent requests
	// cannot send different reset codes for the same account.
	if _, err := tx.Exec(`UPDATE users SET id=id WHERE id=$1`, userID); err != nil {
		return "", err
	}
	now := time.Now()
	var recent bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM verification_codes
		WHERE user_id=$1 AND purpose=$2 AND created_at>$3)`, userID, passwordResetPurpose, now.Add(-time.Minute).Unix()).Scan(&recent); err != nil || recent {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE verification_codes SET used_at=$1 WHERE user_id=$2 AND purpose=$3 AND used_at IS NULL`,
		now.Unix(), userID, passwordResetPurpose); err != nil {
		return "", err
	}
	code := rand.Text()
	if _, err := tx.Exec(`INSERT INTO verification_codes(user_id,purpose,code,created_at,expires_at)
		VALUES($1,$2,$3,$4,$5)`, userID, passwordResetPurpose, resetDigest(code), now.Unix(), now.Add(verificationCodeTTL).Unix()); err != nil {
		return "", err
	}
	return code, tx.Commit()
}

func (s *Service) ResetPassword(userID int64, code, password string) (bool, error) {
	// rand.Text emits at least 128 bits as Base32 without padding.
	if len(code) < 26 || len(code) > 100 {
		return false, nil
	}
	if len(password) < 8 {
		return false, ErrWeakPassword
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if _, err := tx.Exec(`UPDATE users SET id=id WHERE id=$1`, userID); err != nil {
		return false, err
	}
	var id int64
	err = tx.QueryRow(`UPDATE verification_codes SET used_at=$1 WHERE user_id=$2 AND purpose=$3 AND code=$4
		AND used_at IS NULL AND expires_at>$5 RETURNING id`, now, userID, passwordResetPurpose, resetDigest(code), now).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(`UPDATE users SET password_hash=$1, security_version=security_version+1 WHERE id=$2`, hash, userID); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id=$1`, userID); err != nil {
		return false, err
	}
	if _, err := tx.Exec(`DELETE FROM login_challenges WHERE user_id=$1`, userID); err != nil {
		return false, err
	}
	err = tx.Commit()
	return err == nil, err
}
