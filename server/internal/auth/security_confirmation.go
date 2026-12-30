package auth

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var ErrSecurityConfirmation = errors.New("Подтвердите это действие заново")
var ErrSecurityRateLimited = errors.New("Слишком много попыток. Повторите через несколько минут")

const confirmationTTL = 10 * time.Minute

// ReserveSecurityAttempt limits password checks and code issuance across
// all sessions of the same account. An expired bucket is reset atomically.
func (s *Service) ReserveSecurityAttempt(userID int64) error {
	now := time.Now().Unix()
	var attempts int
	err := s.db.QueryRow(`
		INSERT INTO security_attempts (user_id, expires_at, attempts) VALUES ($1,$2,1)
		ON CONFLICT (user_id) DO UPDATE SET
		  attempts=CASE WHEN security_attempts.expires_at <= $3 THEN 1 ELSE security_attempts.attempts+1 END,
		  expires_at=CASE WHEN security_attempts.expires_at <= $3 THEN excluded.expires_at ELSE security_attempts.expires_at END
		WHERE security_attempts.expires_at <= $3 OR security_attempts.attempts < 8
		RETURNING attempts`, userID, now+int64(confirmationTTL/time.Second), now).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSecurityRateLimited
	}
	return err
}

func (s *Service) VerifySecurityPassword(userID int64, password string) (int64, error) {
	if len(password) == 0 || len(password) > 72 {
		return 0, ErrInvalidCredentials
	}
	var version int64
	var hash string
	if err := s.db.QueryRow(`SELECT password_hash, security_version FROM users WHERE id=$1`, userID).Scan(&hash, &version); err != nil {
		return 0, err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return 0, ErrInvalidCredentials
	}
	return version, nil
}

func (s *Service) BeginSecurityConfirmation(userID, version int64, session, action, method string) (token, code string, err error) {
	token, err = randomToken(32)
	if err != nil {
		return "", "", err
	}
	if method == "email" {
		code, err = verificationCode()
		if err != nil {
			return "", "", err
		}
	}
	digest := sha256.Sum256([]byte(token))
	codeHash := confirmationCodeHash(token, code)
	_, err = s.db.Exec(`
		INSERT INTO security_confirmations (user_id, session_id, token_hash, action, method, code_hash, security_version, expires_at, verified)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,CASE WHEN $5='password' THEN 1 ELSE 0 END)
		ON CONFLICT (user_id) DO UPDATE SET
		  session_id=excluded.session_id, token_hash=excluded.token_hash, action=excluded.action,
		  method=excluded.method, code_hash=excluded.code_hash, security_version=excluded.security_version,
		  expires_at=excluded.expires_at, verified=excluded.verified, attempts=0, prepared=0`,
		userID, session, digest[:], action, method, codeHash[:], version, time.Now().Add(confirmationTTL).Unix())
	return token, code, err
}

func confirmationCodeHash(token, code string) [32]byte {
	return sha256.Sum256([]byte(token + ":" + code))
}

func (s *Service) VerifySecurityCode(userID int64, session, token, code string) error {
	if len(token) != 64 || len(code) != 6 {
		return ErrSecurityConfirmation
	}
	digest := sha256.Sum256([]byte(token))
	codeHash := confirmationCodeHash(token, code)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var method string
	var secret sql.NullString
	var emailOK bool
	err = tx.QueryRow(`
		UPDATE security_confirmations SET attempts=attempts+1
		WHERE user_id=$1 AND session_id=$2 AND token_hash=$3 AND expires_at>$4 AND verified=0 AND attempts<5
		  AND security_version=(SELECT security_version FROM users WHERE id=$1)
		RETURNING method, (SELECT totp_secret FROM users WHERE id=$1 AND totp_enabled=1), code_hash=$5`,
		userID, session, digest[:], time.Now().Unix(), codeHash[:]).Scan(&method, &secret, &emailOK)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSecurityConfirmation
	}
	if err != nil {
		return err
	}
	valid := method == "email" && emailOK || method == "totp" && VerifyTOTP(secret.String, code)
	if valid {
		if _, err := tx.Exec(`UPDATE security_confirmations SET verified=1 WHERE user_id=$1 AND token_hash=$2`, userID, digest[:]); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if !valid {
		return ErrInvalidCredentials
	}
	return nil
}

// UseSecurityConfirmation checks the exact action and signed-in session
// before a security setting is readied or changed. A finished grant is deleted.
func (s *Service) UseSecurityConfirmation(userID int64, session, token, action string, prepared, consume bool) error {
	if len(token) != 64 {
		return ErrSecurityConfirmation
	}
	digest := sha256.Sum256([]byte(token))
	query := `SELECT user_id FROM security_confirmations`
	if consume {
		query = `DELETE FROM security_confirmations`
	}
	query += ` WHERE user_id=$1 AND session_id=$2 AND token_hash=$3 AND action=$4 AND expires_at>$5 AND verified=1
		AND (NOT $6 OR prepared=1) AND security_version=(SELECT security_version FROM users WHERE id=$1)`
	if consume {
		query += ` RETURNING user_id`
	}
	var id int64
	err := s.db.QueryRow(query, userID, session, digest[:], action, time.Now().Unix(), prepared).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSecurityConfirmation
	}
	return err
}

func (s *Service) PrepareSecurityConfirmation(userID int64, token string) error {
	digest := sha256.Sum256([]byte(token))
	res, err := s.db.Exec(`UPDATE security_confirmations SET prepared=1 WHERE user_id=$1 AND token_hash=$2`, userID, digest[:])
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err == nil && count != 1 {
		return ErrSecurityConfirmation
	}
	return err
}
