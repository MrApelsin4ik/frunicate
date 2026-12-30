package auth

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

const loginChallengeAttempts = 5
const loginChallengeTTL = 5 * time.Minute

var ErrLoginChallengeRateLimited = errors.New("too many login confirmation attempts")

func (s *Service) BeginTwoFactorLogin(userID int64, totp bool) (string, error) {
	token, err := randomToken(32)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(token))
	now := time.Now()
	var account int64
	err = s.db.QueryRow(`
		INSERT INTO login_challenges (user_id, token_hash, totp, expires_at, attempts)
		VALUES ($1, $2, CASE WHEN $3 THEN 1 ELSE 0 END, $4, $5)
		ON CONFLICT (user_id) DO UPDATE SET token_hash = excluded.token_hash, totp = excluded.totp,
			delivery_claimed = 0,
			expires_at = CASE WHEN login_challenges.expires_at <= $6 THEN excluded.expires_at ELSE login_challenges.expires_at END,
			attempts = CASE WHEN login_challenges.expires_at <= $7 THEN excluded.attempts ELSE login_challenges.attempts END
		WHERE login_challenges.expires_at <= $8 OR login_challenges.attempts > 0
		RETURNING user_id`, userID, hash[:], totp, now.Add(loginChallengeTTL).Unix(), loginChallengeAttempts,
		now.Unix(), now.Unix(), now.Unix()).Scan(&account)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrLoginChallengeRateLimited
	}
	return token, err
}

func (s *Service) PendingTwoFactorLogin(token string) (int64, error) {
	hash := sha256.Sum256([]byte(token))
	var userID int64
	err := s.db.QueryRow(`SELECT user_id FROM login_challenges
		WHERE token_hash = $1 AND expires_at > $2 AND attempts > 0`, hash[:], time.Now().Unix()).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return userID, err
}

// A challenge can claim each delivery method once without resetting its attempt budget.
func (s *Service) ClaimTwoFactorDelivery(token string, mask int64) (userID int64, claimed bool, err error) {
	hash := sha256.Sum256([]byte(token))
	now := time.Now().Unix()
	err = s.db.QueryRow(`
		UPDATE login_challenges SET delivery_claimed = delivery_claimed | $3
		WHERE token_hash = $1 AND expires_at > $2 AND attempts > 0 AND (delivery_claimed & $3) = 0
		RETURNING user_id`, hash[:], now, mask).Scan(&userID)
	if !errors.Is(err, sql.ErrNoRows) {
		return userID, err == nil, err
	}
	err = s.db.QueryRow(`
		SELECT user_id FROM login_challenges
		WHERE token_hash = $1 AND expires_at > $2 AND attempts > 0 AND (delivery_claimed & $3) <> 0`,
		hash[:], now, mask).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return userID, false, err
}

func (s *Service) ReleaseTwoFactorDelivery(token string, mask int64) {
	hash := sha256.Sum256([]byte(token))
	_, _ = s.db.Exec(`UPDATE login_challenges SET delivery_claimed = delivery_claimed - (delivery_claimed & $2) WHERE token_hash = $1`, hash[:], mask)
}

func (s *Service) CreateLoginCode(userID int64, purpose, token string) (string, error) {
	hash := sha256.Sum256([]byte(token))
	return s.CreateVerificationCode(userID, purpose, hex.EncodeToString(hash[:]))
}

func (s *Service) ConsumeLoginCode(userID int64, purpose, token, code string) (bool, error) {
	hash := sha256.Sum256([]byte(token))
	now := time.Now().Unix()
	var id int64
	err := s.db.QueryRow(`
		UPDATE verification_codes SET used_at = $1 WHERE id = (
			SELECT id FROM verification_codes
			WHERE user_id = $2 AND purpose = $3 AND target = $4 AND code = $5
			AND used_at IS NULL AND expires_at > $1 ORDER BY id DESC LIMIT 1
		) AND used_at IS NULL RETURNING id`,
		now, userID, purpose, hex.EncodeToString(hash[:]), code).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Service) AttemptTwoFactorLogin(token string) (int64, bool, error) {
	if len(token) != 64 {
		return 0, false, nil
	}
	hash := sha256.Sum256([]byte(token))
	var userID int64
	var totp bool
	err := s.db.QueryRow(`
		UPDATE login_challenges SET attempts = attempts - 1
		WHERE token_hash = $1 AND expires_at > $2 AND attempts > 0
		RETURNING user_id, totp`, hash[:], time.Now().Unix()).Scan(&userID, &totp)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return userID, totp, err
}

func (s *Service) FinishTwoFactorLogin(userID int64, token string) (bool, error) {
	hash := sha256.Sum256([]byte(token))
	result, err := s.db.Exec(`DELETE FROM login_challenges WHERE user_id = $1 AND token_hash = $2 AND expires_at > $3`,
		userID, hash[:], time.Now().Unix())
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}
