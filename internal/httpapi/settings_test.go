package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	if resp.AllowInsecure {
		t.Error("AllowInsecure default = true, want false")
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
		{name: "ipapi without confirmation", body: map[string]any{"provider": "ipapi"}},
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
		map[string]any{"provider": "ipapi", "allowInsecure": true}, csrf())
	if status != http.StatusOK {
		t.Fatalf("PUT ipapi status = %d, body = %s", status, body)
	}
	var saved geoIPSettingsResponse
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatalf("decode saved ipapi: %v", err)
	}
	if !saved.AllowInsecure {
		t.Fatal("ipapi response did not record allowInsecure confirmation")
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

// testGeoDatabase returns a real MaxMind database, so the managed database
// endpoints are exercised with valid bytes instead of mocks.
func testGeoDatabase(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "collect", "data", "dbip-country-lite.mmdb.gz"))
	if err != nil {
		t.Fatalf("read test database: %v", err)
	}
	return data
}

func decodeGeoLocal(t *testing.T, body []byte) collect.GeoLibraryStatus {
	t.Helper()
	var status collect.GeoLibraryStatus
	if err := json.Unmarshal(body, &status); err != nil {
		t.Fatalf("decode geoip local status: %v (%s)", err, body)
	}
	return status
}

func doMultipart(t *testing.T, client *http.Client, url, field, filename string, data []byte, headers map[string]string) (int, []byte) {
	t.Helper()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, url, &buf)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0.0.0 Safari/537.36")
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read upload response: %v", err)
	}
	return resp.StatusCode, body
}

// waitGeoTask polls the status endpoint until the running task finishes.
func waitGeoTask(t *testing.T, s *testServer, client *http.Client) collect.GeoLibraryStatus {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip/local", nil, nil)
		if status != http.StatusOK {
			t.Fatalf("status = %d, body = %s", status, body)
		}
		resp := decodeGeoLocal(t, body)
		switch resp.Download.State {
		case collect.GeoStateReady, collect.GeoStateFailed:
			return resp
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for the geoip task")
	return collect.GeoLibraryStatus{}
}

// TestGeoIPLocalResponseContract pins the JSON field names the dashboard reads.
// Decoding into the same struct on both sides would hide a renamed field, so
// this test inspects the raw object.
func TestGeoIPLocalResponseContract(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip/local", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := []string{
		"source", "managed", "path", "cityAvailable", "databaseType", "buildTime",
		"sizeBytes", "urlTemplate", "defaultUrlTemplate",
		"installedMonth", "latestMonth", "latestCheckedAt", "updateAvailable", "download",
	}
	for _, key := range want {
		if _, ok := raw[key]; !ok {
			t.Errorf("response is missing %q: %s", key, body)
		}
	}
	if len(raw) != len(want) {
		t.Errorf("response has unexpected fields: %s", body)
	}

	download, ok := raw["download"].(map[string]any)
	if !ok {
		t.Fatalf("download is not an object: %s", body)
	}
	wantDownload := []string{"state", "month", "downloadedBytes", "totalBytes", "startedAt", "finishedAt", "error"}
	for _, key := range wantDownload {
		if _, ok := download[key]; !ok {
			t.Errorf("download is missing %q: %s", key, body)
		}
	}
	if len(download) != len(wantDownload) {
		t.Errorf("download has unexpected fields: %s", body)
	}
}

func TestGeoIPLocalDefaults(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip/local", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}

	resp := decodeGeoLocal(t, body)
	if resp.Source != collect.GeoSourceNone {
		t.Errorf("source = %q", resp.Source)
	}
	if resp.Managed || resp.Path != "" || resp.SizeBytes != 0 {
		t.Errorf("managed state = %+v", resp)
	}
	if resp.URLTemplate != collect.DefaultGeoURLTemplate {
		t.Errorf("urlTemplate = %q", resp.URLTemplate)
	}
	if resp.DefaultURLTemplate != collect.DefaultGeoURLTemplate {
		t.Errorf("defaultUrlTemplate = %q", resp.DefaultURLTemplate)
	}
	if resp.Download.State != collect.GeoStateIdle || resp.Download.Month != "" {
		t.Errorf("download = %+v", resp.Download)
	}
	if resp.Download.StartedAt != 0 || resp.Download.FinishedAt != 0 || resp.Download.Error != "" {
		t.Errorf("download timestamps = %+v", resp.Download)
	}
}

