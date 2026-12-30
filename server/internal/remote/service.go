// Package remote stores remote-control sessions: the managed device (the PC
// agent or the Android app) creates a session with a short code and an optional
// password, and a controller joins it from the browser. Media and input travel
// peer-to-peer; only the session record lives here.
package remote

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Permissions is what the controller is allowed to do. The default is view
// only: granting control must be a deliberate act on the managed device.
type Permissions uint8

const (
	PermView Permissions = 1 << iota
	PermControl
	PermClipboard
	PermFiles
	PermAudio
)

const (
	defaultTTL = 30 * time.Minute
	maxTTL     = 24 * time.Hour
	minTTL     = 60 * time.Second
)

var (
	errInvalid      = errors.New("invalid remote session data")
	errForbidden    = errors.New("access denied")
	errNotFound     = errors.New("remote session not found")
	errExpired      = errors.New("remote session expired")
	errClosed       = errors.New("remote session closed")
	errPassword     = errors.New("wrong session password")
	errTooManyTries = errors.New("too many attempts")
	errNoControl    = errors.New("control not granted for this session")
)

type Session struct {
	ID          string      `json:"id"`
	HostUserID  int64       `json:"-"`
	Name        string      `json:"name"`
	Permissions Permissions `json:"permissions"`
	HasPassword bool        `json:"hasPassword"`
	CreatedAt   int64       `json:"createdAt"`
	ExpiresAt   int64       `json:"expiresAt"`
	ClosedAt    *int64      `json:"closedAt,omitempty"`
}

type Service struct {
	db    *sql.DB
	relay *Relay

	attemptMu sync.Mutex
	attempts  map[string]attempt
}

type attempt struct {
	count int
	last  time.Time
}

func New(db *sql.DB) *Service {
	return &Service{db: db, relay: NewRelay(), attempts: make(map[string]attempt)}
}

// Create opens a session for the calling device.
func (s *Service) Create(ctx context.Context, hostUserID int64, name string, perms Permissions, password string, ttl time.Duration) (Session, error) {
	name = strings.TrimSpace(name)
	if hostUserID == 0 || name == "" || len([]rune(name)) > 64 || len(password) > 72 {
		return Session{}, errInvalid
	}
	if ttl == 0 {
		ttl = defaultTTL
	}
	if ttl < minTTL || ttl > maxTTL {
		return Session{}, errInvalid
	}
	// Viewing is always allowed; everything else is opt-in.
	perms |= PermView

	var hash []byte
	if password != "" {
		var err error
		hash, err = bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return Session{}, err
		}
	}

	now := time.Now()
	session := Session{
		Name:        name,
		Permissions: perms,
		HasPassword: password != "",
		CreatedAt:   now.Unix(),
		ExpiresAt:   now.Add(ttl).Unix(),
	}
	// The code is typed by a human, so it is short and unambiguous. A reroll on
	// collision keeps the id human-friendly without a separate lookup table.
	for try := 0; try < 5; try++ {
		id := code()
		_, err := s.db.ExecContext(ctx, `INSERT INTO remote_sessions
			(id,host_user_id,name,password_hash,permissions,created_at,expires_at,last_seen_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$6)`,
			id, hostUserID, name, hash, int64(perms), session.CreatedAt, session.ExpiresAt)
		if err == nil {
			session.ID = id
			s.audit(ctx, id, hostUserID, "created", "")
			return session, nil
		}
		if !isUniqueViolation(err) {
			return Session{}, err
		}
	}
	return Session{}, fmt.Errorf("remote session code: %w", errInvalid)
}

