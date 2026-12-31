package analytics

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// AggregateExportQuery selects the aggregate CSV report to export.
type AggregateExportQuery struct {
	// Report is "overview" or "metrics".
	Report string
	// Type is the metric dimension for Report == "metrics"; it accepts the same
	// values as Metrics (including prop.* and entry/exit).
	Type string
	// Compare selects the comparison window for Report == "overview".
	Compare CompareMode
}

var (
	overviewExportHeader = []string{"section", "key", "value", "count", "visitors", "previous", "change", "unit"}
	metricsExportHeader  = []string{"dimension", "value", "count", "visitors"}
)

// AggregateExportPlan is a validated and prepared aggregate CSV export.
// PrepareAggregateExport performs every query validation and either builds the
// overview rows in memory or opens the metrics cursor before the HTTP layer
// writes response headers, so an invalid request can never become "200 + CSV".
type AggregateExportPlan struct {
	header []string
	rows   [][]string
	cursor *sql.Rows
	typ    string
}

// Close releases the underlying metrics cursor. It is safe to call more than
// once and is a no-op for the in-memory overview plan.
func (p *AggregateExportPlan) Close() {
	if p != nil && p.cursor != nil {
		_ = p.cursor.Close()
		p.cursor = nil
	}
}

// PrepareAggregateExport validates q and aq and prepares the report. Callers
// must either call Stream or Close to release the cursor.
func (s *Service) PrepareAggregateExport(ctx context.Context, q Query, aq AggregateExportQuery) (*AggregateExportPlan, error) {
	switch strings.ToLower(strings.TrimSpace(aq.Report)) {
	case "overview":
		return s.prepareOverviewExport(ctx, q, aq.Compare)
	case "metrics":
		return s.prepareMetricsExport(ctx, q, strings.TrimSpace(aq.Type))
	default:
		return nil, fmt.Errorf("%w: report must be overview or metrics", ErrInvalid)
	}
}

// prepareOverviewExport computes the same payload as OverviewMode (stats with
// the selected comparison, plus top-10 metrics for all OverviewMetricTypes)
// and flattens it into the fixed CSV columns.
func (s *Service) prepareOverviewExport(ctx context.Context, q Query, compare CompareMode) (*AggregateExportPlan, error) {
	if err := validateCompareMode(compare); err != nil {
		return nil, err
	}
	overview, err := s.OverviewMode(ctx, q, compare)
	if err != nil {
		return nil, err
	}
	rows := make([][]string, 0, 5+len(OverviewMetricTypes)*overviewMetricLimit)
	rows = append(rows, overviewExportKPIRows(overview.Stats)...)
	for _, typ := range OverviewMetricTypes {
		values := overview.Metrics[typ]
		if len(values) > overviewMetricLimit {
			values = values[:overviewMetricLimit]
		}
		for _, value := range values {
			rows = append(rows, []string{
				"dimension",
				typ,
				csvSafe(value.Value),
				formatExportInt(value.Count),
				formatExportInt(value.Visitors),
				"",
				"",
				"",
			})
		}
	}
	return &AggregateExportPlan{header: overviewExportHeader, rows: rows}, nil
}

// overviewExportKPIRows renders the five headline metrics using the same
// definitions as the dashboard: bounceRate = bounces/visits and avgDuration =
// totaltime/visits, both zero when there are no visits.
func overviewExportKPIRows(stats *Stats) [][]string {
	if stats == nil {
		return nil
	}
	current := stats.Totals
	rows := make([][]string, 0, 5)

	addCount := func(key string, cur int64, prev *Totals, prevVal func(Totals) int64) {
		row := []string{"kpi", key, formatExportInt(cur), "", "", "", "", "count"}
		if prev != nil {
			previous := prevVal(*prev)
			row[5] = formatExportInt(previous)
			row[6] = formatExportChange(float64(cur), float64(previous))
		}
		rows = append(rows, row)
	}
	addDerived := func(key, unit string, cur float64, prev *Totals, prevVal func(Totals) (float64, bool)) {
		row := []string{"kpi", key, formatExportDecimal(cur, 4), "", "", "", "", unit}
		if prev != nil {
			// A comparison window with no visits cannot produce a meaningful
			// ratio or average duration, so the baseline is left blank.
			if previous, ok := prevVal(*prev); ok {
				row[5] = formatExportDecimal(previous, 4)
				row[6] = formatExportChange(cur, previous)
			}
		}
		rows = append(rows, row)
	}

	prev := stats.Comparison
	addCount("pageviews", current.Pageviews, prev, func(t Totals) int64 { return t.Pageviews })
	addCount("visitors", current.Visitors, prev, func(t Totals) int64 { return t.Visitors })
	addCount("visits", current.Visits, prev, func(t Totals) int64 { return t.Visits })
	addDerived("bounceRate", "ratio", exportBounceRate(current), prev, func(t Totals) (float64, bool) {
		if t.Visits <= 0 {
			return 0, false
		}
		return exportBounceRate(t), true
	})
	addDerived("avgDuration", "seconds", exportAvgDuration(current), prev, func(t Totals) (float64, bool) {
		if t.Visits <= 0 {
			return 0, false
		}
		return exportAvgDuration(t), true
	})
	return rows
}

func exportBounceRate(t Totals) float64 {
	if t.Visits <= 0 {
		return 0
	}
	return float64(t.Bounces) / float64(t.Visits)
}

