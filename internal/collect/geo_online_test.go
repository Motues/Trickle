package collect

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newJSONServer(t *testing.T, status int, body string, requests *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests != nil {
			requests.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOnlineGeoIPInfoNestedShape(t *testing.T) {
	var (
		gotPath   string
		gotAuth   string
		gotAccept string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotAccept = r.Header.Get("Accept")
		_, _ = w.Write([]byte(`{"geo":{"city":"Los Angeles","region":"California","country_code":"US"}}`))
	}))
	t.Cleanup(srv.Close)

	o := newOnlineGeo(GeoProviderIPInfo, "test-token", srv.URL+"/lookup/", "", true)
	result, ok := o.lookup("8.8.8.8")
	if !ok {
		t.Fatal("lookup did not resolve")
	}
	if result.Country != "US" || result.Region != "California" || result.City != "Los Angeles" {
		t.Fatalf("result = %+v", result)
	}
	if gotPath != "/lookup/8.8.8.8" {
		t.Errorf("path = %q", gotPath)
	}
	if gotAuth != "Bearer test-token" {
		t.Errorf("authorization header = %q", gotAuth)
	}
	if gotAccept != "application/json" {
		t.Errorf("accept header = %q", gotAccept)
	}
}

func TestOnlineGeoIPInfoLegacyShape(t *testing.T) {
	srv := newJSONServer(t, http.StatusOK,
		`{"city":"Paris","region":"Ile-de-France","country":"France","country_code":"FR"}`, nil)

	o := newOnlineGeo(GeoProviderIPInfo, "token", srv.URL+"/lookup/", "", true)
	result, ok := o.lookup("8.8.4.4")
	if !ok {
		t.Fatal("lookup did not resolve")
	}
	if result.Country != "FR" || result.Region != "Ile-de-France" || result.City != "Paris" {
		t.Fatalf("result = %+v", result)
	}
}

func TestOnlineGeoIPAPI(t *testing.T) {
	var gotQuery = make(map[string]string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery["path"] = r.URL.Path
		gotQuery["lang"] = r.URL.Query().Get("lang")
		gotQuery["fields"] = r.URL.Query().Get("fields")
		_, _ = w.Write([]byte(`{"status":"success","country":"美国","countryCode":"US","regionName":"加利福尼亚州","city":"洛杉矶"}`))
	}))
	t.Cleanup(srv.Close)

	o := newOnlineGeo(GeoProviderIPAPI, "", "", srv.URL+"/json/", true)
	result, ok := o.lookup("8.8.8.8")
	if !ok {
		t.Fatal("lookup did not resolve")
	}
	if result.Country != "US" || result.Region != "加利福尼亚州" || result.City != "洛杉矶" {
		t.Fatalf("result = %+v", result)
	}
	if gotQuery["path"] != "/json/8.8.8.8" {
		t.Errorf("path = %q", gotQuery["path"])
	}
	if gotQuery["lang"] != "zh-CN" {
		t.Errorf("lang = %q", gotQuery["lang"])
	}
	if !strings.Contains(gotQuery["fields"], "regionName") || !strings.Contains(gotQuery["fields"], "city") {
		t.Errorf("fields = %q", gotQuery["fields"])
	}
}

func TestOnlineGeoCachesResults(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK,
		`{"status":"success","country":"US","countryCode":"US","regionName":"California","city":"Los Angeles"}`,
		&requests)

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	o := newOnlineGeo(GeoProviderIPAPI, "", "", srv.URL+"/json/", true)
	o.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if _, ok := o.lookup("8.8.8.8"); !ok {
			t.Fatalf("lookup %d did not resolve", i)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1 (cache hit)", got)
	}

	// The positive cache lives for 24 hours.
	now = now.Add(23 * time.Hour)
	if _, ok := o.lookup("8.8.8.8"); !ok {
		t.Fatal("cached lookup did not resolve")
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d after 23h, want 1", got)
	}

	now = now.Add(2 * time.Hour)
	if _, ok := o.lookup("8.8.8.8"); !ok {
		t.Fatal("expired lookup did not resolve")
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests = %d after expiry, want 2", got)
	}
}

