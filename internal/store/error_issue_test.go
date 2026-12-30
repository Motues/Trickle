package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

func insertTestError(t *testing.T, st *Store, websiteID, sessionID, fingerprint, eventKey string, createdAt int64) bool {
	t.Helper()
	inserted, err := st.InsertErrorEvent(context.Background(), ErrorEvent{
		WebsiteID: websiteID, SessionID: sessionID, VisitID: "v1",
		CreatedAt: createdAt, Fingerprint: fingerprint, Name: "Error",
		Message: "boom", EventKey: eventKey,
	})
	if err != nil {
		t.Fatalf("InsertErrorEvent(%s): %v", fingerprint, err)
	}
	return inserted
}

func errorIssueRow(t *testing.T, st *Store, websiteID, fingerprint string) (string, int64) {
	t.Helper()
	var status string
	var updatedAt int64
	err := st.Reader().QueryRowContext(context.Background(),
		`SELECT status, updated_at FROM error_issue WHERE website_id = ? AND fingerprint = ?`,
		websiteID, fingerprint).Scan(&status, &updatedAt)
	if err != nil {
		t.Fatalf("query error_issue(%s): %v", fingerprint, err)
	}
	return status, updatedAt
}

func TestErrorIssueLifecycleAndNewEventsPreserveStatus(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site := mustWebsite(t, st)

	if !insertTestError(t, st, site.ID, "s1", "fp-one", "err:1", 1_700_000_000) {
		t.Fatal("first event insert was ignored")
	}
	status, _ := errorIssueRow(t, st, site.ID, "fp-one")
	if status != ErrorStatusUnresolved {
		t.Fatalf("new issue status = %q, want unresolved", status)
	}

	// A tracker retry with the same event_key must not insert or change status.
	if insertTestError(t, st, site.ID, "s1", "fp-one", "err:1", 1_700_000_000) {
		t.Fatal("duplicate event_key was inserted")
	}
	if status, _ := errorIssueRow(t, st, site.ID, "fp-one"); status != ErrorStatusUnresolved {
		t.Fatalf("status after retry = %q, want unresolved", status)
	}

	updatedAt, err := st.UpdateErrorIssue(ctx, site.ID, "fp-one", ErrorStatusResolved)
	if err != nil {
		t.Fatalf("UpdateErrorIssue resolved: %v", err)
	}
	if updatedAt <= 0 {
		t.Fatalf("updatedAt = %d, want positive unix seconds", updatedAt)
	}
	status, storedUpdatedAt := errorIssueRow(t, st, site.ID, "fp-one")
	if status != ErrorStatusResolved || storedUpdatedAt != updatedAt {
		t.Fatalf("stored issue = %q/%d, want resolved/%d", status, storedUpdatedAt, updatedAt)
	}

	// New occurrences for a resolved fingerprint keep the decision.
	if !insertTestError(t, st, site.ID, "s2", "fp-one", "err:2", 1_700_000_100) {
		t.Fatal("second event insert was ignored")
	}
	status, preservedUpdatedAt := errorIssueRow(t, st, site.ID, "fp-one")
	if status != ErrorStatusResolved || preservedUpdatedAt != updatedAt {
		t.Fatalf("new event changed issue to %q/%d, want resolved/%d", status, preservedUpdatedAt, updatedAt)
	}

	// A second fingerprint gets its own unresolved row.
	insertTestError(t, st, site.ID, "s3", "fp-two", "err:3", 1_700_000_200)
	if status, _ := errorIssueRow(t, st, site.ID, "fp-two"); status != ErrorStatusUnresolved {
		t.Fatalf("fp-two status = %q, want unresolved", status)
	}

	// Update is an upsert: a missing issue row is inserted with the new status.
	if _, err := st.Writer().ExecContext(ctx,
		`DELETE FROM error_issue WHERE website_id = ? AND fingerprint = ?`, site.ID, "fp-two"); err != nil {
		t.Fatalf("delete fp-two issue: %v", err)
	}
	if _, err := st.UpdateErrorIssue(ctx, site.ID, "fp-two", ErrorStatusIgnored); err != nil {
		t.Fatalf("upsert fp-two: %v", err)
	}
	if status, _ := errorIssueRow(t, st, site.ID, "fp-two"); status != ErrorStatusIgnored {
		t.Fatalf("fp-two upserted status = %q, want ignored", status)
	}

	if _, err := st.UpdateErrorIssue(ctx, site.ID, "fp-one", "bogus"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad status error = %v, want ErrInvalid", err)
	}
	if _, err := st.UpdateErrorIssue(ctx, site.ID, "", ErrorStatusResolved); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty fingerprint error = %v, want ErrInvalid", err)
	}
	longFingerprint := strings.Repeat("x", 129)
	if _, err := st.UpdateErrorIssue(ctx, site.ID, longFingerprint, ErrorStatusResolved); !errors.Is(err, ErrInvalid) {
		t.Fatalf("long fingerprint error = %v, want ErrInvalid", err)
	}
	if ValidErrorFingerprint("") || ValidErrorFingerprint(longFingerprint) || !ValidErrorFingerprint("fp-one") {
		t.Fatal("ValidErrorFingerprint accepted invalid or rejected valid fingerprints")
	}
}

