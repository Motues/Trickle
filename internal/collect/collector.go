package collect

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/internal/store"
)

const (
	// maxPropsBytes caps the JSON properties we store per event/session.
	maxPropsBytes = 8 << 10
	// historicalWindow is how far back a tracker may back-date an event.
	historicalWindow = 7 * 24 * time.Hour
)

// Options configures a Collector.
type Options struct {
	// Secret is the HMAC key for session IDs and cache tokens.
	Secret []byte
	// SaltRotation is "month", "day" or "none".
	SaltRotation string
	// EnableClientSalt mixes the tracker's validated payload.salt into the
	// session HMAC. Off by default; when off the client salt is ignored.
	EnableClientSalt bool
	// DisableBotCheck disables user-agent bot filtering.
	DisableBotCheck bool
	// IgnoreLocalhost drops requests from loopback/private addresses.
	IgnoreLocalhost bool
	// Now is injectable for tests.
	Now func() time.Time
	// Logger defaults to slog.Default().
	Logger *slog.Logger
	// GeoProvider selects the online geolocation provider: "local", "ipinfo"
	// or "ipapi". Empty means local-only.
	GeoProvider string
	// GeoToken is the credential for the online provider. It is never logged.
	GeoToken string
	// GeoIPInfoURL and GeoIPAPIURL override the provider endpoints. They are
	// injectable for tests; empty values use the public services.
	GeoIPInfoURL string
	GeoIPAPIURL  string
	// GeoAllowInsecure explicitly permits plaintext HTTP provider endpoints
	// (ip-api.com). Without it, HTTP endpoints are disabled and fall back local.
	GeoAllowInsecure bool
	// QueryParams controls how the page URL query string is stored:
	// "all" (default), "redact" or "strip". See QueryParamsAll,
	// QueryParamsRedact and QueryParamsStrip.
	QueryParams string
	// QueryParamAllowlist, when non-empty, restricts the stored query string
	// to these parameter names (matched case-insensitively); other parameters
	// are dropped. In redact mode allowlisted sensitive names are still
	// redacted. strip mode ignores the allowlist.
	QueryParamAllowlist []string
	// ErrorsEnabled stores browser exception reports (type=error). Disabled by
	// default, matching the historical no-op behaviour.
	ErrorsEnabled bool
	// ErrorRatePerMinute caps stored error reports per website per minute.
	// Zero uses the default (60).
	ErrorRatePerMinute int
}

// Collector turns a tracker request into database work.
type Collector struct {
	opts   Options
	now    func() time.Time
	signer *signer
	ident  *identity
	sites  *SiteCache
	ing    *ingest.Ingester
	geo    *GeoResolver
	query  queryPolicy
	log    *slog.Logger

	// domainMisses deduplicates the warning about an unconfigured hostname so
	// a tracker on a misconfigured site cannot flood the log.
	domainMissMu    sync.Mutex
	domainMisses    map[string]time.Time
	domainMissTTL   time.Duration
	domainMissLimit int
	errorMu         sync.Mutex
	errorWindows    map[string]errorWindow
	rules           *filterRuleCache
}

type errorWindow struct {
	minute int64
	count  int
}

// New builds a collector. geo may be nil.
func New(st *store.Store, ing *ingest.Ingester, geo *Geo, opts Options) *Collector {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	geoResolver := newGeoResolver(geo, opts.GeoProvider, opts.GeoToken, geoEndpoints{
		IPInfo:        opts.GeoIPInfoURL,
		IPAPI:         opts.GeoIPAPIURL,
		AllowInsecure: opts.GeoAllowInsecure,
	}, opts.Logger)
	return &Collector{
		opts:            opts,
		now:             opts.Now,
		signer:          newSigner(opts.Secret),
		ident:           newIdentityWithClientSalt(opts.Secret, opts.SaltRotation, opts.EnableClientSalt),
		sites:           NewSiteCache(st, opts.Logger),
		ing:             ing,
		geo:             geoResolver,
		query:           newQueryPolicy(opts.QueryParams, opts.QueryParamAllowlist),
		log:             opts.Logger,
		domainMisses:    make(map[string]time.Time, 16),
		domainMissTTL:   unconfiguredDomainLogTTL,
		domainMissLimit: unconfiguredDomainLogLimit,
		errorWindows:    make(map[string]errorWindow, 16),
		rules:           newFilterRuleCache(st, opts.Logger),
	}
}