func TestOnlineGeoNegativeCache(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusInternalServerError, `{}`, &requests)

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	o := newOnlineGeo(GeoProviderIPInfo, "token", srv.URL+"/lookup/", "", true)
	o.now = func() time.Time { return now }

	for i := 0; i < 2; i++ {
		if _, ok := o.lookup("8.8.8.8"); ok {
			t.Fatal("failed lookup reported success")
		}
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1 (negative cache hit)", got)
	}

	now = now.Add(11 * time.Minute)
	if _, ok := o.lookup("8.8.8.8"); ok {
		t.Fatal("failed lookup reported success")
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests = %d after negative cache expiry, want 2", got)
	}
}

func TestOnlineGeoCoalescesConcurrentLookups(t *testing.T) {
	var requests atomic.Int32
	release := make(chan struct{})
	var started atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		started.Add(1)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","country":"US","countryCode":"US","regionName":"California","city":"Los Angeles"}`))
	}))
	t.Cleanup(srv.Close)

	o := newOnlineGeo(GeoProviderIPAPI, "", "", srv.URL+"/json/", true)
	const callers = 32
	results := make([]geoResult, callers)
	oks := make([]bool, callers)
	var wg sync.WaitGroup
	begin := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-begin
			results[i], oks[i] = o.lookup("8.8.8.8")
		}(i)
	}
	close(begin)
	// Let the single leader reach the upstream and the other callers join it.
	deadline := time.Now().Add(2 * time.Second)
	for started.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if started.Load() != 1 {
		t.Fatalf("upstream requests started = %d, want 1", started.Load())
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1 shared upstream request", got)
	}
	for i := range results {
		if !oks[i] || results[i].City != "Los Angeles" {
			t.Fatalf("caller %d result = (%+v, %v)", i, results[i], oks[i])
		}
	}
	// The shared result is cached for the next lookup.
	if _, ok := o.lookup("8.8.8.8"); !ok {
		t.Fatal("cached lookup did not resolve")
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests after cache hit = %d, want 1", got)
	}
}

func TestOnlineGeoCoalescesConcurrentFailures(t *testing.T) {
	var requests atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		<-release
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	o := newOnlineGeo(GeoProviderIPInfo, "token", srv.URL+"/lookup/", "", true)
	const callers = 16
	oks := make([]bool, callers)
	var wg sync.WaitGroup
	begin := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-begin
			_, oks[i] = o.lookup("1.1.1.1")
		}(i)
	}
	close(begin)
	deadline := time.Now().Add(2 * time.Second)
	for requests.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1 shared failed request", got)
	}
	for i, ok := range oks {
		if ok {
			t.Fatalf("caller %d reported a failed lookup as success", i)
		}
	}
	// Failure is negative-cached; a later lookup does not hit the provider.
	if _, ok := o.lookup("1.1.1.1"); ok {
		t.Fatal("negative-cached lookup reported success")
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests after negative cache hit = %d, want 1", got)
	}
}

func TestOnlineGeoSkipsNonPublicAddresses(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK, `{"status":"success"}`, &requests)

	o := newOnlineGeo(GeoProviderIPAPI, "", "", srv.URL+"/json/", true)
	for _, ip := range []string{
		"", "not-an-ip", "127.0.0.1", "::1", "10.1.2.3", "172.16.0.1", "192.168.1.1",
		"169.254.1.1", "fe80::1", "0.0.0.0", "ff02::1", "224.0.0.1",
	} {
		if _, ok := o.lookup(ip); ok {
			t.Errorf("lookup(%q) resolved a non-public address", ip)
		}
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("sent %d requests for non-public addresses", got)
	}
}

func TestOnlineGeoBlocksPlaintextWithoutConfirmation(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK,
		`{"status":"success","country":"US","countryCode":"US","regionName":"California","city":"Los Angeles"}`,
		&requests)

	blocked := newOnlineGeo(GeoProviderIPAPI, "", "", srv.URL+"/json/", false)
	if _, ok := blocked.lookup("8.8.8.8"); ok {
		t.Fatal("blocked plaintext lookup reported success")
	}
	if _, err := blocked.fresh(context.Background(), "8.8.8.8"); err == nil || !strings.Contains(err.Error(), "allowInsecure") {
		t.Fatalf("fresh error = %v, want allowInsecure explanation", err)
	}
	// The blocked path must not even send a request to the HTTP endpoint.
	if got := requests.Load(); got != 0 {
		t.Fatalf("blocked plaintext endpoint received %d requests", got)
	}

	allowed := newOnlineGeo(GeoProviderIPAPI, "", "", srv.URL+"/json/", true)
	if result, ok := allowed.lookup("8.8.8.8"); !ok || result.City != "Los Angeles" {
		t.Fatalf("confirmed lookup = (%+v, %v)", result, ok)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("confirmed endpoint requests = %d, want 1", got)
	}
}

