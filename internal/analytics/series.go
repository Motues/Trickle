package analytics

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SeriesPoint is one bucket. T is the bucket start in unix milliseconds.
type SeriesPoint struct {
	T         int64 `json:"t"`
	Pageviews int64 `json:"pageviews"`
	Sessions  int64 `json:"sessions"`
}

// SeriesResult is the pageviews/sessions time series response.
type SeriesResult struct {
	Unit   Unit          `json:"unit"`
	Series []SeriesPoint `json:"series"`
	// Comparison is the immediately preceding equal-length period, present only
	// when compare=prev was requested. Its buckets use the same unit and local
	// timezone rules, so the dashboard aligns it bucket by bucket with Series.
	Comparison *SeriesResult `json:"comparison,omitempty"`
	Range      RangeInfo     `json:"range"`
}

// bucketLayout describes the buckets of a range. Starts are unix seconds in
// ascending order and define the actual bucket boundaries: bucket i covers
// [starts[i], starts[i+1]) (the last bucket extends to or past the query end).
// Boundaries follow local calendar units in the website's timezone, so a day
// can be 23 or 25 hours and a local hour can be skipped or repeated at DST
// changes. The same boundaries drive both the Go points and the SQL bucket
// expression, so labels and counts cannot drift apart.
type bucketLayout struct {
	starts []int64
}

func newBucketLayout(q Query) (*bucketLayout, error) {
	anchor, err := bucketAnchor(q)
	if err != nil {
		return nil, err
	}
	if q.End <= anchor.Unix() {
		return nil, fmt.Errorf("%w: empty range", ErrInvalid)
	}

	var starts []int64
	for t := anchor; t.Unix() < q.End; t = nextBucketStart(t, q.Unit, q.Loc) {
		starts = append(starts, t.Unix())
	}
	if len(starts) == 0 {
		return nil, fmt.Errorf("%w: empty range", ErrInvalid)
	}
	if len(starts) > maxBuckets {
		return nil, fmt.Errorf("%w: range needs %d buckets (max %d); choose a larger unit", ErrInvalid, len(starts), maxBuckets)
	}
	return &bucketLayout{starts: starts}, nil
}

// bucketAnchor returns the first local boundary at or before q.Start.
func bucketAnchor(q Query) (time.Time, error) {
	local := time.Unix(q.Start, 0).In(q.Loc)
	switch q.Unit {
	case UnitHour:
		// Subtract the elapsed part of the current local hour instead of
		// rebuilding the hour with time.Date: on the repeated hour of a DST
		// fall-back, time.Date cannot tell which of the two hours is meant.
		within := int64(local.Minute()*60 + local.Second())
		return time.Unix(q.Start-within, 0).In(q.Loc), nil
	case UnitDay:
		return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, q.Loc), nil
	case UnitWeek:
		// Monday is the first day of the week.
		back := (int(local.Weekday()) + 6) % 7
		return time.Date(local.Year(), local.Month(), local.Day()-back, 0, 0, 0, 0, q.Loc), nil
	case UnitMonth:
		return time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, q.Loc), nil
	default:
		return time.Time{}, fmt.Errorf("%w: unknown unit %q", ErrInvalid, q.Unit)
	}
}

// nextBucketStart returns the next boundary after t. Day, week and month
// boundaries are local midnights (or local month starts), so their length
// follows local calendar changes and DST. Hour boundaries advance by one real
// hour: the nonexistent spring-forward hour is skipped and both occurrences of
// a repeated fall-back hour get their own bucket.
func nextBucketStart(t time.Time, unit Unit, loc *time.Location) time.Time {
	local := t.In(loc)
	var next time.Time
	switch unit {
	case UnitHour:
		next = t.Add(time.Hour)
		// Defensive for zones whose DST shift is not a whole hour: prefer a
		// nearer local wall-clock hour boundary when one exists.
		wallNext := time.Date(local.Year(), local.Month(), local.Day(), local.Hour()+1, 0, 0, 0, loc)
		if wallNext.After(t) && wallNext.Before(next) {
			next = wallNext
		}
	case UnitDay:
		next = time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, loc)
	case UnitWeek:
		next = time.Date(local.Year(), local.Month(), local.Day()+7, 0, 0, 0, 0, loc)
	case UnitMonth:
		next = time.Date(local.Year(), local.Month()+1, 1, 0, 0, 0, 0, loc)
	}
	if !next.After(t) {
		// A local midnight can be skipped by a DST transition; keep the loop
		// monotonic even in that case.
		next = t.Add(time.Hour)
	}
	return next
}

// Pageviews returns the pageviews/sessions series with zero-filled buckets.
func (s *Service) Pageviews(ctx context.Context, q Query) (*SeriesResult, error) {
	return s.PageviewsWithCompare(ctx, q, false)
}

