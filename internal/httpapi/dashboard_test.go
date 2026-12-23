package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func csrf() map[string]string {
	return map[string]string{"X-Trickle-Client": "dashboard"}
}

func (s *testServer) login(t *testing.T) *http.Client {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	client := &http.Client{Jar: jar}

	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "admin",
		"password": testPassword,
	}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("login status = %d, body = %s", status, body)
	}
	return client
}

func (s *testServer) seedDashboard(t *testing.T, base time.Time) {
	t.Helper()

	sessions := []store.Session{
		{ID: "dash-s1", WebsiteID: s.site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop", Country: "CN", City: "Beijing", CreatedAt: base.Add(-2 * time.Hour).Unix()},
		{ID: "dash-s2", WebsiteID: s.site.ID, Browser: "Firefox", OS: "macOS", Device: "desktop", Country: "US", City: "New York", CreatedAt: base.Add(-30 * time.Minute).Unix()},
	}
	events := []store.Event{
		{WebsiteID: s.site.ID, SessionID: "dash-s1", VisitID: "dash-v1", CreatedAt: base.Add(-2 * time.Hour).Unix(), EventType: 1, URLPath: "/", ReferrerDomain: "google.com"},
		{WebsiteID: s.site.ID, SessionID: "dash-s1", VisitID: "dash-v1", CreatedAt: base.Add(-time.Hour).Unix(), EventType: 1, URLPath: "/about"},
		{WebsiteID: s.site.ID, SessionID: "dash-s1", VisitID: "dash-v1", CreatedAt: base.Add(-time.Hour).Unix(), EventType: 2, URLPath: "/about", EventName: "signup", Props: `{"plan":"pro"}`},
		{WebsiteID: s.site.ID, SessionID: "dash-s2", VisitID: "dash-v2", CreatedAt: base.Add(-30 * time.Minute).Unix(), EventType: 1, URLPath: "/"},
	}
	if err := s.st.WriteBatch(context.Background(), sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

func queryRange(start, end time.Time) string {
	return fmt.Sprintf("startAt=%d&endAt=%d", start.UnixMilli(), end.UnixMilli())
}

func TestAuthStatusAndProtectedRoutes(t *testing.T) {
	s := newTestServer(t)

	status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/api/auth/status", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status endpoint = %d", status)
	}
	var authStatus authStatusResponse
	if err := json.Unmarshal(body, &authStatus); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if authStatus.Authenticated || !authStatus.HasUsers {
		t.Fatalf("auth status = %+v", authStatus)
	}

	for _, path := range []string{
		"/api/auth/me",
		"/api/websites",
		"/api/websites/" + s.site.ID + "/stats",
		"/api/websites/" + s.site.ID + "/sessions",
	} {
		status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+path, nil, nil)
		if status != http.StatusUnauthorized {
			t.Errorf("GET %s = %d, want 401", path, status)
		}
	}
}

func TestLoginLogoutAndCSRF(t *testing.T) {
	s := newTestServer(t)

	// Missing client header is rejected before touching credentials.
	status, _, _ := doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "admin", "password": testPassword,
	}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("login without client header = %d, want 403", status)
	}

	// Origin must match when present.
	status, _, _ = doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "admin", "password": testPassword,
	}, map[string]string{"X-Trickle-Client": "dashboard", "Origin": "http://evil.example"})
	if status != http.StatusForbidden {
		t.Fatalf("cross-origin login = %d, want 403", status)
	}

	status, _, _ = doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "admin", "password": "not-the-password",
	}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d, want 401", status)
	}

	client := s.login(t)

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("me = %d, body = %s", status, body)
	}
	var user store.User
	if err := json.Unmarshal(body, &user); err != nil {
		t.Fatalf("decode user: %v", err)
	}
	if user.Username != "admin" {
		t.Fatalf("user = %+v", user)
	}
	if strings.Contains(string(body), "password") {
		t.Fatalf("me leaks password fields: %s", body)
	}

	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/auth/logout", nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("logout = %d", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d, want 401", status)
	}
}

func TestLoginRateLimit(t *testing.T) {
	s := newTestServer(t)

	for i := 0; i < 5; i++ {
		status, _, _ := doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
			"username": "admin", "password": "wrong",
		}, csrf())
		if status != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i, status)
		}
	}

	status, header, _ := doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "admin", "password": testPassword,
	}, csrf())
	if status != http.StatusTooManyRequests {
		t.Fatalf("locked login = %d, want 429", status)
	}
	if header.Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header")
	}
}

