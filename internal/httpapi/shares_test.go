package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/store"
)

const testSharePassword = "share-password-1"

func (s *testServer) createShare(t *testing.T, client *http.Client, body map[string]any) shareCreatedResponse {
	t.Helper()
	return s.createShareFor(t, client, s.site.ID, body)
}

func (s *testServer) createShareFor(t *testing.T, client *http.Client, websiteID string, body map[string]any) shareCreatedResponse {
	t.Helper()
	url := s.ts.URL + "/api/websites/" + websiteID + "/shares"
	status, _, raw := doClientJSON(t, client, http.MethodPost, url, body, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create share = %d, body = %s", status, raw)
	}
	var created shareCreatedResponse
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatalf("decode create share: %v (%s)", err, raw)
	}
	return created
}

func shareRange(base time.Time, extra string) string {
	query := fmt.Sprintf("startAt=%d&endAt=%d",
		base.Add(-3*time.Hour).UnixMilli(), base.UnixMilli())
	if extra != "" {
		query += "&" + extra
	}
	return query
}

func getPublicShare(t *testing.T, s *testServer, token, suffix, query string, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	url := s.ts.URL + "/api/public/share/" + token + suffix
	if query != "" {
		url += "?" + query
	}
	return doJSON(t, http.MethodGet, url, nil, headers)
}

