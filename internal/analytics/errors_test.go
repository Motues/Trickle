package analytics

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// newErrorDataset builds a small error dataset with resolved, ignored,
// unresolved and missing issue rows across three environments.
func newErrorDataset(t *testing.T) (*Service, *store.Store, *store.Website) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "errors.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Errors", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	events := []store.ErrorEvent{
		{
			WebsiteID: site.ID, SessionID: "s1", VisitID: "v1",
			CreatedAt: at(10, 10, 0), Fingerprint: "fp-resolved", Name: "TypeError",
			Message: "TypeError: cannot read", PagePath: "/checkout", Release: "v2",
			Environment: "production", Browser: "Chrome",
		},
		{
			WebsiteID: site.ID, SessionID: "s3", VisitID: "v3",
			CreatedAt: at(10, 11, 0), Fingerprint: "fp-resolved", Name: "TypeError",
			Message: "TypeError: cannot read staging", PagePath: "/checkout", Release: "v2",
			Environment: "staging", Browser: "Chrome",
		},
		{
			WebsiteID: site.ID, SessionID: "s2", VisitID: "v2",
			CreatedAt: at(10, 10, 30), Fingerprint: "fp-ignored", Name: "RangeError",
			Message: "Ignored failure", PagePath: "/home", Release: "v1",
			Environment: "production", Browser: "Firefox",
		},
		{
			WebsiteID: site.ID, SessionID: "s2", VisitID: "v2",
			CreatedAt: at(10, 10, 45), Fingerprint: "fp-default", Name: "Error",
			Message: "Default unresolved", PagePath: "/home", Release: "v1",
			Environment: "production", Browser: "Firefox",
		},
		{
			WebsiteID: site.ID, SessionID: "s3", VisitID: "v3",
			CreatedAt: at(10, 11, 30), Fingerprint: "fp-missing", Name: "Error",
			Message: "Missing issue row", PagePath: "/pricing", Release: "v1",
			Environment: "staging", Browser: "Chrome",
		},
		{
			WebsiteID: site.ID, SessionID: "s4", VisitID: "v4",
			CreatedAt: at(10, 12, 0), Fingerprint: "fp-search", Name: "TypeError",
			Message: "cannot read search", PagePath: "/checkout", Release: "v2",
			Environment: "production", Browser: "Chrome",
		},
		{
			WebsiteID: site.ID, SessionID: "s5", VisitID: "v5",
			CreatedAt: at(10, 12, 30), Fingerprint: "fp-no-env", Name: "Error",
			Message: "No env", PagePath: "/", Release: "v3",
			Environment: "", Browser: "Edge",
		},
	}
	for _, event := range events {
		if _, err := st.InsertErrorEvent(ctx, event); err != nil {
			t.Fatalf("InsertErrorEvent: %v", err)
		}
	}
	if _, err := st.UpdateErrorIssue(ctx, site.ID, "fp-resolved", store.ErrorStatusResolved); err != nil {
		t.Fatalf("resolve fp-resolved: %v", err)
	}
	if _, err := st.UpdateErrorIssue(ctx, site.ID, "fp-ignored", store.ErrorStatusIgnored); err != nil {
		t.Fatalf("ignore fp-ignored: %v", err)
	}
	// Simulate an event whose issue row is absent (pre-migration data): the
	// read path must treat it as unresolved.
	if _, err := st.Writer().ExecContext(ctx,
		`DELETE FROM error_issue WHERE website_id = ? AND fingerprint = ?`,
		site.ID, "fp-missing"); err != nil {
		t.Fatalf("delete fp-missing issue: %v", err)
	}
	svc := New(st, Options{Now: func() time.Time { return baseDay.Add(12 * time.Hour) }, Logger: newTestLogger()})
	return svc, st, site
}

func errorQuery(siteID string) Query {
	return Query{
		WebsiteID: siteID,
		Start:     at(10, 0, 0),
		End:       at(11, 0, 0),
		Unit:      UnitHour,
		Loc:       time.UTC,
	}
}

