package collect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// Online geolocation defaults. The timeout is deliberately short: the lookup
// runs on the collection hot path and must not hold a tracker request open.
const (
	geoRequestTimeout = 1200 * time.Millisecond
	geoResponseLimit  = 64 << 10
	geoPositiveTTL    = 24 * time.Hour
	geoNegativeTTL    = 10 * time.Minute
	geoMaxCacheSize   = 20_000

	defaultIPInfoEndpoint = "https://api.ipinfo.io/lookup/"
	defaultIPAPIEndpoint  = "http://ip-api.com/json/"
)

// Errors returned by online lookups. They never contain the provider token.
var (
	// ErrGeoInvalidIP is returned when a lookup is requested for an address
	// that is not a public unicast IP.
	ErrGeoInvalidIP = errors.New("collect: invalid public IP address")
	// ErrGeoEmptyResult is returned when the provider answered successfully
	// but had no location for the address.
	ErrGeoEmptyResult = errors.New("collect: geoip lookup returned no location")
)

// GeoResult is one location resolved by the local database and/or an online
// provider. Source records what produced it: "local", "ipinfo" or "ipapi".
type GeoResult struct {
	Country string `json:"country"`
	Region  string `json:"region"`
	City    string `json:"city"`
	Source  string `json:"source"`
}

// GeoStatus describes the geolocation setup for the settings UI.
type GeoStatus struct {
	LocalSource        string `json:"localSource"`
	LocalCityAvailable bool   `json:"localCityAvailable"`
	Provider           string `json:"provider"`
}

// GeoLocalStatus describes the local database alone. Source is "embedded",
// "file", "managed" or "none"; Path is empty unless a file is mounted.
type GeoLocalStatus struct {
	Source        string `json:"source"`
	CityAvailable bool   `json:"cityAvailable"`
	Path          string `json:"path"`
	DatabaseType  string `json:"databaseType"`
	BuildTime     int64  `json:"buildTime"`
}

// geoLocator is the local side of the resolver. It is an interface only so
// tests can substitute a database with region/city data.
type geoLocator interface {
	Lookup(ip string) (country, region, city string)
	Source() string
	HasCity() bool
}

// geoDetailer is optionally implemented by a locator that can describe its
// file. *Geo implements it; minimal test locators do not have to.
type geoDetailer interface {
	Path() string
	DatabaseType() string
	BuildTime() int64
}

// GeoResolver combines the local MaxMind database with an optional online
// provider. Local data always wins: the online lookup only fills the fields
// the local database could not answer, and is skipped entirely when the local
// database already knows both region and city.
type GeoResolver struct {
	local geoLocator
	log   *slog.Logger

	ipinfoEndpoint string
	ipapiEndpoint  string

	// mu guards provider, online and local. The local database is read while
	// holding the read lock, and SetLocal swaps it under the write lock, so a
	// database is never closed while a lookup is still reading from it.
	mu       sync.RWMutex
	provider string
	online   *onlineGeo
}

// geoEndpoints overrides provider base URLs. Empty values keep the defaults;
// only tests set them. AllowInsecure permits plaintext HTTP endpoints; the
// settings UI sets it only after the operator explicitly confirms ip-api.com.
type geoEndpoints struct {
	IPInfo        string
	IPAPI         string
	AllowInsecure bool
}

// NewGeoResolver builds the combined resolver. local may be nil (no local
// database) and provider may be empty, which means local-only.
func NewGeoResolver(local *Geo, provider, token string, log *slog.Logger) *GeoResolver {
	return newGeoResolver(local, provider, token, geoEndpoints{}, log)
}

func newGeoResolver(local *Geo, provider, token string, endpoints geoEndpoints, log *slog.Logger) *GeoResolver {
	if log == nil {
		log = slog.Default()
	}
	r := &GeoResolver{
		log:            log,
		ipinfoEndpoint: endpoints.IPInfo,
		ipapiEndpoint:  endpoints.IPAPI,
	}
	if local != nil {
		r.local = local
	}
	r.Configure(provider, token, endpoints.AllowInsecure)
	return r
}

