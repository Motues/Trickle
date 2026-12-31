package analytics

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Property analysis powers the event-property detail page/drawer: for one
// custom event and one property key it reports how many events carry the key,
// the value distribution, the detected value type, a numeric summary and a
// zero-filled trend series.
//
// Value rows deliberately use the same grouping and display expression as
// EventProperties (COALESCE(CAST(j.value AS TEXT), '(not set)') grouped by
// j.value), so the top values match GET /properties for the same query.
const (
	defaultPropertyAnalysisLimit = 100
	maxPropertyAnalysisLimit     = 100
	maxPropertyKeyLength         = 255
)

// Property value type labels returned by PropertyAnalysis.Type.
const (
	PropertyTypeString  = "string"
	PropertyTypeNumber  = "number"
	PropertyTypeBoolean = "boolean"
	PropertyTypeDate    = "date"
	PropertyTypeArray   = "array"
	PropertyTypeObject  = "object"
	PropertyTypeMixed   = "mixed"
	PropertyTypeUnknown = "unknown"
)

// PropertyAnalysisQuery selects the event property to analyze. Limit bounds
// the number of top values (default and max 100). Unit, when non-empty,
// overrides the bucket unit of the normalized Query; an empty Unit keeps the
// Query unit (or its default).
type PropertyAnalysisQuery struct {
	Event string
	Key   string
	Limit int
	Unit  Unit
}

// PropertyOther aggregates every value outside the Top N slice. Count is the
// number of events carrying one of those values and Visitors is the distinct
// session count across them.
type PropertyOther struct {
	Count    int64 `json:"count"`
	Visitors int64 `json:"visitors"`
}

// PropertyNumeric summarizes numeric values (j.type integer or real). Samples
// is the number of matching events that contributed a numeric value;
// NonNumeric is the number of matching events carrying the key with any other
// JSON type (text, boolean, null, array or object). Null values count as
// non-numeric and are excluded from Min/Max/Avg/Sum.
type PropertyNumeric struct {
	Min        float64 `json:"min"`
	Max        float64 `json:"max"`
	Avg        float64 `json:"avg"`
	Sum        float64 `json:"sum"`
	Samples    int64   `json:"samples"`
	NonNumeric int64   `json:"nonNumeric"`
}

// PropertySeriesPoint is one trend bucket. T is the bucket start in unix
// milliseconds, matching SeriesPoint.T.
type PropertySeriesPoint struct {
	T     int64 `json:"t"`
	Count int64 `json:"count"`
}

// PropertyAnalysis is the response of PropertyAnalysis. Sessions is
// intentionally not duplicated: in this schema "visitor" is a distinct
// session_id, so Visitors already is the distinct-session count.
type PropertyAnalysis struct {
	Event      string                `json:"event"`
	Key        string                `json:"key"`
	Count      int64                 `json:"count"`
	Visitors   int64                 `json:"visitors"`
	Type       string                `json:"type"`
	TypeCounts map[string]int64      `json:"typeCounts"`
	Values     []PropertyValue       `json:"values"`
	Other      PropertyOther         `json:"other"`
	Numeric    *PropertyNumeric      `json:"numeric,omitempty"`
	Series     []PropertySeriesPoint `json:"series"`
	Unit       Unit                  `json:"unit"`
	Range      RangeInfo             `json:"range"`
}

// propertyDateLikeSQL recognizes text values that look like an ISO-8601 date
// or an RFC3339-style timestamp. The GLOB prefix rejects SQLite's bare
// numeric Julian-day/unix-epoch date forms, and strftime rejects trailing
// garbage or impossible calendar fields. It always applies to the json_each
// value alias j.value.
const propertyDateLikeSQL = `(length(j.value) BETWEEN 10 AND 40
	AND j.value GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]*'
	AND strftime('%Y-%m-%dT%H:%M:%S', j.value) IS NOT NULL)`

