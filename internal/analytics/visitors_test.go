package analytics

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func seedVisitorProfile(t *testing.T, d *dataset) *store.Website {
	t.Helper()
	ctx := context.Background()
	other, err := d.st.CreateWebsite(ctx, "Other", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	sessions := []store.Session{
		{ID: "vp1", WebsiteID: d.site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop", DistinctID: "user-42", CreatedAt: at(10, 10, 0)},
		{ID: "vp2", WebsiteID: d.site.ID, Browser: "Firefox", OS: "macOS", Device: "mobile", DistinctID: "user-42", CreatedAt: at(10, 10, 30)},
		{ID: "vp3", WebsiteID: d.site.ID, Browser: "Safari", OS: "iOS", Device: "mobile", DistinctID: "user-7", CreatedAt: at(10, 10, 0)},
		{ID: "vp4", WebsiteID: other.ID, Browser: "Chrome", OS: "Linux", Device: "desktop", DistinctID: "user-42", CreatedAt: at(10, 10, 0)},
	}
	events := []store.Event{
		{WebsiteID: d.site.ID, SessionID: "vp1", VisitID: "vv1", CreatedAt: at(10, 10, 0), EventType: 1, URLPath: "/"},
		{WebsiteID: d.site.ID, SessionID: "vp1", VisitID: "vv1", CreatedAt: at(10, 10, 5), EventType: 1, URLPath: "/about"},
		{WebsiteID: d.site.ID, SessionID: "vp1", VisitID: "vv1", CreatedAt: at(10, 10, 6), EventType: 2, URLPath: "/about", EventName: "signup"},
		{WebsiteID: d.site.ID, SessionID: "vp2", VisitID: "vv2", CreatedAt: at(10, 10, 30), EventType: 1, URLPath: "/pricing"},
		{WebsiteID: d.site.ID, SessionID: "vp3", VisitID: "vv3", CreatedAt: at(10, 10, 0), EventType: 1, URLPath: "/secret"},
		{WebsiteID: other.ID, SessionID: "vp4", VisitID: "vv4", CreatedAt: at(10, 10, 0), EventType: 1, URLPath: "/other"},
	}
	if err := d.st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	return other
}

func TestVisitorProfile(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	_ = d
	other := seedVisitorProfile(t, d)
	ctx := context.Background()
	q := d.dayQuery(10)

	profile, err := d.svc.VisitorProfile(ctx, q, VisitorQuery{DistinctID: "user-42"})
	if err != nil {
		t.Fatalf("VisitorProfile: %v", err)
	}
	wantTotals := VisitorTotals{Sessions: 2, Visits: 2, Pageviews: 3, Events: 1, FirstSeen: at(10, 10, 0), LastSeen: at(10, 10, 30)}
	if profile.Totals != wantTotals {
		t.Fatalf("totals = %+v, want %+v", profile.Totals, wantTotals)
	}
	if profile.SessionTotal != 2 || profile.TimelineTotal != 4 {
		t.Fatalf("totals = %d/%d", profile.SessionTotal, profile.TimelineTotal)
	}
	if len(profile.Sessions) != 2 || profile.Sessions[0].ID != "vp2" || profile.Sessions[1].ID != "vp1" {
		t.Fatalf("sessions order = %+v", profile.Sessions)
	}
	if profile.Sessions[0].Visits != 1 || profile.Sessions[0].Pageviews != 1 {
		t.Fatalf("session row = %+v", profile.Sessions[0])
	}
	if len(profile.Timeline) != 4 || profile.Timeline[0].URLPath != "/pricing" || profile.Timeline[0].VisitID != "vv2" {
		t.Fatalf("timeline = %+v", profile.Timeline)
	}
	if profile.Timeline[2].URLPath != "/about" || profile.Timeline[3].URLPath != "/" {
		t.Fatalf("timeline tail = %+v", profile.Timeline[2:])
	}

	// The other website's session with the same distinct ID must not leak.
	otherProfile, err := d.svc.VisitorProfile(ctx, Query{WebsiteID: other.ID, Start: q.Start, End: q.End, Unit: UnitDay, Loc: d.loc}, VisitorQuery{DistinctID: "user-42"})
	if err != nil {
		t.Fatalf("other VisitorProfile: %v", err)
	}
	if len(otherProfile.Sessions) != 1 || otherProfile.Sessions[0].ID != "vp4" || otherProfile.Totals.Pageviews != 1 {
		t.Fatalf("other profile leaked: %+v", otherProfile)
	}

	paged, err := d.svc.VisitorProfile(ctx, q, VisitorQuery{DistinctID: "user-42", Page: 2, PageSize: 1, TimelinePage: 2, TimelinePageSize: 2})
	if err != nil {
		t.Fatalf("paged VisitorProfile: %v", err)
	}
	if len(paged.Sessions) != 1 || paged.Sessions[0].ID != "vp1" || paged.SessionPage != 2 || paged.SessionSize != 1 {
		t.Fatalf("paged sessions = %+v", paged)
	}
	if len(paged.Timeline) != 2 || paged.Timeline[0].URLPath != "/about" || paged.Timeline[0].EventType != 1 || paged.Timeline[1].URLPath != "/" || paged.TimelinePage != 2 || paged.TimelineSize != 2 {
		t.Fatalf("paged timeline = %+v", paged.Timeline)
	}

	clamped, err := d.svc.VisitorProfile(ctx, q, VisitorQuery{DistinctID: "user-42", PageSize: 1000, TimelinePageSize: 1000})
	if err != nil {
		t.Fatalf("clamped VisitorProfile: %v", err)
	}
	if clamped.SessionSize != maxVisitorPageSize || clamped.TimelineSize != maxVisitorTimelineSize {
		t.Fatalf("page sizes = %d/%d", clamped.SessionSize, clamped.TimelineSize)
	}

	// One filter and match=any still scope the outer distinct ID.
	filtered := q
	filtered.Match = FilterMatchAny
	filtered.Filters = []Filter{{Field: "path", Op: "eq", Value: "/about"}, {Field: "country", Op: "eq", Value: "Nope"}}
	filteredProfile, err := d.svc.VisitorProfile(ctx, filtered, VisitorQuery{DistinctID: "user-42"})
	if err != nil {
		t.Fatalf("filtered VisitorProfile: %v", err)
	}
	if filteredProfile.Totals.Sessions != 1 || len(filteredProfile.Sessions) != 1 || filteredProfile.Sessions[0].ID != "vp1" || filteredProfile.Totals.Pageviews != 1 {
		t.Fatalf("filtered profile = %+v", filteredProfile)
	}

	empty, err := d.svc.VisitorProfile(ctx, q, VisitorQuery{DistinctID: "nobody"})
	if err != nil {
		t.Fatalf("unknown VisitorProfile: %v", err)
	}
	if empty.Totals.Sessions != 0 || len(empty.Sessions) != 0 || len(empty.Timeline) != 0 {
		t.Fatalf("unknown profile not empty: %+v", empty)
	}

	if _, err := d.svc.VisitorProfile(ctx, q, VisitorQuery{DistinctID: "   "}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty distinct ID err = %v, want ErrInvalid", err)
	}
}