// Configure switches the online provider at runtime. An unknown provider, or
// ipinfo without a token, falls back to local-only so collecting keeps working
// with a broken configuration stored in the database.
func (r *GeoResolver) Configure(provider, token string, allowInsecure bool) {
	if r == nil {
		return
	}
	normalized := NormalizeGeoProvider(provider)
	if normalized == "" {
		if strings.TrimSpace(provider) != "" && r.log != nil {
			r.log.Warn("unknown geoip provider; using the local database", "provider", provider)
		}
		normalized = GeoProviderLocal
	}
	token = strings.TrimSpace(token)
	if normalized == GeoProviderIPInfo && token == "" {
		if r.log != nil {
			r.log.Warn("geoip provider requires a token; using the local database", "provider", normalized)
		}
		normalized = GeoProviderLocal
	}

	var online *onlineGeo
	if normalized != GeoProviderLocal {
		online = newOnlineGeo(normalized, token, r.ipinfoEndpoint, r.ipapiEndpoint, allowInsecure)
	}

	r.mu.Lock()
	r.provider = normalized
	r.online = online
	r.mu.Unlock()
}

// Status reports the local database source and the active online provider.
func (r *GeoResolver) Status() GeoStatus {
	if r == nil {
		return GeoStatus{LocalSource: GeoSourceNone, Provider: GeoProviderLocal}
	}
	r.mu.RLock()
	provider := r.provider
	r.mu.RUnlock()
	if provider == "" {
		provider = GeoProviderLocal
	}
	local := r.LocalStatus()
	return GeoStatus{
		Provider:           provider,
		LocalSource:        local.Source,
		LocalCityAvailable: local.CityAvailable,
	}
}

// LocalStatus describes the local database currently mounted in the resolver.
// Details (path, database type, build time) are reported when the locator can
// provide them.
func (r *GeoResolver) LocalStatus() GeoLocalStatus {
	if r == nil {
		return GeoLocalStatus{Source: GeoSourceNone}
	}
	// The read lock is held for the whole call: HasCity decodes a record from
	// the reader, which must not be closed underneath it by SetLocal.
	r.mu.RLock()
	defer r.mu.RUnlock()

	status := GeoLocalStatus{Source: GeoSourceNone}
	if r.local == nil {
		return status
	}
	status.Source = r.local.Source()
	status.CityAvailable = r.local.HasCity()
	if detail, ok := r.local.(geoDetailer); ok {
		status.Path = detail.Path()
		status.DatabaseType = detail.DatabaseType()
		status.BuildTime = detail.BuildTime()
	}
	return status
}

// SetLocal replaces the local database at runtime, e.g. after the settings page
// downloaded a city database. The previous locator is closed (when it is a
// closer) while the write lock is held, so no lookup can still be reading the
// old reader. A typed-nil *Geo is a valid "no database" locator; a plain nil
// leaves the resolver without local data.
func (r *GeoResolver) SetLocal(local geoLocator) {
	if r == nil {
		return
	}
	r.mu.Lock()
	old := r.local
	r.local = local
	if old != nil {
		if closer, ok := old.(io.Closer); ok {
			if err := closer.Close(); err != nil && r.log != nil {
				r.log.Warn("close replaced geoip database", "err", err)
			}
		}
	}
	r.mu.Unlock()
}

// Lookup resolves country, region and city. It never fails: tracking continues
// with whatever the local database or the provider returned.
func (r *GeoResolver) Lookup(ip string) (country, region, city string) {
	if r == nil {
		return "", "", ""
	}
	r.mu.RLock()
	if local := r.local; local != nil {
		country, region, city = local.Lookup(ip)
	}
	online := r.online
	r.mu.RUnlock()
	if online == nil {
		return country, region, city
	}
	// The local city database already answered the question; spending an
	// online request would only add latency and quota use.
	if region != "" && city != "" {
		return country, region, city
	}

	result, ok := online.lookup(ip)
	if !ok {
		return country, region, city
	}
	if country == "" {
		country = result.Country
	}
	if region == "" {
		region = result.Region
	}
	if city == "" {
		city = result.City
	}
	return country, region, city
}

