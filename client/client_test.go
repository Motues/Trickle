package client_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Motues/trickle/client"
)

const testToken = "trickle_ro_testtoken"

func newTestClient(t *testing.T, baseURL string, opts ...client.Option) *client.Client {
	t.Helper()
	c, err := client.NewClient(baseURL, opts...)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func TestNewClientValidation(t *testing.T) {
	c, err := client.NewClient("http://example.com/trickle/", client.WithToken("  tok  "), client.WithUserAgent("ua/1"))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if got, want := c.BaseURL(), "http://example.com/trickle"; got != want {
		t.Errorf("BaseURL = %q, want %q", got, want)
	}
	hc := &http.Client{Timeout: time.Second}
	c2, err := client.NewClient("https://example.com", client.WithHTTPClient(hc))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if c2.HTTPClient() != hc {
		t.Error("custom HTTP client was not installed")
	}
	if _, err := client.NewClient("https://example.com", client.WithHTTPClient(nil)); err == nil {
		t.Error("WithHTTPClient(nil) should fail")
	}
	bad := []string{"", "localhost:3000", "ftp://example.com", "http://", "http://example.com?x=1", "http://example.com#frag", "://bad"}
	for _, base := range bad {
		if _, err := client.NewClient(base); err == nil {
			t.Errorf("NewClient(%q) should fail", base)
		}
	}
}

func TestRequestProtocol(t *testing.T) {
	gotCh := make(chan *http.Request, 1)
	handler := func(w http.ResponseWriter, r *http.Request) {
		gotCh <- r.Clone(context.Background())
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		io.WriteString(w, `{"pageviews":10,"visitors":5,"visits":6,"bounces":2,"totaltime":120,"comparison":{"pageviews":8,"visitors":4,"visits":5,"bounces":1,"totaltime":100},"comparisonRange":{"startAt":1736413600000,"endAt":1736500000000,"unit":"day","timezone":"Asia/Shanghai"},"range":{"startAt":1736500000000,"endAt":1736586400000,"unit":"day","timezone":"Asia/Shanghai"}}`)
	}
	srv := httptest.NewServer(http.HandlerFunc(handler))
	defer srv.Close()
	c := newTestClient(t, srv.URL+"/", client.WithToken(testToken))
	stats, err := c.GetStats(context.Background(), "site-1", &client.GetStatsParams{
		StartAt: 1736500000000,
		EndAt:   1736586400000,
		Unit:    client.UnitDay,
		Filter:  []string{"path:eq:/pricing", "country:in:CN,US"},
		Match:   client.FilterMatchAny,
		Search:  "pricing",
		Compare: client.CompareModePrev,
	})
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if stats.Pageviews != 10 || stats.Visitors != 5 || stats.Visits != 6 || stats.Bounces != 2 || stats.Totaltime != 120 {
		t.Errorf("unexpected stats: %+v", stats)
	}
	if stats.Comparison == nil || stats.Comparison.Pageviews != 8 {
		t.Errorf("comparison not decoded: %+v", stats.Comparison)
	}
	if stats.ComparisonRange == nil || stats.ComparisonRange.EndAt != 1736500000000 {
		t.Errorf("comparisonRange not decoded: %+v", stats.ComparisonRange)
	}
	if stats.Range.Timezone != "Asia/Shanghai" || stats.Range.Unit != client.UnitDay {
		t.Errorf("range not decoded: %+v", stats.Range)
	}
	got := <-gotCh
	if got.Method != http.MethodGet {
		t.Errorf("method = %q, want GET", got.Method)
	}
	if got.URL.Path != "/api/websites/site-1/stats" {
		t.Errorf("path = %q", got.URL.Path)
	}
	if got.Header.Get("Authorization") != "Bearer "+testToken {
		t.Errorf("Authorization = %q", got.Header.Get("Authorization"))
	}
	if got.Header.Get("Accept") != "application/json" {
		t.Errorf("Accept = %q", got.Header.Get("Accept"))
	}
	if got.Header.Get("User-Agent") != client.DefaultUserAgent {
		t.Errorf("User-Agent = %q", got.Header.Get("User-Agent"))
	}
	q := got.URL.Query()
	if q.Get("startAt") != "1736500000000" || q.Get("endAt") != "1736586400000" {
		t.Errorf("range query = %v", q)
	}
	if q.Get("unit") != "day" || q.Get("match") != "any" || q.Get("search") != "pricing" || q.Get("compare") != "prev" {
		t.Errorf("scalar query = %v", q)
	}
	if filters := q["filter"]; len(filters) != 2 || filters[0] != "path:eq:/pricing" || filters[1] != "country:in:CN,US" {
		t.Errorf("filter query = %v, want two repeated values", filters)
	}
}

func TestNilParamsOmitQuery(t *testing.T) {
	var rawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	if _, err := c.GetStats(context.Background(), "site-1", nil); err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if rawQuery != "" {
		t.Errorf("RawQuery = %q, want empty", rawQuery)
	}
}

func TestPathEscaping(t *testing.T) {
	escapedCh := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		escapedCh <- r.URL.EscapedPath()
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	if _, err := c.GetWebsite(context.Background(), "site 1/α"); err != nil {
		t.Fatalf("GetWebsite: %v", err)
	}
	escaped := <-escapedCh
	if want := "/api/websites/site%201%2F%CE%B1"; escaped != want {
		t.Errorf("escaped path = %q, want %q", escaped, want)
	}
}

func TestErrorParsing(t *testing.T) {
	t.Run("json error body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"code":"400","message":"type is required"},"requestId":"req-123"}`)
		}))
		defer srv.Close()
		c := newTestClient(t, srv.URL)
		_, err := c.GetMetrics(context.Background(), "site-1", client.MetricTypePath, nil)
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("error = %v (%T), want *client.APIError", err, err)
		}
		if apiErr.StatusCode != 400 || apiErr.Code != "400" || apiErr.Message != "type is required" || apiErr.RequestID != "req-123" {
			t.Errorf("APIError = %+v", apiErr)
		}
		if !strings.Contains(apiErr.Error(), "type is required") {
			t.Errorf("Error() = %q", apiErr.Error())
		}
	})
	t.Run("custom code", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":{"code":"password_change_required","message":"password change required"}}`)
		}))
		defer srv.Close()
		c := newTestClient(t, srv.URL)
		_, err := c.GetWebsite(context.Background(), "site-1")
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("error = %v, want *client.APIError", err)
		}
		if apiErr.StatusCode != 403 || apiErr.Code != "password_change_required" {
			t.Errorf("APIError = %+v", apiErr)
		}
		if !strings.Contains(apiErr.Error(), "password_change_required") {
			t.Errorf("Error() = %q", apiErr.Error())
		}
	})
	t.Run("non-json body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, "boom")
		}))
		defer srv.Close()
		c := newTestClient(t, srv.URL)
		_, err := c.GetWebsite(context.Background(), "site-1")
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("error = %v, want *client.APIError", err)
		}
		if apiErr.StatusCode != 500 || apiErr.Code != "500" || apiErr.Message != "boom" {
			t.Errorf("APIError = %+v", apiErr)
		}
	})
	t.Run("empty body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()
		c := newTestClient(t, srv.URL)
		_, err := c.GetWebsite(context.Background(), "site-1")
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("error = %v, want *client.APIError", err)
		}
		if apiErr.StatusCode != 404 || apiErr.Code != "404" || apiErr.Message != http.StatusText(404) {
			t.Errorf("APIError = %+v", apiErr)
		}
	})
	t.Run("stream error body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"code":"404","message":"not found"}}`)
		}))
		defer srv.Close()
		c := newTestClient(t, srv.URL)
		body, err := c.ExportEvents(context.Background(), "site-1", nil)
		if body != nil {
			t.Error("body should be nil on error")
		}
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("error = %v, want *client.APIError", err)
		}
		if apiErr.StatusCode != 404 || apiErr.Message != "not found" {
			t.Errorf("APIError = %+v", apiErr)
		}
	})
}

