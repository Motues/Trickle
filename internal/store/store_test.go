package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// wantSchemaVersion is bumped whenever a migration is added.
const wantSchemaVersion = 6

// newTestStore opens a store on a fresh temporary file. When migrate is true
// the schema is applied before the store is returned.
func newTestStore(t *testing.T, migrate bool) *Store {
	t.Helper()

	path := filepath.Join(t.TempDir(), "trickle-test.db")
	opts := DefaultOptions()
	opts.SkipMigrate = !migrate

	st, err := Open(path, opts)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return st
}

func mustMigrate(t *testing.T, st *Store) {
	t.Helper()
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
}

func tableExists(t *testing.T, st *Store, name string) bool {
	t.Helper()
	var n int
	err := st.Writer().QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name,
	).Scan(&n)
	if err != nil {
		t.Fatalf("tableExists(%q): %v", name, err)
	}
	return n == 1
}

func TestOpenCreatesSchema(t *testing.T) {
	st := newTestStore(t, true)

	version, err := st.SchemaVersion(context.Background())
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if version != wantSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, wantSchemaVersion)
	}

	for _, table := range []string{"app_user", "website", "session", "event", "auth_session", "api_token", "share_link", "goose_db_version"} {
		if !tableExists(t, st, table) {
			t.Errorf("table %q was not created", table)
		}
	}

	if err := st.IntegrityCheck(context.Background()); err != nil {
		t.Errorf("IntegrityCheck: %v", err)
	}
}

func TestPragmas(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	mode, err := st.JournalMode(ctx)
	if err != nil {
		t.Fatalf("JournalMode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Errorf("journal_mode = %q, want wal", mode)
	}

	var fk int
	if err := st.Writer().QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}

	// The read pool must reject writes.
	_, err = st.Reader().ExecContext(ctx,
		`INSERT INTO website (id, name, created_at, updated_at) VALUES ('x', 'x', 0, 0)`)
	if err == nil {
		t.Fatal("write through the read pool succeeded, want query_only to reject it")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "readonly") {
		t.Errorf("unexpected read-only error: %v", err)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	st := newTestStore(t, false)
	ctx := context.Background()

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	version, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if version != wantSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, wantSchemaVersion)
	}

	// Reopening an existing database must not re-run migrations or error.
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st2, err := Open(st.Path(), DefaultOptions())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()

	version, err = st2.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion after reopen: %v", err)
	}
	if version != wantSchemaVersion {
		t.Fatalf("schema version after reopen = %d, want %d", version, wantSchemaVersion)
	}
}

func TestMigrateDownAndUp(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	if err := st.MigrateDown(ctx); err != nil {
		t.Fatalf("MigrateDown: %v", err)
	}
	for _, table := range []string{"app_user", "website", "session", "event", "auth_session", "api_token", "share_link"} {
		if tableExists(t, st, table) {
			t.Errorf("table %q still exists after MigrateDown", table)
		}
	}

	version, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if version != 0 {
		t.Fatalf("schema version after down = %d, want 0", version)
	}

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate after down: %v", err)
	}
	if !tableExists(t, st, "event") {
		t.Fatal("event table missing after re-applying migrations")
	}
}

func TestVacuumInto(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	if _, err := st.CreateWebsite(ctx, "example", "example.com", "UTC"); err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := st.VacuumInto(ctx, backup); err != nil {
		t.Fatalf("VacuumInto: %v", err)
	}

	// A second call to the same target must fail rather than overwrite.
	if err := st.VacuumInto(ctx, backup); err == nil {
		t.Fatal("VacuumInto overwrote an existing target")
	}

	st2, err := Open(backup, DefaultOptions())
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer st2.Close()

	websites, err := st2.ListWebsites(ctx)
	if err != nil {
		t.Fatalf("ListWebsites(backup): %v", err)
	}
	if len(websites) != 1 || websites[0].Name != "example" {
		t.Fatalf("backup websites = %+v, want one example site", websites)
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "close.db")
	st, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestOpenRejectsMemory(t *testing.T) {
	if _, err := Open(":memory:", DefaultOptions()); err == nil {
		t.Fatal("Open(:memory:) succeeded, want an error")
	}
}

func TestWALCheckpointOnClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wal.db")

	st, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := st.CreateWebsite(ctx, "wal", "", "UTC"); err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// After a TRUNCATE checkpoint the -wal file is either removed or empty.
	if info, err := os.Stat(filepath.Join(dir, "wal.db-wal")); err == nil && info.Size() > 0 {
		t.Errorf("-wal still has %d bytes after Close", info.Size())
	}
}