func TestPasswordChangeInvalidatesOtherSessions(t *testing.T) {
	s := newTestServer(t)
	first := s.login(t)
	second := s.login(t)

	status, _, _ := doClientJSON(t, first, http.MethodPost, s.ts.URL+"/api/auth/password", map[string]string{
		"currentPassword": "wrong", "newPassword": "another-password",
	}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong current password = %d, want 401", status)
	}

	status, _, body := doClientJSON(t, first, http.MethodPost, s.ts.URL+"/api/auth/password", map[string]string{
		"currentPassword": testPassword, "newPassword": "another-password",
	}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("change password = %d, body = %s", status, body)
	}

	// The other browser's cookie version no longer matches the new hash.
	status, _, _ = doClientJSON(t, second, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("old session after password change = %d, want 401", status)
	}

	// The browser that changed the password was reissued a valid cookie.
	status, _, _ = doClientJSON(t, first, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("current session after password change = %d, want 200", status)
	}

	// Old password no longer works; the new one does.
	status, _, _ = doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "admin", "password": testPassword,
	}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("old password login = %d, want 401", status)
	}
	status, _, _ = doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "admin", "password": "another-password",
	}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("new password login = %d, want 204", status)
	}
}

func TestUsernameChange(t *testing.T) {
	s := newTestServer(t)
	first := s.login(t)
	second := s.login(t)

	// Renaming is a mutating call and requires the dashboard client header.
	status, _, _ := doClientJSON(t, first, http.MethodPatch, s.ts.URL+"/api/auth/me",
		map[string]string{"username": "renamed"}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("rename without client header = %d, want 403", status)
	}

	status, _, _ = doClientJSON(t, first, http.MethodPatch, s.ts.URL+"/api/auth/me",
		map[string]string{"username": "   "}, csrf())
	if status != http.StatusBadRequest {
		t.Fatalf("blank username = %d, want 400", status)
	}

	status, _, body := doClientJSON(t, first, http.MethodPatch, s.ts.URL+"/api/auth/me",
		map[string]string{"username": "  renamed  "}, csrf())
	if status != http.StatusOK {
		t.Fatalf("rename = %d, body = %s", status, body)
	}
	var renamed store.User
	if err := json.Unmarshal(body, &renamed); err != nil {
		t.Fatalf("decode renamed user: %v", err)
	}
	if renamed.Username != "renamed" {
		t.Fatalf("username = %q, want %q", renamed.Username, "renamed")
	}

	// The token embeds the username, so the browser that renamed itself gets a
	// fresh cookie while the other session is invalidated.
	status, _, _ = doClientJSON(t, first, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("current session after rename = %d, want 200", status)
	}
	status, _, _ = doClientJSON(t, second, http.MethodGet, s.ts.URL+"/api/auth/me", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("other session after rename = %d, want 401", status)
	}

	// The new name signs in; the old one does not.
	status, _, _ = doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "admin", "password": testPassword,
	}, csrf())
	if status != http.StatusUnauthorized {
		t.Fatalf("old username login = %d, want 401", status)
	}
	status, _, _ = doJSON(t, http.MethodPost, s.ts.URL+"/api/auth/login", map[string]string{
		"username": "renamed", "password": testPassword,
	}, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("new username login = %d, want 204", status)
	}

	// A second account cannot be renamed onto a name that is already taken.
	if _, err := s.st.CreateUser(context.Background(), "taken", testPasswordHash, "admin"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	status, _, _ = doClientJSON(t, first, http.MethodPatch, s.ts.URL+"/api/auth/me",
		map[string]string{"username": "taken"}, csrf())
	if status != http.StatusConflict {
		t.Fatalf("duplicate username = %d, want 409", status)
	}
}

