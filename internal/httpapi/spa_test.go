package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestServeSPA(t *testing.T) {
	webFS := fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html><div id=app></div>")},
		"assets/app-abc.js": {Data: []byte("console.log('trickle')")},
		"favicon.svg":       {Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>")},
	}
	s := &Server{web: webFS}

	tests := []struct {
		path        string
		status      int
		contentType string
		body        string
		cache       string
	}{
		{"/", http.StatusOK, "text/html", "id=app", "no-cache"},
		{"/index.html", http.StatusOK, "text/html", "id=app", "no-cache"},
		{"/assets/app-abc.js", http.StatusOK, "text/javascript", "trickle", "immutable"},
		{"/favicon.svg", http.StatusOK, "image/svg+xml", "<svg", "no-cache"},
		{"/websites/some-id", http.StatusOK, "text/html", "id=app", "no-cache"},
		{"/missing.png", http.StatusNotFound, "application/json", "not found", ""},
	}

	for _, tc := range tests {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		s.serveSPA(rec, req)

		if rec.Code != tc.status {
			t.Errorf("GET %s = %d, want %d", tc.path, rec.Code, tc.status)
			continue
		}
		if got := rec.Header().Get("Content-Type"); !strings.Contains(got, tc.contentType) {
			t.Errorf("GET %s content-type = %q, want %q", tc.path, got, tc.contentType)
		}
		if tc.body != "" && !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("GET %s body = %q, want %q", tc.path, rec.Body.String(), tc.body)
		}
		if tc.cache != "" && !strings.Contains(rec.Header().Get("Cache-Control"), tc.cache) {
			t.Errorf("GET %s cache = %q, want %q", tc.path, rec.Header().Get("Cache-Control"), tc.cache)
		}
	}
}

func TestServeSPAWithoutAssets(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.serveSPA(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "not built") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestSPARejectsWrites(t *testing.T) {
	s := &Server{web: fstest.MapFS{"index.html": {Data: []byte("app")}}}
	rec := httptest.NewRecorder()
	s.serveSPA(rec, httptest.NewRequest(http.MethodPost, "/", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("allow = %q", rec.Header().Get("Allow"))
	}
}

func TestRootWithoutBuildIsJSON404(t *testing.T) {
	s := newTestServer(t)
	status, _, body := doJSON(t, http.MethodGet, s.ts.URL+"/", nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", status)
	}
	if !strings.Contains(string(body), "dashboard assets are not built") {
		t.Fatalf("body = %s", body)
	}
}
