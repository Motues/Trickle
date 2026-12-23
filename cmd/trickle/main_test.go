package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Motues/trickle/internal/store"
)

func quietTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestValidateModes(t *testing.T) {
	tests := []struct {
		name    string
		flags   []modeFlag
		wantErr bool
	}{
		{name: "none", flags: []modeFlag{{name: "-backup", set: false}, {name: "-create-user", set: false}}},
		{name: "single", flags: []modeFlag{{name: "-backup", set: true}, {name: "-create-user", set: false}}},
		{name: "two", flags: []modeFlag{{name: "-backup", set: true}, {name: "-create-user", set: true}}, wantErr: true},
		{name: "three", flags: []modeFlag{{name: "-backup", set: true}, {name: "-migrate-down", set: true}, {name: "-create-website", set: true}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateModes(tt.flags...)
			if tt.wantErr && err == nil {
				t.Fatal("validateModes succeeded, want an error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("validateModes: %v", err)
			}
			if err != nil && !strings.Contains(err.Error(), "cannot be combined") {
				t.Errorf("error = %v, want a clear mutual-exclusion message", err)
			}
		})
	}
}

func TestBackupDatabaseWhileSourceIsOpen(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "data.db")
	src, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer src.Close()
	ctx := context.Background()
	site, err := src.CreateWebsite(ctx, "live", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if err := src.WriteBatch(ctx,
		[]store.Session{{ID: "s1", WebsiteID: site.ID, CreatedAt: 1000}},
		[]store.Event{{WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 1000}},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	dst := filepath.Join(dir, "backups", "snap.db")
	var out bytes.Buffer
	if err := backupDatabase(dbPath, dst, quietTestLogger(), &out); err != nil {
		t.Fatalf("backupDatabase: %v", err)
	}
	if !strings.Contains(out.String(), "backup written: "+dst) {
		t.Errorf("output = %q, want a clear backup written line", out.String())
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("stat backup: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("backup file is empty")
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("backup permissions = %o, want 600", perm)
	}

	// The source can keep writing after the snapshot; the backup must not see
	// the later event.
	if err := src.WriteBatch(ctx, nil, []store.Event{{WebsiteID: site.ID, SessionID: "s2", VisitID: "v2", CreatedAt: 2000}}); err != nil {
		t.Fatalf("WriteBatch after backup: %v", err)
	}

	backup, err := store.Open(dst, store.DefaultOptions())
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer backup.Close()
	if err := backup.IntegrityCheck(ctx); err != nil {
		t.Fatalf("backup integrity: %v", err)
	}
	if n, err := backup.CountEvents(ctx, site.ID); err != nil || n != 1 {
		t.Fatalf("backup events = %d, %v; want 1", n, err)
	}
	websites, err := backup.ListWebsites(ctx)
	if err != nil || len(websites) != 1 || websites[0].Name != "live" {
		t.Fatalf("backup websites = %+v, %v", websites, err)
	}
}

func TestBackupDatabaseErrors(t *testing.T) {
	dir := t.TempDir()
	quiet := quietTestLogger()

	// A missing source database must not be created by the backup command.
	missing := filepath.Join(dir, "missing.db")
	dst := filepath.Join(dir, "snap.db")
	var out bytes.Buffer
	err := backupDatabase(missing, dst, quiet, &out)
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing database error = %v, want does-not-exist", err)
	}
	if _, statErr := os.Stat(missing); !os.IsNotExist(statErr) {
		t.Errorf("backup created the missing database: %v", statErr)
	}
	if out.Len() != 0 {
		t.Errorf("output on failure = %q, want empty", out.String())
	}

	// An existing target is never overwritten.
	dbPath := filepath.Join(dir, "data.db")
	src, err := store.Open(dbPath, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer src.Close()
	if err := os.WriteFile(dst, []byte("keep me"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	err = backupDatabase(dbPath, dst, quiet, &out)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("existing target error = %v, want already-exists", err)
	}
	content, err := os.ReadFile(dst)
	if err != nil || string(content) != "keep me" {
		t.Fatalf("existing target changed: %q, %v", content, err)
	}

	// A directory in place of the database is rejected.
	dirDB := filepath.Join(dir, "is-a-dir")
	if err := os.Mkdir(dirDB, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if err := backupDatabase(dirDB, filepath.Join(dir, "other.db"), quiet, &out); err == nil {
		t.Fatal("backupDatabase accepted a directory as the database")
	}
}
