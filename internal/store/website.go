package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func nowUnix() int64 { return time.Now().Unix() }

// CreateWebsite validates and inserts a new tracked property. The returned
// website carries the generated ID that the tracking snippet must use.
func (s *Store) CreateWebsite(ctx context.Context, name, domain, timezone string) (*Website, error) {
	name = strings.TrimSpace(name)
	domain = strings.TrimSpace(domain)
	timezone = strings.TrimSpace(timezone)

	if name == "" {
		return nil, fmt.Errorf("%w: website name is required", ErrInvalid)
	}
	if len(name) > 100 {
		return nil, fmt.Errorf("%w: website name is longer than 100 characters", ErrInvalid)
	}
	if len(domain) > 500 {
		return nil, fmt.Errorf("%w: website domain is longer than 500 characters", ErrInvalid)
	}
	if timezone == "" {
		timezone = "UTC"
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return nil, fmt.Errorf("%w: unknown timezone %q", ErrInvalid, timezone)
	}

	now := nowUnix()
	w := &Website{
		ID:        NewID(),
		Name:      name,
		Domain:    domain,
		Timezone:  timezone,
		CreatedAt: now,
		UpdatedAt: now,
	}

	_, err := s.w.ExecContext(ctx,
		`INSERT INTO website (id, name, domain, timezone, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		w.ID, w.Name, w.Domain, w.Timezone, w.CreatedAt, w.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("store: create website: %w", err)
	}
	return w, nil
}

// rowQuerier is the subset of *sql.DB used by single-row lookups. It lets a
// method choose the write connection (for read-modify-write operations) or the
// read pool (for pure reads).
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// GetWebsite returns a live (not soft-deleted) website. It reads through the
// read-only pool.
func (s *Store) GetWebsite(ctx context.Context, id string) (*Website, error) {
	return s.getWebsite(ctx, s.r, id)
}

// getWebsite is GetWebsite on an explicit connection. UpdateWebsite passes the
// write connection so its read and update share the same writer.
func (s *Store) getWebsite(ctx context.Context, q rowQuerier, id string) (*Website, error) {
	row := q.QueryRowContext(ctx,
		`SELECT id, name, domain, timezone, created_at, updated_at, deleted_at
		 FROM website WHERE id = ? AND deleted_at IS NULL`, id)

	var w Website
	var deletedAt sql.NullInt64
	if err := row.Scan(&w.ID, &w.Name, &w.Domain, &w.Timezone, &w.CreatedAt, &w.UpdatedAt, &deletedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: website %s", ErrNotFound, id)
		}
		return nil, fmt.Errorf("store: get website: %w", err)
	}
	if deletedAt.Valid {
		w.DeletedAt = &deletedAt.Int64
	}
	return &w, nil
}

// ListWebsites returns every live website, newest first. It reads through the
// read-only pool.
func (s *Store) ListWebsites(ctx context.Context) ([]Website, error) {
	rows, err := s.r.QueryContext(ctx,
		`SELECT id, name, domain, timezone, created_at, updated_at
		 FROM website WHERE deleted_at IS NULL ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("store: list websites: %w", err)
	}
	defer rows.Close()

	websites := make([]Website, 0, 8)
	for rows.Next() {
		var w Website
		if err := rows.Scan(&w.ID, &w.Name, &w.Domain, &w.Timezone, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return nil, fmt.Errorf("store: scan website: %w", err)
		}
		websites = append(websites, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list websites: %w", err)
	}
	return websites, nil
}

// UpdateWebsite applies the non-nil fields and returns the updated website.
func (s *Store) UpdateWebsite(ctx context.Context, id string, in WebsiteUpdate) (*Website, error) {
	w, err := s.getWebsite(ctx, s.w, id)
	if err != nil {
		return nil, err
	}

	sets := make([]string, 0, 4)
	args := make([]any, 0, 5)

	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len(name) > 100 {
			return nil, fmt.Errorf("%w: invalid website name", ErrInvalid)
		}
		w.Name = name
		sets = append(sets, "name = ?")
		args = append(args, name)
	}
	if in.Domain != nil {
		domain := strings.TrimSpace(*in.Domain)
		if len(domain) > 500 {
			return nil, fmt.Errorf("%w: website domain is longer than 500 characters", ErrInvalid)
		}
		w.Domain = domain
		sets = append(sets, "domain = ?")
		args = append(args, domain)
	}
	if in.Timezone != nil {
		tz := strings.TrimSpace(*in.Timezone)
		if _, err := time.LoadLocation(tz); err != nil {
			return nil, fmt.Errorf("%w: unknown timezone %q", ErrInvalid, tz)
		}
		w.Timezone = tz
		sets = append(sets, "timezone = ?")
		args = append(args, tz)
	}

	if len(sets) == 0 {
		return w, nil
	}

	w.UpdatedAt = nowUnix()
	sets = append(sets, "updated_at = ?")
	args = append(args, w.UpdatedAt, id)

	res, err := s.w.ExecContext(ctx,
		`UPDATE website SET `+strings.Join(sets, ", ")+` WHERE id = ? AND deleted_at IS NULL`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("store: update website: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("store: update website: %w", err)
	}
	if affected == 0 {
		return nil, fmt.Errorf("%w: website %s", ErrNotFound, id)
	}
	return w, nil
}

// SoftDeleteWebsite hides a website. Events and sessions are kept so an
// accidental delete is recoverable; a purge job removes them later.
func (s *Store) SoftDeleteWebsite(ctx context.Context, id string) error {
	now := nowUnix()
	res, err := s.w.ExecContext(ctx,
		`UPDATE website SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		now, now, id,
	)
	if err != nil {
		return fmt.Errorf("store: delete website: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete website: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: website %s", ErrNotFound, id)
	}
	return nil
}

// ResetWebsiteData deletes every session and event of a website but keeps the
// website itself. It is the "reset analytics" action in settings.
func (s *Store) ResetWebsiteData(ctx context.Context, websiteID string) error {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: reset website data: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM event WHERE website_id = ?`, websiteID); err != nil {
		return fmt.Errorf("store: reset website events: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM session WHERE website_id = ?`, websiteID); err != nil {
		return fmt.Errorf("store: reset website sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: reset website data: %w", err)
	}
	return nil
}

// CountEvents returns how many events a website has. Handy for health checks
// and tests; dashboards use the analytics queries instead. It reads through the
// read-only pool.
func (s *Store) CountEvents(ctx context.Context, websiteID string) (int64, error) {
	var n int64
	if err := s.r.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM event WHERE website_id = ?`, websiteID,
	).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count events: %w", err)
	}
	return n, nil
}