func TestWebsiteCRUD(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	status, _, body := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/websites", map[string]string{
		"name": "New Site", "domain": "new.example", "timezone": "Asia/Shanghai",
	}, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create = %d, body = %s", status, body)
	}
	var site store.Website
	if err := json.Unmarshal(body, &site); err != nil {
		t.Fatalf("decode site: %v", err)
	}
	if site.Name != "New Site" || site.Timezone != "Asia/Shanghai" || site.ID == "" {
		t.Fatalf("site = %+v", site)
	}

	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list = %d", status)
	}
	var list websiteListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Data) != 2 {
		t.Fatalf("list = %+v", list.Data)
	}

	status, _, body = doClientJSON(t, client, http.MethodPatch, s.ts.URL+"/api/websites/"+site.ID, map[string]string{
		"name": "Renamed",
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("patch = %d, body = %s", status, body)
	}
	if err := json.Unmarshal(body, &site); err != nil {
		t.Fatalf("decode patched site: %v", err)
	}
	if site.Name != "Renamed" {
		t.Fatalf("site after patch = %+v", site)
	}

	status, _, body = doClientJSON(t, client, http.MethodPatch, s.ts.URL+"/api/websites/"+site.ID, map[string]string{
		"timezone": "Not/AZone",
	}, csrf())
	if status != http.StatusBadRequest {
		t.Fatalf("bad timezone = %d, body = %s", status, body)
	}

	status, _, _ = doClientJSON(t, client, http.MethodDelete, s.ts.URL+"/api/websites/"+site.ID, nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("delete = %d", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/"+site.ID, nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("get deleted = %d, want 404", status)
	}
}

func TestAnalyticsEndpoints(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	base := time.Now().Truncate(time.Hour)
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-24*time.Hour), base)

	get := func(path string) (int, []byte) {
		status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
		return status, body
	}

	status, body := get("/api/websites/" + s.site.ID + "/stats?" + rng + "&compare=prev")
	if status != http.StatusOK {
		t.Fatalf("stats = %d, body = %s", status, body)
	}
	var stats struct {
		Pageviews int64          `json:"pageviews"`
		Visitors  int64          `json:"visitors"`
		Visits    int64          `json:"visits"`
		Bounces   int64          `json:"bounces"`
		TotalTime int64          `json:"totaltime"`
		Compare   map[string]any `json:"comparison"`
	}
	if err := json.Unmarshal(body, &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	want := [5]int64{3, 2, 2, 1, 3600}
	got := [5]int64{stats.Pageviews, stats.Visitors, stats.Visits, stats.Bounces, stats.TotalTime}
	if got != want {
		t.Fatalf("stats = %+v, want %v", got, want)
	}
	if stats.Compare == nil || stats.Compare["pageviews"].(float64) != 0 {
		t.Fatalf("comparison = %+v", stats.Compare)
	}

	status, body = get("/api/websites/" + s.site.ID + "/pageviews?" + rng + "&unit=hour")
	if status != http.StatusOK {
		t.Fatalf("pageviews = %d, body = %s", status, body)
	}
	var series struct {
		Unit   string `json:"unit"`
		Series []struct {
			T         int64 `json:"t"`
			Pageviews int64 `json:"pageviews"`
			Sessions  int64 `json:"sessions"`
		} `json:"series"`
	}
	if err := json.Unmarshal(body, &series); err != nil {
		t.Fatalf("decode series: %v", err)
	}
	if series.Unit != "hour" || len(series.Series) != 24 {
		t.Fatalf("series = unit %q, buckets %d", series.Unit, len(series.Series))
	}
	var sum int64
	for _, point := range series.Series {
		sum += point.Pageviews
	}
	if sum != 3 {
		t.Fatalf("series pageviews sum = %d, want 3", sum)
	}

	status, body = get("/api/websites/" + s.site.ID + "/metrics?type=path&" + rng)
	if status != http.StatusOK {
		t.Fatalf("metrics = %d, body = %s", status, body)
	}
	var metrics struct {
		Values []struct {
			Value    string `json:"value"`
			Count    int64  `json:"count"`
			Visitors int64  `json:"visitors"`
		} `json:"values"`
	}
	if err := json.Unmarshal(body, &metrics); err != nil {
		t.Fatalf("decode metrics: %v", err)
	}
	if len(metrics.Values) != 2 || metrics.Values[0].Value != "/" || metrics.Values[0].Count != 2 {
		t.Fatalf("path metrics = %+v", metrics.Values)
	}

	status, body = get("/api/websites/" + s.site.ID + "/metrics?type=browser&filter=browser:eq:Chrome&" + rng)
	if status != http.StatusOK {
		t.Fatalf("filtered metrics = %d, body = %s", status, body)
	}
	if err := json.Unmarshal(body, &metrics); err != nil {
		t.Fatalf("decode filtered metrics: %v", err)
	}
	if len(metrics.Values) != 1 || metrics.Values[0].Value != "Chrome" || metrics.Values[0].Count != 2 {
		t.Fatalf("chrome metrics = %+v", metrics.Values)
	}

	status, body = get("/api/websites/" + s.site.ID + "/events?" + rng + "&pageSize=2")
	if status != http.StatusOK {
		t.Fatalf("events = %d, body = %s", status, body)
	}
	var events struct {
		Data       []store.Event `json:"data"`
		Total      int64         `json:"total"`
		Page       int           `json:"page"`
		NextCursor string        `json:"nextCursor"`
	}
	if err := json.Unmarshal(body, &events); err != nil {
		t.Fatalf("decode events: %v", err)
	}
	if events.Total != 4 || len(events.Data) != 2 || events.Page != 1 {
		t.Fatalf("events = %+v", events)
	}
	if events.Data[0].URLPath != "/" || events.Data[0].SessionID != "dash-s2" || events.Data[1].EventName != "signup" {
		t.Fatalf("event order = %+v", events.Data)
	}
	if events.NextCursor == "" {
		t.Fatal("events page has no nextCursor")
	}
	status, body = get("/api/websites/" + s.site.ID + "/events?" + rng + "&pageSize=2&cursor=" + url.QueryEscape(events.NextCursor))
	if status != http.StatusOK {
		t.Fatalf("events cursor = %d, body = %s", status, body)
	}
	var nextEvents struct {
		Data       []store.Event `json:"data"`
		Total      int64         `json:"total"`
		NextCursor string        `json:"nextCursor"`
	}
	if err := json.Unmarshal(body, &nextEvents); err != nil {
		t.Fatalf("decode next events: %v", err)
	}
	if len(nextEvents.Data) != 2 || nextEvents.Total != 4 || nextEvents.NextCursor != "" {
		t.Fatalf("next events = %+v", nextEvents)
	}

	status, body = get("/api/websites/" + s.site.ID + "/sessions?" + rng)
	if status != http.StatusOK {
		t.Fatalf("sessions = %d, body = %s", status, body)
	}
	var sessions struct {
		Data []struct {
			ID        string `json:"id"`
			Pageviews int64  `json:"pageviews"`
			Events    int64  `json:"events"`
			Visits    int64  `json:"visits"`
			Duration  int64  `json:"duration"`
		} `json:"data"`
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(body, &sessions); err != nil {
		t.Fatalf("decode sessions: %v", err)
	}
	if sessions.Total != 2 || len(sessions.Data) != 2 {
		t.Fatalf("sessions = %+v", sessions)
	}
	if sessions.Data[0].ID != "dash-s2" || sessions.Data[1].ID != "dash-s1" {
		t.Fatalf("session order = %+v", sessions.Data)
	}
	if sessions.Data[1].Pageviews != 2 || sessions.Data[1].Events != 1 || sessions.Data[1].Visits != 1 || sessions.Data[1].Duration != 3600 {
		t.Fatalf("s1 session = %+v", sessions.Data[1])
	}

	status, body = get("/api/websites/" + s.site.ID + "/sessions/dash-s1")
	if status != http.StatusOK {
		t.Fatalf("session detail = %d, body = %s", status, body)
	}
	var detail struct {
		Visits []struct {
			Entry string `json:"entry"`
			Exit  string `json:"exit"`
		} `json:"visits"`
		Events []store.Event `json:"events"`
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatalf("decode session detail: %v", err)
	}
	if len(detail.Events) != 3 || len(detail.Visits) != 1 || detail.Visits[0].Entry != "/" || detail.Visits[0].Exit != "/about" {
		t.Fatalf("session detail = %+v", detail)
	}

	status, header, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/"+s.site.ID+"/export?"+rng, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("export = %d, body = %s", status, body)
	}
	if !strings.Contains(header.Get("Content-Type"), "text/csv") {
		t.Fatalf("export content-type = %q", header.Get("Content-Type"))
	}
	if !strings.Contains(string(body), "created_at,date,url_path") {
		t.Fatalf("export header = %q", string(body[:min(len(body), 100)]))
	}
	if lines := strings.Count(strings.TrimSpace(string(body)), "\n") + 1; lines != 5 {
		t.Fatalf("export lines = %d, want 5 (header + 4)", lines)
	}

	// Realtime only looks at the last few minutes, so seed one fresh visit.
	now := time.Now()
	if err := s.st.WriteBatch(context.Background(), []store.Session{{
		ID: "dash-live", WebsiteID: s.site.ID, Browser: "Chrome", Country: "CN", CreatedAt: now.Unix(),
	}}, []store.Event{{
		WebsiteID: s.site.ID, SessionID: "dash-live", VisitID: "dash-live-v1",
		CreatedAt: now.Unix() - 5, EventType: 1, URLPath: "/live",
	}}); err != nil {
		t.Fatalf("WriteBatch live: %v", err)
	}

	status, body = get("/api/websites/" + s.site.ID + "/realtime?minutes=5")
	if status != http.StatusOK {
		t.Fatalf("realtime = %d, body = %s", status, body)
	}
	var realtime struct {
		Visitors  int64 `json:"visitors"`
		Pageviews int64 `json:"pageviews"`
		Series    []any `json:"series"`
	}
	if err := json.Unmarshal(body, &realtime); err != nil {
		t.Fatalf("decode realtime: %v", err)
	}
	if realtime.Visitors != 1 || realtime.Pageviews != 1 || len(realtime.Series) != 30 {
		t.Fatalf("realtime = %+v", realtime)
	}
}

