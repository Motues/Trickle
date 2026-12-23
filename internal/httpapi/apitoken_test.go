package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

type tokenTestResponse struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	WebsiteID  string `json:"websiteId"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt *int64 `json:"lastUsedAt"`
	ExpiresAt  *int64 `json:"expiresAt"`
	RevokedAt  *int64 `json:"revokedAt"`
	Token      string `json:"token"`
}

func bearerHeaders(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func createTokenHTTP(t *testing.T, s *testServer, client *http.Client, payload map[string]any) tokenTestResponse {
	t.Helper()
	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens", payload, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create token = %d, want 201, body = %s", status, body)
	}
	var resp tokenTestResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode created token: %v (%s)", err, body)
	}
	return resp
}

func listTokensHTTP(t *testing.T, s *testServer, client *http.Client) ([]tokenTestResponse, string) {
	t.Helper()
	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/tokens", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list tokens = %d, body = %s", status, body)
	}
	var resp struct {
		Data []tokenTestResponse `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode token list: %v (%s)", err, body)
	}
	return resp.Data, string(body)
}

func findToken(tokens []tokenTestResponse, id string) *tokenTestResponse {
	for i := range tokens {
		if tokens[i].ID == id {
			return &tokens[i]
		}
	}
	return nil
}

func insertStoredToken(t *testing.T, s *testServer, name, websiteID string, expiresAt *int64) (plaintext, id string) {
	t.Helper()
	plaintext, prefix, hash, err := generateReadToken()
	if err != nil {
		t.Fatalf("generateReadToken: %v", err)
	}
	now := s.srv.now().Unix()
	created := now
	if expiresAt != nil && *expiresAt <= created {
		created = *expiresAt - 3600
	}
	id = store.NewID()
	record := store.APIToken{
		ID:          id,
		Name:        name,
		TokenHash:   hash,
		TokenPrefix: prefix,
		WebsiteID:   websiteID,
		CreatedAt:   created,
		ExpiresAt:   expiresAt,
	}
	if err := s.st.CreateAPIToken(context.Background(), record); err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	return plaintext, id
}

func TestReadTokenFormatAndUsageThrottle(t *testing.T) {
	first, firstPrefix, firstHash, err := generateReadToken()
	if err != nil {
		t.Fatalf("generateReadToken: %v", err)
	}
	second, secondPrefix, secondHash, err := generateReadToken()
	if err != nil {
		t.Fatalf("generateReadToken second: %v", err)
	}
	if first == second || firstHash == secondHash {
		t.Fatal("two generated tokens collided")
	}
	if !strings.HasPrefix(first, readTokenPrefix) || len(first) != len(readTokenPrefix)+43 {
		t.Fatalf("token shape = %q (len %d)", first, len(first))
	}
	if firstPrefix != first[:len(readTokenPrefix)+readTokenDisplayChars] {
		t.Fatalf("prefix = %q, want derived from %q", firstPrefix, first)
	}
	if firstPrefix == first || secondPrefix == second {
		t.Fatal("display prefix reveals the whole token")
	}
	if firstHash != hashReadToken(first) || len(firstHash) != 64 {
		t.Fatalf("hash = %q", firstHash)
	}
	if !validReadTokenFormat(first) || !validReadTokenFormat(second) {
		t.Fatal("generated token rejected by format check")
	}
	for _, bad := range []string{
		"",
		"trickle_ro_",
		"not-a-token",
		"trickle_ro_short",
		"trickle_ro_" + strings.Repeat("!", 43),
		"trickle_ro_" + strings.Repeat("A", 42),
	} {
		if validReadTokenFormat(bad) {
			t.Errorf("validReadTokenFormat(%q) = true", bad)
		}
	}

	// Token scope helper: empty means every website.
	all := &store.APIToken{WebsiteID: ""}
	scoped := &store.APIToken{WebsiteID: "site-a"}
	if !tokenAllowsWebsite(all, "anything") {
		t.Fatal("all-sites token rejected a website")
	}
	if !tokenAllowsWebsite(scoped, "site-a") || tokenAllowsWebsite(scoped, "site-b") {
		t.Fatal("scoped token website check is wrong")
	}
	if tokenAllowsWebsite(nil, "site-a") {
		t.Fatal("nil token allowed a website")
	}

	// last_used_at writes are throttled to one per token per minute, while
	// other tokens keep their own budget.
	tracker := newUsageTracker()
	base := time.Unix(1_700_000_000, 0)
	if !tracker.allow("a", base) {
		t.Fatal("first usage write was throttled")
	}
	if tracker.allow("a", base.Add(30*time.Second)) {
		t.Fatal("usage write within the interval was allowed")
	}
	if tracker.allow("a", base.Add(59*time.Second)) {
		t.Fatal("usage write just before the interval was allowed")
	}
	if !tracker.allow("a", base.Add(apiTokenUsageInterval)) {
		t.Fatal("usage write after the interval was throttled")
	}
	if !tracker.allow("b", base.Add(30*time.Second)) {
		t.Fatal("another token was throttled by the first token's write")
	}
	var disabled *usageTracker
	if !disabled.allow("a", base) {
		t.Fatal("nil tracker should allow the write")
	}
}

