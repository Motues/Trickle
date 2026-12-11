package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Motues/trickle/internal/config"
)

func TestSecurityHeaders(t *testing.T) {
	s := newTestServer(t)

	status, header, _ := doJSON(t, http.MethodGet, s.ts.URL+"/healthz", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}

	checks := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "no-referrer",
		"Content-Security-Policy": "frame-ancestors 'none'",
	}
	for name, want := range checks {
		if got := header.Get(name); !strings.Contains(got, want) {
			t.Errorf("%s = %q, want it to contain %q", name, got, want)
		}
	}
	if csp := header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Errorf("csp without strict script-src: %q", csp)
	}
	// The test configuration serves plain HTTP, so HSTS must stay off.
	if hsts := header.Get("Strict-Transport-Security"); hsts != "" {
		t.Errorf("unexpected HSTS on plain HTTP: %q", hsts)
	}
}

func TestSecurityHeadersHSTSWhenSecure(t *testing.T) {
	s := New(Deps{Config: config.Config{CookieSecure: true}, Logger: quietLogger()})

	rec := httptest.NewRecorder()
	s.securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if got := rec.Header().Get("Strict-Transport-Security"); !strings.Contains(got, "max-age=") {
		t.Fatalf("HSTS = %q, want max-age directive", got)
	}
}

func TestCollectionRateLimit(t *testing.T) {
	s := New(Deps{
		Config: config.Config{IngestRatePerMin: 2, IngestBurst: 2},
		Logger: quietLogger(),
	})

	handler := s.limitCollection(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	call := func() (int, http.Header) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/send", nil)
		req.RemoteAddr = "198.51.100.9:4242"
		handler(rec, req)
		return rec.Code, rec.Header()
	}

	for i := 0; i < 2; i++ {
		if code, _ := call(); code != http.StatusOK {
			t.Fatalf("request %d = %d, want 200", i+1, code)
		}
	}

	code, header := call()
	if code != http.StatusTooManyRequests {
		t.Fatalf("third request = %d, want 429", code)
	}
	if header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header")
	}

	// Another address keeps its own budget.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/send", nil)
	req.RemoteAddr = "198.51.100.10:4242"
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("other address = %d, want 200", rec.Code)
	}
}

func TestInflightCap(t *testing.T) {
	s := New(Deps{Config: config.Config{MaxInflight: 1}, Logger: quietLogger()})

	handler := s.limitInflight(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	s.inflight <- struct{}{}
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodPost, "/api/send", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("over capacity = %d, want 503", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header")
	}

	<-s.inflight
	rec = httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodPost, "/api/send", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("under capacity = %d, want 200", rec.Code)
	}
}

// TestBatchChargesPerEvent verifies that a large batch cannot smuggle 500
// events past a request-per-token budget.
func TestBatchChargesPerEvent(t *testing.T) {
	s := newTestServerConfig(t, func(cfg *config.Config) {
		cfg.IngestRatePerMin = 60
		cfg.IngestBurst = 20
	})

	items := make([]any, 0, 500)
	for i := 0; i < 500; i++ {
		items = append(items, s.event("", "https://example.com/page"))
	}

	status, header, body := doJSON(t, http.MethodPost, s.ts.URL+"/api/batch", items, nil)
	if status != http.StatusTooManyRequests {
		t.Fatalf("large batch = %d, want 429 (body %s)", status, body)
	}
	if header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header")
	}

	if n, err := s.st.CountEvents(context.Background(), s.site.ID); err != nil {
		t.Fatalf("count events: %v", err)
	} else if n != 0 {
		t.Fatalf("rejected batch stored %d events", n)
	}
}
