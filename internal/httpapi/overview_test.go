package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/store"
)

func decodeAny(t *testing.T, body []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("decode JSON: %v (%s)", err, body)
	}
	return value
}

func TestOverviewEndpointMatchesDedicatedEndpoints(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now().Truncate(time.Hour)
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-24*time.Hour), base.Add(time.Minute))

	suffixes := []string{
		rng + "&unit=hour&compare=prev",
		rng + "&unit=day&filter=browser:eq:Chrome&filter=country:in:CN,US",
		rng + "&unit=hour&search=about&compare=prev",
	}
	for _, suffix := range suffixes {
		t.Run(suffix, func(t *testing.T) {
			get := func(path string) any {
				t.Helper()
				status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
				if status != http.StatusOK {
					t.Fatalf("GET %s = %d, body = %s", path, status, body)
				}
				return decodeAny(t, body)
			}

			basePath := "/api/websites/" + s.site.ID
			overview := get(basePath + "/overview?" + suffix).(map[string]any)
			if got, want := overview["stats"], get(basePath+"/stats?"+suffix); !reflect.DeepEqual(got, want) {
				t.Errorf("stats differ\noverview: %v\nstats:    %v", got, want)
			}
			if got, want := overview["pageviews"], get(basePath+"/pageviews?"+suffix); !reflect.DeepEqual(got, want) {
				t.Errorf("pageviews differ\noverview: %v\npageviews: %v", got, want)
			}

			metrics, ok := overview["metrics"].(map[string]any)
			if !ok {
				t.Fatalf("metrics is %T, want object", overview["metrics"])
			}
			if len(metrics) != len(analytics.OverviewMetricTypes) {
				t.Fatalf("metrics keys = %d, want %d", len(metrics), len(analytics.OverviewMetricTypes))
			}
			for _, typ := range analytics.OverviewMetricTypes {
				dedicated := get(basePath + "/metrics?type=" + typ + "&limit=10&" + suffix).(map[string]any)
				if got, want := metrics[typ], dedicated["values"]; !reflect.DeepEqual(got, want) {
					t.Errorf("metrics[%s] differ\noverview: %v\ndedicated: %v", typ, got, want)
				}
			}

			countries := get(basePath + "/metrics?type=country&limit=100&" + suffix).(map[string]any)
			if got, want := overview["countries"], countries["values"]; !reflect.DeepEqual(got, want) {
				t.Errorf("countries differ\noverview: %v\ndedicated: %v", got, want)
			}
		})
	}
}

func TestOverviewEndpointEmptyData(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now().Truncate(time.Hour)
	rng := queryRange(base.Add(-24*time.Hour), base)

	status, _, body := doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/overview?"+rng+"&unit=hour&compare=prev", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("overview = %d, body = %s", status, body)
	}
	var payload struct {
		Stats struct {
			Pageviews  int64 `json:"pageviews"`
			Comparison *any  `json:"comparison"`
			Range      any   `json:"range"`
		} `json:"stats"`
		Pageviews struct {
			Unit   string `json:"unit"`
			Series []struct {
				T         int64 `json:"t"`
				Pageviews int64 `json:"pageviews"`
				Sessions  int64 `json:"sessions"`
			} `json:"series"`
		} `json:"pageviews"`
		Metrics   map[string][]analytics.MetricValue `json:"metrics"`
		Countries []analytics.MetricValue            `json:"countries"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if payload.Stats.Pageviews != 0 || payload.Stats.Comparison == nil {
		t.Errorf("stats = %+v", payload.Stats)
	}
	if payload.Pageviews.Unit != "hour" || len(payload.Pageviews.Series) != 24 {
		t.Errorf("pageviews = unit %q, buckets %d", payload.Pageviews.Unit, len(payload.Pageviews.Series))
	}
	for _, point := range payload.Pageviews.Series {
		if point.Pageviews != 0 || point.Sessions != 0 {
			t.Fatalf("series point = %+v, want zero", point)
		}
	}
	if len(payload.Metrics) != len(analytics.OverviewMetricTypes) {
		t.Fatalf("metrics keys = %d, want %d", len(payload.Metrics), len(analytics.OverviewMetricTypes))
	}
	for _, typ := range analytics.OverviewMetricTypes {
		values, ok := payload.Metrics[typ]
		if !ok {
			t.Errorf("metrics[%s] missing", typ)
			continue
		}
		if values == nil || len(values) != 0 {
			t.Errorf("metrics[%s] = %#v, want empty array", typ, values)
		}
	}
	if payload.Countries == nil || len(payload.Countries) != 0 {
		t.Errorf("countries = %#v, want empty array", payload.Countries)
	}
}

func TestOverviewEndpointErrors(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	rng := queryRange(time.Now().Add(-time.Hour), time.Now())
	path := "/api/websites/" + s.site.ID + "/overview?" + rng

	status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+path, nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated overview = %d, want 401", status)
	}

	cases := []struct {
		path string
		want int
	}{
		{"/api/websites/does-not-exist/overview?" + rng, http.StatusNotFound},
		{path + "&filter=browser:eq:Chrome", http.StatusOK},
		{path + "&filter=nope:eq:x", http.StatusBadRequest},
		{path + "&unit=fortnight", http.StatusBadRequest},
		{"/api/websites/" + s.site.ID + "/overview?startAt=2&endAt=1", http.StatusBadRequest},
	}
	for _, tc := range cases {
		status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+tc.path, nil, nil)
		if status != tc.want {
			t.Errorf("GET %s = %d, want %d (%s)", tc.path, status, tc.want, body)
		}
	}
}

func TestOverviewCachedAndReset(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now().Truncate(time.Second)
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-24*time.Hour), base.Add(time.Minute))
	path := "/api/websites/" + s.site.ID + "/overview?" + rng

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("overview = %d, body = %s", status, body)
	}
	if !strings.Contains(string(body), `"pageviews":3`) {
		t.Fatalf("initial overview = %s", body)
	}

	// A new event does not invalidate the 30 s cache.
	if err := s.st.WriteBatch(context.Background(), nil, []store.Event{{
		WebsiteID: s.site.ID, SessionID: "dash-s1", VisitID: "dash-v1",
		CreatedAt: base.Add(-10 * time.Minute).Unix(), EventType: 1, URLPath: "/new",
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"pageviews":3`) {
		t.Fatalf("cached overview = %d %s", status, body)
	}

	// Reset flushes the cache, so the next overview sees zero.
	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/websites/"+s.site.ID+"/reset", nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("reset = %d", status)
	}
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"pageviews":0`) {
		t.Fatalf("overview after reset = %d %s", status, body)
	}
}
