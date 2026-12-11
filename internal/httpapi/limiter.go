package httpapi

import (
	"sync"
	"time"
)

// globalLoginLimit bounds failed logins across every client address. The
// per-IP throttle alone can be sidestepped by an attacker with a pool of
// addresses, so a second, coarser ceiling keeps distributed guessing bounded.
// Tripping it locks logins for globalLoginWindow, which also means an attacker
// can briefly lock the administrator out; a short window keeps that trade-off
// acceptable for a single-admin tool.
const (
	globalLoginLimit  = 50
	globalLoginWindow = 5 * time.Minute
)

// loginLimiter throttles repeated failed logins per client IP. It is
// deliberately in-memory: a restart clearing the lockout is acceptable for a
// single-admin tool, and it avoids a database write on every attempt.
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string]*loginAttempt
	limit    int
	window   time.Duration

	globalFailures     int
	globalFirst        time.Time
	globalBlockedUntil time.Time
}

type loginAttempt struct {
	failures     int
	first        time.Time
	blockedUntil time.Time
	lastSeen     time.Time
}

func newLoginLimiter(limit int, window time.Duration) *loginLimiter {
	if limit <= 0 {
		limit = 5
	}
	if window <= 0 {
		window = 15 * time.Minute
	}
	return &loginLimiter{
		attempts: make(map[string]*loginAttempt),
		limit:    limit,
		window:   window,
	}
}

// allow reports whether key may attempt a login, plus how long to wait when it
// may not.
func (l *loginLimiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.pruneLocked(now)

	if l.globalBlockedUntil.After(now) {
		return false, l.globalBlockedUntil.Sub(now)
	}
	if !l.globalFirst.IsZero() && now.Sub(l.globalFirst) > globalLoginWindow {
		l.globalFailures = 0
		l.globalFirst = time.Time{}
		l.globalBlockedUntil = time.Time{}
	}

	attempt, ok := l.attempts[key]
	if !ok {
		return true, 0
	}
	if attempt.blockedUntil.After(now) {
		return false, attempt.blockedUntil.Sub(now)
	}
	if now.Sub(attempt.first) > l.window {
		attempt.failures = 0
		attempt.first = time.Time{}
		attempt.blockedUntil = time.Time{}
	}
	return true, 0
}

// fail records a failed attempt and locks the key out for the window once the
// limit is reached.
func (l *loginLimiter) fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.globalFirst.IsZero() || now.Sub(l.globalFirst) > globalLoginWindow {
		l.globalFailures = 0
		l.globalFirst = now
	}
	l.globalFailures++
	if l.globalFailures >= globalLoginLimit {
		l.globalBlockedUntil = now.Add(globalLoginWindow)
	}

	attempt, ok := l.attempts[key]
	if !ok {
		attempt = &loginAttempt{}
		l.attempts[key] = attempt
	}
	if attempt.first.IsZero() || now.Sub(attempt.first) > l.window {
		attempt.failures = 0
		attempt.first = now
	}
	attempt.failures++
	attempt.lastSeen = now
	if attempt.failures >= l.limit {
		attempt.blockedUntil = now.Add(l.window)
	}
}

// reset clears the record after a successful login.
func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
	l.globalFailures = 0
	l.globalFirst = time.Time{}
	l.globalBlockedUntil = time.Time{}
}

func (l *loginLimiter) pruneLocked(now time.Time) {
	if len(l.attempts) < 4096 {
		return
	}
	cutoff := now.Add(-2 * l.window)
	for key, attempt := range l.attempts {
		if attempt.lastSeen.Before(cutoff) && attempt.blockedUntil.Before(now) {
			delete(l.attempts, key)
		}
	}
}
