package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/ingest"
)

func TestReadyzHealthy(t *testing.T) {
	s := newTestServer(t)

	status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/readyz", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}

	var ready readinessResponse
	if err := json.Unmarshal(body, &ready); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if !ready.OK || !ready.Checks.Database.OK || !ready.Checks.Schema.OK || !ready.Checks.Ingest.OK {
		t.Fatalf("readyz = %+v", ready)
	}
	if ready.Version != "test" {
		t.Errorf("version = %q, want test", ready.Version)
	}
	if ready.Checks.Schema.Version != ready.Checks.Schema.ExpectedVersion || ready.Checks.Schema.Version == 0 {
		t.Errorf("schema check = %+v", ready.Checks.Schema)
	}
	if ready.Checks.Ingest.QueueSize != 256 || ready.Checks.Ingest.RecentFailures != 0 {
		t.Errorf("ingest check = %+v", ready.Checks.Ingest)
	}
	// /readyz is unauthenticated: no file path, database name, config variable
	// or raw error may appear in the response.
	text := string(body)
	for _, leak := range []string{s.st.Path(), "api.db", "TRICKLE_", "sqlite"} {
		if strings.Contains(text, leak) {
			t.Errorf("readyz leaks %q: %s", leak, text)
		}
	}
}

func TestReadyzDatabaseDown(t *testing.T) {
	s := newTestServer(t)
	if err := s.st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/readyz", nil, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %s)", status, body)
	}

	var ready readinessResponse
	if err := json.Unmarshal(body, &ready); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if ready.OK || ready.Checks.Database.OK {
		t.Fatalf("readyz reported healthy with a closed database: %+v", ready)
	}
	if ready.Checks.Database.Status != "database unavailable" {
		t.Errorf("database status = %q", ready.Checks.Database.Status)
	}
	if ready.Checks.Schema.OK || ready.Checks.Schema.Status != "database unavailable" {
		t.Errorf("schema check = %+v", ready.Checks.Schema)
	}
	if strings.Contains(string(body), s.st.Path()) {
		t.Errorf("readyz leaks database path on failure: %s", body)
	}

	// Liveness stays 200 while the process can answer HTTP.
	status, _, _ = doJSON(t, http.MethodGet, s.ts.URL+"/healthz", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("liveness status = %d while database is down, want 200", status)
	}
}

func TestReadyzSchemaMismatch(t *testing.T) {
	s := newTestServer(t)
	if _, err := s.st.Writer().Exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (999, 1)"); err != nil {
		t.Fatalf("insert future schema version: %v", err)
	}

	status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/readyz", nil, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %s)", status, body)
	}
	var ready readinessResponse
	if err := json.Unmarshal(body, &ready); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if ready.OK || ready.Checks.Schema.OK {
		t.Fatalf("readyz accepted a schema version mismatch: %+v", ready)
	}
	if ready.Checks.Schema.Version != 999 || ready.Checks.Schema.ExpectedVersion == 999 {
		t.Errorf("schema check = %+v", ready.Checks.Schema)
	}
	if !strings.Contains(ready.Checks.Schema.Status, "newer") {
		t.Errorf("schema status = %q, want a newer-schema explanation", ready.Checks.Schema.Status)
	}
}

func TestReadyzRecentWriteFailures(t *testing.T) {
	s := newTestServer(t)

	// Simulate a failure observed within the readiness window without closing
	// the database (which would also fail the ping check).
	now := time.Now()
	s.srv.obs.failures.mu.Lock()
	s.srv.obs.failures.lastFailed = 0
	s.srv.obs.failures.recent = 1
	s.srv.obs.failures.lastFailureAt = now
	s.srv.obs.failures.mu.Unlock()

	status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/readyz", nil, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %s)", status, body)
	}
	var ready readinessResponse
	if err := json.Unmarshal(body, &ready); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if ready.OK || ready.Checks.Ingest.OK {
		t.Fatalf("readyz ignored recent write failures: %+v", ready)
	}
	if ready.Checks.Ingest.RecentFailures != 1 {
		t.Errorf("recentFailures = %d, want 1", ready.Checks.Ingest.RecentFailures)
	}
	if ready.Checks.Ingest.Status != "recent write failures" {
		t.Errorf("ingest status = %q", ready.Checks.Ingest.Status)
	}
	if ready.Checks.Ingest.RecentFailureWindowSeconds != 60 {
		t.Errorf("window = %d, want 60", ready.Checks.Ingest.RecentFailureWindowSeconds)
	}
}

func TestFailureTrackerWindow(t *testing.T) {
	tracker := newFailureTracker(time.Minute)
	t0 := time.Unix(1_700_000_000, 0)

	if got := tracker.observe(0, t0); got != 0 {
		t.Fatalf("initial observe = %d, want 0", got)
	}
	if got := tracker.observe(2, t0.Add(time.Second)); got != 2 {
		t.Fatalf("after first failure = %d, want 2", got)
	}
	if got := tracker.observe(3, t0.Add(2*time.Second)); got != 3 {
		t.Fatalf("accumulated failures = %d, want 3", got)
	}
	if got := tracker.observe(3, t0.Add(30*time.Second)); got != 3 {
		t.Fatalf("failure still inside window = %d, want 3", got)
	}
	if got := tracker.observe(3, t0.Add(90*time.Second)); got != 0 {
		t.Fatalf("failure after window = %d, want 0", got)
	}
	if got := tracker.observe(5, t0.Add(91*time.Second)); got != 2 {
		t.Fatalf("new failure after expiry = %d, want 2", got)
	}
	// A lower counter means the process restarted.
	if got := tracker.observe(1, t0.Add(3*time.Minute)); got != 1 {
		t.Fatalf("counter reset = %d, want 1", got)
	}
}

func TestIngestReadiness(t *testing.T) {
	healthy := ingestReadinessFor(ingest.Stats{QueueDepth: 5, Failed: 1}, 256, 0)
	if !healthy.OK || healthy.Status != "" {
		t.Fatalf("healthy = %+v", healthy)
	}

	full := ingestReadinessFor(ingest.Stats{QueueDepth: 256}, 256, 0)
	if full.OK || full.Status != "queue full" {
		t.Fatalf("full queue = %+v", full)
	}

	failed := ingestReadinessFor(ingest.Stats{QueueDepth: 0, Failed: 3}, 256, 2)
	if failed.OK || failed.Status != "recent write failures" {
		t.Fatalf("recent failures = %+v", failed)
	}
}
