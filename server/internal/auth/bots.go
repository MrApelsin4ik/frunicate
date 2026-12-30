// Bot accounts (H30, "Bots + Bot API"). A bot is a regular users row
// (is_bot=1, an empty/unusable password_hash so Authenticate can never
// succeed for it) that instead carries a bearer token in bot_token,
// checked by UserForBotToken. Otherwise a bot behaves like any other
// account: it can be added as a contact, messaged, and shows up in a
// direct_cloud chat like anyone else -- the Bot API in httpapi just lets
// it read/send on its own behalf via token instead of a session cookie.
package auth

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// CreateBot creates a bot account and returns it plus its bearer token --
// the only time that token is ever handed back; the admin (the only
// caller, see admin.handleCreateBot) must record it, since there is no
// way to retrieve it again short of RegenerateBotToken.
func (s *Service) CreateBot(username, displayName string) (*User, string, error) {
	if !usernameRe.MatchString(username) {
		return nil, "", ErrInvalidUsername
	}
	if displayName == "" {
		displayName = username
	}
	token, err := randomToken(32)
	if err != nil {
		return nil, "", err
	}
	now := time.Now().Unix()
	var id int64
	if err := s.db.QueryRow(
		`INSERT INTO users (username, password_hash, display_name, is_admin, settings_json, is_bot, bot_token, created_at)
		 VALUES ($1, '', $2, 0, '{}', 1, $3, $4) RETURNING id`,
		username, displayName, token, now,
	).Scan(&id); err != nil {
		if isUniqueConstraintErr(err) {
			return nil, "", ErrUsernameTaken
		}
		return nil, "", fmt.Errorf("insert bot: %w", err)
	}
	return &User{
		ID: id, Username: username, DisplayName: displayName, SettingsJSON: "{}",
		CreatedAt: time.Unix(now, 0), IsBot: true,
	}, token, nil
}

func (s *Service) ListBots() ([]*User, error) {
	rows, err := s.db.Query(`SELECT ` + userColumns + ` FROM users WHERE is_bot = 1 ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("list bots: %w", err)
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan bot: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Service) DeleteBot(userID int64) error {
	if _, err := s.db.Exec(`DELETE FROM users WHERE id = $1 AND is_bot = 1`, userID); err != nil {
		return fmt.Errorf("delete bot: %w", err)
	}
	return nil
}

// RegenerateBotToken invalidates a bot's current token and returns a new
// one -- for when a token leaks or the admin just wants to rotate it.
func (s *Service) RegenerateBotToken(userID int64) (string, error) {
	token, err := randomToken(32)
	if err != nil {
		return "", err
	}
	res, err := s.db.Exec(`UPDATE users SET bot_token = $1 WHERE id = $2 AND is_bot = 1`, token, userID)
	if err != nil {
		return "", fmt.Errorf("regenerate bot token: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", fmt.Errorf("regenerate bot token: %w", err)
	}
	if n == 0 {
		return "", fmt.Errorf("bot not found")
	}
	return token, nil
}

// UserForBotToken resolves a Bot API bearer token to its account, or nil
// if the token is unknown -- the only place bot_token is ever read.
func (s *Service) UserForBotToken(token string) (*User, error) {
	if token == "" {
		return nil, nil
	}
	row := s.db.QueryRow(`SELECT `+userColumns+` FROM users WHERE bot_token = $1 AND is_bot = 1`, token)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup bot token: %w", err)
	}
	return u, nil
}