func TestTokenManagementLifecycle(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	// Token management requires an admin session cookie.
	if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/tokens", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list tokens = %d, want 401", status)
	}
	if status, _, _ := doJSON(t, http.MethodPost, s.ts.URL+"/api/tokens", map[string]string{"name": "x"}, csrf()); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated create token = %d, want 401", status)
	}
	// Mutations still require the CSRF client header.
	if status, _, _ := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens", map[string]string{"name": "x"}, nil); status != http.StatusForbidden {
		t.Fatalf("create token without client header = %d, want 403", status)
	}

	badRequests := []map[string]any{
		{},
		{"name": "   "},
		{"name": strings.Repeat("a", 101)},
		{"name": "Past", "expiresAt": time.Now().Add(-time.Hour).Unix()},
	}
	for i, body := range badRequests {
		status, _, raw := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens", body, csrf())
		if status != http.StatusBadRequest {
			t.Errorf("invalid create %d = %d, want 400 (%s)", i, status, raw)
		}
	}
	if status, _, _ := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens", nil, csrf()); status != http.StatusBadRequest {
		t.Fatalf("empty body create = %d, want 400", status)
	}
	if status, _, _ := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens",
		map[string]any{"name": "Missing site", "websiteId": "does-not-exist"}, csrf()); status != http.StatusNotFound {
		t.Fatalf("create token for missing website = %d, want 404", status)
	}

	// Create an all-sites token with an expiry.
	future := time.Now().Add(24 * time.Hour).Unix()
	created := createTokenHTTP(t, s, client, map[string]any{
		"name":      "  README badge  ",
		"expiresAt": future,
	})
	if created.ID == "" || created.Name != "README badge" || created.WebsiteID != "" {
		t.Fatalf("created token = %+v", created)
	}
	if !strings.HasPrefix(created.Token, readTokenPrefix) || created.Prefix != created.Token[:len(readTokenPrefix)+readTokenDisplayChars] {
		t.Fatalf("created token secret/prefix = %+v", created)
	}
	if created.ExpiresAt == nil || *created.ExpiresAt != future || created.LastUsedAt != nil || created.RevokedAt != nil {
		t.Fatalf("created token timestamps = %+v", created)
	}
	if created.CreatedAt <= 0 {
		t.Fatalf("createdAt = %d", created.CreatedAt)
	}

	// Only the SHA-256 digest is stored; the plaintext never reaches SQLite.
	var storedHash, storedPrefix, storedName string
	if err := s.st.Reader().QueryRowContext(context.Background(),
		`SELECT token_hash, token_prefix, name FROM api_token WHERE id = ?`, created.ID,
	).Scan(&storedHash, &storedPrefix, &storedName); err != nil {
		t.Fatalf("query stored token: %v", err)
	}
	if storedHash != hashReadToken(created.Token) || storedHash == created.Token {
		t.Fatalf("stored hash = %q, want sha256(%q)", storedHash, created.Token)
	}
	if storedPrefix != created.Prefix || storedName != created.Name {
		t.Fatalf("stored prefix/name = (%q, %q)", storedPrefix, storedName)
	}

	// A scoped token is created against a second website.
	ctx := context.Background()
	other, err := s.st.CreateWebsite(ctx, "Other site", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	scoped := createTokenHTTP(t, s, client, map[string]any{
		"name":      "Scoped",
		"websiteId": other.ID,
	})
	if scoped.WebsiteID != other.ID {
		t.Fatalf("scoped token websiteId = %q, want %q", scoped.WebsiteID, other.ID)
	}
	if scoped.ExpiresAt != nil {
		t.Fatalf("scoped token expiresAt = %v, want nil", *scoped.ExpiresAt)
	}

	// The list includes both tokens but never the plaintext or digest.
	tokens, rawList := listTokensHTTP(t, s, client)
	if len(tokens) != 2 {
		t.Fatalf("token list len = %d, want 2 (%s)", len(tokens), rawList)
	}
	if findToken(tokens, created.ID) == nil || findToken(tokens, scoped.ID) == nil {
		t.Fatalf("token list missing created rows: %+v", tokens)
	}
	if strings.Contains(rawList, created.Token) || strings.Contains(rawList, scoped.Token) {
		t.Fatalf("token list leaked plaintext: %s", rawList)
	}
	if strings.Contains(rawList, "token_hash") || strings.Contains(rawList, "tokenHash") || strings.Contains(rawList, storedHash) {
		t.Fatalf("token list leaked hash: %s", rawList)
	}
	listed := findToken(tokens, created.ID)
	if listed.Name != created.Name || listed.Prefix != created.Prefix || *listed.ExpiresAt != future {
		t.Fatalf("listed token = %+v", listed)
	}

	// Rotation keeps the row identity but replaces the hash; the old token is
	// rejected immediately and the response carries the new plaintext once.
	if status, _, _ := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens/"+created.ID+"/rotate", nil, nil); status != http.StatusForbidden {
		t.Fatalf("rotate without client header = %d, want 403", status)
	}
	if status, _, _ := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens/missing/rotate", nil, csrf()); status != http.StatusNotFound {
		t.Fatalf("rotate missing token = %d, want 404", status)
	}
	status, _, rotateBody := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens/"+created.ID+"/rotate", nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("rotate = %d, want 200, body = %s", status, rotateBody)
	}
	var rotated tokenTestResponse
	if err := json.Unmarshal(rotateBody, &rotated); err != nil {
		t.Fatalf("decode rotate: %v (%s)", err, rotateBody)
	}
	if rotated.ID != created.ID || rotated.Name != created.Name || rotated.WebsiteID != created.WebsiteID {
		t.Fatalf("rotated identity = %+v", rotated)
	}
	if rotated.Token == "" || rotated.Token == created.Token || rotated.Prefix == created.Prefix {
		t.Fatalf("rotation did not issue a fresh token: %+v", rotated)
	}
	if rotated.ExpiresAt == nil || *rotated.ExpiresAt != future {
		t.Fatalf("rotation changed expiry: %+v", rotated)
	}
	if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites", nil, bearerHeaders(created.Token)); status != http.StatusUnauthorized {
		t.Fatalf("old token after rotate = %d, want 401", status)
	}
	if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites", nil, bearerHeaders(rotated.Token)); status != http.StatusOK {
		t.Fatalf("new token after rotate = %d, want 200", status)
	}
	_, rawList = listTokensHTTP(t, s, client)
	if strings.Contains(rawList, rotated.Token) {
		t.Fatalf("token list leaked rotated plaintext: %s", rawList)
	}
	tokens, _ = listTokensHTTP(t, s, client)
	listed = findToken(tokens, created.ID)
	if listed == nil || listed.Prefix != rotated.Prefix {
		t.Fatalf("list after rotate = %+v", listed)
	}
	if listed.LastUsedAt == nil {
		t.Fatal("lastUsedAt was not recorded after bearer use")
	}

	// Revocation is immediate, idempotent and blocks rotation.
	if status, _, _ := doClientJSON(t, client, http.MethodDelete, s.ts.URL+"/api/tokens/"+created.ID, nil, nil); status != http.StatusForbidden {
		t.Fatalf("revoke without client header = %d, want 403", status)
	}
	if status, _, _ := doClientJSON(t, client, http.MethodDelete, s.ts.URL+"/api/tokens/missing", nil, csrf()); status != http.StatusNotFound {
		t.Fatalf("revoke missing token = %d, want 404", status)
	}
	if status, _, body := doClientJSON(t, client, http.MethodDelete, s.ts.URL+"/api/tokens/"+scoped.ID, nil, csrf()); status != http.StatusNoContent {
		t.Fatalf("revoke = %d, want 204, body = %s", status, body)
	}
	if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites", nil, bearerHeaders(scoped.Token)); status != http.StatusUnauthorized {
		t.Fatalf("revoked token = %d, want 401", status)
	}
	tokens, _ = listTokensHTTP(t, s, client)
	revoked := findToken(tokens, scoped.ID)
	if revoked == nil || revoked.RevokedAt == nil {
		t.Fatalf("revoked row = %+v", revoked)
	}
	revokedAt := *revoked.RevokedAt
	if status, _, _ := doClientJSON(t, client, http.MethodDelete, s.ts.URL+"/api/tokens/"+scoped.ID, nil, csrf()); status != http.StatusNoContent {
		t.Fatalf("second revoke = %d, want 204", status)
	}
	tokens, _ = listTokensHTTP(t, s, client)
	if again := findToken(tokens, scoped.ID); again == nil || again.RevokedAt == nil || *again.RevokedAt != revokedAt {
		t.Fatalf("second revoke changed revokedAt: %+v, want %d", again.RevokedAt, revokedAt)
	}
	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens/"+scoped.ID+"/rotate", nil, csrf())
	if status != http.StatusConflict || !strings.Contains(string(body), "token is revoked") {
		t.Fatalf("rotate revoked = %d %s, want 409 token is revoked", status, body)
	}

	// Expired tokens are rejected by auth and cannot be rotated either.
	expiredAt := s.srv.now().Unix() - 10
	expiredToken, expiredID := insertStoredToken(t, s, "Expired", "", &expiredAt)
	if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites", nil, bearerHeaders(expiredToken)); status != http.StatusUnauthorized {
		t.Fatalf("expired token = %d, want 401", status)
	}
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/tokens/"+expiredID+"/rotate", nil, csrf())
	if status != http.StatusConflict || !strings.Contains(string(body), "token is expired") {
		t.Fatalf("rotate expired = %d %s, want 409 token is expired", status, body)
	}
	tokens, _ = listTokensHTTP(t, s, client)
	if got := findToken(tokens, expiredID); got == nil || got.ExpiresAt == nil || *got.ExpiresAt != expiredAt {
		t.Fatalf("expired token row = %+v", got)
	}
}