func TestShareManagementRequiresAuthAndCSRF(t *testing.T) {
	s := newTestServer(t)
	websitePath := s.ts.URL + "/api/websites/" + s.site.ID + "/shares"

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		status, _, _ := doJSON(t, method, websitePath, map[string]any{"name": "x"}, csrf())
		if status != http.StatusUnauthorized {
			t.Errorf("unauthenticated %s %s = %d, want 401", method, websitePath, status)
		}
	}
	status, _, _ := doJSON(t, http.MethodPost, websitePath+"/missing/rotate", nil, csrf())
	if status != http.StatusUnauthorized {
		t.Errorf("unauthenticated rotate = %d, want 401", status)
	}
	status, _, _ = doJSON(t, http.MethodDelete, websitePath+"/missing", nil, csrf())
	if status != http.StatusUnauthorized {
		t.Errorf("unauthenticated revoke = %d, want 401", status)
	}

	client := s.login(t)
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		target := websitePath
		if method == http.MethodDelete {
			target = websitePath + "/missing"
		}
		status, _, _ := doClientJSON(t, client, method, target, map[string]any{"name": "x"}, nil)
		if status != http.StatusForbidden {
			t.Errorf("%s share without CSRF header = %d, want 403", method, status)
		}
	}
	status, _, _ = doClientJSON(t, client, http.MethodPost, websitePath+"/missing/rotate", nil, nil)
	if status != http.StatusForbidden {
		t.Errorf("rotate without CSRF header = %d, want 403", status)
	}

	// Unknown websites are 404 across every management endpoint.
	missingBase := s.ts.URL + "/api/websites/does-not-exist/shares"
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, missingBase, nil},
		{http.MethodPost, missingBase, map[string]any{"name": "x"}},
		{http.MethodPost, missingBase + "/id/rotate", nil},
		{http.MethodDelete, missingBase + "/id", nil},
	} {
		status, _, _ := doClientJSON(t, client, tc.method, tc.path, tc.body, csrf())
		if status != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", tc.method, tc.path, status)
		}
	}

	// Another website's path cannot rotate or revoke this site's share.
	other, err := s.st.CreateWebsite(context.Background(), "Other", "", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	created := s.createShare(t, client, map[string]any{"name": "mine"})
	otherSharePath := s.ts.URL + "/api/websites/" + other.ID + "/shares/" + created.ID
	status, _, _ = doClientJSON(t, client, http.MethodPost, otherSharePath+"/rotate", nil, csrf())
	if status != http.StatusNotFound {
		t.Errorf("cross-site rotate = %d, want 404", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodDelete, otherSharePath, nil, csrf())
	if status != http.StatusNotFound {
		t.Errorf("cross-site revoke = %d, want 404", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/"+other.ID+"/shares", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("other site list = %d", status)
	}
	var otherList struct {
		Data []shareLinkResponse `json:"data"`
	}
	status, _, raw := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/"+other.ID+"/shares", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("other site list second = %d", status)
	}
	if err := json.Unmarshal(raw, &otherList); err != nil {
		t.Fatalf("decode other list: %v", err)
	}
	if len(otherList.Data) != 0 {
		t.Errorf("other site sees %d shares, want 0", len(otherList.Data))
	}

	status, _, _ = doClientJSON(t, client, http.MethodPost, websitePath+"/missing/rotate", nil, csrf())
	if status != http.StatusNotFound {
		t.Errorf("rotate unknown share = %d, want 404", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodDelete, websitePath+"/missing", nil, csrf())
	if status != http.StatusNotFound {
		t.Errorf("revoke unknown share = %d, want 404", status)
	}
}

func TestShareCreateValidationAndSecretHandling(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	websitePath := s.ts.URL + "/api/websites/" + s.site.ID + "/shares"

	tooMany := make([]string, 11)
	for i := range tooMany {
		tooMany[i] = "path:eq:/x"
	}
	cases := []struct {
		name string
		body any
		want int
	}{
		{"missing name", map[string]any{"filters": []string{}}, http.StatusBadRequest},
		{"blank name", map[string]any{"name": "  "}, http.StatusBadRequest},
		{"long name", map[string]any{"name": strings.Repeat("a", 101)}, http.StatusBadRequest},
		{"invalid filter", map[string]any{"name": "x", "filters": []string{"bogus:eq:/"}}, http.StatusBadRequest},
		{"malformed filter", map[string]any{"name": "x", "filters": []string{"path"}}, http.StatusBadRequest},
		{"too many filters", map[string]any{"name": "x", "filters": tooMany}, http.StatusBadRequest},
		{"past expiry", map[string]any{"name": "x", "expiresAt": time.Now().Add(-time.Minute).UnixMilli()}, http.StatusBadRequest},
		{"short password", map[string]any{"name": "x", "password": "short"}, http.StatusBadRequest},
		{"invalid body", "not-an-object", http.StatusBadRequest},
	}
	for _, tc := range cases {
		status, _, raw := doClientJSON(t, client, http.MethodPost, websitePath, tc.body, csrf())
		if status != tc.want {
			t.Errorf("%s = %d, want %d (body %s)", tc.name, status, tc.want, raw)
		}
	}

	// Valid creation with canonicalized filters, expiry and password.
	expiresAt := time.Now().Add(time.Hour).UnixMilli()
	created := s.createShare(t, client, map[string]any{
		"name":      "  Filtered report  ",
		"filters":   []string{"country:in:CN, US", "path:eq:/about"},
		"expiresAt": expiresAt,
		"password":  testSharePassword,
	})
	if created.Name != "Filtered report" {
		t.Errorf("name = %q", created.Name)
	}
	if len(created.Filters) != 2 || created.Filters[0] != "country:in:CN,US" || created.Filters[1] != "path:eq:/about" {
		t.Errorf("filters = %#v", created.Filters)
	}
	if !created.HasPassword || created.ExpiresAt == nil || created.RevokedAt != nil || created.LastUsedAt != nil {
		t.Errorf("flags = %+v", created)
	}
	if created.ExpiresAt == nil {
		t.Fatalf("expiresAt is nil, want about %d", expiresAt)
	}
	if *created.ExpiresAt != expiresAt {
		t.Errorf("expiresAt = %d, want %d", *created.ExpiresAt, expiresAt)
	}
	if !strings.HasPrefix(created.Token, "trickle_sh_") {
		t.Errorf("token = %q, want trickle_sh_ prefix", created.Token)
	}
	if !strings.HasPrefix(created.Token, created.Prefix) || len(created.Prefix) >= len(created.Token) {
		t.Errorf("prefix = %q, token = %q", created.Prefix, created.Token)
	}
	if !strings.Contains(created.Link, "/#/share/"+created.Token) {
		t.Errorf("link = %q, want hash share URL with token", created.Link)
	}

	// The plaintext token and password must not appear in the response body.
	status, _, body := doClientJSON(t, client, http.MethodGet, websitePath, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list shares = %d, body = %s", status, body)
	}
	bodyText := string(body)
	for _, secret := range []string{created.Token, testSharePassword, "tokenHash", "passwordHash", "pbkdf2"} {
		if strings.Contains(bodyText, secret) {
			t.Errorf("list response leaks %q: %s", secret, bodyText)
		}
	}
	if strings.Contains(bodyText, "\"token\"") || strings.Contains(bodyText, "\"link\"") {
		t.Errorf("list response should not include one-time fields: %s", bodyText)
	}

	// The database stores only the token hash and a password hash.
	var tokenHash, passwordHash string
	if err := s.st.Writer().QueryRowContext(context.Background(),
		`SELECT token_hash, password_hash FROM share_link WHERE id = ?`, created.ID,
	).Scan(&tokenHash, &passwordHash); err != nil {
		t.Fatalf("read share row: %v", err)
	}
	if tokenHash == created.Token || tokenHash != hashShareToken(created.Token) {
		t.Errorf("stored token_hash = %q, want sha256 of token", tokenHash)
	}
	if passwordHash == "" || passwordHash == testSharePassword || strings.Contains(passwordHash, testSharePassword) {
		t.Errorf("stored password_hash is not hashed: %q", passwordHash)
	}

	// A share without filters stores an empty JSON array, not null.
	plain := s.createShare(t, client, map[string]any{"name": "plain"})
	if plain.Filters == nil || len(plain.Filters) != 0 {
		t.Errorf("plain filters = %#v, want empty array", plain.Filters)
	}
	if plain.HasPassword || plain.ExpiresAt != nil {
		t.Errorf("plain flags = %+v", plain)
	}
	if strings.Contains(string(mustJSON(t, plain)), "tokenHash") {
		t.Errorf("create response leaks internal fields")
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

func TestPublicShareMetaAndScopedAnalytics(t *testing.T) {
	s := newTestServer(t)
	base := time.Now()
	s.seedDashboard(t, base)
	client := s.login(t)
	created := s.createShare(t, client, map[string]any{
		"name":    "About only",
		"filters": []string{"path:eq:/about"},
	})
	token := created.Token

	// Meta is public, minimal and no-store.
	status, header, body := getPublicShare(t, s, token, "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("public meta = %d, body = %s", status, body)
	}
	if got := header.Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("meta Cache-Control = %q, want no-store", got)
	}
	var meta publicShareMeta
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta.WebsiteName != "Test" || meta.Timezone != "UTC" {
		t.Errorf("meta site = %+v", meta)
	}
	if len(meta.Filters) != 1 || meta.Filters[0] != "path:eq:/about" {
		t.Errorf("meta filters = %#v", meta.Filters)
	}
	if meta.HasPassword || meta.ExpiresAt != nil {
		t.Errorf("meta flags = %+v", meta)
	}
	for _, secret := range []string{token, "tokenHash", "passwordHash", "input", "dash-s1"} {
		if strings.Contains(string(body), secret) {
			t.Errorf("meta leaks %q: %s", secret, body)
		}
	}

	// Saved filters are enforced server-side: the share sees 1 pageview while
	// the admin query for the same range sees all 3.
	query := shareRange(base, "compare=prev")
	status, header, body = getPublicShare(t, s, token, "/stats", query, nil)
	if status != http.StatusOK {
		t.Fatalf("public stats = %d, body = %s", status, body)
	}
	if got := header.Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("stats Cache-Control = %q, want no-store", got)
	}
	var stats analytics.Stats
	if err := json.Unmarshal(body, &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if stats.Pageviews != 1 || stats.Visitors != 1 || stats.Visits != 1 {
		t.Errorf("filtered stats = %+v, want 1 pageview/visitor/visit", stats.Totals)
	}
	if stats.Comparison == nil {
		t.Error("compare=prev did not return a comparison")
	}
	if got := string(body); strings.Contains(got, "dash-s1") || strings.Contains(got, "sessionId") || strings.Contains(got, "props") {
		t.Errorf("stats leaks detail: %s", got)
	}

	// The admin endpoint for the same range still returns all 3 pageviews.
	status, _, adminBody := doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/stats?"+shareRange(base, ""), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("admin stats = %d, body = %s", status, adminBody)
	}
	var adminStats analytics.Stats
	if err := json.Unmarshal(adminBody, &adminStats); err != nil {
		t.Fatalf("decode admin stats: %v", err)
	}
	if adminStats.Pageviews != 3 {
		t.Errorf("admin stats pageviews = %d, want 3", adminStats.Pageviews)
	}

	// Caller-supplied filter parameters are rejected on every analytics route,
	// so the saved scope cannot be widened.
	shareBase := s.ts.URL + "/api/public/share/" + token
	for _, suffix := range []string{"/stats", "/pageviews", "/metrics?type=path&"} {
		url := shareBase + suffix + shareRange(base, "filter=path:eq:/")
		if strings.Contains(suffix, "?") {
			url = shareBase + suffix + shareRange(base, "filter=path:eq:/")
		} else {
			url = shareBase + suffix + "?" + shareRange(base, "filter=path:eq:/")
		}
		status, _, raw := doJSON(t, http.MethodGet, url, nil, nil)
		if status != http.StatusBadRequest {
			t.Errorf("GET %s with caller filter = %d, want 400 (body %s)", suffix, status, raw)
		}
	}

	// Pageviews apply the same filter and expose only aggregate points.
	status, _, body = getPublicShare(t, s, token, "/pageviews", shareRange(base, "unit=hour"), nil)
	if status != http.StatusOK {
		t.Fatalf("public pageviews = %d, body = %s", status, body)
	}
	var series analytics.SeriesResult
	if err := json.Unmarshal(body, &series); err != nil {
		t.Fatalf("decode pageviews: %v", err)
	}
	var totalPV int64
	for _, point := range series.Series {
		totalPV += point.Pageviews
	}
	if totalPV != 1 {
		t.Errorf("filtered pageviews total = %d, want 1", totalPV)
	}
	if got := string(body); strings.Contains(got, "dash-s1") || strings.Contains(got, "sessionId") || strings.Contains(got, "props") {
		t.Errorf("pageviews leaks detail: %s", got)
	}

	// Metrics apply the filter and expose only value/count/visitors.
	status, header, body = getPublicShare(t, s, token, "/metrics", shareRange(base, "type=path&limit=10"), nil)
	if status != http.StatusOK {
		t.Fatalf("public metrics = %d, body = %s", status, body)
	}
	if got := header.Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("metrics Cache-Control = %q, want no-store", got)
	}
	var metricResp struct {
		Type   string                  `json:"type"`
		Values []analytics.MetricValue `json:"values"`
	}
	if err := json.Unmarshal(body, &metricResp); err != nil {
		t.Fatalf("decode metrics: %v", err)
	}
	if metricResp.Type != "path" || len(metricResp.Values) != 1 {
		t.Fatalf("metrics = %+v", metricResp)
	}
	if metricResp.Values[0].Value != "/about" || metricResp.Values[0].Count != 1 || metricResp.Values[0].Visitors != 1 {
		t.Errorf("metric value = %+v", metricResp.Values[0])
	}
	if got := string(body); strings.Contains(got, "dash-s1") || strings.Contains(got, "sessionId") || strings.Contains(got, "props") || strings.Contains(got, "export") {
		t.Errorf("metrics leaks detail: %s", got)
	}

	// Strict query validation on public analytics endpoints.
	badQueries := []string{
		"startAt=abc",
		"startAt=200&endAt=100",
		"startAt=1&endAt=1893456000000&unit=hour",
		shareRange(base, "unit=year"),
		shareRange(base, "compare=bogus"),
		shareRange(base, "search="+strings.Repeat("x", 201)),
	}
	for _, q := range badQueries {
		status, _, raw := getPublicShare(t, s, token, "/stats", q, nil)
		if status != http.StatusBadRequest {
			t.Errorf("stats query %q = %d, want 400 (body %s)", q, status, raw)
		}
	}
	for _, q := range []string{
		shareRange(base, "type=sessions"),
		shareRange(base, "type=events"),
		shareRange(base, ""),
		shareRange(base, "type=path&limit=0"),
		shareRange(base, "type=path&limit=101"),
		shareRange(base, "type=path&offset=-1"),
	} {
		status, _, raw := getPublicShare(t, s, token, "/metrics", q, nil)
		if status != http.StatusBadRequest {
			t.Errorf("metrics query %q = %d, want 400 (body %s)", q, status, raw)
		}
	}

	// last_used_at is recorded on successful public access.
	link, err := s.st.GetShareLink(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("GetShareLink: %v", err)
	}
	if link.LastUsedAt == nil || *link.LastUsedAt <= 0 {
		t.Errorf("lastUsedAt = %v, want recorded", link.LastUsedAt)
	}
	status, _, listRaw := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/"+s.site.ID+"/shares", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list shares = %d", status)
	}
	var list shareListResponse
	if err := json.Unmarshal(listRaw, &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Data) != 1 || list.Data[0].LastUsedAt == nil || *list.Data[0].LastUsedAt <= 0 {
		t.Errorf("list lastUsedAt = %+v", list.Data)
	}
}

