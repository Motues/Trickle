package store

import (
	"context"
	"testing"
)

func TestVisitSourceAttribution(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	w := mustWebsite(t, st)

	sessions := []Session{{ID: "s1", WebsiteID: w.ID}}
	events := []Event{
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 100, URLPath: "/landing", ReferrerDomain: "google.com", ReferrerPath: "/search"},
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 101, URLPath: "/pricing"},
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v2", CreatedAt: 200, URLPath: "/direct"},
		{WebsiteID: w.ID, SessionID: "s1", VisitID: "v3", CreatedAt: 300, URLPath: "/other", ReferrerDomain: "news.ycombinator.com", ReferrerPath: "/item"},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	// A later batch for an already-attributed visit must keep the original source.
	if err := st.InsertEvent(ctx, Event{
		WebsiteID: w.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 102, URLPath: "/later",
	}); err != nil {
		t.Fatalf("InsertEvent: %v", err)
	}

	rows, err := st.Reader().QueryContext(ctx,
		`SELECT visit_id, url_path, referrer_domain, entry_referrer_domain, entry_referrer_path
		 FROM event WHERE website_id = ? ORDER BY created_at, id`, w.ID)
	if err != nil {
		t.Fatalf("query events: %v", err)
	}
	defer rows.Close()

	type row struct {
		visit, path, raw, entryDomain, entryPath string
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.visit, &r.path, &r.raw, &r.entryDomain, &r.entryPath); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("events = %d, want 5", len(got))
	}
	want := []row{
		{"v1", "/landing", "google.com", "google.com", "/search"},
		{"v1", "/pricing", "", "google.com", "/search"},
		{"v1", "/later", "", "google.com", "/search"},
		{"v2", "/direct", "", "", ""},
		{"v3", "/other", "news.ycombinator.com", "news.ycombinator.com", "/item"},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
