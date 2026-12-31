package analytics

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestComparisonWindowRules(t *testing.T) {
	utc := time.UTC
	loc := time.FixedZone("UTC", 0)
	now := time.Date(2026, 1, 10, 14, 30, 0, 0, loc)
	today := Query{Start: time.Date(2026, 1, 10, 0, 0, 0, 0, loc).Unix(), End: now.Unix(), Loc: loc, Unit: UnitHour}
	start, end, err := comparisonWindow(today, ComparePrevious, now)
	if err != nil {
		t.Fatalf("comparisonWindow(today): %v", err)
	}
	if wantStart := time.Date(2026, 1, 9, 0, 0, 0, 0, loc).Unix(); start != wantStart {
		t.Errorf("today prev start = %d, want %d", start, wantStart)
	}
	if wantEnd := time.Date(2026, 1, 9, 14, 0, 0, 0, loc).Unix(); end != wantEnd {
		t.Errorf("today prev end = %d, want %d", end, wantEnd)
	}

	month := Query{Start: time.Date(2026, 1, 1, 0, 0, 0, 0, loc).Unix(), End: now.Unix(), Loc: loc, Unit: UnitDay}
	start, end, err = comparisonWindow(month, ComparePrevious, now)
	if err != nil {
		t.Fatalf("comparisonWindow(month): %v", err)
	}
	if wantStart := time.Date(2025, 12, 1, 0, 0, 0, 0, loc).Unix(); start != wantStart {
		t.Errorf("month prev start = %d, want %d", start, wantStart)
	}
	// Elapsed from Jan 1 to Jan 10 14:30 is 9d 14.5h; floor to whole hours.
	if wantEnd := wantTime(time.Date(2025, 12, 1, 0, 0, 0, 0, loc), 9*24+14); end != wantEnd {
		t.Errorf("month prev end = %d, want %d", end, wantEnd)
	}

	// A historical range inside a day keeps the original equal-length shift.
	historical := Query{
		Start: time.Date(2026, 1, 8, 10, 20, 0, 0, loc).Unix(),
		End:   time.Date(2026, 1, 8, 13, 50, 0, 0, loc).Unix(),
		Loc:   loc, Unit: UnitHour,
	}
	start, end, err = comparisonWindow(historical, ComparePrevious, now)
	if err != nil {
		t.Fatalf("comparisonWindow(historical): %v", err)
	}
	if wantStart := time.Date(2026, 1, 8, 6, 50, 0, 0, loc).Unix(); start != wantStart || end != historical.Start {
		t.Errorf("historical prev = [%d,%d), want [%d,%d)", start, end, wantStart, historical.Start)
	}

	// An arbitrary in-progress range uses equal-length shift and floors elapsed.
	customStart := now.Add(-90 * time.Minute)
	custom := Query{Start: customStart.Unix(), End: now.Unix(), Loc: loc, Unit: UnitHour}
	start, end, err = comparisonWindow(custom, ComparePrevious, now)
	if err != nil {
		t.Fatalf("comparisonWindow(custom): %v", err)
	}
	if start != customStart.Add(-90*time.Minute).Unix() || end != customStart.Add(-30*time.Minute).Unix() {
		t.Errorf("custom prev = [%d,%d), want [%d,%d)", start, end, customStart.Add(-90*time.Minute).Unix(), customStart.Add(-30*time.Minute).Unix())
	}
	// Under one hour falls back to the actual elapsed duration.
	shortStart := now.Add(-25 * time.Minute)
	short := Query{Start: shortStart.Unix(), End: now.Unix(), Loc: loc, Unit: UnitHour}
	start, end, err = comparisonWindow(short, ComparePrevious, now)
	if err != nil {
		t.Fatalf("comparisonWindow(short): %v", err)
	}
	if end-start != 25*60 {
		t.Errorf("short prev duration = %d, want 1500", end-start)
	}

	if _, _, err := comparisonWindow(today, CompareNone, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("none mode err = %v, want ErrInvalid", err)
	}
	_ = utc
}

func wantTime(base time.Time, hours int) int64 {
	return base.Add(time.Duration(hours) * time.Hour).Unix()
}

func TestComparisonYearOverYearLeapAndDST(t *testing.T) {
	// Feb 29 clamps to Feb 28 in the previous year.
	loc := time.UTC
	leap := time.Date(2024, 2, 29, 12, 0, 0, 0, loc).Unix()
	if got, want := shiftYearBack(leap, loc), time.Date(2023, 2, 28, 12, 0, 0, 0, loc).Unix(); got != want {
		t.Errorf("shiftYearBack(leap) = %d, want %d", got, want)
	}

	// A DST day shifted back a year uses the local calendar date, not a fixed
	// number of seconds. America/New_York springs forward on 2026-03-08.
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, ny)
	q := Query{
		Start: time.Date(2026, 3, 8, 0, 0, 0, 0, ny).Unix(),
		End:   time.Date(2026, 3, 9, 0, 0, 0, 0, ny).Unix(),
		Loc:   ny, Unit: UnitDay,
	}
	start, end, err := comparisonWindow(q, CompareYear, now)
	if err != nil {
		t.Fatalf("comparisonWindow(yoy DST): %v", err)
	}
	if wantStart := time.Date(2025, 3, 8, 0, 0, 0, 0, ny).Unix(); start != wantStart {
		t.Errorf("yoy DST start = %d, want %d", start, wantStart)
	}
	if wantEnd := time.Date(2025, 3, 9, 0, 0, 0, 0, ny).Unix(); end != wantEnd {
		t.Errorf("yoy DST end = %d, want %d", end, wantEnd)
	}

	// In-progress yoy compares the same elapsed part rounded down to hours.
	q.End = time.Date(2026, 3, 8, 14, 30, 0, 0, ny).Unix()
	now = time.Unix(q.End, 0).In(ny)
	start, end, err = comparisonWindow(q, CompareYear, now)
	if err != nil {
		t.Fatalf("comparisonWindow(yoy in progress): %v", err)
	}
	if start != time.Date(2025, 3, 8, 0, 0, 0, 0, ny).Unix() {
		t.Errorf("yoy in-progress start = %d", start)
	}
	if elapsed := end - start; elapsed%3600 != 0 || elapsed <= 0 {
		t.Errorf("yoy in-progress elapsed = %d, want whole positive hours", elapsed)
	}
}

