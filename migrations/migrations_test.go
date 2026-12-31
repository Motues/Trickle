package migrations

import (
	"io/fs"
	"strconv"
	"strings"
	"testing"
)

func TestMigrationFilesAreWellFormed(t *testing.T) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	seen := make(map[int64]string)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			t.Errorf("migration %q has no numeric_ prefix", entry.Name())
			continue
		}
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil || version <= 0 {
			t.Errorf("migration %q has invalid version prefix %q", entry.Name(), prefix)
			continue
		}
		if previous, dup := seen[version]; dup {
			t.Errorf("migrations %q and %q share version %d", previous, entry.Name(), version)
		}
		seen[version] = entry.Name()
		raw, err := fs.ReadFile(FS, entry.Name())
		if err != nil {
			t.Errorf("ReadFile(%q): %v", entry.Name(), err)
			continue
		}
		text := string(raw)
		if !strings.Contains(text, "-- +goose Up") || !strings.Contains(text, "-- +goose Down") {
			t.Errorf("migration %q must contain both goose Up and Down sections", entry.Name())
		}
	}
	if len(seen) == 0 {
		t.Fatal("no migration files embedded")
	}
	latest, err := LatestVersion()
	if err != nil {
		t.Fatalf("LatestVersion: %v", err)
	}
	var highest int64
	for version := range seen {
		if version > highest {
			highest = version
		}
	}
	if latest != highest {
		t.Fatalf("LatestVersion = %d, highest file = %d", latest, highest)
	}
	if latest != 20 {
		t.Fatalf("LatestVersion = %d, want 20 after the ad_click_ids and session_delete_index migrations", latest)
	}
}