func TestCSVStreaming(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFn()
	acceptCh := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acceptCh <- r.Header.Get("Accept")
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="trickle-site.csv"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
		_, _ = io.WriteString(w, "created_at,url_path\n")
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "1,/pricing\n")
		w.(http.Flusher).Flush()
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, client.WithToken(testToken))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	body, err := c.ExportEvents(ctx, "site-1", &client.ExportEventsParams{
		Filter: []string{"path:eq:/pricing"},
		Type:   client.ExportTypeAll,
	})
	if err != nil {
		t.Fatalf("ExportEvents: %v", err)
	}
	defer body.Close()
	<-started
	br := bufio.NewReader(body)
	firstLine, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read first line: %v", err)
	}
	if !bytes.HasPrefix([]byte(firstLine), []byte{0xEF, 0xBB, 0xBF}) {
		t.Errorf("first line missing BOM: %q", firstLine)
	}
	if !strings.Contains(firstLine, "created_at,url_path") {
		t.Errorf("first line = %q, want header", firstLine)
	}
	// The handler is still blocked on release, so reaching this point proves
	// the client returned a live stream instead of buffering the whole body.
	releaseFn()
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("read rest: %v", err)
	}
	if string(rest) != "1,/pricing\n" {
		t.Errorf("rest = %q", string(rest))
	}
	if gotAccept := <-acceptCh; gotAccept != "text/csv" {
		t.Errorf("Accept = %q, want text/csv", gotAccept)
	}
}