// Fresh runs a lookup for the settings "test" action. Unlike Lookup it bypasses
// the online cache so the operator really exercises the saved credentials, and
// it reports failures instead of silently falling back.
func (r *GeoResolver) Fresh(ctx context.Context, ip string) (GeoResult, error) {
	if r == nil {
		return GeoResult{}, ErrGeoInvalidIP
	}
	addr, ok := publicAddr(ip)
	if !ok {
		return GeoResult{}, ErrGeoInvalidIP
	}

	var country, region, city string
	r.mu.RLock()
	if local := r.local; local != nil {
		country, region, city = local.Lookup(addr.String())
	}
	provider := r.provider
	online := r.online
	r.mu.RUnlock()
	if provider == "" || provider == GeoProviderLocal || online == nil || (region != "" && city != "") {
		return GeoResult{Country: country, Region: region, City: city, Source: GeoProviderLocal}, nil
	}

	result, err := online.fresh(ctx, addr.String())
	if err != nil {
		return GeoResult{}, err
	}
	if country == "" {
		country = result.Country
	}
	if region == "" {
		region = result.Region
	}
	if city == "" {
		city = result.City
	}
	return GeoResult{Country: country, Region: region, City: city, Source: provider}, nil
}

// onlineGeo performs the provider requests and caches their results.
type onlineGeo struct {
	provider       string
	token          string
	allowInsecure  bool
	client         *http.Client
	ipinfoEndpoint string
	ipapiEndpoint  string
	now            func() time.Time

	mu    sync.Mutex
	cache map[string]geoCacheEntry
	// flights coalesces concurrent cache misses for the same IP so only one
	// upstream request is sent and the waiters share its result.
	flights singleflight.Group
}

type geoCacheEntry struct {
	result  geoResult
	ok      bool
	expires time.Time
}

type geoResult struct {
	Country string
	Region  string
	City    string
}

func (r geoResult) empty() bool {
	return r.Country == "" && r.Region == "" && r.City == ""
}

func newOnlineGeo(provider, token, ipinfoEndpoint, ipapiEndpoint string, allowInsecure bool) *onlineGeo {
	if ipinfoEndpoint == "" {
		ipinfoEndpoint = defaultIPInfoEndpoint
	}
	if ipapiEndpoint == "" {
		ipapiEndpoint = defaultIPAPIEndpoint
	}
	return &onlineGeo{
		provider:       provider,
		token:          token,
		allowInsecure:  allowInsecure,
		client:         &http.Client{Timeout: geoRequestTimeout},
		ipinfoEndpoint: ipinfoEndpoint,
		ipapiEndpoint:  ipapiEndpoint,
		now:            time.Now,
		cache:          make(map[string]geoCacheEntry, 64),
	}
}

// rawEndpoint is the base URL configured for the active provider.
func (o *onlineGeo) rawEndpoint() string {
	switch o.provider {
	case GeoProviderIPInfo:
		return o.ipinfoEndpoint
	case GeoProviderIPAPI:
		return o.ipapiEndpoint
	default:
		return ""
	}
}

// plaintextBlocked reports whether the active endpoint is HTTP and the
// operator has not explicitly acknowledged plaintext lookups. Blocked lookups
// fall back to the local database and never contact the provider.
func (o *onlineGeo) plaintextBlocked() bool {
	if o.allowInsecure {
		return false
	}
	u, err := url.Parse(o.rawEndpoint())
	return err == nil && strings.EqualFold(u.Scheme, "http")
}

