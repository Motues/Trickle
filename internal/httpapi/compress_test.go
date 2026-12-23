package httpapi

import (
	"bytes"
	"compress/gzip"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/tracker"
)

func gunzip(t *testing.T, body []byte) []byte {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer reader.Close()
	plain, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	return plain
}

func hasVary(header http.Header, token string) bool {
	for _, value := range header.Values("Vary") {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func TestAcceptsGzip(t *testing.T) {
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"gzip", true},
		{"GZIP", true},
		{"gzip, deflate", true},
		{"deflate, gzip;q=0.5", true},
		{"x-gzip", true},
		{"gzip;q=1.0", true},
		{"gzip;q=0.001", true},
		{"gzip;q=0", false},
		{"gzip; q=0.000", false},
		{"gzip;q=0, *;q=1", false},
		{"gzip;q=bogus", false},
		{"*", true},
		{"*;q=0", false},
		{"br", false},
		{"identity", false},
	}
	for _, tc := range cases {
		if got := acceptsGzip(tc.header); got != tc.want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestIsCompressibleContentType(t *testing.T) {
	cases := []struct {
		contentType string
		want        bool
	}{
		{"text/html; charset=utf-8", true},
		{"text/css", true},
		{"text/javascript; charset=utf-8", true},
		{"text/csv; charset=utf-8", true},
		{"text/plain", true},
		{"application/javascript; charset=utf-8", true},
		{"application/json; charset=utf-8", true},
		{"application/problem+json", true},
		{"image/svg+xml", true},
		{"text/event-stream", false},
		{"image/png", false},
		{"image/jpeg", false},
		{"image/webp", false},
		{"font/woff2", false},
		{"application/octet-stream", false},
		{"application/gzip", false},
		{"application/pdf", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isCompressibleContentType(tc.contentType); got != tc.want {
			t.Errorf("isCompressibleContentType(%q) = %v, want %v", tc.contentType, got, tc.want)
		}
	}
}

func TestCompressionCompressesJSONAPI(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now().Truncate(time.Hour)
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-24*time.Hour), base.Add(time.Minute))
	path := "/api/websites/" + s.site.ID + "/overview?" + rng + "&unit=hour&compare=prev"

	status, gzipHeader, gzipBody := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil,
		map[string]string{"Accept-Encoding": "gzip"})
	if status != http.StatusOK {
		t.Fatalf("gzip overview = %d, body = %s", status, gzipBody)
	}
	if got := gzipHeader.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("content-encoding = %q, want gzip", got)
	}
	if !hasVary(gzipHeader, "Accept-Encoding") {
		t.Fatalf("Vary = %q, want Accept-Encoding", gzipHeader.Values("Vary"))
	}
	if got := gzipHeader.Get("Content-Length"); got != "" && got != strconv.Itoa(len(gzipBody)) {
		t.Errorf("content-length = %q, body length = %d", got, len(gzipBody))
	}
	plain := gunzip(t, gzipBody)

	_, identityHeader, identityBody := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil,
		map[string]string{"Accept-Encoding": "identity"})
	if got := identityHeader.Get("Content-Encoding"); got != "" {
		t.Errorf("identity content-encoding = %q, want none", got)
	}
	if !hasVary(identityHeader, "Accept-Encoding") {
		t.Errorf("identity Vary = %q, want Accept-Encoding", identityHeader.Values("Vary"))
	}
	if !bytes.Equal(plain, identityBody) {
		t.Fatalf("decompressed body differs from identity response")
	}
	if len(gzipBody) >= len(identityBody) {
		t.Fatalf("compressed length %d >= identity length %d", len(gzipBody), len(identityBody))
	}

	// gzip;q=0 opts out even when the client lists other encodings.
	_, q0Header, q0Body := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil,
		map[string]string{"Accept-Encoding": "gzip;q=0, identity"})
	if got := q0Header.Get("Content-Encoding"); got != "" {
		t.Errorf("q=0 content-encoding = %q, want none", got)
	}
	if !bytes.Equal(q0Body, identityBody) {
		t.Fatalf("q=0 body is not the identity payload")
	}
}

func TestCompressionDropsStaleContentLength(t *testing.T) {
	srv := &Server{}
	payload := bytes.Repeat([]byte(`{"key":"value"}`), 120)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	})
	ts := httptest.NewServer(srv.compress(handler))
	defer ts.Close()

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/data", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("content-encoding = %q", resp.Header.Get("Content-Encoding"))
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" && cl != strconv.Itoa(len(raw)) {
		t.Fatalf("content-length = %q, compressed body = %d bytes", cl, len(raw))
	}
	if !bytes.Equal(gunzip(t, raw), payload) {
		t.Fatalf("decompressed body mismatch")
	}
}