func groupByFingerprint(t *testing.T, groups []ErrorGroup, fingerprint string) ErrorGroup {
	t.Helper()
	for _, group := range groups {
		if group.Fingerprint == fingerprint {
			return group
		}
	}
	t.Fatalf("group %q not found in %+v", fingerprint, groups)
	return ErrorGroup{}
}

func dimensionValue(dims []ErrorDimension, value string) (ErrorDimension, bool) {
	for _, dim := range dims {
		if dim.Value == value {
			return dim, true
		}
	}
	return ErrorDimension{}, false
}

func seriesTotal(series []ErrorTrendPoint) int64 {
	var total int64
	for _, point := range series {
		total += point.Count
	}
	return total
}

func TestErrorsOverviewStatusEnvironmentAndDimensions(t *testing.T) {
	svc, _, site := newErrorDataset(t)
	ctx := context.Background()
	q := errorQuery(site.ID)

	result, err := svc.Errors(ctx, q, ErrorsQuery{})
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if result.Total != 7 || result.Sessions != 5 {
		t.Fatalf("totals = %d/%d, want 7/5", result.Total, result.Sessions)
	}
	if seriesTotal(result.Series) != 7 {
		t.Fatalf("series total = %d, want 7", seriesTotal(result.Series))
	}
	if len(result.Groups) != 6 {
		t.Fatalf("groups = %+v, want 6", result.Groups)
	}
	if result.Groups[0].Fingerprint != "fp-resolved" || result.Groups[0].Count != 2 {
		t.Fatalf("top group = %+v", result.Groups[0])
	}
	if result.Groups[0].Status != store.ErrorStatusResolved {
		t.Fatalf("fp-resolved status = %q", result.Groups[0].Status)
	}
	if got := groupByFingerprint(t, result.Groups, "fp-ignored"); got.Status != store.ErrorStatusIgnored {
		t.Fatalf("fp-ignored status = %q", got.Status)
	}
	if got := groupByFingerprint(t, result.Groups, "fp-missing"); got.Status != store.ErrorStatusUnresolved {
		t.Fatalf("fp-missing status = %q, want unresolved", got.Status)
	}
	if got := groupByFingerprint(t, result.Groups, "fp-default"); got.Status != store.ErrorStatusUnresolved {
		t.Fatalf("fp-default status = %q, want unresolved", got.Status)
	}

	// Empty environments are skipped, matching the other breakdowns.
	if len(result.Environments) != 2 {
		t.Fatalf("environments = %+v", result.Environments)
	}
	prod, ok := dimensionValue(result.Environments, "production")
	if !ok || prod.Count != 4 || prod.Sessions != 3 {
		t.Fatalf("production environment = %+v (found=%v), want count 4 sessions 3", prod, ok)
	}
	staging, ok := dimensionValue(result.Environments, "staging")
	if !ok || staging.Count != 2 || staging.Sessions != 1 {
		t.Fatalf("staging environment = %+v (found=%v), want count 2 sessions 1", staging, ok)
	}
	if _, ok := dimensionValue(result.Environments, ""); ok {
		t.Fatal("empty environment should not be reported")
	}
	if _, ok := dimensionValue(result.Releases, "v2"); !ok {
		t.Fatalf("releases = %+v", result.Releases)
	}
	if _, ok := dimensionValue(result.Pages, "/checkout"); !ok {
		t.Fatalf("pages = %+v", result.Pages)
	}
	if _, ok := dimensionValue(result.Browsers, "Chrome"); !ok {
		t.Fatalf("browsers = %+v", result.Browsers)
	}
}