func TestGeoIPLocalSourceTemplate(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	for _, template := range []string{
		"ftp://example.com/dbip-{month}.mmdb.gz",
		"https://example.com/dbip.mmdb.gz",
		"/relative/{month}.mmdb.gz",
		"https://example.com/" + strings.Repeat("a", collect.MaxGeoURLTemplateBytes) + "/{month}",
	} {
		status, _, body := doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip/local/source",
			map[string]any{"urlTemplate": template}, csrf())
		if status != http.StatusBadRequest {
			t.Errorf("template %q = %d, want 400 (body %s)", template, status, body)
		}
	}

	custom := "https://mirror.example.com/dbip-city-lite-{month}.mmdb.gz"
	status, _, body := doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip/local/source",
		map[string]any{"urlTemplate": custom}, csrf())
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if resp := decodeGeoLocal(t, body); resp.URLTemplate != custom {
		t.Errorf("urlTemplate = %q, want %q", resp.URLTemplate, custom)
	}

	// The override survives a fresh read.
	_, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip/local", nil, nil)
	if resp := decodeGeoLocal(t, body); resp.URLTemplate != custom {
		t.Errorf("stored urlTemplate = %q", resp.URLTemplate)
	}

	// An empty value restores the default.
	status, _, body = doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip/local/source",
		map[string]any{"urlTemplate": ""}, csrf())
	if status != http.StatusOK {
		t.Fatalf("reset status = %d, body = %s", status, body)
	}
	if resp := decodeGeoLocal(t, body); resp.URLTemplate != collect.DefaultGeoURLTemplate {
		t.Errorf("urlTemplate after reset = %q", resp.URLTemplate)
	}
}

func TestGeoIPLocalDownloadRejectsInvalidMonth(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	for _, month := range []string{"2026-13", "2026/12", "december", "2026-12-01"} {
		status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/local/download",
			map[string]any{"month": month}, csrf())
		if status != http.StatusBadRequest {
			t.Errorf("month %q = %d, want 400 (body %s)", month, status, body)
		}
	}

	// Nothing was started.
	_, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip/local", nil, nil)
	if resp := decodeGeoLocal(t, body); resp.Download.State != collect.GeoStateIdle {
		t.Errorf("state = %q, want idle", resp.Download.State)
	}
}

func TestGeoIPLocalDownloadStartsAndRejectsDuplicate(t *testing.T) {
	payload := testGeoDatabase(t)
	release := make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(api.Close)

	s := newTestServer(t)
	client := s.login(t)

	status, _, body := doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip/local/source",
		map[string]any{"urlTemplate": api.URL + "/dbip-city-lite-{month}.mmdb.gz"}, csrf())
	if status != http.StatusOK {
		t.Fatalf("PUT source = %d, body = %s", status, body)
	}

	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/local/download",
		map[string]any{"month": "2026-12"}, csrf())
	if status != http.StatusAccepted {
		t.Fatalf("POST download = %d, want 202 (body %s)", status, body)
	}
	if resp := decodeGeoLocal(t, body); resp.Download.State != collect.GeoStateDownloading {
		t.Errorf("state = %q, want downloading", resp.Download.State)
	}

	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/local/download",
		nil, csrf())
	if status != http.StatusConflict {
		t.Fatalf("second POST download = %d, want 409 (body %s)", status, body)
	}

	close(release)
	resp := waitGeoTask(t, s, client)
	if resp.Download.State != collect.GeoStateReady {
		t.Fatalf("state = %q (%s)", resp.Download.State, resp.Download.Error)
	}
	if !resp.Managed || resp.Source != collect.GeoSourceManaged {
		t.Errorf("status after download = %+v", resp)
	}
	if resp.Path == "" || resp.SizeBytes == 0 {
		t.Errorf("installed database = %+v", resp)
	}
	if resp.Download.Month != "2026-12" {
		t.Errorf("month = %q", resp.Download.Month)
	}

	// Release the mapped database before the temporary directory is removed;
	// Windows refuses to delete a file that is still mapped.
	if status, _, body := doClientJSON(t, client, http.MethodPost,
		s.ts.URL+"/api/settings/geoip/local/remove", nil, csrf()); status != http.StatusOK {
		t.Fatalf("remove = %d, want 200 (body %s)", status, body)
	}
}

