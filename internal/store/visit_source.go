package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// visitKey identifies the attribution bucket: a visit belongs to one website.
type visitKey struct {
	websiteID string
	visitID   string
}

// visitSource is the external referrer credited for a visit's events.
type visitSource struct {
	domain string
	path   string
}

// resolveVisitSources records the first external referrer seen for each visit
// and returns the attributed source for every event in the batch. The source
// is stored on the event as entry_referrer_* so later dashboard queries avoid
// a join while raw referrer columns keep their original meaning.
func resolveVisitSources(ctx context.Context, tx *sql.Tx, events []Event, now int64) ([]visitSource, error) {
	out := make([]visitSource, len(events))
	if len(events) == 0 {
		return out, nil
	}

	type candidate struct {
		key       visitKey
		domain    string
		path      string
		createdAt int64
		order     int
	}
	candidates := make([]candidate, 0, len(events))
	keys := make([]visitKey, 0, len(events))
	seen := make(map[visitKey]struct{}, len(events))
	for i, e := range events {
		key := visitKey{websiteID: e.WebsiteID, visitID: e.VisitID}
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			keys = append(keys, key)
		}
		if e.ReferrerDomain == "" {
			continue
		}
		createdAt := e.CreatedAt
		if createdAt == 0 {
			createdAt = now
		}
		candidates = append(candidates, candidate{
			key:       key,
			domain:    e.ReferrerDomain,
			path:      e.ReferrerPath,
			createdAt: createdAt,
			order:     i,
		})
	}

	// Earliest candidate first: ON CONFLICT DO NOTHING keeps the first source
	// for a visit and lets a later batch keep the visit's original source.
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].createdAt != candidates[j].createdAt {
			return candidates[i].createdAt < candidates[j].createdAt
		}
		return candidates[i].order < candidates[j].order
	})
	for start := 0; start < len(candidates); start += insertChunk {
		end := min(start+insertChunk, len(candidates))
		chunk := candidates[start:end]
		var b strings.Builder
		b.WriteString(`INSERT INTO visit_source
			(website_id, visit_id, referrer_domain, referrer_path, created_at) VALUES `)
		b.WriteString(placeholders(len(chunk), 5))
		b.WriteString(` ON CONFLICT (website_id, visit_id) DO NOTHING`)
		args := make([]any, 0, len(chunk)*5)
		for _, c := range chunk {
			args = append(args, c.key.websiteID, c.key.visitID, c.domain, c.path, c.createdAt)
		}
		if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
			return nil, fmt.Errorf("store: insert visit sources: %w", err)
		}
	}

	sources := make(map[visitKey]visitSource, len(keys))
	const keyChunk = 400
	for start := 0; start < len(keys); start += keyChunk {
		end := min(start+keyChunk, len(keys))
		chunk := keys[start:end]
		var b strings.Builder
		b.WriteString(`WITH requested(website_id, visit_id) AS (VALUES `)
		for i := range chunk {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`(?, ?)`)
		}
		b.WriteString(`) SELECT vs.website_id, vs.visit_id, vs.referrer_domain, vs.referrer_path
			FROM visit_source vs
			JOIN requested r ON r.website_id = vs.website_id AND r.visit_id = vs.visit_id`)
		args := make([]any, 0, len(chunk)*2)
		for _, key := range chunk {
			args = append(args, key.websiteID, key.visitID)
		}
		rows, err := tx.QueryContext(ctx, b.String(), args...)
		if err != nil {
			return nil, fmt.Errorf("store: load visit sources: %w", err)
		}
		for rows.Next() {
			var websiteID, visitID string
			var source visitSource
			if err := rows.Scan(&websiteID, &visitID, &source.domain, &source.path); err != nil {
				rows.Close()
				return nil, fmt.Errorf("store: scan visit source: %w", err)
			}
			sources[visitKey{websiteID: websiteID, visitID: visitID}] = source
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: visit source rows: %w", err)
		}
		rows.Close()
	}

	for i, e := range events {
		if source, ok := sources[visitKey{websiteID: e.WebsiteID, visitID: e.VisitID}]; ok {
			out[i] = source
		}
	}
	return out, nil
}