func TestGeoResolverBlocksPlaintextWithoutConfirmation(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK,
		`{"status":"success","country":"US","countryCode":"US","regionName":"California","city":"Los Angeles"}`,
		&requests)

	r := newGeoResolver(nil, GeoProviderIPAPI, "", geoEndpoints{IPAPI: srv.URL + "/json/"}, nil)
	if country, region, city := r.Lookup("8.8.8.8"); country != "" || region != "" || city != "" {
		t.Fatalf("blocked lookup = (%q, %q, %q)", country, region, city)
	}
	_, err := r.Fresh(context.Background(), "8.8.8.8")
	if err == nil || !strings.Contains(err.Error(), "allowInsecure") {
		t.Fatalf("blocked Fresh error = %v, want allowInsecure explanation", err)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("blocked resolver sent %d requests", got)
	}

	r.Configure(GeoProviderIPAPI, "", true)
	if country, region, city := r.Lookup("8.8.8.8"); country != "US" || region != "California" || city != "Los Angeles" {
		t.Fatalf("confirmed lookup = (%q, %q, %q)", country, region, city)
	}
}

func TestIsPublicIP(t *testing.T) {
	if !IsPublicIP("8.8.8.8") {
		t.Error("8.8.8.8 is not considered public")
	}
	if !IsPublicIP("2606:4700:4700::1111") {
		t.Error("public IPv6 is not considered public")
	}
	for _, ip := range []string{"", "127.0.0.1", "::1", "10.0.0.1", "172.31.0.1", "192.168.0.1", "169.254.0.1", "fe80::1", "0.0.0.0", "example.com"} {
		if IsPublicIP(ip) {
			t.Errorf("IsPublicIP(%q) = true", ip)
		}
	}
}

func TestOnlineGeoHTTPFailures(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		status   int
		body     string
		want     string
	}{
		{name: "rate limited", provider: GeoProviderIPInfo, status: http.StatusTooManyRequests, body: `{}`, want: "HTTP 429"},
		{name: "server error", provider: GeoProviderIPInfo, status: http.StatusInternalServerError, body: `{}`, want: "HTTP 500"},
		{name: "not found", provider: GeoProviderIPInfo, status: http.StatusNotFound, body: `{}`, want: "HTTP 404"},
		{name: "malformed body", provider: GeoProviderIPInfo, status: http.StatusOK, body: `not-json`, want: "decode response"},
		{name: "ipapi failure status", provider: GeoProviderIPAPI, status: http.StatusOK, body: `{"status":"fail","message":"invalid query"}`, want: "invalid query"},
		{name: "empty result", provider: GeoProviderIPAPI, status: http.StatusOK, body: `{"status":"success"}`, want: "no location"},
	}

	const token = "super-secret-token"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newJSONServer(t, tt.status, tt.body, nil)
			o := newOnlineGeo(tt.provider, token, srv.URL+"/lookup/", srv.URL+"/json/", true)

			_, err := o.fresh(context.Background(), "8.8.8.8")
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
			if strings.Contains(err.Error(), token) {
				t.Errorf("error leaks the token: %q", err)
			}
		})
	}
}

// fakeGeo substitutes the local database so merge precedence and the
// skip-online rule can be tested without a city-level MaxMind file.
type fakeGeo struct {
	country string
	region  string
	city    string
	source  string
	hasCity bool
	calls   int
}

func (f *fakeGeo) Lookup(string) (string, string, string) {
	f.calls++
	return f.country, f.region, f.city
}

func (f *fakeGeo) Source() string { return f.source }
func (f *fakeGeo) HasCity() bool  { return f.hasCity }