func TestCompressionSkipsPreEncodedResponses(t *testing.T) {
	srv := &Server{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Encoding", "br")
		_, _ = w.Write([]byte("already-encoded"))
	})
	ts := httptest.NewServer(srv.compress(handler))
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/encoded", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if resp.Header.Get("Content-Encoding") != "br" {
		t.Fatalf("content-encoding = %q, want br", resp.Header.Get("Content-Encoding"))
	}
	if string(body) != "already-encoded" {
		t.Fatalf("body = %q, want unchanged", body)
	}
}

func TestCompressionSPAAndBinaryAssets(t *testing.T) {
	webFS := fstest.MapFS{
		"index.html":        {Data: []byte(strings.Repeat("<!doctype html><div id=app>hello</div>", 40))},
		"assets/app-abc.js": {Data: []byte(strings.Repeat("console.log('trickle')", 60))},
		"favicon.svg":       {Data: []byte(strings.Repeat("<svg xmlns='http://www.w3.org/2000/svg'></svg>", 30))},
		"logo.png":          {Data: []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")},
	}
	srv := &Server{web: webFS}
	ts := httptest.NewServer(srv.compress(http.HandlerFunc(srv.serveSPA)))
	defer ts.Close()

	cases := []struct {
		path        string
		accept      string
		compressed  bool
		contentType string
		cache       string
		want        string
	}{
		{"/", "gzip", true, "text/html", "no-cache", "id=app"},
		{"/assets/app-abc.js", "gzip", true, "text/javascript", "immutable", "trickle"},
		{"/favicon.svg", "gzip", true, "image/svg+xml", "no-cache", "<svg"},
		{"/logo.png", "gzip", false, "image/png", "no-cache", "PNG"},
		{"/", "identity", false, "text/html", "no-cache", "id=app"},
	}
	for _, tc := range cases {
		t.Run(tc.path+" "+tc.accept, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, ts.URL+tc.path, nil)
			req.Header.Set("Accept-Encoding", tc.accept)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("GET: %v", err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			if got := resp.Header.Get("Content-Type"); !strings.Contains(got, tc.contentType) {
				t.Errorf("content-type = %q, want %q", got, tc.contentType)
			}
			if got := resp.Header.Get("Cache-Control"); !strings.Contains(got, tc.cache) {
				t.Errorf("cache-control = %q, want %q", got, tc.cache)
			}
			encoding := resp.Header.Get("Content-Encoding")
			if tc.compressed {
				if encoding != "gzip" {
					t.Fatalf("content-encoding = %q, want gzip", encoding)
				}
				if !hasVary(resp.Header, "Accept-Encoding") {
					t.Errorf("Vary = %q, want Accept-Encoding", resp.Header.Values("Vary"))
				}
				if len(body) >= len(gunzip(t, body)) {
					t.Errorf("compressed body is not smaller")
				}
				body = gunzip(t, body)
			} else {
				if encoding != "" {
					t.Errorf("content-encoding = %q, want none", encoding)
				}
				if tc.contentType == "image/png" && hasVary(resp.Header, "Accept-Encoding") {
					t.Errorf("binary asset should not advertise Accept-Encoding negotiation")
				}
				if tc.accept == "identity" && !hasVary(resp.Header, "Accept-Encoding") {
					t.Errorf("identity text response missing Vary: Accept-Encoding")
				}
			}
			if !bytes.Contains(body, []byte(tc.want)) {
				t.Errorf("body does not contain %q", tc.want)
			}
		})
	}

	// HEAD returns no body but the same cache metadata.
	req, _ := http.NewRequest(http.MethodHead, ts.URL+"/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HEAD: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read HEAD body: %v", err)
	}
	if resp.StatusCode != http.StatusOK || len(body) != 0 {
		t.Fatalf("HEAD status = %d, body = %q", resp.StatusCode, body)
	}
	if !hasVary(resp.Header, "Accept-Encoding") {
		t.Errorf("HEAD Vary = %q, want Accept-Encoding", resp.Header.Values("Vary"))
	}
	if got := resp.Header.Get("Cache-Control"); !strings.Contains(got, "no-cache") {
		t.Errorf("HEAD cache-control = %q", got)
	}
}

