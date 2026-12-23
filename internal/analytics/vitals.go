package analytics

import (
	"context"
	"fmt"
)

// VitalMetric names one Core Web Vitals metric. The names double as the JSON
// keys and the event columns in SQLite.
type VitalMetric string

const (
	VitalLCP  VitalMetric = "lcp"
	VitalINP  VitalMetric = "inp"
	VitalCLS  VitalMetric = "cls"
	VitalFCP  VitalMetric = "fcp"
	VitalTTFB VitalMetric = "ttfb"
)

// VitalRating is the Core Web Vitals quality bucket for a metric's p75.
type VitalRating string

const (
	VitalGood             VitalRating = "good"
	VitalNeedsImprovement VitalRating = "needs-improvement"
	VitalPoor             VitalRating = "poor"
)

// vitalThresholds holds the Core Web Vitals thresholds. A value is good at or
// below good, poor strictly above poor, and needs-improvement in between.
// Units are the stored units: milliseconds for LCP/INP/FCP/TTFB, unitless for
// CLS.
var vitalThresholds = map[VitalMetric]struct{ good, poor float64 }{
	VitalLCP:  {good: 2500, poor: 4000},
	VitalINP:  {good: 200, poor: 500},
	VitalCLS:  {good: 0.10, poor: 0.25},
	VitalFCP:  {good: 1800, poor: 3000},
	VitalTTFB: {good: 800, poor: 1800},
}

// VitalStat is the p75 and sample count of one metric. P75 and Rating are null
// when Samples is zero.
type VitalStat struct {
	P75     *float64     `json:"p75"`
	Samples int64        `json:"samples"`
	Rating  *VitalRating `json:"rating"`
}

// VitalMetrics groups the five metrics in a fixed order.
type VitalMetrics struct {
	LCP  VitalStat `json:"lcp"`
	INP  VitalStat `json:"inp"`
	CLS  VitalStat `json:"cls"`
	FCP  VitalStat `json:"fcp"`
	TTFB VitalStat `json:"ttfb"`
}

// VitalGroup is one row of a dimension breakdown (page, device or browser).
// Samples counts performance events with at least one non-null metric, while
// each metric's own Samples counts that metric's independent non-null values.
type VitalGroup struct {
	Value   string       `json:"value"`
	Samples int64        `json:"samples"`
	Metrics VitalMetrics `json:"metrics"`
}

// VitalsResult is the Core Web Vitals panel response.
type VitalsResult struct {
	Range    RangeInfo    `json:"range"`
	Overall  VitalMetrics `json:"overall"`
	Pages    []VitalGroup `json:"pages"`
	Devices  []VitalGroup `json:"devices"`
	Browsers []VitalGroup `json:"browsers"`
}

// VitalsQuery tunes the performance panel. Zero values select the defaults.
type VitalsQuery struct {
	// PageLimit is the number of pages returned (default 10, max 50).
	PageLimit int
	// MinSamples hides pages with fewer performance samples (default 5).
	MinSamples int
}

const (
	defaultVitalsPageLimit  = 10
	maxVitalsPageLimit      = 50
	defaultVitalsMinSamples = 5
	maxVitalsMinSamples     = 1000
)

// vitalRating classifies a metric value using the Core Web Vitals thresholds.
func vitalRating(metric VitalMetric, value float64) VitalRating {
	threshold := vitalThresholds[metric]
	switch {
	case value <= threshold.good:
		return VitalGood
	case value > threshold.poor:
		return VitalPoor
	default:
		return VitalNeedsImprovement
	}
}

// vitalStat builds a populated stat. Samples is always positive here, so a
// rating is defined alongside the p75.
func vitalStat(metric VitalMetric, p75 float64, samples int64) VitalStat {
	rating := vitalRating(metric, p75)
	return VitalStat{P75: &p75, Samples: samples, Rating: &rating}
}

// set writes one metric into the fixed struct.
func (m *VitalMetrics) set(metric VitalMetric, stat VitalStat) {
	switch metric {
	case VitalLCP:
		m.LCP = stat
	case VitalINP:
		m.INP = stat
	case VitalCLS:
		m.CLS = stat
	case VitalFCP:
		m.FCP = stat
	case VitalTTFB:
		m.TTFB = stat
	}
}

