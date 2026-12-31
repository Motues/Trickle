package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ShareLink is a read-only public dashboard link. It is identified publicly by
// a random token whose SHA-256 hash is stored here; the plaintext token is
// never persisted. Filters is the canonical JSON array of field:op:value
// conditions applied to every public query.
type ShareLink struct {
	ID          string
	WebsiteID   string
	Name        string
	TokenHash   string
	TokenPrefix string
	Filters     []string
	// Match is how Filters combine: "all" (AND, the legacy default) or "any" (OR).
	Match string
	// IncludeAnnotations controls whether the website's annotations are exposed
	// on the public share dashboard. It is false by default.
	IncludeAnnotations bool
	PasswordHash       string
	// ExpiresAt is a unix millisecond timestamp (the API's expiresAt unit);
	// the other share timestamps are unix seconds like the rest of the schema.
	ExpiresAt  *int64
	CreatedAt  int64
	LastUsedAt *int64
	RevokedAt  *int64
}

// HasPassword reports whether the share requires a password unlock.
func (l *ShareLink) HasPassword() bool { return l != nil && l.PasswordHash != "" }

// Expired reports whether the share has an expiry that has passed at unix
// millisecond now. Revocation is reported separately through RevokedAt.
func (l *ShareLink) Expired(now int64) bool {
	return l != nil && l.ExpiresAt != nil && *l.ExpiresAt <= now
}

// ShareLinkInput carries the fields needed to create a share link. The caller
// generates the token, its prefix and the password hash (see internal/auth).
type ShareLinkInput struct {
	WebsiteID          string
	Name               string
	TokenHash          string
	TokenPrefix        string
	Filters            []string
	Match              string
	IncludeAnnotations bool
	PasswordHash       string
	ExpiresAt          *int64
}

// maxShareLinkFilters mirrors the HTTP API and analytics.Query limit.
const maxShareLinkFilters = 10

// shareLinkTouchInterval throttles last_used_at writes for a share to at most
// one per minute. The first successful use after creation is always recorded.
const shareLinkTouchInterval = int64(60)

// shareLinkColumns is the shared SELECT list so scans stay in sync.
const shareLinkColumns = `id, website_id, name, token_hash, token_prefix, filters,
	match, include_annotations,
	password_hash, expires_at, created_at, last_used_at, revoked_at`

type shareLinkScanner interface {
	Scan(dest ...any) error
}

func scanShareLink(row shareLinkScanner) (*ShareLink, error) {
	var (
		link       ShareLink
		rawFilters string
		password   sql.NullString
		expiresAt  sql.NullInt64
		lastUsedAt sql.NullInt64
		revokedAt  sql.NullInt64
	)
	if err := row.Scan(
		&link.ID, &link.WebsiteID, &link.Name, &link.TokenHash, &link.TokenPrefix,
		&rawFilters, &link.Match, &link.IncludeAnnotations, &password, &expiresAt, &link.CreatedAt, &lastUsedAt, &revokedAt,
	); err != nil {
		return nil, err
	}
	if rawFilters == "" {
		rawFilters = "[]"
	}
	if err := json.Unmarshal([]byte(rawFilters), &link.Filters); err != nil {
		return nil, fmt.Errorf("decode share filters: %w", err)
	}
	if link.Filters == nil {
		link.Filters = []string{}
	}
	if link.Match == "" {
		link.Match = "all"
	}
	if password.Valid {
		link.PasswordHash = password.String
	}
	if expiresAt.Valid {
		at := expiresAt.Int64
		link.ExpiresAt = &at
	}
	if lastUsedAt.Valid {
		at := lastUsedAt.Int64
		link.LastUsedAt = &at
	}
	if revokedAt.Valid {
		at := revokedAt.Int64
		link.RevokedAt = &at
	}
	return &link, nil
}