func TestAggregateExportStreaming(t *testing.T) {
	type captured struct{ path, query string }
	gotCh := make(chan captured, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCh <- captured{path: r.URL.Path, query: r.URL.RawQuery}
		if r.Header.Get("Accept") != "text/csv" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		_, _ = io.WriteString(w, "section,key,value\n")
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	body, err := c.ExportAggregate(context.Background(), "site-1", client.AggregateReportMetrics, &client.ExportAggregateParams{
		Type:    client.MetricTypeGclid,
		StartAt: 1736500000000,
	})
	if err != nil {
		t.Fatalf("ExportAggregate: %v", err)
	}
	defer body.Close()
	got := <-gotCh
	if got.path != "/api/websites/site-1/export/aggregate" {
		t.Errorf("path = %q", got.path)
	}
	q, _ := url.ParseQuery(got.query)
	if q.Get("report") != "metrics" || q.Get("type") != "gclid" || q.Get("startAt") != "1736500000000" {
		t.Errorf("query = %q", got.query)
	}
}

func TestSSEStreaming(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFn()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "retry: 3000\nevent: realtime\ndata: {\"visitors\":3}\n\n")
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "event: realtime\ndata: {\"visitors\":4}\n\n")
		w.(http.Flusher).Flush()
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	body, err := c.StreamRealtime(ctx, "site-1", &client.StreamRealtimeParams{Minutes: 10})
	if err != nil {
		t.Fatalf("StreamRealtime: %v", err)
	}
	defer body.Close()
	<-started
	br := bufio.NewReader(body)
	var frame strings.Builder
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read frame: %v", err)
		}
		frame.WriteString(line)
		if line == "\n" {
			break
		}
	}
	if !strings.Contains(frame.String(), "event: realtime") || !strings.Contains(frame.String(), `data: {"visitors":3}`) {
		t.Errorf("first frame = %q", frame.String())
	}
	releaseFn()
	second, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read second frame: %v", err)
	}
	if !strings.Contains(second, "event: realtime") {
		t.Errorf("second frame = %q", second)
	}
}

func TestBadge(t *testing.T) {
	type captured struct{ path, token, auth string }
	gotCh := make(chan captured, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCh <- captured{path: r.URL.Path, token: r.URL.Query().Get("token"), auth: r.Header.Get("Authorization")}
		if r.URL.Query().Get("metric") != "visitors" || r.URL.Query().Get("period") != "7d" || r.URL.Query().Get("label") != "My Site" {
			t.Errorf("query = %v", r.URL.Query())
		}
		if r.Header.Get("Accept") != "image/svg+xml" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		_, _ = io.WriteString(w, "<svg/>")
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	body, err := c.GetBadge(context.Background(), "site-1", &client.GetBadgeParams{
		Metric: client.BadgeMetricVisitors,
		Period: client.BadgePeriod7d,
		Label:  "My Site",
		Token:  "trickle_ro_badge",
	})
	if err != nil {
		t.Fatalf("GetBadge: %v", err)
	}
	defer body.Close()
	svg, _ := io.ReadAll(body)
	if string(svg) != "<svg/>" {
		t.Errorf("body = %q", string(svg))
	}
	got := <-gotCh
	if got.path != "/badge/site-1.svg" || got.token != "trickle_ro_badge" || got.auth != "" {
		t.Errorf("path=%q token=%q auth=%q", got.path, got.token, got.auth)
	}
}

func TestContextCancelAndTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ListWebsites(ctx); err == nil || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled request error = %v, want context.Canceled", err)
	}

	tctx, tcancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer tcancel()
	start := time.Now()
	if _, err := c.GetWebsite(tctx, "site-1"); err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("timed out request error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("timeout took %v", elapsed)
	}
}

