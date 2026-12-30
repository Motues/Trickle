package retention

import (
	"context"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestErrorRetentionIsIndependent(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	insertRows(t, st,
		[]store.Session{{ID: "s1", WebsiteID: site.ID, CreatedAt: now.Add(-30 * 24 * time.Hour).Unix()}},
		[]store.Event{{WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", CreatedAt: now.Add(-30 * 24 * time.Hour).Unix()}},
	)
	ctx := context.Background()
	oldEvent := store.ErrorEvent{
		WebsiteID: site.ID, SessionID: "s1", VisitID: "v1",
		CreatedAt: now.Add(-10 * 24 * time.Hour).Unix(), Fingerprint: "old", Name: "Error",
		Message: "old", EventKey: "err:old",
	}
	newEvent := store.ErrorEvent{
		WebsiteID: site.ID, SessionID: "s1", VisitID: "v1",
		CreatedAt: now.Add(-2 * 24 * time.Hour).Unix(), Fingerprint: "new", Name: "Error",
		Message: "new", EventKey: "err:new",
	}
	if _, err := st.InsertErrorEvent(ctx, oldEvent); err != nil {
		t.Fatalf("insert old error: %v", err)
	}
	if _, err := st.InsertErrorEvent(ctx, newEvent); err != nil {
		t.Fatalf("insert new error: %v", err)
	}
	if _, err := st.UpdateErrorIssue(ctx, site.ID, "old", store.ErrorStatusResolved); err != nil {
		t.Fatalf("resolve old issue: %v", err)
	}
	manager := New(st, Options{
		ErrorsEnabled:      true,
		ErrorRetentionDays: 7,
		Now:                func() time.Time { return now },
		Logger:             quietLogger(),
		BatchSize:          10,
		BatchPause:         -1,
	})
	result, err := manager.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.ErrorsDeleted != 1 {
		t.Fatalf("ErrorsDeleted = %d, want 1", result.ErrorsDeleted)
	}
	// Deleting the last occurrence of "old" also removes its issue row.
	var oldIssues int
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_issue WHERE website_id = ? AND fingerprint = ?`, site.ID, "old",
	).Scan(&oldIssues); err != nil {
		t.Fatalf("count old issues: %v", err)
	}
	if oldIssues != 0 {
		t.Fatalf("orphan issue rows for old = %d, want 0", oldIssues)
	}
	var newStatus string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT status FROM error_issue WHERE website_id = ? AND fingerprint = ?`, site.ID, "new",
	).Scan(&newStatus); err != nil {
		t.Fatalf("read new issue: %v", err)
	}
	if newStatus != store.ErrorStatusUnresolved {
		t.Fatalf("new issue status = %q, want unresolved", newStatus)
	}
	if countEvents(t, st, site.ID) != 1 {
		t.Fatal("error retention deleted pageview events despite RetentionDays=0")
	}
	summary, err := st.ErrorStats(ctx, site.ID)
	if err != nil {
		t.Fatalf("ErrorStats: %v", err)
	}
	if summary.Count != 1 || summary.NewestAt != newEvent.CreatedAt {
		t.Fatalf("remaining error stats = %+v", summary)
	}
	status, err := manager.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !status.Enabled || !status.ErrorsEnabled || status.ErrorRetentionDays != 7 || status.TotalErrorsDeleted != 1 {
		t.Fatalf("status = %+v", status)
	}
}

func TestErrorRetentionKeepsIssueWithRemainingOccurrences(t *testing.T) {
	st := newTestStore(t)
	site := newSite(t, st)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()
	oldEvent := store.ErrorEvent{
		WebsiteID: site.ID, SessionID: "s1", VisitID: "v1",
		CreatedAt: now.Add(-10 * 24 * time.Hour).Unix(), Fingerprint: "mixed",
		Name: "Error", Message: "old", EventKey: "mixed-old",
	}
	newEvent := store.ErrorEvent{
		WebsiteID: site.ID, SessionID: "s1", VisitID: "v1",
		CreatedAt: now.Add(-2 * 24 * time.Hour).Unix(), Fingerprint: "mixed",
		Name: "Error", Message: "new", EventKey: "mixed-new",
	}
	if _, err := st.InsertErrorEvent(ctx, oldEvent); err != nil {
		t.Fatalf("insert old mixed error: %v", err)
	}
	if _, err := st.InsertErrorEvent(ctx, newEvent); err != nil {
		t.Fatalf("insert new mixed error: %v", err)
	}
	if _, err := st.UpdateErrorIssue(ctx, site.ID, "mixed", store.ErrorStatusIgnored); err != nil {
		t.Fatalf("ignore mixed issue: %v", err)
	}
	manager := New(st, Options{
		ErrorsEnabled:      true,
		ErrorRetentionDays: 7,
		Now:                func() time.Time { return now },
		Logger:             quietLogger(),
		BatchSize:          10,
		BatchPause:         -1,
	})
	result, err := manager.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if result.ErrorsDeleted != 1 {
		t.Fatalf("ErrorsDeleted = %d, want 1", result.ErrorsDeleted)
	}
	var status string
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT status FROM error_issue WHERE website_id = ? AND fingerprint = ?`, site.ID, "mixed",
	).Scan(&status); err != nil {
		t.Fatalf("read mixed issue: %v", err)
	}
	if status != store.ErrorStatusIgnored {
		t.Fatalf("mixed issue status = %q, want ignored", status)
	}
}
