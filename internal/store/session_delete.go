package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SessionDeleteResult reports the rows removed by DeleteSession. All counts
// cover only the deleted session's data inside the target website.
type SessionDeleteResult struct {
	EventsDeleted       int64 `json:"eventsDeleted"`
	ErrorsDeleted       int64 `json:"errorsDeleted"`
	VisitSourcesDeleted int64 `json:"visitSourcesDeleted"`
	ErrorIssuesDeleted  int64 `json:"errorIssuesDeleted"`
}

// DeleteSession permanently removes one visitor session and every row tied to
// it: its events, browser errors, orphaned visit attribution, the session row
// itself, and error-issue statuses whose fingerprint no longer has any event.
// The delete is one transaction so a failure cannot leave half a visitor.
//
// Visit attribution is shared by visit_id: a row is removed only when no event
// from any other session still references that visit. Deleting one session
// never touches other sessions of the same distinct ID. UV and other analytics
// are computed live from the remaining rows, so they reflect the deletion
// immediately.
func (s *Store) DeleteSession(ctx context.Context, websiteID, sessionID string) (SessionDeleteResult, error) {
	if websiteID == "" || sessionID == "" {
		return SessionDeleteResult{}, fmt.Errorf("%w: website and session are required", ErrInvalid)
	}

	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return SessionDeleteResult{}, fmt.Errorf("store: delete session: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	err = tx.QueryRowContext(ctx,
		`SELECT 1 FROM session WHERE id = ? AND website_id = ?`, sessionID, websiteID,
	).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionDeleteResult{}, fmt.Errorf("%w: session %s", ErrNotFound, sessionID)
	}
	if err != nil {
		return SessionDeleteResult{}, fmt.Errorf("store: check session: %w", err)
	}

	visits, err := sessionVisits(ctx, tx, websiteID, sessionID)
	if err != nil {
		return SessionDeleteResult{}, err
	}

	var result SessionDeleteResult
	if result.ErrorsDeleted, err = execCount(ctx, tx,
		`DELETE FROM error_event WHERE website_id = ? AND session_id = ?`, websiteID, sessionID); err != nil {
		return SessionDeleteResult{}, fmt.Errorf("store: delete session errors: %w", err)
	}
	if result.EventsDeleted, err = execCount(ctx, tx,
		`DELETE FROM event WHERE website_id = ? AND session_id = ?`, websiteID, sessionID); err != nil {
		return SessionDeleteResult{}, fmt.Errorf("store: delete session events: %w", err)
	}

	for _, visitID := range visits {
		removed, err := execCount(ctx, tx,
			`DELETE FROM visit_source
			 WHERE website_id = ? AND visit_id = ?
			   AND NOT EXISTS (
			       SELECT 1 FROM event e
			       WHERE e.website_id = visit_source.website_id AND e.visit_id = visit_source.visit_id
			   )`, websiteID, visitID)
		if err != nil {
			return SessionDeleteResult{}, fmt.Errorf("store: delete session visit sources: %w", err)
		}
		result.VisitSourcesDeleted += removed
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM session WHERE id = ? AND website_id = ?`, sessionID, websiteID,
	); err != nil {
		return SessionDeleteResult{}, fmt.Errorf("store: delete session row: %w", err)
	}

	// Only issues that lost their last error occurrence are removed; resolved or
	// ignored statuses for fingerprints with other occurrences are preserved.
	if result.ErrorIssuesDeleted, err = execCount(ctx, tx,
		`DELETE FROM error_issue
		 WHERE website_id = ?
		   AND NOT EXISTS (
		       SELECT 1 FROM error_event e
		       WHERE e.website_id = error_issue.website_id
		         AND e.fingerprint = error_issue.fingerprint
		   )`, websiteID); err != nil {
		return SessionDeleteResult{}, fmt.Errorf("store: prune session error issues: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return SessionDeleteResult{}, fmt.Errorf("store: delete session commit: %w", err)
	}
	return result, nil
}

func sessionVisits(ctx context.Context, tx *sql.Tx, websiteID, sessionID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT visit_id FROM event WHERE website_id = ? AND session_id = ?
		 UNION
		 SELECT visit_id FROM error_event WHERE website_id = ? AND session_id = ?`,
		websiteID, sessionID, websiteID, sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list session visits: %w", err)
	}
	defer rows.Close()
	var visits []string
	for rows.Next() {
		var visitID string
		if err := rows.Scan(&visitID); err != nil {
			return nil, fmt.Errorf("store: scan session visit: %w", err)
		}
		if visitID != "" {
			visits = append(visits, visitID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: session visits: %w", err)
	}
	return visits, nil
}

func execCount(ctx context.Context, tx *sql.Tx, query string, args ...any) (int64, error) {
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return n, nil
}
