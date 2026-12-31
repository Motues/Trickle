// Package analytics answers dashboard questions about collected events:
// overview metrics, time series, dimension breakdowns, event/session detail,
// realtime activity and CSV export.
//
// All queries read through store.Reader (the query_only pool). Result shapes
// are the public API contract; see docs/en/api.md §3.
package analytics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// Sentinel errors. HTTP handlers map them to 400/404.
var (
	ErrInvalid  = errors.New("analytics: invalid query")
	ErrNotFound = errors.New("analytics: not found")
)

// Unit is the time-series bucket size.
type Unit string

const (
	UnitHour  Unit = "hour"
	UnitDay   Unit = "day"
	UnitWeek  Unit = "week"
	UnitMonth Unit = "month"
)

// ParseUnit validates a unit string. An empty string is invalid here; Query
// derives a default when it is empty before validation.
func ParseUnit(raw string) (Unit, error) {
	switch Unit(raw) {
	case UnitHour, UnitDay, UnitWeek, UnitMonth:
		return Unit(raw), nil
	default:
		return "", fmt.Errorf("%w: unknown unit %q", ErrInvalid, raw)
	}
}

// maxRangeSeconds bounds a single query to five years. It keeps accidental
// "everything" queries from scanning the table and blowing up series buckets.
const maxRangeSeconds = int64(5 * 365 * 24 * 60 * 60)

// maxBuckets caps the number of points in a series. A five-year daily range is
// 1 826 points, so this only rejects pathological hour ranges.
const maxBuckets = 5000

// Filter is one dashboard drill-down condition, parsed from `field:op:value`.
type Filter struct {
	Field string
	Op    string
	Value string
}

// Query is the common, normalized analytics query.
type Query struct {
	WebsiteID string
	// Start and End are unix seconds, half-open [Start, End).
	Start int64
	End   int64
	Unit  Unit
	Loc   *time.Location
	// Filters narrow the event set. Search is a free-text match whose exact
	// columns depend on the endpoint.
	Filters []Filter
	Search  string
	// Match combines the filter conditions with AND (all) or OR (any). Site,
	// time, search and every other condition still combine with AND. Empty
	// defaults to all for compatibility with existing callers.
	Match string
}

// Filter match modes.
const (
	FilterMatchAll = "all"
	FilterMatchAny = "any"
)

// RangeInfo is echoed in responses so the frontend can label charts.
type RangeInfo struct {
	StartAt  int64  `json:"startAt"`
	EndAt    int64  `json:"endAt"`
	Unit     Unit   `json:"unit"`
	Timezone string `json:"timezone"`
}

// RangeInfo returns the response metadata for q.
func (q Query) RangeInfo() RangeInfo {
	loc := "UTC"
	if q.Loc != nil {
		loc = q.Loc.String()
	}
	return RangeInfo{
		StartAt:  q.Start * 1000,
		EndAt:    q.End * 1000,
		Unit:     q.Unit,
		Timezone: loc,
	}
}

// normalized validates the query and fills defaults (location, unit).
func (q Query) normalized() (Query, error) {
	if q.WebsiteID == "" {
		return q, fmt.Errorf("%w: missing website", ErrInvalid)
	}
	if q.Start <= 0 || q.End <= 0 {
		return q, fmt.Errorf("%w: startAt and endAt are required", ErrInvalid)
	}
	if q.End <= q.Start {
		return q, fmt.Errorf("%w: endAt must be after startAt", ErrInvalid)
	}
	if q.End-q.Start > maxRangeSeconds {
		return q, fmt.Errorf("%w: range is limited to 5 years", ErrInvalid)
	}
	if q.Loc == nil {
		q.Loc = time.UTC
	}
	if q.Unit == "" {
		q.Unit = defaultUnit(q.End - q.Start)
	}
	if _, err := ParseUnit(string(q.Unit)); err != nil {
		return q, err
	}
	if len(q.Filters) > 10 {
		return q, fmt.Errorf("%w: too many filters (max 10)", ErrInvalid)
	}
	switch strings.ToLower(strings.TrimSpace(q.Match)) {
	case "", FilterMatchAll:
		q.Match = FilterMatchAll
	case FilterMatchAny:
		q.Match = FilterMatchAny
	default:
		return q, fmt.Errorf("%w: match must be all or any", ErrInvalid)
	}
	for i := range q.Filters {
		if err := q.Filters[i].validate(); err != nil {
			return q, err
		}
	}
	if len(q.Search) > 200 {
		q.Search = truncateString(q.Search, 200)
	}
	return q, nil
}

func defaultUnit(seconds int64) Unit {
	switch {
	case seconds <= 36*60*60:
		return UnitHour
	case seconds <= 90*24*60*60:
		return UnitDay
	case seconds <= 2*365*24*60*60:
		return UnitWeek
	default:
		return UnitMonth
	}
}

// Totals are the five headline metrics shared by stats and comparison.
type Totals struct {
	Pageviews int64 `json:"pageviews"`
	Visitors  int64 `json:"visitors"`
	Visits    int64 `json:"visits"`
	Bounces   int64 `json:"bounces"`
	TotalTime int64 `json:"totaltime"`
}

