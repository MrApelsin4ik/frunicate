package conference

import (
	"database/sql"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"p2pcalls/server/internal/db"
)

func TestRecordingAccess(t *testing.T) {
	data := t.TempDir()
	database, err := db.Open(filepath.Join(data, "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	archive, err := New(database, filepath.Join(data, "recordings"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`INSERT INTO users(id,username,password_hash,display_name,created_at)
		VALUES (1,'owner','','Owner',1),(2,'guest','','Guest',1),(3,'outside','','Outside',1)`)
	if err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(archive.Join("ABCDEF", 1, "Owner", true))
	check(archive.Join("ABCDEF", 2, "Guest", false))
	check(archive.Rename("ABCDEF", 2, "Personal title", false))

	scope := RecordingScope{Session: "test-session", CreatorSession: "owner-browser", Members: []RecordingMember{{ID: 1, DisplayName: "Owner"}, {ID: 2, DisplayName: "Guest"}}}
	capture, err := archive.Start("ABCDEF", 1, scope)
	check(err)
	if _, err := archive.Start("ABCDEF", 1, scope); !errors.Is(err, errConflict) {
		t.Fatalf("second live capture = %v", err)
	}
	check(archive.Heartbeat(capture.ID, 1, scope.CreatorSession))
	audio := Track{
		ID: "audio-source", Username: "owner", Kind: "audio", DurationMS: 1000, MIME: "audio/webm",
	}
	if err := archive.Upload(capture.ID, 1, "other-browser", audio, 0, strings.NewReader("test-track"), -1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("upload from another session = %v", err)
	}
	// Chunks of one source append to a single file; the retried seq is a no-op.
	check(archive.Upload(capture.ID, 1, scope.CreatorSession, audio, 0, strings.NewReader("chunk-one"), -1))
	check(archive.Upload(capture.ID, 1, scope.CreatorSession, audio, 1, strings.NewReader("chunk-two"), -1))
	if err := archive.Upload(capture.ID, 1, scope.CreatorSession, audio, 1, strings.NewReader("chunk-two"), -1); err != nil {
		t.Fatalf("retried chunk = %v", err)
	}
	if err := archive.Upload(capture.ID, 1, scope.CreatorSession, audio, 5, strings.NewReader("gap"), -1); !errors.Is(err, errInvalid) {
		t.Fatalf("out-of-order chunk = %v", err)
	}
	check(archive.requestStop("ABCDEF", scope.Session))
	late := audio
	late.ID = "late-track"
	late.OffsetMS = (stopGrace + time.Minute).Milliseconds()
	if err := archive.Upload(capture.ID, 1, scope.CreatorSession, late, 0, strings.NewReader("test-track"), -1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("upload after stop = %v", err)
	}
	if err := archive.Finish(capture.ID, 1, "other-browser", 1000); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("finish from another session = %v", err)
	}
	check(archive.Finish(capture.ID, 1, scope.CreatorSession, 1000))

	// One source must produce exactly one downloadable file, containing both
	// appended chunks in order (not one file per MediaRecorder slice).
	saved, _, err := archive.Recording(capture.ID, 1)
	check(err)
	if len(saved.Tracks) != 1 {
		t.Fatalf("one source must stay one file, got %d tracks", len(saved.Tracks))
	}
	trackFile, _, err := archive.OpenTrack(capture.ID, "audio-source", 1)
	check(err)
	content, err := io.ReadAll(trackFile)
	trackFile.Close()
	check(err)
	if got := string(content); got != "chunk-onechunk-two" {
		t.Fatalf("appended file = %q", got)
	}

	owner, err := archive.History(1)
	check(err)
	guest, err := archive.History(2)
	check(err)
	if len(owner) != 1 || len(guest) != 1 || !owner[0].Owner || guest[0].Owner ||
		owner[0].PersonalName != "" || guest[0].PersonalName != "Personal title" || len(guest[0].Recordings) != 1 {
		t.Fatalf("incorrect history: owner=%+v guest=%+v", owner, guest)
	}
	if _, _, err := archive.Recording(capture.ID, 3); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unrelated user metadata = %v", err)
	}
	if _, _, err := archive.OpenTrack(capture.ID, "audio-source", 3); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unrelated user file = %v", err)
	}
	check(archive.Join("ABCDEF", 3, "Later visitor", false))
	check(archive.AddRecordingMember("ABCDEF", "new-session", 3, "Later visitor"))
	if _, _, err := archive.Recording(capture.ID, 3); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("visitor in another session metadata = %v", err)
	}
	if _, _, err := archive.OpenTrack(capture.ID, "audio-source", 3); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("visitor in another session file = %v", err)
	}

	if _, err := archive.Share(capture.ID, 2, "", 60); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("participant creating public link = %v", err)
	}

	link, err := archive.Share(capture.ID, 1, "meeting-password", 60)
	check(err)
	if _, err := archive.Resolve(link.Token, ""); !errors.Is(err, errForbidden) {
		t.Fatalf("protected link without grant = %v", err)
	}
	if _, _, err := archive.Unlock(link.Token, "wrong-password"); !errors.Is(err, errForbidden) {
		t.Fatalf("protected link with wrong password = %v", err)
	}
	recordingID, grant, err := archive.Unlock(link.Token, "meeting-password")
	check(err)
	resolved, err := archive.Resolve(link.Token, grant)
	check(err)
	if recordingID != capture.ID || resolved != capture.ID {
		t.Fatal("public grant resolved to a different recording")
	}
	_, err = database.Exec(`UPDATE conference_recording_links SET expires_at=1 WHERE token=$1`, link.Token)
	check(err)
	if _, err := archive.Resolve(link.Token, grant); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expired grant = %v", err)
	}
}

func TestConferenceInviteExpiry(t *testing.T) {
	data := t.TempDir()
	database, err := db.Open(filepath.Join(data, "archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	archive, err := New(database, filepath.Join(data, "recordings"))
	check(err)
	_, err = database.Exec(`INSERT INTO users(id,username,password_hash,display_name,created_at)
		VALUES (1,'owner','','Owner',1),(2,'guest','','Guest',1),(3,'outside','','Outside',1)`)
	check(err)
	check(archive.JoinWithMode("ABCDEF", 1, "Owner", true, true))
	check(archive.JoinWithMode("ABCDEF", 2, "Guest", false, true))
	if _, err := archive.Invite("ABCDEF", 2, "", 0); !errors.Is(err, errForbidden) {
		t.Fatalf("guest creating an invitation for a restricted room = %v", err)
	}
	password := "invite-password"
	link, err := archive.Invite("ABCDEF", 1, password, 60)
	check(err)
	if _, err := archive.OpenInvite(link.Token, nil, 2); !errors.Is(err, errForbidden) {
		t.Fatalf("protected invitation without password = %v", err)
	}
	admission, err := archive.OpenInvite(link.Token, &password, 2)
	check(err)
	if !archive.CheckAdmission(admission.Ticket, "ABCDEF", 2) || archive.CheckAdmission(admission.Ticket, "ABCDEF", 3) {
		t.Fatal("admission must be bound to the account that opened the invitation")
	}
	_, err = database.Exec(`UPDATE conference_invites SET expires_at=1 WHERE token_hash=$1`, inviteDigest(link.Token))
	check(err)
	if _, err := archive.OpenInvite(link.Token, &password, 2); !errors.Is(err, sql.ErrNoRows) || archive.CheckAdmission(admission.Ticket, "ABCDEF", 2) {
		t.Fatalf("expired invite should reject both opening and previously issued admission, open = %v", err)
	}
}
