package selfcheck

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/store"
	"github.com/Motues/trickle/migrations"
)

func testConfig(dbPath string) config.Config {
	return config.Config{
		Addr:          ":3000",
		DBPath:        dbPath,
		Secret:        strings.Repeat("s", 32),
		LogLevel:      slog.LevelInfo,
		LogFormat:     config.LogFormatText,
		GeoIPEmbedded: false,
	}
}

func createMigratedDB(t *testing.T, path string) {
	t.Helper()
	st, err := store.Open(path, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}
}

func TestCheckValidDatabase(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.db")
	createMigratedDB(t, path)

	latest, err := migrations.LatestVersion()
	if err != nil {
		t.Fatalf("LatestVersion: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}

	var buf bytes.Buffer
	if err := check(context.Background(), testConfig(path), &buf); err != nil {
		t.Fatalf("check: %v\n%s", err, buf.String())
	}
	out := buf.String()
	for _, want := range []string{
		"OK    database: " + path + " (readable, read-only)",
		"OK    schema: version " + strconv.FormatInt(latest, 10) + " (latest)",
		"OK    integrity: ok",
		"OK    secret: configured (32 bytes)",
		"OK    self-check passed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "FAIL") {
		t.Errorf("unexpected failure:\n%s", out)
	}

	// The check must not modify the database or leave WAL/SHM files behind.
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Errorf("check modified the database: %s/%d -> %s/%d",
			before.ModTime(), before.Size(), after.ModTime(), after.Size())
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
			t.Errorf("check left %s behind (stat err = %v)", path+suffix, err)
		}
	}
}

func TestCheckMissingDatabaseIsFirstStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.db")
	var buf bytes.Buffer
	if err := check(context.Background(), testConfig(path), &buf); err != nil {
		t.Fatalf("check: %v\n%s", err, buf.String())
	}
	out := buf.String()
	for _, want := range []string{
		"WARN  database: " + path + " not found; it will be created and migrated on first start",
		"SKIP  schema: no database file yet",
		"SKIP  integrity: no database file yet",
		"self-check passed with",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("check created the database (stat err = %v)", err)
	}
}

func TestCheckShortSecretFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	createMigratedDB(t, path)
	cfg := testConfig(path)
	cfg.Secret = "too-short"

	var buf bytes.Buffer
	err := check(context.Background(), cfg, &buf)
	if err == nil {
		t.Fatalf("check accepted a short secret:\n%s", buf.String())
	}
	if out := buf.String(); !strings.Contains(out, "FAIL  secret: TRICKLE_SECRET is 9 bytes; at least 32 are required") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestCheckCorruptDatabaseFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corrupt.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("not a sqlite file ", 64)), 0o600); err != nil {
		t.Fatalf("write corrupt db: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read corrupt db: %v", err)
	}

	var buf bytes.Buffer
	err = check(context.Background(), testConfig(path), &buf)
	if err == nil {
		t.Fatalf("check accepted a corrupt database:\n%s", buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "FAIL  database: cannot read ") {
		t.Errorf("output missing database failure:\n%s", out)
	}
	if strings.Contains(out, "OK    database:") || strings.Contains(out, "OK    integrity:") {
		t.Errorf("corrupt database reported as healthy:\n%s", out)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("re-read corrupt db: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("check modified the corrupt database")
	}
}

func TestCheckNewerSchemaFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	st, err := store.Open(path, store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if _, err := st.Writer().Exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, 1)"); err != nil {
		_ = st.Close()
		t.Fatalf("insert future version: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}

	var buf bytes.Buffer
	err = check(context.Background(), testConfig(path), &buf)
	if err == nil {
		t.Fatalf("check accepted a newer schema:\n%s", buf.String())
	}
	if out := buf.String(); !strings.Contains(out, "FAIL  schema: version 9999 is newer than this binary supports") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestCheckPendingMigrationsWarn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.db")
	st, err := store.Open(path, store.Options{SkipMigrate: true})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}

	var buf bytes.Buffer
	if err := check(context.Background(), testConfig(path), &buf); err != nil {
		t.Fatalf("check: %v\n%s", err, buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "WARN  schema: version 0,") || !strings.Contains(out, "migration(s) pending") {
		t.Errorf("output missing pending migration warning:\n%s", out)
	}
	if strings.Contains(out, "FAIL") {
		t.Errorf("pending migrations must not fail the check:\n%s", out)
	}
}

func TestCheckWebAssets(t *testing.T) {
	var buf bytes.Buffer
	r := &reporter{out: &buf}

	checkWebAssets(nil, false, r)
	if r.warnings != 1 || r.failures != 0 {
		t.Fatalf("missing assets: warnings=%d failures=%d", r.warnings, r.failures)
	}

	assets := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html></html>")}}
	checkWebAssets(assets, true, r)
	if r.warnings != 1 || r.failures != 0 {
		t.Fatalf("present assets: warnings=%d failures=%d", r.warnings, r.failures)
	}
	if !strings.Contains(buf.String(), "OK    web assets: embedded dashboard found") {
		t.Errorf("output missing success line:\n%s", buf.String())
	}
}

func TestCheckGeoFallsBackToEmbedded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	createMigratedDB(t, path)
	cfg := testConfig(path)
	cfg.GeoIPDB = filepath.Join(t.TempDir(), "missing.mmdb")
	cfg.GeoIPEmbedded = true

	var buf bytes.Buffer
	if err := check(context.Background(), cfg, &buf); err != nil {
		t.Fatalf("check: %v\n%s", err, buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "WARN  geoip: configured database ") {
		t.Errorf("output missing configured geoip warning:\n%s", out)
	}
	if !strings.Contains(out, "OK    geoip: embedded country database") {
		t.Errorf("output missing embedded geoip fallback:\n%s", out)
	}
}

func TestRunReportsConfigFailure(t *testing.T) {
	t.Setenv("TRICKLE_LOG_FORMAT", "yaml")
	var buf bytes.Buffer
	err := Run(context.Background(), &buf, "", "")
	if err == nil {
		t.Fatalf("Run accepted an invalid configuration:\n%s", buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "FAIL  config:") || !strings.Contains(out, "TRICKLE_LOG_FORMAT") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestRunAppliesDBOverride(t *testing.T) {
	t.Setenv("TRICKLE_LOG_FORMAT", "")
	t.Setenv("TRICKLE_SECRET", "")
	path := filepath.Join(t.TempDir(), "override.db")

	var buf bytes.Buffer
	if err := Run(context.Background(), &buf, path, ""); err != nil {
		t.Fatalf("Run: %v\n%s", err, buf.String())
	}
	if out := buf.String(); !strings.Contains(out, "WARN  database: "+path+" not found") {
		t.Errorf("db override not applied:\n%s", out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("Run created the database (stat err = %v)", err)
	}
}