// CreateShareLink validates and inserts a share link. The website must exist
// and not be soft-deleted; missing websites report ErrNotFound.
func (s *Store) CreateShareLink(ctx context.Context, in ShareLinkInput) (*ShareLink, error) {
	in.WebsiteID = strings.TrimSpace(in.WebsiteID)
	in.Name = strings.TrimSpace(in.Name)
	in.TokenHash = strings.TrimSpace(in.TokenHash)
	in.TokenPrefix = strings.TrimSpace(in.TokenPrefix)

	if in.WebsiteID == "" {
		return nil, fmt.Errorf("%w: share link needs a website", ErrInvalid)
	}
	if in.Name == "" {
		return nil, fmt.Errorf("%w: share link name is required", ErrInvalid)
	}
	if len(in.Name) > 100 {
		return nil, fmt.Errorf("%w: share link name is longer than 100 characters", ErrInvalid)
	}
	if in.TokenHash == "" || len(in.TokenHash) > 128 {
		return nil, fmt.Errorf("%w: invalid share token hash", ErrInvalid)
	}
	if in.TokenPrefix == "" || len(in.TokenPrefix) > 64 {
		return nil, fmt.Errorf("%w: invalid share token prefix", ErrInvalid)
	}
	if len(in.Filters) > maxShareLinkFilters {
		return nil, fmt.Errorf("%w: too many filters (max %d)", ErrInvalid, maxShareLinkFilters)
	}
	match, err := normalizeMatch(in.Match)
	if err != nil {
		return nil, err
	}
	filters := in.Filters
	if filters == nil {
		filters = []string{}
	}
	for _, filter := range filters {
		if strings.TrimSpace(filter) == "" {
			return nil, fmt.Errorf("%w: empty share filter", ErrInvalid)
		}
	}
	rawFilters, err := json.Marshal(filters)
	if err != nil {
		return nil, fmt.Errorf("store: encode share filters: %w", err)
	}

	// Verify the website on the write connection so a soft-deleted site cannot
	// receive a new share and a missing one is a clear ErrNotFound.
	var exists int
	err = s.w.QueryRowContext(ctx,
		`SELECT 1 FROM website WHERE id = ? AND deleted_at IS NULL`, in.WebsiteID,
	).Scan(&exists)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: website %s", ErrNotFound, in.WebsiteID)
		}
		return nil, fmt.Errorf("store: check website for share: %w", err)
	}

	now := nowUnix()
	link := &ShareLink{
		ID:                 NewID(),
		WebsiteID:          in.WebsiteID,
		Name:               in.Name,
		TokenHash:          in.TokenHash,
		TokenPrefix:        in.TokenPrefix,
		Filters:            append([]string{}, filters...),
		Match:              match,
		IncludeAnnotations: in.IncludeAnnotations,
		PasswordHash:       in.PasswordHash,
		CreatedAt:          now,
	}
	if in.ExpiresAt != nil {
		at := *in.ExpiresAt
		link.ExpiresAt = &at
	}

	var password any
	if link.PasswordHash != "" {
		password = link.PasswordHash
	}
	var expiresAt any
	if link.ExpiresAt != nil {
		expiresAt = *link.ExpiresAt
	}

	_, err = s.w.ExecContext(ctx,
		`INSERT INTO share_link
			(id, website_id, name, token_hash, token_prefix, filters, match, include_annotations,
			 password_hash, expires_at, created_at, last_used_at, revoked_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL)`,
		link.ID, link.WebsiteID, link.Name, link.TokenHash, link.TokenPrefix,
		string(rawFilters), link.Match, link.IncludeAnnotations, password, expiresAt, link.CreatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: share token already exists", ErrConflict)
		}
		return nil, fmt.Errorf("store: create share link: %w", err)
	}
	return link, nil
}

// UpdateShareAnnotations toggles whether a share exposes website annotations.
// Revoked shares return ErrConflict; missing or foreign rows return ErrNotFound.
func (s *Store) UpdateShareAnnotations(ctx context.Context, websiteID, id string, include bool) (*ShareLink, error) {
	res, err := s.w.ExecContext(ctx,
		`UPDATE share_link SET include_annotations = ?
		 WHERE id = ? AND website_id = ? AND revoked_at IS NULL`,
		include, id, websiteID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: update share annotations: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("store: update share annotations: %w", err)
	}
	if affected == 0 {
		link, err := s.getShareLink(ctx, s.w, id)
		if err != nil {
			return nil, err
		}
		if link.WebsiteID != websiteID {
			return nil, fmt.Errorf("%w: share link %s", ErrNotFound, id)
		}
		return nil, fmt.Errorf("%w: share link is revoked", ErrConflict)
	}
	return s.getShareLink(ctx, s.w, id)
}

// GetShareLink returns one share link by ID. It reads through the read-only
// pool.
func (s *Store) GetShareLink(ctx context.Context, id string) (*ShareLink, error) {
	return s.getShareLink(ctx, s.r, id)
}

