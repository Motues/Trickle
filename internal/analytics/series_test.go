package analytics

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func newSeriesFixture(t *testing.T, timezone string) (*Service, *store.Store, *store.Website, *time.Location) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "series.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	site, err := st.CreateWebsite(context.Background(), "Series", "", timezone)
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	loc, err := Location(timezone)
	if err != nil {
		t.Fatalf("Location(%q): %v", timezone, err)
	}
	svc := New(st, Options{Logger: newTestLogger()})
	return svc, st, site, loc
}

func localUnix(loc *time.Location, year int, month time.Month, day, hour, minute int) int64 {
	return time.Date(year, month, day, hour, minute, 0, 0, loc).Unix()
}

func writeSeriesEvents(t *testing.T, st *store.Store, siteID string, times ...int64) {
	t.Helper()
	events := make([]store.Event, len(times))
	for i, ts := range times {
		events[i] = store.Event{
			WebsiteID: siteID,
			SessionID: fmt.Sprintf("s%d", i),
			VisitID:   "v1",
			CreatedAt: ts,
			EventType: store.EventTypePageView,
			URLPath:   "/",
		}
	}
	if err := st.WriteBatch(context.Background(), nil, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

// runSeriesCase inserts one event per session at the given unix seconds and
// checks the bucket starts and per-bucket counts. Sessions equals pageviews
// because every event above uses its own session ID.
func runSeriesCase(t *testing.T, svc *Service, siteID string, loc *time.Location, unit Unit, start, end int64, wantStarts []int64, wantCounts []int64) *SeriesResult {
	t.Helper()
	series, err := svc.Pageviews(context.Background(), Query{
		WebsiteID: siteID,
		Start:     start,
		End:       end,
		Unit:      unit,
		Loc:       loc,
	})
	if err != nil {
		t.Fatalf("Pageviews: %v", err)
	}
	if len(series.Series) != len(wantStarts) {
		t.Fatalf("buckets = %d, want %d: %+v", len(series.Series), len(wantStarts), series.Series)
	}
	if len(wantCounts) != len(wantStarts) {
		t.Fatalf("bad test: wantCounts length %d != wantStarts length %d", len(wantCounts), len(wantStarts))
	}
	for i, want := range wantStarts {
		got := series.Series[i]
		if got.T != want*1000 {
			t.Errorf("bucket %d t = %d, want %d (%s)", i, got.T, want*1000,
				time.Unix(want, 0).In(loc).Format(time.RFC3339))
		}
		if got.Pageviews != wantCounts[i] || got.Sessions != wantCounts[i] {
			t.Errorf("bucket %d = %+v, want pageviews=sessions=%d", i, got, wantCounts[i])
		}
	}
	return series
}

func TestSeriesDSTHourlyAmericaNewYork(t *testing.T) {
	svc, st, site, loc := newSeriesFixture(t, "America/New_York")

	// Spring forward: 2026-03-08 is a 23-hour day; local 02:00 does not exist.
	springStart := localUnix(loc, 2026, 3, 8, 0, 0)
	springEnd := localUnix(loc, 2026, 3, 9, 0, 0)
	if got := springEnd - springStart; got != 23*3600 {
		t.Fatalf("spring day length = %d, want %d", got, 23*3600)
	}
	writeSeriesEvents(t, st, site.ID,
		springStart+30*60,                 // 00:30 EST
		springStart+90*60,                 // 01:30 EST
		localUnix(loc, 2026, 3, 8, 3, 30), // 03:30 EDT
		springEnd-30*60,                   // 23:30 EDT
	)
	series := runSeriesCase(t, svc, site.ID, loc, UnitHour, springStart, springEnd,
		hourlyStarts(springStart, 23), []int64{1, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1})
	// No local 02:00 bucket exists; the hour after 01:00 is 03:00.
	for _, p := range series.Series {
		local := time.Unix(p.T/1000, 0).In(loc)
		if local.Hour() == 2 {
			t.Errorf("unexpected nonexistent 02:00 bucket: %+v", p)
		}
	}
	if got := time.Unix(series.Series[2].T/1000, 0).In(loc).Format("2006-01-02 15:04"); got != "2026-03-08 03:00" {
		t.Errorf("bucket 2 local label = %s, want 2026-03-08 03:00", got)
	}

	// Fall back: 2026-11-01 is a 25-hour day; local 01:00 occurs twice.
	fallStart := localUnix(loc, 2026, 11, 1, 0, 0)
	fallEnd := localUnix(loc, 2026, 11, 2, 0, 0)
	if got := fallEnd - fallStart; got != 25*3600 {
		t.Fatalf("fall day length = %d, want %d", got, 25*3600)
	}
	firstOneThirty := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC).Unix()  // 01:30 EDT (-04:00)
	secondOneThirty := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC).Unix() // 01:30 EST (-05:00)
	if _, off := time.Unix(firstOneThirty, 0).In(loc).Zone(); off != -4*3600 {
		t.Fatalf("first 01:30 offset = %d, want -4h", off)
	}
	if _, off := time.Unix(secondOneThirty, 0).In(loc).Zone(); off != -5*3600 {
		t.Fatalf("second 01:30 offset = %d, want -5h", off)
	}
	writeSeriesEvents(t, st, site.ID,
		fallStart+30*60, // 00:30 EDT
		firstOneThirty,
		secondOneThirty,
		fallEnd-30*60, // 23:30 EST
	)
	wantFall := make([]int64, 25)
	wantFall[0], wantFall[1], wantFall[2], wantFall[24] = 1, 1, 1, 1
	series = runSeriesCase(t, svc, site.ID, loc, UnitHour, fallStart, fallEnd,
		hourlyStarts(fallStart, 25), wantFall)
	if got := time.Unix(series.Series[1].T/1000, 0).In(loc).Format("2006-01-02 15:04 MST"); got != "2026-11-01 01:00 EDT" {
		t.Errorf("bucket 1 local label = %s, want 2026-11-01 01:00 EDT", got)
	}
	if got := time.Unix(series.Series[2].T/1000, 0).In(loc).Format("2006-01-02 15:04 MST"); got != "2026-11-01 01:00 EST" {
		t.Errorf("bucket 2 local label = %s, want 2026-11-01 01:00 EST", got)
	}

	// A query that starts inside the second (EST) 01:xx hour must anchor to
	// that occurrence, not to the first EDT hour at 05:00 UTC.
	innerStart := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC).Unix() // 01:30 EST
	innerEnd := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC).Unix()    // 03:00 EST
	runSeriesCase(t, svc, site.ID, loc, UnitHour, innerStart, innerEnd,
		[]int64{
			time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC).Unix(),
			time.Date(2026, 11, 1, 7, 0, 0, 0, time.UTC).Unix(),
		},
		[]int64{1, 0})
}