func TestErrorFingerprintExistsIsSiteScopedAndIgnoresTime(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site := mustWebsite(t, st)
	other, err := st.CreateWebsite(ctx, "Other", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite other: %v", err)
	}
	insertTestError(t, st, site.ID, "s1", "fp-one", "err:1", 1)

	for _, tc := range []struct {
		name        string
		websiteID   string
		fingerprint string
		want        bool
		wantErr     bool
	}{
		{"existing", site.ID, "fp-one", true, false},
		{"missing fingerprint", site.ID, "fp-missing", false, false},
		{"other site", other.ID, "fp-one", false, false},
		{"empty fingerprint", site.ID, "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exists, err := st.ErrorFingerprintExists(ctx, tc.websiteID, tc.fingerprint)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("ErrorFingerprintExists error = %v, want ErrInvalid", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ErrorFingerprintExists: %v", err)
			}
			if exists != tc.want {
				t.Fatalf("exists = %v, want %v", exists, tc.want)
			}
		})
	}
}

func TestErrorIssueStatusPersistsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "error-issue.db")
	st, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	site, err := st.CreateWebsite(ctx, "Persist", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	insertTestError(t, st, site.ID, "s1", "fp-persist", "err:1", 1_700_000_000)
	updatedAt, err := st.UpdateErrorIssue(ctx, site.ID, "fp-persist", ErrorStatusResolved)
	if err != nil {
		t.Fatalf("UpdateErrorIssue: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(path, DefaultOptions())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	st = reopened
	status, gotUpdatedAt := errorIssueRow(t, st, site.ID, "fp-persist")
	if status != ErrorStatusResolved || gotUpdatedAt != updatedAt {
		t.Fatalf("status after reopen = %q/%d, want resolved/%d", status, gotUpdatedAt, updatedAt)
	}
	// Another occurrence after restart still keeps the stored decision.
	insertTestError(t, st, site.ID, "s2", "fp-persist", "err:2", 1_700_000_100)
	if status, _ := errorIssueRow(t, st, site.ID, "fp-persist"); status != ErrorStatusResolved {
		t.Fatalf("status after new event = %q, want resolved", status)
	}
}

func TestDeleteOrphanErrorIssues(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site := mustWebsite(t, st)
	insertTestError(t, st, site.ID, "s1", "fp-keep", "err:1", 1_700_000_000)
	insertTestError(t, st, site.ID, "s1", "fp-orphan", "err:2", 1_700_000_000)
	if _, err := st.UpdateErrorIssue(ctx, site.ID, "fp-orphan", ErrorStatusResolved); err != nil {
		t.Fatalf("resolve fp-orphan: %v", err)
	}
	if _, err := st.Writer().ExecContext(ctx,
		`DELETE FROM error_event WHERE website_id = ? AND fingerprint = ?`, site.ID, "fp-orphan"); err != nil {
		t.Fatalf("delete orphan event: %v", err)
	}
	removed, err := st.DeleteOrphanErrorIssues(ctx)
	if err != nil {
		t.Fatalf("DeleteOrphanErrorIssues: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if status, _ := errorIssueRow(t, st, site.ID, "fp-keep"); status != ErrorStatusUnresolved {
		t.Fatalf("fp-keep status = %q, want unresolved", status)
	}
	var count int
	if err := st.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_issue WHERE website_id = ? AND fingerprint = ?`, site.ID, "fp-orphan",
	).Scan(&count); err != nil {
		t.Fatalf("count fp-orphan: %v", err)
	}
	if count != 0 {
		t.Fatalf("orphan issue rows = %d, want 0", count)
	}
}

func TestPurgeWebsiteRemovesErrorIssues(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	site := mustWebsite(t, st)
	insertTestError(t, st, site.ID, "s1", "fp-one", "err:1", 1_700_000_000)
	if _, err := st.UpdateErrorIssue(ctx, site.ID, "fp-one", ErrorStatusResolved); err != nil {
		t.Fatalf("UpdateErrorIssue: %v", err)
	}
	if err := st.SoftDeleteWebsite(ctx, site.ID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}
	if _, err := st.PurgeWebsite(ctx, site.ID); err != nil {
		t.Fatalf("PurgeWebsite: %v", err)
	}
	for _, table := range []string{"error_event", "error_issue"} {
		var count int
		if err := st.Reader().QueryRowContext(ctx,
			`SELECT COUNT(*) FROM `+table+` WHERE website_id = ?`, site.ID).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("%s rows after purge = %d, want 0", table, count)
		}
	}
}

func TestErrorIssueMigrationBackfillAndRollback(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t, false)
	if err := initGoose(); err != nil {
		t.Fatalf("initGoose: %v", err)
	}
	if err := goose.UpToContext(ctx, st.Writer(), ".", 13); err != nil {
		t.Fatalf("migrate to 13: %v", err)
	}
	site := mustWebsite(t, st)
	seed := []struct {
		fingerprint string
		createdAt   int64
	}{
		{"fp-a", 100},
		{"fp-a", 300},
		{"fp-b", 200},
	}
	for _, row := range seed {
		if _, err := st.Writer().ExecContext(ctx,
			`INSERT INTO error_event (website_id, session_id, visit_id, created_at, fingerprint)
			 VALUES (?, 's1', 'v1', ?, ?)`,
			site.ID, row.createdAt, row.fingerprint); err != nil {
			t.Fatalf("insert legacy error event: %v", err)
		}
	}

	if err := goose.UpContext(ctx, st.Writer(), "."); err != nil {
		t.Fatalf("migrate to latest: %v", err)
	}
	for fingerprint, wantUpdatedAt := range map[string]int64{"fp-a": 300, "fp-b": 200} {
		status, updatedAt := errorIssueRow(t, st, site.ID, fingerprint)
		if status != ErrorStatusUnresolved || updatedAt != wantUpdatedAt {
			t.Fatalf("%s backfill = %q/%d, want unresolved/%d", fingerprint, status, updatedAt, wantUpdatedAt)
		}
	}
	var issueCount int
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_issue WHERE website_id = ?`, site.ID).Scan(&issueCount); err != nil {
		t.Fatalf("count backfilled issues: %v", err)
	}
	if issueCount != 2 {
		t.Fatalf("backfilled issues = %d, want 2", issueCount)
	}

	// Rolling back 00015 drops the issue table without touching error events.
	if err := goose.DownToContext(ctx, st.Writer(), ".", 14); err != nil {
		t.Fatalf("rollback 00015: %v", err)
	}
	var tableCount int
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'error_issue'`,
	).Scan(&tableCount); err != nil {
		t.Fatalf("check error_issue after rollback: %v", err)
	}
	if tableCount != 0 {
		t.Fatal("error_issue table still exists after rollback")
	}
	var eventCount int
	if err := st.Writer().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM error_event WHERE website_id = ?`, site.ID).Scan(&eventCount); err != nil {
		t.Fatalf("count events after rollback: %v", err)
	}
	if eventCount != len(seed) {
		t.Fatalf("error events after rollback = %d, want %d", eventCount, len(seed))
	}
}
