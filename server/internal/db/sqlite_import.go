package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
)

func importSQLite(ctx context.Context, tx *sql.Tx, path string) error {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	// Work on a private, consistent copy, including committed WAL changes.
	// Very old installations can run the legacy SQLite migrations on the copy.
	dir, err := os.MkdirTemp(filepath.Dir(path), ".sqlite-import-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	snapshot := filepath.Join(dir, "snapshot.db")
	sourceURL := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	source, err := sql.Open("sqlite", sourceURL.String())
	if err != nil {
		return err
	}
	_, snapshotErr := source.ExecContext(ctx, `VACUUM INTO ?`, snapshot)
	source.Close()
	if snapshotErr != nil {
		return fmt.Errorf("snapshot legacy database: %w", snapshotErr)
	}

	source, err = Open(snapshot)
	if err != nil {
		return fmt.Errorf("upgrade SQLite snapshot: %w", err)
	}
	defer source.Close()

	var integrity string
	if err := source.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return fmt.Errorf("SQLite quick_check failed: %s", integrity)
	}

	tables, err := sqliteTables(ctx, source)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SET CONSTRAINTS ALL DEFERRED`); err != nil {
		return err
	}
	for _, table := range tables {
		if err := copySQLiteTable(ctx, source, tx, table); err != nil {
			return fmt.Errorf("copy table %s: %w", table, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); err != nil {
		return fmt.Errorf("validate imported foreign keys: %w", err)
	}
	return restoreSQLiteSequences(ctx, source, tx)
}

// The search change log is transient. On startup search indexes the complete
// history and the PostgreSQL log receives changes made after the import.
func sqliteTables(ctx context.Context, source *sql.DB) ([]string, error) {
	rows, err := source.QueryContext(ctx, `SELECT name FROM sqlite_schema
		WHERE type = 'table' AND name NOT GLOB 'sqlite_*' AND name <> 'message_search_changes'
		ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			return nil, err
		}
		tables = append(tables, table)
	}
	return tables, rows.Err()
}

func copySQLiteTable(ctx context.Context, source *sql.DB, tx *sql.Tx, table string) error {
	qualified := (pgx.Identifier{table}).Sanitize()
	rows, err := source.QueryContext(ctx, "SELECT * FROM "+qualified)
	if err != nil {
		return err
	}
	defer rows.Close()
	fields, err := rows.Columns()
	if err != nil {
		return err
	}
	names := make([]string, len(fields))
	bindings := make([]string, len(fields))
	values := make([]any, len(fields))
	targets := make([]any, len(fields))
	for i, field := range fields {
		names[i] = (pgx.Identifier{field}).Sanitize()
		bindings[i] = fmt.Sprintf("$%d", i+1)
		targets[i] = &values[i]
	}
	stmt, err := tx.PrepareContext(ctx, "INSERT INTO "+qualified+" ("+strings.Join(names, ", ")+") VALUES ("+strings.Join(bindings, ", ")+")")
	if err != nil {
		return err
	}
	defer stmt.Close()

	var imported int64
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, values...); err != nil {
			return fmt.Errorf("row %d: %w", imported+1, err)
		}
		imported++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+qualified).Scan(&count); err != nil {
		return err
	}
	if count != imported {
		return fmt.Errorf("row count is %d after copying %d", count, imported)
	}
	return nil
}

func restoreSQLiteSequences(ctx context.Context, source *sql.DB, tx *sql.Tx) error {
	rows, err := source.QueryContext(ctx, `SELECT name, seq FROM sqlite_sequence WHERE name <> 'message_search_changes'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var table string
		var highWater int64
		if err := rows.Scan(&table, &highWater); err != nil {
			return err
		}
		if highWater < 1 {
			continue
		}
		// Use SQLite's high-water mark even when the highest IDs were deleted
		// (for example, an attachment file can still exist for a deleted row).
		name := (pgx.Identifier{table}).Sanitize()
		var sequence sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT pg_get_serial_sequence($1, 'id')`, name).Scan(&sequence); err != nil {
			return err
		}
		if !sequence.Valid {
			return fmt.Errorf("missing identity sequence for %s", name)
		}
		if _, err := tx.ExecContext(ctx, `SELECT setval(CAST($1 AS regclass), $2, true)`, sequence.String, highWater); err != nil {
			return err
		}
	}
	return rows.Err()
}
