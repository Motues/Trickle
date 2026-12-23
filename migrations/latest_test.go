package migrations

import "testing"

func TestLatestVersion(t *testing.T) {
	version, err := LatestVersion()
	if err != nil {
		t.Fatalf("LatestVersion: %v", err)
	}
	// The initial schema is version 1 and app_setting is version 2; later
	// migrations may raise the number.
	if version < 2 {
		t.Fatalf("LatestVersion = %d, want at least 2", version)
	}
}
