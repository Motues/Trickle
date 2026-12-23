package migrations

import (
	"fmt"
	"io/fs"
	"strconv"
	"strings"
)

// LatestVersion returns the highest numeric migration version embedded in FS.
// Goose names migrations with a monotonically increasing numeric prefix and
// records that number as version_id; readiness checks and `trickle -check`
// compare a database's schema version against this value.
func LatestVersion() (int64, error) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		return 0, fmt.Errorf("migrations: read embedded files: %w", err)
	}

	var (
		latest int64
		found  bool
	)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			continue
		}
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil || version <= 0 {
			continue
		}
		if !found || version > latest {
			latest = version
			found = true
		}
	}
	if !found {
		return 0, fmt.Errorf("migrations: no migration files embedded")
	}
	return latest, nil
}
