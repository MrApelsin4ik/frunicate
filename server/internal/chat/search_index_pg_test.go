package chat

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"p2pcalls/server/internal/db"
)

// Against real Postgres: prove that a change log row allocated by an
// uncommitted transaction (so its seq is burned but invisible) does not let
// the watermark jump past it. This is the exact race that forced the pool to
// be a single connection. Skipped unless POSTGRES_TEST_URL is set.
func TestContiguousCeilingWithParallelConnections(t *testing.T) {
	database := openPostgresTest(t)
	ctx := context.Background()

	if _, err := database.ExecContext(ctx, `DELETE FROM message_search_changes`); err != nil {
		t.Fatal(err)
	}

	// Transaction A allocates a seq but stays open.
	txA, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer txA.Rollback()
	var seqA int64
	if err := txA.QueryRowContext(ctx, `INSERT INTO message_search_changes (message_id) VALUES (901) RETURNING seq`).Scan(&seqA); err != nil {
		t.Fatal(err)
	}

	// Transaction B commits a later seq while A is still in flight.
	if _, err := database.ExecContext(ctx, `INSERT INTO message_search_changes (message_id) VALUES (902), (903)`); err != nil {
		t.Fatal(err)
	}

	// The index has already consumed everything below A (that is the state in
	// which contiguousCeiling is consulted; a gap at the very start of the log
	// triggers a full rebuild instead).
	from := seqA - 1
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ceiling, err := contiguousCeiling(ctx, tx, from, seqA+2)
	if err != nil {
		t.Fatal(err)
	}
	if ceiling >= seqA {
		t.Fatalf("watermark %d crossed the uncommitted seq %d", ceiling, seqA)
	}
	if ceiling != seqA-1 {
		t.Fatalf("expected ceiling %d, got %d", seqA-1, ceiling)
	}

	// Once A commits, the range closes and the watermark can move on.
	if err := txA.Commit(); err != nil {
		t.Fatal(err)
	}
	tx2, err := database.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx2.Rollback()
	ceiling, err = contiguousCeiling(ctx, tx2, from, seqA+2)
	if err != nil {
		t.Fatal(err)
	}
	if ceiling != seqA+2 {
		t.Fatalf("after commit expected ceiling %d, got %d", seqA+2, ceiling)
	}
}

func openPostgresTest(t *testing.T) *sql.DB {
	t.Helper()
	url := os.Getenv("POSTGRES_TEST_URL")
	if url == "" {
		t.Skip("POSTGRES_TEST_URL not set")
	}
	database, err := db.OpenPostgres(context.Background(), url, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}
