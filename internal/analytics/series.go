package analytics

import (
	"context"
	"fmt"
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
	Range  RangeInfo     `json:"range"`
}

// bucketLayout describes the buckets of a range. Starts are unix seconds.
type bucketLayout struct {
	unit    Unit
	anchor  int64
	step    int64
	starts  []int64
	labels  []string // parallel to starts for month buckets
	isMonth bool
	// offset is added to created_at in SQL so strftime sees local time.
	offset int64
}

func newBucketLayout(q Query) (*bucketLayout, error) {
	switch q.Unit {
	case UnitHour, UnitDay, UnitWeek:
		return fixedBucketLayout(q)
	case UnitMonth:
		return monthBucketLayout(q)
	default:
		return nil, fmt.Errorf("%w: unknown unit %q", ErrInvalid, q.Unit)
	}
}

func fixedBucketLayout(q Query) (*bucketLayout, error) {
	var (
		anchor int64
		step   int64
	)
	switch q.Unit {
	case UnitHour:
		step = 3600
		offset := zoneOffset(q.Start, q.Loc)
		local := q.Start + offset
		anchor = local - local%step - offset
	case UnitDay:
		step = 86400
		local := time.Unix(q.Start, 0).In(q.Loc)
		anchor = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, q.Loc).Unix()
	case UnitWeek:
		step = 7 * 86400
		local := time.Unix(q.Start, 0).In(q.Loc)
		midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, q.Loc)
		// Monday is the first day of the week.
		back := (int(midnight.Weekday()) + 6) % 7
		anchor = midnight.AddDate(0, 0, -back).Unix()
	}

	if q.End <= anchor {
		return nil, fmt.Errorf("%w: empty range", ErrInvalid)
	}
	count := int((q.End - anchor + step - 1) / step)
	if count <= 0 {
		return nil, fmt.Errorf("%w: empty range", ErrInvalid)
	}
	if count > maxBuckets {
		return nil, fmt.Errorf("%w: range needs %d buckets (max %d); choose a larger unit", ErrInvalid, count, maxBuckets)
	}

	starts := make([]int64, count)
	for i := range starts {
		starts[i] = anchor + int64(i)*step
	}
	return &bucketLayout{unit: q.Unit, anchor: anchor, step: step, starts: starts}, nil
}

func monthBucketLayout(q Query) (*bucketLayout, error) {
	first := time.Unix(q.Start, 0).In(q.Loc)
	first = time.Date(first.Year(), first.Month(), 1, 0, 0, 0, 0, q.Loc)
	last := time.Unix(q.End-1, 0).In(q.Loc)
	lastStart := time.Date(last.Year(), last.Month(), 1, 0, 0, 0, 0, q.Loc)

	layout := &bucketLayout{unit: UnitMonth, isMonth: true, offset: zoneOffset(q.Start, q.Loc)}
	for t := first; !t.After(lastStart); t = t.AddDate(0, 1, 0) {
		layout.starts = append(layout.starts, t.Unix())
		layout.labels = append(layout.labels, t.Format("2006-01"))
	}
	if len(layout.starts) == 0 {
		return nil, fmt.Errorf("%w: empty range", ErrInvalid)
	}
	if len(layout.starts) > maxBuckets {
		return nil, fmt.Errorf("%w: range needs %d buckets (max %d)", ErrInvalid, len(layout.starts), maxBuckets)
	}
	return layout, nil
}

// Pageviews returns the pageviews/sessions series with zero-filled buckets.
func (s *Service) Pageviews(ctx context.Context, q Query) (*SeriesResult, error) {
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
	w.add("e.event_type NOT IN (2, 5)")
	if search, args := eventSearchClause(q.Search); search != "" {
		w.add(search, args...)
	}

	query := `SELECT ` + layout.bucketSQL() + ` AS bucket,
			COUNT(*) AS pv,
			COUNT(DISTINCT e.session_id) AS sessions
		FROM event e` + joinSessionSQL(needsSession) + `
		WHERE ` + w.sql() + `
		GROUP BY bucket
		ORDER BY bucket`

	args := append(layout.bucketArgs(), w.args...)
	rows, err := s.st.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("analytics: pageviews: %w", err)
	}
	defer rows.Close()

	points := make([]SeriesPoint, len(layout.starts))
	for i, start := range layout.starts {
		points[i] = SeriesPoint{T: start * 1000}
	}

	for rows.Next() {
		if layout.isMonth {
			var label string
			var pv, sessions int64
			if err := rows.Scan(&label, &pv, &sessions); err != nil {
				return nil, fmt.Errorf("analytics: scan pageviews: %w", err)
			}
			idx := layout.indexOfLabel(label)
			if idx >= 0 {
				points[idx].Pageviews = pv
				points[idx].Sessions = sessions
			}
			continue
		}

		var idx int64
		var pv, sessions int64
		if err := rows.Scan(&idx, &pv, &sessions); err != nil {
			return nil, fmt.Errorf("analytics: scan pageviews: %w", err)
		}
		if idx >= 0 && idx < int64(len(points)) {
			points[idx].Pageviews = pv
			points[idx].Sessions = sessions
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: pageviews: %w", err)
	}

	return &SeriesResult{Unit: q.Unit, Series: points, Range: q.RangeInfo()}, nil
}

func (l *bucketLayout) bucketSQL() string {
	if l.isMonth {
		return `strftime('%Y-%m', e.created_at + ?, 'unixepoch')`
	}
	return `((e.created_at - ?) / ?)`
}

func (l *bucketLayout) bucketArgs() []any {
	if l.isMonth {
		return []any{l.offset}
	}
	return []any{l.anchor, l.step}
}

func (l *bucketLayout) indexOfLabel(label string) int {
	for i, candidate := range l.labels {
		if candidate == label {
			return i
		}
	}
	return -1
}
