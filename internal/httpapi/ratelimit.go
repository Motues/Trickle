package httpapi

import (
	"math"
	"sync"
	"time"
)

// tokenLimiter is a per-key token bucket used to bound the public collection
// endpoints. A nil *tokenLimiter is valid and allows everything, so the
// feature can be switched off with TRICKLE_INGEST_RATE_PER_MIN=0.
//
// The limiter is deliberately in-memory: like the login limiter, losing the
// state on restart is acceptable for a single-instance analytics tool, and it
// keeps the collection hot path free of database writes.
type tokenLimiter struct {
	mu      sync.Mutex
	buckets map[string]*tokenBucket
	// rate is tokens added per second; burst is the bucket capacity.
	rate  float64
	burst float64
	// maxBuckets bounds memory when clients spray random addresses.
	maxBuckets int
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

// newTokenLimiter builds a limiter that allows perMinute requests per key with
// burst headroom. perMinute <= 0 disables throttling.
func newTokenLimiter(perMinute, burst int) *tokenLimiter {
	if perMinute <= 0 {
		return nil
	}
	if burst <= 0 {
		burst = perMinute
	}
	return &tokenLimiter{
		buckets:    make(map[string]*tokenBucket, 64),
		rate:       float64(perMinute) / 60,
		burst:      float64(burst),
		maxBuckets: 8192,
	}
}

// allow charges cost tokens to key and reports whether the request may
// proceed, plus how long to wait when it may not.
func (l *tokenLimiter) allow(key string, cost float64, now time.Time) (bool, time.Duration) {
	if l == nil {
		return true, 0
	}
	if cost <= 0 {
		cost = 1
	}
	if cost > l.burst {
		cost = l.burst
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	bucket, ok := l.buckets[key]
	if !ok {
		l.pruneLocked(now)
		// A new visitor starts with a full bucket, so the first request is
		// never delayed by a nearly empty shared one.
		bucket = &tokenBucket{tokens: l.burst, last: now}
		l.buckets[key] = bucket
	}

	if elapsed := now.Sub(bucket.last).Seconds(); elapsed > 0 {
		bucket.tokens = math.Min(l.burst, bucket.tokens+elapsed*l.rate)
		bucket.last = now
	}

	if bucket.tokens >= cost {
		bucket.tokens -= cost
		return true, 0
	}

	missing := cost - bucket.tokens
	wait := time.Duration(missing / l.rate * float64(time.Second))
	if wait <= 0 {
		wait = time.Second
	}
	return false, wait
}

// pruneLocked keeps the map bounded. It is called before inserting a new key,
// so a client rotating addresses cannot grow the map without limit.
func (l *tokenLimiter) pruneLocked(now time.Time) {
	if len(l.buckets) < l.maxBuckets {
		return
	}
	cutoff := now.Add(-10 * time.Minute)
	for key, bucket := range l.buckets {
		if bucket.last.Before(cutoff) {
			delete(l.buckets, key)
		}
	}
	// Still full: drop arbitrary entries. The limiter is a safety valve, not
	// an accounting system, so forgetting a bucket only resets its budget.
	for key := range l.buckets {
		if len(l.buckets) < l.maxBuckets {
			break
		}
		delete(l.buckets, key)
	}
}
