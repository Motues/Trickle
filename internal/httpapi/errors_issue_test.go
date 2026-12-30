package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/store"
)

func seedErrorIssueFixtures(t *testing.T, s *testServer, base time.Time) {
	t.Helper()
	seedErrors(t, s, base)
	ctx := context.Background()
	extra := []store.ErrorEvent{
		{
			WebsiteID: s.site.ID, SessionID: "s2", VisitID: "v2",
			CreatedAt: base.Add(-20 * time.Minute).Unix(), Fingerprint: "fp-three",
			Name: "RangeError", Message: "staging boom", PagePath: "/pricing",
			Release: "v1.0", Environment: "staging", Browser: "Chrome", EventKey: "err:4",
		},
		{
			WebsiteID: s.site.ID, SessionID: "s3", VisitID: "v3",
			CreatedAt: base.Add(-15 * time.Minute).Unix(), Fingerprint: "fp-four",
			Name: "TypeError", Message: "staging cannot read", PagePath: "/home",
			Release: "v1.0", Environment: "staging", Browser: "Firefox", EventKey: "err:5",
		},
		{
			WebsiteID: s.site.ID, SessionID: "s3", VisitID: "v3",
			CreatedAt: base.Add(-5 * time.Minute).Unix(), Fingerprint: "fp-five",
			Name: "Error", Message: "dev boom", PagePath: "/home",
			Release: "v2.0", Environment: "development", Browser: "Chrome", EventKey: "err:6",
		},
	}
	for _, event := range extra {
		if _, err := s.st.InsertErrorEvent(ctx, event); err != nil {
			t.Fatalf("InsertErrorEvent: %v", err)
		}
	}
}

type errorStatusPatchBody struct {
	Fingerprint string `json:"fingerprint"`
	Status      string `json:"status"`
	UpdatedAt   int64  `json:"updatedAt"`
}

func fetchErrorsResult(t *testing.T, client *http.Client, s *testServer, rawQuery string) analytics.ErrorsResult {
	t.Helper()
	url := fmt.Sprintf("%s/api/websites/%s/errors?%s", s.ts.URL, s.site.ID, rawQuery)
	status, _, raw := doClientJSON(t, client, http.MethodGet, url, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET errors = %d, body = %s", status, raw)
	}
	var result analytics.ErrorsResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode errors: %v (%s)", err, raw)
	}
	return result
}

func fetchErrorDetail(t *testing.T, client *http.Client, s *testServer, fingerprint, rawQuery string) analytics.ErrorDetailResult {
	t.Helper()
	url := fmt.Sprintf("%s/api/websites/%s/errors/%s?%s", s.ts.URL, s.site.ID, fingerprint, rawQuery)
	status, _, raw := doClientJSON(t, client, http.MethodGet, url, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET error detail = %d, body = %s", status, raw)
	}
	var detail analytics.ErrorDetailResult
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatalf("decode error detail: %v (%s)", err, raw)
	}
	return detail
}

func patchErrorStatus(t *testing.T, client *http.Client, s *testServer, fingerprint, status string, headers map[string]string) (int, errorStatusPatchBody, []byte) {
	t.Helper()
	url := fmt.Sprintf("%s/api/websites/%s/errors/%s", s.ts.URL, s.site.ID, fingerprint)
	code, _, raw := doClientJSON(t, client, http.MethodPatch, url, map[string]any{"status": status}, headers)
	var body errorStatusPatchBody
	if code == http.StatusOK {
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("decode patch response: %v (%s)", err, raw)
		}
	}
	return code, body, raw
}

func doRawJSON(t *testing.T, client *http.Client, method, url, body string, headers map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, payload
}

func mustFindErrorGroup(t *testing.T, groups []analytics.ErrorGroup, fingerprint string) analytics.ErrorGroup {
	t.Helper()
	for _, group := range groups {
		if group.Fingerprint == fingerprint {
			return group
		}
	}
	t.Fatalf("group %q not found in %+v", fingerprint, groups)
	return analytics.ErrorGroup{}
}

func mustFindErrorDimension(t *testing.T, dims []analytics.ErrorDimension, value string) analytics.ErrorDimension {
	t.Helper()
	for _, dim := range dims {
		if dim.Value == value {
			return dim
		}
	}
	t.Fatalf("dimension %q not found in %+v", value, dims)
	return analytics.ErrorDimension{}
}

