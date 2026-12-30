package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/store"
)

func seedErrors(t *testing.T, s *testServer, base time.Time) {
	t.Helper()
	ctx := context.Background()
	events := []store.ErrorEvent{
		{
			WebsiteID: s.site.ID, SessionID: "s1", VisitID: "v1",
			CreatedAt: base.Add(-time.Hour).Unix(), Fingerprint: "fp-one", Name: "TypeError",
			Message: "cannot read", PagePath: "/checkout", Release: "v1.0", Environment: "production",
			Browser: "Chrome", OS: "Linux", Device: "desktop", Country: "CN", Handled: false,
			Tags: "{}", EventKey: "err:1",
		},
		{
			WebsiteID: s.site.ID, SessionID: "s2", VisitID: "v2",
			CreatedAt: base.Add(-30 * time.Minute).Unix(), Fingerprint: "fp-one", Name: "TypeError",
			Message: "cannot read", PagePath: "/checkout", Release: "v1.1", Environment: "production",
			Browser: "Firefox", OS: "macOS", Device: "desktop", Country: "US", Handled: false,
			Tags: `{"plan":"pro"}`, EventKey: "err:2",
		},
		{
			WebsiteID: s.site.ID, SessionID: "s1", VisitID: "v1",
			CreatedAt: base.Add(-10 * time.Minute).Unix(), Fingerprint: "fp-two", Name: "ReferenceError",
			Message: "missing", PagePath: "/pricing", Release: "v1.1", Environment: "production",
			Browser: "Chrome", OS: "Linux", Device: "desktop", Country: "CN", Handled: true,
			Tags: "{}", EventKey: "err:3",
		},
	}
	for _, event := range events {
		if _, err := s.st.InsertErrorEvent(ctx, event); err != nil {
			t.Fatalf("InsertErrorEvent: %v", err)
		}
	}
}

func TestErrorsAPIOverviewAndDetail(t *testing.T) {
	s := newTestServerConfig(t, func(c *config.Config) {
		c.ErrorsEnabled = true
	})
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	seedErrors(t, s, base)
	client := s.login(t)

	query := fmt.Sprintf("startAt=%d&endAt=%d&unit=hour", base.Add(-3*time.Hour).UnixMilli(), base.UnixMilli())
	status, _, raw := doClientJSON(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/websites/%s/errors?%s", s.ts.URL, s.site.ID, query), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("errors overview = %d body=%s", status, raw)
	}
	var overview analytics.ErrorsResult
	if err := json.Unmarshal(raw, &overview); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if overview.Total != 3 || overview.Sessions != 2 {
		t.Fatalf("totals = %d/%d, want 3/2", overview.Total, overview.Sessions)
	}
	if len(overview.Groups) != 2 {
		t.Fatalf("groups = %+v", overview.Groups)
	}
	if overview.Groups[0].Fingerprint != "fp-one" || overview.Groups[0].Count != 2 {
		t.Fatalf("top group = %+v", overview.Groups[0])
	}
	if overview.Groups[0].Status != store.ErrorStatusUnresolved {
		t.Fatalf("top group status = %q, want unresolved", overview.Groups[0].Status)
	}
	var seriesTotal int64
	for _, point := range overview.Series {
		seriesTotal += point.Count
	}
	if seriesTotal != 3 {
		t.Fatalf("series total = %d, want 3", seriesTotal)
	}
	if len(overview.Releases) != 2 || len(overview.Pages) != 2 || len(overview.Browsers) != 2 {
		t.Fatalf("dimensions = releases %v pages %v browsers %v",
			overview.Releases, overview.Pages, overview.Browsers)
	}
	if len(overview.Environments) != 1 || overview.Environments[0].Value != "production" || overview.Environments[0].Count != 3 {
		t.Fatalf("environments = %+v", overview.Environments)
	}
	if overview.Releases[0].Value != "v1.1" || overview.Releases[0].Count != 2 {
		t.Fatalf("releases = %+v", overview.Releases)
	}

	// Filtering by release and then page narrows both totals and groups.
	filteredQuery := query + "&release=v1.0"
	status, _, raw = doClientJSON(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/websites/%s/errors?%s", s.ts.URL, s.site.ID, filteredQuery), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered errors = %d body=%s", status, raw)
	}
	var filtered analytics.ErrorsResult
	if err := json.Unmarshal(raw, &filtered); err != nil {
		t.Fatalf("decode filtered: %v", err)
	}
	if filtered.Total != 1 || len(filtered.Groups) != 1 || filtered.Groups[0].Fingerprint != "fp-one" {
		t.Fatalf("filtered = %+v", filtered)
	}

	status, _, raw = doClientJSON(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/websites/%s/errors/fp-one?%s", s.ts.URL, s.site.ID, query), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("error detail = %d body=%s", status, raw)
	}
	var detail analytics.ErrorDetailResult
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Group.Fingerprint != "fp-one" || len(detail.Occurrences) != 2 {
		t.Fatalf("detail = %+v", detail)
	}
	if detail.Group.Status != store.ErrorStatusUnresolved {
		t.Fatalf("detail group status = %q, want unresolved", detail.Group.Status)
	}
	if detail.Occurrences[0].CreatedAt < detail.Occurrences[1].CreatedAt {
		t.Fatalf("occurrences not newest first: %+v", detail.Occurrences)
	}
	if detail.Occurrences[0].SessionID != "s2" || detail.Occurrences[1].SessionID != "s1" {
		t.Fatalf("occurrence session ids = %q/%q, want s2/s1",
			detail.Occurrences[0].SessionID, detail.Occurrences[1].SessionID)
	}
	if detail.Occurrences[0].Tags != `{"plan":"pro"}` {
		t.Fatalf("occurrence tags = %q", detail.Occurrences[0].Tags)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/websites/%s/errors/missing?%s", s.ts.URL, s.site.ID, query), nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("missing error group = %d, want 404", status)
	}
}

func TestErrorsAPIDisabledReturnsEmpty(t *testing.T) {
	s := newTestServer(t)
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	seedErrors(t, s, base)
	client := s.login(t)
	query := fmt.Sprintf("startAt=%d&endAt=%d", base.Add(-3*time.Hour).UnixMilli(), base.UnixMilli())
	status, _, raw := doClientJSON(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/websites/%s/errors?%s", s.ts.URL, s.site.ID, query), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("disabled overview = %d body=%s", status, raw)
	}
	var overview analytics.ErrorsResult
	if err := json.Unmarshal(raw, &overview); err != nil {
		t.Fatalf("decode disabled overview: %v", err)
	}
	if overview.Total != 0 || len(overview.Groups) != 0 {
		t.Fatalf("disabled overview leaked data: %+v", overview)
	}
	if overview.Environments == nil || len(overview.Environments) != 0 {
		t.Fatalf("disabled overview environments = %+v, want empty array", overview.Environments)
	}
	if !strings.Contains(string(raw), `"environments":[]`) {
		t.Fatalf("disabled overview raw = %s, want environments empty array", raw)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/websites/%s/errors/fp-one?%s", s.ts.URL, s.site.ID, query), nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("disabled detail = %d, want 404", status)
	}
}
