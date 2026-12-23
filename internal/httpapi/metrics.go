package httpapi

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/ingest"
)

// durationBuckets is shared by the HTTP request and analytics query
// histograms. The upper edge of 10s matches the server write timeout; slow
// requests over that are counted by +Inf.
var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// histogram is a fixed-bucket Prometheus histogram guarded by its own lock so
// recording on the collection hot path does not contend on the registry lock
// after the first request for a route.
type histogram struct {
	mu     sync.Mutex
	counts []int64 // one slot per durationBuckets entry, plus the +Inf overflow
	sum    float64
	count  int64
}

func newHistogram() *histogram {
	return &histogram{counts: make([]int64, len(durationBuckets)+1)}
}

func (h *histogram) observe(seconds float64) {
	index := len(durationBuckets)
	for i, bound := range durationBuckets {
		if seconds <= bound {
			index = i
			break
		}
	}
	h.mu.Lock()
	h.counts[index]++
	h.sum += seconds
	h.count++
	h.mu.Unlock()
}

// histogramSnapshot is an immutable copy for rendering.
type histogramSnapshot struct {
	// cumulative[i] is the number of observations <= durationBuckets[i]; the
	// last element is the +Inf bucket (the total count).
	cumulative []int64
	sum        float64
	count      int64
}

func (h *histogram) snapshot() histogramSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	cumulative := make([]int64, len(h.counts))
	var running int64
	for i, n := range h.counts {
		running += n
		cumulative[i] = running
	}
	return histogramSnapshot{cumulative: cumulative, sum: h.sum, count: h.count}
}

type metricsRequestKey struct {
	method string
	route  string
	status string
}

type metricsRouteKey struct {
	method string
	route  string
}

type httpMetrics struct {
	mu        sync.RWMutex
	requests  map[metricsRequestKey]*atomic.Int64
	durations map[metricsRouteKey]*histogram
	queries   map[string]*histogram
}

func newHTTPMetrics() *httpMetrics {
	return &httpMetrics{
		requests:  make(map[metricsRequestKey]*atomic.Int64),
		durations: make(map[metricsRouteKey]*histogram),
		queries:   make(map[string]*histogram),
	}
}

func (m *httpMetrics) recordRequest(method, route string, status int, elapsed time.Duration) {
	method = metricMethod(method)
	statusLabel := strconv.Itoa(status)

	requestKey := metricsRequestKey{method: method, route: route, status: statusLabel}
	m.mu.RLock()
	counter := m.requests[requestKey]
	m.mu.RUnlock()
	if counter == nil {
		m.mu.Lock()
		counter = m.requests[requestKey]
		if counter == nil {
			counter = &atomic.Int64{}
			m.requests[requestKey] = counter
		}
		m.mu.Unlock()
	}
	counter.Add(1)

	routeKey := metricsRouteKey{method: method, route: route}
	m.mu.RLock()
	hist := m.durations[routeKey]
	m.mu.RUnlock()
	if hist == nil {
		m.mu.Lock()
		hist = m.durations[routeKey]
		if hist == nil {
			hist = newHistogram()
			m.durations[routeKey] = hist
		}
		m.mu.Unlock()
	}
	hist.observe(elapsed.Seconds())
}

func (m *httpMetrics) recordQuery(query string, elapsed time.Duration) {
	m.mu.RLock()
	hist := m.queries[query]
	m.mu.RUnlock()
	if hist == nil {
		m.mu.Lock()
		hist = m.queries[query]
		if hist == nil {
			hist = newHistogram()
			m.queries[query] = hist
		}
		m.mu.Unlock()
	}
	hist.observe(elapsed.Seconds())
}

type httpRequestSample struct {
	key   metricsRequestKey
	value int64
}

type httpDurationSample struct {
	key  metricsRouteKey
	snap histogramSnapshot
}

type queryDurationSample struct {
	query string
	snap  histogramSnapshot
}

func (m *httpMetrics) snapshot() ([]httpRequestSample, []httpDurationSample, []queryDurationSample) {
	m.mu.RLock()
	requestKeys := make([]metricsRequestKey, 0, len(m.requests))
	for key := range m.requests {
		requestKeys = append(requestKeys, key)
	}
	durationKeys := make([]metricsRouteKey, 0, len(m.durations))
	for key := range m.durations {
		durationKeys = append(durationKeys, key)
	}
	queryNames := make([]string, 0, len(m.queries))
	for name := range m.queries {
		queryNames = append(queryNames, name)
	}
	m.mu.RUnlock()

	sort.Slice(requestKeys, func(i, j int) bool {
		a, b := requestKeys[i], requestKeys[j]
		if a.method != b.method {
			return a.method < b.method
		}
		if a.route != b.route {
			return a.route < b.route
		}
		return a.status < b.status
	})
	sort.Slice(durationKeys, func(i, j int) bool {
		a, b := durationKeys[i], durationKeys[j]
		if a.method != b.method {
			return a.method < b.method
		}
		return a.route < b.route
	})
	sort.Strings(queryNames)

	requests := make([]httpRequestSample, 0, len(requestKeys))
	for _, key := range requestKeys {
		requests = append(requests, httpRequestSample{key: key, value: m.requests[key].Load()})
	}
	durations := make([]httpDurationSample, 0, len(durationKeys))
	for _, key := range durationKeys {
		durations = append(durations, httpDurationSample{key: key, snap: m.durations[key].snapshot()})
	}
	queries := make([]queryDurationSample, 0, len(queryNames))
	for _, name := range queryNames {
		queries = append(queries, queryDurationSample{query: name, snap: m.queries[name].snapshot()})
	}
	return requests, durations, queries
}

