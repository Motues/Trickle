package analytics

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func eventIDs(page *EventsPage) []int64 {
	ids := make([]int64, 0, len(page.Data))
	for _, e := range page.Data {
		ids = append(ids, e.ID)
	}
	return ids
}

func TestEventsCursorPaginationMatchesOffset(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	// Two extra events sharing a timestamp exercise the (created_at, id)
	// tie-breaker across page boundaries.
	if err := d.st.WriteBatch(ctx, nil, []store.Event{
		{WebsiteID: d.site.ID, SessionID: "sA", VisitID: "v1", CreatedAt: at(10, 10, 5), EventType: 1, URLPath: "/tie-a", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "sB", VisitID: "v3", CreatedAt: at(10, 10, 5), EventType: 1, URLPath: "/tie-b", Hostname: "example.com"},
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := d.dayQuery(10)
	first, err := d.svc.Events(ctx, q, EventsQuery{Page: 1, PageSize: 3})
	if err != nil {
		t.Fatalf("Events page 1: %v", err)
	}
	if first.Total != 10 {
		t.Fatalf("total = %d, want 10", first.Total)
	}
	if first.NextCursor == "" {
		t.Fatal("first page has no nextCursor")
	}

	var offsetIDs []int64
	pages := (first.Total + 2) / 3
	for page := 1; int64(page) <= pages; page++ {
		res, err := d.svc.Events(ctx, q, EventsQuery{Page: page, PageSize: 3})
		if err != nil {
			t.Fatalf("Events page %d: %v", page, err)
		}
		offsetIDs = append(offsetIDs, eventIDs(res)...)
	}

	var cursorIDs []int64
	cursor := ""
	for i := 0; i < int(pages)+1; i++ {
		res, err := d.svc.Events(ctx, q, EventsQuery{PageSize: 3, Cursor: cursor})
		if err != nil {
			t.Fatalf("cursor page %d: %v", i+1, err)
		}
		cursorIDs = append(cursorIDs, eventIDs(res)...)
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
		if int64(len(cursorIDs)) > first.Total {
			t.Fatal("cursor pagination returned more rows than total")
		}
	}
	if !reflect.DeepEqual(cursorIDs, offsetIDs) {
		t.Fatalf("cursor IDs = %v, offset IDs = %v", cursorIDs, offsetIDs)
	}

	if _, err := d.svc.Events(ctx, q, EventsQuery{Cursor: "not-a-cursor"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid cursor error = %v, want ErrInvalid", err)
	}
}

func sessionIDs(page *SessionsPage) []string {
	ids := make([]string, 0, len(page.Data))
	for _, s := range page.Data {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestSessionsCursorPaginationMatchesOffset(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	// Two sessions whose last event has the same timestamp exercise the
	// session-id tie-breaker.
	sessions := []store.Session{
		{ID: "tie-b", WebsiteID: d.site.ID, Browser: "Chrome", CreatedAt: at(10, 13, 0)},
		{ID: "tie-a", WebsiteID: d.site.ID, Browser: "Firefox", CreatedAt: at(10, 13, 0)},
	}
	events := []store.Event{
		{WebsiteID: d.site.ID, SessionID: "tie-b", VisitID: "v-tb", CreatedAt: at(10, 13, 0), EventType: 1, URLPath: "/tie-b", Hostname: "example.com"},
		{WebsiteID: d.site.ID, SessionID: "tie-a", VisitID: "v-ta", CreatedAt: at(10, 13, 0), EventType: 1, URLPath: "/tie-a", Hostname: "example.com"},
	}
	if err := d.st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := d.dayQuery(10)
	first, err := d.svc.Sessions(ctx, q, SessionsQuery{Page: 1, PageSize: 2})
	if err != nil {
		t.Fatalf("Sessions page 1: %v", err)
	}
	if first.Total != 6 {
		t.Fatalf("total = %d, want 6", first.Total)
	}
	if first.NextCursor == "" {
		t.Fatal("first page has no nextCursor")
	}

	pages := (first.Total + 1) / 2
	var offsetIDs []string
	for page := 1; int64(page) <= pages; page++ {
		res, err := d.svc.Sessions(ctx, q, SessionsQuery{Page: page, PageSize: 2})
		if err != nil {
			t.Fatalf("Sessions page %d: %v", page, err)
		}
		offsetIDs = append(offsetIDs, sessionIDs(res)...)
	}

	var cursorIDs []string
	cursor := ""
	for i := 0; i < int(pages)+1; i++ {
		res, err := d.svc.Sessions(ctx, q, SessionsQuery{PageSize: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("cursor page %d: %v", i+1, err)
		}
		cursorIDs = append(cursorIDs, sessionIDs(res)...)
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
		if int64(len(cursorIDs)) > first.Total {
			t.Fatal("cursor pagination returned more rows than total")
		}
	}
	if !reflect.DeepEqual(cursorIDs, offsetIDs) {
		t.Fatalf("cursor IDs = %v, offset IDs = %v", cursorIDs, offsetIDs)
	}

	if _, err := d.svc.Sessions(ctx, q, SessionsQuery{Cursor: "not-a-cursor"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid cursor error = %v, want ErrInvalid", err)
	}
}

func explainListQuery(t *testing.T, d *dataset, query string, args []any) string {
	t.Helper()
	rows, err := d.st.Reader().QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN: %v", err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("plan rows: %v", err)
	}
	return strings.Join(lines, "\n")
}

func TestListQueryPlansUseIndexes(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	var capturedQuery string
	var capturedArgs []any
	d.svc.sqlHook = func(query string, args []any) {
		capturedQuery = query
		capturedArgs = append([]any(nil), args...)
	}

	if _, err := d.svc.Events(ctx, d.dayQuery(10), EventsQuery{
		PageSize: 10,
		Cursor:   encodeEventCursor(at(10, 12, 0), 1<<30),
	}); err != nil {
		t.Fatalf("Events: %v", err)
	}
	if strings.Contains(capturedQuery, "OFFSET") {
		t.Fatalf("keyset events query still uses OFFSET: %s", capturedQuery)
	}
	plan := explainListQuery(t, d, capturedQuery, capturedArgs)
	if !strings.Contains(plan, "idx_event_site_time") || strings.Contains(plan, "SCAN event") || strings.Contains(plan, "SCAN e") {
		t.Fatalf("events keyset plan =\n%s", plan)
	}

	if _, err := d.svc.Sessions(ctx, d.dayQuery(10), SessionsQuery{
		PageSize: 10,
		Cursor:   encodeSessionCursor(at(10, 12, 0), "sD"),
	}); err != nil {
		t.Fatalf("Sessions: %v", err)
	}
	if !strings.Contains(capturedQuery, "HAVING") || strings.Contains(capturedQuery, "OFFSET") {
		t.Fatalf("keyset sessions query = %s", capturedQuery)
	}
	plan = explainListQuery(t, d, capturedQuery, capturedArgs)
	if !strings.Contains(plan, "idx_event_site_time") || strings.Contains(plan, "SCAN event") || strings.Contains(plan, "SCAN session") {
		t.Fatalf("sessions keyset plan =\n%s", plan)
	}
}
