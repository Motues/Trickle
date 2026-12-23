package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// DBInspection is the result of InspectReadOnly.
type DBInspection struct {
	// SchemaVersion is the highest applied goose migration, or 0 when the
	// database has no goose_version table yet.
	SchemaVersion int64
	// Integrity is the first row returned by PRAGMA integrity_check ("ok" for
	// a healthy database).
	Integrity string
	// IntegrityErr records a failure to run the integrity query itself.
	IntegrityErr error
}

// InspectReadOnly opens an existing SQLite database read-only and reports its
// schema version and integrity. It never creates, migrates or writes to the
// database, so it is safe for `trickle -check`. A missing file returns an
// error instead of being created.
func InspectReadOnly(ctx context.Context, path string) (DBInspection, error) {
	var out DBInspection
	if path == "" {
		return out, fmt.Errorf("%w: empty database path", ErrInvalid)
	}

	// mode=ro keeps SQLite from creating a missing file or writing to an
	// existing one; query_only is a second guard against accidental writes.
	//
	// Even in read-only mode SQLite creates the -wal and -shm sidecars when it
	// opens a WAL-mode database without them. Probe the sidecars first: when they
	// are absent the whole database is checkpointed into the main file, so
	// immutable=1 is both accurate and leaves the directory untouched. When they
	// exist (a running server, or a crashed one), read through them normally.
	q := url.Values{}
	q.Add("mode", "ro")
	_, walErr := os.Stat(path + "-wal")
	_, shmErr := os.Stat(path + "-shm")
	_, journalErr := os.Stat(path + "-journal")
	if os.IsNotExist(walErr) && os.IsNotExist(shmErr) && os.IsNotExist(journalErr) {
		q.Set("immutable", "1")
	}
	q.Add("_pragma", "busy_timeout(2000)")
	q.Add("_pragma", "query_only(1)")
	p := strings.ReplaceAll(filepath.ToSlash(path), " ", "%20")
	db, err := sql.Open("sqlite", "file:"+p+"?"+q.Encode())
	if err != nil {
		return out, fmt.Errorf("store: open read-only: %w", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.PingContext(ctx); err != nil {
		return out, fmt.Errorf("store: open read-only: %w", err)
	}

	var exists int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'goose_db_version'`,
	).Scan(&exists); err != nil {
		return out, fmt.Errorf("store: read schema version: %w", err)
	}
	if exists > 0 {
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version`).Scan(&out.SchemaVersion); err != nil {
			return out, fmt.Errorf("store: read schema version: %w", err)
		}
	}

	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&out.Integrity); err != nil {
		out.IntegrityErr = fmt.Errorf("store: integrity check: %w", err)
	}
	return out, nil
}
