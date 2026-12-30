package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Error issue triage statuses. A fingerprint without an error_issue row is
// treated as unresolved by readers.
const (
	ErrorStatusUnresolved = "unresolved"
	ErrorStatusResolved   = "resolved"
	ErrorStatusIgnored    = "ignored"
)

const maxErrorFingerprintBytes = 128

// ValidErrorStatus reports whether status is one of the stored issue statuses.
func ValidErrorStatus(status string) bool {
	switch status {
	case ErrorStatusUnresolved, ErrorStatusResolved, ErrorStatusIgnored:
		return true
	default:
		return false
	}
}

// ValidErrorFingerprint reports whether fingerprint is non-empty and fits the
// limit shared by the error detail and issue status endpoints.
func ValidErrorFingerprint(fingerprint string) bool {
	return fingerprint != "" && len(fingerprint) <= maxErrorFingerprintBytes
}

// ErrorEvent is one scrubbed browser exception. Tags is a JSON object string.
type ErrorEvent struct {
	ID          int64  `json:"id"`
	WebsiteID   string `json:"websiteId"`
	SessionID   string `json:"sessionId"`
	VisitID     string `json:"visitId"`
	CreatedAt   int64  `json:"createdAt"`
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
	Message     string `json:"message"`
	Stack       string `json:"stack"`
	PagePath    string `json:"page"`
	Release     string `json:"release"`
	Environment string `json:"environment"`
	Browser     string `json:"browser"`
	OS          string `json:"os"`
	Device      string `json:"device"`
	Country     string `json:"country"`
	Handled     bool   `json:"handled"`
	Tags        string `json:"tags"`
	EventKey    string `json:"-"`
}

// InsertErrorEvent inserts one error event and reports whether it was new.
// A duplicate event_key for the same website (a tracker retry) is ignored.
// A newly inserted fingerprint also gets an unresolved issue row; an existing
// row is never overwritten, so resolved/ignored decisions survive new events.
func (s *Store) InsertErrorEvent(ctx context.Context, event ErrorEvent) (bool, error) {
	if event.WebsiteID == "" || event.SessionID == "" {
		return false, fmt.Errorf("%w: error event requires website and session", ErrInvalid)
	}
	if event.CreatedAt == 0 {
		event.CreatedAt = nowUnix()
	}
	if event.Name == "" {
		event.Name = "Error"
	}
	if event.Fingerprint == "" {
		return false, fmt.Errorf("%w: error event requires fingerprint", ErrInvalid)
	}
	if event.Stack == "" {
		event.Stack = ""
	}
	if event.Tags == "" {
		event.Tags = "{}"
	}
	handled := 0
	if event.Handled {
		handled = 1
	}
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("store: insert error event: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO error_event
			(website_id, session_id, visit_id, created_at, fingerprint, name, message,
			 stack, page_path, release, environment, browser, os, device, country,
			 handled, tags, event_key)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.WebsiteID, event.SessionID, event.VisitID, event.CreatedAt, event.Fingerprint,
		event.Name, event.Message, event.Stack, event.PagePath, event.Release, event.Environment,
		event.Browser, event.OS, event.Device, event.Country, handled, event.Tags, event.EventKey,
	)
	if err != nil {
		return false, fmt.Errorf("store: insert error event: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: insert error event: %w", err)
	}
	if affected > 0 {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO error_issue (website_id, fingerprint, status, updated_at)
			 VALUES (?, ?, ?, ?)`,
			event.WebsiteID, event.Fingerprint, ErrorStatusUnresolved, nowUnix(),
		); err != nil {
			return false, fmt.Errorf("store: insert error issue: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("store: insert error event commit: %w", err)
	}
	return affected > 0, nil
}

// DeleteErrorsBefore deletes at most limit error events older than cutoff.
func (s *Store) DeleteErrorsBefore(ctx context.Context, cutoff int64, limit int) (int64, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("%w: batch limit must be positive", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`DELETE FROM error_event WHERE id IN (
			SELECT id FROM error_event WHERE created_at < ? ORDER BY created_at, id LIMIT ?
		)`,
		cutoff, limit,
	)
	if err != nil {
		return 0, fmt.Errorf("store: delete expired error events: %w", err)
	}
	removed, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: delete expired error events: %w", err)
	}
	return removed, nil
}

// ErrorFingerprintExists reports whether the website has at least one stored
// error event for the fingerprint, regardless of its age.
func (s *Store) ErrorFingerprintExists(ctx context.Context, websiteID, fingerprint string) (bool, error) {
	if websiteID == "" || fingerprint == "" {
		return false, fmt.Errorf("%w: website and fingerprint are required", ErrInvalid)
	}
	var exists int
	err := s.r.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM error_event WHERE website_id = ? AND fingerprint = ?)`,
		websiteID, fingerprint,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("store: check error fingerprint: %w", err)
	}
	return exists != 0, nil
}

