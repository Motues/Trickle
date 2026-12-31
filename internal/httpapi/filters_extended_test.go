package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestExtendedFilterHTTPValidation(t *testing.T) {
	s := newTestServer(t)
	base := time.Now().Truncate(time.Hour)
	s.seedDashboard(t, base)
	client := s.login(t)
	rng := queryRange(base.Add(-24*time.Hour), base.Add(time.Minute))
	statsURL := s.ts.URL + "/api/websites/" + s.site.ID + "/stats?" + rng

	badQueries := []string{
		"filter=" + url.QueryEscape("sprop.a.b.c.d:eq:x"),
		"filter=" + url.QueryEscape("path:regex:x"),
		"match=maybe",
	}
	for _, extra := range badQueries {
		status, _, body := doClientJSON(t, client, http.MethodGet, statsURL+"&"+extra, nil, nil)
		if status != http.StatusBadRequest {
			t.Errorf("GET stats?%s = %d, want 400 (body %s)", extra, status, body)
		}
	}
	tooMany := strings.Repeat("&filter="+url.QueryEscape("path:eq:/"), 11)
	if status, _, _ := doClientJSON(t, client, http.MethodGet, statsURL+tooMany, nil, nil); status != http.StatusBadRequest {
		t.Errorf("11 filters = %d, want 400", status)
	}

	countEvents := func(match string) int64 {
		t.Helper()
		u := s.ts.URL + "/api/websites/" + s.site.ID + "/events?" + rng +
			"&filter=" + url.QueryEscape("path:eq:/about") +
			"&filter=" + url.QueryEscape("event:eq:signup")
		if match != "" {
			u += "&match=" + match
		}
		status, _, body := doClientJSON(t, client, http.MethodGet, u, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("GET events = %d, body %s", status, body)
		}
		var payload struct {
			Total int64 `json:"total"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("decode events: %v", err)
		}
		return payload.Total
	}
	if got := countEvents(""); got != 1 {
		t.Fatalf("default match total = %d, want 1", got)
	}
	if got := countEvents("all"); got != 1 {
		t.Fatalf("match=all total = %d, want 1", got)
	}
	if got := countEvents("any"); got != 2 {
		t.Fatalf("match=any total = %d, want 2", got)
	}
}

func TestShareMatchModeIsFixed(t *testing.T) {
	s := newTestServer(t)
	base := time.Now()
	s.seedDashboard(t, base)
	client := s.login(t)

	created := s.createShare(t, client, map[string]any{
		"name":    "Either page",
		"filters": []string{"path:eq:/about", "path:eq:/"},
		"match":   "any",
	})
	if created.Match != "any" {
		t.Fatalf("created match = %q, want any", created.Match)
	}
	legacy := s.createShare(t, client, map[string]any{
		"name":    "Legacy",
		"filters": []string{"path:eq:/about"},
	})
	if legacy.Match != "all" {
		t.Fatalf("default match = %q, want all", legacy.Match)
	}

	status, _, body := getPublicShare(t, s, created.Token, "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("public meta = %d, body %s", status, body)
	}
	var meta publicShareMeta
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta.Match != "any" {
		t.Fatalf("meta match = %q, want any", meta.Match)
	}

	// Callers cannot override the stored match mode.
	if status, _, _ := getPublicShare(t, s, created.Token, "/stats", shareRange(base, "match=all"), nil); status != http.StatusBadRequest {
		t.Fatalf("public match override = %d, want 400", status)
	}

	status, _, body = getPublicShare(t, s, created.Token, "/stats", shareRange(base, ""), nil)
	if status != http.StatusOK {
		t.Fatalf("public stats = %d, body %s", status, body)
	}
	var stats struct {
		Pageviews int64 `json:"pageviews"`
	}
	if err := json.Unmarshal(body, &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if stats.Pageviews != 3 {
		t.Fatalf("match=any pageviews = %d, want 3", stats.Pageviews)
	}

	// Old links default to AND, which cannot match both page conditions.
	status, _, body = getPublicShare(t, s, legacy.Token, "/stats", shareRange(base, ""), nil)
	if status != http.StatusOK {
		t.Fatalf("legacy public stats = %d, body %s", status, body)
	}
	if err := json.Unmarshal(body, &stats); err != nil {
		t.Fatalf("decode legacy stats: %v", err)
	}
}

func TestSegmentMatchMode(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := s.ts.URL + "/api/segments"

	status, _, body := doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"name":    "Either",
		"filters": []string{"path:eq:/about", "path:eq:/"},
		"match":   "any",
	}, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create segment = %d, body %s", status, body)
	}
	var segment segmentResponse
	if err := json.Unmarshal(body, &segment); err != nil {
		t.Fatalf("decode segment: %v", err)
	}
	if segment.Match != "any" {
		t.Fatalf("match = %q, want any", segment.Match)
	}

	status, _, body = doClientJSON(t, client, http.MethodPatch, base+"/"+segment.ID, map[string]any{"match": "all"}, csrf())
	if status != http.StatusOK {
		t.Fatalf("update match = %d, body %s", status, body)
	}
	if err := json.Unmarshal(body, &segment); err != nil {
		t.Fatalf("decode updated segment: %v", err)
	}
	if segment.Match != "all" {
		t.Fatalf("updated match = %q, want all", segment.Match)
	}

	status, _, _ = doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"name":    "Bad match",
		"filters": []string{"path:eq:/"},
		"match":   "either",
	}, csrf())
	if status != http.StatusBadRequest {
		t.Fatalf("invalid match = %d, want 400", status)
	}
}
