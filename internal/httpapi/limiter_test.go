package httpapi

import (
	"strconv"
	"testing"
	"time"
)

func TestLoginLimiterPerKey(t *testing.T) {
	l := newLoginLimiter(2, time.Minute)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	if ok, _ := l.allow("a", now); !ok {
		t.Fatal("fresh key was rejected")
	}
	l.fail("a", now)
	l.fail("a", now)

	if ok, retry := l.allow("a", now); ok || retry <= 0 {
		t.Fatalf("blocked key allowed (ok=%v retry=%v)", ok, retry)
	}
	// A different key is unaffected until the global ceiling trips.
	if ok, _ := l.allow("b", now); !ok {
		t.Fatal("unrelated key was rejected")
	}
}

func TestLoginLimiterGlobalCeiling(t *testing.T) {
	l := newLoginLimiter(2, time.Minute)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	// Simulate an attacker rotating addresses: every attempt gets a new key,
	// so the per-key limit never trips, but the global ceiling must.
	for i := 0; i < globalLoginLimit; i++ {
		key := "attacker-" + strconv.Itoa(i)
		l.fail(key, now)
	}

	if ok, retry := l.allow("new-key", now); ok || retry <= 0 {
		t.Fatalf("global ceiling did not block (ok=%v retry=%v)", ok, retry)
	}

	// The window expires and logins recover.
	later := now.Add(globalLoginWindow + time.Second)
	if ok, _ := l.allow("new-key", later); !ok {
		t.Fatal("login still blocked after the window expired")
	}
}

func TestLoginLimiterReset(t *testing.T) {
	l := newLoginLimiter(1, time.Minute)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	l.fail("a", now)
	if ok, _ := l.allow("a", now); ok {
		t.Fatal("key should be locked")
	}
	l.reset("a")
	if ok, _ := l.allow("a", now); !ok {
		t.Fatal("reset did not clear the lock")
	}
}
