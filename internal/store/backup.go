package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/pressly/goose/v3"
)

// snapshotTimestamp is the UTC stamp embedded in pre-migration snapshot names.
// UTC keeps names sortable and unambiguous when the host timezone changes.
const snapshotTimestamp = "20060102-150405"

// snapshotName matches the files pruneMigrationBackups is allowed to delete:
// <database file>.pre-migrate-<schema version>-<UTC stamp>[-<collision>].bak
// They live next to the database so a restore needs no extra configuration.
func snapshotPattern(base string) *regexp.Regexp {
	return regexp.MustCompile(`^` + regexp.QuoteMeta(base) +
		`\.pre-migrate-(\d+)-(\d{8}-\d{6})(?:-(\d+))?\.bak$`)
}

func (s *Store) logger() *slog.Logger {
	if s.opts.Logger != nil {
		return s.opts.Logger
	}
	return slog.Default()
}

func (s *Store) clock() time.Time {
	if s.opts.Now != nil {
		return s.opts.Now()
	}
	return time.Now()
}

// backupBeforeMigrate snapshots an existing database that is about to gain a
// schema version. It is a no-op for new databases and up-to-date databases, so
// restarts and first starts never accumulate snapshots. A failure is returned
// to the caller, which aborts the migration: upgrading without the safety net
// the operator asked for is worse than refusing to start.
func (s *Store) backupBeforeMigrate(ctx context.Context) error {
	pending, version, err := s.pendingMigrations(ctx)
	if err != nil {
		return fmt.Errorf("store: inspect pending migrations: %w", err)
	}
	if !pending {
		return nil
	}

	target := s.nextSnapshotPath(version)
	if err := s.VacuumInto(ctx, target); err != nil {
		return fmt.Errorf("store: pre-migration backup to %s failed (upgrade aborted): %w", target, err)
	}
	s.logger().Info("pre-migration snapshot created", "path", target, "fromVersion", version)

	if err := s.pruneMigrationBackups(s.opts.MigrateBackupKeep); err != nil {
		s.logger().Warn("prune pre-migration snapshots", "err", err)
	}
	return nil
}

// pendingMigrations reports whether an existing schema would be upgraded. A
// database without goose_db_version, or one that was rolled all the way back
// to version 0, is treated as empty rather than as an upgrade.
func (s *Store) pendingMigrations(ctx context.Context) (bool, int64, error) {
	var exists int
	if err := s.w.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'goose_db_version'`,
	).Scan(&exists); err != nil {
		return false, 0, err
	}
	if exists == 0 {
		return false, 0, nil
	}

	var version int64
	if err := s.w.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version`,
	).Scan(&version); err != nil {
		return false, 0, fmt.Errorf("read schema version: %w", err)
	}
	if version <= 0 {
		return false, 0, nil
	}

	pending, err := goose.CollectMigrations(".", version, goose.MaxVersion)
	if errors.Is(err, goose.ErrNoMigrationFiles) {
		return false, version, nil
	}
	if err != nil {
		return false, 0, err
	}
	return len(pending) > 0, version, nil
}

// nextSnapshotPath picks the snapshot name for version. It starts from the
// documented <db>.pre-migrate-<version>-<stamp>.bak form and appends -1, -2, ...
// only when a previous snapshot already took that second. Non-regular entries
// (for example a directory planted at the target) are returned as-is so
// VacuumInto reports the conflict instead of silently skipping the snapshot.
func (s *Store) nextSnapshotPath(version int64) string {
	dir := filepath.Dir(s.path)
	base := filepath.Base(s.path)
	stamp := s.clock().UTC().Format(snapshotTimestamp)
	prefix := fmt.Sprintf("%s.pre-migrate-%d-%s", base, version, stamp)
	for n := 0; ; n++ {
		name := prefix
		if n > 0 {
			name += "-" + strconv.Itoa(n)
		}
		name += ".bak"
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if err != nil {
			// Missing is the normal case; any other error (permission, I/O) is
			// left for VacuumInto to report with its full context.
			return path
		}
		if !info.Mode().IsRegular() {
			return path
		}
	}
}

// pruneMigrationBackups deletes the oldest pre-migration snapshots of this
// database, keeping the newest keep files. Regular backups and snapshots of
// other database files are never touched.
func (s *Store) pruneMigrationBackups(keep int) error {
	if keep <= 0 {
		keep = DefaultMigrateBackupKeep
	}
	dir := filepath.Dir(s.path)
	pattern := snapshotPattern(filepath.Base(s.path))

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	type snapshot struct {
		name  string
		stamp string
		seq   int
	}
	snapshots := make([]snapshot, 0, len(entries))
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		match := pattern.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		seq := 0
		if match[3] != "" {
			seq, _ = strconv.Atoi(match[3])
		}
		snapshots = append(snapshots, snapshot{name: entry.Name(), stamp: match[2], seq: seq})
	}
	if len(snapshots) <= keep {
		return nil
	}
	sort.Slice(snapshots, func(i, j int) bool {
		if snapshots[i].stamp != snapshots[j].stamp {
			return snapshots[i].stamp > snapshots[j].stamp
		}
		if snapshots[i].seq != snapshots[j].seq {
			return snapshots[i].seq > snapshots[j].seq
		}
		return snapshots[i].name > snapshots[j].name
	})

	var errs []error
	for _, old := range snapshots[keep:] {
		if err := os.Remove(filepath.Join(dir, old.name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove %s: %w", old.name, err))
		}
	}
	return errors.Join(errs...)
}
