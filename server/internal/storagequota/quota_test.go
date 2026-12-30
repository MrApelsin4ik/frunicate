package storagequota_test

import (
	"errors"
	"path/filepath"
	"testing"

	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/db"
	"p2pcalls/server/internal/storagequota"
)

func TestEnablingQuotaCountsActiveReservations(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "quota.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := auth.NewService(database)
	quota, err := storagequota.New(database, store, 0)
	if err != nil {
		t.Fatal(err)
	}
	const accountID = 1
	const uploadSize = 900 << 10
	granted, release, err := quota.Reserve(accountID, uploadSize, true)
	if err != nil || granted != uploadSize {
		t.Fatalf("reserve while disabled: granted %d, error %v", granted, err)
	}
	defer release()

	settings := storagequota.Settings{Enabled: true, LimitMiB: 1}
	if err := quota.SetSettings(settings); err != nil {
		t.Fatal(err)
	}
	const newUpload = 200 << 10
	if _, _, err := quota.Reserve(accountID, newUpload, true); !errors.Is(err, storagequota.ErrExceeded) {
		t.Fatalf("expected quota to include active upload, got %v", err)
	}
	release()
	_, releaseNew, err := quota.Reserve(accountID, newUpload, true)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseNew()

	restarted, err := storagequota.New(database, store, 17)
	if err != nil {
		t.Fatal(err)
	}
	if got := restarted.Settings(); got != settings {
		t.Fatalf("settings after restart: got %+v, want %+v", got, settings)
	}
}
