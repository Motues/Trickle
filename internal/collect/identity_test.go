package collect

import (
	"strings"
	"testing"
	"time"
)

var testSecret = []byte("0123456789abcdef0123456789abcdef")

func TestSessionDeterministic(t *testing.T) {
	id := newIdentity(testSecret, "month")
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	a := id.session("site-1", "203.0.113.7", "UA/1", now)
	b := id.session("site-1", "203.0.113.7", "UA/1", now.Add(5*time.Minute))
	if a != b {
		t.Fatalf("session changed within the same month: %q vs %q", a, b)
	}
	if len(a) != 32 {
		t.Fatalf("session length = %d, want 32", len(a))
	}
}

func TestSessionVariesByInput(t *testing.T) {
	id := newIdentity(testSecret, "none")
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	base := id.session("site-1", "203.0.113.7", "UA/1", now)
	if got := id.session("site-2", "203.0.113.7", "UA/1", now); got == base {
		t.Error("website is not part of the session hash")
	}
	if got := id.session("site-1", "203.0.113.8", "UA/1", now); got == base {
		t.Error("ip is not part of the session hash")
	}
	if got := id.session("site-1", "203.0.113.7", "UA/2", now); got == base {
		t.Error("user-agent is not part of the session hash")
	}
	if got := id.session("site-1", "203.0.113.7", "UA/1", now); got != base {
		t.Error("session hash is not deterministic")
	}
	if got := id.session("site-1", "203.0.113.7", "UA/1", now); got == newIdentity([]byte("other-secret"), "none").session("site-1", "203.0.113.7", "UA/1", now) {
		t.Error("secret is not part of the session hash")
	}
}

func TestSaltRotation(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	monthly := newIdentity(testSecret, "month")
	if monthly.session("s", "1.2.3.4", "ua", now) != monthly.session("s", "1.2.3.4", "ua", now.AddDate(0, 0, 20)) {
		t.Error("monthly salt changed within the same month")
	}
	if monthly.session("s", "1.2.3.4", "ua", now) == monthly.session("s", "1.2.3.4", "ua", now.AddDate(0, 1, 0)) {
		t.Error("monthly salt did not rotate across months")
	}

	daily := newIdentity(testSecret, "day")
	if daily.session("s", "1.2.3.4", "ua", now) == daily.session("s", "1.2.3.4", "ua", now.AddDate(0, 0, 1)) {
		t.Error("daily salt did not rotate")
	}

	none := newIdentity(testSecret, "none")
	if none.session("s", "1.2.3.4", "ua", now) != none.session("s", "1.2.3.4", "ua", now.AddDate(1, 0, 0)) {
		t.Error("static salt rotated")
	}
}

func TestVisitBucketsByTimeout(t *testing.T) {
	id := newIdentity(testSecret, "month")
	session := id.session("s", "1.2.3.4", "ua", time.Now())

	hour := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	a := id.visit(session, hour)
	b := id.visit(session, hour.Add(29*time.Minute))
	c := id.visit(session, hour.Add(30*time.Minute))

	if a != b {
		t.Error("visit changed within the 30 minute window")
	}
	if a == c {
		t.Error("visit did not change across 30 minute buckets")
	}
	if a == id.visit("other-session", hour) {
		t.Error("visit does not depend on the session")
	}
}

func TestVisitTTL(t *testing.T) {
	if visitTTL != 30*time.Minute {
		t.Fatalf("visitTTL = %s, want 30m", visitTTL)
	}
}

// TestSessionGoldenLegacy locks the session hash of the legacy input format.
// Disabling client salt, or enabling it while the tracker sends an empty or
// invalid salt, must keep producing exactly this value.
func TestSessionGoldenLegacy(t *testing.T) {
	const want = "2f129cb357760fb071a769243d6f51d1"
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	legacy := newIdentity(testSecret, "month")
	if got := legacy.session("site-1", "203.0.113.7", "UA/1", now); got != want {
		t.Fatalf("legacy session = %q, want golden %q", got, want)
	}

	disabled := newIdentityWithClientSalt(testSecret, "month", false)
	if got := disabled.sessionWithSalt("site-1", "203.0.113.7", "UA/1", "client-salt-1", now); got != want {
		t.Errorf("disabled client salt changed the session: %q, want %q", got, want)
	}

	enabled := newIdentityWithClientSalt(testSecret, "month", true)
	for _, salt := range []string{"", "   ", "\t\n", "bad salt", "bad/salt", "bad|salt", "café"} {
		if got := enabled.sessionWithSalt("site-1", "203.0.113.7", "UA/1", salt, now); got != want {
			t.Errorf("enabled with invalid salt %q = %q, want legacy %q", salt, got, want)
		}
	}
}

