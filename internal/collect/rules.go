package collect

import (
	"context"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"log/slog"

	"github.com/Motues/trickle/internal/store"
)

type ruleCacheEntry struct {
	rules    []store.FilterRule
	loadedAt time.Time
}

// filterRuleCache keeps enabled filter rules per website for a short period so
// the collection hot path does not hit SQLite on every request. Management
// writes call InvalidateFilterRules for immediate effect.
type filterRuleCache struct {
	st      *store.Store
	log     *slog.Logger
	ttl     time.Duration
	mu      sync.RWMutex
	entries map[string]ruleCacheEntry
}

func newFilterRuleCache(st *store.Store, log *slog.Logger) *filterRuleCache {
	return &filterRuleCache{
		st:      st,
		log:     log,
		ttl:     30 * time.Second,
		entries: make(map[string]ruleCacheEntry, 8),
	}
}

func (c *filterRuleCache) rulesFor(ctx context.Context, websiteID string) []store.FilterRule {
	now := time.Now()
	c.mu.RLock()
	entry, ok := c.entries[websiteID]
	c.mu.RUnlock()
	if ok && now.Sub(entry.loadedAt) < c.ttl {
		return entry.rules
	}
	rules, err := c.st.ListEnabledFilterRulesForWebsite(ctx, websiteID)
	if err != nil {
		c.log.Warn("load filter rules", "website", websiteID, "err", err)
		if ok {
			return entry.rules
		}
		return nil
	}
	c.mu.Lock()
	if len(c.entries) > 1024 {
		c.entries = make(map[string]ruleCacheEntry, 8)
	}
	c.entries[websiteID] = ruleCacheEntry{rules: rules, loadedAt: now}
	c.mu.Unlock()
	return rules
}

func (c *filterRuleCache) invalidate() {
	c.mu.Lock()
	c.entries = make(map[string]ruleCacheEntry, 8)
	c.mu.Unlock()
}

func payloadRulePath(payload *Payload) string {
	raw := strings.TrimSpace(payload.URL)
	if raw == "" {
		return "/"
	}
	if parsed, err := url.Parse(raw); err == nil && parsed.Path != "" {
		return parsed.Path
	}
	if index := strings.IndexAny(raw, "?#"); index >= 0 {
		raw = raw[:index]
	}
	if strings.HasPrefix(raw, "/") {
		return raw
	}
	return "/"
}

// isFiltered evaluates enabled site and global rules in priority order and
// returns true when the first matching rule excludes the request.
func (c *Collector) isFiltered(ctx context.Context, websiteID string, client Client, country string, payload *Payload) bool {
	if c == nil || c.rules == nil {
		return false
	}
	rules := c.rules.rulesFor(ctx, websiteID)
	if len(rules) == 0 {
		return false
	}
	path := payloadRulePath(payload)
	ua := strings.ToLower(client.UserAgent)
	addr, addrErr := netip.ParseAddr(strings.TrimSpace(client.IP))
	for i := range rules {
		rule := &rules[i]
		matched := false
		switch rule.Type {
		case store.FilterRuleIP:
			if addrErr != nil {
				continue
			}
			prefix, err := netip.ParsePrefix(rule.Value)
			if err == nil && prefix.Contains(addr) {
				matched = true
			}
		case store.FilterRulePathPrefix:
			matched = strings.HasPrefix(path, rule.Value)
		case store.FilterRuleCountry:
			matched = strings.EqualFold(strings.TrimSpace(country), rule.Value)
		case store.FilterRuleUserAgent:
			matched = strings.Contains(ua, strings.ToLower(rule.Value))
		}
		if !matched {
			continue
		}
		return rule.Action == store.FilterActionExclude
	}
	return false
}