// ConfigureGeo switches the online geolocation provider at runtime. It is safe
// on a nil collector and invalid configurations fall back to local-only.
func (c *Collector) ConfigureGeo(provider, token string, allowInsecure bool) {
	if c == nil || c.geo == nil {
		return
	}
	c.geo.Configure(provider, token, allowInsecure)
}

// GeoStatus reports the local database source and the active provider so the
// HTTP layer can render the settings page.
func (c *Collector) GeoStatus() GeoStatus {
	if c == nil || c.geo == nil {
		return GeoStatus{LocalSource: GeoSourceNone, Provider: GeoProviderLocal}
	}
	return c.geo.Status()
}

// SetLocalGeo swaps the local database at runtime, e.g. after the settings page
// installed a city database. It is the hot-swap half of the managed database
// library, which only knows the Collector through this interface.
func (c *Collector) SetLocalGeo(geo *Geo) {
	if c == nil || c.geo == nil {
		return
	}
	c.geo.SetLocal(geo)
}

// LocalGeoStatus reports the local database currently in use.
func (c *Collector) LocalGeoStatus() GeoLocalStatus {
	if c == nil || c.geo == nil {
		return GeoLocalStatus{Source: GeoSourceNone}
	}
	return c.geo.LocalStatus()
}

// TestGeo runs a settings test lookup. Unlike the collection path it bypasses
// the online cache and reports errors.
func (c *Collector) TestGeo(ctx context.Context, ip string) (GeoResult, error) {
	if c == nil || c.geo == nil {
		if !IsPublicIP(ip) {
			return GeoResult{}, ErrGeoInvalidIP
		}
		return GeoResult{Source: GeoProviderLocal}, nil
	}
	return c.geo.Fresh(ctx, ip)
}

// InvalidateWebsite drops cached website metadata after a dashboard edit. The
// hostname index is rebuilt lazily on the next collection request.
func (c *Collector) InvalidateWebsite(id string) {
	c.sites.Invalidate(id)
}

// InvalidateFilterRules drops cached exclusion rules after a dashboard edit.
func (c *Collector) InvalidateFilterRules() {
	if c == nil || c.rules == nil {
		return
	}
	c.rules.invalidate()
}

// Result describes what the HTTP layer should answer.
type Result struct {
	// Bot means the request was dropped as a bot; answer 200 with a beep.
	Bot bool
	// Noop means nothing was recorded (error reports) and the answer is {}.
	Noop bool
	// SessionID and VisitID are echoed for debugging and for the tracker's
	// getSession() helper.
	SessionID string
	VisitID   string
	// Cache is the new opaque token.
	Cache string
}

// Handle validates, enriches and enqueues one collection request.
func (c *Collector) Handle(ctx context.Context, req *Request, client Client) (*Result, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}

	if req.Type == TypeError {
		if !c.opts.ErrorsEnabled {
			return &Result{Noop: true}, nil
		}
		return c.handleError(ctx, req, client)
	}

	now := c.now()
	payload := &req.Payload

	site, err := c.siteFor(ctx, payload)
	if err != nil {
		// An unknown domain usually means the dashboard has no website covering
		// the page host, which is a configuration error the operator wants to
		// see. A request that carries data-website-id has already identified
		// its site, so its failure is not actionable this way.
		if errors.Is(err, ErrWebsiteNotFound) && strings.TrimSpace(payload.Website) == "" {
			c.logUnconfiguredDomain(payloadHost(payload), payload.URL, client.IP)
		}
		return nil, err
	}

	if c.opts.IgnoreLocalhost && client.IsLocal() {
		return &Result{Bot: true}, nil
	}
	if !c.opts.DisableBotCheck && IsBotUA(client.UserAgent) {
		return &Result{Bot: true}, nil
	}

	ua := ParseUserAgent(client.UserAgent)
	if ua.Bot && !c.opts.DisableBotCheck {
		return &Result{Bot: true}, nil
	}

	country, region, city := c.geo.Lookup(client.IP)
	if c.isFiltered(ctx, site.ID, client, country, payload) {
		return &Result{Noop: true}, nil
	}

	sessionID, visitID := c.resolveIdentity(site.ID, client, payload.Salt, now)

	props, err := req.Props(maxPropsBytes)
	if err != nil {
		return nil, err
	}

	session := &store.Session{
		ID:        sessionID,
		WebsiteID: site.ID,
		Browser:   ua.Browser,
		OS:        ua.OS,
		Device:    ua.Device,
		Screen:    trunc(payload.Screen, 11),
		Language:  trunc(payload.Language, 35),
		Country:   country,
		// These limits are bytes, and Chinese province/city names are multi-byte
		// UTF-8: the old 20/50 byte limits cut them to a few characters. 64/96
		// bytes leave room for full names while still bounding the column.
		Region:     trunc(region, 64),
		City:       trunc(city, 96),
		DistinctID: trunc(payload.ID, 50),
		Props:      props,
		CreatedAt:  now.Unix(),
	}

	var (
		event    *store.Event
		identify *ingest.Identify
	)

	switch req.Type {
	case TypeEvent:
		event, err = buildEvent(site.ID, sessionID, visitID, payload, props, store.EventTypePageView, now, c.query)
		if err != nil {
			return nil, err
		}
		if name := strings.TrimSpace(payload.Name); name != "" {
			event.EventType = store.EventTypeCustom
			event.EventName = trunc(name, 50)
		}
	case TypePerformance:
		event, err = buildEvent(site.ID, sessionID, visitID, payload, "{}", store.EventTypePerformance, now, c.query)
		if err != nil {
			return nil, err
		}
		event.LCP = payload.LCP
		event.INP = payload.INP
		event.CLS = payload.CLS
		event.FCP = payload.FCP
		event.TTFB = payload.TTFB
	case TypeIdentify:
		session.DistinctID = trunc(payload.ID, 50)
		identify = &ingest.Identify{
			WebsiteID:  site.ID,
			SessionID:  sessionID,
			DistinctID: trunc(payload.ID, 50),
			Props:      props,
		}
	}

	item := ingest.Item{Session: session, Event: event, Identify: identify}
	if err := c.ing.Submit(ctx, item); err != nil {
		return nil, err
	}

	return &Result{
		SessionID: sessionID,
		VisitID:   visitID,
		Cache: c.signer.sign(cachePayload{
			Website:   site.ID,
			SessionID: sessionID,
			VisitID:   visitID,
			IssuedAt:  now.Unix(),
		}),
	}, nil
}