// metricMethod bounds the method label to the methods the server routes.
func metricMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

// metricRoute returns the chi route pattern, never the raw path, so labels
// stay bounded and never contain website IDs or asset names.
func metricRoute(r *http.Request) string {
	if routeCtx := chi.RouteContext(r.Context()); routeCtx != nil {
		if pattern := routeCtx.RoutePattern(); pattern != "" {
			return pattern
		}
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		return "/api/unmatched"
	}
	return "spa"
}

// analyticsQueryKinds maps the analytics query routes to the query label used
// by trickle_query_duration_seconds.
var analyticsQueryKinds = map[string]string{
	"/api/websites/{websiteID}/stats":                "stats",
	"/api/websites/{websiteID}/pageviews":            "pageviews",
	"/api/websites/{websiteID}/metrics":              "metrics",
	"/api/websites/{websiteID}/events":               "events",
	"/api/websites/{websiteID}/sessions":             "sessions",
	"/api/websites/{websiteID}/sessions/{sessionID}": "session",
	"/api/websites/{websiteID}/realtime":             "realtime",
	"/api/websites/{websiteID}/export":               "export",
}

func metricQuery(route string) string {
	return analyticsQueryKinds[route]
}

// observeRequests records HTTP request counts, latency histograms and
// analytics query timings. It wraps accessLog so every request (including
// health checks) is counted, while log verbosity keeps its own policy.
func (s *Server) observeRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		elapsed := time.Since(start)

		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		route := metricRoute(r)
		s.obs.metrics.recordRequest(r.Method, route, status, elapsed)
		if query := metricQuery(route); query != "" {
			s.obs.metrics.recordQuery(query, elapsed)
		}
	})
}

// metricsAuthorized accepts either the configured bearer token or an
// authenticated administrator session. With TRICKLE_METRICS_TOKEN unset only
// the session is accepted; there is no unauthenticated loopback exception.
func (s *Server) metricsAuthorized(r *http.Request) bool {
	if s.cfg.MetricsToken != "" {
		if token, ok := parseBearerHeader(r.Header.Get("Authorization")); ok && tokensEqual(token, s.cfg.MetricsToken) {
			return true
		}
	}
	user, err := s.currentUser(r)
	return err == nil && user != nil && user.Role == "admin"
}

func parseBearerHeader(header string) (string, bool) {
	const prefix = "Bearer "
	header = strings.TrimSpace(header)
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	if token == "" {
		return "", false
	}
	return token, true
}

func tokensEqual(got, want string) bool {
	gotHash := sha256.Sum256([]byte(got))
	wantHash := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) == 1
}

func (s *Server) handlePrometheusMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.metricsAuthorized(r) {
		if s.cfg.MetricsToken != "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="trickle metrics"`)
		}
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	now := time.Now()
	var stats ingest.Stats
	if s.ing != nil {
		stats = s.ing.Stats()
	}
	recentFailures := s.obs.failures.observe(stats.Failed, now)
	body := s.renderMetrics(now, stats, recentFailures)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(body); err != nil {
		s.log.Debug("write metrics", "err", err)
	}
}