func TestBearerReadOnlyAccess(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	tokenResp := createTokenHTTP(t, s, client, map[string]any{"name": "readonly"})
	headers := bearerHeaders(tokenResp.Token)

	base := time.Now().Truncate(time.Second)
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-24*time.Hour), base.Add(time.Minute))
	now := time.Now()
	if err := s.st.WriteBatch(context.Background(), []store.Session{{
		ID: "dash-live", WebsiteID: s.site.ID, Browser: "Chrome", Country: "CN", CreatedAt: now.Unix(),
	}}, []store.Event{{
		WebsiteID: s.site.ID, SessionID: "dash-live", VisitID: "dash-live-v1",
		CreatedAt: now.Unix() - 5, EventType: 1, URLPath: "/live",
	}}); err != nil {
		t.Fatalf("WriteBatch live: %v", err)
	}

	paths := []string{
		"/api/websites",
		"/api/websites/" + s.site.ID,
		"/api/websites/" + s.site.ID + "/stats?" + rng,
		"/api/websites/" + s.site.ID + "/pageviews?" + rng + "&unit=hour",
		"/api/websites/" + s.site.ID + "/metrics?type=path&" + rng,
		"/api/websites/" + s.site.ID + "/events?" + rng,
		"/api/websites/" + s.site.ID + "/sessions?" + rng,
		"/api/websites/" + s.site.ID + "/sessions/dash-s1",
		"/api/websites/" + s.site.ID + "/realtime?minutes=5",
		"/api/websites/" + s.site.ID + "/export?" + rng,
	}
	for _, path := range paths {
		status, _, body := doJSON(t, http.MethodGet, s.ts.URL+path, nil, headers)
		if status != http.StatusOK {
			t.Errorf("GET %s with bearer = %d, want 200 (%s)", path, status, body)
		}
	}

	// HEAD is allowed on read endpoints and carries no body.
	status, header, body := doJSON(t, http.MethodHead, s.ts.URL+"/api/websites", nil, headers)
	if status != http.StatusOK {
		t.Fatalf("HEAD /api/websites = %d, want 200", status)
	}
	if len(body) != 0 {
		t.Fatalf("HEAD /api/websites returned a body: %q", body)
	}
	if !strings.Contains(header.Get("Content-Type"), "application/json") {
		t.Fatalf("HEAD content-type = %q", header.Get("Content-Type"))
	}

	// The same read endpoint still works with the cookie session alone.
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(body), s.site.ID) {
		t.Fatalf("cookie GET /api/websites = %d %s", status, body)
	}

	// Malformed, unknown and wrong-scheme credentials are all 401.
	unknown, _, _, err := generateReadToken()
	if err != nil {
		t.Fatalf("generateReadToken: %v", err)
	}
	for name, h := range map[string]map[string]string{
		"no header":    nil,
		"empty bearer": {"Authorization": "Bearer "},
		"wrong scheme": {"Authorization": "Basic dXNlcjpwYXNz"},
		"garbage":      {"Authorization": "Bearer not-a-token"},
		"unknown":      bearerHeaders(unknown),
	} {
		if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites", nil, h); status != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", name, status)
		}
	}

	// Administrative and write endpoints never accept a read-only token, even
	// when the CSRF header is present. (The CSRF middleware runs first, so
	// mutating requests send the header to reach the auth check.)
	writePaths := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/websites"},
		{http.MethodPatch, "/api/websites/" + s.site.ID},
		{http.MethodDelete, "/api/websites/" + s.site.ID},
		{http.MethodPost, "/api/websites/" + s.site.ID + "/reset"},
		{http.MethodPut, "/api/settings/geoip"},
		{http.MethodPost, "/api/settings/geoip/test"},
		{http.MethodPut, "/api/settings/geoip/local/source"},
		{http.MethodPost, "/api/settings/geoip/local/download"},
		{http.MethodPost, "/api/settings/geoip/local/upload"},
		{http.MethodPost, "/api/settings/geoip/local/remove"},
		{http.MethodPatch, "/api/auth/me"},
		{http.MethodPost, "/api/auth/password"},
		{http.MethodPost, "/api/auth/logout-all"},
		{http.MethodPost, "/api/tokens"},
		{http.MethodPost, "/api/tokens/" + tokenResp.ID + "/rotate"},
		{http.MethodDelete, "/api/tokens/" + tokenResp.ID},
	}
	for _, tc := range writePaths {
		h := withCSRF(bearerHeaders(tokenResp.Token))
		status, _, _ := doJSON(t, tc.method, s.ts.URL+tc.path, map[string]any{"name": "x"}, h)
		if status != http.StatusUnauthorized {
			t.Errorf("%s %s with bearer = %d, want 401", tc.method, tc.path, status)
		}
	}
	for _, path := range []string{
		"/api/auth/me",
		"/api/settings/geoip",
		"/api/settings/geoip/local",
		"/api/tokens",
	} {
		status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+path, nil, headers)
		if status != http.StatusUnauthorized {
			t.Errorf("GET %s with bearer = %d, want 401", path, status)
		}
	}

	// The token itself is still active after all rejected write attempts.
	if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites", nil, headers); status != http.StatusOK {
		t.Fatalf("token stopped working after rejected writes: %d", status)
	}
}