// UpdateErrorIssue atomically inserts or updates the triage status of one
// website fingerprint and returns its updated_at in unix seconds.
func (s *Store) UpdateErrorIssue(ctx context.Context, websiteID, fingerprint, status string) (int64, error) {
	if websiteID == "" {
		return 0, fmt.Errorf("%w: error issue requires website", ErrInvalid)
	}
	if !ValidErrorFingerprint(fingerprint) {
		return 0, fmt.Errorf("%w: invalid error fingerprint", ErrInvalid)
	}
	if !ValidErrorStatus(status) {
		return 0, fmt.Errorf("%w: unknown error status %q", ErrInvalid, status)
	}
	updatedAt := nowUnix()
	_, err := s.w.ExecContext(ctx,
		`INSERT INTO error_issue (website_id, fingerprint, status, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (website_id, fingerprint) DO UPDATE SET
		     status = excluded.status, updated_at = excluded.updated_at`,
		websiteID, fingerprint, status, updatedAt,
	)
	if err != nil {
		return 0, fmt.Errorf("store: update error issue: %w", err)
	}
	return updatedAt, nil
}

// DeleteOrphanErrorIssues removes issue rows whose fingerprint no longer has
// any error event. It is called after error retention deletes old events.
func (s *Store) DeleteOrphanErrorIssues(ctx context.Context) (int64, error) {
	res, err := s.w.ExecContext(ctx,
		`DELETE FROM error_issue
		 WHERE NOT EXISTS (
		     SELECT 1 FROM error_event e
		     WHERE e.website_id = error_issue.website_id
		       AND e.fingerprint = error_issue.fingerprint
		 )`)
	if err != nil {
		return 0, fmt.Errorf("store: delete orphan error issues: %w", err)
	}
	removed, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: delete orphan error issues: %w", err)
	}
	return removed, nil
}

// CountErrorEvents returns how many error events a website has.
func (s *Store) CountErrorEvents(ctx context.Context, websiteID string) (int64, error) {
	var count int64
	err := s.r.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_event WHERE website_id = ?`, websiteID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("store: count error events: %w", err)
	}
	return count, nil
}

// ErrorStatsSummary is used by diagnostics and tests; it reports the oldest and
// newest error timestamps for a website.
type ErrorStatsSummary struct {
	Count    int64
	OldestAt int64
	NewestAt int64
}

// ErrorStats returns error row counts and timestamps for a website.
func (s *Store) ErrorStats(ctx context.Context, websiteID string) (ErrorStatsSummary, error) {
	var summary ErrorStatsSummary
	var oldest, newest sql.NullInt64
	err := s.r.QueryRowContext(ctx,
		`SELECT COUNT(*), MIN(created_at), MAX(created_at) FROM error_event WHERE website_id = ?`,
		websiteID).Scan(&summary.Count, &oldest, &newest)
	if err != nil {
		return ErrorStatsSummary{}, fmt.Errorf("store: error stats: %w", err)
	}
	if oldest.Valid {
		summary.OldestAt = oldest.Int64
	}
	if newest.Valid {
		summary.NewestAt = newest.Int64
	}
	return summary, nil
}
