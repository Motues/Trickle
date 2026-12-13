package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Motues/trickle/internal/collect"
)

func TestGeoIPSettingsDefaults(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}

	var resp geoIPSettingsResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Provider != collect.GeoProviderLocal {
		t.Errorf("provider = %q", resp.Provider)
	}
	if resp.TokenConfigured || resp.TokenHint != "" {
		t.Errorf("token state = %v/%q", resp.TokenConfigured, resp.TokenHint)
	}
	if resp.LocalSource != "none" || resp.LocalCityAvailable {
		t.Errorf("local source = %q city=%v", resp.LocalSource, resp.LocalCityAvailable)
	}
	if resp.UpdatedAt != 0 {
		t.Errorf("updatedAt = %d, want 0", resp.UpdatedAt)
	}
}

func TestGeoIPSettingsRequiresAuth(t *testing.T) {
	s := newTestServer(t)

	status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/settings/geoip", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("GET without login = %d, want 401", status)
	}

	status, _, _ = doJSON(t, http.MethodPut, s.ts.URL+"/api/settings/geoip",
		map[string]any{"provider": "local"}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("PUT without login = %d, want 401", status)
	}

	// CSRF is enforced before authentication.
	status, _, _ = doJSON(t, http.MethodPut, s.ts.URL+"/api/settings/geoip",
		map[string]any{"provider": "local"}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("PUT without client header = %d, want 403", status)
	}
}

func TestGeoIPSettingsSaveAndMask(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	const token = "abcd1234"
	status, _, body := doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip",
		map[string]any{"provider": "ipinfo", "token": token}, csrf())
	if status != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", status, body)
	}
	if strings.Contains(string(body), token) {
		t.Fatalf("response leaks the token: %s", body)
	}

	var resp geoIPSettingsResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Provider != collect.GeoProviderIPInfo {
		t.Errorf("provider = %q", resp.Provider)
	}
	if !resp.TokenConfigured {
		t.Error("tokenConfigured = false")
	}
	if resp.TokenHint != "••••1234" {
		t.Errorf("tokenHint = %q", resp.TokenHint)
	}
	if resp.UpdatedAt == 0 {
		t.Error("updatedAt was not recorded")
	}

	// The setting persists the real token, because the collector needs it.
	raw, err := s.st.GetSetting(context.Background(), collect.GeoSettingKey)
	if err != nil {
		t.Fatalf("GetSetting: %v", err)
	}
	if !strings.Contains(raw, token) {
		t.Errorf("stored setting does not contain the token: %s", raw)
	}

	// An empty token keeps the stored value.
	status, _, body = doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip",
		map[string]any{"provider": "ipinfo", "token": ""}, csrf())
	if status != http.StatusOK {
		t.Fatalf("PUT keep-token status = %d, body = %s", status, body)
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode keep-token: %v", err)
	}
	if !resp.TokenConfigured || resp.TokenHint != "••••1234" {
		t.Fatalf("token was not preserved: %+v", resp)
	}
	if strings.Contains(string(body), token) {
		t.Fatalf("response leaks the token: %s", body)
	}

	// GET returns the same masked view.
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET status = %d", status)
	}
	if strings.Contains(string(body), token) {
		t.Fatalf("GET leaks the token: %s", body)
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	if resp.Provider != collect.GeoProviderIPInfo || resp.TokenHint != "••••1234" {
		t.Fatalf("GET response = %+v", resp)
	}

	// clearToken drops the secret and falls back to local.
	status, _, body = doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip",
		map[string]any{"provider": "ipinfo", "clearToken": true}, csrf())
	if status != http.StatusOK {
		t.Fatalf("PUT clearToken status = %d, body = %s", status, body)
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode clearToken: %v", err)
	}
	if resp.Provider != collect.GeoProviderLocal || resp.TokenConfigured || resp.TokenHint != "" {
		t.Fatalf("clearToken response = %+v", resp)
	}

	raw, err = s.st.GetSetting(context.Background(), collect.GeoSettingKey)
	if err != nil {
		t.Fatalf("GetSetting after clear: %v", err)
	}
	if strings.Contains(raw, token) {
		t.Fatalf("token still stored after clearToken: %s", raw)
	}
}

