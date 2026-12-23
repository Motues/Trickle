package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Annotation categories identify the kind of event marked on the timeline.
const (
	AnnotationDeployment = "deployment"
	AnnotationRelease    = "release"
	AnnotationMarketing  = "marketing"
	AnnotationOther      = "other"
)

// ValidAnnotationCategory reports whether category is one of the supported
// annotation kinds.
func ValidAnnotationCategory(category string) bool {
	switch category {
	case AnnotationDeployment, AnnotationRelease, AnnotationMarketing, AnnotationOther:
		return true
	default:
		return false
	}
}

// Annotation marks a deployment, release or campaign at a point in time. At is
// a unix second timestamp; API callers use milliseconds.
type Annotation struct {
	ID          string `json:"id"`
	WebsiteID   string `json:"websiteId"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Category    string `json:"category"`
	At          int64  `json:"at"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}

// AnnotationInput creates an annotation.
type AnnotationInput struct {
	WebsiteID   string
	Title       string
	Description string
	Category    string
	At          int64
}

// AnnotationUpdate carries optional fields for a partial update.
type AnnotationUpdate struct {
	Title       *string
	Description *string
	Category    *string
	At          *int64
}

const (
	maxAnnotationTitleBytes       = 200
	maxAnnotationDescriptionBytes = 2000
)

func normalizeAnnotation(title, description, category string) (string, string, string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", "", "", fmt.Errorf("%w: annotation title is required", ErrInvalid)
	}
	if len(title) > maxAnnotationTitleBytes {
		return "", "", "", fmt.Errorf("%w: annotation title is longer than %d bytes", ErrInvalid, maxAnnotationTitleBytes)
	}
	description = strings.TrimSpace(description)
	if len(description) > maxAnnotationDescriptionBytes {
		return "", "", "", fmt.Errorf("%w: annotation description is longer than %d bytes", ErrInvalid, maxAnnotationDescriptionBytes)
	}
	category = strings.ToLower(strings.TrimSpace(category))
	if category == "" {
		category = AnnotationOther
	}
	if !ValidAnnotationCategory(category) {
		return "", "", "", fmt.Errorf("%w: unknown annotation category %q", ErrInvalid, category)
	}
	return title, description, category, nil
}

const annotationColumns = `id, website_id, title, description, category, at, created_at, updated_at`

type annotationScanner interface {
	Scan(dest ...any) error
}

func scanAnnotation(row annotationScanner) (*Annotation, error) {
	var a Annotation
	if err := row.Scan(&a.ID, &a.WebsiteID, &a.Title, &a.Description, &a.Category, &a.At, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return nil, err
	}
	return &a, nil
}

// ListAnnotations returns annotations of a website. When from > 0 or to > 0,
// only annotations in [from, to) are returned (0 means unbounded on that side).
func (s *Store) ListAnnotations(ctx context.Context, websiteID string, from, to int64) ([]Annotation, error) {
	query := `SELECT ` + annotationColumns + ` FROM annotation WHERE website_id = ?`
	args := []any{websiteID}
	if from > 0 {
		query += ` AND at >= ?`
		args = append(args, from)
	}
	if to > 0 {
		query += ` AND at < ?`
		args = append(args, to)
	}
	query += ` ORDER BY at ASC, id ASC`
	rows, err := s.r.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list annotations: %w", err)
	}
	defer rows.Close()
	out := make([]Annotation, 0, 8)
	for rows.Next() {
		annotation, err := scanAnnotation(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan annotation: %w", err)
		}
		out = append(out, *annotation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list annotations: %w", err)
	}
	return out, nil
}

// GetAnnotation returns one annotation by ID.
func (s *Store) GetAnnotation(ctx context.Context, id string) (*Annotation, error) {
	return s.getAnnotation(ctx, s.r, id)
}

func (s *Store) getAnnotation(ctx context.Context, q rowQuerier, id string) (*Annotation, error) {
	annotation, err := scanAnnotation(q.QueryRowContext(ctx,
		`SELECT `+annotationColumns+` FROM annotation WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: annotation %s", ErrNotFound, id)
		}
		return nil, fmt.Errorf("store: get annotation: %w", err)
	}
	return annotation, nil
}

// CreateAnnotation validates and inserts an annotation for a live website.
func (s *Store) CreateAnnotation(ctx context.Context, in AnnotationInput) (*Annotation, error) {
	title, description, category, err := normalizeAnnotation(in.Title, in.Description, in.Category)
	if err != nil {
		return nil, err
	}
	if in.At <= 0 {
		return nil, fmt.Errorf("%w: annotation time is required", ErrInvalid)
	}
	var exists int
	err = s.w.QueryRowContext(ctx,
		`SELECT 1 FROM website WHERE id = ? AND deleted_at IS NULL`, in.WebsiteID).Scan(&exists)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: website %s", ErrNotFound, in.WebsiteID)
		}
		return nil, fmt.Errorf("store: check website for annotation: %w", err)
	}
	now := nowUnix()
	annotation := &Annotation{
		ID:          NewID(),
		WebsiteID:   in.WebsiteID,
		Title:       title,
		Description: description,
		Category:    category,
		At:          in.At,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	_, err = s.w.ExecContext(ctx,
		`INSERT INTO annotation (id, website_id, title, description, category, at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		annotation.ID, annotation.WebsiteID, annotation.Title, annotation.Description,
		annotation.Category, annotation.At, annotation.CreatedAt, annotation.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("store: create annotation: %w", err)
	}
	return annotation, nil
}

// UpdateAnnotation applies the non-nil fields to an annotation belonging to
// websiteID. A foreign or missing annotation returns ErrNotFound.
func (s *Store) UpdateAnnotation(ctx context.Context, websiteID, id string, in AnnotationUpdate) (*Annotation, error) {
	annotation, err := s.getAnnotation(ctx, s.w, id)
	if err != nil {
		return nil, err
	}
	if annotation.WebsiteID != websiteID {
		return nil, fmt.Errorf("%w: annotation %s", ErrNotFound, id)
	}
	title, description, category := annotation.Title, annotation.Description, annotation.Category
	if in.Title != nil {
		title = *in.Title
	}
	if in.Description != nil {
		description = *in.Description
	}
	if in.Category != nil {
		category = *in.Category
	}
	if in.Title != nil || in.Description != nil || in.Category != nil {
		title, description, category, err = normalizeAnnotation(title, description, category)
		if err != nil {
			return nil, err
		}
	}
	if in.At != nil {
		if *in.At <= 0 {
			return nil, fmt.Errorf("%w: annotation time is required", ErrInvalid)
		}
		annotation.At = *in.At
	}
	annotation.Title, annotation.Description, annotation.Category = title, description, category
	annotation.UpdatedAt = nowUnix()
	_, err = s.w.ExecContext(ctx,
		`UPDATE annotation SET title = ?, description = ?, category = ?, at = ?, updated_at = ?
		 WHERE id = ? AND website_id = ?`,
		annotation.Title, annotation.Description, annotation.Category, annotation.At,
		annotation.UpdatedAt, id, websiteID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: update annotation: %w", err)
	}
	return annotation, nil
}

// DeleteAnnotation removes an annotation belonging to websiteID. Missing or
// foreign rows return ErrNotFound.
func (s *Store) DeleteAnnotation(ctx context.Context, websiteID, id string) error {
	res, err := s.w.ExecContext(ctx,
		`DELETE FROM annotation WHERE id = ? AND website_id = ?`, id, websiteID)
	if err != nil {
		return fmt.Errorf("store: delete annotation: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete annotation: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: annotation %s", ErrNotFound, id)
	}
	return nil
}