// siteFor picks the website a request belongs to. The data-website-id value is
// authoritative when present; otherwise the page hostname selects the site, so
// a snippet can be installed without any per-site attribute.
func (c *Collector) siteFor(ctx context.Context, payload *Payload) (*store.Website, error) {
	if id := strings.TrimSpace(payload.Website); id != "" {
		return c.sites.Get(ctx, id)
	}

	host := payloadHost(payload)
	if host == "" {
		return nil, fmt.Errorf("%w: missing website and hostname", ErrInvalidPayload)
	}
	return c.sites.GetByDomain(ctx, host)
}

// payloadHost returns the hostname the browser was on. The page URL is
// preferred because the tracker derives it from location.href; hostname is the
// fallback for clients that only send the shorter field.
func payloadHost(payload *Payload) string {
	if payload.URL != "" {
		if page, err := url.Parse(payload.URL); err == nil && page.Hostname() != "" {
			return page.Hostname()
		}
	}
	return strings.TrimSpace(payload.Hostname)
}

// resolveIdentity reuses the visit from a valid cache token, otherwise derives
// a fresh one. Identity is IP + user-agent + rotating salt; it is recomputed
// on every request, so a stale token for another visitor can never be replayed.
// The optional client salt is validated inside identity and only mixed in when
// EnableClientSalt is set, so a changed salt also invalidates a cached session.
func (c *Collector) resolveIdentity(websiteID string, client Client, clientSalt string, now time.Time) (sessionID, visitID string) {
	derived := c.ident.sessionWithSalt(websiteID, client.IP, client.UserAgent, clientSalt, now)

	if cached, ok := c.signer.parse(client.CacheToken); ok &&
		cached.Website == websiteID &&
		cached.SessionID == derived {
		if now.Sub(time.Unix(cached.IssuedAt, 0)) <= visitTTL {
			return cached.SessionID, cached.VisitID
		}
	}

	return derived, c.ident.visit(derived, now)
}