// lookup returns the cached result when possible. Positive and negative
// results are cached with different TTLs; an invalid or non-public address is
// never sent to a provider.
func (o *onlineGeo) lookup(ip string) (geoResult, bool) {
	if o == nil {
		return geoResult{}, false
	}
	addr, ok := publicAddr(ip)
	if !ok {
		return geoResult{}, false
	}
	key := addr.String()
	now := o.now()

	o.mu.Lock()
	entry, cached := o.cache[key]
	o.mu.Unlock()
	if cached && now.Before(entry.expires) {
		return entry.result, entry.ok
	}
	if o.plaintextBlocked() {
		return geoResult{}, false
	}

	// A miss joins an in-flight lookup for the same IP (if any). Waiters are
	// bounded by the provider's request timeout, and the result -- positive or
	// negative -- is written to the cache by the single flight that did the
	// fetch, so the next lookup is a cache hit.
	v, _, _ := o.flights.Do(key, func() (any, error) {
		// Re-check inside the flight: another goroutine's flight may have
		// filled the cache after this caller's first check.
		o.mu.Lock()
		entry, cached := o.cache[key]
		o.mu.Unlock()
		if cached && o.now().Before(entry.expires) {
			return geoLookupResult{result: entry.result, ok: entry.ok}, nil
		}

		result, err := o.fetch(context.Background(), key)
		if err != nil {
			o.store(key, geoResult{}, false)
			return geoLookupResult{result: geoResult{}, ok: false}, nil
		}
		if result.empty() {
			o.store(key, geoResult{}, false)
			return geoLookupResult{result: geoResult{}, ok: false}, nil
		}
		o.store(key, result, true)
		return geoLookupResult{result: result, ok: true}, nil
	})
	res := v.(geoLookupResult)
	return res.result, res.ok
}

type geoLookupResult struct {
	result geoResult
	ok     bool
}

// fresh bypasses the cache and reports errors, for the settings test action.
func (o *onlineGeo) fresh(ctx context.Context, ip string) (geoResult, error) {
	if o == nil {
		return geoResult{}, errors.New("collect: geoip provider is not configured")
	}
	if o.plaintextBlocked() {
		return geoResult{}, fmt.Errorf("geoip %s: plaintext HTTP is disabled until allowInsecure is confirmed", o.provider)
	}
	addr, ok := publicAddr(ip)
	if !ok {
		return geoResult{}, ErrGeoInvalidIP
	}
	result, err := o.fetch(ctx, addr.String())
	if err != nil {
		return geoResult{}, err
	}
	if result.empty() {
		return geoResult{}, ErrGeoEmptyResult
	}
	o.store(addr.String(), result, true)
	return result, nil
}

func (o *onlineGeo) fetch(ctx context.Context, ip string) (geoResult, error) {
	if o.plaintextBlocked() {
		return geoResult{}, fmt.Errorf("geoip %s: plaintext HTTP is disabled until allowInsecure is confirmed", o.provider)
	}
	recordGeoOnlineRequest(o.provider)
	var (
		result geoResult
		err    error
	)
	switch o.provider {
	case GeoProviderIPInfo:
		result, err = o.fetchIPInfo(ctx, ip)
	case GeoProviderIPAPI:
		result, err = o.fetchIPAPI(ctx, ip)
	default:
		err = fmt.Errorf("collect: unsupported geoip provider %q", o.provider)
	}
	if err != nil {
		recordGeoOnlineError(o.provider)
	}
	return result, err
}

type ipinfoResponse struct {
	Geo struct {
		City        string `json:"city"`
		Region      string `json:"region"`
		Country     string `json:"country"`
		CountryCode string `json:"country_code"`
	} `json:"geo"`
	// Legacy top-level shape, still accepted for compatibility.
	City        string `json:"city"`
	Region      string `json:"region"`
	Country     string `json:"country"`
	CountryCode string `json:"country_code"`
}

// fetchIPInfo calls GET /lookup/{ip} with a bearer token. The token travels in
// the Authorization header only, so it cannot end up in a URL or log line.
func (o *onlineGeo) fetchIPInfo(ctx context.Context, ip string) (geoResult, error) {
	var body ipinfoResponse
	if err := o.getJSON(ctx, joinGeoEndpoint(o.ipinfoEndpoint, ip), map[string]string{
		"Authorization": "Bearer " + o.token,
	}, &body); err != nil {
		return geoResult{}, err
	}
	return geoResult{
		Country: firstNonEmpty(body.Geo.CountryCode, body.CountryCode, body.Geo.Country, body.Country),
		Region:  firstNonEmpty(body.Geo.Region, body.Region),
		City:    firstNonEmpty(body.Geo.City, body.City),
	}, nil
}