func TestAnalyticsValidation(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	rng := queryRange(time.Now().Add(-time.Hour), time.Now())

	cases := []string{
		"/api/websites/" + s.site.ID + "/stats?startAt=2&endAt=1",
		"/api/websites/" + s.site.ID + "/stats?" + rng + "&unit=fortnight",
		"/api/websites/" + s.site.ID + "/stats?" + rng + "&filter=entry:eq:/",
		"/api/websites/" + s.site.ID + "/stats?" + rng + "&filter=nope:eq:x",
		"/api/websites/" + s.site.ID + "/metrics?" + rng,
		"/api/websites/" + s.site.ID + "/metrics?type=bogus&" + rng,
		"/api/websites/" + s.site.ID + "/events?type=bogus&" + rng,
		"/api/websites/" + s.site.ID + "/events?cursor=not-a-cursor&" + rng,
		"/api/websites/" + s.site.ID + "/sessions?cursor=not-a-cursor&" + rng,
		"/api/websites/does-not-exist/stats?" + rng,
	}
	for _, path := range cases {
		status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
		want := http.StatusBadRequest
		if strings.Contains(path, "does-not-exist") {
			want = http.StatusNotFound
		}
		if status != want {
			t.Errorf("GET %s = %d, want %d (%s)", path, status, want, body)
		}
	}
}