func TestPublicShareDoesNotExposeAdminOrWriteEndpoints(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	created := s.createShare(t, client, map[string]any{"name": "scope"})
	token := created.Token

	// No event, session, export or realtime endpoints under the public prefix.
	for _, path := range []string{
		"/events", "/sessions", "/sessions/abc", "/export", "/realtime", "/reset",
	} {
		status, _, raw := doJSON(t, http.MethodGet, s.ts.URL+"/api/public/share/"+token+path, nil, nil)
		if status != http.StatusNotFound {
			t.Errorf("GET public %s = %d, want 404 (body %s)", path, status, raw)
		}
	}
	for _, path := range []string{"/events", "/sessions", "/export"} {
		status, _, raw := doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+token+path, nil, csrf())
		if status != http.StatusNotFound {
			t.Errorf("POST public %s = %d, want 404 (body %s)", path, status, raw)
		}
	}
	// Only GET is registered on analytics share routes; writes never work.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/stats"},
		{http.MethodPost, "/pageviews"},
		{http.MethodPost, "/metrics?type=path"},
		{http.MethodDelete, ""},
		{http.MethodPut, "/stats"},
	} {
		status, _, raw := doJSON(t, tc.method, s.ts.URL+"/api/public/share/"+token+tc.path, nil, csrf())
		if status != http.StatusMethodNotAllowed {
			t.Errorf("%s public %q = %d, want 405 (body %s)", tc.method, tc.path, status, raw)
		}
	}

	// Management endpoints remain session protected even with a share token.
	status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites/"+s.site.ID+"/shares", nil, nil)
	if status != http.StatusUnauthorized {
		t.Errorf("management list without login = %d, want 401", status)
	}
	status, _, _ = doJSON(t, http.MethodGet, s.ts.URL+"/api/websites/"+s.site.ID+"/stats", nil, nil)
	if status != http.StatusUnauthorized {
		t.Errorf("admin stats without login = %d, want 401", status)
	}
}