func TestErrorsAPIStatusEnvironmentAndCombinedFilters(t *testing.T) {
	s := newTestServerConfig(t, func(c *config.Config) { c.ErrorsEnabled = true })
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	seedErrorIssueFixtures(t, s, base)
	client := s.login(t)
	query := fmt.Sprintf("startAt=%d&endAt=%d&unit=hour",
		base.Add(-3*time.Hour).UnixMilli(), base.UnixMilli())

	overview := fetchErrorsResult(t, client, s, query)
	if overview.Total != 6 || overview.Sessions != 3 {
		t.Fatalf("totals = %d/%d, want 6/3", overview.Total, overview.Sessions)
	}
	if len(overview.Groups) != 5 {
		t.Fatalf("groups = %+v, want 5", overview.Groups)
	}
	if len(overview.Environments) != 3 {
		t.Fatalf("environments = %+v, want 3", overview.Environments)
	}
	if prod := mustFindErrorDimension(t, overview.Environments, "production"); prod.Count != 3 {
		t.Fatalf("production = %+v, want count 3", prod)
	}
	if staging := mustFindErrorDimension(t, overview.Environments, "staging"); staging.Count != 2 {
		t.Fatalf("staging = %+v, want count 2", staging)
	}
	if dev := mustFindErrorDimension(t, overview.Environments, "development"); dev.Count != 1 {
		t.Fatalf("development = %+v, want count 1", dev)
	}

	// Resolve fp-one and fp-three, ignore fp-two; the rest stay unresolved.
	code, body, raw := patchErrorStatus(t, client, s, "fp-one", store.ErrorStatusResolved, csrf())
	if code != http.StatusOK {
		t.Fatalf("patch fp-one = %d, body = %s", code, raw)
	}
	if body.Fingerprint != "fp-one" || body.Status != store.ErrorStatusResolved {
		t.Fatalf("patch response = %+v", body)
	}
	nowMs := time.Now().UnixMilli()
	if body.UpdatedAt < nowMs-60_000 || body.UpdatedAt > nowMs+60_000 {
		t.Fatalf("updatedAt = %d, want unix milliseconds near %d", body.UpdatedAt, nowMs)
	}
	if code, _, raw := patchErrorStatus(t, client, s, "fp-two", store.ErrorStatusIgnored, csrf()); code != http.StatusOK {
		t.Fatalf("patch fp-two = %d, body = %s", code, raw)
	}
	if code, _, raw := patchErrorStatus(t, client, s, "fp-three", store.ErrorStatusResolved, csrf()); code != http.StatusOK {
		t.Fatalf("patch fp-three = %d, body = %s", code, raw)
	}

	cases := []struct {
		name         string
		query        string
		wantTotal    int64
		wantSessions int64
		wantGroups   []string
		wantStatus   map[string]string
		wantEnv      map[string]int64
	}{
		{
			name: "status resolved", query: query + "&status=resolved",
			wantTotal: 3, wantSessions: 2, wantGroups: []string{"fp-one", "fp-three"},
			wantStatus: map[string]string{"fp-one": "resolved", "fp-three": "resolved"},
			wantEnv:    map[string]int64{"production": 2, "staging": 1},
		},
		{
			name: "status ignored", query: query + "&status=ignored",
			wantTotal: 1, wantSessions: 1, wantGroups: []string{"fp-two"},
			wantStatus: map[string]string{"fp-two": "ignored"},
			wantEnv:    map[string]int64{"production": 1},
		},
		{
			name: "status unresolved", query: query + "&status=unresolved",
			wantTotal: 2, wantSessions: 1, wantGroups: []string{"fp-four", "fp-five"},
			wantStatus: map[string]string{"fp-four": "unresolved", "fp-five": "unresolved"},
			wantEnv:    map[string]int64{"staging": 1, "development": 1},
		},
		{
			name: "environment staging", query: query + "&environment=staging",
			wantTotal: 2, wantSessions: 2, wantGroups: []string{"fp-three", "fp-four"},
			wantStatus: map[string]string{"fp-three": "resolved", "fp-four": "unresolved"},
			wantEnv:    map[string]int64{"staging": 2},
		},
		{
			name:      "status resolved and environment staging",
			query:     query + "&status=resolved&environment=staging",
			wantTotal: 1, wantSessions: 1, wantGroups: []string{"fp-three"},
			wantStatus: map[string]string{"fp-three": "resolved"},
			wantEnv:    map[string]int64{"staging": 1},
		},
		{
			name:      "status ignored and environment production",
			query:     query + "&status=ignored&environment=production",
			wantTotal: 1, wantSessions: 1, wantGroups: []string{"fp-two"},
			wantStatus: map[string]string{"fp-two": "ignored"},
			wantEnv:    map[string]int64{"production": 1},
		},
		{
			name:      "status resolved and release page browser search",
			query:     query + "&status=resolved&environment=production&release=v1.1&page=/checkout&browser=Firefox&search=cannot",
			wantTotal: 1, wantSessions: 1, wantGroups: []string{"fp-one"},
			wantStatus: map[string]string{"fp-one": "resolved"},
			wantEnv:    map[string]int64{"production": 1},
		},
		{
			name:      "search combines with environment",
			query:     query + "&environment=staging&search=cannot",
			wantTotal: 1, wantSessions: 1, wantGroups: []string{"fp-four"},
			wantStatus: map[string]string{"fp-four": "unresolved"},
			wantEnv:    map[string]int64{"staging": 1},
		},
		{
			name:      "search combines with status",
			query:     query + "&status=resolved&search=cannot",
			wantTotal: 2, wantSessions: 2, wantGroups: []string{"fp-one"},
			wantStatus: map[string]string{"fp-one": "resolved"},
			wantEnv:    map[string]int64{"production": 2},
		},
		{
			name:      "empty result keeps arrays",
			query:     query + "&status=resolved&environment=development",
			wantTotal: 0, wantSessions: 0, wantGroups: nil,
			wantStatus: map[string]string{},
			wantEnv:    map[string]int64{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := fetchErrorsResult(t, client, s, tc.query)
			if result.Total != tc.wantTotal || result.Sessions != tc.wantSessions {
				t.Fatalf("totals = %d/%d, want %d/%d", result.Total, result.Sessions, tc.wantTotal, tc.wantSessions)
			}
			if len(result.Groups) != len(tc.wantGroups) {
				t.Fatalf("groups = %+v, want %v", result.Groups, tc.wantGroups)
			}
			for _, fingerprint := range tc.wantGroups {
				group := mustFindErrorGroup(t, result.Groups, fingerprint)
				if want := tc.wantStatus[fingerprint]; group.Status != want {
					t.Fatalf("group %s status = %q, want %q", fingerprint, group.Status, want)
				}
			}
			if len(result.Environments) != len(tc.wantEnv) {
				t.Fatalf("environments = %+v, want %v", result.Environments, tc.wantEnv)
			}
			for value, wantCount := range tc.wantEnv {
				if got := mustFindErrorDimension(t, result.Environments, value); got.Count != wantCount {
					t.Fatalf("environment %q = %+v, want count %d", value, got, wantCount)
				}
			}
			if result.Groups == nil || result.Series == nil || result.Releases == nil ||
				result.Pages == nil || result.Browsers == nil || result.Environments == nil {
				t.Fatalf("result contains nil slices: %+v", result)
			}
		})
	}

	for _, rawStatus := range []string{"bogus", "Resolved"} {
		url := fmt.Sprintf("%s/api/websites/%s/errors?%s&status=%s", s.ts.URL, s.site.ID, query, rawStatus)
		status, _, raw := doClientJSON(t, client, http.MethodGet, url, nil, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("status=%s = %d, body = %s, want 400", rawStatus, status, raw)
		}
	}
}

