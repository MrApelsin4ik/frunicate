// Package androidpush sends privacy-preserving, session-scoped FCM alerts.
package androidpush

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const scope = "https://www.googleapis.com/auth/firebase.messaging"

type Event struct {
	Username string
	Kind     string
	ChatID   int64
	CallID   string
	Expires  time.Time
}

type Service struct {
	db       *sql.DB
	client   *http.Client
	endpoint string
	queue    chan Event
}

var projectID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
var deviceToken = regexp.MustCompile(`^[A-Za-z0-9_:-]+$`)

func Open(db *sql.DB, credentialPath string) (*Service, error) {
	if credentialPath == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(credentialPath)
	if err != nil {
		return nil, fmt.Errorf("read FCM credentials: %w", err)
	}
	var metadata struct {
		Type    string `json:"type"`
		Project string `json:"project_id"`
	}
	if err := json.Unmarshal(raw, &metadata); err != nil || metadata.Type != "service_account" || !projectID.MatchString(metadata.Project) {
		return nil, errors.New("invalid FCM service account credentials")
	}
	config, err := google.JWTConfigFromJSON(raw, scope)
	if err != nil {
		return nil, fmt.Errorf("configure FCM credentials: %w", err)
	}
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: 10 * time.Second})
	client := config.Client(ctx)
	client.Timeout = 10 * time.Second
	s := &Service{db: db, client: client, endpoint: "https://fcm.googleapis.com/v1/projects/" + metadata.Project + "/messages:send",
		queue: make(chan Event, 256)}
	for range 2 {
		go s.worker()
	}
	return s, nil
}

var ErrToken = errors.New("invalid Android push token")

func (s *Service) Register(ctx context.Context, session, token string) error {
	if len(token) < 20 || len(token) > 4096 || !deviceToken.MatchString(token) {
		return ErrToken
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM android_push_tokens WHERE session_id=$1 OR token=$2`, session, token); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO android_push_tokens(session_id,token) VALUES ($1,$2)`, session, token); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) Remove(ctx context.Context, session string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM android_push_tokens WHERE session_id=$1`, session)
	return err
}

func (s *Service) Notify(event Event) {
	select {
	case s.queue <- event:
	default:
	}
}

func (s *Service) worker() {
	for event := range s.queue {
		if !event.Expires.After(time.Now()) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		tokens, err := s.targets(ctx, event)
		cancel()
		if err != nil {
			slog.Warn("could not select Android notification recipients")
			continue
		}
		for _, token := range tokens {
			ttl := time.Until(event.Expires)
			if ttl < time.Second {
				break
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err = s.send(ctx, token, event, ttl)
			cancel()
			if err != nil {
				slog.Warn("could not deliver Android notification", "error", err)
			}
		}
	}
}

func (s *Service) targets(ctx context.Context, event Event) ([]string, error) {
	now := time.Now()
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.token FROM android_push_tokens p
		JOIN sessions session ON session.id=p.session_id AND session.expires_at>$1
		JOIN users u ON u.id=session.user_id AND u.username=$2
		JOIN chat_members member ON member.chat_id=$3 AND member.user_id=u.id
		WHERE (member.muted_until IS NULL OR (member.muted_until>=0 AND member.muted_until<=$5))
		  AND ($4='message' OR ($4='call' AND EXISTS (
		     SELECT 1 FROM direct_calls WHERE id=$6 AND callee_id=u.id AND state='ringing' AND expires_at>$1
		  ))) LIMIT 24`, now.Unix(), event.Username, event.ChatID, event.Kind, now.UnixMilli(), event.CallID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tokens []string
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err != nil {
			return nil, err
		}
		tokens = append(tokens, token)
	}
	return tokens, rows.Err()
}

func (s *Service) send(ctx context.Context, token string, event Event, ttl time.Duration) error {
	data := map[string]string{"kind": event.Kind, "chat": strconv.FormatInt(event.ChatID, 10)}
	if event.Kind == "call" {
		data["call"] = event.CallID
	}
	payload, err := json.Marshal(map[string]any{"message": map[string]any{
		"token": token, "data": data,
		"android": map[string]string{"priority": "high", "ttl": strconv.FormatInt(int64(ttl/time.Second), 10) + "s"},
	}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := s.client.Do(req)
	if err != nil {
		return errors.New("FCM connection failed")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		var body struct {
			Error struct {
				Details []struct {
					Code string `json:"errorCode"`
				} `json:"details"`
			} `json:"error"`
		}
		limited := http.MaxBytesReader(nil, response.Body, 8192)
		if json.NewDecoder(limited).Decode(&body) == nil {
			for _, detail := range body.Error.Details {
				if detail.Code == "UNREGISTERED" {
					_, err := s.db.ExecContext(ctx, `DELETE FROM android_push_tokens WHERE token=$1`, token)
					return err
				}
			}
		}
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("FCM HTTP %d", response.StatusCode)
	}
	return nil
}
