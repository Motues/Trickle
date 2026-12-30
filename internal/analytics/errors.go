package analytics

import (
	"context"
	"fmt"
	"strings"

	"github.com/Motues/trickle/internal/store"
)

// ErrorsQuery narrows the browser error dashboard. Empty filter fields are
// ignored.
type ErrorsQuery struct {
	Fingerprint string
	Release     string
	Page        string
	Browser     string
	Environment string
	Status      string
	Search      string
	Limit       int
	Offset      int
}

// ErrorDimension is one aggregated value (release, page or browser).
type ErrorDimension struct {
	Value    string `json:"value"`
	Count    int64  `json:"count"`
	Sessions int64  `json:"sessions"`
}

// ErrorTrendPoint is one bucket of error occurrences; T is unix milliseconds.
type ErrorTrendPoint struct {
	T     int64 `json:"t"`
	Count int64 `json:"count"`
}

// ErrorGroup is one fingerprint group.
type ErrorGroup struct {
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
	Message     string `json:"message"`
	Status      string `json:"status"`
	Release     string `json:"release"`
	Page        string `json:"page"`
	Count       int64  `json:"count"`
	Sessions    int64  `json:"sessions"`
	FirstSeen   int64  `json:"firstSeen"`
	LastSeen    int64  `json:"lastSeen"`
}

// ErrorsResult is the browser error overview payload.
type ErrorsResult struct {
	Range        RangeInfo         `json:"range"`
	Total        int64             `json:"total"`
	Sessions     int64             `json:"sessions"`
	Groups       []ErrorGroup      `json:"groups"`
	Series       []ErrorTrendPoint `json:"series"`
	Releases     []ErrorDimension  `json:"releases"`
	Pages        []ErrorDimension  `json:"pages"`
	Browsers     []ErrorDimension  `json:"browsers"`
	Environments []ErrorDimension  `json:"environments"`
}

// ErrorOccurrence is one stored error event shown in the detail view.
type ErrorOccurrence struct {
	ID          int64  `json:"id"`
	SessionID   string `json:"sessionId"`
	CreatedAt   int64  `json:"createdAt"`
	Page        string `json:"page"`
	Release     string `json:"release"`
	Environment string `json:"environment"`
	Browser     string `json:"browser"`
	OS          string `json:"os"`
	Device      string `json:"device"`
	Country     string `json:"country"`
	Message     string `json:"message"`
	Stack       string `json:"stack"`
	Handled     bool   `json:"handled"`
	Tags        string `json:"tags"`
}

// ErrorDetailResult adds occurrences and the filtered trend for one fingerprint.
type ErrorDetailResult struct {
	Range       RangeInfo         `json:"range"`
	Group       ErrorGroup        `json:"group"`
	Series      []ErrorTrendPoint `json:"series"`
	Occurrences []ErrorOccurrence `json:"occurrences"`
}

// errorStatusExpr resolves the triage status of an error event. Fingerprints
// without an error_issue row (including rows inserted before the issue table
// existed) are treated as unresolved.
const errorStatusExpr = `COALESCE((SELECT ei.status FROM error_issue ei WHERE ei.website_id = e.website_id AND ei.fingerprint = e.fingerprint), 'unresolved')`

func errorWhere(q Query, eq ErrorsQuery) (string, []any, error) {
	clauses := []string{"e.website_id = ?", "e.created_at >= ?", "e.created_at < ?"}
	args := []any{q.WebsiteID, q.Start, q.End}
	add := func(column, value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		clauses = append(clauses, "e."+column+" = ?")
		args = append(args, value)
	}
	add("fingerprint", eq.Fingerprint)
	add("release", eq.Release)
	add("page_path", eq.Page)
	add("browser", eq.Browser)
	add("environment", eq.Environment)
	if eq.Status != "" {
		if !store.ValidErrorStatus(eq.Status) {
			return "", nil, fmt.Errorf("%w: unknown error status %q", ErrInvalid, eq.Status)
		}
		clauses = append(clauses, errorStatusExpr+" = ?")
		args = append(args, eq.Status)
	}
	if search := strings.TrimSpace(eq.Search); search != "" {
		pattern := likePattern(truncateString(search, 200))
		clauses = append(clauses, "(e.name LIKE ? ESCAPE '\\' OR e.message LIKE ? ESCAPE '\\' OR e.stack LIKE ? ESCAPE '\\')")
		args = append(args, pattern, pattern, pattern)
	}
	return strings.Join(clauses, " AND "), args, nil
}

