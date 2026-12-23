package store

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectReadOnly(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "inspect.db")
	st, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	wantVersion, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}
	info, err := InspectReadOnly(ctx, path)
	if err != nil {
		t.Fatalf("InspectReadOnly: %v", err)
	}
	if info.SchemaVersion != wantVersion {
		t.Errorf("SchemaVersion = %d, want %d", info.SchemaVersion, wantVersion)
	}
	if info.Integrity != "ok" {
		t.Errorf("Integrity = %q, want ok", info.Integrity)
	}
	if info.IntegrityErr != nil {
		t.Errorf("IntegrityErr = %v", info.IntegrityErr)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Errorf("InspectReadOnly modified the database: %s/%d -> %s/%d",
			before.ModTime(), before.Size(), after.ModTime(), after.Size())
	}
}

func TestInspectReadOnlyDoesNotCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.db")
	if _, err := InspectReadOnly(context.Background(), path); err == nil {
		t.Fatal("InspectReadOnly succeeded on a missing database")
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("InspectReadOnly created the database (stat err = %v)", err)
	}
}

func TestInspectReadOnlyCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corrupt.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("not a sqlite database ", 64)), 0o600); err != nil {
		t.Fatalf("write corrupt db: %v", err)
	}
	info, err := InspectReadOnly(context.Background(), path)
	if err == nil && info.IntegrityErr == nil && info.Integrity == "ok" {
		t.Fatalf("InspectReadOnly accepted a corrupt database: %+v", info)
	}
}

// TestInspectReadOnlyWhileOpen covers the case where a server is running: the
// WAL and SHM sidecars already exist, so the inspection must read through them
// without adding files or touching the main database.
func TestInspectReadOnlyWhileOpen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")
	st, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	if _, err := st.Writer().ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES ('k', 'v', 1)`); err != nil {
		t.Fatalf("write setting: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}
	beforeEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir before: %v", err)
	}

	info, err := InspectReadOnly(ctx, path)
	if err != nil {
		t.Fatalf("InspectReadOnly: %v", err)
	}
	if info.Integrity != "ok" {
		t.Errorf("Integrity = %q, want ok", info.Integrity)
	}
	if info.IntegrityErr != nil {
		t.Errorf("IntegrityErr = %v", info.IntegrityErr)
	}

	afterEntries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir after: %v", err)
	}
	if len(beforeEntries) != len(afterEntries) {
		t.Fatalf("file count changed: %d -> %d", len(beforeEntries), len(afterEntries))
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Errorf("main database changed: %s/%d -> %s/%d",
			before.ModTime(), before.Size(), after.ModTime(), after.Size())
	}
}