func TestGeoIPLocalUploadAndRemove(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	// An invalid database is rejected without touching the live one.
	status, body := doMultipart(t, client, s.ts.URL+"/api/settings/geoip/local/upload",
		"file", "geoip.mmdb", []byte("not a database"), csrf())
	if status != http.StatusBadRequest {
		t.Fatalf("invalid upload = %d, want 400 (body %s)", status, body)
	}

	// A missing file field is a client error too.
	status, body = doMultipart(t, client, s.ts.URL+"/api/settings/geoip/local/upload",
		"upload", "geoip.mmdb", testGeoDatabase(t), csrf())
	if status != http.StatusBadRequest {
		t.Fatalf("missing field = %d, want 400 (body %s)", status, body)
	}

	// A real database is installed and hot-swapped in.
	status, body = doMultipart(t, client, s.ts.URL+"/api/settings/geoip/local/upload",
		"file", "geoip.mmdb.gz", testGeoDatabase(t), csrf())
	if status != http.StatusOK {
		t.Fatalf("upload = %d, want 200 (body %s)", status, body)
	}
	resp := decodeGeoLocal(t, body)
	if !resp.Managed || resp.Source != collect.GeoSourceManaged {
		t.Fatalf("status after upload = %+v", resp)
	}
	if resp.Download.State != collect.GeoStateReady {
		t.Errorf("state = %q", resp.Download.State)
	}
	path := resp.Path
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("installed database missing: %v", err)
	}

	// Removing it falls back to no local database (the test configuration has
	// no embedded or configured file).
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/local/remove", nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("remove = %d, want 200 (body %s)", status, body)
	}
	resp = decodeGeoLocal(t, body)
	if resp.Managed || resp.Path != "" || resp.Source != collect.GeoSourceNone {
		t.Errorf("status after remove = %+v", resp)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("managed database still exists (err = %v)", err)
	}
	if resp.Download.State != collect.GeoStateIdle {
		t.Errorf("state after remove = %q", resp.Download.State)
	}
}

func TestGeoIPLocalUploadTooLarge(t *testing.T) {
	original := maxGeoUploadBody
	maxGeoUploadBody = 1024
	t.Cleanup(func() { maxGeoUploadBody = original })

	s := newTestServer(t)
	client := s.login(t)

	status, body := doMultipart(t, client, s.ts.URL+"/api/settings/geoip/local/upload",
		"file", "geoip.mmdb.gz", testGeoDatabase(t), csrf())
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload = %d, want 413 (body %s)", status, body)
	}
}

func TestGeoIPLocalRequiresAuth(t *testing.T) {
	s := newTestServer(t)

	status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/settings/geoip/local", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("GET without login = %d, want 401", status)
	}
	status, _, _ = doJSON(t, http.MethodPost, s.ts.URL+"/api/settings/geoip/local/download",
		map[string]any{}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("POST without login = %d, want 401", status)
	}
	status, _, _ = doJSON(t, http.MethodPost, s.ts.URL+"/api/settings/geoip/local/download",
		map[string]any{}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("POST without client header = %d, want 403", status)
	}
}

