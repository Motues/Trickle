package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Motues/trickle/internal/config"
)

func TestMetricsRequiresAdminWithoutToken(t *testing.T) {
	s := newTestServer(t)

	status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/metrics", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /metrics = %d, want 401 (body %s)", status, body)
	}
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		RequestID string `json:"requestId"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode 401 body: %v (%s)", err, body)
	}
	if envelope.Error.Code != "401" || envelope.RequestID == "" {
		t.Fatalf("401 body = %+v", envelope)
	}

	// A bearer token is not accepted when TRICKLE_METRICS_TOKEN is unset.
	status, _, _ = doJSON(t, http.MethodGet, s.ts.URL+"/metrics", nil,
		map[string]string{"Authorization": "Bearer anything"})
	if status != http.StatusUnauthorized {
		t.Fatalf("unexpected bearer token accepted = %d, want 401", status)
	}

	client := s.login(t)
	status, header, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/metrics", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("admin session /metrics = %d, want 200 (body %s)", status, body)
	}
	if ct := header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Errorf("content-type = %q", ct)
	}
	if got := header.Get("X-Request-ID"); got == "" {
		t.Error("metrics response is missing X-Request-ID")
	}
	text := string(body)
	for _, want := range []string{
		"# TYPE trickle_ingest_queue_depth gauge",
		"# TYPE trickle_http_requests_total counter",
		"# TYPE trickle_http_request_duration_seconds histogram",
		"# TYPE trickle_query_duration_seconds histogram",
		"# TYPE trickle_geoip_upstream_errors_total counter",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("metrics output missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, s.st.Path()) {
		t.Errorf("metrics output leaks the database path:\n%s", text)
	}
}

func TestMetricsTokenAuth(t *testing.T) {
	const token = "metrics-secret"
	s := newTestServerConfig(t, func(cfg *config.Config) {
		cfg.MetricsToken = token
	})

	status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/metrics", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("missing token = %d, want 401", status)
	}

	status, header, _ := doJSON(t, http.MethodGet, s.ts.URL+"/metrics", nil,
		map[string]string{"Authorization": "Bearer wrong-token"})
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong token = %d, want 401", status)
	}
	if header.Get("WWW-Authenticate") == "" {
		t.Error("401 response is missing WWW-Authenticate")
	}

	status, _, _ = doJSON(t, http.MethodGet, s.ts.URL+"/metrics", nil,
		map[string]string{"Authorization": "Basic " + token})
	if status != http.StatusUnauthorized {
		t.Fatalf("basic auth = %d, want 401", status)
	}

	status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/metrics", nil,
		map[string]string{"Authorization": "Bearer " + token})
	if status != http.StatusOK {
		t.Fatalf("correct token = %d, want 200 (body %s)", status, body)
	}
	if !strings.Contains(string(body), "trickle_ingest_queue_depth") {
		t.Errorf("metrics body missing ingest metrics:\n%s", body)
	}

	// An administrator session remains a valid way to inspect metrics.
	client := s.login(t)
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/metrics", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("admin session with token configured = %d, want 200 (body %s)", status, body)
	}
}

func TestMetricsExposeRuntimeData(t *testing.T) {
	const token = "metrics-secret"
	s := newTestServerConfig(t, func(cfg *config.Config) {
		cfg.MetricsToken = token
	})

	status, _, body := doJSON(t, http.MethodPost, s.ts.URL+"/api/send",
		s.event("", "https://example.com/pricing"), nil)
	if status != http.StatusOK {
		t.Fatalf("send = %d, body = %s", status, body)
	}
	waitEvents(t, s.st, s.site.ID, 1)

	if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/auth/status", nil, nil); status != http.StatusOK {
		t.Fatalf("auth status = %d", status)
	}
	client := s.login(t)
	status, _, body = doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/stats", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("stats = %d, body = %s", status, body)
	}

	status, _, body = doJSON(t, http.MethodGet, s.ts.URL+"/metrics", nil,
		map[string]string{"Authorization": "Bearer " + token})
	if status != http.StatusOK {
		t.Fatalf("metrics = %d, body = %s", status, body)
	}
	text := string(body)
	if !strings.HasSuffix(text, "\n") {
		t.Error("metrics output does not end with a newline")
	}
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "trickle_") {
			t.Errorf("unexpected metrics sample line: %q", line)
		}
	}

	for _, want := range []string{
		`trickle_build_info{version="test"} 1`,
		"trickle_ingest_queue_depth 0",
		"trickle_ingest_queue_capacity 256",
		"trickle_ingest_enqueued_total 1",
		"trickle_ingest_written_total 1",
		"trickle_ingest_batches_total 1",
		"trickle_ingest_failed_total 0",
		"trickle_ingest_recent_failures 0",
		`trickle_geoip_upstream_requests_total{provider="ipinfo"} 0`,
		`trickle_geoip_upstream_requests_total{provider="ipapi"} 0`,
		`trickle_geoip_upstream_errors_total{provider="ipinfo"} 0`,
		`trickle_geoip_upstream_errors_total{provider="ipapi"} 0`,
		`trickle_http_requests_total{method="GET",route="/api/auth/status",status="200"} 1`,
		`trickle_http_requests_total{method="POST",route="/api/send",status="200"} 1`,
		`trickle_http_request_duration_seconds_count{method="POST",route="/api/send"} 1`,
		`trickle_http_request_duration_seconds_bucket{method="POST",route="/api/send",le="+Inf"} 1`,
		`trickle_query_duration_seconds_count{query="stats"} 1`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("metrics output missing %q:\n%s", want, text)
		}
	}
	// Route labels use the route pattern, never the raw path with a website ID.
	if strings.Contains(text, s.site.ID) {
		t.Errorf("metrics labels leak the website ID:\n%s", text)
	}
	for _, secret := range []string{token, s.st.Path(), "TRICKLE_"} {
		if strings.Contains(text, secret) {
			t.Errorf("metrics output leaks %q", secret)
		}
	}
}