func TestErrorsAPIPatchUpdatesListAndDetail(t *testing.T) {
	s := newTestServerConfig(t, func(c *config.Config) { c.ErrorsEnabled = true })
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	seedErrorIssueFixtures(t, s, base)
	client := s.login(t)
	query := fmt.Sprintf("startAt=%d&endAt=%d&unit=hour",
		base.Add(-3*time.Hour).UnixMilli(), base.UnixMilli())

	before := fetchErrorDetail(t, client, s, "fp-one", query)
	if before.Group.Status != store.ErrorStatusUnresolved || len(before.Occurrences) != 2 {
		t.Fatalf("detail before patch = %+v", before)
	}
	if before.Occurrences[0].SessionID != "s2" || before.Occurrences[1].SessionID != "s1" {
		t.Fatalf("occurrence session ids = %q/%q, want s2/s1",
			before.Occurrences[0].SessionID, before.Occurrences[1].SessionID)
	}

	if code, _, raw := patchErrorStatus(t, client, s, "fp-one", store.ErrorStatusResolved, csrf()); code != http.StatusOK {
		t.Fatalf("patch fp-one resolved = %d, body = %s", code, raw)
	}
	resolved := fetchErrorsResult(t, client, s, query+"&status=resolved")
	if resolved.Total != 2 || len(resolved.Groups) != 1 {
		t.Fatalf("resolved overview = %+v", resolved)
	}
	if got := mustFindErrorGroup(t, resolved.Groups, "fp-one"); got.Status != store.ErrorStatusResolved {
		t.Fatalf("fp-one list status = %q, want resolved", got.Status)
	}
	unresolved := fetchErrorsResult(t, client, s, query+"&status=unresolved")
	if unresolved.Total != 4 || len(unresolved.Groups) != 4 {
		t.Fatalf("unresolved overview = total %d groups %+v", unresolved.Total, unresolved.Groups)
	}
	detail := fetchErrorDetail(t, client, s, "fp-one", query)
	if detail.Group.Status != store.ErrorStatusResolved || len(detail.Occurrences) != 2 {
		t.Fatalf("detail after patch = %+v", detail)
	}

	// A new occurrence must not reopen or reset the resolved issue.
	newEvent := store.ErrorEvent{
		WebsiteID: s.site.ID, SessionID: "s4", VisitID: "v4",
		CreatedAt: base.Add(-2 * time.Minute).Unix(), Fingerprint: "fp-one",
		Name: "TypeError", Message: "new occurrence", PagePath: "/checkout",
		Release: "v1.1", Environment: "production", Browser: "Firefox", EventKey: "err:7",
	}
	if _, err := s.st.InsertErrorEvent(context.Background(), newEvent); err != nil {
		t.Fatalf("InsertErrorEvent: %v", err)
	}
	resolved = fetchErrorsResult(t, client, s, query+"&status=resolved")
	if resolved.Total != 3 || len(resolved.Groups) != 1 {
		t.Fatalf("resolved overview after new event = %+v", resolved)
	}
	detail = fetchErrorDetail(t, client, s, "fp-one", query)
	if detail.Group.Status != store.ErrorStatusResolved || detail.Group.Count != 3 || len(detail.Occurrences) != 3 {
		t.Fatalf("detail after new event = %+v", detail)
	}
	if detail.Occurrences[0].SessionID != "s4" {
		t.Fatalf("newest occurrence session = %q, want s4", detail.Occurrences[0].SessionID)
	}

	if code, body, raw := patchErrorStatus(t, client, s, "fp-one", store.ErrorStatusIgnored, csrf()); code != http.StatusOK {
		t.Fatalf("patch fp-one ignored = %d, body = %s", code, raw)
	} else if body.Status != store.ErrorStatusIgnored {
		t.Fatalf("ignored response = %+v", body)
	}
	ignored := fetchErrorsResult(t, client, s, query+"&status=ignored")
	if ignored.Total != 3 || len(ignored.Groups) != 1 {
		t.Fatalf("ignored overview = %+v", ignored)
	}
	if got := mustFindErrorGroup(t, ignored.Groups, "fp-one"); got.Status != store.ErrorStatusIgnored {
		t.Fatalf("fp-one ignored status = %q", got.Status)
	}
	resolved = fetchErrorsResult(t, client, s, query+"&status=resolved")
	if resolved.Total != 0 || len(resolved.Groups) != 0 {
		t.Fatalf("resolved overview after ignore = %+v", resolved)
	}

	if code, body, raw := patchErrorStatus(t, client, s, "fp-one", store.ErrorStatusUnresolved, csrf()); code != http.StatusOK {
		t.Fatalf("patch fp-one unresolved = %d, body = %s", code, raw)
	} else if body.Status != store.ErrorStatusUnresolved {
		t.Fatalf("unresolved response = %+v", body)
	}
	unresolved = fetchErrorsResult(t, client, s, query+"&status=unresolved")
	if unresolved.Total != 7 || len(unresolved.Groups) != 5 {
		t.Fatalf("unresolved overview after reopen = total %d groups %+v", unresolved.Total, unresolved.Groups)
	}
	if got := mustFindErrorGroup(t, unresolved.Groups, "fp-one"); got.Status != store.ErrorStatusUnresolved {
		t.Fatalf("fp-one reopened status = %q", got.Status)
	}
	detail = fetchErrorDetail(t, client, s, "fp-one", query)
	if detail.Group.Status != store.ErrorStatusUnresolved || detail.Group.Count != 3 {
		t.Fatalf("detail after reopen = %+v", detail)
	}
}

