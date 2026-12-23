package collect

import "sync/atomic"

// GeoProviderStats is a snapshot of one online provider's upstream traffic.
type GeoProviderStats struct {
	// Requests counts upstream HTTP lookups attempted (cache hits excluded).
	Requests int64
	// Errors counts lookups that failed before a usable result was returned.
	Errors int64
}

// GeoUpstreamStats is a snapshot of online geolocation provider traffic since
// process start. Local database lookups are not counted.
type GeoUpstreamStats struct {
	IPInfo GeoProviderStats
	IPAPI  GeoProviderStats
}

var (
	geoIPInfoRequests atomic.Int64
	geoIPInfoErrors   atomic.Int64
	geoIPAPIRequests  atomic.Int64
	geoIPAPIErrors    atomic.Int64
)

// OnlineGeoStats returns the current online GeoIP counters. The counters are
// updated atomically on the collection path and are exposed by /metrics.
func OnlineGeoStats() GeoUpstreamStats {
	return GeoUpstreamStats{
		IPInfo: GeoProviderStats{
			Requests: geoIPInfoRequests.Load(),
			Errors:   geoIPInfoErrors.Load(),
		},
		IPAPI: GeoProviderStats{
			Requests: geoIPAPIRequests.Load(),
			Errors:   geoIPAPIErrors.Load(),
		},
	}
}

func recordGeoOnlineRequest(provider string) {
	switch provider {
	case GeoProviderIPInfo:
		geoIPInfoRequests.Add(1)
	case GeoProviderIPAPI:
		geoIPAPIRequests.Add(1)
	}
}

func recordGeoOnlineError(provider string) {
	switch provider {
	case GeoProviderIPInfo:
		geoIPInfoErrors.Add(1)
	case GeoProviderIPAPI:
		geoIPAPIErrors.Add(1)
	}
}
