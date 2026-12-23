package analytics

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestTodayByWebsitesMatchesPerSiteToday(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "today.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC) // DST spring-forward day in New York

	create := func(name, tz string) *store.Website {
		site, err := st.CreateWebsite(ctx, name, "", tz)
		if err != nil {
			t.Fatalf("CreateWebsite(%s): %v", name, err)
		}
		return site
	}
	utc := create("UTC", "UTC")
	ny := create("New York", "America/New_York")
	sh := create("Shanghai", "Asia/Shanghai")
	empty := create("Empty", "Europe/London")

	nyLoc, _ := time.LoadLocation("America/New_York")
	shLoc, _ := time.LoadLocation("Asia/Shanghai")
	nyToday := time.Date(2026, 3, 8, 0, 0, 0, 0, nyLoc).Unix()
	nyYesterday := time.Date(2026, 3, 7, 23, 59, 0, 0, nyLoc).Unix()
	shToday := time.Date(2026, 3, 8, 0, 0, 0, 0, shLoc).Unix()
	shYesterday := time.Date(2026, 3, 7, 23, 59, 0, 0, shLoc).Unix()

	sessions := []store.Session{
		{ID: "utc-s1", WebsiteID: utc.ID, CreatedAt: now.Add(-time.Hour).Unix()},
		{ID: "ny-s1", WebsiteID: ny.ID, CreatedAt: nyToday},
		{ID: "ny-s2", WebsiteID: ny.ID, CreatedAt: nyYesterday},
		{ID: "sh-s1", WebsiteID: sh.ID, CreatedAt: shToday},
		{ID: "sh-s2", WebsiteID: sh.ID, CreatedAt: shYesterday},
	}
	events := []store.Event{
		// UTC: one pageview today, one yesterday.
		{WebsiteID: utc.ID, SessionID: "utc-s1", VisitID: "v1", CreatedAt: now.Add(-time.Hour).Unix(), EventType: 1, URLPath: "/"},
		{WebsiteID: utc.ID, SessionID: "utc-s1", VisitID: "v2", CreatedAt: now.AddDate(0, 0, -1).Unix(), EventType: 1, URLPath: "/old"},
		// New York: local midnight is 05:00 UTC on the spring-forward day.
		{WebsiteID: ny.ID, SessionID: "ny-s1", VisitID: "v1", CreatedAt: nyToday, EventType: 1, URLPath: "/"},
		{WebsiteID: ny.ID, SessionID: "ny-s1", VisitID: "v1", CreatedAt: nyToday + 60, EventType: 1, URLPath: "/about"},
		{WebsiteID: ny.ID, SessionID: "ny-s2", VisitID: "v2", CreatedAt: nyYesterday, EventType: 1, URLPath: "/yesterday"},
		// Shanghai: local midnight is 16:00 UTC the previous day.
		{WebsiteID: sh.ID, SessionID: "sh-s1", VisitID: "v1", CreatedAt: shToday, EventType: 1, URLPath: "/"},
		{WebsiteID: sh.ID, SessionID: "sh-s2", VisitID: "v2", CreatedAt: shYesterday, EventType: 1, URLPath: "/yesterday"},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	queries := 0
	svc := New(st, Options{
		Now:    func() time.Time { return now },
		Logger: newTestLogger(),
	})
	svc.onQuery = func(string) { queries++ }

	sites := []*store.Website{utc, ny, sh, empty}
	got, err := svc.TodayByWebsites(ctx, sites)
	if err != nil {
		t.Fatalf("TodayByWebsites: %v", err)
	}
	if queries != 1 {
		t.Fatalf("grouped query count = %d, want 1", queries)
	}
	if len(got) != len(sites) {
		t.Fatalf("results = %d, want %d", len(got), len(sites))
	}
	for _, site := range sites {
		want, err := svc.Today(ctx, site)
		if err != nil {
			t.Fatalf("Today(%s): %v", site.ID, err)
		}
		if !reflect.DeepEqual(got[site.ID], want) {
			t.Errorf("TodayByWebsites[%s] = %+v, Today = %+v", site.Name, got[site.ID], want)
		}
	}
	if got[utc.ID].Pageviews != 1 || got[ny.ID].Pageviews != 2 || got[sh.ID].Pageviews != 1 {
		t.Errorf("unexpected pageviews: utc=%+v ny=%+v sh=%+v", got[utc.ID], got[ny.ID], got[sh.ID])
	}
	if got[empty.ID] != (Totals{}) {
		t.Errorf("empty site = %+v, want zero totals", got[empty.ID])
	}

	// An unresolvable timezone is skipped (the list page falls back to zeros),
	// and duplicate website pointers do not add duplicate rows.
	bad := &store.Website{ID: "bad", Timezone: "Not/AZone"}
	dupes := []*store.Website{utc, utc, bad, nil}
	got, err = svc.TodayByWebsites(ctx, dupes)
	if err != nil {
		t.Fatalf("TodayByWebsites(dupes): %v", err)
	}
	if len(got) != 1 || got[utc.ID].Pageviews != 1 {
		t.Fatalf("dupes result = %+v", got)
	}
	emptyResult, err := svc.TodayByWebsites(ctx, nil)
	if err != nil || len(emptyResult) != 0 {
		t.Fatalf("empty TodayByWebsites = %+v, %v", emptyResult, err)
	}
}