func TestErrorsAPIPatchValidationAndAuth(t *testing.T) {
	s := newTestServerConfig(t, func(c *config.Config) { c.ErrorsEnabled = true })
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	seedErrorIssueFixtures(t, s, base)
	client := s.login(t)
	query := fmt.Sprintf("startAt=%d&endAt=%d&unit=hour",
		base.Add(-3*time.Hour).UnixMilli(), base.UnixMilli())
	baseURL := fmt.Sprintf("%s/api/websites/%s/errors/", s.ts.URL, s.site.ID)

	invalidBodies := []struct {
		name string
		body any
	}{
		{"unknown status", map[string]any{"status": "bogus"}},
		{"wrong case status", map[string]any{"status": "Resolved"}},
		{"empty status", map[string]any{"status": ""}},
		{"missing status", map[string]any{"draft": true}},
		{"non-string status", map[string]any{"status": 123}},
		{"null body", nil},
	}
	for _, tc := range invalidBodies {
		t.Run(tc.name, func(t *testing.T) {
			code, _, raw := doClientJSON(t, client, http.MethodPatch, baseURL+"fp-one", tc.body, csrf())
			if code != http.StatusBadRequest {
				t.Fatalf("PATCH %s = %d, body = %s, want 400", tc.name, code, raw)
			}
		})
	}
	if code, raw := doRawJSON(t, client, http.MethodPatch, baseURL+"fp-one", `{"status":`, csrf()); code != http.StatusBadRequest {
		t.Fatalf("malformed JSON PATCH = %d, body = %s, want 400", code, raw)
	}
	oversized := strings.Repeat(" ", 9<<10) + `{"status":"resolved"}`
	if code, raw := doRawJSON(t, client, http.MethodPatch, baseURL+"fp-one", oversized, csrf()); code != http.StatusBadRequest {
		t.Fatalf("oversized PATCH = %d, body = %s, want 400", code, raw)
	}

	if code, _, raw := patchErrorStatus(t, client, s, "missing", store.ErrorStatusResolved, csrf()); code != http.StatusNotFound {
		t.Fatalf("missing fingerprint PATCH = %d, body = %s, want 404", code, raw)
	}
	if code, _, raw := patchErrorStatus(t, client, s, strings.Repeat("x", 129), store.ErrorStatusResolved, csrf()); code != http.StatusNotFound {
		t.Fatalf("long fingerprint PATCH = %d, body = %s, want 404", code, raw)
	}
	missingSiteURL := fmt.Sprintf("%s/api/websites/does-not-exist/errors/fp-one", s.ts.URL)
	if code, _, raw := doClientJSON(t, client, http.MethodPatch, missingSiteURL, map[string]any{"status": "resolved"}, csrf()); code != http.StatusNotFound {
		t.Fatalf("missing website PATCH = %d, body = %s, want 404", code, raw)
	}

	// A deleted website must answer 404 even if it still has error events.
	other, err := s.st.CreateWebsite(context.Background(), "Deleted", "deleted.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if _, err := s.st.InsertErrorEvent(context.Background(), store.ErrorEvent{
		WebsiteID: other.ID, SessionID: "os1", VisitID: "ov1",
		CreatedAt: base.Add(-time.Hour).Unix(), Fingerprint: "fp-deleted",
		Name: "Error", Message: "deleted site", EventKey: "del:1",
	}); err != nil {
		t.Fatalf("InsertErrorEvent other: %v", err)
	}
	if err := s.st.SoftDeleteWebsite(context.Background(), other.ID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}
	deletedURL := fmt.Sprintf("%s/api/websites/%s/errors/fp-deleted", s.ts.URL, other.ID)
	if code, _, raw := doClientJSON(t, client, http.MethodPatch, deletedURL, map[string]any{"status": "resolved"}, csrf()); code != http.StatusNotFound {
		t.Fatalf("deleted website PATCH = %d, body = %s, want 404", code, raw)
	}

	// CSRF header is required for mutations; without it the request is 403.
	if code, _, raw := doClientJSON(t, client, http.MethodPatch, baseURL+"fp-one", map[string]any{"status": "resolved"}, nil); code != http.StatusForbidden {
		t.Fatalf("PATCH without CSRF header = %d, body = %s, want 403", code, raw)
	}
	// No dashboard session is 401.
	if code, _, raw := doClientJSON(t, http.DefaultClient, http.MethodPatch, baseURL+"fp-one", map[string]any{"status": "resolved"}, csrf()); code != http.StatusUnauthorized {
		t.Fatalf("anonymous PATCH = %d, body = %s, want 401", code, raw)
	}
	// A read-only API token cannot mutate: the admin group rejects it with 401.
	tokenResp := createTokenHTTP(t, s, client, map[string]any{"name": "readonly errors"})
	if code, _, raw := doClientJSON(t, http.DefaultClient, http.MethodPatch, baseURL+"fp-one", map[string]any{"status": "resolved"}, withCSRF(bearerHeaders(tokenResp.Token))); code != http.StatusUnauthorized {
		t.Fatalf("PATCH with read-only token = %d, body = %s, want 401", code, raw)
	}
	// The token also cannot bypass the CSRF check.
	if code, _, _ := doClientJSON(t, http.DefaultClient, http.MethodPatch, baseURL+"fp-one", map[string]any{"status": "resolved"}, bearerHeaders(tokenResp.Token)); code != http.StatusForbidden {
		t.Fatalf("PATCH with read-only token without CSRF = %d, want 403", code)
	}
	// Read-only tokens may still read the error endpoints.
	errorsURL := fmt.Sprintf("%s/api/websites/%s/errors?%s", s.ts.URL, s.site.ID, query)
	if code, _, _ := doJSON(t, http.MethodGet, errorsURL, nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET errors = %d, want 401", code)
	}
	if code, _, raw := doJSON(t, http.MethodGet, errorsURL, nil, bearerHeaders(tokenResp.Token)); code != http.StatusOK {
		t.Fatalf("bearer GET errors = %d, body = %s, want 200", code, raw)
	}

	// None of the rejected mutations changed the issue status.
	detail := fetchErrorDetail(t, client, s, "fp-one", query)
	if detail.Group.Status != store.ErrorStatusUnresolved {
		t.Fatalf("fp-one status after rejected patches = %q, want unresolved", detail.Group.Status)
	}
}