func TestGeoResolverLocalCitySkipsOnline(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK,
		`{"status":"success","country":"United States","countryCode":"US","regionName":"California","city":"Los Angeles"}`,
		&requests)

	r := newGeoResolver(nil, GeoProviderIPAPI, "", geoEndpoints{IPAPI: srv.URL + "/json/", AllowInsecure: true}, nil)
	r.local = &fakeGeo{country: "CN", region: "北京市", city: "北京", source: "file", hasCity: true}

	country, region, city := r.Lookup("8.8.8.8")
	if country != "CN" || region != "北京市" || city != "北京" {
		t.Fatalf("lookup = (%q, %q, %q)", country, region, city)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("made %d online requests despite local city data", got)
	}

	fresh, err := r.Fresh(context.Background(), "8.8.8.8")
	if err != nil {
		t.Fatalf("Fresh: %v", err)
	}
	if fresh.Source != GeoProviderLocal || fresh.Region != "北京市" {
		t.Fatalf("Fresh = %+v", fresh)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("made %d online requests despite local city data", got)
	}
}

func TestGeoResolverLocalCountryWinsOnlineFill(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK,
		`{"status":"success","country":"美国","countryCode":"US","regionName":"加利福尼亚州","city":"洛杉矶"}`,
		&requests)

	r := newGeoResolver(nil, GeoProviderIPAPI, "", geoEndpoints{IPAPI: srv.URL + "/json/", AllowInsecure: true}, nil)
	r.local = &fakeGeo{country: "CN", source: "embedded"}

	country, region, city := r.Lookup("8.8.8.8")
	if country != "CN" {
		t.Errorf("country = %q, want local CN", country)
	}
	if region != "加利福尼亚州" || city != "洛杉矶" {
		t.Errorf("region/city = %q/%q, want online values", region, city)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}

	// A second lookup is served from the online cache.
	r.Lookup("8.8.8.8")
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests = %d after cache hit, want 1", got)
	}
}

func TestGeoResolverUsesOnlineCountryWhenLocalEmpty(t *testing.T) {
	srv := newJSONServer(t, http.StatusOK,
		`{"status":"success","country":"美国","countryCode":"US","regionName":"加利福尼亚州","city":"洛杉矶"}`, nil)

	r := newGeoResolver(nil, GeoProviderIPAPI, "", geoEndpoints{IPAPI: srv.URL + "/json/", AllowInsecure: true}, nil)
	country, region, city := r.Lookup("8.8.8.8")
	if country != "US" || region != "加利福尼亚州" || city != "洛杉矶" {
		t.Fatalf("lookup = (%q, %q, %q)", country, region, city)
	}
}

func TestGeoResolverLocalProviderMakesNoRequests(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK, `{}`, &requests)

	r := newGeoResolver(nil, GeoProviderLocal, "", geoEndpoints{IPAPI: srv.URL + "/json/", AllowInsecure: true}, nil)
	r.local = &fakeGeo{country: "DE", source: "embedded"}

	country, region, city := r.Lookup("8.8.8.8")
	if country != "DE" || region != "" || city != "" {
		t.Fatalf("lookup = (%q, %q, %q)", country, region, city)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("local provider made %d online requests", got)
	}
}

func TestGeoResolverConfigureAndStatus(t *testing.T) {
	r := newGeoResolver(nil, "", "", geoEndpoints{}, nil)
	if status := r.Status(); status.Provider != GeoProviderLocal || status.LocalSource != "none" {
		t.Fatalf("default status = %+v", status)
	}

	r.Configure(GeoProviderIPInfo, "token", false)
	if status := r.Status(); status.Provider != GeoProviderIPInfo {
		t.Fatalf("status after configure = %+v", status)
	}

	// ipinfo cannot work without a token and must not leave the resolver in a
	// broken online mode.
	r.Configure(GeoProviderIPInfo, "", false)
	if status := r.Status(); status.Provider != GeoProviderLocal {
		t.Fatalf("status without token = %+v", status)
	}

	r.Configure("bogus", "token", false)
	if status := r.Status(); status.Provider != GeoProviderLocal {
		t.Fatalf("status with bogus provider = %+v", status)
	}
}