func (s *Server) renderMetrics(now time.Time, stats ingest.Stats, recentFailures int64) []byte {
	var b bytes.Buffer

	writeMetricHeader(&b, "trickle_build_info", "Build information for this Trickle process.", "gauge")
	fmt.Fprintf(&b, "trickle_build_info%s 1\n", formatLabels(labelPair{"version", s.version}))

	writeMetricHeader(&b, "trickle_uptime_seconds", "Seconds since the HTTP server was created.", "gauge")
	fmt.Fprintf(&b, "trickle_uptime_seconds %s\n", formatFloat(now.Sub(s.started).Seconds()))

	// Ingest queue and counters. When ingest.Stats gains dropped/retried
	// counters, expose them here as trickle_ingest_dropped_total and
	// trickle_ingest_retried_total without changing the names below.
	writeMetricHeader(&b, "trickle_ingest_queue_depth", "Events currently waiting in the ingest queue.", "gauge")
	fmt.Fprintf(&b, "trickle_ingest_queue_depth %d\n", stats.QueueDepth)
	writeMetricHeader(&b, "trickle_ingest_queue_capacity", "Configured capacity of the ingest queue.", "gauge")
	fmt.Fprintf(&b, "trickle_ingest_queue_capacity %d\n", queueCapacity(s.cfg))
	writeMetricHeader(&b, "trickle_ingest_enqueued_total", "Events submitted to the ingest queue.", "counter")
	fmt.Fprintf(&b, "trickle_ingest_enqueued_total %d\n", stats.Enqueued)
	writeMetricHeader(&b, "trickle_ingest_written_total", "Events written to the database.", "counter")
	fmt.Fprintf(&b, "trickle_ingest_written_total %d\n", stats.Written)
	writeMetricHeader(&b, "trickle_ingest_batches_total", "Successful ingest batches written to the database.", "counter")
	fmt.Fprintf(&b, "trickle_ingest_batches_total %d\n", stats.Batches)
	writeMetricHeader(&b, "trickle_ingest_failed_total", "Failed ingest batches and session identify updates.", "counter")
	fmt.Fprintf(&b, "trickle_ingest_failed_total %d\n", stats.Failed)
	writeMetricHeader(&b, "trickle_ingest_dropped_total", "Events permanently dropped after ingest retries were exhausted.", "counter")
	fmt.Fprintf(&b, "trickle_ingest_dropped_total %d\n", stats.Dropped)
	writeMetricHeader(&b, "trickle_ingest_retried_total", "Ingest write attempts retried after transient storage errors.", "counter")
	fmt.Fprintf(&b, "trickle_ingest_retried_total %d\n", stats.Retries)
	writeMetricHeader(&b, "trickle_ingest_recent_failures", "Ingest failures observed within the readiness failure window.", "gauge")
	fmt.Fprintf(&b, "trickle_ingest_recent_failures %d\n", recentFailures)

	// Online GeoIP provider traffic. Local lookups are not included.
	geo := collect.OnlineGeoStats()
	writeMetricHeader(&b, "trickle_geoip_upstream_requests_total", "Online GeoIP provider requests attempted.", "counter")
	fmt.Fprintf(&b, "trickle_geoip_upstream_requests_total%s %d\n", formatLabels(labelPair{"provider", "ipinfo"}), geo.IPInfo.Requests)
	fmt.Fprintf(&b, "trickle_geoip_upstream_requests_total%s %d\n", formatLabels(labelPair{"provider", "ipapi"}), geo.IPAPI.Requests)
	writeMetricHeader(&b, "trickle_geoip_upstream_errors_total", "Online GeoIP provider requests that failed.", "counter")
	fmt.Fprintf(&b, "trickle_geoip_upstream_errors_total%s %d\n", formatLabels(labelPair{"provider", "ipinfo"}), geo.IPInfo.Errors)
	fmt.Fprintf(&b, "trickle_geoip_upstream_errors_total%s %d\n", formatLabels(labelPair{"provider", "ipapi"}), geo.IPAPI.Errors)

	requests, durations, queries := s.obs.metrics.snapshot()

	writeMetricHeader(&b, "trickle_http_requests_total", "HTTP requests handled, by method, route pattern and status code.", "counter")
	for _, sample := range requests {
		fmt.Fprintf(&b, "trickle_http_requests_total%s %d\n",
			formatLabels(
				labelPair{"method", sample.key.method},
				labelPair{"route", sample.key.route},
				labelPair{"status", sample.key.status},
			),
			sample.value,
		)
	}

	writeMetricHeader(&b, "trickle_http_request_duration_seconds", "HTTP request duration in seconds.", "histogram")
	for _, sample := range durations {
		writeHistogramSeries(&b, "trickle_http_request_duration_seconds",
			[]labelPair{{"method", sample.key.method}, {"route", sample.key.route}},
			sample.snap,
		)
	}

	writeMetricHeader(&b, "trickle_query_duration_seconds", "Analytics query endpoint duration in seconds, including cache lookups and response rendering.", "histogram")
	for _, sample := range queries {
		writeHistogramSeries(&b, "trickle_query_duration_seconds",
			[]labelPair{{"query", sample.query}},
			sample.snap,
		)
	}

	return b.Bytes()
}

type labelPair struct {
	name  string
	value string
}

func formatLabels(labels ...labelPair) string {
	if len(labels) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, label := range labels {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(label.name)
		b.WriteString(`="`)
		b.WriteString(escapeLabel(label.value))
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

func escapeLabel(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	return value
}

func formatFloat(value float64) string {
	return strconv.FormatFloat(value, 'g', -1, 64)
}

func writeMetricHeader(b *bytes.Buffer, name, help, kind string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
}

func writeHistogramSeries(b *bytes.Buffer, name string, labels []labelPair, snap histogramSnapshot) {
	for i, bound := range durationBuckets {
		bucketLabels := append(append([]labelPair{}, labels...), labelPair{"le", formatFloat(bound)})
		fmt.Fprintf(b, "%s_bucket%s %d\n", name, formatLabels(bucketLabels...), snap.cumulative[i])
	}
	overflowLabels := append(append([]labelPair{}, labels...), labelPair{"le", "+Inf"})
	fmt.Fprintf(b, "%s_bucket%s %d\n", name, formatLabels(overflowLabels...), snap.cumulative[len(snap.cumulative)-1])
	fmt.Fprintf(b, "%s_sum%s %s\n", name, formatLabels(labels...), formatFloat(snap.sum))
	fmt.Fprintf(b, "%s_count%s %d\n", name, formatLabels(labels...), snap.count)
}
