package store

import (
	"context"
	"errors"
	"testing"
)

func TestDeleteSessionCascade(t *testing.T) {
	st, err := Open(t.TempDir()+"/session-delete.db", DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	ws, err := st.CreateWebsite(ctx, "Delete", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	other, err := st.CreateWebsite(ctx, "Other", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite other: %v", err)
	}

	sessions := []Session{
		{ID: "s1", WebsiteID: ws.ID, DistinctID: "visitor", CreatedAt: 100},
		{ID: "s2", WebsiteID: ws.ID, DistinctID: "visitor", CreatedAt: 200},
		{ID: "os1", WebsiteID: other.ID, CreatedAt: 300},
	}
	events := []Event{
		{WebsiteID: ws.ID, SessionID: "s1", VisitID: "v1", CreatedAt: 101, EventType: 1, URLPath: "/a", ReferrerDomain: "google.com"},
		{WebsiteID: ws.ID, SessionID: "s1", VisitID: "v2", CreatedAt: 102, EventType: 1, URLPath: "/b", ReferrerDomain: "bing.com"},
		// s2 shares v1; deleting s1 must leave v1's visit source intact.
		{WebsiteID: ws.ID, SessionID: "s2", VisitID: "v1", CreatedAt: 201, EventType: 1, URLPath: "/a"},
		{WebsiteID: ws.ID, SessionID: "s2", VisitID: "v3", CreatedAt: 202, EventType: 1, URLPath: "/c", ReferrerDomain: "twitter.com"},
		{WebsiteID: other.ID, SessionID: "os1", VisitID: "ov1", CreatedAt: 301, EventType: 1, URLPath: "/x", ReferrerDomain: "google.com"},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	insertError := func(sessionID, page, fingerprint string) {
		t.Helper()
		if _, err := st.InsertErrorEvent(ctx, ErrorEvent{
			WebsiteID: ws.ID, SessionID: sessionID, VisitID: "v1", CreatedAt: 110,
			Fingerprint: fingerprint, Name: "Error", Message: page, PagePath: page,
		}); err != nil {
			t.Fatalf("InsertErrorEvent(%s): %v", fingerprint, err)
		}
	}
	insertError("s1", "/a", "fp-one")
	insertError("s1", "/a", "fp-shared")
	insertError("s2", "/a", "fp-shared")
	insertError("s2", "/a", "fp-remaining")
	if _, err := st.UpdateErrorIssue(ctx, ws.ID, "fp-shared", ErrorStatusResolved); err != nil {
		t.Fatalf("UpdateErrorIssue: %v", err)
	}

	result, err := st.DeleteSession(ctx, ws.ID, "s1")
	if err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if result != (SessionDeleteResult{EventsDeleted: 2, ErrorsDeleted: 2, VisitSourcesDeleted: 1, ErrorIssuesDeleted: 1}) {
		t.Fatalf("result = %+v", result)
	}

	// The deleted session and its events/errors are gone.
	var sessionsLeft int
	if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM session WHERE id = 's1'`).Scan(&sessionsLeft); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessionsLeft != 0 {
		t.Errorf("s1 session rows = %d, want 0", sessionsLeft)
	}
	var eventsLeft, errorsLeft int
	if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM event WHERE session_id = 's1'`).Scan(&eventsLeft); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM error_event WHERE session_id = 's1'`).Scan(&errorsLeft); err != nil {
		t.Fatalf("count errors: %v", err)
	}
	if eventsLeft != 0 || errorsLeft != 0 {
		t.Errorf("s1 events/errors = %d/%d, want 0/0", eventsLeft, errorsLeft)
	}

	// The shared visit v1 keeps its attribution because s2 still has an event;
	// v2 has no remaining event and its source row is removed.
	var v1, v2, v3 int
	for _, tc := range []struct {
		visit string
		want  int
		dst   *int
	}{{"v1", 1, &v1}, {"v2", 0, &v2}, {"v3", 1, &v3}} {
		if err := st.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM visit_source WHERE website_id = ? AND visit_id = ?`, ws.ID, tc.visit).Scan(tc.dst); err != nil {
			t.Fatalf("count visit_source %s: %v", tc.visit, err)
		}
		if *tc.dst != tc.want {
			t.Errorf("visit_source %s = %d, want %d", tc.visit, *tc.dst, tc.want)
		}
	}

	// Other sessions of the same distinct ID and other websites are untouched.
	for _, q := range []string{
		`SELECT COUNT(*) FROM event WHERE session_id = 's2'`,
		`SELECT COUNT(*) FROM error_event WHERE session_id = 's2'`,
		`SELECT COUNT(*) FROM event WHERE session_id = 'os1'`,
		`SELECT COUNT(*) FROM visit_source WHERE website_id = '` + other.ID + `'`,
	} {
		var n int
		if err := st.Reader().QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if n == 0 {
			t.Errorf("%s returned 0", q)
		}
	}

	// Orphan issue fp-one is gone; the still-observed shared issue keeps its
	// resolved status and fp-remaining remains.
	issues := map[string]string{}
	rows, err := st.Reader().QueryContext(ctx, `SELECT fingerprint, status FROM error_issue WHERE website_id = ?`, ws.ID)
	if err != nil {
		t.Fatalf("query issues: %v", err)
	}
	for rows.Next() {
		var fp, status string
		if err := rows.Scan(&fp, &status); err != nil {
			rows.Close()
			t.Fatalf("scan issue: %v", err)
		}
		issues[fp] = status
	}
	rows.Close()
	if _, ok := issues["fp-one"]; ok {
		t.Errorf("orphan issue fp-one still present: %v", issues)
	}
	if issues["fp-shared"] != ErrorStatusResolved {
		t.Errorf("fp-shared status = %q, want resolved", issues["fp-shared"])
	}
	if issues["fp-remaining"] != ErrorStatusUnresolved {
		t.Errorf("fp-remaining = %v", issues)
	}

	// A session id that does not belong to the website is not found and does
	// not delete anything.
	if _, err := st.DeleteSession(ctx, other.ID, "s2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-site delete err = %v, want ErrNotFound", err)
	}
	if _, err := st.DeleteSession(ctx, ws.ID, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing delete err = %v, want ErrNotFound", err)
	}
}
