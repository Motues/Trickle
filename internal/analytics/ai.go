package analytics

import (
	"context"
	"fmt"
)

// AIBreakdown is one row of an AI traffic report dimension.
type AIBreakdown struct {
	Value    string  `json:"value"`
	Visits   int64   `json:"visits"`
	Visitors int64   `json:"visitors"`
	Share    float64 `json:"share"`
}

// AITotals are the headline numbers of the AI traffic report. Rates are ratios
// in [0,1]; duration is in seconds. Raw counters are included so every rate can
// be recomputed from the API response.
type AITotals struct {
	AIVisitors  int64   `json:"aiVisitors"`
	AIVisits    int64   `json:"aiVisits"`
	AllVisits   int64   `json:"allVisits"`
	AIBounces   int64   `json:"aiBounces"`
	AITotalTime int64   `json:"aiTotalTime"`
	Share       float64 `json:"shareOfVisits"`
	BounceRate  float64 `json:"bounceRate"`
	AvgDuration float64 `json:"avgDuration"`
}

// AISeriesPoint is one bucket of the AI visits trend.
type AISeriesPoint struct {
	T         int64 `json:"t"`
	Visits    int64 `json:"visits"`
	AllVisits int64 `json:"allVisits"`
}

// AITrafficResult is the AI traffic report payload.
type AITrafficResult struct {
	Range      RangeInfo       `json:"range"`
	Totals     AITotals        `json:"totals"`
	Series     []AISeriesPoint `json:"series"`
	Providers  []AIBreakdown   `json:"providers"`
	EntryPages []AIBreakdown   `json:"entryPages"`
	Channels   []AIBreakdown   `json:"channels"`
	Detections []AIBreakdown   `json:"detections"`
}

// AITrafficQuery tunes the report.
type AITrafficQuery struct {
	Limit int
}

const (
	defaultAITrafficLimit = 10
	maxAITrafficLimit     = 100
)

func aiVisitCTE(w *where, join string) string {
	return `WITH filtered AS (
			SELECT e.id, e.session_id, e.visit_id, e.created_at, e.event_type, e.url_path,
			       e.ai_provider, e.ai_channel, e.ai_detection
			FROM event e` + join + `
			WHERE ` + w.sql() + `
		),
		visit_rows AS (
			SELECT session_id, visit_id,
			       SUM(CASE WHEN event_type NOT IN (2, 5) THEN 1 ELSE 0 END) AS pv,
			       MIN(created_at) AS t0,
			       MAX(created_at) AS t1,
			       MAX(CASE WHEN event_type = 2 THEN 1 ELSE 0 END) AS has_custom,
			       MAX(ai_provider) AS ai_provider,
			       MAX(ai_channel) AS ai_channel,
			       MAX(ai_detection) AS ai_detection
			FROM filtered
			GROUP BY session_id, visit_id
		),
		entry AS (
			SELECT session_id, visit_id, url_path FROM (
				SELECT session_id, visit_id, url_path,
				       ROW_NUMBER() OVER (PARTITION BY session_id, visit_id ORDER BY created_at ASC, id ASC) AS rn
				FROM filtered
				WHERE event_type NOT IN (2, 5)
			) WHERE rn = 1
		),
		visits AS (
			SELECT v.*, COALESCE(NULLIF(en.url_path, ''), '(not set)') AS entry_path
			FROM visit_rows v
			JOIN entry en ON en.session_id = v.session_id AND en.visit_id = v.visit_id
			WHERE v.pv > 0
		)`
}