// vitalEventFilter requires at least one non-null metric, so a performance
// event without any readings does not count as a page sample.
const vitalEventFilter = `(e.lcp IS NOT NULL OR e.inp IS NOT NULL OR e.cls IS NOT NULL OR e.fcp IS NOT NULL OR e.ttfb IS NOT NULL)`

// Vitals aggregates Core Web Vitals over performance events in the query range.
//
// p75 uses the nearest-rank method: for n non-null samples sorted ascending,
// the p75 is the value at the 1-based rank ceil(0.75 * n), i.e. the element at
// 0-based index ceil(0.75 * n) - 1. In SQLite integer arithmetic that rank is
// (3 * n + 3) / 4. Each metric has its own sample set, so an event missing LCP
// still contributes to the INP samples.
//
// Filters and search reuse Query, so the panels agree with the rest of the
// dashboard for a given range and filter set. Only performance events
// (event_type = 5) are read through the query-only pool.
func (s *Service) Vitals(ctx context.Context, q Query, vq VitalsQuery) (*VitalsResult, error) {
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	if vq.PageLimit <= 0 {
		vq.PageLimit = defaultVitalsPageLimit
	}
	if vq.PageLimit > maxVitalsPageLimit {
		vq.PageLimit = maxVitalsPageLimit
	}
	if vq.MinSamples <= 0 {
		vq.MinSamples = defaultVitalsMinSamples
	}
	if vq.MinSamples > maxVitalsMinSamples {
		vq.MinSamples = maxVitalsMinSamples
	}

	base, needsSession, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	base.add("e.event_type = ?", 5)
	if search, args := eventSearchClause(q.Search); search != "" {
		base.add(search, args...)
	}

	overall, err := s.vitalsOverall(ctx, base, joinSessionSQL(needsSession))
	if err != nil {
		return nil, err
	}

	pages, err := s.vitalsGroups(ctx, base, joinSessionSQL(needsSession),
		`COALESCE(NULLIF(e.url_path, ''), '(not set)')`, vq.MinSamples, vq.PageLimit)
	if err != nil {
		return nil, err
	}
	// Device and browser live on the session row, so those queries always join.
	devices, err := s.vitalsGroups(ctx, base, joinSessionSQL(true),
		`COALESCE(NULLIF(s.device, ''), '(not set)')`, 1, 0)
	if err != nil {
		return nil, err
	}
	browsers, err := s.vitalsGroups(ctx, base, joinSessionSQL(true),
		`COALESCE(NULLIF(s.browser, ''), '(not set)')`, 1, 0)
	if err != nil {
		return nil, err
	}

	return &VitalsResult{
		Range:    q.RangeInfo(),
		Overall:  overall,
		Pages:    pages,
		Devices:  devices,
		Browsers: browsers,
	}, nil
}

// vitalsOverall computes the p75/sample count of every metric across the whole
// filtered range. The five metric columns are unpivoted with UNION ALL and
// ranked in one pass per metric; the CTEs are materialized so the event table
// is scanned once.
func (s *Service) vitalsOverall(ctx context.Context, base *where, join string) (VitalMetrics, error) {
	var out VitalMetrics
	query := `WITH base AS MATERIALIZED (
			SELECT e.lcp AS lcp, e.inp AS inp, e.cls AS cls, e.fcp AS fcp, e.ttfb AS ttfb
			FROM event e` + join + `
			WHERE ` + base.sql() + `
		),
		samples AS (
			SELECT 'lcp' AS metric, lcp AS value FROM base WHERE lcp IS NOT NULL
			UNION ALL
			SELECT 'inp', inp FROM base WHERE inp IS NOT NULL
			UNION ALL
			SELECT 'cls', cls FROM base WHERE cls IS NOT NULL
			UNION ALL
			SELECT 'fcp', fcp FROM base WHERE fcp IS NOT NULL
			UNION ALL
			SELECT 'ttfb', ttfb FROM base WHERE ttfb IS NOT NULL
		),
		ranked AS (
			SELECT metric, value,
			       ROW_NUMBER() OVER (PARTITION BY metric ORDER BY value) AS rn,
			       COUNT(*) OVER (PARTITION BY metric) AS n
			FROM samples
		)
		SELECT metric, value, n
		FROM ranked
		WHERE rn = (3 * n + 3) / 4
		ORDER BY metric`

	rows, err := s.st.Reader().QueryContext(ctx, query, base.args...)
	if err != nil {
		return out, fmt.Errorf("analytics: vitals overall: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			metric  string
			p75     float64
			samples int64
		)
		if err := rows.Scan(&metric, &p75, &samples); err != nil {
			return out, fmt.Errorf("analytics: scan vitals overall: %w", err)
		}
		m := VitalMetric(metric)
		if _, ok := vitalThresholds[m]; !ok {
			continue
		}
		out.set(m, vitalStat(m, p75, samples))
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("analytics: vitals overall: %w", err)
	}
	return out, nil
}

