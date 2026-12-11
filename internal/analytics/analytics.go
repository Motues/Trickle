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
}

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
	for i := range q.Filters {
		if err := q.Filters[i].validate(); err != nil {
			return q, err
		}
	}
	if len(q.Search) > 200 {
		q.Search = q.Search[:200]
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

// zoneOffset returns the UTC offset in seconds at t in loc.
func zoneOffset(t int64, loc *time.Location) int64 {
	_, offset := time.Unix(t, 0).In(loc).Zone()
	return int64(offset)
}