func (s *Store) getShareLink(ctx context.Context, q rowQuerier, id string) (*ShareLink, error) {
	link, err := scanShareLink(q.QueryRowContext(ctx,
		`SELECT `+shareLinkColumns+` FROM share_link WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: share link %s", ErrNotFound, id)
		}
		return nil, fmt.Errorf("store: get share link: %w", err)
	}
	return link, nil
}

// GetShareLinkByTokenHash returns the share link owning a token hash. A
// missing hash returns ErrNotFound; callers decide whether a revoked or expired
// row is still visible to the caller.
func (s *Store) GetShareLinkByTokenHash(ctx context.Context, tokenHash string) (*ShareLink, error) {
	if tokenHash == "" {
		return nil, fmt.Errorf("%w: empty share token hash", ErrInvalid)
	}
	link, err := scanShareLink(s.r.QueryRowContext(ctx,
		`SELECT `+shareLinkColumns+` FROM share_link WHERE token_hash = ?`, tokenHash))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: share link token", ErrNotFound)
		}
		return nil, fmt.Errorf("store: get share link by token: %w", err)
	}
	return link, nil
}

// ListShareLinks returns every share link of a website, newest first,
// including revoked and expired rows.
func (s *Store) ListShareLinks(ctx context.Context, websiteID string) ([]ShareLink, error) {
	rows, err := s.r.QueryContext(ctx,
		`SELECT `+shareLinkColumns+`
		 FROM share_link WHERE website_id = ? ORDER BY created_at DESC, id DESC`, websiteID)
	if err != nil {
		return nil, fmt.Errorf("store: list share links: %w", err)
	}
	defer rows.Close()

	links := make([]ShareLink, 0, 8)
	for rows.Next() {
		link, err := scanShareLink(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan share link: %w", err)
		}
		links = append(links, *link)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list share links: %w", err)
	}
	return links, nil
}

// RotateShareLink replaces the token hash and prefix of an active share. A
// revoked or expired share cannot be rotated: those states return ErrConflict
// with a descriptive message, missing or foreign rows return ErrNotFound. The
// old token stops resolving as soon as the update commits. now is unix
// milliseconds, matching ExpiresAt.
func (s *Store) RotateShareLink(ctx context.Context, websiteID, id, newTokenHash, newTokenPrefix string, now int64) (*ShareLink, error) {
	if newTokenHash == "" {
		return nil, fmt.Errorf("%w: invalid share token hash", ErrInvalid)
	}
	if newTokenPrefix == "" {
		return nil, fmt.Errorf("%w: invalid share token prefix", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`UPDATE share_link SET token_hash = ?, token_prefix = ?
		 WHERE id = ? AND website_id = ? AND revoked_at IS NULL
		   AND (expires_at IS NULL OR expires_at > ?)`,
		newTokenHash, newTokenPrefix, id, websiteID, now,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: share token already exists", ErrConflict)
		}
		return nil, fmt.Errorf("store: rotate share link: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("store: rotate share link: %w", err)
	}
	if affected == 0 {
		link, err := s.getShareLink(ctx, s.w, id)
		if err != nil {
			return nil, err
		}
		if link.WebsiteID != websiteID {
			return nil, fmt.Errorf("%w: share link %s", ErrNotFound, id)
		}
		if link.RevokedAt != nil {
			return nil, fmt.Errorf("%w: share link is revoked", ErrConflict)
		}
		return nil, fmt.Errorf("%w: share link is expired", ErrConflict)
	}
	return s.getShareLink(ctx, s.w, id)
}

// RevokeShareLink marks a share revoked at unix second at. Revoking an already
// revoked share succeeds idempotently; a missing or foreign row returns
// ErrNotFound.
func (s *Store) RevokeShareLink(ctx context.Context, websiteID, id string, at int64) error {
	res, err := s.w.ExecContext(ctx,
		`UPDATE share_link SET revoked_at = ?
		 WHERE id = ? AND website_id = ? AND revoked_at IS NULL`,
		at, id, websiteID,
	)
	if err != nil {
		return fmt.Errorf("store: revoke share link: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: revoke share link: %w", err)
	}
	if affected > 0 {
		return nil
	}
	link, err := s.getShareLink(ctx, s.w, id)
	if err != nil {
		return err
	}
	if link.WebsiteID != websiteID {
		return fmt.Errorf("%w: share link %s", ErrNotFound, id)
	}
	return nil
}

// TouchShareLink records a successful public use. Writes are throttled to one
// per shareLinkTouchInterval seconds to bound write amplification from polling
// public dashboards; the first use is always written.
func (s *Store) TouchShareLink(ctx context.Context, id string, at int64) error {
	if id == "" {
		return fmt.Errorf("%w: empty share link id", ErrInvalid)
	}
	_, err := s.w.ExecContext(ctx,
		`UPDATE share_link SET last_used_at = ?
		 WHERE id = ? AND revoked_at IS NULL
		   AND (last_used_at IS NULL OR last_used_at <= ?)`,
		at, id, at-shareLinkTouchInterval,
	)
	if err != nil {
		return fmt.Errorf("store: touch share link: %w", err)
	}
	return nil
}
