package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// SavedSegment is a named, reusable analytics filter set. A nil WebsiteID
// marks a global segment available on every website.
type SavedSegment struct {
	ID        string   `json:"id"`
	WebsiteID *string  `json:"websiteId"`
	Name      string   `json:"name"`
	Filters   []string `json:"filters"`
	// Match is how Filters combine: "all" (AND, the legacy default) or "any" (OR).
	Match     string `json:"match"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// SavedSegmentInput creates a segment. WebsiteID is empty for a global segment.
type SavedSegmentInput struct {
	WebsiteID string
	Name      string
	Filters   []string
	Match     string
}

// SavedSegmentUpdate carries optional fields for a partial update.
type SavedSegmentUpdate struct {
	Name    *string
	Filters *[]string
	Match   *string
}

const (
	maxSegmentNameBytes = 100
	maxSegmentFilters   = 10
)

// normalizeMatch validates a saved filter combination mode. Empty defaults to
// "all" so callers that predate match modes keep their AND behaviour.
func normalizeMatch(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return "all", nil
	case "any":
		return "any", nil
	default:
		return "", fmt.Errorf("%w: match must be all or any", ErrInvalid)
	}
}

func normalizeSegmentInput(name string, filters []string) (string, []string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil, fmt.Errorf("%w: segment name is required", ErrInvalid)
	}
	if len(name) > maxSegmentNameBytes {
		return "", nil, fmt.Errorf("%w: segment name is longer than %d bytes", ErrInvalid, maxSegmentNameBytes)
	}
	if len(filters) > maxSegmentFilters {
		return "", nil, fmt.Errorf("%w: too many filters (max %d)", ErrInvalid, maxSegmentFilters)
	}
	out := make([]string, 0, len(filters))
	for _, filter := range filters {
		filter = strings.TrimSpace(filter)
		if filter == "" {
			return "", nil, fmt.Errorf("%w: empty segment filter", ErrInvalid)
		}
		if len(filter) > 600 {
			return "", nil, fmt.Errorf("%w: segment filter is too long", ErrInvalid)
		}
		out = append(out, filter)
	}
	return name, out, nil
}

const segmentColumns = `id, website_id, name, filters, match, created_at, updated_at`

type segmentScanner interface {
	Scan(dest ...any) error
}

func scanSegment(row segmentScanner) (*SavedSegment, error) {
	var (
		segment    SavedSegment
		websiteID  sql.NullString
		rawFilters string
	)
	if err := row.Scan(&segment.ID, &websiteID, &segment.Name, &rawFilters, &segment.Match, &segment.CreatedAt, &segment.UpdatedAt); err != nil {
		return nil, err
	}
	if segment.Match == "" {
		segment.Match = "all"
	}
	if websiteID.Valid {
		id := websiteID.String
		segment.WebsiteID = &id
	}
	if rawFilters == "" {
		rawFilters = "[]"
	}
	if err := json.Unmarshal([]byte(rawFilters), &segment.Filters); err != nil {
		return nil, fmt.Errorf("decode segment filters: %w", err)
	}
	if segment.Filters == nil {
		segment.Filters = []string{}
	}
	return &segment, nil
}

// ListSegments returns the segments visible on a website: its own segments
// plus every global segment, ordered by name.
func (s *Store) ListSegments(ctx context.Context, websiteID string) ([]SavedSegment, error) {
	query := `SELECT ` + segmentColumns + ` FROM saved_segment`
	var args []any
	if websiteID != "" {
		query += ` WHERE website_id = ? OR website_id IS NULL`
		args = append(args, websiteID)
	} else {
		query += ` WHERE website_id IS NULL`
	}
	query += ` ORDER BY (website_id IS NULL), lower(name), id`
	rows, err := s.r.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list segments: %w", err)
	}
	defer rows.Close()
	out := make([]SavedSegment, 0, 8)
	for rows.Next() {
		segment, err := scanSegment(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan segment: %w", err)
		}
		out = append(out, *segment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list segments: %w", err)
	}
	return out, nil
}

// GetSegment returns one saved segment by ID.
func (s *Store) GetSegment(ctx context.Context, id string) (*SavedSegment, error) {
	return s.getSegment(ctx, s.r, id)
}

func (s *Store) getSegment(ctx context.Context, q rowQuerier, id string) (*SavedSegment, error) {
	segment, err := scanSegment(q.QueryRowContext(ctx,
		`SELECT `+segmentColumns+` FROM saved_segment WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: segment %s", ErrNotFound, id)
		}
		return nil, fmt.Errorf("store: get segment: %w", err)
	}
	return segment, nil
}