func TestErrorsAPIDisabledRejectsStatusWritesAndFilters(t *testing.T) {
	s := newTestServer(t)
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	seedErrors(t, s, base)
	client := s.login(t)
	query := fmt.Sprintf("startAt=%d&endAt=%d", base.Add(-3*time.Hour).UnixMilli(), base.UnixMilli())

	status, _, raw := doClientJSON(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/websites/%s/errors?%s&status=bogus&environment=staging", s.ts.URL, s.site.ID, query), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("disabled overview = %d, body = %s, want 200", status, raw)
	}
	var overview analytics.ErrorsResult
	if err := json.Unmarshal(raw, &overview); err != nil {
		t.Fatalf("decode disabled overview: %v (%s)", err, raw)
	}
	if overview.Total != 0 || len(overview.Groups) != 0 || overview.Environments == nil || len(overview.Environments) != 0 {
		t.Fatalf("disabled overview = %+v", overview)
	}
	if !strings.Contains(string(raw), `"environments":[]`) {
		t.Fatalf("disabled overview raw = %s, want environments empty array", raw)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/websites/%s/errors/fp-one?%s", s.ts.URL, s.site.ID, query), nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("disabled detail = %d, want 404", status)
	}
	if code, _, raw := patchErrorStatus(t, client, s, "fp-one", store.ErrorStatusResolved, csrf()); code != http.StatusNotFound {
		t.Fatalf("disabled PATCH = %d, body = %s, want 404", code, raw)
	}
}