func TestEndpointCoverage(t *testing.T) {
	type captured struct {
		method string
		path   string
		query  string
		accept string
		auth   string
	}
	reqCh := make(chan captured, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCh <- captured{
			method: r.Method,
			path:   r.URL.Path,
			query:  r.URL.RawQuery,
			accept: r.Header.Get("Accept"),
			auth:   r.Header.Get("Authorization"),
		}
		if r.Header.Get("Accept") == "application/json" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "{}")
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, client.WithToken(testToken))

	cases := []struct {
		name   string
		path   string
		accept string
		query  string
		call   func(context.Context) error
	}{
		{"listWebsites", "/api/websites", "application/json", "", func(ctx context.Context) error {
			_, err := c.ListWebsites(ctx)
			return err
		}},
		{"getWebsite", "/api/websites/site-1", "application/json", "", func(ctx context.Context) error {
			_, err := c.GetWebsite(ctx, "site-1")
			return err
		}},
		{"getStats", "/api/websites/site-1/stats", "application/json", "", func(ctx context.Context) error {
			_, err := c.GetStats(ctx, "site-1", nil)
			return err
		}},
		{"getOverview", "/api/websites/site-1/overview", "application/json", "", func(ctx context.Context) error {
			_, err := c.GetOverview(ctx, "site-1", nil)
			return err
		}},
		{"getPageviews", "/api/websites/site-1/pageviews", "application/json", "", func(ctx context.Context) error {
			_, err := c.GetPageviews(ctx, "site-1", nil)
			return err
		}},
		{"getMetrics", "/api/websites/site-1/metrics", "application/json", "type=path", func(ctx context.Context) error {
			_, err := c.GetMetrics(ctx, "site-1", client.MetricTypePath, nil)
			return err
		}},
		{"getVitals", "/api/websites/site-1/vitals", "application/json", "", func(ctx context.Context) error {
			_, err := c.GetVitals(ctx, "site-1", nil)
			return err
		}},
		{"getAITraffic", "/api/websites/site-1/ai", "application/json", "", func(ctx context.Context) error {
			_, err := c.GetAITraffic(ctx, "site-1", nil)
			return err
		}},
		{"listEvents", "/api/websites/site-1/events", "application/json", "", func(ctx context.Context) error {
			_, err := c.ListEvents(ctx, "site-1", nil)
			return err
		}},
		{"listSessions", "/api/websites/site-1/sessions", "application/json", "", func(ctx context.Context) error {
			_, err := c.ListSessions(ctx, "site-1", nil)
			return err
		}},
		{"getSession", "/api/websites/site-1/sessions/sess-1", "application/json", "", func(ctx context.Context) error {
			_, err := c.GetSession(ctx, "site-1", "sess-1")
			return err
		}},
		{"getVisitorProfile", "/api/websites/site-1/visitors", "application/json", "distinctId=user-1", func(ctx context.Context) error {
			_, err := c.GetVisitorProfile(ctx, "site-1", "user-1", nil)
			return err
		}},
		{"getRealtime", "/api/websites/site-1/realtime", "application/json", "", func(ctx context.Context) error {
			_, err := c.GetRealtime(ctx, "site-1", nil)
			return err
		}},
		{"streamRealtime", "/api/websites/site-1/realtime/stream", "text/event-stream", "", func(ctx context.Context) error {
			body, err := c.StreamRealtime(ctx, "site-1", nil)
			if err != nil {
				return err
			}
			defer body.Close()
			_, err = io.Copy(io.Discard, body)
			return err
		}},
		{"listEventProperties", "/api/websites/site-1/properties", "application/json", "event=signup", func(ctx context.Context) error {
			_, err := c.ListEventProperties(ctx, "site-1", "signup", nil)
			return err
		}},
		{"getPropertyAnalysis", "/api/websites/site-1/properties/analysis", "application/json", "event=signup&key=plan", func(ctx context.Context) error {
			_, err := c.GetPropertyAnalysis(ctx, "site-1", "signup", "plan", nil)
			return err
		}},
		{"exportEvents", "/api/websites/site-1/export", "text/csv", "", func(ctx context.Context) error {
			body, err := c.ExportEvents(ctx, "site-1", nil)
			if err != nil {
				return err
			}
			defer body.Close()
			_, err = io.Copy(io.Discard, body)
			return err
		}},
		{"exportAggregate", "/api/websites/site-1/export/aggregate", "text/csv", "report=overview", func(ctx context.Context) error {
			body, err := c.ExportAggregate(ctx, "site-1", client.AggregateReportOverview, nil)
			if err != nil {
				return err
			}
			defer body.Close()
			_, err = io.Copy(io.Discard, body)
			return err
		}},
		{"listAnnotations", "/api/websites/site-1/annotations", "application/json", "", func(ctx context.Context) error {
			_, err := c.ListAnnotations(ctx, "site-1", nil)
			return err
		}},
		{"listErrors", "/api/websites/site-1/errors", "application/json", "", func(ctx context.Context) error {
			_, err := c.ListErrors(ctx, "site-1", nil)
			return err
		}},
		{"getErrorDetail", "/api/websites/site-1/errors/fp-1", "application/json", "", func(ctx context.Context) error {
			_, err := c.GetErrorDetail(ctx, "site-1", "fp-1", nil)
			return err
		}},
		{"getBadge", "/badge/site-1.svg", "image/svg+xml", "", func(ctx context.Context) error {
			body, err := c.GetBadge(ctx, "site-1", nil)
			if err != nil {
				return err
			}
			defer body.Close()
			_, err = io.Copy(io.Discard, body)
			return err
		}},
	}
	if len(cases) != 22 {
		t.Fatalf("endpoint table has %d cases, want 22", len(cases))
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(context.Background()); err != nil {
				t.Fatalf("call failed: %v", err)
			}
			got := <-reqCh
			if got.method != http.MethodGet {
				t.Errorf("method = %q", got.method)
			}
			if got.path != tc.path {
				t.Errorf("path = %q, want %q", got.path, tc.path)
			}
			if got.accept != tc.accept {
				t.Errorf("Accept = %q, want %q", got.accept, tc.accept)
			}
			if got.auth != "Bearer "+testToken {
				t.Errorf("Authorization = %q", got.auth)
			}
			if got.query != tc.query {
				t.Errorf("query = %q, want %q", got.query, tc.query)
			}
		})
	}
}

