package conference

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"p2pcalls/server/internal/storagequota"
)

type Service struct {
	db        *sql.DB
	dir       string
	attemptMu sync.Mutex
	attempts  map[string]unlockAttempts
	uploads   chan struct{}
	// mixSem serialises ffmpeg runs so several exports cannot starve the box.
	mixSem chan struct{}
	quota  *storagequota.Quota
}

type unlockAttempts struct {
	limiter *rate.Limiter
	last    time.Time
}

func New(db *sql.DB, dir string) (*Service, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &Service{db: db, dir: dir, attempts: make(map[string]unlockAttempts), uploads: make(chan struct{}, 12),
		mixSem: make(chan struct{}, 1)}, nil
}

func token() string {
	return rand.Text()
}

var errForbidden = errors.New("access denied")
var errInvalid = errors.New("invalid conference data")
var errConflict = errors.New("conference recording in progress")
var errTooManyAttempts = errors.New("too many attempts")
var errRecordingLimit = errors.New("recording storage limit")

func (s *Service) allowUnlock(key string) bool {
	s.attemptMu.Lock()
	defer s.attemptMu.Unlock()
	now := time.Now()
	for savedKey, attempt := range s.attempts {
		if now.Sub(attempt.last) > 2*time.Minute {
			delete(s.attempts, savedKey)
		}
	}
	attempt := s.attempts[key]
	if attempt.limiter == nil {
		attempt.limiter = rate.NewLimiter(rate.Every(10*time.Second), 5)
	}
	attempt.last = now
	s.attempts[key] = attempt
	return attempt.limiter.AllowN(now, 1)
}
