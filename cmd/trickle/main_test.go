package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/config"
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

func TestListWebsitesCLI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "list.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	live, err := st.CreateWebsite(ctx, "Live Site", "live.example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	trashed, err := st.CreateWebsite(ctx, "Trashed Site", "trash.example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if err := st.WriteBatch(ctx,
		[]store.Session{{ID: "s1", WebsiteID: live.ID, CreatedAt: 10}},
		[]store.Event{{WebsiteID: live.ID, SessionID: "s1", VisitID: "v1", URLPath: "/", CreatedAt: 10}},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := st.SoftDeleteWebsite(ctx, trashed.ID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}

	var text bytes.Buffer
	if err := listWebsitesCLI(ctx, st, false, &text); err != nil {
		t.Fatalf("listWebsitesCLI: %v", err)
	}
	for _, want := range []string{live.ID, "Live Site", "live.example.com", "deleted@", trashed.ID} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("table output missing %q:\n%s", want, text.String())
		}
	}

	var jsonOut bytes.Buffer
	if err := listWebsitesCLI(ctx, st, true, &jsonOut); err != nil {
		t.Fatalf("listWebsitesCLI JSON: %v", err)
	}
	var decoded struct {
		Websites []store.WebsiteUsage `json:"websites"`
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &decoded); err != nil {
		t.Fatalf("decode JSON list: %v\n%s", err, jsonOut.String())
	}
	if len(decoded.Websites) != 2 {
		t.Fatalf("websites = %+v, want 2", decoded.Websites)
	}
	byID := map[string]store.WebsiteUsage{}
	for _, w := range decoded.Websites {
		byID[w.ID] = w
	}
	if byID[live.ID].Events != 1 || byID[live.ID].Sessions != 1 || byID[live.ID].DeletedAt != nil {
		t.Errorf("live usage = %+v", byID[live.ID])
	}
	if byID[trashed.ID].DeletedAt == nil || byID[trashed.ID].Events != 0 {
		t.Errorf("trashed usage = %+v", byID[trashed.ID])
	}
}

func TestResetPasswordCLI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "reset.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	oldHash, _ := auth.HashPassword("old-password")
	user, err := st.CreateUser(ctx, "operator", oldHash, "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	now := time.Now().Unix()
	if err := st.CreateAuthSession(ctx, store.AuthSession{ID: "sess-1", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 3600}); err != nil {
		t.Fatalf("CreateAuthSession: %v", err)
	}

	var out bytes.Buffer
	if err := resetPasswordCLI(ctx, st, "operator", "", true, &out); err != nil {
		t.Fatalf("resetPasswordCLI generated: %v", err)
	}
	var payload struct {
		Username           string `json:"username"`
		Password           string `json:"password"`
		MustChangePassword bool   `json:"mustChangePassword"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode reset JSON: %v\n%s", err, out.String())
	}
	if payload.Username != "operator" || payload.Password == "" || !payload.MustChangePassword {
		t.Fatalf("generated reset payload = %+v", payload)
	}
	updated, err := st.GetUserByUsername(ctx, "operator")
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if !auth.VerifyPassword(updated.PasswordHash, payload.Password) || !updated.MustChangePassword {
		t.Fatalf("updated user did not accept generated password: %+v", updated)
	}
	session, err := st.GetAuthSession(ctx, "sess-1")
	if err != nil {
		t.Fatalf("GetAuthSession: %v", err)
	}
	if session.RevokedAt == nil {
		t.Fatal("reset password did not revoke existing sessions")
	}

	out.Reset()
	if err := resetPasswordCLI(ctx, st, "operator", "explicit-new-password", false, &out); err != nil {
		t.Fatalf("resetPasswordCLI explicit: %v", err)
	}
	if strings.Contains(out.String(), "\npassword=") {
		t.Errorf("explicit password was echoed: %q", out.String())
	}
	updated, err = st.GetUserByUsername(ctx, "operator")
	if err != nil {
		t.Fatalf("GetUserByUsername after explicit reset: %v", err)
	}
	if !auth.VerifyPassword(updated.PasswordHash, "explicit-new-password") || updated.MustChangePassword {
		t.Fatalf("explicit reset user = %+v", updated)
	}
	if err := resetPasswordCLI(ctx, st, "missing", "x", false, &out); err == nil {
		t.Fatal("resetPasswordCLI accepted a missing user")
	}
}

func TestResetTwoFactorCLI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "reset2fa.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	hash, _ := auth.HashPassword("old-password")
	user, err := st.CreateUser(ctx, "operator", hash, "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	now := time.Now().Unix()
	if err := st.UpsertPendingTOTP(ctx, user.ID, "cipher", now); err != nil {
		t.Fatalf("UpsertPendingTOTP: %v", err)
	}
	if err := st.EnableTOTP(ctx, user.ID, now, 1, []string{auth.HashRecoveryCode("AAAABBBBCCCCDDDD")}); err != nil {
		t.Fatalf("EnableTOTP: %v", err)
	}
	if err := st.CreateAuthSession(ctx, store.AuthSession{ID: "sess-2fa", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 3600}); err != nil {
		t.Fatalf("CreateAuthSession: %v", err)
	}
	if err := st.CreateAuthChallenge(ctx, store.AuthChallenge{ID: "challenge-2fa", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 300}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}

	var out bytes.Buffer
	if err := resetTwoFactorCLI(ctx, st, "operator", true, &out); err != nil {
		t.Fatalf("resetTwoFactorCLI: %v", err)
	}
	var payload struct {
		Username       string `json:"username"`
		TwoFactorReset bool   `json:"twoFactorReset"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("decode reset-2fa JSON: %v\n%s", err, out.String())
	}
	if payload.Username != "operator" || !payload.TwoFactorReset {
		t.Fatalf("reset-2fa payload = %+v", payload)
	}
	if _, err := st.GetUserTOTP(ctx, user.ID); err == nil {
		t.Fatal("reset-2fa did not remove the TOTP row")
	}
	if codes, err := st.ListUnusedRecoveryCodes(ctx, user.ID); err != nil || len(codes) != 0 {
		t.Fatalf("recovery codes after reset-2fa = %d, %v; want 0", len(codes), err)
	}
	if _, err := st.GetAuthChallenge(ctx, "challenge-2fa"); err == nil {
		t.Fatal("reset-2fa did not remove pending challenges")
	}
	session, err := st.GetAuthSession(ctx, "sess-2fa")
	if err != nil {
		t.Fatalf("GetAuthSession: %v", err)
	}
	if session.RevokedAt == nil {
		t.Fatal("reset-2fa did not revoke existing sessions")
	}

	out.Reset()
	if err := resetTwoFactorCLI(ctx, st, "operator", false, &out); err != nil {
		t.Fatalf("resetTwoFactorCLI text: %v", err)
	}
	if !strings.Contains(out.String(), "two_factor_reset=true") {
		t.Errorf("text output = %q", out.String())
	}
	if err := resetTwoFactorCLI(ctx, st, "missing", false, &out); err == nil {
		t.Fatal("resetTwoFactorCLI accepted a missing user")
	}
}