func TestScriptGzipETagAndConditionalRequests(t *testing.T) {
	s := newTestServer(t)
	url := s.ts.URL + "/script.js"

	status, identityHeader, identityBody := doJSON(t, http.MethodGet, url, nil,
		map[string]string{"Accept-Encoding": "identity"})
	if status != http.StatusOK {
		t.Fatalf("identity status = %d", status)
	}
	if got := identityHeader.Get("Content-Encoding"); got != "" {
		t.Fatalf("identity content-encoding = %q", got)
	}
	if !hasVary(identityHeader, "Accept-Encoding") {
		t.Fatalf("identity Vary = %q", identityHeader.Values("Vary"))
	}
	if !bytes.Equal(identityBody, tracker.Script) {
		t.Fatalf("identity body differs from tracker.Script")
	}
	identityETag := identityHeader.Get("ETag")
	if identityETag == "" {
		t.Fatal("missing identity ETag")
	}
	if got := identityHeader.Get("Content-Length"); got != strconv.Itoa(len(tracker.Script)) {
		t.Errorf("identity content-length = %q, want %d", got, len(tracker.Script))
	}

	status, gzipHeader, gzipBody := doJSON(t, http.MethodGet, url, nil,
		map[string]string{"Accept-Encoding": "gzip"})
	if status != http.StatusOK {
		t.Fatalf("gzip status = %d", status)
	}
	if got := gzipHeader.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("gzip content-encoding = %q", got)
	}
	if !hasVary(gzipHeader, "Accept-Encoding") {
		t.Fatalf("gzip Vary = %q", gzipHeader.Values("Vary"))
	}
	gzipETag := gzipHeader.Get("ETag")
	if gzipETag == "" || gzipETag == identityETag {
		t.Fatalf("gzip ETag = %q, identity ETag = %q; the variants need distinct tags", gzipETag, identityETag)
	}
	if got := gzipHeader.Get("Content-Length"); got != strconv.Itoa(len(gzipBody)) {
		t.Errorf("gzip content-length = %q, want %d", got, len(gzipBody))
	}
	if len(gzipBody) >= len(tracker.Script) {
		t.Fatalf("gzip script %d bytes is not smaller than %d", len(gzipBody), len(tracker.Script))
	}
	if !bytes.Equal(gunzip(t, gzipBody), tracker.Script) {
		t.Fatalf("decompressed script differs from tracker.Script")
	}

	conditional := []struct {
		name         string
		accept       string
		ifNoneMatch  string
		wantStatus   int
		wantETag     string
		wantEncoding string
		wantBody     bool
	}{
		{"identity 304", "identity", identityETag, http.StatusNotModified, identityETag, "", false},
		{"gzip 304", "gzip", gzipETag, http.StatusNotModified, gzipETag, "", false},
		{"weak gzip tag", "gzip", "W/" + gzipETag, http.StatusNotModified, gzipETag, "", false},
		{"tag list", "identity", `"other", ` + identityETag, http.StatusNotModified, identityETag, "", false},
		{"wildcard", "identity", "*", http.StatusNotModified, identityETag, "", false},
		{"variant mismatch", "gzip", identityETag, http.StatusOK, gzipETag, "gzip", true},
	}
	for _, tc := range conditional {
		t.Run(tc.name, func(t *testing.T) {
			status, header, body := doJSON(t, http.MethodGet, url, nil, map[string]string{
				"Accept-Encoding": tc.accept,
				"If-None-Match":   tc.ifNoneMatch,
			})
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d", status, tc.wantStatus)
			}
			if got := header.Get("ETag"); got != tc.wantETag {
				t.Errorf("ETag = %q, want %q", got, tc.wantETag)
			}
			if got := header.Get("Content-Encoding"); got != tc.wantEncoding {
				t.Errorf("content-encoding = %q, want %q", got, tc.wantEncoding)
			}
			if tc.wantStatus == http.StatusNotModified {
				if len(body) != 0 {
					t.Errorf("304 body = %d bytes, want empty", len(body))
				}
				if got := header.Get("Content-Length"); got != "" {
					t.Errorf("304 content-length = %q, want none", got)
				}
				return
			}
			if tc.wantBody && !bytes.Equal(gunzip(t, body), tracker.Script) {
				t.Errorf("200 body does not decompress to tracker.Script")
			}
		})
	}

	// HEAD mirrors the selected representation's headers without a body.
	headCases := []struct {
		name         string
		accept       string
		ifNoneMatch  string
		wantStatus   int
		wantETag     string
		wantEncoding string
		wantLength   int
	}{
		{"identity", "identity", "", http.StatusOK, identityETag, "", len(tracker.Script)},
		{"gzip", "gzip", "", http.StatusOK, gzipETag, "gzip", len(gzipBody)},
		{"gzip 304", "gzip", gzipETag, http.StatusNotModified, gzipETag, "", 0},
	}
	for _, tc := range headCases {
		t.Run("HEAD "+tc.name, func(t *testing.T) {
			headers := map[string]string{"Accept-Encoding": tc.accept}
			if tc.ifNoneMatch != "" {
				headers["If-None-Match"] = tc.ifNoneMatch
			}
			status, header, body := doJSON(t, http.MethodHead, url, nil, headers)
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d", status, tc.wantStatus)
			}
			if len(body) != 0 {
				t.Errorf("HEAD body = %d bytes, want empty", len(body))
			}
			if got := header.Get("ETag"); got != tc.wantETag {
				t.Errorf("ETag = %q, want %q", got, tc.wantETag)
			}
			if got := header.Get("Content-Encoding"); got != tc.wantEncoding {
				t.Errorf("content-encoding = %q, want %q", got, tc.wantEncoding)
			}
			if tc.wantLength > 0 {
				if got := header.Get("Content-Length"); got != strconv.Itoa(tc.wantLength) {
					t.Errorf("content-length = %q, want %d", got, tc.wantLength)
				}
			}
		})
	}
}