func TestPublicShareCSRFExemptionIsUnlockOnly(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	created := s.createShare(t, client, map[string]any{"name": "csrf", "password": testSharePassword})
	token := created.Token

	// unlock is exempt: no X-Trickle-Client header and still reaches the
	// handler (wrong password is 401, not CSRF 403).
	status, _, raw := doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+token+"/unlock",
		map[string]string{"password": "wrong-password"}, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unlock without CSRF header = %d, want 401 (body %s)", status, raw)
	}
	if !strings.Contains(string(raw), `"invalid_password"`) {
		t.Errorf("unlock error = %s, want invalid_password code", raw)
	}
	// Every other public POST still needs the dashboard client header.
	for _, path := range []string{"/stats", "/unlockx", "/unlock/extra", ""} {
		status, _, raw := doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+token+path, nil, nil)
		if status != http.StatusForbidden {
			t.Errorf("POST public %q without CSRF = %d, want 403 (body %s)", path, status, raw)
		}
	}
	if !isShareUnlockPath("/api/public/share/" + token + "/unlock") {
		t.Error("isShareUnlockPath rejected a valid unlock path")
	}
	for _, path := range []string{
		"/api/public/share//unlock",
		"/api/public/share/" + token + "/unlock/",
		"/api/public/share/a/b/unlock",
		"/api/public/share/" + token + "/unlockx",
		"/api/websites/x/shares",
	} {
		if isShareUnlockPath(path) {
			t.Errorf("isShareUnlockPath(%q) = true, want false", path)
		}
	}
}