func exportAvgDuration(t Totals) float64 {
	if t.Visits <= 0 {
		return 0
	}
	return float64(t.TotalTime) / float64(t.Visits)
}

func formatExportInt(value int64) string {
	return strconv.FormatInt(value, 10)
}

func formatExportDecimal(value float64, places int) string {
	text := strconv.FormatFloat(value, 'f', places, 64)
	// Avoid "-0.00" rounding noise for a change that is effectively zero.
	if strings.HasPrefix(text, "-") && strings.Trim(text[1:], "0.") == "" {
		return text[1:]
	}
	return text
}

// formatExportChange returns the relative change in percent with two decimal
// places, or an empty string when the baseline is zero or missing.
func formatExportChange(current, previous float64) string {
	if previous <= 0 {
		return ""
	}
	return formatExportDecimal((current-previous)/previous*100, 2)
}

// prepareMetricsExport builds the metrics query without LIMIT/OFFSET so the
// report exports every matching row, ordered exactly like Metrics.
func (s *Service) prepareMetricsExport(ctx context.Context, q Query, typ string) (*AggregateExportPlan, error) {
	if typ == "" {
		return nil, fmt.Errorf("%w: type is required", ErrInvalid)
	}
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	spec, err := metricSpec(typ)
	if err != nil {
		return nil, err
	}
	s.noteQuery("metrics:" + typ)

	base, filterNeedsSession, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	needsSession := spec.session || filterNeedsSession
	query, args := buildMetricsExportQuery(q, typ, spec, base, needsSession)

	rows, err := s.st.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("analytics: export metrics %s: %w", typ, err)
	}
	return &AggregateExportPlan{header: metricsExportHeader, cursor: rows, typ: typ}, nil
}

// buildMetricsExportQuery mirrors the SQL in Metrics for the same type, filters
// and search, but omits the LIMIT/OFFSET pagination.
func buildMetricsExportQuery(q Query, typ string, spec metricDef, base *where, needsSession bool) (string, []any) {
	args := append([]any{}, base.args...)
	if spec.entryExit {
		rank := "rn_first"
		if typ == "exit" {
			rank = "rn_last"
		}
		query := `WITH ranked AS (
				SELECT ` + spec.expr + ` AS value,
				       e.session_id,
				       ROW_NUMBER() OVER (PARTITION BY e.visit_id ORDER BY e.created_at ASC, e.id ASC) AS rn_first,
				       ROW_NUMBER() OVER (PARTITION BY e.visit_id ORDER BY e.created_at DESC, e.id DESC) AS rn_last
				FROM event e` + joinSessionSQL(needsSession) + `
				WHERE ` + base.sql() + ` AND e.event_type NOT IN (2, 5)
			)
			SELECT value, COUNT(*) AS count, COUNT(DISTINCT session_id) AS visitors
			FROM ranked
			WHERE ` + rank + ` = 1`
		if q.Search != "" {
			query += ` AND value LIKE ? ESCAPE '\'`
			args = append(args, likePattern(q.Search))
		}
		query += ` GROUP BY value ORDER BY count DESC, value ASC`
		return query, args
	}

	query := `SELECT ` + spec.expr + ` AS value,
			COUNT(*) AS count,
			COUNT(DISTINCT e.session_id) AS visitors
		FROM event e` + joinSessionSQL(needsSession) + `
		WHERE ` + base.sql()
	if spec.restriction != "" {
		query += ` AND ` + spec.restriction
	} else {
		query += ` AND e.event_type NOT IN (2, 5)`
	}
	if q.Search != "" {
		query += ` AND ` + spec.expr + ` LIKE ? ESCAPE '\'`
		args = append(args, likePattern(q.Search))
	}
	query += ` GROUP BY value ORDER BY count DESC, value ASC`
	return query, args
}

// Stream writes the prepared report as CSV with a UTF-8 BOM, matching the
// event export. Rows are streamed from the metrics cursor so large reports do
// not need to fit in memory.
func (p *AggregateExportPlan) Stream(dst io.Writer) error {
	defer p.Close()

	if _, err := dst.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return fmt.Errorf("analytics: aggregate export: %w", err)
	}

	buffered := bufio.NewWriter(dst)
	cw := csv.NewWriter(buffered)
	if err := cw.Write(p.header); err != nil {
		return fmt.Errorf("analytics: aggregate export header: %w", err)
	}

	if p.cursor != nil {
		for p.cursor.Next() {
			var (
				value    string
				count    int64
				visitors int64
			)
			if err := p.cursor.Scan(&value, &count, &visitors); err != nil {
				return fmt.Errorf("analytics: scan aggregate export: %w", err)
			}
			record := []string{csvSafe(p.typ), csvSafe(value), formatExportInt(count), formatExportInt(visitors)}
			if err := cw.Write(record); err != nil {
				return fmt.Errorf("analytics: aggregate export row: %w", err)
			}
		}
		if err := p.cursor.Err(); err != nil {
			return fmt.Errorf("analytics: aggregate export: %w", err)
		}
	} else {
		for _, row := range p.rows {
			if err := cw.Write(row); err != nil {
				return fmt.Errorf("analytics: aggregate export row: %w", err)
			}
		}
	}

	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("analytics: aggregate export flush: %w", err)
	}
	if err := buffered.Flush(); err != nil {
		return fmt.Errorf("analytics: aggregate export flush: %w", err)
	}
	return nil
}