func TestGeoResolverNilSafety(t *testing.T) {
	var r *GeoResolver
	if country, region, city := r.Lookup("8.8.8.8"); country != "" || region != "" || city != "" {
		t.Error("nil resolver returned data")
	}
	if status := r.Status(); status.LocalSource != "none" || status.Provider != GeoProviderLocal {
		t.Errorf("nil status = %+v", status)
	}
	r.Configure(GeoProviderIPAPI, "token", true)
	if _, err := r.Fresh(context.Background(), "8.8.8.8"); !errors.Is(err, ErrGeoInvalidIP) {
		t.Errorf("nil Fresh error = %v, want ErrGeoInvalidIP", err)
	}
}

func TestGeoResolverStatusEmbedded(t *testing.T) {
	geo, err := OpenEmbeddedGeo()
	if err != nil {
		t.Fatalf("OpenEmbeddedGeo: %v", err)
	}
	t.Cleanup(func() { _ = geo.Close() })

	r := NewGeoResolver(geo, GeoProviderLocal, "", nil)
	status := r.Status()
	if status.LocalSource != "embedded" || status.LocalCityAvailable {
		t.Fatalf("status = %+v", status)
	}
}

func TestGeoResolverFreshRejectsNonPublic(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK, `{}`, &requests)
	r := newGeoResolver(nil, GeoProviderIPAPI, "", geoEndpoints{IPAPI: srv.URL + "/json/", AllowInsecure: true}, nil)

	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "not-an-ip"} {
		if _, err := r.Fresh(context.Background(), ip); !errors.Is(err, ErrGeoInvalidIP) {
			t.Errorf("Fresh(%q) error = %v, want ErrGeoInvalidIP", ip, err)
		}
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("made %d requests for non-public addresses", got)
	}
}

func TestCollectorHandleUsesOnlineGeo(t *testing.T) {
	srv := newJSONServer(t, http.StatusOK,
		`{"status":"success","country":"美国","countryCode":"US","regionName":"加利福尼亚州","city":"洛杉矶"}`, nil)

	env := newTestEnv(t)
	env.col = New(env.st, env.ing, nil, Options{
		Secret:           []byte("test-secret"),
		SaltRotation:     "month",
		Now:              func() time.Time { return env.now },
		GeoProvider:      GeoProviderIPAPI,
		GeoIPAPIURL:      srv.URL + "/json/",
		GeoAllowInsecure: true,
	})

	res, err := env.col.Handle(context.Background(),
		env.pageview("https://example.com/online", ""), testClient())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}

	var country, region, city string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		err := env.st.Writer().QueryRowContext(context.Background(),
			`SELECT country, region, city FROM session WHERE id = ?`, res.SessionID).
			Scan(&country, &region, &city)
		if err == nil && country != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if country != "US" || region != "加利福尼亚州" || city != "洛杉矶" {
		t.Fatalf("session geo = (%q, %q, %q), want online values", country, region, city)
	}
}

func TestCollectorGeoStatusAndConfigure(t *testing.T) {
	env := newTestEnv(t)

	status := env.col.GeoStatus()
	if status.Provider != GeoProviderLocal || status.LocalSource != "none" {
		t.Fatalf("initial status = %+v", status)
	}

	env.col.ConfigureGeo(GeoProviderIPAPI, "", true)
	if status := env.col.GeoStatus(); status.Provider != GeoProviderIPAPI {
		t.Fatalf("status after ConfigureGeo = %+v", status)
	}

	// An invalid runtime configuration must fall back to local instead of
	// leaving the collector in a broken online mode.
	env.col.ConfigureGeo("bogus", "", false)
	if status := env.col.GeoStatus(); status.Provider != GeoProviderLocal {
		t.Fatalf("status after bogus provider = %+v", status)
	}

	var nilCollector *Collector
	nilCollector.ConfigureGeo(GeoProviderIPAPI, "token", true)
	if status := nilCollector.GeoStatus(); status.LocalSource != "none" || status.Provider != GeoProviderLocal {
		t.Fatalf("nil collector status = %+v", status)
	}
	if _, err := nilCollector.TestGeo(context.Background(), "8.8.8.8"); err != nil {
		t.Fatalf("nil collector TestGeo = %v", err)
	}
}
