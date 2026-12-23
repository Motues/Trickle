package httpapi

// observability groups the per-process runtime state shared by /metrics and
// /readyz: request/query histograms, GeoIP counters are package-level in
// collect, and the recent-ingest-failure window.
type observability struct {
	metrics  *httpMetrics
	failures *failureTracker
}

func newObservability() *observability {
	return &observability{
		metrics:  newHTTPMetrics(),
		failures: newFailureTracker(readinessFailureWindow),
	}
}