func TestPurgeWebsiteCLI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "purge.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Old", "old.example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if err := st.WriteBatch(ctx,
		[]store.Session{{ID: "s1", WebsiteID: site.ID, CreatedAt: 10}},
		[]store.Event{{WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", URLPath: "/", CreatedAt: 10}},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := st.SoftDeleteWebsite(ctx, site.ID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}

	var out bytes.Buffer
	if err := purgeWebsiteCLI(ctx, st, site.ID, false, false, &out); err == nil || !strings.Contains(err.Error(), "-yes") {
		t.Fatalf("unconfirmed purge error = %v, want -yes refusal", err)
	}
	if _, err := st.GetWebsite(ctx, site.ID); err == nil {
		t.Fatal("unconfirmed purge removed the live check row")
	}
	if err := purgeWebsiteCLI(ctx, st, site.ID, true, false, &out); err != nil {
		t.Fatalf("purgeWebsiteCLI: %v", err)
	}
	if !strings.Contains(out.String(), "events_deleted=1") || !strings.Contains(out.String(), "sessions_deleted=1") {
		t.Errorf("purge output = %q", out.String())
	}
	deleted, err := st.ListDeletedWebsites(ctx)
	if err != nil || len(deleted) != 0 {
		t.Fatalf("deleted websites after purge = %+v, %v", deleted, err)
	}
}

func TestCleanupCLI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "cleanup.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Cleanup", "cleanup.example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	now := time.Now()
	oldAt := now.AddDate(0, 0, -40).Unix()
	newAt := now.AddDate(0, 0, -1).Unix()
	if err := st.WriteBatch(ctx,
		[]store.Session{
			{ID: "old-s", WebsiteID: site.ID, CreatedAt: oldAt},
			{ID: "new-s", WebsiteID: site.ID, CreatedAt: newAt},
		},
		[]store.Event{
			{WebsiteID: site.ID, SessionID: "old-s", VisitID: "old-v", URLPath: "/old", CreatedAt: oldAt},
			{WebsiteID: site.ID, SessionID: "new-s", VisitID: "new-v", URLPath: "/new", CreatedAt: newAt},
		},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	var out bytes.Buffer
	cfg := config.Config{RetentionDays: 30}
	if err := cleanupCLI(ctx, st, cfg, quietTestLogger(), false, &out); err != nil {
		t.Fatalf("cleanupCLI: %v", err)
	}
	if !strings.Contains(out.String(), "events_deleted=1") || !strings.Contains(out.String(), "sessions_deleted=1") {
		t.Errorf("cleanup output = %q", out.String())
	}
	if n, err := st.CountEvents(ctx, site.ID); err != nil || n != 1 {
		t.Fatalf("events after cleanup = %d, %v; want 1", n, err)
	}
	if err := cleanupCLI(ctx, st, config.Config{RetentionDays: 0}, quietTestLogger(), false, &out); err == nil {
		t.Fatal("cleanupCLI accepted disabled retention")
	}
}

func TestVerifyDatabaseCLI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "verify.db")
	st, err := store.Open(path, store.DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	var out bytes.Buffer
	if err := verifyDatabaseFile(context.Background(), path, false, &out); err != nil {
		t.Fatalf("verifyDatabaseFile: %v", err)
	}
	if !strings.Contains(out.String(), "database ok") || !strings.Contains(out.String(), "schema version 20") {
		t.Errorf("verify output = %q", out.String())
	}
	out.Reset()
	if err := verifyDatabaseFile(context.Background(), path, true, &out); err != nil {
		t.Fatalf("verifyDatabaseFile JSON: %v", err)
	}
	var payload verifyResult
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil || !payload.OK || payload.SchemaVersion != 20 {
		t.Fatalf("verify JSON = %+v, %v (%s)", payload, err, out.String())
	}
	if err := verifyDatabaseFile(context.Background(), filepath.Join(dir, "missing.db"), false, &out); err == nil {
		t.Fatal("verify accepted a missing database")
	}
	corrupt := filepath.Join(dir, "corrupt.db")
	if err := os.WriteFile(corrupt, []byte("not sqlite"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := verifyDatabaseFile(context.Background(), corrupt, false, &out); err == nil {
		t.Fatal("verify accepted a corrupt database")
	}
}