// TestGeoIPLocalLatestRelease covers the version check the settings page runs on
// load: one HEAD probe per month, cached afterwards, refreshed on demand.
func TestGeoIPLocalLatestRelease(t *testing.T) {
	payload := testGeoDatabase(t)
	published := time.Now().UTC().AddDate(0, -1, 0).Format("2006-01")

	var probes atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		if !strings.Contains(filepath.Base(r.URL.Path), published) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(api.Close)

	s := newTestServer(t)
	client := s.login(t)
	if status, _, body := doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip/local/source",
		map[string]any{"urlTemplate": api.URL + "/dbip-city-lite-{month}.mmdb.gz"}, csrf()); status != http.StatusOK {
		t.Fatalf("PUT source = %d, body = %s", status, body)
	}

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip/local/latest", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET latest = %d, body = %s", status, body)
	}
	resp := decodeGeoLocal(t, body)
	if resp.LatestMonth != published {
		t.Errorf("latestMonth = %q, want %q", resp.LatestMonth, published)
	}
	if resp.LatestCheckedAt == 0 {
		t.Error("latestCheckedAt was not recorded")
	}
	if resp.UpdateAvailable {
		t.Error("update offered although nothing is installed")
	}
	first := probes.Load()
	if first == 0 {
		t.Fatal("the check did not probe the host")
	}

	// A second load reuses the cached answer.
	doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip/local/latest", nil, nil)
	if got := probes.Load(); got != first {
		t.Errorf("cached check sent %d extra probes", got-first)
	}

	// refresh=1 is what the "check again" button sends.
	doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/settings/geoip/local/latest?refresh=1", nil, nil)
	if got := probes.Load(); got <= first {
		t.Error("refreshed check did not probe the host")
	}
}

// TestGeoIPLocalDownloadSkipsCurrentRelease pins the "already up to date"
// answer, including the machine-readable code, and the force override.
func TestGeoIPLocalDownloadSkipsCurrentRelease(t *testing.T) {
	payload := testGeoDatabase(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(api.Close)

	s := newTestServer(t)
	client := s.login(t)
	if status, _, body := doClientJSON(t, client, http.MethodPut, s.ts.URL+"/api/settings/geoip/local/source",
		map[string]any{"urlTemplate": api.URL + "/dbip-city-lite-{month}.mmdb.gz"}, csrf()); status != http.StatusOK {
		t.Fatalf("PUT source = %d, body = %s", status, body)
	}

	month := time.Now().UTC().Format("2006-01")
	if status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/local/download",
		map[string]any{"month": month}, csrf()); status != http.StatusAccepted {
		t.Fatalf("POST download = %d, body = %s", status, body)
	}
	if resp := waitGeoTask(t, s, client); resp.Download.State != collect.GeoStateReady {
		t.Fatalf("state = %q (%s)", resp.Download.State, resp.Download.Error)
	}

	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/local/download",
		map[string]any{}, csrf())
	if status != http.StatusConflict {
		t.Fatalf("POST download of the current release = %d, want 409 (body %s)", status, body)
	}
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if envelope.Error.Code != "geo_already_current" {
		t.Errorf("error code = %q, want geo_already_current", envelope.Error.Code)
	}

	// force re-downloads, for a repair or an explicit re-install.
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/settings/geoip/local/download",
		map[string]any{"force": true}, csrf())
	if status != http.StatusAccepted {
		t.Fatalf("forced POST download = %d, want 202 (body %s)", status, body)
	}
	if resp := waitGeoTask(t, s, client); resp.Download.State != collect.GeoStateReady {
		t.Fatalf("forced state = %q (%s)", resp.Download.State, resp.Download.Error)
	}

	// Release the mapped database before the temporary directory goes away:
	// Windows keeps an open map from being deleted.
	if status, _, body := doClientJSON(t, client, http.MethodPost,
		s.ts.URL+"/api/settings/geoip/local/remove", nil, csrf()); status != http.StatusOK {
		t.Fatalf("POST remove = %d, body = %s", status, body)
	}
}
