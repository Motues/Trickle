package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// StorageStats is a point-in-time view of the analytics tables and the files
// that hold them. It is intentionally free of paths: the dashboard storage
// page shows sizes and age, not the server layout.
type StorageStats struct {
	DatabaseBytes int64 `json:"databaseBytes"`
	WALBytes      int64 `json:"walBytes"`
	Events        int64 `json:"events"`
	Sessions      int64 `json:"sessions"`
	// OldestEventAt and NewestEventAt are unix seconds; zero means no events.
	OldestEventAt int64 `json:"oldestEventAt"`
	NewestEventAt int64 `json:"newestEventAt"`
}

// StorageStats counts events and sessions and reports the database file sizes
// through the read pool, so it never waits for the single write connection.
func (s *Store) StorageStats(ctx context.Context) (StorageStats, error) {
	var stats StorageStats
	if err := s.r.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(MIN(created_at), 0), COALESCE(MAX(created_at), 0) FROM event`,
	).Scan(&stats.Events, &stats.OldestEventAt, &stats.NewestEventAt); err != nil {
		return StorageStats{}, fmt.Errorf("store: storage event stats: %w", err)
	}
	if err := s.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM session`).Scan(&stats.Sessions); err != nil {
		return StorageStats{}, fmt.Errorf("store: storage session stats: %w", err)
	}

	databaseBytes, err := fileSize(s.path)
	if err != nil {
		return StorageStats{}, fmt.Errorf("store: stat database: %w", err)
	}
	walBytes, err := fileSize(s.path + "-wal")
	if err != nil {
		return StorageStats{}, fmt.Errorf("store: stat wal: %w", err)
	}
	stats.DatabaseBytes = databaseBytes
	stats.WALBytes = walBytes
	return stats, nil
}

func fileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	return info.Size(), nil
}

// DeleteEventsBefore deletes at most limit events created before cutoff and
// returns how many rows were removed. Each call is one short autocommit
// statement, so the retention job can yield the single write connection to
// ingestion between batches.
func (s *Store) DeleteEventsBefore(ctx context.Context, cutoff int64, limit int) (int64, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("%w: batch limit must be positive", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`DELETE FROM event WHERE id IN (
			SELECT id FROM event WHERE created_at < ? ORDER BY created_at, id LIMIT ?
		)`,
		cutoff, limit,
	)
	if err != nil {
		return 0, fmt.Errorf("store: delete expired events: %w", err)
	}
	removed, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: delete expired events: %w", err)
	}
	// visit_source rows outlive their events unless pruned; deleting only the
	// empty ones keeps attribution rows that still back retained events.
	if removed > 0 {
		if _, err := s.w.ExecContext(ctx,
			`DELETE FROM visit_source WHERE NOT EXISTS (
				SELECT 1 FROM event e
				WHERE e.website_id = visit_source.website_id AND e.visit_id = visit_source.visit_id
			)`); err != nil {
			return removed, fmt.Errorf("store: prune visit sources: %w", err)
		}
	}
	return removed, nil
}

// DeleteSessionsBefore deletes at most limit sessions created before cutoff
// that are no longer referenced by any remaining event. A session that started
// before the cutoff but still has a newer event is kept so dashboard session
// detail keeps resolving; it becomes eligible once its last event ages out.
func (s *Store) DeleteSessionsBefore(ctx context.Context, cutoff int64, limit int) (int64, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("%w: batch limit must be positive", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`DELETE FROM session WHERE id IN (
			SELECT s.id FROM session s
			WHERE s.created_at < ?
			  AND NOT EXISTS (
				SELECT 1 FROM event e
				WHERE e.website_id = s.website_id AND e.session_id = s.id
			  )
			ORDER BY s.created_at, s.id
			LIMIT ?
		)`,
		cutoff, limit,
	)
	if err != nil {
		return 0, fmt.Errorf("store: delete expired sessions: %w", err)
	}
	removed, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: delete expired sessions: %w", err)
	}
	return removed, nil
}

// ReclaimSpace rebuilds the database with VACUUM and truncates the WAL so the
// file shrinks after large deletions. VACUUM needs an exclusive write lock and
// blocks the single write connection for its duration; callers treat it as a
// low-priority, thresholded maintenance step rather than running it after every
// cleanup. Readers on the query_only pool may briefly delay the final WAL
// truncation, but the transaction itself is safe alongside them.
func (s *Store) ReclaimSpace(ctx context.Context) error {
	if _, err := s.w.ExecContext(ctx, "VACUUM"); err != nil {
		return fmt.Errorf("store: vacuum: %w", err)
	}
	var busy, logFrames, checkpointed int
	if err := s.w.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("store: checkpoint after vacuum: %w", err)
	}
	return nil
}