type ipapiResponse struct {
	Status      string `json:"status"`
	Message     string `json:"message"`
	Country     string `json:"country"`
	CountryCode string `json:"countryCode"`
	RegionName  string `json:"regionName"`
	City        string `json:"city"`
}

// fetchIPAPI calls ip-api.com. The query asks for a compact Chinese-language
// response; only status=="success" counts as a hit.
func (o *onlineGeo) fetchIPAPI(ctx context.Context, ip string) (geoResult, error) {
	endpoint := joinGeoEndpoint(o.ipapiEndpoint, ip) +
		"?lang=zh-CN&fields=status,message,country,countryCode,regionName,city"
	var body ipapiResponse
	if err := o.getJSON(ctx, endpoint, nil, &body); err != nil {
		return geoResult{}, err
	}
	if body.Status != "success" {
		message := strings.TrimSpace(body.Message)
		if message == "" {
			message = "lookup failed"
		}
		return geoResult{}, fmt.Errorf("geoip %s: %s", GeoProviderIPAPI, message)
	}
	return geoResult{
		Country: firstNonEmpty(body.CountryCode, body.Country),
		Region:  body.RegionName,
		City:    body.City,
	}, nil
}

func (o *onlineGeo) getJSON(ctx context.Context, endpoint string, headers map[string]string, dst any) error {
	if u, err := url.Parse(endpoint); err == nil && strings.EqualFold(u.Scheme, "http") && !o.allowInsecure {
		return fmt.Errorf("geoip %s: plaintext HTTP is disabled until allowInsecure is confirmed", o.provider)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("geoip %s: build request: %w", o.provider, err)
	}
	req.Header.Set("Accept", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	resp, err := o.client.Do(req)
	if err != nil {
		return fmt.Errorf("geoip %s: request failed: %w", o.provider, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("geoip %s: HTTP %d", o.provider, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, geoResponseLimit))
	if err != nil {
		return fmt.Errorf("geoip %s: read response: %w", o.provider, err)
	}
	if len(body) == 0 {
		return fmt.Errorf("geoip %s: empty response", o.provider)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("geoip %s: decode response: %w", o.provider, err)
	}
	return nil
}

// store caches one result. The map is bounded: once it reaches the limit,
// expired entries are dropped first and a still-full map is reset wholesale so
// a spray of addresses cannot grow memory without bound.
func (o *onlineGeo) store(key string, result geoResult, ok bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.cache == nil {
		o.cache = make(map[string]geoCacheEntry, 64)
	}
	now := o.now()
	if len(o.cache) >= geoMaxCacheSize {
		for k, entry := range o.cache {
			if !now.Before(entry.expires) {
				delete(o.cache, k)
			}
		}
		if len(o.cache) >= geoMaxCacheSize {
			o.cache = make(map[string]geoCacheEntry, 64)
		}
	}

	ttl := geoNegativeTTL
	if ok {
		ttl = geoPositiveTTL
	}
	o.cache[key] = geoCacheEntry{result: result, ok: ok, expires: now.Add(ttl)}
}

// IsPublicIP reports whether ip is a valid, publicly routable unicast address.
// Loopback, private, link-local, unspecified, multicast and malformed values
// are rejected so the collector never sends them to an external service.
func IsPublicIP(ip string) bool {
	_, ok := publicAddr(ip)
	return ok
}

func publicAddr(raw string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return netip.Addr{}, false
	}
	addr = addr.Unmap()
	if !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsUnspecified() ||
		addr.IsMulticast() {
		return netip.Addr{}, false
	}
	return addr, true
}

func joinGeoEndpoint(base, ip string) string {
	return strings.TrimRight(base, "/") + "/" + url.PathEscape(ip)
}
