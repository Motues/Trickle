package collect

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/Motues/trickle/internal/store"
)

const (
	// positiveTTL bounds how long a cached website or hostname snapshot may
	// live. Dashboard writes invalidate it; the TTL is the fallback for edits
	// made outside the API (for example a direct SQLite update).
	positiveTTL = 60 * time.Second
	// negativeTTL dampens traffic from bots pointing at random website IDs or
	// spraying unknown hostnames.
	negativeTTL = 30 * time.Second
)

type siteEntry struct {
	site    *store.Website
	expires time.Time
}

// SiteCache is a small TTL cache in front of the website table. The collector
// runs on the hot path, so a hit must not touch SQLite.
//
// Websites can be addressed by ID (the classic data-website-id attribute) or
// by hostname. The hostname index is rebuilt from the website list at most
// once per positiveTTL; it lives next to the per-ID map because both lookups
// share the same invalidation rules.
type SiteCache struct {
	st  *store.Store
	log *slog.Logger
	mu  sync.RWMutex
	// m maps a website UUID to its cache entry (including negative entries).
	m map[string]siteEntry
	// exact/wildcards are refreshed as one snapshot per positiveTTL; an exact
	// match always wins over a wildcard.
	exact          map[string]*store.Website
	wildcards      map[string]*store.Website
	domainsExpires time.Time
	// misses dampens repeated requests for domains that do not exist.
	misses map[string]time.Time
	ttl    time.Duration
	neg    time.Duration
}

// NewSiteCache builds a cache backed by the store.
func NewSiteCache(st *store.Store, log *slog.Logger) *SiteCache {
	if log == nil {
		log = slog.Default()
	}
	return &SiteCache{
		st:        st,
		log:       log,
		m:         make(map[string]siteEntry, 16),
		exact:     make(map[string]*store.Website, 8),
		wildcards: make(map[string]*store.Website, 4),
		misses:    make(map[string]time.Time, 8),
		ttl:       positiveTTL,
		neg:       negativeTTL,
	}
}

// Get returns a live website by ID or ErrWebsiteNotFound.
func (c *SiteCache) Get(ctx context.Context, id string) (*store.Website, error) {
	now := time.Now()

	c.mu.RLock()
	entry, ok := c.m[id]
	c.mu.RUnlock()
	if ok && now.Before(entry.expires) {
		if entry.site == nil {
			return nil, fmt.Errorf("%w: %s", ErrWebsiteNotFound, id)
		}
		return entry.site, nil
	}

	site, err := c.st.GetWebsite(ctx, id)
	if err != nil {
		c.put(id, siteEntry{site: nil, expires: now.Add(c.neg)})
		return nil, fmt.Errorf("%w: %s", ErrWebsiteNotFound, id)
	}
	c.put(id, siteEntry{site: site, expires: now.Add(c.ttl)})
	return site, nil
}

// GetByDomain resolves a website from the request hostname. It is the fallback
// used when the tracking snippet omits data-website-id. An empty or malformed
// host, an unknown host and a host that belongs to no configured website all
// return ErrWebsiteNotFound.
func (c *SiteCache) GetByDomain(ctx context.Context, host string) (*store.Website, error) {
	key := NormalizeHost(host)
	if key == "" {
		return nil, fmt.Errorf("%w: empty hostname", ErrWebsiteNotFound)
	}
	now := time.Now()

	c.mu.RLock()
	if now.Before(c.domainsExpires) {
		site, ok := c.lookupDomainLocked(key)
		missUntil := c.misses[key]
		c.mu.RUnlock()
		if ok {
			return site, nil
		}
		if now.Before(missUntil) {
			return nil, fmt.Errorf("%w: %s", ErrWebsiteNotFound, key)
		}
	} else {
		c.mu.RUnlock()
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Another goroutine may have refreshed the index while we waited for the
	// write lock, so check the expiry again under the lock.
	lockedNow := time.Now()
	if !lockedNow.Before(c.domainsExpires) {
		if err := c.refreshDomainsLocked(ctx, lockedNow); err != nil {
			return nil, err
		}
	}

	if site, ok := c.lookupDomainLocked(key); ok {
		return site, nil
	}

	if c.misses == nil {
		c.misses = make(map[string]time.Time, 8)
	}
	c.pruneMissesLocked()
	c.misses[key] = lockedNow.Add(c.neg)
	return nil, fmt.Errorf("%w: %s", ErrWebsiteNotFound, key)
}

// Invalidate drops a cached website, e.g. after an update or delete. It also
// expires the hostname index so a domain change is visible immediately.
func (c *SiteCache) Invalidate(id string) {
	c.mu.Lock()
	delete(c.m, id)
	c.domainsExpires = time.Time{}
	c.misses = make(map[string]time.Time, 8)
	c.mu.Unlock()
}

func (c *SiteCache) lookupDomainLocked(host string) (*store.Website, bool) {
	if site, ok := c.exact[host]; ok {
		return site, true
	}

	var (
		best     *store.Website
		bestSize int
	)
	for pattern, site := range c.wildcards {
		if !wildcardHostMatches(host, pattern) {
			continue
		}
		// Prefer the most specific wildcard: *.blog.example.com over
		// *.example.com when both would match.
		if len(pattern) > bestSize {
			best = site
			bestSize = len(pattern)
		}
	}
	return best, best != nil
}

// refreshDomainsLocked rebuilds the hostname snapshot from the website table.
// The caller must hold c.mu for writing.
func (c *SiteCache) refreshDomainsLocked(ctx context.Context, now time.Time) error {
	sites, err := c.st.ListWebsites(ctx)
	if err != nil {
		return fmt.Errorf("collect: list websites for domain lookup: %w", err)
	}

	// Oldest website wins when two sites list the same domain, so a later
	// duplicate (often a test copy) cannot steal production traffic.
	sort.SliceStable(sites, func(i, j int) bool {
		if sites[i].CreatedAt != sites[j].CreatedAt {
			return sites[i].CreatedAt < sites[j].CreatedAt
		}
		return sites[i].ID < sites[j].ID
	})

	exact := make(map[string]*store.Website, len(sites))
	wildcards := make(map[string]*store.Website, 4)
	for i := range sites {
		site := &sites[i]
		for _, pattern := range parseDomainPatterns(site.Domain) {
			target := exact
			if pattern.wildcard {
				target = wildcards
			}
			if previous, exists := target[pattern.host]; exists {
				c.log.Debug("website domain already mapped",
					"host", pattern.host,
					"wildcard", pattern.wildcard,
					"kept", previous.ID,
					"ignored", site.ID,
				)
				continue
			}
			target[pattern.host] = site
		}
	}

	c.exact = exact
	c.wildcards = wildcards
	c.domainsExpires = now.Add(c.ttl)
	c.misses = make(map[string]time.Time, 8)
	return nil
}

func (c *SiteCache) pruneMissesLocked() {
	// Bots can spray random domains; reset the negative cache wholesale once
	// it grows past the bound instead of scanning it on every miss.
	if len(c.misses) > 4096 {
		c.misses = make(map[string]time.Time, 8)
	}
}

func (c *SiteCache) put(id string, entry siteEntry) {
	c.mu.Lock()
	// Bound the map: a bot spraying random UUIDs must not grow it forever.
	if len(c.m) > 10_000 {
		for key, e := range c.m {
			if !time.Now().Before(e.expires) {
				delete(c.m, key)
			}
		}
	}
	c.m[id] = entry
	c.mu.Unlock()
}