func TestErrorsStatusAndEnvironmentFiltersCombine(t *testing.T) {
	svc, _, site := newErrorDataset(t)
	ctx := context.Background()
	q := errorQuery(site.ID)

	cases := []struct {
		name         string
		query        ErrorsQuery
		wantTotal    int64
		wantSessions int64
		wantGroups   []string
		wantStatus   map[string]string
		wantEnvCount int64
	}{
		{
			name: "status resolved", query: ErrorsQuery{Status: "resolved"},
			wantTotal: 2, wantSessions: 2, wantGroups: []string{"fp-resolved"},
			wantStatus: map[string]string{"fp-resolved": "resolved"}, wantEnvCount: 2,
		},
		{
			name: "status ignored", query: ErrorsQuery{Status: "ignored"},
			wantTotal: 1, wantSessions: 1, wantGroups: []string{"fp-ignored"},
			wantStatus: map[string]string{"fp-ignored": "ignored"}, wantEnvCount: 1,
		},
		{
			name: "status unresolved includes missing issue rows", query: ErrorsQuery{Status: "unresolved"},
			wantTotal: 4, wantSessions: 4,
			wantGroups: []string{"fp-no-env", "fp-search", "fp-missing", "fp-default"},
			wantStatus: map[string]string{
				"fp-no-env": "unresolved", "fp-search": "unresolved",
				"fp-missing": "unresolved", "fp-default": "unresolved",
			},
			wantEnvCount: 3,
		},
		{
			name: "environment staging", query: ErrorsQuery{Environment: "staging"},
			wantTotal: 2, wantSessions: 1, wantGroups: []string{"fp-resolved", "fp-missing"},
			wantStatus:   map[string]string{"fp-resolved": "resolved", "fp-missing": "unresolved"},
			wantEnvCount: 2,
		},
		{
			name:      "status resolved and environment staging",
			query:     ErrorsQuery{Status: "resolved", Environment: "staging"},
			wantTotal: 1, wantSessions: 1, wantGroups: []string{"fp-resolved"},
			wantStatus: map[string]string{"fp-resolved": "resolved"}, wantEnvCount: 1,
		},
		{
			name:      "status ignored and environment production",
			query:     ErrorsQuery{Status: "ignored", Environment: "production"},
			wantTotal: 1, wantSessions: 1, wantGroups: []string{"fp-ignored"},
			wantStatus: map[string]string{"fp-ignored": "ignored"}, wantEnvCount: 1,
		},
		{
			name:      "environment is an exact match",
			query:     ErrorsQuery{Environment: "prod"},
			wantTotal: 0, wantSessions: 0, wantGroups: nil, wantEnvCount: 0,
		},
		{
			name: "status resolved plus release page browser and search",
			query: ErrorsQuery{
				Status: "resolved", Environment: "production", Release: "v2",
				Page: "/checkout", Browser: "Chrome", Search: "cannot",
			},
			wantTotal: 1, wantSessions: 1, wantGroups: []string{"fp-resolved"},
			wantStatus: map[string]string{"fp-resolved": "resolved"}, wantEnvCount: 1,
		},
		{
			name:      "search combines with environment across statuses",
			query:     ErrorsQuery{Environment: "production", Search: "cannot"},
			wantTotal: 2, wantSessions: 2, wantGroups: []string{"fp-resolved", "fp-search"},
			wantStatus:   map[string]string{"fp-resolved": "resolved", "fp-search": "unresolved"},
			wantEnvCount: 2,
		},
		{
			name:      "search with resolved status excludes unresolved matches",
			query:     ErrorsQuery{Status: "resolved", Search: "cannot"},
			wantTotal: 2, wantSessions: 2, wantGroups: []string{"fp-resolved"},
			wantStatus: map[string]string{"fp-resolved": "resolved"}, wantEnvCount: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := svc.Errors(ctx, q, tc.query)
			if err != nil {
				t.Fatalf("Errors: %v", err)
			}
			if result.Total != tc.wantTotal || result.Sessions != tc.wantSessions {
				t.Fatalf("totals = %d/%d, want %d/%d", result.Total, result.Sessions, tc.wantTotal, tc.wantSessions)
			}
			if seriesTotal(result.Series) != tc.wantTotal {
				t.Fatalf("series total = %d, want %d", seriesTotal(result.Series), tc.wantTotal)
			}
			if len(result.Groups) != len(tc.wantGroups) {
				t.Fatalf("groups = %+v, want %v", result.Groups, tc.wantGroups)
			}
			for _, fingerprint := range tc.wantGroups {
				group := groupByFingerprint(t, result.Groups, fingerprint)
				if want := tc.wantStatus[fingerprint]; group.Status != want {
					t.Fatalf("group %s status = %q, want %q", fingerprint, group.Status, want)
				}
			}
			var envCount int64
			for _, dim := range result.Environments {
				envCount += dim.Count
			}
			if envCount != tc.wantEnvCount {
				t.Fatalf("environment counts = %+v, want total %d", result.Environments, tc.wantEnvCount)
			}
			if result.Groups == nil || result.Series == nil || result.Releases == nil ||
				result.Pages == nil || result.Browsers == nil || result.Environments == nil {
				t.Fatalf("result contains nil slices: %+v", result)
			}
		})
	}
}