func TestBearerTokenSiteScope(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	ctx := context.Background()
	other, err := s.st.CreateWebsite(ctx, "Secret other site", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	scoped := createTokenHTTP(t, s, client, map[string]any{"name": "Site token", "websiteId": s.site.ID})
	all := createTokenHTTP(t, s, client, map[string]any{"name": "All token"})

	listIDs := func(token string) []string {
		t.Helper()
		status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites", nil, bearerHeaders(token))
		if status != http.StatusOK {
			t.Fatalf("GET /api/websites = %d, want 200 (%s)", status, body)
		}
		var resp struct {
			Data []store.Website `json:"data"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("decode websites: %v (%s)", err, body)
		}
		ids := make([]string, 0, len(resp.Data))
		for _, site := range resp.Data {
			ids = append(ids, site.ID)
		}
		return ids
	}

	if ids := listIDs(scoped.Token); len(ids) != 1 || ids[0] != s.site.ID {
		t.Fatalf("scoped list = %v, want [%s]", ids, s.site.ID)
	}
	if ids := listIDs(all.Token); len(ids) != 2 {
		t.Fatalf("all-sites list = %v, want both websites", ids)
	}

	rng := queryRange(time.Now().Add(-time.Hour), time.Now().Add(time.Minute))
	allowed := []string{
		"/api/websites/" + s.site.ID,
		"/api/websites/" + s.site.ID + "/stats?" + rng,
		"/api/websites/" + s.site.ID + "/pageviews?" + rng,
		"/api/websites/" + s.site.ID + "/metrics?type=path&" + rng,
		"/api/websites/" + s.site.ID + "/events?" + rng,
		"/api/websites/" + s.site.ID + "/sessions?" + rng,
		"/api/websites/" + s.site.ID + "/sessions/missing",
		"/api/websites/" + s.site.ID + "/realtime?minutes=5",
		"/api/websites/" + s.site.ID + "/export?" + rng,
	}
	for _, path := range allowed {
		status, _, body := doJSON(t, http.MethodGet, s.ts.URL+path, nil, bearerHeaders(scoped.Token))
		if status == http.StatusNotFound && strings.Contains(path, "/sessions/missing") {
			// The session itself does not exist; any 404 here is fine as long
			// as it came from the handler, not the scope guard.
			continue
		}
		if status != http.StatusOK {
			t.Errorf("scoped GET %s = %d, want 200 (%s)", path, status, body)
		}
	}

	denied := []string{
		"/api/websites/" + other.ID,
		"/api/websites/" + other.ID + "/stats?" + rng,
		"/api/websites/" + other.ID + "/pageviews?" + rng,
		"/api/websites/" + other.ID + "/metrics?type=path&" + rng,
		"/api/websites/" + other.ID + "/events?" + rng,
		"/api/websites/" + other.ID + "/sessions?" + rng,
		"/api/websites/" + other.ID + "/sessions/x",
		"/api/websites/" + other.ID + "/realtime?minutes=5",
		"/api/websites/" + other.ID + "/export?" + rng,
		"/api/websites/does-not-exist",
	}
	for _, path := range denied {
		status, _, body := doJSON(t, http.MethodGet, s.ts.URL+path, nil, bearerHeaders(scoped.Token))
		if status != http.StatusNotFound {
			t.Errorf("out-of-scope GET %s = %d, want 404 (%s)", path, status, body)
		}
		if strings.Contains(string(body), other.Name) {
			t.Errorf("out-of-scope error leaks website name: %s", body)
		}
	}

	// The unrestricted token reads both websites, including the second one.
	if ids := listIDs(all.Token); len(ids) != 2 {
		t.Fatalf("all token list = %v", ids)
	}
	if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites/"+other.ID, nil, bearerHeaders(all.Token)); status != http.StatusOK {
		t.Fatalf("all token GET other site = %d, want 200", status)
	}
	// An unrestricted token still gets 404 for a missing site, not a scope error.
	if status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites/does-not-exist", nil, bearerHeaders(all.Token)); status != http.StatusNotFound {
		t.Fatalf("all token GET missing site = %d, want 404", status)
	}

	// A scoped token's list stays empty once its website is soft-deleted.
	if err := s.st.SoftDeleteWebsite(ctx, s.site.ID); err != nil {
		t.Fatalf("SoftDeleteWebsite: %v", err)
	}
	if ids := listIDs(scoped.Token); len(ids) != 0 {
		t.Fatalf("scoped list after site deletion = %v, want empty", ids)
	}
}

func TestBadgeAuthScopeAndErrors(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	ctx := context.Background()
	other, err := s.st.CreateWebsite(ctx, "Other badge site", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	all := createTokenHTTP(t, s, client, map[string]any{"name": "Badge all"})
	scoped := createTokenHTTP(t, s, client, map[string]any{"name": "Badge scoped", "websiteId": s.site.ID})

	badgePath := func(siteID string) string {
		return s.ts.URL + "/badge/" + siteID + ".svg"
	}

	// Missing, malformed and revoked/expired credentials return 401 JSON, never
	// an SVG and never the token or website name.
	for name, rawURL := range map[string]string{
		"no token":         badgePath(s.site.ID),
		"malformed token":  badgePath(s.site.ID) + "?token=not-a-token",
		"unknown token":    badgePath(s.site.ID) + "?token=" + readTokenPrefix + strings.Repeat("A", 43),
		"malformed header": badgePath(s.site.ID),
	} {
		headers := map[string]string{}
		if name == "malformed header" {
			headers["Authorization"] = "Bearer nope"
		}
		status, header, body := doJSON(t, http.MethodGet, rawURL, nil, headers)
		if status != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401 (%s)", name, status, body)
		}
		if !strings.Contains(header.Get("Content-Type"), "application/json") {
			t.Errorf("%s content-type = %q", name, header.Get("Content-Type"))
		}
		if strings.Contains(string(body), "<svg") || strings.Contains(string(body), s.site.Name) {
			t.Errorf("%s leaked SVG or site name: %s", name, body)
		}
	}

	// Query-string token works for README embedding; header token also works.
	status, header, body := doJSON(t, http.MethodGet, badgePath(s.site.ID)+"?token="+all.Token, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("badge with query token = %d, want 200 (%s)", status, body)
	}
	if !strings.Contains(header.Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("badge content-type = %q", header.Get("Content-Type"))
	}
	status, _, body = doJSON(t, http.MethodGet, badgePath(s.site.ID), nil, bearerHeaders(all.Token))
	if status != http.StatusOK {
		t.Fatalf("badge with bearer token = %d, want 200 (%s)", status, body)
	}

	// A scoped token may read its own website but gets 403 for any other ID or
	// an unknown ID, indistinguishable from each other and without site names.
	if status, _, _ := doJSON(t, http.MethodGet, badgePath(s.site.ID)+"?token="+scoped.Token, nil, nil); status != http.StatusOK {
		t.Fatalf("scoped badge own site = %d, want 200", status)
	}
	for _, target := range []string{other.ID, "does-not-exist"} {
		status, _, body := doJSON(t, http.MethodGet, badgePath(target)+"?token="+scoped.Token, nil, nil)
		if status != http.StatusForbidden {
			t.Errorf("scoped badge %s = %d, want 403 (%s)", target, status, body)
		}
		if strings.Contains(string(body), other.Name) || strings.Contains(string(body), s.site.Name) || strings.Contains(string(body), scoped.Token) {
			t.Errorf("scoped badge error leaked details: %s", body)
		}
	}
	// An unrestricted token gets 404 for a missing site.
	if status, _, _ := doJSON(t, http.MethodGet, badgePath("does-not-exist")+"?token="+all.Token, nil, nil); status != http.StatusNotFound {
		t.Fatalf("unrestricted badge missing site = %d, want 404", status)
	}
	// Revoked and expired tokens return 401.
	if status, _, _ := doClientJSON(t, client, http.MethodDelete, s.ts.URL+"/api/tokens/"+scoped.ID, nil, csrf()); status != http.StatusNoContent {
		t.Fatalf("revoke scoped token = %d", status)
	}
	if status, _, _ := doJSON(t, http.MethodGet, badgePath(s.site.ID)+"?token="+scoped.Token, nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("revoked badge token = %d, want 401", status)
	}
	expiredAt := s.srv.now().Unix() - 10
	expiredToken, _ := insertStoredToken(t, s, "Expired badge", s.site.ID, &expiredAt)
	if status, _, _ := doJSON(t, http.MethodGet, badgePath(s.site.ID)+"?token="+expiredToken, nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("expired badge token = %d, want 401", status)
	}

	// HEAD works and returns headers without a body.
	status, header, body = doJSON(t, http.MethodHead, badgePath(s.site.ID)+"?token="+all.Token, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("HEAD badge = %d, want 200", status)
	}
	if len(body) != 0 {
		t.Fatalf("HEAD badge returned body: %q", body)
	}
	if !strings.Contains(header.Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("HEAD badge content-type = %q", header.Get("Content-Type"))
	}
}

func TestBadgeRateLimit(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	all := createTokenHTTP(t, s, client, map[string]any{"name": "Rate limit badge"})
	// Replace the default 120/min limiter with a tiny budget for the test.
	s.srv.badgeLimit = newTokenLimiter(2, 2)

	request := func(ip string) (int, http.Header) {
		t.Helper()
		headers := map[string]string{"X-Forwarded-For": ip}
		status, header, _ := doJSON(t, http.MethodGet,
			s.ts.URL+"/badge/"+s.site.ID+".svg?token="+all.Token, nil, headers)
		return status, header
	}

	for i := 0; i < 2; i++ {
		if status, _ := request("198.51.100.7"); status != http.StatusOK {
			t.Fatalf("badge request %d = %d, want 200", i+1, status)
		}
	}
	status, header := request("198.51.100.7")
	if status != http.StatusTooManyRequests {
		t.Fatalf("throttled badge request = %d, want 429", status)
	}
	retryAfter, err := strconv.Atoi(header.Get("Retry-After"))
	if err != nil || retryAfter < 1 {
		t.Fatalf("Retry-After = %q, want positive integer", header.Get("Retry-After"))
	}
	if !strings.Contains(header.Get("Content-Type"), "application/json") {
		t.Fatalf("throttled badge content-type = %q", header.Get("Content-Type"))
	}
	// Another client address keeps its own budget.
	if status, _ := request("198.51.100.8"); status != http.StatusOK {
		t.Fatalf("other IP badge = %d, want 200", status)
	}
}

func TestBadgeDoesNotLogToken(t *testing.T) {
	var buf strings.Builder
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := newTestServerLogging(t, nil, logger)
	client := s.login(t)
	all := createTokenHTTP(t, s, client, map[string]any{"name": "Log check"})

	status, _, body := doJSON(t, http.MethodGet,
		s.ts.URL+"/badge/"+s.site.ID+".svg?token="+all.Token+"&period=24h", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("badge = %d, want 200 (%s)", status, body)
	}

	logs := buf.String()
	if !strings.Contains(logs, "/badge/"+s.site.ID+".svg") {
		t.Fatalf("access log missing badge path: %s", logs)
	}
	if strings.Contains(logs, all.Token) || strings.Contains(logs, "token=") {
		t.Fatalf("log leaked the badge token or query string: %s", logs)
	}
	if strings.Contains(logs, "period=24h") {
		t.Fatalf("log leaked the query string: %s", logs)
	}
}