// Options configures a Service.
type Options struct {
	// Now is injectable for realtime tests.
	Now func() time.Time
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// Service runs analytics queries.
type Service struct {
	st  *store.Store
	now func() time.Time
	log *slog.Logger
	// onQuery, when non-nil, observes SQL issued by the grouped list query.
	// Tests set it to prove the query count does not grow with the number of
	// websites; production leaves it nil.
	onQuery func(query string)
	// queryHook, when set by tests, observes each aggregate read query so the
	// overview endpoint can assert it does not duplicate work.
	queryHook func(string)
	// sqlHook, when set by tests, observes the exact SQL and bound arguments of
	// the events/sessions list queries for EXPLAIN QUERY PLAN regression tests.
	sqlHook func(query string, args []any)
}

func (s *Service) noteSQL(query string, args []any) {
	if s.sqlHook != nil {
		s.sqlHook(query, args)
	}
}

// noteQuery reports one aggregate read query to the test hook, when present.
func (s *Service) noteQuery(label string) {
	if s.queryHook != nil {
		s.queryHook(label)
	}
}

// New builds a Service.
func New(st *store.Store, opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Service{st: st, now: opts.Now, log: opts.Logger}
}

// Now exposes the service clock to handlers that need "today".
func (s *Service) Now() time.Time { return s.now() }

// Location resolves the IANA timezone of a website.
func Location(name string) (*time.Location, error) {
	if name == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%w: unknown timezone %q", ErrInvalid, name)
	}
	return loc, nil
}

// DayRange returns the half-open unix-second range of the local day containing
// now. It uses the next local midnight so DST days are 23 or 25 hours long.
func DayRange(now time.Time, loc *time.Location) (start, end int64) {
	local := now.In(loc)
	startTime := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	endTime := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, loc)
	return startTime.Unix(), endTime.Unix()
}

// Today returns the headline metrics for the local day of a website. It powers
// the list page cards and deliberately bypasses the query cache.
func (s *Service) Today(ctx context.Context, site *store.Website) (Totals, error) {
	loc, err := Location(site.Timezone)
	if err != nil {
		return Totals{}, err
	}
	start, end := DayRange(s.now(), loc)
	q, err := Query{
		WebsiteID: site.ID,
		Start:     start,
		End:       end,
		Loc:       loc,
		Filters:   nil,
	}.normalized()
	if err != nil {
		return Totals{}, err
	}
	return s.totals(ctx, q)
}

// TodayByWebsites returns the headline metrics for the local day of every
// website using one grouped query, regardless of the number of websites. It
// matches Today exactly: each website's day is [local midnight, next local
// midnight) in its own IANA timezone, computed with time.Date so DST days are
// 23 or 25 hours long. Every resolvable website is present in the result, with
// zero totals when it has no events. A website with an unresolvable timezone
// is skipped and logged, matching the per-site fallback the list page uses.
func (s *Service) TodayByWebsites(ctx context.Context, sites []*store.Website) (map[string]Totals, error) {
	out := make(map[string]Totals, len(sites))
	if len(sites) == 0 {
		return out, nil
	}

	type bound struct {
		websiteID string
		start     int64
		end       int64
	}
	now := s.now()
	bounds := make([]bound, 0, len(sites))
	seen := make(map[string]struct{}, len(sites))
	for _, site := range sites {
		if site == nil {
			continue
		}
		if _, dup := seen[site.ID]; dup {
			continue
		}
		seen[site.ID] = struct{}{}
		loc, err := Location(site.Timezone)
		if err != nil {
			s.log.Warn("analytics: today by websites: resolve timezone",
				"website", site.ID, "timezone", site.Timezone, "err", err)
			continue
		}
		start, end := DayRange(now, loc)
		out[site.ID] = Totals{}
		bounds = append(bounds, bound{websiteID: site.ID, start: start, end: end})
	}
	if len(bounds) == 0 {
		return out, nil
	}

	var values strings.Builder
	args := make([]any, 0, len(bounds)*3)
	for i, b := range bounds {
		if i > 0 {
			values.WriteString(", ")
		}
		values.WriteString("(?, ?, ?)")
		args = append(args, b.websiteID, b.start, b.end)
	}

	// One statement covers every website: bounds carries each site's local
	// day, and the group key includes website_id so the aggregates match a
	// separate totals query per site.
	query := `WITH bounds(website_id, start_at, end_at) AS (
			VALUES ` + values.String() + `
		), v AS (
			SELECT b.website_id, e.session_id, e.visit_id,
			       SUM(CASE WHEN e.event_type NOT IN (2, 5) THEN 1 ELSE 0 END) AS pv,
			       MIN(e.created_at) AS t0,
			       MAX(e.created_at) AS t1,
			       MAX(CASE WHEN e.event_type = 2 THEN 1 ELSE 0 END) AS has_custom
			FROM bounds b
			JOIN event e ON e.website_id = b.website_id
			            AND e.created_at >= b.start_at
			            AND e.created_at < b.end_at
			GROUP BY b.website_id, e.session_id, e.visit_id
		)
		SELECT website_id,
		       COALESCE(SUM(pv), 0),
		       COUNT(DISTINCT session_id),
		       COUNT(*),
		       COALESCE(SUM(CASE WHEN pv = 1 AND has_custom = 0 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(t1 - t0), 0)
		FROM v
		WHERE pv > 0
		GROUP BY website_id`
	if s.onQuery != nil {
		s.onQuery(query)
	}

	rows, err := s.st.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("analytics: today by websites: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var websiteID string
		var t Totals
		if err := rows.Scan(&websiteID, &t.Pageviews, &t.Visitors, &t.Visits, &t.Bounces, &t.TotalTime); err != nil {
			return nil, fmt.Errorf("analytics: scan today by websites: %w", err)
		}
		if _, ok := out[websiteID]; ok {
			out[websiteID] = t
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("analytics: today by websites: %w", err)
	}
	return out, nil
}
