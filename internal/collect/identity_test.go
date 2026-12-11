package collect

import (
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