func TestSessionClientSalt(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	id := newIdentityWithClientSalt(testSecret, "month", true)

	// Golden for the domain-separated client-salt input format.
	const want = "164bd24ecd22e88d1aa4b9e08d2af4f4"
	base := id.sessionWithSalt("site-1", "203.0.113.7", "UA/1", "client-salt-1", now)
	if base != want {
		t.Fatalf("client-salt session = %q, want golden %q", base, want)
	}
	if base == id.session("site-1", "203.0.113.7", "UA/1", now) {
		t.Error("client salt did not affect the session")
	}

	if got := id.sessionWithSalt("site-1", "203.0.113.7", "UA/1", "client-salt-1", now.Add(5*time.Minute)); got != base {
		t.Errorf("same salt changed session within the rotation window: %q vs %q", got, base)
	}
	if got := id.sessionWithSalt("site-1", "203.0.113.7", "UA/1", "  client-salt-1\t", now); got != base {
		t.Error("surrounding whitespace changed the session")
	}
	if got := id.sessionWithSalt("site-1", "203.0.113.7", "UA/1", "client-salt-2", now); got == base {
		t.Error("changing the client salt did not change the session")
	}
	if got := id.sessionWithSalt("site-2", "203.0.113.7", "UA/1", "client-salt-1", now); got == base {
		t.Error("client salt leaked a session across websites")
	}
	if got := id.sessionWithSalt("site-1", "203.0.113.7", "UA/1", "client-salt-1", now.AddDate(0, 1, 0)); got == base {
		t.Error("server salt rotation stopped working with a client salt")
	}

	daily := newIdentityWithClientSalt(testSecret, "day", true)
	day1 := daily.sessionWithSalt("site-1", "203.0.113.7", "UA/1", "client-salt-1", now)
	day2 := daily.sessionWithSalt("site-1", "203.0.113.7", "UA/1", "client-salt-1", now.AddDate(0, 0, 1))
	if day1 == day2 {
		t.Error("daily server rotation stopped working with a client salt")
	}
}

func TestSanitizeClientSalt(t *testing.T) {
	long := strings.Repeat("a", maxClientSaltBytes)
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "whitespace only", raw: " \t\n ", want: ""},
		{name: "simple", raw: "daily-2026-12-10", want: "daily-2026-12-10"},
		{name: "all allowed characters", raw: "Az09._:-", want: "Az09._:-"},
		{name: "trimmed", raw: "  client-salt-1\t", want: "client-salt-1"},
		{name: "inner space", raw: "client salt", want: ""},
		{name: "slash", raw: "a/b", want: ""},
		{name: "pipe", raw: "a|b", want: ""},
		{name: "query separator", raw: "a=b", want: ""},
		{name: "non-ascii", raw: "café", want: ""},
		{name: "cjk", raw: "盐", want: ""},
		{name: "exactly max", raw: long, want: long},
		{name: "over max is truncated", raw: long + "extra", want: long},
		{name: "invalid after max is rejected", raw: long + "!", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeClientSalt(tt.raw); got != tt.want {
				t.Fatalf("sanitizeClientSalt(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestSessionClientSaltTruncation(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	id := newIdentityWithClientSalt(testSecret, "month", true)
	max := strings.Repeat("a", maxClientSaltBytes)

	if got, want := id.sessionWithSalt("site-1", "203.0.113.7", "UA/1", max+"suffix", now), id.sessionWithSalt("site-1", "203.0.113.7", "UA/1", max, now); got != want {
		t.Error("client salts sharing the first 64 bytes produced different sessions")
	}
	if got, want := id.sessionWithSalt("site-1", "203.0.113.7", "UA/1", max+"suffix", now), id.sessionWithSalt("site-1", "203.0.113.7", "UA/1", max+"suffix2", now); got != want {
		t.Error("trailing bytes beyond the 64-byte cap changed the session")
	}
}
