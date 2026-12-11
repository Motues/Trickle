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