func hourlyStarts(anchor int64, n int) []int64 {
	starts := make([]int64, n)
	for i := range starts {
		starts[i] = anchor + int64(i)*3600
	}
	return starts
}

func TestSeriesDSTDayBuckets(t *testing.T) {
	t.Run("New York spring forward 23h", func(t *testing.T) {
		svc, st, site, loc := newSeriesFixture(t, "America/New_York")
		start := localUnix(loc, 2026, 3, 7, 0, 0)
		end := localUnix(loc, 2026, 3, 10, 0, 0)
		writeSeriesEvents(t, st, site.ID,
			localUnix(loc, 2026, 3, 7, 23, 30),
			localUnix(loc, 2026, 3, 8, 0, 30),
			localUnix(loc, 2026, 3, 8, 23, 30),
			localUnix(loc, 2026, 3, 9, 0, 30),
		)
		wantStarts := []int64{
			localUnix(loc, 2026, 3, 7, 0, 0),
			localUnix(loc, 2026, 3, 8, 0, 0),
			localUnix(loc, 2026, 3, 9, 0, 0),
		}
		if got := wantStarts[1] - wantStarts[0]; got != 24*3600 {
			t.Fatalf("Mar 7 length = %d, want 24h", got)
		}
		if got := wantStarts[2] - wantStarts[1]; got != 23*3600 {
			t.Fatalf("Mar 8 length = %d, want 23h", got)
		}
		runSeriesCase(t, svc, site.ID, loc, UnitDay, start, end, wantStarts, []int64{1, 2, 1})
	})

	t.Run("New York fall back 25h", func(t *testing.T) {
		svc, st, site, loc := newSeriesFixture(t, "America/New_York")
		start := localUnix(loc, 2026, 10, 31, 0, 0)
		end := localUnix(loc, 2026, 11, 3, 0, 0)
		writeSeriesEvents(t, st, site.ID,
			localUnix(loc, 2026, 10, 31, 23, 30),
			localUnix(loc, 2026, 11, 1, 0, 30),
			time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC).Unix(),
			time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC).Unix(),
			localUnix(loc, 2026, 11, 1, 23, 30),
			localUnix(loc, 2026, 11, 2, 0, 30),
		)
		wantStarts := []int64{
			localUnix(loc, 2026, 10, 31, 0, 0),
			localUnix(loc, 2026, 11, 1, 0, 0),
			localUnix(loc, 2026, 11, 2, 0, 0),
		}
		if got := wantStarts[1] - wantStarts[0]; got != 24*3600 {
			t.Fatalf("Oct 31 length = %d, want 24h", got)
		}
		if got := wantStarts[2] - wantStarts[1]; got != 25*3600 {
			t.Fatalf("Nov 1 length = %d, want 25h", got)
		}
		runSeriesCase(t, svc, site.ID, loc, UnitDay, start, end, wantStarts, []int64{1, 4, 1})
	})

	t.Run("London spring forward 23h", func(t *testing.T) {
		svc, st, site, loc := newSeriesFixture(t, "Europe/London")
		start := localUnix(loc, 2026, 3, 28, 0, 0)
		end := localUnix(loc, 2026, 3, 31, 0, 0)
		writeSeriesEvents(t, st, site.ID,
			localUnix(loc, 2026, 3, 28, 23, 30),
			localUnix(loc, 2026, 3, 29, 0, 30),
			localUnix(loc, 2026, 3, 29, 23, 30),
			localUnix(loc, 2026, 3, 30, 0, 30),
		)
		wantStarts := []int64{
			localUnix(loc, 2026, 3, 28, 0, 0),
			localUnix(loc, 2026, 3, 29, 0, 0),
			localUnix(loc, 2026, 3, 30, 0, 0),
		}
		if got := wantStarts[1] - wantStarts[0]; got != 24*3600 {
			t.Fatalf("Mar 28 length = %d, want 24h", got)
		}
		if got := wantStarts[2] - wantStarts[1]; got != 23*3600 {
			t.Fatalf("Mar 29 length = %d, want 23h", got)
		}
		runSeriesCase(t, svc, site.ID, loc, UnitDay, start, end, wantStarts, []int64{1, 2, 1})
	})

	t.Run("London fall back 25h", func(t *testing.T) {
		svc, st, site, loc := newSeriesFixture(t, "Europe/London")
		start := localUnix(loc, 2026, 10, 24, 0, 0)
		end := localUnix(loc, 2026, 10, 27, 0, 0)
		writeSeriesEvents(t, st, site.ID,
			localUnix(loc, 2026, 10, 24, 23, 30),
			localUnix(loc, 2026, 10, 25, 0, 30),
			localUnix(loc, 2026, 10, 25, 23, 30),
			localUnix(loc, 2026, 10, 26, 0, 30),
		)
		wantStarts := []int64{
			localUnix(loc, 2026, 10, 24, 0, 0),
			localUnix(loc, 2026, 10, 25, 0, 0),
			localUnix(loc, 2026, 10, 26, 0, 0),
		}
		if got := wantStarts[1] - wantStarts[0]; got != 24*3600 {
			t.Fatalf("Oct 24 length = %d, want 24h", got)
		}
		if got := wantStarts[2] - wantStarts[1]; got != 25*3600 {
			t.Fatalf("Oct 25 length = %d, want 25h", got)
		}
		runSeriesCase(t, svc, site.ID, loc, UnitDay, start, end, wantStarts, []int64{1, 2, 1})
	})
}