func TestClickIDContract(t *testing.T) {
	event := client.EventRecord{
		Gclid: "g", Fbclid: "f", Msclkid: "m", Ttclid: "t", LiFatID: "l", Twclid: "w",
	}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{"gclid", "fbclid", "msclkid", "ttclid", "li_fat_id", "twclid"} {
		if !bytes.Contains(raw, []byte(`"`+key+`"`)) {
			t.Errorf("EventRecord JSON missing %q: %s", key, raw)
		}
	}
	metrics := map[string]client.MetricType{
		"gclid": client.MetricTypeGclid, "fbclid": client.MetricTypeFbclid, "msclkid": client.MetricTypeMsclkid,
		"ttclid": client.MetricTypeTtclid, "li_fat_id": client.MetricTypeLiFatID, "twclid": client.MetricTypeTwclid,
	}
	for value, got := range metrics {
		if string(got) != value {
			t.Errorf("metric %q = %q", value, got)
		}
	}
	filters := map[string]client.FilterField{
		"gclid": client.FilterFieldGclid, "fbclid": client.FilterFieldFbclid, "msclkid": client.FilterFieldMsclkid,
		"ttclid": client.FilterFieldTtclid, "li_fat_id": client.FilterFieldLiFatID, "twclid": client.FilterFieldTwclid,
	}
	for value, got := range filters {
		if string(got) != value {
			t.Errorf("filter %q = %q", value, got)
		}
	}
	if got := client.MetricType("prop.plan"); got == "" {
		t.Error("custom property metric type should be representable")
	}
}
