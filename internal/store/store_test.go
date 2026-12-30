package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// wantSchemaVersion is bumped whenever a migration is added.
const wantSchemaVersion = 15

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

	for _, table := range []string{"app_user", "website", "session", "event", "auth_session", "api_token", "share_link", "saved_segment", "annotation", "webhook", "import_checkpoint", "error_event", "error_issue", "filter_rule", "user_totp", "user_recovery_code", "auth_challenge", "goose_db_version"} {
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
	for _, table := range []string{"app_user", "website", "session", "event", "auth_session", "api_token", "share_link", "user_totp", "user_recovery_code", "auth_challenge"} {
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

func TestOpenDBPathSpecialCharacters(t *testing.T) {
	names := []string{
		"with space.db",
		"hash#tag.db",
		"question?mark.db",
		"percent%20name.db",
		"plus+and&ampersand.db",
		"semi;colon.db",
		"unicode-中文.db",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.ContainsAny(name, "<>:\"/\\|?*") {
				t.Skip("characters are not valid in Windows file names")
			}
			dir := filepath.Join(t.TempDir(), "dir with space")
			path := filepath.Join(dir, name)
			st, err := Open(path, DefaultOptions())
			if err != nil {
				t.Fatalf("Open(%q): %v", path, err)
			}
			defer st.Close()

			ctx := context.Background()
			if _, err := st.CreateWebsite(ctx, "example", "example.com", "UTC"); err != nil {
				t.Fatalf("CreateWebsite: %v", err)
			}
			sites, err := st.ListWebsites(ctx)
			if err != nil {
				t.Fatalf("ListWebsites: %v", err)
			}
			if len(sites) != 1 || sites[0].Name != "example" {
				t.Fatalf("websites = %+v, want one example site", sites)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("database was not created at %q: %v", path, err)
			}
		})
	}
}

func TestDSNEscapesPathAndKeepsRelativePaths(t *testing.T) {
	rel := dsn(filepath.Join("relative dir", "a#b?c%d.db"), nil, "")
	if !strings.HasPrefix(rel, "file:relative%20dir/a%23b%3Fc%25d.db?") {
		t.Fatalf("relative DSN = %q", rel)
	}
	abs := dsn("/tmp/a b#c?d%e.db", nil, "")
	if !strings.HasPrefix(abs, "file:///tmp/a%20b%23c%3Fd%25e.db?") {
		t.Fatalf("absolute DSN = %q", abs)
	}
}

func TestConnectionTuningAppliesCachesAndPoolSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tuned.db")
	opts := DefaultOptions()
	opts.CacheSizeKiB = 2048
	opts.ReadCacheSizeKiB = 1024
	opts.ReadConns = 2
	st, err := Open(path, opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	var writerCache int
	if err := st.Writer().QueryRowContext(ctx, "PRAGMA cache_size").Scan(&writerCache); err != nil {
		t.Fatalf("writer PRAGMA cache_size: %v", err)
	}
	if writerCache != -2048 {
		t.Errorf("writer cache_size = %d, want -2048", writerCache)
	}
	var readerCache int
	if err := st.Reader().QueryRowContext(ctx, "PRAGMA cache_size").Scan(&readerCache); err != nil {
		t.Fatalf("reader PRAGMA cache_size: %v", err)
	}
	if readerCache != -1024 {
		t.Errorf("reader cache_size = %d, want -1024", readerCache)
	}
	if got := st.Reader().Stats().MaxOpenConnections; got != 2 {
		t.Errorf("reader MaxOpenConnections = %d, want 2", got)
	}
}

func TestDefaultOptionsFitsMemoryTarget(t *testing.T) {
	o := DefaultOptions()
	totalMiB := (o.CacheSizeKiB + o.ReadConns*o.ReadCacheSizeKiB) / 1024
	if totalMiB > 32 {
		t.Errorf("default page cache total = %d MiB, want at most 32 MiB", totalMiB)
	}
}

func TestSingleInstanceLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locked.db")
	st1, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}

	st2, err := Open(path, DefaultOptions())
	if err == nil {
		_ = st2.Close()
		t.Fatal("second Open succeeded while the first instance held the lock")
	}
	if !errors.Is(err, ErrDatabaseLocked) {
		t.Fatalf("second Open error = %v, want ErrDatabaseLocked", err)
	}
	if !strings.Contains(err.Error(), "another Trickle instance") || !strings.Contains(err.Error(), path) {
		t.Fatalf("lock error = %q, want a clear message naming the database", err)
	}
	if _, statErr := os.Stat(path + ".lock"); statErr != nil {
		t.Fatalf("lock file missing: %v", statErr)
	}

	if err := st1.Close(); err != nil {
		t.Fatalf("Close first: %v", err)
	}
	st3, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("Open after first Close: %v", err)
	}
	if _, err := st3.CreateWebsite(context.Background(), "after-lock", "example.com", "UTC"); err != nil {
		t.Fatalf("write after lock release: %v", err)
	}
	if err := st3.Close(); err != nil {
		t.Fatalf("Close third: %v", err)
	}
}

func TestSkipLockAllowsMaintenanceOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "maintenance.db")
	st1, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	defer st1.Close()

	opts := DefaultOptions()
	opts.SkipMigrate = true
	opts.SkipLock = true
	st2, err := Open(path, opts)
	if err != nil {
		t.Fatalf("maintenance Open: %v", err)
	}
	defer st2.Close()
	if _, err := st2.ListWebsites(context.Background()); err != nil {
		t.Fatalf("read through maintenance connection: %v", err)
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