func TestSeriesDSTWeekBuckets(t *testing.T) {
	t.Run("New York spring forward 167h", func(t *testing.T) {
		svc, st, site, loc := newSeriesFixture(t, "America/New_York")
		start := localUnix(loc, 2026, 3, 4, 12, 0) // Wednesday before DST
		end := localUnix(loc, 2026, 3, 10, 12, 0)  // Tuesday after DST
		writeSeriesEvents(t, st, site.ID,
			localUnix(loc, 2026, 3, 8, 23, 30),
			localUnix(loc, 2026, 3, 9, 0, 30),
		)
		wantStarts := []int64{
			localUnix(loc, 2026, 3, 2, 0, 0),
			localUnix(loc, 2026, 3, 9, 0, 0),
		}
		if got := wantStarts[1] - wantStarts[0]; got != 167*3600 {
			t.Fatalf("week length = %d, want 167h", got)
		}
		runSeriesCase(t, svc, site.ID, loc, UnitWeek, start, end, wantStarts, []int64{1, 1})
	})

	t.Run("London spring forward 167h", func(t *testing.T) {
		svc, st, site, loc := newSeriesFixture(t, "Europe/London")
		start := localUnix(loc, 2026, 3, 25, 12, 0)
		end := localUnix(loc, 2026, 3, 31, 12, 0)
		writeSeriesEvents(t, st, site.ID,
			localUnix(loc, 2026, 3, 29, 23, 30),
			localUnix(loc, 2026, 3, 30, 0, 30),
		)
		wantStarts := []int64{
			localUnix(loc, 2026, 3, 23, 0, 0),
			localUnix(loc, 2026, 3, 30, 0, 0),
		}
		if got := wantStarts[1] - wantStarts[0]; got != 167*3600 {
			t.Fatalf("week length = %d, want 167h", got)
		}
		runSeriesCase(t, svc, site.ID, loc, UnitWeek, start, end, wantStarts, []int64{1, 1})
	})

	t.Run("London fall back 169h", func(t *testing.T) {
		svc, st, site, loc := newSeriesFixture(t, "Europe/London")
		start := localUnix(loc, 2026, 10, 21, 12, 0)
		end := localUnix(loc, 2026, 10, 28, 12, 0)
		writeSeriesEvents(t, st, site.ID,
			localUnix(loc, 2026, 10, 25, 23, 30),
			localUnix(loc, 2026, 10, 26, 0, 30),
		)
		wantStarts := []int64{
			localUnix(loc, 2026, 10, 19, 0, 0),
			localUnix(loc, 2026, 10, 26, 0, 0),
		}
		if got := wantStarts[1] - wantStarts[0]; got != 169*3600 {
			t.Fatalf("week length = %d, want 169h", got)
		}
		runSeriesCase(t, svc, site.ID, loc, UnitWeek, start, end, wantStarts, []int64{1, 1})
	})
}

