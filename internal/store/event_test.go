package store

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func mustWebsite(t *testing.T, st *Store) *Website {
	t.Helper()
	w, err := st.CreateWebsite(context.Background(), "events", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	return w
}

func loadSession(t *testing.T, st *Store, id string) Session {
	t.Helper()
	var s Session
	err := st.Writer().QueryRowContext(context.Background(),
		`SELECT id, website_id, browser, os, device, screen, language, country, region, city, distinct_id, props, created_at
		 FROM session WHERE id = ?`, id,
	).Scan(
		&s.ID, &s.WebsiteID, &s.Browser, &s.OS, &s.Device, &s.Screen, &s.Language,
		&s.Country, &s.Region, &s.City, &s.DistinctID, &s.Props, &s.CreatedAt,
	)
	if err != nil {
		t.Fatalf("load session %q: %v", id, err)
	}
	return s
}

func TestWriteBatchRoundTrip(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	lcp := 1234.5
	cls := 0.02
	events := []Event{
		{
			WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 1_700_000_000,
			URLPath: "/", URLQuery: "utm_source=hn", PageTitle: "Home",
			Hostname: "example.com", ReferrerDomain: "news.ycombinator.com",
			UTMSource: "hn", Props: `{"plan":"free"}`,
		},
		{
			WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 1_700_000_010,
			EventType: EventTypeCustom, EventName: "signup", Tag: "cta",
			URLPath: "/pricing", Props: `{"plan":"pro"}`,
			LCP: &lcp, CLS: &cls,
		},
	}
	sessions := []Session{{
		ID: "s1", WebsiteID: w.ID, Browser: "Chrome", OS: "Windows",
		Device: "desktop", Screen: "1920x1080", Language: "zh-CN",
		Country: "CN", Region: "Zhejiang", City: "Hangzhou",
		DistinctID: "visitor-1", Props: `{"role":"dev"}`, CreatedAt: 1_700_000_000,
	}}

	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	n, err := st.CountEvents(ctx, w.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if n != 2 {
		t.Fatalf("CountEvents = %d, want 2", n)
	}

	got, err := st.ListEvents(ctx, w.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ListEvents returned %d, want 2", len(got))
	}

	// Newest first.
	newest := got[0]
	if newest.EventName != "signup" || newest.EventType != EventTypeCustom {
		t.Errorf("newest event = %+v", newest)
	}
	if newest.LCP == nil || *newest.LCP != lcp {
		t.Errorf("LCP = %v, want %v", newest.LCP, lcp)
	}
	if newest.CLS == nil || *newest.CLS != cls {
		t.Errorf("CLS = %v, want %v", newest.CLS, cls)
	}
	if newest.Tag != "cta" {
		t.Errorf("Tag = %q", newest.Tag)
	}
	if newest.Props != `{"plan":"pro"}` {
		t.Errorf("Props = %q", newest.Props)
	}

	oldest := got[1]
	if oldest.EventType != EventTypePageView {
		t.Errorf("default event type = %d, want %d", oldest.EventType, EventTypePageView)
	}
	if oldest.URLQuery != "utm_source=hn" || oldest.UTMSource != "hn" {
		t.Errorf("query/utm not stored: %+v", oldest)
	}
	if oldest.ReferrerDomain != "news.ycombinator.com" {
		t.Errorf("referrer domain = %q", oldest.ReferrerDomain)
	}
	if oldest.LCP != nil || oldest.INP != nil {
		t.Errorf("expected NULL web vitals, got %+v", oldest)
	}
}

func TestWriteBatchDeduplicatesSessions(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	sessions := []Session{
		{ID: "dup", WebsiteID: w.ID, Browser: "Firefox", CreatedAt: 100},
		{ID: "dup", WebsiteID: w.ID, Browser: "Firefox", CreatedAt: 100},
	}
	if err := st.WriteBatch(ctx, sessions, nil); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	var count int
	if err := st.Writer().QueryRowContext(ctx, `SELECT COUNT(*) FROM session`).Scan(&count); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if count != 1 {
		t.Fatalf("session count = %d, want 1", count)
	}
}

func TestWriteBatchMergesDuplicateSessions(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	// Within one batch the first copy wins for identity, props and created_at,
	// while later copies fill attributes the first copy left empty.
	sessions := []Session{
		{ID: "dup", WebsiteID: w.ID, Browser: "Firefox", DistinctID: "first-user", Props: `{"first":true}`, CreatedAt: 100},
		{ID: "dup", WebsiteID: w.ID, Browser: "Chrome", OS: "Linux", Country: "DE", Region: "Berlin", City: "Berlin", DistinctID: "second-user", Props: `{"second":true}`, CreatedAt: 200},
		{ID: "dup", WebsiteID: w.ID, Browser: "Safari", OS: "macOS", Country: "US", Language: "de-DE", DistinctID: "third-user", Props: `{"third":true}`, CreatedAt: 300},
	}
	if err := st.WriteBatch(ctx, sessions, nil); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	var count int
	if err := st.Writer().QueryRowContext(ctx, `SELECT COUNT(*) FROM session`).Scan(&count); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if count != 1 {
		t.Fatalf("session count = %d, want 1", count)
	}

	got := loadSession(t, st, "dup")
	if got.Browser != "Firefox" {
		t.Errorf("browser = %q, want first non-empty Firefox", got.Browser)
	}
	if got.OS != "Linux" || got.Country != "DE" || got.Region != "Berlin" || got.City != "Berlin" || got.Language != "de-DE" {
		t.Errorf("merged attributes = %+v, want empty fields filled and non-empty kept", got)
	}
	if got.DistinctID != "first-user" || got.Props != `{"first":true}` || got.CreatedAt != 100 {
		t.Errorf("identity/props/created_at = %q/%q/%d, want first copy", got.DistinctID, got.Props, got.CreatedAt)
	}
}

func TestSessionConflictBackfillsEmptyAttributes(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	// First request: GeoIP lookup failed and no client hints arrived, so every
	// fillable attribute is empty. The distinct ID/props are still recorded.
	if err := st.WriteBatch(ctx, []Session{{
		ID: "s1", WebsiteID: w.ID, DistinctID: "visitor-1",
		Props: `{"first":true}`, CreatedAt: 100,
	}}, nil); err != nil {
		t.Fatalf("first WriteBatch: %v", err)
	}

	// Later request for the same session: GeoIP succeeds and the UA/screen are
	// available. Empty attributes must be filled, while identity/props stay.
	if err := st.WriteBatch(ctx, []Session{{
		ID: "s1", WebsiteID: w.ID,
		Browser: "Chrome", OS: "macOS", Device: "desktop", Screen: "1440x900",
		Language: "en-US", Country: "US", Region: "California", City: "Los Angeles",
		DistinctID: "visitor-2", Props: `{"second":true}`, CreatedAt: 200,
	}}, nil); err != nil {
		t.Fatalf("second WriteBatch: %v", err)
	}

	got := loadSession(t, st, "s1")
	if got.Browser != "Chrome" || got.OS != "macOS" || got.Device != "desktop" ||
		got.Screen != "1440x900" || got.Language != "en-US" ||
		got.Country != "US" || got.Region != "California" || got.City != "Los Angeles" {
		t.Errorf("attributes = %+v, want all empty attributes backfilled", got)
	}
	if got.DistinctID != "visitor-1" || got.Props != `{"first":true}` || got.CreatedAt != 100 {
		t.Errorf("identity/props/created_at = %q/%q/%d, want first values", got.DistinctID, got.Props, got.CreatedAt)
	}
}

func TestSessionConflictKeepsConfirmedAttributes(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	if err := st.WriteBatch(ctx, []Session{{
		ID: "s1", WebsiteID: w.ID,
		Browser: "Firefox", OS: "Windows", Country: "CN", Region: "Beijing", City: "Beijing",
		CreatedAt: 100,
	}}, nil); err != nil {
		t.Fatalf("first WriteBatch: %v", err)
	}

	// Confirmed values must not be overwritten; only the empty fields fill.
	if err := st.WriteBatch(ctx, []Session{{
		ID: "s1", WebsiteID: w.ID,
		Browser: "Chrome", OS: "macOS", Device: "mobile", Screen: "390x844",
		Language: "ja-JP", Country: "US", Region: "California", City: "Los Angeles",
		CreatedAt: 200,
	}}, nil); err != nil {
		t.Fatalf("second WriteBatch: %v", err)
	}

	got := loadSession(t, st, "s1")
	if got.Browser != "Firefox" || got.OS != "Windows" || got.Country != "CN" ||
		got.Region != "Beijing" || got.City != "Beijing" {
		t.Errorf("confirmed attributes were overwritten: %+v", got)
	}
	if got.Device != "mobile" || got.Screen != "390x844" || got.Language != "ja-JP" {
		t.Errorf("empty attributes not filled: %+v", got)
	}
}

func TestSessionConflictSkipsNoopUpdates(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	totalChanges := func() int64 {
		t.Helper()
		var n int64
		if err := st.Writer().QueryRowContext(ctx, `SELECT total_changes()`).Scan(&n); err != nil {
			t.Fatalf("total_changes: %v", err)
		}
		return n
	}

	full := Session{
		ID: "s1", WebsiteID: w.ID,
		Browser: "Firefox", OS: "Windows", Device: "desktop", Screen: "1920x1080",
		Language: "zh-CN", Country: "CN", Region: "Beijing", City: "Beijing",
		DistinctID: "visitor-1", Props: `{"plan":"free"}`, CreatedAt: 100,
	}
	if err := st.WriteBatch(ctx, []Session{full}, nil); err != nil {
		t.Fatalf("initial WriteBatch: %v", err)
	}

	// Repeating a fully populated session, even with different values or
	// identity, must skip the UPDATE entirely instead of rewriting the row.
	baseline := totalChanges()
	repeats := []Session{
		full,
		{
			ID: "s1", WebsiteID: w.ID,
			Browser: "Chrome", OS: "macOS", Device: "mobile", Screen: "390x844",
			Language: "en-US", Country: "US", Region: "California", City: "Los Angeles",
			DistinctID: "visitor-2", Props: `{"plan":"pro"}`, CreatedAt: 200,
		},
		{ID: "s1", WebsiteID: w.ID, DistinctID: "visitor-3", Props: `{"plan":"team"}`, CreatedAt: 300},
	}
	for i, repeat := range repeats {
		if err := st.WriteBatch(ctx, []Session{repeat}, nil); err != nil {
			t.Fatalf("repeat %d WriteBatch: %v", i, err)
		}
	}
	if got := totalChanges(); got != baseline {
		t.Errorf("total_changes grew by %d for no-op conflicts, want 0", got-baseline)
	}

	// An actually empty field must still produce one update.
	if err := st.WriteBatch(ctx, []Session{{ID: "s2", WebsiteID: w.ID, Browser: "Edge", CreatedAt: 100}}, nil); err != nil {
		t.Fatalf("seed s2: %v", err)
	}
	baseline = totalChanges()
	if err := st.WriteBatch(ctx, []Session{{
		ID: "s2", WebsiteID: w.ID, Browser: "Chrome", Country: "JP", CreatedAt: 200,
	}}, nil); err != nil {
		t.Fatalf("backfill s2: %v", err)
	}
	if got := totalChanges(); got != baseline+1 {
		t.Errorf("total_changes grew by %d for a real backfill, want 1", got-baseline)
	}
	got := loadSession(t, st, "s2")
	if got.Browser != "Edge" || got.Country != "JP" {
		t.Errorf("s2 = %+v, want browser kept and country filled", got)
	}
}

func TestSessionConflictDoesNotCrossWebsites(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w1 := mustWebsite(t, st)
	w2, err := st.CreateWebsite(ctx, "other", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	if err := st.WriteBatch(ctx, []Session{{ID: "shared", WebsiteID: w1.ID, Browser: "Firefox", CreatedAt: 100}}, nil); err != nil {
		t.Fatalf("first WriteBatch: %v", err)
	}
	// The same ID under another website must be a no-op, not a backfill of the
	// first website's row.
	if err := st.WriteBatch(ctx, []Session{{ID: "shared", WebsiteID: w2.ID, Browser: "Chrome", Country: "US", CreatedAt: 200}}, nil); err != nil {
		t.Fatalf("cross-site WriteBatch: %v", err)
	}

	got := loadSession(t, st, "shared")
	if got.WebsiteID != w1.ID || got.Browser != "Firefox" || got.Country != "" {
		t.Errorf("session = %+v, want original website row unchanged", got)
	}
}

func TestConcurrentSessionBackfill(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	// Start with an empty session (first request GeoIP/UA failed), then race
	// batches that each carry a different attribute. Every empty field must be
	// filled exactly once and identity/props must keep the first values.
	if err := st.WriteBatch(ctx, []Session{{
		ID: "race-backfill", WebsiteID: w.ID, DistinctID: "visitor-1",
		Props: `{"first":true}`, CreatedAt: 100,
	}}, nil); err != nil {
		t.Fatalf("seed race-backfill: %v", err)
	}
	fields := []Session{
		{ID: "race-backfill", WebsiteID: w.ID, Browser: "Chrome"},
		{ID: "race-backfill", WebsiteID: w.ID, OS: "Linux"},
		{ID: "race-backfill", WebsiteID: w.ID, Device: "desktop"},
		{ID: "race-backfill", WebsiteID: w.ID, Screen: "1920x1080"},
		{ID: "race-backfill", WebsiteID: w.ID, Language: "en-US"},
		{ID: "race-backfill", WebsiteID: w.ID, Country: "US"},
		{ID: "race-backfill", WebsiteID: w.ID, Region: "California"},
		{ID: "race-backfill", WebsiteID: w.ID, City: "Los Angeles"},
	}

	// A second session starts fully confirmed; racing different values must
	// never overwrite any of them.
	if err := st.WriteBatch(ctx, []Session{{
		ID: "race-fixed", WebsiteID: w.ID,
		Browser: "Firefox", OS: "Windows", Device: "desktop", Screen: "2560x1440",
		Language: "zh-CN", Country: "CN", Region: "Shanghai", City: "Shanghai",
		CreatedAt: 100,
	}}, nil); err != nil {
		t.Fatalf("seed race-fixed: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(fields)+8)
	for _, s := range fields {
		wg.Add(1)
		go func(s Session) {
			defer wg.Done()
			if err := st.WriteBatch(ctx, []Session{s}, nil); err == nil {
				return
			} else {
				errCh <- err
			}
		}(s)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			override := Session{
				ID: "race-fixed", WebsiteID: w.ID,
				Browser: fmt.Sprintf("Browser%d", i), OS: fmt.Sprintf("OS%d", i),
				Device: fmt.Sprintf("Device%d", i), Screen: fmt.Sprintf("Screen%d", i),
				Language: fmt.Sprintf("lang%d", i), Country: fmt.Sprintf("C%d", i),
				Region: fmt.Sprintf("R%d", i), City: fmt.Sprintf("City%d", i),
			}
			if err := st.WriteBatch(ctx, []Session{override}, nil); err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent WriteBatch: %v", err)
	}

	backfilled := loadSession(t, st, "race-backfill")
	if backfilled.Browser != "Chrome" || backfilled.OS != "Linux" || backfilled.Device != "desktop" ||
		backfilled.Screen != "1920x1080" || backfilled.Language != "en-US" ||
		backfilled.Country != "US" || backfilled.Region != "California" || backfilled.City != "Los Angeles" {
		t.Errorf("concurrent backfill = %+v, want all fields filled", backfilled)
	}
	if backfilled.DistinctID != "visitor-1" || backfilled.Props != `{"first":true}` || backfilled.CreatedAt != 100 {
		t.Errorf("concurrent backfill identity/props/created_at = %q/%q/%d, want first values",
			backfilled.DistinctID, backfilled.Props, backfilled.CreatedAt)
	}

	fixed := loadSession(t, st, "race-fixed")
	if fixed.Browser != "Firefox" || fixed.OS != "Windows" || fixed.Device != "desktop" ||
		fixed.Screen != "2560x1440" || fixed.Language != "zh-CN" ||
		fixed.Country != "CN" || fixed.Region != "Shanghai" || fixed.City != "Shanghai" {
		t.Errorf("confirmed session was overwritten under concurrency: %+v", fixed)
	}
}

func TestWriteBatchAcrossChunks(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	const total = 250 // two full chunks plus one partial
	events := make([]Event, 0, total)
	for i := 0; i < total; i++ {
		events = append(events, Event{
			WebsiteID: w.ID, SessionID: "s1", VisitID: "v1",
			CreatedAt: int64(1_700_000_000 + i), URLPath: "/",
		})
	}
	if err := st.WriteBatch(ctx, []Session{{ID: "s1", WebsiteID: w.ID}}, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	n, err := st.CountEvents(ctx, w.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if n != total {
		t.Fatalf("CountEvents = %d, want %d", n, total)
	}
}

func TestEventForeignKey(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()

	err := st.WriteBatch(ctx, nil, []Event{{
		WebsiteID: "does-not-exist", SessionID: "s1", VisitID: "v1",
		CreatedAt: 1, URLPath: "/",
	}})
	if err == nil {
		t.Fatal("event for unknown website was accepted, want a foreign key error")
	}
	if !strings.Contains(strings.ToUpper(err.Error()), "FOREIGN KEY") {
		t.Fatalf("error = %v, want a FOREIGN KEY failure", err)
	}
}

func TestUpdateSessionIdentity(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	if err := st.WriteBatch(ctx, []Session{{ID: "s1", WebsiteID: w.ID}}, nil); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if err := st.UpdateSessionIdentity(ctx, w.ID, "s1", "user-42", `{"plan":"team"}`); err != nil {
		t.Fatalf("UpdateSessionIdentity: %v", err)
	}

	var distinctID, props string
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT distinct_id, props FROM session WHERE id = 's1'`).Scan(&distinctID, &props); err != nil {
		t.Fatalf("select session: %v", err)
	}
	if distinctID != "user-42" || props != `{"plan":"team"}` {
		t.Errorf("session identity = %q/%q", distinctID, props)
	}
}

func TestInsertEventConvenience(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	if err := st.InsertEvent(ctx, Event{
		WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 1, URLPath: "/x",
	}); err != nil {
		t.Fatalf("InsertEvent: %v", err)
	}
	n, err := st.CountEvents(ctx, w.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if n != 1 {
		t.Fatalf("CountEvents = %d, want 1", n)
	}
}

func TestConcurrentWrites(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	const (
		writers        = 8
		batchesPerProc = 20
		eventsPerBatch = 8
	)
	want := int64(writers * batchesPerProc * eventsPerBatch)

	var wg sync.WaitGroup
	errCh := make(chan error, writers)

	for p := 0; p < writers; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			sessionID := fmt.Sprintf("s-%d", p)
			if err := st.WriteBatch(ctx, []Session{{ID: sessionID, WebsiteID: w.ID}}, nil); err != nil {
				errCh <- err
				return
			}
			for b := 0; b < batchesPerProc; b++ {
				events := make([]Event, 0, eventsPerBatch)
				for i := 0; i < eventsPerBatch; i++ {
					events = append(events, Event{
						WebsiteID: w.ID, SessionID: sessionID,
						VisitID:   fmt.Sprintf("v-%d-%d", p, b),
						CreatedAt: int64(1_700_000_000 + b*100 + i),
						URLPath:   "/concurrent",
					})
				}
				if err := st.WriteBatch(ctx, nil, events); err != nil {
					errCh <- err
					return
				}
			}
		}(p)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent write: %v", err)
	}

	got, err := st.CountEvents(ctx, w.ID)
	if err != nil {
		t.Fatalf("CountEvents: %v", err)
	}
	if got != want {
		t.Fatalf("CountEvents = %d, want %d", got, want)
	}
	if err := st.IntegrityCheck(ctx); err != nil {
		t.Fatalf("IntegrityCheck: %v", err)
	}
}