// vitalsGroups returns one breakdown. groupExpr is a trusted internal SQL
// expression (never user input). A non-positive limit means "all groups".
func (s *Service) vitalsGroups(ctx context.Context, base *where, join, groupExpr string, minSamples, limit int) ([]VitalGroup, error) {
	query := `WITH base AS MATERIALIZED (
			SELECT ` + groupExpr + ` AS grp,
			       e.lcp AS lcp, e.inp AS inp, e.cls AS cls, e.fcp AS fcp, e.ttfb AS ttfb
			FROM event e` + join + `
			WHERE ` + base.sql() + ` AND ` + vitalEventFilter + `
		),
		top_groups AS MATERIALIZED (
			SELECT grp, COUNT(*) AS samples
			FROM base
			GROUP BY grp
			HAVING COUNT(*) >= ?
			ORDER BY samples DESC, grp ASC`
	args := append(append([]any{}, base.args...), minSamples)
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	query += `
		),
		samples AS (
			SELECT b.grp AS grp, 'lcp' AS metric, b.lcp AS value
			FROM base b JOIN top_groups g ON g.grp = b.grp
			WHERE b.lcp IS NOT NULL
			UNION ALL
			SELECT b.grp, 'inp', b.inp
			FROM base b JOIN top_groups g ON g.grp = b.grp
			WHERE b.inp IS NOT NULL
			UNION ALL
			SELECT b.grp, 'cls', b.cls
			FROM base b JOIN top_groups g ON g.grp = b.grp
			WHERE b.cls IS NOT NULL
			UNION ALL
			SELECT b.grp, 'fcp', b.fcp
			FROM base b JOIN top_groups g ON g.grp = b.grp
			WHERE b.fcp IS NOT NULL
			UNION ALL
			SELECT b.grp, 'ttfb', b.ttfb
			FROM base b JOIN top_groups g ON g.grp = b.grp
			WHERE b.ttfb IS NOT NULL
		),
		ranked AS (
			SELECT grp, metric, value,
			       ROW_NUMBER() OVER (PARTITION BY grp, metric ORDER BY value) AS rn,
			       COUNT(*) OVER (PARTITION BY grp, metric) AS n
			FROM samples
		),
		p75 AS (
			SELECT grp, metric, value, n
			FROM ranked
			WHERE rn = (3 * n + 3) / 4
		)
		SELECT g.grp, g.samples, p.metric, p.value, p.n
		FROM top_groups g
		JOIN p75 p ON p.grp = g.grp
		ORDER BY g.samples DESC, g.grp ASC, p.metric ASC`

	rows, err := s.st.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("analytics: vitals groups: %w", err)
	}
	defer rows.Close()

	groups := make([]VitalGroup, 0)
	index := make(map[string]int)
	for rows.Next() {
		var (
			grp     string
			samples int64
			metric  string
			p75     float64
			n       int64
		)
		if err := rows.Scan(&grp, &samples, &metric, &p75, &n); err != nil {
			return nil, fmt.Errorf("analytics: scan vitals groups: %w", err)
		}
		idx, ok := index[grp]
		if !ok {
			idx = len(groups)
			index[grp] = idx
			groups = append(groups, VitalGroup{Value: grp, Samples: samples})
		}
		m := VitalMetric(metric)
		if _, ok := vitalThresholds[m]; !ok {
			continue
		}
		groups[idx].Metrics.set(m, vitalStat(m, p75, n))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: vitals groups: %w", err)
	}
	return groups, nil
}
