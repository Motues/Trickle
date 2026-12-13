package collect

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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

	o := newOnlineGeo(GeoProviderIPInfo, "test-token", srv.URL+"/lookup/", "")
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

	o := newOnlineGeo(GeoProviderIPInfo, "token", srv.URL+"/lookup/", "")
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

	o := newOnlineGeo(GeoProviderIPAPI, "", "", srv.URL+"/json/")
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
	o := newOnlineGeo(GeoProviderIPAPI, "", "", srv.URL+"/json/")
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
	o := newOnlineGeo(GeoProviderIPInfo, "token", srv.URL+"/lookup/", "")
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

func TestOnlineGeoSkipsNonPublicAddresses(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK, `{"status":"success"}`, &requests)

	o := newOnlineGeo(GeoProviderIPAPI, "", "", srv.URL+"/json/")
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
			o := newOnlineGeo(tt.provider, token, srv.URL+"/lookup/", srv.URL+"/json/")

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

	r := newGeoResolver(nil, GeoProviderIPAPI, "", geoEndpoints{IPAPI: srv.URL + "/json/"}, nil)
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

	r := newGeoResolver(nil, GeoProviderIPAPI, "", geoEndpoints{IPAPI: srv.URL + "/json/"}, nil)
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

	r := newGeoResolver(nil, GeoProviderIPAPI, "", geoEndpoints{IPAPI: srv.URL + "/json/"}, nil)
	country, region, city := r.Lookup("8.8.8.8")
	if country != "US" || region != "加利福尼亚州" || city != "洛杉矶" {
		t.Fatalf("lookup = (%q, %q, %q)", country, region, city)
	}
}

func TestGeoResolverLocalProviderMakesNoRequests(t *testing.T) {
	var requests atomic.Int32
	srv := newJSONServer(t, http.StatusOK, `{}`, &requests)

	r := newGeoResolver(nil, GeoProviderLocal, "", geoEndpoints{IPAPI: srv.URL + "/json/"}, nil)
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

	r.Configure(GeoProviderIPInfo, "token")
	if status := r.Status(); status.Provider != GeoProviderIPInfo {
		t.Fatalf("status after configure = %+v", status)
	}

	// ipinfo cannot work without a token and must not leave the resolver in a
	// broken online mode.
	r.Configure(GeoProviderIPInfo, "")
	if status := r.Status(); status.Provider != GeoProviderLocal {
		t.Fatalf("status without token = %+v", status)
	}

	r.Configure("bogus", "token")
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
	r.Configure(GeoProviderIPAPI, "token")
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
	r := newGeoResolver(nil, GeoProviderIPAPI, "", geoEndpoints{IPAPI: srv.URL + "/json/"}, nil)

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
		Secret:       []byte("test-secret"),
		SaltRotation: "month",
		Now:          func() time.Time { return env.now },
		GeoProvider:  GeoProviderIPAPI,
		GeoIPAPIURL:  srv.URL + "/json/",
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

	env.col.ConfigureGeo(GeoProviderIPAPI, "")
	if status := env.col.GeoStatus(); status.Provider != GeoProviderIPAPI {
		t.Fatalf("status after ConfigureGeo = %+v", status)
	}

	// An invalid runtime configuration must fall back to local instead of
	// leaving the collector in a broken online mode.
	env.col.ConfigureGeo("bogus", "")
	if status := env.col.GeoStatus(); status.Provider != GeoProviderLocal {
		t.Fatalf("status after bogus provider = %+v", status)
	}

	var nilCollector *Collector
	nilCollector.ConfigureGeo(GeoProviderIPAPI, "token")
	if status := nilCollector.GeoStatus(); status.LocalSource != "none" || status.Provider != GeoProviderLocal {
		t.Fatalf("nil collector status = %+v", status)
	}
	if _, err := nilCollector.TestGeo(context.Background(), "8.8.8.8"); err != nil {
		t.Fatalf("nil collector TestGeo = %v", err)
	}
}
