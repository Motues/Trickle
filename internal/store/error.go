package store

import (
	"context"
	"database/sql"
	"fmt"
)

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
	res, err := s.w.ExecContext(ctx,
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
