package analytics

import (
	"context"
	"fmt"
)

// Stats is the overview response.
type Stats struct {
	Totals
	// Comparison is null unless the caller asked for compare=prev.
	Comparison *Totals   `json:"comparison"`
	Range      RangeInfo `json:"range"`
}

// Stats computes the five headline metrics for the range, optionally alongside
// the immediately preceding period of equal length.
func (s *Service) Stats(ctx context.Context, q Query, compare bool) (*Stats, error) {
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}

	current, err := s.totals(ctx, q)
	if err != nil {
		return nil, err
	}

	out := &Stats{Totals: current, Range: q.RangeInfo()}
	if compare {
		duration := q.End - q.Start
		previous := q
		previous.Start = q.Start - duration
		previous.End = q.End - duration
		prev, err := s.totals(ctx, previous)
		if err != nil {
			return nil, err
		}
		out.Comparison = &prev
	}
	return out, nil
}

// totals runs the single-scan aggregate over the filtered events. Sessions with
// only custom events (pv = 0) are excluded from every headline metric.
func (s *Service) totals(ctx context.Context, q Query) (Totals, error) {
	s.noteQuery("stats")
	w, needsSession, err := q.baseWhere()
	if err != nil {
		return Totals{}, err
	}
	if search, args := eventSearchClause(q.Search); search != "" {
		w.add(search, args...)
	}

	query := `WITH v AS (
			SELECT e.session_id, e.visit_id,
			       SUM(CASE WHEN e.event_type NOT IN (2, 5) THEN 1 ELSE 0 END) AS pv,
			       MIN(e.created_at) AS t0,
			       MAX(e.created_at) AS t1,
			       MAX(CASE WHEN e.event_type = 2 THEN 1 ELSE 0 END) AS has_custom
			FROM event e` + joinSessionSQL(needsSession) + `
			WHERE ` + w.sql() + `
			GROUP BY e.session_id, e.visit_id
		)
		SELECT COALESCE(SUM(pv), 0),
		       COUNT(DISTINCT session_id),
		       COUNT(*),
		       COALESCE(SUM(CASE WHEN pv = 1 AND has_custom = 0 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(t1 - t0), 0)
		FROM v
		WHERE pv > 0`

	var t Totals
	err = s.st.Reader().QueryRowContext(ctx, query, w.args...).
		Scan(&t.Pageviews, &t.Visitors, &t.Visits, &t.Bounces, &t.TotalTime)
	if err != nil {
		return Totals{}, fmt.Errorf("analytics: stats: %w", err)
	}
	return t, nil
}
