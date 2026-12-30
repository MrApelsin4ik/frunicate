package remote

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"p2pcalls/server/internal/db"
)

func newService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "remote.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`INSERT INTO users(id,username,password_hash,display_name,created_at)
		VALUES (1,'host','','Host',1),(2,'guest','','Guest',1),(3,'other','','Other',1)`); err != nil {
		t.Fatal(err)
	}
	return New(database), database
}

func TestCreateDefaultsToViewOnly(t *testing.T) {
	service, _ := newService(t)
	session, err := service.Create(context.Background(), 1, "Мой ноутбук", 0, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if session.Permissions&PermView == 0 {
		t.Fatal("view must always be allowed")
	}
	if session.Permissions&PermControl != 0 {
		t.Fatal("control must not be granted by default")
	}
	if session.HasPassword {
		t.Fatal("no password was set")
	}
	if session.ID == "" || len(session.ID) < 8 {
		t.Fatalf("unexpected code %q", session.ID)
	}
}

func TestCreateRejectsBadInput(t *testing.T) {
	service, _ := newService(t)
	cases := []struct {
		name     string
		label    string
		password string
		ttl      time.Duration
	}{
		{"empty label", "  ", "", 0},
		{"ttl too short", "pc", "", time.Second},
		{"ttl too long", "pc", "", 48 * time.Hour},
		{"password too long", "pc", string(make([]byte, 73)), 0},
	}
	for _, item := range cases {
		if _, err := service.Create(context.Background(), 1, item.label, 0, item.password, item.ttl); !errors.Is(err, errInvalid) {
			t.Errorf("%s: err = %v, want errInvalid", item.name, err)
		}
	}
}

func TestJoinChecksPasswordAndPermissions(t *testing.T) {
	service, _ := newService(t)
	ctx := context.Background()
	session, err := service.Create(ctx, 1, "pc", PermControl|PermClipboard, "s3cret", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.Join(ctx, session.ID, 2, "wrong"); !errors.Is(err, errPassword) {
		t.Fatalf("wrong password err = %v", err)
	}
	joined, err := service.Join(ctx, session.ID, 2, "s3cret")
	if err != nil {
		t.Fatalf("join with correct password: %v", err)
	}
	if joined.HostUserID != 1 {
		t.Fatalf("host id leaked or wrong: %d", joined.HostUserID)
	}

	if err := service.AuthorizeControl(ctx, session.ID, 2); err != nil {
		t.Fatalf("control was granted: %v", err)
	}

	viewOnly, err := service.Create(ctx, 1, "pc2", 0, "", 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Join(ctx, viewOnly.ID, 2, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.AuthorizeControl(ctx, viewOnly.ID, 2); !errors.Is(err, errNoControl) {
		t.Fatalf("view-only control err = %v, want errNoControl", err)
	}
}

func TestJoinRejectsHostAndStrangers(t *testing.T) {
	service, _ := newService(t)
	ctx := context.Background()
	session, err := service.Create(ctx, 1, "pc", 0, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Join(ctx, session.ID, 1, ""); !errors.Is(err, errForbidden) {
		t.Fatalf("host joining own session err = %v", err)
	}
	if _, err := service.Join(ctx, "NOPE12345", 2, ""); !errors.Is(err, errNotFound) {
		t.Fatalf("unknown session err = %v", err)
	}
	if _, err := service.Get(ctx, session.ID, 2); !errors.Is(err, errForbidden) {
		t.Fatalf("other user reading the session err = %v", err)
	}
}

func TestCloseHidesSession(t *testing.T) {
	service, _ := newService(t)
	ctx := context.Background()
	session, err := service.Create(ctx, 1, "pc", 0, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Close(ctx, session.ID, 2); !errors.Is(err, errForbidden) {
		t.Fatalf("controller closing err = %v", err)
	}
	if err := service.Close(ctx, session.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Join(ctx, session.ID, 2, ""); !errors.Is(err, errClosed) {
		t.Fatalf("join after close err = %v", err)
	}
	list, err := service.List(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("closed session still listed: %d", len(list))
	}
}

func TestExpiredSessionCannotBeJoined(t *testing.T) {
	service, fixture := newService(t)
	ctx := context.Background()
	session, err := service.Create(ctx, 1, "pc", 0, "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// Move the deadline into the past instead of waiting a minute.
	if _, err := fixture.Exec(`UPDATE remote_sessions SET expires_at=? WHERE id=?`,
		time.Now().Add(-time.Second).Unix(), session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Join(ctx, session.ID, 2, ""); !errors.Is(err, errExpired) {
		t.Fatalf("expired join err = %v", err)
	}
}

func TestPasswordAttemptsAreLimited(t *testing.T) {
	service, _ := newService(t)
	ctx := context.Background()
	session, err := service.Create(ctx, 1, "pc", 0, "right", 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if _, err := service.Join(ctx, session.ID, 2, "wrong"); !errors.Is(err, errPassword) {
			t.Fatalf("attempt %d err = %v", i, err)
		}
	}
	if _, err := service.Join(ctx, session.ID, 2, "right"); !errors.Is(err, errTooManyTries) {
		t.Fatalf("after the limit err = %v, want errTooManyTries", err)
	}
	// A different controller is not punished for someone else's guesses.
	if _, err := service.Join(ctx, session.ID, 3, "right"); err != nil {
		t.Fatalf("separate controller err = %v", err)
	}
}