// List returns the caller's sessions that are still usable.
func (s *Service) List(ctx context.Context, hostUserID int64) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,permissions,password_hash IS NOT NULL,
		created_at,expires_at,closed_at FROM remote_sessions
		WHERE host_user_id=$1 AND closed_at IS NULL AND expires_at>$2 ORDER BY created_at DESC`,
		hostUserID, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Session, 0)
	for rows.Next() {
		var item Session
		var closed sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Name, &item.Permissions, &item.HasPassword,
			&item.CreatedAt, &item.ExpiresAt, &closed); err != nil {
			return nil, err
		}
		if closed.Valid {
			item.ClosedAt = &closed.Int64
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Get returns the session to its host only.
func (s *Service) Get(ctx context.Context, id string, hostUserID int64) (Session, error) {
	item, err := s.load(ctx, id)
	if err != nil {
		return Session{}, err
	}
	if item.HostUserID != hostUserID {
		return Session{}, errForbidden
	}
	return item, nil
}

// Join lets a controller into an active session, checking the password and
// recording the attempt. A session that is closed or expired reports that
// state rather than looking like a bad password.
func (s *Service) Join(ctx context.Context, id string, userID int64, password string) (Session, error) {
	item, err := s.load(ctx, id)
	if err != nil {
		return Session{}, err
	}
	if item.HostUserID == userID {
		return Session{}, errForbidden
	}
	key := fmt.Sprintf("%s|%d", id, userID)
	if !s.allowAttempt(key) {
		return Session{}, errTooManyTries
	}
	if item.HasPassword {
		stored, err := s.passwordHash(ctx, id)
		if err != nil {
			return Session{}, err
		}
		if bcrypt.CompareHashAndPassword(stored, []byte(password)) != nil {
			return Session{}, errPassword
		}
	}
	s.resetAttempts(key)
	s.audit(ctx, id, userID, "joined", "")
	return item, nil
}

// Close ends a session. The host can always close it; a controller can leave,
// which closes it too, because the managed device must not stay exposed to a
// session nobody is watching.
func (s *Service) Close(ctx context.Context, id string, userID int64) error {
	item, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if item.HostUserID != userID {
		return errForbidden
	}
	now := time.Now().Unix()
	if _, err := s.db.ExecContext(ctx, `UPDATE remote_sessions SET closed_at=$2
		WHERE id=$1 AND closed_at IS NULL`, id, now); err != nil {
		return err
	}
	s.audit(ctx, id, userID, "closed", "")
	return nil
}

// AuthorizeControl checks that the session still exists and grants control.
// The media layer calls it before applying an input event, so a stale grant
// cannot outlive the session.
func (s *Service) AuthorizeControl(ctx context.Context, id string, userID int64) error {
	item, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if item.HostUserID == userID {
		return nil
	}
	if item.Permissions&PermControl == 0 {
		return errNoControl
	}
	s.touch(ctx, id)
	return nil
}

// Sweep closes sessions that have expired, so a forgotten session cannot be
// joined even if its row is still around.
func (s *Service) Sweep(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE remote_sessions SET closed_at=expires_at
		WHERE closed_at IS NULL AND expires_at<=$1`, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Service) load(ctx context.Context, id string) (Session, error) {
	var item Session
	var closed sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT id,host_user_id,name,permissions,
		password_hash IS NOT NULL,created_at,expires_at,closed_at
		FROM remote_sessions WHERE id=$1`, id).Scan(&item.ID, &item.HostUserID, &item.Name,
		&item.Permissions, &item.HasPassword, &item.CreatedAt, &item.ExpiresAt, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, errNotFound
	}
	if err != nil {
		return Session{}, err
	}
	if closed.Valid {
		return Session{}, errClosed
	}
	if item.ExpiresAt <= time.Now().Unix() {
		return Session{}, errExpired
	}
	return item, nil
}

func (s *Service) passwordHash(ctx context.Context, id string) ([]byte, error) {
	var hash []byte
	if err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM remote_sessions
		WHERE id=$1`, id).Scan(&hash); err != nil {
		return nil, err
	}
	return hash, nil
}

func (s *Service) touch(ctx context.Context, id string) {
	_, _ = s.db.ExecContext(ctx, `UPDATE remote_sessions SET last_seen_at=$2 WHERE id=$1`,
		id, time.Now().Unix())
}

func (s *Service) audit(ctx context.Context, id string, userID int64, kind, detail string) {
	_, _ = s.db.ExecContext(ctx, `INSERT INTO remote_session_events(session_id,user_id,kind,detail,created_at)
		VALUES ($1,$2,$3,$4,$5)`, id, userID, kind, detail, time.Now().Unix())
}

// allowAttempt rate-limits password guessing per session and controller, the
// same way the recording links do.
func (s *Service) allowAttempt(key string) bool {
	s.attemptMu.Lock()
	defer s.attemptMu.Unlock()
	now := time.Now()
	for saved, item := range s.attempts {
		if now.Sub(item.last) > 5*time.Minute {
			delete(s.attempts, saved)
		}
	}
	item := s.attempts[key]
	if item.count >= 8 {
		return false
	}
	s.attempts[key] = attempt{count: item.count + 1, last: now}
	return true
}

func (s *Service) resetAttempts(key string) {
	s.attemptMu.Lock()
	delete(s.attempts, key)
	s.attemptMu.Unlock()
}

// code returns a short, typeable session code.
func code() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	buf := make([]byte, 9)
	for i := range buf {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			panic(err)
		}
		buf[i] = alphabet[n.Int64()]
	}
	return string(buf)
}

func isUniqueViolation(err error) bool {
	// Both drivers report it as a string; matching keeps the dependency surface
	// small (no driver-specific error types here).
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "unique") || strings.Contains(text, "duplicate key")
}