func TestAnalyticsCacheAndReset(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	base := time.Now().Truncate(time.Second)
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-24*time.Hour), base.Add(time.Minute))
	path := "/api/websites/" + s.site.ID + "/stats?" + rng

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("stats = %d", status)
	}
	if !strings.Contains(string(body), `"pageviews":3`) {
		t.Fatalf("initial stats = %s", body)
	}

	// A new event does not invalidate the 30 s cache.
	if err := s.st.WriteBatch(context.Background(), nil, []store.Event{{
		WebsiteID: s.site.ID, SessionID: "dash-s1", VisitID: "dash-v1",
		CreatedAt: base.Add(-10 * time.Minute).Unix(), EventType: 1, URLPath: "/new",
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"pageviews":3`) {
		t.Fatalf("cached stats = %d %s", status, body)
	}

	// Reset flushes the cache, so the next read sees zero.
	status, _, _ = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/websites/"+s.site.ID+"/reset", nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("reset = %d", status)
	}
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"pageviews":0`) {
		t.Fatalf("stats after reset = %d %s", status, body)
	}
}

func TestWebsiteListTodayStats(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	now := time.Now()
	if err := s.st.WriteBatch(context.Background(), []store.Session{{
		ID: "today-1", WebsiteID: s.site.ID, Browser: "Chrome", CreatedAt: now.Unix(),
	}}, []store.Event{{
		WebsiteID: s.site.ID, SessionID: "today-1", VisitID: "today-v1",
		CreatedAt: now.Unix(), EventType: 1, URLPath: "/today",
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list = %d", status)
	}
	var list websiteListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(list.Data) != 1 || list.Data[0].Pageviews != 1 || list.Data[0].Visitors != 1 {
		t.Fatalf("list = %+v", list.Data)
	}
}

func TestResetUnknownWebsite(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	status, _, _ := doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/websites/missing/reset", nil, csrf())
	if status != http.StatusNotFound {
		t.Fatalf("reset missing = %d, want 404", status)
	}
}