// PropertyAnalysis explains one property key of one custom event.
//
// Query plan and index notes:
//   - The predicate (website_id, event_type = 2, event_name = ?, created_at
//     range) lets SQLite range-scan the partial index
//     idx_event_site_name_time (website_id, event_name, created_at) WHERE
//     event_name <> ”. event_type, props <> '{}' and json_valid(props) are
//     residual checks. Filters on session attributes add the session join.
//   - JSON properties have no index. json_each(e.props) is evaluated for each
//     candidate event row, so cost is O(candidate events x keys per event);
//     the property-key equality is applied after the expansion. Invalid JSON
//     and empty objects are filtered out before the expansion.
//   - The summary, type counts and top values each scan the candidate set
//     once. The "other" query re-scans only when more than Limit distinct
//     values exist. Result sizes are bounded by Limit (at most 100) or
//     maxBuckets for the trend series.
//   - Every user-supplied value (event name, property key, filters, search
//     and range) is passed as a SQL parameter; the key is never interpolated
//     into SQL, so it may contain arbitrary characters.
func (s *Service) PropertyAnalysis(ctx context.Context, q Query, pa PropertyAnalysisQuery) (*PropertyAnalysis, error) {
	if pa.Unit != "" {
		q.Unit = pa.Unit
	}
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	event := strings.TrimSpace(pa.Event)
	if event == "" {
		return nil, fmt.Errorf("%w: event is required", ErrInvalid)
	}
	if len(event) > 200 {
		event = truncateString(event, 200)
	}
	// Property keys are matched exactly: leading/trailing spaces are valid key
	// characters and must not be trimmed.
	key := pa.Key
	if key == "" {
		return nil, fmt.Errorf("%w: key is required", ErrInvalid)
	}
	if len(key) > maxPropertyKeyLength {
		return nil, fmt.Errorf("%w: key is longer than %d characters", ErrInvalid, maxPropertyKeyLength)
	}
	limit := pa.Limit
	if limit <= 0 {
		limit = defaultPropertyAnalysisLimit
	}
	if limit > maxPropertyAnalysisLimit {
		limit = maxPropertyAnalysisLimit
	}

	base, needsSession, err := q.baseWhere()
	if err != nil {
		return nil, err
	}
	base.add("e.event_type = 2")
	base.add("e.event_name = ?", event)
	base.add("e.props <> '{}'")
	base.add("json_valid(e.props) = 1")
	if search, args := eventSearchClause(q.Search); search != "" {
		base.add(search, args...)
	}
	whereSQL := base.sql()
	join := joinSessionSQL(needsSession)
	withKey := func(extra ...any) []any {
		args := make([]any, 0, len(base.args)+1+len(extra))
		args = append(args, base.args...)
		args = append(args, key)
		args = append(args, extra...)
		return args
	}

	analysis := &PropertyAnalysis{
		Event:      event,
		Key:        key,
		Type:       PropertyTypeUnknown,
		TypeCounts: make(map[string]int64),
		Values:     make([]PropertyValue, 0, limit),
		Unit:       q.Unit,
		Range:      q.RangeInfo(),
	}

	// Summary: key event count, distinct sessions and numeric aggregates in one
	// pass. Non-numeric and null values are ignored by the CASE expressions.
	summarySQL := `SELECT COUNT(*),
			COUNT(DISTINCT e.session_id),
			COALESCE(SUM(CASE WHEN j.type IN ('integer', 'real') THEN 1 ELSE 0 END), 0),
			MIN(CASE WHEN j.type IN ('integer', 'real') THEN CAST(j.value AS REAL) END),
			MAX(CASE WHEN j.type IN ('integer', 'real') THEN CAST(j.value AS REAL) END),
			AVG(CASE WHEN j.type IN ('integer', 'real') THEN CAST(j.value AS REAL) END),
			SUM(CASE WHEN j.type IN ('integer', 'real') THEN CAST(j.value AS REAL) END)
		FROM event e` + join + `
		CROSS JOIN json_each(e.props) AS j
		WHERE ` + whereSQL + ` AND CAST(j.key AS TEXT) = ?`
	var (
		samples                int64
		minV, maxV, avgV, sumV sql.NullFloat64
	)
	if err := s.st.Reader().QueryRowContext(ctx, summarySQL, withKey()...).Scan(
		&analysis.Count, &analysis.Visitors, &samples, &minV, &maxV, &avgV, &sumV,
	); err != nil {
		return nil, fmt.Errorf("analytics: property analysis summary: %w", err)
	}
	if samples > 0 {
		analysis.Numeric = &PropertyNumeric{
			Min:        minV.Float64,
			Max:        maxV.Float64,
			Avg:        avgV.Float64,
			Sum:        sumV.Float64,
			Samples:    samples,
			NonNumeric: analysis.Count - samples,
		}
	}

	// Raw json_each type counts and date-like text detection. typeCounts keeps
	// the raw SQLite types (text, integer, real, true, false, array, object,
	// null) while the Type label collapses them for the UI.
	typeSQL := `SELECT j.type, COUNT(*),
			COALESCE(SUM(CASE WHEN j.type = 'text' AND ` + propertyDateLikeSQL + ` THEN 1 ELSE 0 END), 0)
		FROM event e` + join + `
		CROSS JOIN json_each(e.props) AS j
		WHERE ` + whereSQL + ` AND CAST(j.key AS TEXT) = ?
		GROUP BY j.type`
	rows, err := s.st.Reader().QueryContext(ctx, typeSQL, withKey()...)
	if err != nil {
		return nil, fmt.Errorf("analytics: property analysis types: %w", err)
	}
	var datedText int64
	for rows.Next() {
		var rawType string
		var n, dated int64
		if err := rows.Scan(&rawType, &n, &dated); err != nil {
			rows.Close()
			return nil, fmt.Errorf("analytics: scan property analysis type: %w", err)
		}
		analysis.TypeCounts[rawType] += n
		datedText += dated
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("analytics: property analysis types: %w", err)
	}
	rows.Close()
	analysis.Type = classifyPropertyType(analysis.TypeCounts, datedText)

	// Top values, ordered exactly like EventProperties. Fetch Limit+1 rows so a
	// full result proves whether an "other" bucket is needed without another
	// query when every distinct value fits.
	valueSQL := `SELECT COALESCE(CAST(j.value AS TEXT), '(not set)') AS value,
			COUNT(*) AS count, COUNT(DISTINCT e.session_id) AS visitors
		FROM event e` + join + `
		CROSS JOIN json_each(e.props) AS j
		WHERE ` + whereSQL + ` AND CAST(j.key AS TEXT) = ?
		GROUP BY j.value
		ORDER BY count DESC, value ASC
		LIMIT ?`
	rows, err = s.st.Reader().QueryContext(ctx, valueSQL, withKey(limit+1)...)
	if err != nil {
		return nil, fmt.Errorf("analytics: property analysis values: %w", err)
	}
	top := make([]PropertyValue, 0, limit+1)
	for rows.Next() {
		var v PropertyValue
		if err := rows.Scan(&v.Value, &v.Count, &v.Visitors); err != nil {
			rows.Close()
			return nil, fmt.Errorf("analytics: scan property analysis value: %w", err)
		}
		top = append(top, v)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("analytics: property analysis values: %w", err)
	}
	rows.Close()
	truncated := len(top) > limit
	if truncated {
		top = top[:limit]
	}
	analysis.Values = top

	if truncated {
		// "other" aggregates every value outside the Top N. ranked reproduces
		// the top-value ordering; r.v IS j.value is a null-safe equality so a
		// JSON null value (j.value NULL) is excluded correctly too.
		otherSQL := `WITH ranked AS (
				SELECT j.value AS v,
				       ROW_NUMBER() OVER (
				           ORDER BY COUNT(*) DESC, COALESCE(CAST(j.value AS TEXT), '(not set)') ASC
				       ) AS rn
				FROM event e` + join + `
				CROSS JOIN json_each(e.props) AS j
				WHERE ` + whereSQL + ` AND CAST(j.key AS TEXT) = ?
				GROUP BY j.value
			)
			SELECT COUNT(*), COUNT(DISTINCT e.session_id)
			FROM event e` + join + `
			CROSS JOIN json_each(e.props) AS j
			WHERE ` + whereSQL + ` AND CAST(j.key AS TEXT) = ?
			  AND EXISTS (SELECT 1 FROM ranked r WHERE r.rn > ? AND r.v IS j.value)`
		otherArgs := make([]any, 0, 2*(len(base.args)+1)+1)
		otherArgs = append(otherArgs, withKey()...)
		otherArgs = append(otherArgs, withKey()...)
		otherArgs = append(otherArgs, limit)
		if err := s.st.Reader().QueryRowContext(ctx, otherSQL, otherArgs...).Scan(
			&analysis.Other.Count, &analysis.Other.Visitors,
		); err != nil {
			return nil, fmt.Errorf("analytics: property analysis other: %w", err)
		}
	}

	// Trend series: local-time buckets from the same layout helper used by the
	// pageviews series, so empty buckets are zero-filled and DST boundaries are
	// shared.
	layout, err := newBucketLayout(q)
	if err != nil {
		return nil, err
	}
	bucketSQL, bucketArgs := layout.bucketExprFor("e.created_at")
	seriesSQL := `SELECT ` + bucketSQL + ` AS bucket, COUNT(*) AS count
		FROM event e` + join + `
		CROSS JOIN json_each(e.props) AS j
		WHERE ` + whereSQL + ` AND CAST(j.key AS TEXT) = ?
		GROUP BY bucket
		ORDER BY bucket`
	seriesArgs := make([]any, 0, len(bucketArgs)+len(base.args)+1)
	seriesArgs = append(seriesArgs, bucketArgs...)
	seriesArgs = append(seriesArgs, withKey()...)
	rows, err = s.st.Reader().QueryContext(ctx, seriesSQL, seriesArgs...)
	if err != nil {
		return nil, fmt.Errorf("analytics: property analysis series: %w", err)
	}
	points := make([]PropertySeriesPoint, len(layout.starts))
	for i, start := range layout.starts {
		points[i] = PropertySeriesPoint{T: start * 1000}
	}
	for rows.Next() {
		var idx, count int64
		if err := rows.Scan(&idx, &count); err != nil {
			rows.Close()
			return nil, fmt.Errorf("analytics: scan property analysis series: %w", err)
		}
		if idx >= 0 && idx < int64(len(points)) {
			points[idx].Count = count
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("analytics: property analysis series: %w", err)
	}
	rows.Close()
	analysis.Series = points

	return analysis, nil
}

// classifyPropertyType reduces raw json_each type counts to one label.
// Integer and real both count as "number", true and false as "boolean", and
// text values split into "date" (ISO date/timestamp shape) and "string".
// Nulls carry no type information and are ignored, so a key containing only
// nulls is "unknown". More than one resulting category is "mixed", including
// a key whose text values mix date-like and plain values.
func classifyPropertyType(typeCounts map[string]int64, datedText int64) string {
	categories := make([]string, 0, 5)
	if typeCounts["integer"]+typeCounts["real"] > 0 {
		categories = append(categories, PropertyTypeNumber)
	}
	if typeCounts["true"]+typeCounts["false"] > 0 {
		categories = append(categories, PropertyTypeBoolean)
	}
	if datedText > 0 {
		categories = append(categories, PropertyTypeDate)
	}
	if plainText := typeCounts["text"] - datedText; plainText > 0 {
		categories = append(categories, PropertyTypeString)
	}
	if typeCounts["array"] > 0 {
		categories = append(categories, PropertyTypeArray)
	}
	if typeCounts["object"] > 0 {
		categories = append(categories, PropertyTypeObject)
	}
	switch len(categories) {
	case 0:
		return PropertyTypeUnknown
	case 1:
		return categories[0]
	default:
		return PropertyTypeMixed
	}
}