func buildEvent(websiteID, sessionID, visitID string, p *Payload, props string, eventType int, now time.Time, query queryPolicy) (*store.Event, error) {
	page, err := url.Parse(p.URL)
	if err != nil || page.Scheme == "" || page.Host == "" {
		return nil, fmt.Errorf("%w: invalid url %q", ErrInvalidPayload, p.URL)
	}

	path := page.Path
	if path == "" {
		path = "/"
	}
	if page.Fragment != "" {
		path += "#" + page.Fragment
	}

	event := &store.Event{
		WebsiteID: websiteID,
		SessionID: sessionID,
		VisitID:   visitID,
		CreatedAt: eventTime(p.Timestamp, now),
		EventType: eventType,
		URLPath:   trunc(path, 500),
		// Apply the retention policy before truncating so a long sensitive
		// value cannot survive truncation or be stored in the database at all.
		URLQuery:  trunc(query.apply(page.RawQuery), 500),
		PageTitle: trunc(p.Title, 500),
		Hostname:  trunc(firstNonEmpty(p.Hostname, page.Hostname()), 100),
		Tag:       trunc(p.Tag, 50),
		Props:     props,
	}

	// Attribution columns are always derived from the original URL, even when
	// the stored url_query has been stripped or restricted by an allowlist.
	params := page.Query()
	event.UTMSource = trunc(params.Get("utm_source"), 255)
	event.UTMMedium = trunc(params.Get("utm_medium"), 255)
	event.UTMCampaign = trunc(params.Get("utm_campaign"), 255)
	event.UTMContent = trunc(params.Get("utm_content"), 255)
	event.UTMTerm = trunc(params.Get("utm_term"), 255)
	// Ad click IDs are attribution identifiers derived from the original URL
	// too, even when url_query is stripped, redacted or allowlisted. Only the
	// six recognized IDs are stored; the rest of the query string is never
	// added to the database by this feature.
	event.Gclid = trunc(params.Get("gclid"), 255)
	event.Fbclid = trunc(params.Get("fbclid"), 255)
	event.Msclkid = trunc(params.Get("msclkid"), 255)
	event.Ttclid = trunc(params.Get("ttclid"), 255)
	event.LiFatID = trunc(params.Get("li_fat_id"), 255)
	event.Twclid = trunc(params.Get("twclid"), 255)
	// AI detection markers are derived from the original URL like UTM values,
	// even when url_query is stripped or allowlisted. Only the derived
	// provider/channel/detection columns are stored, never these raw values.
	event.GoogSrc = trunc(params.Get("googsrc"), 255)
	event.OppRef = trunc(params.Get("oppref"), 255)

	event.ReferrerDomain, event.ReferrerPath = referrerOf(page, p.Referrer)

	return event, nil
}

// referrerOf resolves the referrer and drops self-referrals, matching the
// tracker's behaviour of stripping the origin for same-site navigation.
func referrerOf(page *url.URL, raw string) (domain, path string) {
	if raw == "" {
		return "", ""
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return "", ""
	}
	if !ref.IsAbs() {
		ref = page.ResolveReference(ref)
	}

	host := strings.TrimPrefix(strings.ToLower(ref.Hostname()), "www.")
	pageHost := strings.TrimPrefix(strings.ToLower(page.Hostname()), "www.")
	if host == "" || host == pageHost {
		return "", ""
	}
	return trunc(host, 500), trunc(ref.Path, 500)
}

func eventTime(timestamp int64, now time.Time) int64 {
	nowUnix := now.Unix()
	if timestamp > 0 && timestamp <= nowUnix+300 && timestamp >= nowUnix-int64(historicalWindow/time.Second) {
		return timestamp
	}
	return nowUnix
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

const (
	// unconfiguredDomainLogTTL is the window in which a hostname is logged
	// once, no matter how many page views it produces.
	unconfiguredDomainLogTTL = 30 * time.Second
	// unconfiguredDomainLogLimit bounds the deduplication map.
	unconfiguredDomainLogLimit = 2048
)

// logUnconfiguredDomain warns once per hostname per window. It never changes
// the collection response: the HTTP layer still answers "website not found".
func (c *Collector) logUnconfiguredDomain(host, rawURL, ip string) {
	host = NormalizeHost(host)
	if host == "" {
		return
	}
	now := c.now()

	c.domainMissMu.Lock()
	if seen, ok := c.domainMisses[host]; ok && now.Sub(seen) < c.domainMissTTL {
		c.domainMissMu.Unlock()
		return
	}
	if len(c.domainMisses) >= c.domainMissLimit {
		for key, seen := range c.domainMisses {
			if now.Sub(seen) >= c.domainMissTTL {
				delete(c.domainMisses, key)
			}
		}
		if len(c.domainMisses) >= c.domainMissLimit {
			c.domainMisses = make(map[string]time.Time, 16)
		}
	}
	c.domainMisses[host] = now
	c.domainMissMu.Unlock()

	c.log.Warn("unconfigured website domain",
		"host", host,
		"path", pagePath(rawURL),
		"ip", ip,
	)
}

// pagePath extracts the path without the query string, so logged parameters
// (utm_*, tokens) never end up in the log. An unparsable or empty URL yields
// an empty path.
func pagePath(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return parsed.Path
}