func TestExportCSVStreamsGzip(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now()
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-3*time.Hour), base.Add(time.Minute))
	path := "/api/websites/" + s.site.ID + "/export?" + rng

	status, gzipHeader, gzipBody := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil,
		map[string]string{"Accept-Encoding": "gzip"})
	if status != http.StatusOK {
		t.Fatalf("gzip export = %d, body = %s", status, gzipBody)
	}
	if got := gzipHeader.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("export content-encoding = %q, want gzip", got)
	}
	if got := gzipHeader.Get("Content-Type"); !strings.Contains(got, "text/csv") {
		t.Fatalf("export content-type = %q", got)
	}
	if !hasVary(gzipHeader, "Accept-Encoding") {
		t.Fatalf("export Vary = %q", gzipHeader.Values("Vary"))
	}
	if got := gzipHeader.Get("Cache-Control"); got != "no-store" {
		t.Errorf("export cache-control = %q, want no-store", got)
	}
	plain := gunzip(t, gzipBody)
	if !strings.Contains(string(plain), "created_at,date,url_path") {
		t.Fatalf("decompressed export missing header: %s", plain)
	}
	if lines := strings.Count(strings.TrimSpace(string(plain)), "\n") + 1; lines != 5 {
		t.Fatalf("export lines = %d, want 5 (header + 4)", lines)
	}

	status, identityHeader, identityBody := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil,
		map[string]string{"Accept-Encoding": "identity"})
	if status != http.StatusOK {
		t.Fatalf("identity export = %d", status)
	}
	if got := identityHeader.Get("Content-Encoding"); got != "" {
		t.Errorf("identity export content-encoding = %q, want none", got)
	}
	if !bytes.Equal(plain, identityBody) {
		t.Fatalf("compressed export differs from identity export")
	}
	if len(gzipBody) >= len(identityBody) {
		t.Errorf("compressed export %d bytes is not smaller than %d", len(gzipBody), len(identityBody))
	}
}

func TestCompressionWorksWithDeadlinesFlushAndAccessLog(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv := &Server{cfg: config.Config{}, log: logger, ioTimeouts: defaultIOTimeouts()}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		if err := controller.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Errorf("SetWriteDeadline through compression middleware: %v", err)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello streaming"))
		if err := controller.Flush(); err != nil {
			t.Errorf("Flush through compression middleware: %v", err)
		}
	})
	ts := httptest.NewServer(srv.securityHeaders(srv.requestDeadlines(srv.accessLog(srv.compress(handler)))))
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/stream", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("content-encoding = %q", resp.Header.Get("Content-Encoding"))
	}
	if got := string(gunzip(t, raw)); got != "hello streaming" {
		t.Fatalf("body = %q, want hello streaming", got)
	}
	if !strings.Contains(logs.String(), "msg=http") || !strings.Contains(logs.String(), "status=200") {
		t.Fatalf("access log lost the status through compression: %s", logs.String())
	}
}

func TestCompressionKeepsAccessLogStatusOnErrors(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := newTestServerLogging(t, nil, logger)

	status, header, body := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites/missing", nil,
		map[string]string{"Accept-Encoding": "gzip"})
	if status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", status)
	}
	if header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("error response content-encoding = %q, want gzip", header.Get("Content-Encoding"))
	}
	if !strings.Contains(string(gunzip(t, body)), "unauthorized") {
		t.Fatalf("error body = %s", body)
	}
	if !strings.Contains(logs.String(), "status=401") {
		t.Fatalf("access log missing status=401: %s", logs.String())
	}
}