func TestSeriesDSTMonthBuckets(t *testing.T) {
	t.Run("New York March to May across spring forward", func(t *testing.T) {
		svc, st, site, loc := newSeriesFixture(t, "America/New_York")
		start := localUnix(loc, 2026, 3, 1, 0, 0)
		end := localUnix(loc, 2026, 5, 1, 12, 0)
		writeSeriesEvents(t, st, site.ID,
			localUnix(loc, 2026, 3, 31, 23, 30), // March, after DST started
			localUnix(loc, 2026, 4, 1, 0, 30),   // April
			localUnix(loc, 2026, 4, 30, 23, 30), // April
			localUnix(loc, 2026, 5, 1, 0, 30),   // May
		)
		wantStarts := []int64{
			localUnix(loc, 2026, 3, 1, 0, 0),
			localUnix(loc, 2026, 4, 1, 0, 0),
			localUnix(loc, 2026, 5, 1, 0, 0),
		}
		// March has 31 days minus one DST hour; April has 30.
		if got := wantStarts[1] - wantStarts[0]; got != (31*24-1)*3600 {
			t.Fatalf("March length = %d, want 743h", got)
		}
		if got := wantStarts[2] - wantStarts[1]; got != 30*24*3600 {
			t.Fatalf("April length = %d, want 720h", got)
		}
		series := runSeriesCase(t, svc, site.ID, loc, UnitMonth, start, end, wantStarts, []int64{1, 2, 1})
		if series.Unit != UnitMonth {
			t.Errorf("unit = %q, want month", series.Unit)
		}
		if series.Range.StartAt != start*1000 || series.Range.EndAt != end*1000 ||
			series.Range.Unit != UnitMonth || series.Range.Timezone != "America/New_York" {
			t.Errorf("range = %+v, want unchanged range metadata", series.Range)
		}
	})

	t.Run("London October to November across fall back", func(t *testing.T) {
		svc, st, site, loc := newSeriesFixture(t, "Europe/London")
		start := localUnix(loc, 2026, 10, 1, 0, 0)
		end := localUnix(loc, 2026, 11, 2, 0, 0)
		writeSeriesEvents(t, st, site.ID,
			localUnix(loc, 2026, 10, 31, 23, 30), // October, after DST ended
			localUnix(loc, 2026, 11, 1, 0, 30),   // November
			localUnix(loc, 2026, 11, 1, 23, 30),  // November
		)
		wantStarts := []int64{
			localUnix(loc, 2026, 10, 1, 0, 0),
			localUnix(loc, 2026, 11, 1, 0, 0),
		}
		// October has 31 days plus one DST hour.
		if got := wantStarts[1] - wantStarts[0]; got != (31*24+1)*3600 {
			t.Fatalf("October length = %d, want 745h", got)
		}
		runSeriesCase(t, svc, site.ID, loc, UnitMonth, start, end, wantStarts, []int64{1, 2})
	})
}

func TestSeriesHourlyBoundariesExact(t *testing.T) {
	// Every local hour boundary, including both occurrences of the repeated
	// fall-back hour, must map events at [boundary, boundary+1h) to itself.
	svc, st, site, loc := newSeriesFixture(t, "America/New_York")
	start := localUnix(loc, 2026, 11, 1, 0, 0)
	end := localUnix(loc, 2026, 11, 2, 0, 0)
	starts := hourlyStarts(start, 25)

	var times []int64
	for i, s := range starts {
		times = append(times, s) // exact boundary belongs to bucket i
		if i > 0 {
			times = append(times, s-1) // one second before belongs to bucket i-1
		}
	}
	times = append(times, end-1) // last second belongs to the last bucket
	writeSeriesEvents(t, st, site.ID, times...)

	wantCounts := make([]int64, len(starts))
	for i := range wantCounts {
		wantCounts[i] = 2
	}
	runSeriesCase(t, svc, site.ID, loc, UnitHour, start, end, starts, wantCounts)
}