func TestPublicShareRotateRevokeAndExpiry(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	websitePath := s.ts.URL + "/api/websites/" + s.site.ID + "/shares"
	created := s.createShare(t, client, map[string]any{"name": "rotating"})

	status, _, _ := getPublicShare(t, s, created.Token, "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("meta before rotate = %d", status)
	}

	// Rotate: the old URL stops working immediately, the new one works.
	status, _, raw := doClientJSON(t, client, http.MethodPost, websitePath+"/"+created.ID+"/rotate", nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("rotate = %d, body = %s", status, raw)
	}
	var rotated shareCreatedResponse
	if err := json.Unmarshal(raw, &rotated); err != nil {
		t.Fatalf("decode rotate: %v", err)
	}
	if rotated.ID != created.ID || rotated.Token == created.Token || !strings.HasPrefix(rotated.Token, "trickle_sh_") {
		t.Errorf("rotated = %+v, old token = %q", rotated, created.Token)
	}
	if rotated.Token != "" && strings.Contains(string(raw), "tokenHash") {
		t.Errorf("rotate leaks internal fields: %s", raw)
	}
	status, _, body := getPublicShare(t, s, created.Token, "", "", nil)
	if status != http.StatusNotFound {
		t.Errorf("old token after rotate = %d, want 404 (body %s)", status, body)
	}
	status, _, _ = getPublicShare(t, s, rotated.Token, "", "", nil)
	if status != http.StatusOK {
		t.Errorf("new token after rotate = %d, want 200", status)
	}

	// Revoke: 204, public endpoints 410 immediately, rotation blocked, revoke
	// idempotent.
	status, _, raw = doClientJSON(t, client, http.MethodDelete, websitePath+"/"+created.ID, nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("revoke = %d, body = %s", status, raw)
	}
	for _, suffix := range []string{"", "/stats", "/pageviews", "/metrics?type=path"} {
		url := s.ts.URL + "/api/public/share/" + rotated.Token + suffix
		status, _, raw := doJSON(t, http.MethodGet, url, nil, nil)
		if status != http.StatusGone {
			t.Errorf("GET revoked %q = %d, want 410 (body %s)", suffix, status, raw)
		}
		if !strings.Contains(string(raw), `"share_revoked"`) {
			t.Errorf("revoked %q error = %s, want share_revoked", suffix, raw)
		}
	}
	status, _, raw = doClientJSON(t, client, http.MethodPost, websitePath+"/"+created.ID+"/rotate", nil, csrf())
	if status != http.StatusConflict {
		t.Errorf("rotate revoked = %d, want 409 (body %s)", status, raw)
	}
	status, _, _ = doClientJSON(t, client, http.MethodDelete, websitePath+"/"+created.ID, nil, csrf())
	if status != http.StatusNoContent {
		t.Errorf("second revoke = %d, want 204", status)
	}

	// Expired links are 410 immediately and cannot be rotated.
	token, tokenHash, tokenPrefix, err := generateShareToken()
	if err != nil {
		t.Fatalf("generateShareToken: %v", err)
	}
	past := time.Now().Add(-time.Minute).UnixMilli()
	expired, err := s.st.CreateShareLink(context.Background(), store.ShareLinkInput{
		WebsiteID:   s.site.ID,
		Name:        "expired",
		TokenHash:   tokenHash,
		TokenPrefix: tokenPrefix,
		ExpiresAt:   &past,
	})
	if err != nil {
		t.Fatalf("CreateShareLink expired: %v", err)
	}
	for _, suffix := range []string{"", "/stats"} {
		url := s.ts.URL + "/api/public/share/" + token + suffix
		status, _, raw := doJSON(t, http.MethodGet, url, nil, nil)
		if status != http.StatusGone {
			t.Errorf("GET expired %q = %d, want 410 (body %s)", suffix, status, raw)
		}
		if !strings.Contains(string(raw), `"share_expired"`) {
			t.Errorf("expired %q error = %s, want share_expired", suffix, raw)
		}
	}
	status, _, raw = doClientJSON(t, client, http.MethodPost, websitePath+"/"+expired.ID+"/rotate", nil, csrf())
	if status != http.StatusConflict {
		t.Errorf("rotate expired = %d, want 409 (body %s)", status, raw)
	}

	// Invalid or unknown tokens are 404.
	for _, bad := range []string{"not-a-token", "trickle_sh_" + strings.Repeat("A", 43)} {
		status, _, raw := getPublicShare(t, s, bad, "", "", nil)
		if status != http.StatusNotFound {
			t.Errorf("unknown token %q = %d, want 404 (body %s)", bad, status, raw)
		}
		if !strings.Contains(string(raw), `"share_not_found"`) {
			t.Errorf("unknown token error = %s, want share_not_found", raw)
		}
	}

	// A share of a soft-deleted website is unavailable.
	softToken, softHash, softPrefix, err := generateShareToken()
	if err != nil {
		t.Fatalf("generateShareToken soft: %v", err)
	}
	if _, err := s.st.CreateShareLink(context.Background(), store.ShareLinkInput{
		WebsiteID: s.site.ID, Name: "soft", TokenHash: softHash, TokenPrefix: softPrefix,
	}); err != nil {
		t.Fatalf("CreateShareLink soft: %v", err)
	}
	if err := s.st.SoftDeleteWebsite(context.Background(), s.site.ID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}
	status, _, raw = getPublicShare(t, s, softToken, "", "", nil)
	if status != http.StatusNotFound {
		t.Errorf("deleted website share = %d, want 404 (body %s)", status, raw)
	}
}