// PageviewsWithCompare is Pageviews plus the previous equal-length period when
// compare is true. The previous period uses the same duration shift as
// Stats(compare=true), so the chart overlay and the KPI deltas describe the
// same two windows.
func (s *Service) PageviewsWithCompare(ctx context.Context, q Query, compare bool) (*SeriesResult, error) {
	mode := CompareNone
	if compare {
		mode = ComparePrevious
	}
	return s.PageviewsMode(ctx, q, mode)
}

// PageviewsMode is Pageviews plus the comparison window selected by mode.
func (s *Service) PageviewsMode(ctx context.Context, q Query, mode CompareMode) (*SeriesResult, error) {
	return s.pageviewsCompareAt(ctx, q, mode, s.now())
}

func (s *Service) pageviewsCompareAt(ctx context.Context, q Query, mode CompareMode, now time.Time) (*SeriesResult, error) {
	if err := validateCompareMode(mode); err != nil {
		return nil, err
	}
	current, normalized, err := s.pageviewsOne(ctx, q)
	if err != nil {
		return nil, err
	}
	if mode == CompareNone {
		return current, nil
	}
	start, end, err := comparisonWindow(normalized, mode, now)
	if err != nil {
		return nil, err
	}
	previous := normalized
	previous.Start = start
	previous.End = end
	comparison, _, err := s.pageviewsOne(ctx, previous)
	if err != nil {
		return nil, err
	}
	current.Comparison = comparison
	return current, nil
}

func (s *Service) pageviewsOne(ctx context.Context, q Query) (*SeriesResult, Query, error) {
	s.noteQuery("pageviews")
	q, err := q.normalized()
	if err != nil {
		return nil, q, err
	}
	layout, err := newBucketLayout(q)
	if err != nil {
		return nil, q, err
	}

	w, needsSession, err := q.baseWhere()
	if err != nil {
		return nil, q, err
	}
	w.add("e.event_type NOT IN (2, 5)")
	if search, args := eventSearchClause(q.Search); search != "" {
		w.add(search, args...)
	}

	bucketSQL, bucketArgs := layout.bucketExpr()
	query := `SELECT ` + bucketSQL + ` AS bucket,
			COUNT(*) AS pv,
			COUNT(DISTINCT e.session_id) AS sessions
		FROM event e` + joinSessionSQL(needsSession) + `
		WHERE ` + w.sql() + `
		GROUP BY bucket
		ORDER BY bucket`

	args := append(bucketArgs, w.args...)
	rows, err := s.st.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, q, fmt.Errorf("analytics: pageviews: %w", err)
	}
	defer rows.Close()

	points := make([]SeriesPoint, len(layout.starts))
	for i, start := range layout.starts {
		points[i] = SeriesPoint{T: start * 1000}
	}

	for rows.Next() {
		var idx int64
		var pv, sessions int64
		if err := rows.Scan(&idx, &pv, &sessions); err != nil {
			return nil, q, fmt.Errorf("analytics: scan pageviews: %w", err)
		}
		if idx >= 0 && idx < int64(len(points)) {
			points[idx].Pageviews = pv
			points[idx].Sessions = sessions
		}
	}
	if err := rows.Err(); err != nil {
		return nil, q, fmt.Errorf("analytics: pageviews: %w", err)
	}

	return &SeriesResult{Unit: q.Unit, Series: points, Range: q.RangeInfo()}, q, nil
}

// bucketExpr builds a parameterized binary-search CASE expression that maps
// e.created_at to its bucket index. Each boundary is bound once; the tree is
// O(log n) deep, so SQLite's expression-depth limit is not reached even at
// maxBuckets, and no join against a boundary table is needed.
func (l *bucketLayout) bucketExpr() (string, []any) {
	return l.bucketExprFor("e.created_at")
}

// bucketExprFor builds the same parameterized CASE expression for a trusted
// timestamp column (for example v.t0 in the AI traffic report).
func (l *bucketLayout) bucketExprFor(column string) (string, []any) {
	if len(l.starts) <= 1 {
		return "0", nil
	}
	var b strings.Builder
	args := make([]any, 0, len(l.starts)-1)
	var write func(lo, hi int)
	write = func(lo, hi int) {
		if hi-lo == 1 {
			b.WriteString(strconv.Itoa(lo))
			return
		}
		mid := lo + (hi-lo)/2
		args = append(args, l.starts[mid])
		b.WriteString("CASE WHEN " + column + " < ? THEN ")
		write(lo, mid)
		b.WriteString(" ELSE ")
		write(mid, hi)
		b.WriteString(" END")
	}
	write(0, len(l.starts))
	return b.String(), args
}