func TestInProgressComparisonUsesSequentialData(t *testing.T) {
	now := baseDay.Add(14*time.Hour + 30*time.Minute)
	d := newDataset(t, "UTC", now)
	ctx := context.Background()
	// Previous-day events: one inside the elapsed window and one after it.
	sessions := []store.Session{
		{ID: "sPrev", WebsiteID: d.site.ID, CreatedAt: at(9, 10, 0)},
		{ID: "sOld", WebsiteID: d.site.ID, CreatedAt: time.Date(2025, 1, 10, 10, 0, 0, 0, time.UTC).Unix()},
	}
	events := []store.Event{
		{WebsiteID: d.site.ID, SessionID: "sPrev", VisitID: "vPrev13", CreatedAt: at(9, 13, 0), EventType: 1, URLPath: "/prev-13"},
		{WebsiteID: d.site.ID, SessionID: "sPrev", VisitID: "vPrev20", CreatedAt: at(9, 20, 0), EventType: 1, URLPath: "/prev-20"},
		{WebsiteID: d.site.ID, SessionID: "sOld", VisitID: "vOld10", CreatedAt: time.Date(2025, 1, 10, 10, 0, 0, 0, time.UTC).Unix(), EventType: 1, URLPath: "/old-10"},
		{WebsiteID: d.site.ID, SessionID: "sOld", VisitID: "vOld20", CreatedAt: time.Date(2025, 1, 10, 20, 0, 0, 0, time.UTC).Unix(), EventType: 1, URLPath: "/old-20"},
	}
	if err := d.st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := Query{WebsiteID: d.site.ID, Start: time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC).Unix(), End: now.Unix(), Unit: UnitDay, Loc: time.UTC}
	stats, err := d.svc.StatsMode(ctx, q, ComparePrevious)
	if err != nil {
		t.Fatalf("StatsMode(prev): %v", err)
	}
	// Previous window is Jan 9 00:00-14:00: the 13:00 event is inside, 20:00 is not.
	if stats.Comparison == nil || stats.Comparison.Pageviews != 2 {
		t.Fatalf("in-progress prev comparison = %+v, want 2 pageviews", stats.Comparison)
	}
	if stats.ComparisonRange == nil || stats.ComparisonRange.EndAt != at(9, 14, 0)*1000 {
		t.Fatalf("comparisonRange = %+v, want end at day 9 14:00", stats.ComparisonRange)
	}

	series, err := d.svc.PageviewsMode(ctx, q, ComparePrevious)
	if err != nil {
		t.Fatalf("PageviewsMode(prev): %v", err)
	}
	if series.Comparison == nil {
		t.Fatal("comparison series missing")
	}
	var prevPV int64
	for _, point := range series.Comparison.Series {
		prevPV += point.Pageviews
	}
	if prevPV != stats.Comparison.Pageviews {
		t.Fatalf("series comparison pv = %d, stats comparison pv = %d", prevPV, stats.Comparison.Pageviews)
	}

	// Year-over-year compares Jan 10 2025 00:00-14:00 in progress.
	stats, err = d.svc.StatsMode(ctx, q, CompareYear)
	if err != nil {
		t.Fatalf("StatsMode(yoy): %v", err)
	}
	if stats.Comparison == nil || stats.Comparison.Pageviews != 1 {
		t.Fatalf("in-progress yoy comparison = %+v, want 1 pageview", stats.Comparison)
	}

	// A completed historical range keeps the whole previous period for prev,
	// and shifts the full local dates for yoy.
	historical := Query{WebsiteID: d.site.ID, Start: at(10, 0, 0), End: at(11, 0, 0), Unit: UnitDay, Loc: time.UTC}
	stats, err = d.svc.StatsMode(ctx, historical, CompareYear)
	if err != nil {
		t.Fatalf("StatsMode(yoy historical): %v", err)
	}
	if stats.Comparison == nil || stats.Comparison.Pageviews != 2 {
		t.Fatalf("historical yoy comparison = %+v, want 2 pageviews", stats.Comparison)
	}
}

func TestParseCompare(t *testing.T) {
	for raw, want := range map[string]CompareMode{
		"": CompareNone, "prev": ComparePrevious, "yoy": CompareYear, " YOY ": CompareYear,
	} {
		got, err := ParseCompare(raw)
		if err != nil || got != want {
			t.Errorf("ParseCompare(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	if _, err := ParseCompare("bogus"); !errors.Is(err, ErrInvalid) {
		t.Errorf("ParseCompare(bogus) err = %v, want ErrInvalid", err)
	}
}