func TestGeoIPSettingsValidation(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	tests := []struct {
		name string
		body map[string]any
	}{
		{name: "unknown provider", body: map[string]any{"provider": "maxmind"}},
		{name: "missing provider", body: map[string]any{"token": "x"}},
		{name: "ipinfo without token", body: map[string]any{"provider": "ipinfo"}},
		{name: "token too long", body: map[string]any{"provider": "ipinfo", "token": strings.Repeat("a", collect.MaxGeoTokenBytes+1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, _, body := doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip", tt.body, csrf())
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", status, body)
			}
		})
	}

	// The failed requests must not have changed the stored setting.
	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET status = %d", status)
	}
	var resp geoIPSettingsResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Provider != collect.GeoProviderLocal || resp.TokenConfigured {
		t.Fatalf("settings changed after invalid requests: %+v", resp)
	}
}

func TestGeoIPTestLocal(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/test",
		map[string]any{"ip": "8.8.8.8"}, csrf())
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}

	var resp testGeoIPResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.IP != "8.8.8.8" {
		t.Errorf("ip = %q", resp.IP)
	}
	if resp.Source != collect.GeoProviderLocal {
		t.Errorf("source = %q, want local", resp.Source)
	}
	if resp.LatencyMs < 0 {
		t.Errorf("latencyMs = %d", resp.LatencyMs)
	}

	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "::1", "not-an-ip", ""} {
		status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/test",
			map[string]any{"ip": ip}, csrf())
		if status != http.StatusBadRequest {
			t.Errorf("test %q = %d, want 400 (body %s)", ip, status, body)
		}
	}
}

func TestGeoIPTestOnline(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","country":"美国","countryCode":"US","regionName":"加利福尼亚州","city":"洛杉矶"}`))
	}))
	t.Cleanup(api.Close)

	s := newTestServerWithOptions(t, nil, nil, func(o *collect.Options) {
		o.GeoIPInfoURL = api.URL + "/lookup/"
		o.GeoIPAPIURL = api.URL + "/json/"
	})
	client := s.login(t)

	// Save ipapi first; no token is needed.
	status, _, body := doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip",
		map[string]any{"provider": "ipapi"}, csrf())
	if status != http.StatusOK {
		t.Fatalf("PUT ipapi status = %d, body = %s", status, body)
	}

	// A failing provider is reported as 502 with a readable message.
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/test",
		map[string]any{"ip": "8.8.8.8"}, csrf())
	if status != http.StatusBadGateway {
		t.Fatalf("failing test status = %d, want 502 (body %s)", status, body)
	}
	if !strings.Contains(string(body), "geoip lookup failed") {
		t.Errorf("error message is not readable: %s", body)
	}

	// A successful lookup returns the Chinese region/city and its source.
	fail.Store(false)
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/test",
		map[string]any{"ip": "8.8.8.8"}, csrf())
	if status != http.StatusOK {
		t.Fatalf("successful test status = %d, body = %s", status, body)
	}
	var resp testGeoIPResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Source != collect.GeoProviderIPAPI {
		t.Errorf("source = %q", resp.Source)
	}
	if resp.Country != "US" || resp.Region != "加利福尼亚州" || resp.City != "洛杉矶" {
		t.Errorf("result = %+v", resp)
	}

	// The token never appears in an error response.
	const token = "ipinfo-secret-token"
	status, _, body = doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip",
		map[string]any{"provider": "ipinfo", "token": token}, csrf())
	if status != http.StatusOK {
		t.Fatalf("PUT ipinfo status = %d, body = %s", status, body)
	}
	fail.Store(true)
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/test",
		map[string]any{"ip": "8.8.8.8"}, csrf())
	if status != http.StatusBadGateway {
		t.Fatalf("ipinfo failure status = %d, want 502 (body %s)", status, body)
	}
	if strings.Contains(string(body), token) {
		t.Fatalf("error response leaks the token: %s", body)
	}
}
