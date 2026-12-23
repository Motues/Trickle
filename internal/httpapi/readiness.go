package httpapi

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/migrations"
)

const (
	// readinessTimeout bounds each dependency probe so a stuck database cannot
	// hang a readiness check.
	readinessTimeout = 2 * time.Second
	// readinessFailureWindow is how long an observed ingest write failure keeps
	// readiness false. A later successful batch does not clear a failure that
	// just happened; the window has to pass without new failures.
	readinessFailureWindow = 60 * time.Second
	// defaultQueueSize mirrors ingest.Options' default when TRICKLE_QUEUE_SIZE
	// is unset.
	defaultQueueSize = 8192
)

// readinessCheck is one dependency probe. Status is a short static reason safe
// to expose; raw errors stay in the server log.
type readinessCheck struct {
	OK     bool   `json:"ok"`
	Status string `json:"status,omitempty"`
}

type readinessSchema struct {
	OK              bool   `json:"ok"`
	Status          string `json:"status,omitempty"`
	Version         int64  `json:"version,omitempty"`
	ExpectedVersion int64  `json:"expectedVersion,omitempty"`
}

type readinessIngest struct {
	OK                         bool   `json:"ok"`
	Status                     string `json:"status,omitempty"`
	QueueDepth                 int    `json:"queueDepth"`
	QueueSize                  int    `json:"queueSize"`
	Failed                     int64  `json:"failed"`
	RecentFailures             int64  `json:"recentFailures"`
	RecentFailureWindowSeconds int64  `json:"recentFailureWindowSeconds"`
}

type readinessChecks struct {
	Database readinessCheck  `json:"database"`
	Schema   readinessSchema `json:"schema"`
	Ingest   readinessIngest `json:"ingest"`
}

// readinessResponse is the /readyz body. It never contains file paths, DSNs or
// raw error strings: those stay in the server log.
type readinessResponse struct {
	OK      bool            `json:"ok"`
	Version string          `json:"version,omitempty"`
	UptimeS int64           `json:"uptimeSeconds"`
	Checks  readinessChecks `json:"checks"`
}

// failureTracker turns the cumulative ingest.Stats.Failed counter into a
// recent-failure window. ingest exposes no timestamps, so readiness samples the
// counter and remembers when it last increased.
type failureTracker struct {
	mu            sync.Mutex
	lastFailed    int64
	lastFailureAt time.Time
	recent        int64
	window        time.Duration
}

func newFailureTracker(window time.Duration) *failureTracker {
	return &failureTracker{window: window}
}

// observe records a new cumulative failed count and returns how many failures
// were observed inside the window.
func (f *failureTracker) observe(failed int64, now time.Time) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()

	// A lower value means the counter was reset (process restart); start over.
	if failed < f.lastFailed {
		f.lastFailed = 0
		f.lastFailureAt = time.Time{}
		f.recent = 0
	}
	if delta := failed - f.lastFailed; delta > 0 {
		if f.recent > 0 && now.Sub(f.lastFailureAt) > f.window {
			f.recent = 0
		}
		f.lastFailed = failed
		f.lastFailureAt = now
		f.recent += delta
	}
	if f.recent > 0 && (f.lastFailureAt.IsZero() || now.Sub(f.lastFailureAt) > f.window) {
		f.recent = 0
	}
	return f.recent
}

// queueCapacity returns the ingest queue size the server configured. ingest
// applies the same default when given zero.
func queueCapacity(cfg config.Config) int {
	if cfg.QueueSize > 0 {
		return cfg.QueueSize
	}
	return defaultQueueSize
}

// ingestReadinessFor evaluates the ingest queue without touching the ingester.
func ingestReadinessFor(stats ingest.Stats, capacity int, recentFailures int64) readinessIngest {
	out := readinessIngest{
		OK:                         true,
		QueueDepth:                 stats.QueueDepth,
		QueueSize:                  capacity,
		Failed:                     stats.Failed,
		RecentFailures:             recentFailures,
		RecentFailureWindowSeconds: int64(readinessFailureWindow / time.Second),
	}
	switch {
	case recentFailures > 0:
		out.OK = false
		out.Status = "recent write failures"
	case capacity > 0 && stats.QueueDepth >= capacity:
		out.OK = false
		out.Status = "queue full"
	}
	return out
}

// readyState probes the database, schema and ingest queue. It is split from
// the handler so tests can drive it with an explicit clock.
func (s *Server) readyState(ctx context.Context, now time.Time) readinessResponse {
	ctx, cancel := context.WithTimeout(ctx, readinessTimeout)
	defer cancel()

	resp := readinessResponse{
		OK:      true,
		Version: s.version,
		UptimeS: int64(now.Sub(s.started).Seconds()),
	}

	if err := s.st.Ping(ctx); err != nil {
		s.log.Error("readyz: database ping failed", "err", err)
		resp.Checks.Database = readinessCheck{OK: false, Status: "database unavailable"}
		resp.Checks.Schema = readinessSchema{OK: false, Status: "database unavailable"}
	} else {
		resp.Checks.Database = readinessCheck{OK: true}
		resp.Checks.Schema = s.schemaReadiness(ctx)
	}

	var stats ingest.Stats
	if s.ing != nil {
		stats = s.ing.Stats()
	}
	recent := s.obs.failures.observe(stats.Failed, now)
	resp.Checks.Ingest = ingestReadinessFor(stats, queueCapacity(s.cfg), recent)

	resp.OK = resp.Checks.Database.OK && resp.Checks.Schema.OK && resp.Checks.Ingest.OK
	return resp
}

func (s *Server) schemaReadiness(ctx context.Context) readinessSchema {
	expected, err := migrations.LatestVersion()
	if err != nil {
		s.log.Error("readyz: latest migration version", "err", err)
		return readinessSchema{OK: false, Status: "migration version unavailable"}
	}

	current, err := s.st.SchemaVersion(ctx)
	if err != nil {
		s.log.Error("readyz: schema version", "err", err)
		return readinessSchema{OK: false, Status: "schema version unavailable", ExpectedVersion: expected}
	}

	out := readinessSchema{OK: current == expected, Version: current, ExpectedVersion: expected}
	switch {
	case current < expected:
		out.Status = "migrations pending"
	case current > expected:
		out.Status = "database schema is newer than this binary"
	}
	return out
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	resp := s.readyState(r.Context(), time.Now())
	status := http.StatusOK
	if !resp.OK {
		status = http.StatusServiceUnavailable
	}
	writeJSONStatus(w, status, resp)
}