// CreateSegment validates and inserts a site or global saved segment.
func (s *Store) CreateSegment(ctx context.Context, in SavedSegmentInput) (*SavedSegment, error) {
	websiteID := strings.TrimSpace(in.WebsiteID)
	name, filters, err := normalizeSegmentInput(in.Name, in.Filters)
	if err != nil {
		return nil, err
	}
	match, err := normalizeMatch(in.Match)
	if err != nil {
		return nil, err
	}
	if websiteID != "" {
		var exists int
		err := s.w.QueryRowContext(ctx,
			`SELECT 1 FROM website WHERE id = ? AND deleted_at IS NULL`, websiteID).Scan(&exists)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("%w: website %s", ErrNotFound, websiteID)
			}
			return nil, fmt.Errorf("store: check website for segment: %w", err)
		}
	}
	raw, err := json.Marshal(filters)
	if err != nil {
		return nil, fmt.Errorf("store: encode segment filters: %w", err)
	}
	now := nowUnix()
	segment := &SavedSegment{
		ID:        NewID(),
		Name:      name,
		Filters:   filters,
		Match:     match,
		CreatedAt: now,
		UpdatedAt: now,
	}
	var websiteArg any
	if websiteID != "" {
		id := websiteID
		segment.WebsiteID = &id
		websiteArg = websiteID
	}
	_, err = s.w.ExecContext(ctx,
		`INSERT INTO saved_segment (id, website_id, name, filters, match, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		segment.ID, websiteArg, segment.Name, string(raw), segment.Match, segment.CreatedAt, segment.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: a segment with that name already exists in this scope", ErrConflict)
		}
		return nil, fmt.Errorf("store: create segment: %w", err)
	}
	return segment, nil
}

// UpdateSegment renames and/or replaces the filters of a saved segment.
func (s *Store) UpdateSegment(ctx context.Context, id string, in SavedSegmentUpdate) (*SavedSegment, error) {
	segment, err := s.getSegment(ctx, s.w, id)
	if err != nil {
		return nil, err
	}
	sets := make([]string, 0, 3)
	args := make([]any, 0, 4)
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: segment name is required", ErrInvalid)
		}
		if len(name) > maxSegmentNameBytes {
			return nil, fmt.Errorf("%w: segment name is longer than %d bytes", ErrInvalid, maxSegmentNameBytes)
		}
		segment.Name = name
		sets = append(sets, "name = ?")
		args = append(args, name)
	}
	if in.Filters != nil {
		_, filters, err := normalizeSegmentInput(segment.Name, *in.Filters)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(filters)
		if err != nil {
			return nil, fmt.Errorf("store: encode segment filters: %w", err)
		}
		segment.Filters = filters
		sets = append(sets, "filters = ?")
		args = append(args, string(raw))
	}
	if in.Match != nil {
		match, err := normalizeMatch(*in.Match)
		if err != nil {
			return nil, err
		}
		segment.Match = match
		sets = append(sets, "match = ?")
		args = append(args, match)
	}
	if len(sets) == 0 {
		return segment, nil
	}
	segment.UpdatedAt = nowUnix()
	sets = append(sets, "updated_at = ?")
	args = append(args, segment.UpdatedAt, id)
	res, err := s.w.ExecContext(ctx,
		`UPDATE saved_segment SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: a segment with that name already exists in this scope", ErrConflict)
		}
		return nil, fmt.Errorf("store: update segment: %w", err)
	}
	if affected, err := res.RowsAffected(); err == nil && affected == 0 {
		return nil, fmt.Errorf("%w: segment %s", ErrNotFound, id)
	}
	return segment, nil
}

// DeleteSegment removes a saved segment. Missing segments return ErrNotFound.
func (s *Store) DeleteSegment(ctx context.Context, id string) error {
	res, err := s.w.ExecContext(ctx, `DELETE FROM saved_segment WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete segment: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete segment: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: segment %s", ErrNotFound, id)
	}
	return nil
}
