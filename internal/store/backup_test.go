package store

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
)

func quietSlog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// legacyDatabase creates a database with the given schema version and one
// website, session and event, then closes it. The current schema is created
// first and rolled back with goose so the test exercises real migrations.
func legacyDatabase(t *testing.T, version int64) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "data.db")

	st, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "legacy", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	const sessionID = "legacy-session"
	if err := st.WriteBatch(ctx,
		[]Session{{ID: sessionID, WebsiteID: site.ID, CreatedAt: 1000}},
		[]Event{{WebsiteID: site.ID, SessionID: sessionID, VisitID: "legacy-visit", CreatedAt: 1000, URLPath: "/legacy"}},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if version < wantSchemaVersion {
		if err := initGoose(); err != nil {
			t.Fatalf("initGoose: %v", err)
		}
		if err := goose.DownToContext(ctx, st.Writer(), ".", version); err != nil {
			t.Fatalf("DownToContext(%d): %v", version, err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return dir, path
}

func snapshotOptions(now time.Time) Options {
	opts := DefaultOptions()
	opts.MigrateBackup = true
	opts.MigrateBackupKeep = DefaultMigrateBackupKeep
	opts.Now = func() time.Time { return now }
	opts.Logger = quietSlog()
	return opts
}

func readOnlyOptions() Options {
	opts := DefaultOptions()
	opts.SkipMigrate = true
	opts.Logger = quietSlog()
	return opts
}

func snapshotNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	pattern := snapshotPattern("data.db")
	var names []string
	for _, entry := range entries {
		if pattern.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestMigrateBackupSnapshotsBeforeUpgrade(t *testing.T) {
	dir, path := legacyDatabase(t, 1)
	now := time.Date(2026, 12, 23, 13, 45, 0, 0, time.UTC)
	opts := snapshotOptions(now)

	st, err := Open(path, opts)
	if err != nil {
		t.Fatalf("Open upgrade: %v", err)
	}
	ctx := context.Background()
	if version, err := st.SchemaVersion(ctx); err != nil || version != wantSchemaVersion {
		t.Fatalf("schema version after upgrade = %d, %v; want %d", version, err, wantSchemaVersion)
	}

	snapshot := filepath.Join(dir, "data.db.pre-migrate-1-20261223-134500.bak")
	info, err := os.Stat(snapshot)
	if err != nil {
		t.Fatalf("pre-migration snapshot missing: %v (have %v)", err, snapshotNames(t, dir))
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("snapshot permissions = %o, want 600", perm)
	}

	// The snapshot is the old schema and still has the data, so it can be used
	// to roll the upgrade back by restoring it.
	backup, err := Open(snapshot, readOnlyOptions())
	if err != nil {
		t.Fatalf("open snapshot: %v", err)
	}
	defer backup.Close()
	if version, err := backup.SchemaVersion(ctx); err != nil || version != 1 {
		t.Fatalf("snapshot schema version = %d, %v; want 1", version, err)
	}
	if err := backup.IntegrityCheck(ctx); err != nil {
		t.Errorf("snapshot integrity: %v", err)
	}
	websites, err := backup.ListWebsites(ctx)
	if err != nil {
		t.Fatalf("ListWebsites(snapshot): %v", err)
	}
	if len(websites) != 1 || websites[0].Name != "legacy" {
		t.Fatalf("snapshot websites = %+v", websites)
	}
	if n, err := backup.CountEvents(ctx, websites[0].ID); err != nil || n != 1 {
		t.Fatalf("snapshot events = %d, %v; want 1", n, err)
	}

	// Reopening an up-to-date database must not create another snapshot.
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	st2, err := Open(path, opts)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	if names := snapshotNames(t, dir); len(names) != 1 {
		t.Fatalf("snapshots after no-op reopen = %v, want only the upgrade snapshot", names)
	}
}

func TestMigrateBackupSkipsNewAndCurrentDatabases(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fresh.db")
	opts := snapshotOptions(time.Date(2026, 12, 23, 13, 45, 0, 0, time.UTC))

	st, err := Open(path, opts)
	if err != nil {
		t.Fatalf("Open new database: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if names := snapshotNames(t, dir); len(names) != 0 {
		t.Fatalf("new database created snapshots: %v", names)
	}

	st2, err := Open(path, opts)
	if err != nil {
		t.Fatalf("reopen current database: %v", err)
	}
	defer st2.Close()
	if names := snapshotNames(t, dir); len(names) != 0 {
		t.Fatalf("current database created snapshots: %v", names)
	}
}

func TestMigrateBackupFailureAbortsUpgrade(t *testing.T) {
	dir, path := legacyDatabase(t, 1)
	now := time.Date(2026, 12, 23, 13, 45, 0, 0, time.UTC)
	// A directory planted at the exact snapshot path makes VACUUM INTO fail.
	blocker := filepath.Join(dir, "data.db.pre-migrate-1-20261223-134500.bak")
	if err := os.Mkdir(blocker, 0o700); err != nil {
		t.Fatalf("Mkdir blocker: %v", err)
	}

	_, err := Open(path, snapshotOptions(now))
	if err == nil {
		t.Fatal("Open succeeded even though the pre-migration snapshot failed")
	}
	if !strings.Contains(err.Error(), "pre-migration backup") || !strings.Contains(err.Error(), "upgrade aborted") {
		t.Fatalf("Open error = %v, want a clear upgrade-aborted backup failure", err)
	}

	// The migration must not have run.
	st, err := Open(path, readOnlyOptions())
	if err != nil {
		t.Fatalf("open after failed upgrade: %v", err)
	}
	defer st.Close()
	version, err := st.SchemaVersion(context.Background())
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if version != 1 {
		t.Fatalf("schema version after failed snapshot = %d, want 1 (upgrade must be aborted)", version)
	}
}

func TestMigrateBackupCollisionUsesSuffix(t *testing.T) {
	dir, path := legacyDatabase(t, 1)
	now := time.Date(2026, 12, 23, 13, 45, 0, 0, time.UTC)
	first := filepath.Join(dir, "data.db.pre-migrate-1-20261223-134500.bak")
	if err := os.WriteFile(first, []byte("sentinel"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	st, err := Open(path, snapshotOptions(now))
	if err != nil {
		t.Fatalf("Open with collision: %v", err)
	}
	defer st.Close()

	content, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("read existing snapshot: %v", err)
	}
	if string(content) != "sentinel" {
		t.Fatalf("existing snapshot was overwritten: %q", content)
	}
	second := filepath.Join(dir, "data.db.pre-migrate-1-20261223-134500-1.bak")
	if _, err := os.Stat(second); err != nil {
		t.Fatalf("collision snapshot missing: %v (have %v)", err, snapshotNames(t, dir))
	}
	backup, err := Open(second, readOnlyOptions())
	if err != nil {
		t.Fatalf("open collision snapshot: %v", err)
	}
	defer backup.Close()
	if err := backup.IntegrityCheck(context.Background()); err != nil {
		t.Errorf("collision snapshot integrity: %v", err)
	}
}

func TestMigrateBackupRetentionKeepsNewest(t *testing.T) {
	dir, path := legacyDatabase(t, 1)
	old := []string{
		"data.db.pre-migrate-1-20260101-000000.bak",
		"data.db.pre-migrate-1-20260202-000000.bak",
		"data.db.pre-migrate-1-20260303-000000.bak",
		"data.db.pre-migrate-1-20260404-000000.bak",
	}
	for _, name := range old {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	// Files that only look similar must never be pruned.
	unrelated := []string{
		"data.db.pre-migrate-manual.bak",
		"data.db.pre-migrate-1-20260101-000000.txt",
		"data.db.backup",
		"other.db.pre-migrate-1-20260101-000000.bak",
	}
	for _, name := range unrelated {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("keep"), 0o600); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}

	now := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	opts := snapshotOptions(now)
	opts.MigrateBackupKeep = 3
	st, err := Open(path, opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	want := map[string]bool{
		"data.db.pre-migrate-1-20261224-000000.bak": true,
		"data.db.pre-migrate-1-20260404-000000.bak": true,
		"data.db.pre-migrate-1-20260303-000000.bak": true,
	}
	got := snapshotNames(t, dir)
	if len(got) != len(want) {
		t.Fatalf("remaining snapshots = %v, want %v", got, want)
	}
	for _, name := range got {
		if !want[name] {
			t.Errorf("unexpected snapshot kept: %s", name)
		}
	}
	for _, name := range unrelated {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("unrelated file %s was removed: %v", name, err)
		}
	}
}

func TestMigrateBackupRetentionCustomKeep(t *testing.T) {
	dir, path := legacyDatabase(t, 1)
	for i := 1; i <= 3; i++ {
		name := fmt.Sprintf("data.db.pre-migrate-1-2026010%d-000000.bak", i)
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	opts := snapshotOptions(time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	opts.MigrateBackupKeep = 1
	st, err := Open(path, opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	got := snapshotNames(t, dir)
	if len(got) != 1 || got[0] != "data.db.pre-migrate-1-20261224-000000.bak" {
		t.Fatalf("snapshots with keep=1 = %v, want only the new snapshot", got)
	}
}

func TestVacuumIntoWhileServerWrites(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "live", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	insert := func(id string, at int64) {
		t.Helper()
		if err := st.WriteBatch(ctx,
			[]Session{{ID: id, WebsiteID: site.ID, CreatedAt: at}},
			[]Event{{WebsiteID: site.ID, SessionID: id, VisitID: id, CreatedAt: at, URLPath: "/" + id}},
		); err != nil {
			t.Fatalf("WriteBatch(%s): %v", id, err)
		}
	}
	insert("before", 2000)

	backup := filepath.Join(t.TempDir(), "snapshots", "live.db")
	if err := st.VacuumInto(ctx, backup); err != nil {
		t.Fatalf("VacuumInto: %v", err)
	}

	// Writes after the snapshot must not leak into it.
	insert("after", 3000)

	bt, err := Open(backup, DefaultOptions())
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer bt.Close()
	if err := bt.IntegrityCheck(ctx); err != nil {
		t.Errorf("backup integrity: %v", err)
	}
	if n, err := bt.CountEvents(ctx, site.ID); err != nil || n != 1 {
		t.Fatalf("backup events = %d, %v; want 1", n, err)
	}
	websites, err := bt.ListWebsites(ctx)
	if err != nil || len(websites) != 1 || websites[0].Name != "live" {
		t.Fatalf("backup websites = %+v, %v", websites, err)
	}
	var sessions int64
	if err := bt.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM session`).Scan(&sessions); err != nil {
		t.Fatalf("count backup sessions: %v", err)
	}
	if sessions != 1 {
		t.Errorf("backup sessions = %d, want 1", sessions)
	}
}

func TestVacuumIntoRejectsUnwritableDestination(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions are not enforced this way on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	st := newTestStore(t, true)
	dir := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	err := st.VacuumInto(context.Background(), filepath.Join(dir, "backup.db"))
	if err == nil {
		t.Fatal("VacuumInto succeeded in a read-only directory")
	}
}