func TestPublicSharePasswordGrantAndRateLimit(t *testing.T) {
	s := newTestServer(t)
	base := time.Now()
	s.seedDashboard(t, base)
	client := s.login(t)
	created := s.createShare(t, client, map[string]any{
		"name":     "Protected",
		"filters":  []string{"path:eq:/about"},
		"password": testSharePassword,
	})
	token := created.Token
	query := shareRange(base, "")

	// Before unlocking, meta and every analytics endpoint only return the
	// password_required challenge.
	for _, suffix := range []string{"", "/stats", "/pageviews", "/metrics"} {
		url := s.ts.URL + "/api/public/share/" + token + suffix
		if suffix == "/stats" || suffix == "/pageviews" {
			url += "?" + query
		}
		if suffix == "/metrics" {
			url += "?type=path&" + query
		}
		status, _, raw := doJSON(t, http.MethodGet, url, nil, nil)
		if status != http.StatusUnauthorized {
			t.Errorf("GET protected %q without grant = %d, want 401 (body %s)", suffix, status, raw)
		}
		if !strings.Contains(string(raw), `"password_required"`) {
			t.Errorf("protected %q error = %s, want password_required", suffix, raw)
		}
		if strings.Contains(string(raw), "pageviews") || strings.Contains(string(raw), "/about") {
			t.Errorf("protected %q leaked stats before unlock: %s", suffix, raw)
		}
	}
	status, _, raw := getPublicShare(t, s, token, "", "", map[string]string{shareGrantHeader: "garbage"})
	if status != http.StatusUnauthorized {
		t.Errorf("meta with junk grant = %d, want 401 (body %s)", status, raw)
	}

	// Wrong password is 401 invalid_password; correct password returns a grant.
	status, _, raw = doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+token+"/unlock",
		map[string]string{"password": "wrong-password"}, nil)
	if status != http.StatusUnauthorized || !strings.Contains(string(raw), `"invalid_password"`) {
		t.Fatalf("wrong unlock = %d, body = %s", status, raw)
	}
	status, _, raw = doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+token+"/unlock",
		map[string]string{"password": ""}, nil)
	if status != http.StatusBadRequest {
		t.Errorf("empty password unlock = %d, want 400 (body %s)", status, raw)
	}
	status, _, raw = doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+token+"/unlock",
		map[string]string{"password": testSharePassword}, nil)
	if status != http.StatusOK {
		t.Fatalf("unlock = %d, body = %s", status, raw)
	}
	if strings.Contains(string(raw), testSharePassword) || strings.Contains(string(raw), "passwordHash") {
		t.Errorf("unlock response leaks password material: %s", raw)
	}
	var unlock unlockShareResponse
	if err := json.Unmarshal(raw, &unlock); err != nil {
		t.Fatalf("decode unlock: %v", err)
	}
	if unlock.Grant == "" {
		t.Fatal("unlock returned an empty grant")
	}
	expiresDelta := time.Until(time.UnixMilli(unlock.ExpiresAt))
	if expiresDelta < 55*time.Minute || expiresDelta > 65*time.Minute {
		t.Errorf("grant expires in %v, want about 1h", expiresDelta)
	}
	grantHeaders := map[string]string{shareGrantHeader: unlock.Grant}

	// With the grant, meta and filtered stats work; the saved filter still
	// restricts the result to the /about pageview.
	status, _, body := getPublicShare(t, s, token, "", "", grantHeaders)
	if status != http.StatusOK {
		t.Fatalf("meta with grant = %d, body = %s", status, body)
	}
	var meta publicShareMeta
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatalf("decode proto meta: %v", err)
	}
	if !meta.HasPassword || len(meta.Filters) != 1 || meta.Filters[0] != "path:eq:/about" {
		t.Errorf("protected meta = %+v", meta)
	}
	status, _, body = getPublicShare(t, s, token, "/stats", query, grantHeaders)
	if status != http.StatusOK {
		t.Fatalf("stats with grant = %d, body = %s", status, body)
	}
	var stats analytics.Stats
	if err := json.Unmarshal(body, &stats); err != nil {
		t.Fatalf("decode protected stats: %v", err)
	}
	if stats.Pageviews != 1 {
		t.Errorf("protected filtered stats pageviews = %d, want 1", stats.Pageviews)
	}
	status, _, _ = getPublicShare(t, s, token, "/pageviews", query, grantHeaders)
	if status != http.StatusOK {
		t.Errorf("pageviews with grant = %d, want 200", status)
	}
	status, _, _ = getPublicShare(t, s, token, "/metrics", "type=path&"+query, grantHeaders)
	if status != http.StatusOK {
		t.Errorf("metrics with grant = %d, want 200", status)
	}

	// A grant is bound to its share.
	second := s.createShare(t, client, map[string]any{"name": "Second", "password": "share-password-2"})
	status, _, raw = getPublicShare(t, s, second.Token, "", "", grantHeaders)
	if status != http.StatusUnauthorized {
		t.Errorf("grant from other share = %d, want 401 (body %s)", status, raw)
	}

	// Unprotected shares reject unlock.
	open := s.createShare(t, client, map[string]any{"name": "Open"})
	status, _, raw = doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+open.Token+"/unlock",
		map[string]string{"password": "anything"}, nil)
	if status != http.StatusBadRequest || !strings.Contains(string(raw), `"password_not_required"`) {
		t.Errorf("unlock unprotected = %d, body = %s", status, raw)
	}

	// An expired grant stops working.
	s.auth.SetClock(func() time.Time { return time.Now().Add(2 * time.Hour) })
	status, _, raw = getPublicShare(t, s, token, "/stats", query, grantHeaders)
	if status != http.StatusUnauthorized || !strings.Contains(string(raw), `"password_required"`) {
		t.Errorf("expired grant = %d, body = %s", status, raw)
	}
	s.auth.SetClock(time.Now)

	// Brute-force throttle: 5 wrong attempts from one IP lock that IP out; a
	// correct password then gets 429 with Retry-After, while another IP is
	// unaffected. The dashboard login limiter is independent.
	ip := "198.51.100.77"
	ipHeaders := map[string]string{"X-Forwarded-For": ip}
	for i := 0; i < 5; i++ {
		status, _, raw := doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+token+"/unlock",
			map[string]string{"password": fmt.Sprintf("wrong-%d", i)}, ipHeaders)
		if status != http.StatusUnauthorized {
			t.Fatalf("wrong attempt %d = %d, body = %s", i+1, status, raw)
		}
	}
	status, header, raw := doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+token+"/unlock",
		map[string]string{"password": testSharePassword}, ipHeaders)
	if status != http.StatusTooManyRequests {
		t.Fatalf("locked unlock = %d, want 429 (body %s)", status, raw)
	}
	if header.Get("Retry-After") == "" {
		t.Error("429 unlock response missing Retry-After")
	}
	if strings.Contains(string(raw), "grant") {
		t.Errorf("locked unlock returned a grant: %s", raw)
	}

	otherIP := map[string]string{"X-Forwarded-For": "198.51.100.78"}
	status, _, raw = doJSON(t, http.MethodPost, s.ts.URL+"/api/public/share/"+token+"/unlock",
		map[string]string{"password": testSharePassword}, otherIP)
	if status != http.StatusOK {
		t.Errorf("unlock from other IP = %d, body = %s", status, raw)
	}

	// Dashboard login from the locked share IP still works (separate limiter).
	status, _, raw = doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login",
		map[string]string{"username": "admin", "password": testPassword},
		withCSRF(map[string]string{"X-Forwarded-For": ip}))
	if status != http.StatusNoContent {
		t.Errorf("admin login from share-locked IP = %d, body = %s", status, raw)
	}
}
