package httpapi

import (
	"sync"
	"time"
)

// responseCache is a tiny TTL cache for expensive read endpoints. The plan
// calls for 30 s of staleness on stats/pageviews/metrics; writes do not
// invalidate it.
type responseCache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
	ttl     time.Duration
	max     int
}

type cacheEntry struct {
	body    []byte
	expires time.Time
}

func newResponseCache(ttl time.Duration, max int) *responseCache {
	if max <= 0 {
		max = 128
	}
	return &responseCache{
		entries: make(map[string]cacheEntry),
		ttl:     ttl,
		max:     max,
	}
}

func (c *responseCache) get(key string) ([]byte, bool) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if !entry.expires.After(now) {
		delete(c.entries, key)
		return nil, false
	}
	return entry.body, true
}

func (c *responseCache) set(key string, body []byte) {
	now := time.Now()

	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.entries) >= c.max {
		for k, entry := range c.entries {
			if !entry.expires.After(now) {
				delete(c.entries, k)
			}
		}
		// Still full: drop arbitrary entries. The cache is an optimization,
		// not a correctness requirement.
		for k := range c.entries {
			if len(c.entries) < c.max {
				break
			}
			delete(c.entries, k)
		}
	}

	c.entries[key] = cacheEntry{
		body:    append([]byte(nil), body...),
		expires: now.Add(c.ttl),
	}
}

// flush drops every entry. Used after destructive site operations so the
// dashboard cannot show pre-reset numbers for another 30 seconds.
func (c *responseCache) flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
}
