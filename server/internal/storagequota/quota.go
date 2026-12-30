package storagequota

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

var ErrExceeded = errors.New("Достигнута квота хранилища аккаунта. Освободите место и повторите загрузку.")

const (
	DefaultLimitMiB = 4096
	MaxLimitMiB     = (1 << 42) - 1
	settingsKey     = "account_storage_quota"
)

var ErrInvalidSettings = errors.New("Укажите целый положительный лимит в МиБ")

type Settings struct {
	Enabled  bool  `json:"enabled"`
	LimitMiB int64 `json:"limitMiB"`
}

func (s Settings) Valid() bool {
	return s.LimitMiB >= 1 && s.LimitMiB <= MaxLimitMiB
}

type SettingsStore interface {
	GetAppSetting(key, fallback string) (string, error)
	SetAppSetting(key, value string) error
}

// Quota shares one reservation pool between the attachment and recording
// stores in the server process. Committed bytes are read from their metadata.
type Quota struct {
	db       *sql.DB
	store    SettingsStore
	settings Settings
	mu       sync.Mutex
	reserved map[int64]int64
}

func New(db *sql.DB, store SettingsStore, bootstrapMiB int64) (*Quota, error) {
	settings := Settings{Enabled: bootstrapMiB != 0, LimitMiB: bootstrapMiB}
	if bootstrapMiB == 0 {
		settings.LimitMiB = DefaultLimitMiB
	}
	raw, err := store.GetAppSetting(settingsKey, "")
	if err != nil {
		return nil, err
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &settings); err != nil {
			return nil, fmt.Errorf("decode saved quota settings: %w", err)
		}
	}
	if !settings.Valid() {
		return nil, ErrInvalidSettings
	}
	return &Quota{db: db, store: store, settings: settings, reserved: make(map[int64]int64)}, nil
}

func (q *Quota) Settings() Settings {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.settings
}

func (q *Quota) SetSettings(settings Settings) error {
	if !settings.Valid() {
		return ErrInvalidSettings
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.store.SetAppSetting(settingsKey, string(raw)); err != nil {
		return err
	}
	q.settings = settings
	return nil
}

// Reserve grants at most requested bytes. For bodies of known length, exact
// requires the entire reservation before the server starts copying.
func (q *Quota) Reserve(account, requested int64, exact bool) (int64, func(), error) {
	if q == nil || requested == 0 {
		return requested, func() {}, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	granted := requested
	if q.settings.Enabled {
		var stored int64
		if err := q.db.QueryRow(`SELECT
			COALESCE((SELECT SUM(size) FROM attachments WHERE sender_id=$1),0) +
			COALESCE((SELECT SUM(t.size_bytes) FROM conference_recording_tracks t
				JOIN conference_recordings r ON r.id=t.recording_id WHERE r.owner_id=$2),0)`, account, account).Scan(&stored); err != nil {
			return 0, nil, err
		}
		remaining := (q.settings.LimitMiB << 20) - stored - q.reserved[account]
		if remaining <= 0 || (exact && requested > remaining) {
			return 0, nil, ErrExceeded
		}
		granted = min(requested, remaining)
	}
	q.reserved[account] += granted
	release := sync.OnceFunc(func() {
		q.mu.Lock()
		q.reserved[account] -= granted
		if q.reserved[account] == 0 {
			delete(q.reserved, account)
		}
		q.mu.Unlock()
	})
	return granted, release, nil
}
