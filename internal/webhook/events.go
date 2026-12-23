package webhook

// Event types accepted by webhook subscriptions. EventTest is delivered only by
// the explicit test-send endpoint and cannot be subscribed to.
const (
	EventSummaryDaily  = "summary.daily"
	EventSummaryWeekly = "summary.weekly"
	EventAlertWrite    = "alert.write_failure"
	EventAlertGeoIP    = "alert.geoip_failure"
	EventAlertDisk     = "alert.disk"
	EventAlertDatabase = "alert.database"
	EventTrafficSpike  = "traffic.spike"
	EventTest          = "test"
)

// AllEvents is the ordered allowlist of subscribable event types.
var AllEvents = []string{
	EventSummaryDaily,
	EventSummaryWeekly,
	EventAlertWrite,
	EventAlertGeoIP,
	EventAlertDisk,
	EventAlertDatabase,
	EventTrafficSpike,
}

// ValidEvent reports whether event is one of the subscribable event types.
func ValidEvent(event string) bool {
	for _, candidate := range AllEvents {
		if candidate == event {
			return true
		}
	}
	return false
}
