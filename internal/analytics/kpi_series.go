package analytics

import (
	"context"
	"fmt"
)

// KpiSeriesPoint is one bucket of the five overview KPIs. Counts use the same
// definitions as Stats: only sessions/visits with at least one page view are
// counted, Bounces counts visits with exactly one page view and no custom
// event, and TotalTime is the sum of (last event - first event) per visit in
// seconds.
type KpiSeriesPoint struct {
	T         int64 `json:"t"`
	Pageviews int64 `json:"pageviews"`
	Visitors  int64 `json:"visitors"`
	Visits    int64 `json:"visits"`
	Bounces   int64 `json:"bounces"`
	TotalTime int64 `json:"totaltime"`
}

// kpiSeries returns the five KPI values for every bucket in q. It uses the
// same normalized query, filters, search and visit grouping as totals, but
// groups per bucket first so sparklines describe each bucket independently.
// No schema change is involved: the series is computed from events on read.
func (s *Service) kpiSeries(ctx context.Context, q Query) ([]KpiSeriesPoint, error) {
	s.noteQuery("kpiSeries")
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	layout, err := newBucketLayout(q)
	if err != nil {
		return nil, err
	}

	w, needsSession, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	if search, args := eventSearchClause(q.Search); search != "" {
		w.add(search, args...)
	}
	bucketSQL, bucketArgs := layout.bucketExpr()

	query := `WITH v AS (
			SELECT ` + bucketSQL + ` AS bucket, e.session_id, e.visit_id,
			       SUM(CASE WHEN e.event_type NOT IN (2, 5) THEN 1 ELSE 0 END) AS pv,
			       MIN(e.created_at) AS t0,
			       MAX(e.created_at) AS t1,
			       MAX(CASE WHEN e.event_type = 2 THEN 1 ELSE 0 END) AS has_custom
			FROM event e` + joinSessionSQL(needsSession) + `
			WHERE ` + w.sql() + `
			GROUP BY bucket, e.session_id, e.visit_id
		)
		SELECT bucket,
		       COALESCE(SUM(pv), 0),
		       COUNT(DISTINCT session_id),
		       COUNT(*),
		       COALESCE(SUM(CASE WHEN pv = 1 AND has_custom = 0 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(t1 - t0), 0)
		FROM v
		WHERE pv > 0
		GROUP BY bucket`
	args := append(append([]any{}, bucketArgs...), w.args...)
	rows, err := s.st.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("analytics: kpi series: %w", err)
	}
	defer rows.Close()

	points := make([]KpiSeriesPoint, len(layout.starts))
	for i, start := range layout.starts {
		points[i] = KpiSeriesPoint{T: start * 1000}
	}
	for rows.Next() {
		var idx int64
		var p KpiSeriesPoint
		if err := rows.Scan(&idx, &p.Pageviews, &p.Visitors, &p.Visits, &p.Bounces, &p.TotalTime); err != nil {
			return nil, fmt.Errorf("analytics: scan kpi series: %w", err)
		}
		if idx >= 0 && idx < int64(len(points)) {
			p.T = points[idx].T
			points[idx] = p
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: kpi series: %w", err)
	}
	return points, nil
}
