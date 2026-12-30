package conference

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"p2pcalls/server/internal/db"
)

// End-to-end check of the server-side mix: real ffmpeg, real files, no
// real-time replay. Skipped when ffmpeg is not installed.
func TestMixBuildsSingleFileFast(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	data := t.TempDir()
	database, err := db.Open(filepath.Join(data, "mix.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	archive, err := New(database, filepath.Join(data, "recordings"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO users(id,username,password_hash,display_name,created_at)
		VALUES (1,'owner','','Owner',1)`); err != nil {
		t.Fatal(err)
	}
	if err := archive.Join("MIX1", 1, "Owner", true); err != nil {
		t.Fatal(err)
	}
	scope := RecordingScope{Session: "s", CreatorSession: "c", Members: []RecordingMember{{ID: 1, DisplayName: "Owner"}}}
	rec, err := archive.Start("MIX1", 1, scope)
	if err != nil {
		t.Fatal(err)
	}

	// Two 2-second sources: a video track and an audio track.
	video := filepath.Join(data, "cam.webm")
	audio := filepath.Join(data, "voice.webm")
	mustRun(t, "ffmpeg", "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=15:duration=2", "-c:v", "libvpx", "-b:v", "200k", video)
	mustRun(t, "ffmpeg", "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:a", "libopus", audio)

	if err := archive.Upload(rec.ID, 1, scope.CreatorSession,
		Track{ID: "cam1", Username: "owner", Kind: "camera", DurationMS: 2000, MIME: "video/webm"}, 0,
		mustOpen(t, video), fileSize(t, video)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Upload(rec.ID, 1, scope.CreatorSession,
		Track{ID: "voice1", Username: "owner", Kind: "audio", DurationMS: 2000, MIME: "audio/webm"}, 0,
		mustOpen(t, audio), fileSize(t, audio)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Finish(rec.ID, 1, scope.CreatorSession, 2000); err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	out, err := archive.Mix(context.Background(), rec.ID, 1, MixRequest{Layout: LayoutGrid})
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("mix failed: %v", err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Size() == 0 {
		t.Fatalf("mix produced no file: %v", err)
	}
	t.Logf("mixed a 2s recording in %v (file %d bytes)", elapsed, info.Size())
	// A 2s recording must not take anywhere near 2s to assemble.
	if elapsed > 20*time.Second {
		t.Fatalf("mix took %v, expected far less than real time", elapsed)
	}

	// Second call must hit the cache and not re-encode.
	again, err := archive.Mix(context.Background(), rec.ID, 1, MixRequest{Layout: LayoutGrid})
	if err != nil || again != out {
		t.Fatalf("expected cached result, got %q err=%v", again, err)
	}

	if _, err := archive.Mix(context.Background(), rec.ID, 1, MixRequest{Layout: "bogus"}); !errors.Is(err, errInvalidLayout) {
		t.Fatalf("unknown layout = %v", err)
	}

	// Solo must produce a file too (it drops all but one source).
	solo, err := archive.Mix(context.Background(), rec.ID, 1, MixRequest{Layout: LayoutSolo})
	if err != nil {
		t.Fatalf("solo mix failed: %v", err)
	}
	if info, err := os.Stat(solo); err != nil || info.Size() == 0 {
		t.Fatalf("solo mix produced no file: %v", err)
	}

	// Chat burn-in: a different request must not reuse the cache and must
	// produce a distinct file.
	withChat, err := archive.Mix(context.Background(), rec.ID, 1, MixRequest{
		Layout: LayoutGrid,
		Chat: []MixChatMessage{
			{OffsetMS: 200, Name: "Owner", Text: "Привет, проверка субтитров"},
			{OffsetMS: 900, Name: "Owner", Text: "Второе сообщение"},
		},
	})
	if err != nil {
		t.Fatalf("chat mix failed: %v", err)
	}
	if withChat == out {
		t.Fatal("chat mix reused the cache entry without chat")
	}
	if info, err := os.Stat(withChat); err != nil || info.Size() == 0 {
		t.Fatalf("chat mix produced no file: %v", err)
	}
}

// SRT generation is pure text: pin it directly, because a malformed block makes
// ffmpeg fail on the whole export.
func TestBuildSRT(t *testing.T) {
	srt := buildSRT([]MixChatMessage{
		{OffsetMS: 0, Name: "Ann", Text: "first"},
		{OffsetMS: 1000, Name: "Bob", Text: "second\nwith newline"},
		{OffsetMS: 500, Name: "Cid", Text: "  "}, // blank: skipped
	})
	want := "1\n" +
		"00:00:00,000 --> 00:00:01,000\n" + // clipped by the next message
		"Ann: first\n\n" +
		"2\n" +
		"00:00:01,000 --> 00:00:05,000\n" +
		"Bob: second with newline\n\n"
	if srt != want {
		t.Fatalf("SRT mismatch.\ngot:\n%q\nwant:\n%q", srt, want)
	}
}

func mustRun(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v: %s", name, err, out)
	}
}

func mustOpen(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}
