package chat

import (
	"path/filepath"
	"testing"

	"p2pcalls/server/internal/db"
)

// The change log takes its seq from an IDENTITY before commit, so concurrent
// writers can publish seq 4 and 5 while seq 3 is still in flight. The search
// watermark must stop before that hole instead of jumping over it, or the
// message behind seq 3 would never be indexed.
func TestContiguousCeilingStopsAtHole(t *testing.T) {
	dir := t.TempDir()
	database, err := db.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	// Explicit seq values model the committed set: 1,2 then a gap at 3, then 4,5.
	if _, err := database.Exec(`INSERT INTO message_search_changes (seq, message_id) VALUES
		(1, 101), (2, 102), (4, 104), (5, 105)`); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	cases := []struct{ from, newest, want int64 }{
		{0, 5, 2}, // must not cross the hole at 3
		{1, 5, 2}, // same, from a later watermark
		{2, 5, 2}, // already at the hole: cannot advance
		{3, 5, 5}, // sitting on the hole's seq: 4 and 5 continue contiguously
		{4, 5, 5}, // past the hole: the rest is contiguous
	}
	for _, c := range cases {
		got, err := contiguousCeiling(ctx, tx, c.from, c.newest)
		if err != nil {
			t.Fatalf("from=%d: %v", c.from, err)
		}
		if got != c.want {
			t.Fatalf("from=%d newest=%d: got ceiling %d, want %d", c.from, c.newest, got, c.want)
		}
	}
	// Close the read tx before writing: the pool holds a single connection, so
	// an Exec while a tx is open would block forever.
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	// With no hole, the ceiling reaches the newest committed seq.
	if _, err := database.Exec(`INSERT INTO message_search_changes (seq, message_id) VALUES (3, 103)`); err != nil {
		t.Fatal(err)
	}
	tx2, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx2.Rollback()
	got, err := contiguousCeiling(ctx, tx2, 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got != 5 {
		t.Fatalf("contiguous log: got ceiling %d, want 5", got)
	}
}

// A change log whose first visible seq is far above the watermark (rows pruned)
// must not be treated as contiguous from the watermark.
func TestContiguousCeilingFirstSeqMissing(t *testing.T) {
	dir := t.TempDir()
	database, err := db.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(`INSERT INTO message_search_changes (seq, message_id) VALUES (10, 110), (11, 111)`); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	got, err := contiguousCeiling(ctx, tx, 0, 11)
	if err != nil {
		t.Fatal(err)
	}
	if got != 0 {
		t.Fatalf("got ceiling %d, want 0 (seq 1..9 are missing)", got)
	}
}