func TestErrorsInvalidStatusAndStatusChange(t *testing.T) {
	svc, st, site := newErrorDataset(t)
	ctx := context.Background()
	q := errorQuery(site.ID)

	for _, status := range []string{"bogus", "RESOLVED", " resolved "} {
		if _, err := svc.Errors(ctx, q, ErrorsQuery{Status: status}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("status %q error = %v, want ErrInvalid", status, err)
		}
	}

	// Changing a status updates the list and detail views immediately.
	if _, err := st.UpdateErrorIssue(ctx, site.ID, "fp-ignored", store.ErrorStatusResolved); err != nil {
		t.Fatalf("resolve fp-ignored: %v", err)
	}
	result, err := svc.Errors(ctx, q, ErrorsQuery{Status: "resolved"})
	if err != nil {
		t.Fatalf("Errors: %v", err)
	}
	if result.Total != 3 || len(result.Groups) != 2 {
		t.Fatalf("resolved result = total %d groups %+v", result.Total, result.Groups)
	}
	if got := groupByFingerprint(t, result.Groups, "fp-ignored"); got.Status != store.ErrorStatusResolved {
		t.Fatalf("fp-ignored status after update = %q", got.Status)
	}
}

func TestErrorDetailReturnsStatusAndSessionID(t *testing.T) {
	svc, _, site := newErrorDataset(t)
	ctx := context.Background()
	q := errorQuery(site.ID)

	detail, err := svc.ErrorDetail(ctx, q, "fp-resolved")
	if err != nil {
		t.Fatalf("ErrorDetail: %v", err)
	}
	if detail.Group.Status != store.ErrorStatusResolved || detail.Group.Count != 2 {
		t.Fatalf("detail group = %+v", detail.Group)
	}
	if len(detail.Occurrences) != 2 {
		t.Fatalf("occurrences = %+v", detail.Occurrences)
	}
	if detail.Occurrences[0].CreatedAt < detail.Occurrences[1].CreatedAt {
		t.Fatalf("occurrences not newest first: %+v", detail.Occurrences)
	}
	if detail.Occurrences[0].SessionID != "s3" || detail.Occurrences[1].SessionID != "s1" {
		t.Fatalf("occurrence session ids = %q/%q, want s3/s1",
			detail.Occurrences[0].SessionID, detail.Occurrences[1].SessionID)
	}

	missing, err := svc.ErrorDetail(ctx, q, "fp-missing")
	if err != nil {
		t.Fatalf("ErrorDetail missing issue: %v", err)
	}
	if missing.Group.Status != store.ErrorStatusUnresolved {
		t.Fatalf("missing-issue group status = %q, want unresolved", missing.Group.Status)
	}
	if len(missing.Occurrences) != 1 || missing.Occurrences[0].SessionID != "s3" {
		t.Fatalf("missing-issue occurrences = %+v", missing.Occurrences)
	}

	if _, err := svc.ErrorDetail(ctx, q, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing fingerprint error = %v, want ErrNotFound", err)
	}
}