// Errors returns browser error groups, the overall trend and breakdowns.
func (s *Service) Errors(ctx context.Context, q Query, eq ErrorsQuery) (*ErrorsResult, error) {
	s.noteQuery("errors")
	q, err := q.normalized()
	if err != nil {
		return nil, err
	}
	if eq.Limit <= 0 {
		eq.Limit = 20
	}
	if eq.Limit > 100 {
		return nil, fmt.Errorf("%w: limit must be between 1 and 100", ErrInvalid)
	}
	if eq.Offset < 0 {
		return nil, fmt.Errorf("%w: offset must not be negative", ErrInvalid)
	}
	layout, err := newBucketLayout(q)
	if err != nil {
		return nil, err
	}
	whereSQL, whereArgs, err := errorWhere(q, eq)
	if err != nil {
		return nil, err
	}

	out := &ErrorsResult{
		Range:        q.RangeInfo(),
		Groups:       []ErrorGroup{},
		Series:       make([]ErrorTrendPoint, len(layout.starts)),
		Releases:     []ErrorDimension{},
		Pages:        []ErrorDimension{},
		Browsers:     []ErrorDimension{},
		Environments: []ErrorDimension{},
	}
	if err := s.st.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*), COUNT(DISTINCT e.session_id) FROM error_event e WHERE `+whereSQL,
		whereArgs...).Scan(&out.Total, &out.Sessions); err != nil {
		return nil, fmt.Errorf("analytics: errors totals: %w", err)
	}

	rows, err := s.st.Reader().QueryContext(ctx,
		`SELECT e.fingerprint, MAX(e.name), MAX(e.message), MAX(`+errorStatusExpr+`), MAX(e.release), MAX(e.page_path),
		       COUNT(*), COUNT(DISTINCT e.session_id), MIN(e.created_at), MAX(e.created_at)
		 FROM error_event e WHERE `+whereSQL+
			` GROUP BY e.fingerprint ORDER BY COUNT(*) DESC, MAX(e.created_at) DESC LIMIT ? OFFSET ?`,
		append(append([]any{}, whereArgs...), eq.Limit, eq.Offset)...)
	if err != nil {
		return nil, fmt.Errorf("analytics: error groups: %w", err)
	}
	for rows.Next() {
		var (
			group               ErrorGroup
			firstSeen, lastSeen int64
		)
		if err := rows.Scan(&group.Fingerprint, &group.Name, &group.Message, &group.Status, &group.Release, &group.Page,
			&group.Count, &group.Sessions, &firstSeen, &lastSeen); err != nil {
			rows.Close()
			return nil, fmt.Errorf("analytics: scan error group: %w", err)
		}
		group.FirstSeen = firstSeen * 1000
		group.LastSeen = lastSeen * 1000
		out.Groups = append(out.Groups, group)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("analytics: error groups: %w", err)
	}
	rows.Close()

	bucketSQL, bucketArgs := layout.bucketExpr()
	seriesRows, err := s.st.Reader().QueryContext(ctx,
		`SELECT `+bucketSQL+` AS bucket, COUNT(*) FROM error_event e WHERE `+whereSQL+
			` GROUP BY bucket ORDER BY bucket`,
		append(bucketArgs, whereArgs...)...)
	if err != nil {
		return nil, fmt.Errorf("analytics: error series: %w", err)
	}
	for i, start := range layout.starts {
		out.Series[i] = ErrorTrendPoint{T: start * 1000}
	}
	for seriesRows.Next() {
		var (
			index int64
			count int64
		)
		if err := seriesRows.Scan(&index, &count); err != nil {
			seriesRows.Close()
			return nil, fmt.Errorf("analytics: scan error series: %w", err)
		}
		if index >= 0 && index < int64(len(out.Series)) {
			out.Series[index].Count = count
		}
	}
	if err := seriesRows.Err(); err != nil {
		seriesRows.Close()
		return nil, fmt.Errorf("analytics: error series: %w", err)
	}
	seriesRows.Close()

	dimensions := []struct {
		column string
		target *[]ErrorDimension
	}{
		{"release", &out.Releases},
		{"page_path", &out.Pages},
		{"browser", &out.Browsers},
		{"environment", &out.Environments},
	}
	for _, dimension := range dimensions {
		query := `SELECT e.` + dimension.column + `, COUNT(*), COUNT(DISTINCT e.session_id)
			FROM error_event e WHERE ` + whereSQL + ` AND e.` + dimension.column + ` <> ''
			GROUP BY e.` + dimension.column + ` ORDER BY COUNT(*) DESC, e.` + dimension.column + ` LIMIT 10`
		dimRows, err := s.st.Reader().QueryContext(ctx, query, whereArgs...)
		if err != nil {
			return nil, fmt.Errorf("analytics: error %s breakdown: %w", dimension.column, err)
		}
		for dimRows.Next() {
			var value ErrorDimension
			if err := dimRows.Scan(&value.Value, &value.Count, &value.Sessions); err != nil {
				dimRows.Close()
				return nil, fmt.Errorf("analytics: scan error %s: %w", dimension.column, err)
			}
			*dimension.target = append(*dimension.target, value)
		}
		if err := dimRows.Err(); err != nil {
			dimRows.Close()
			return nil, fmt.Errorf("analytics: error %s breakdown: %w", dimension.column, err)
		}
		dimRows.Close()
	}
	return out, nil
}

// ErrorDetail returns one fingerprint group with its trend and recent
// occurrences.
func (s *Service) ErrorDetail(ctx context.Context, q Query, fingerprint string) (*ErrorDetailResult, error) {
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" || len(fingerprint) > 128 {
		return nil, fmt.Errorf("%w: invalid error fingerprint", ErrInvalid)
	}
	overview, err := s.Errors(ctx, q, ErrorsQuery{Fingerprint: fingerprint, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(overview.Groups) == 0 {
		return nil, fmt.Errorf("%w: error group", ErrNotFound)
	}
	normalized, err := q.normalized()
	if err != nil {
		return nil, err
	}
	whereSQL, whereArgs, err := errorWhere(normalized, ErrorsQuery{Fingerprint: fingerprint})
	if err != nil {
		return nil, err
	}
	rows, err := s.st.Reader().QueryContext(ctx,
		`SELECT e.id, e.session_id, e.created_at, e.page_path, e.release, e.environment, e.browser,
		        e.os, e.device, e.country, e.message, e.stack, e.handled, e.tags
		 FROM error_event e WHERE `+whereSQL+
			` ORDER BY e.created_at DESC, e.id DESC LIMIT 50`, whereArgs...)
	if err != nil {
		return nil, fmt.Errorf("analytics: error occurrences: %w", err)
	}
	defer rows.Close()
	result := &ErrorDetailResult{
		Range:       overview.Range,
		Group:       overview.Groups[0],
		Series:      overview.Series,
		Occurrences: []ErrorOccurrence{},
	}
	for rows.Next() {
		var (
			occurrence ErrorOccurrence
			createdAt  int64
			handled    int
		)
		if err := rows.Scan(&occurrence.ID, &occurrence.SessionID, &createdAt, &occurrence.Page, &occurrence.Release,
			&occurrence.Environment, &occurrence.Browser, &occurrence.OS, &occurrence.Device,
			&occurrence.Country, &occurrence.Message, &occurrence.Stack, &handled,
			&occurrence.Tags); err != nil {
			return nil, fmt.Errorf("analytics: scan error occurrence: %w", err)
		}
		occurrence.CreatedAt = createdAt * 1000
		occurrence.Handled = handled != 0
		result.Occurrences = append(result.Occurrences, occurrence)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: error occurrences: %w", err)
	}
	return result, nil
}