// AITraffic computes the AI traffic report for the filtered range. Every visit
// counts once; rates are derived from the same aggregates.
func (s *Service) AITraffic(ctx context.Context, q Query, aq AITrafficQuery) (*AITrafficResult, error) {
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	if aq.Limit <= 0 {
		aq.Limit = defaultAITrafficLimit
	}
	if aq.Limit > maxAITrafficLimit {
		aq.Limit = maxAITrafficLimit
	}
	base, needsSession, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	if search, args := eventSearchClause(q.Search); search != "" {
		base.add(search, args...)
	}
	join := joinSessionSQL(needsSession)
	cte := aiVisitCTE(base, join)

	s.noteQuery("ai")
	var totals AITotals
	totalsQuery := cte + `
		SELECT COALESCE(SUM(CASE WHEN ai_provider <> '' THEN 1 ELSE 0 END), 0),
		       COALESCE(COUNT(DISTINCT CASE WHEN ai_provider <> '' THEN session_id END), 0),
		       COUNT(*),
		       COALESCE(SUM(CASE WHEN ai_provider <> '' AND pv = 1 AND has_custom = 0 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN ai_provider <> '' THEN t1 - t0 ELSE 0 END), 0)
		FROM visits`
	if err := s.st.Reader().QueryRowContext(ctx, totalsQuery, base.args...).Scan(
		&totals.AIVisits, &totals.AIVisitors, &totals.AllVisits, &totals.AIBounces, &totals.AITotalTime,
	); err != nil {
		return nil, fmt.Errorf("analytics: ai totals: %w", err)
	}
	if totals.AllVisits > 0 {
		totals.Share = float64(totals.AIVisits) / float64(totals.AllVisits)
	}
	if totals.AIVisits > 0 {
		totals.BounceRate = float64(totals.AIBounces) / float64(totals.AIVisits)
		totals.AvgDuration = float64(totals.AITotalTime) / float64(totals.AIVisits)
	}

	result := &AITrafficResult{Range: q.RangeInfo(), Totals: totals}

	layout, err := newBucketLayout(q)
	if err != nil {
		return nil, err
	}
	bucketSQL, bucketArgs := layout.bucketExprFor("v.t0")
	seriesQuery := cte + `
		SELECT ` + bucketSQL + ` AS bucket,
		       COALESCE(SUM(CASE WHEN v.ai_provider <> '' THEN 1 ELSE 0 END), 0),
		       COUNT(*)
		FROM visits v
		GROUP BY bucket ORDER BY bucket`
	rows, err := s.st.Reader().QueryContext(ctx, seriesQuery, append(append([]any{}, base.args...), bucketArgs...)...)
	if err != nil {
		return nil, fmt.Errorf("analytics: ai series: %w", err)
	}
	points := make([]AISeriesPoint, len(layout.starts))
	for i, start := range layout.starts {
		points[i] = AISeriesPoint{T: start * 1000}
	}
	for rows.Next() {
		var idx, visits, allVisits int64
		if err := rows.Scan(&idx, &visits, &allVisits); err != nil {
			rows.Close()
			return nil, fmt.Errorf("analytics: scan ai series: %w", err)
		}
		if idx >= 0 && idx < int64(len(points)) {
			points[idx].Visits = visits
			points[idx].AllVisits = allVisits
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("analytics: ai series rows: %w", err)
	}
	rows.Close()
	result.Series = points

	breakdown := func(column string) ([]AIBreakdown, error) {
		query := cte + `
			SELECT ` + column + ` AS value, COUNT(*) AS visits, COUNT(DISTINCT v.session_id) AS visitors
			FROM visits v
			WHERE v.ai_provider <> ''
			GROUP BY value ORDER BY visits DESC, value ASC LIMIT ?`
		args := append(append([]any{}, base.args...), aq.Limit)
		rows, err := s.st.Reader().QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("analytics: ai breakdown %s: %w", column, err)
		}
		defer rows.Close()
		values := make([]AIBreakdown, 0, aq.Limit)
		for rows.Next() {
			var row AIBreakdown
			if err := rows.Scan(&row.Value, &row.Visits, &row.Visitors); err != nil {
				return nil, fmt.Errorf("analytics: scan ai breakdown: %w", err)
			}
			if totals.AIVisits > 0 {
				row.Share = float64(row.Visits) / float64(totals.AIVisits)
			}
			values = append(values, row)
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("analytics: ai breakdown rows: %w", err)
		}
		return values, nil
	}

	if result.Providers, err = breakdown("v.ai_provider"); err != nil {
		return nil, err
	}
	if result.EntryPages, err = breakdown("v.entry_path"); err != nil {
		return nil, err
	}
	if result.Channels, err = breakdown("v.ai_channel"); err != nil {
		return nil, err
	}
	if result.Detections, err = breakdown("v.ai_detection"); err != nil {
		return nil, err
	}
	return result, nil
}
