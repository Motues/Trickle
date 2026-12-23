package httpapi

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/analytics"
)

func TestTimeoutsForRoutes(t *testing.T) {
	srv := &Server{ioTimeouts: defaultIOTimeouts()}

	cases := []struct {
		path      string
		wantRead  time.Duration
		wantWrite time.Duration
	}{
		{"/api/websites/abc/stats", 15 * time.Second, 20 * time.Second},
		{"/api/settings/geoip/local/upload", 30 * time.Minute, 30 * time.Minute},
		{"/api/websites/abc/export", 15 * time.Second, 30 * time.Minute},
		{"/api/settings/geoip/local/uploadx", 15 * time.Second, 20 * time.Second},
		{"/api/websites/abc/exports", 15 * time.Second, 20 * time.Second},
	}
	for _, tc := range cases {
		read, write := srv.timeoutsFor(tc.path)
		if read != tc.wantRead || write != tc.wantWrite {
			t.Errorf("timeoutsFor(%q) = (%v, %v), want (%v, %v)",
				tc.path, read, write, tc.wantRead, tc.wantWrite)
		}
	}
}

func TestRequestDeadlinesPerRoute(t *testing.T) {
	srv := &Server{ioTimeouts: ioTimeouts{
		DefaultRead:  80 * time.Millisecond,
		DefaultWrite: 80 * time.Millisecond,
		UploadRead:   2 * time.Second,
		UploadWrite:  2 * time.Second,
		ExportRead:   80 * time.Millisecond,
		ExportWrite:  2 * time.Second,
	}}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusRequestTimeout)
				_, _ = w.Write([]byte("read failed"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("got:" + string(body)))
			return
		}
		// Simulate a slow handler that only starts writing after the default
		// write deadline has passed.
		if r.Header.Get("X-Slow") == "1" || strings.HasSuffix(r.URL.Path, "/export") {
			time.Sleep(200 * time.Millisecond)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	ts := httptest.NewServer(srv.requestDeadlines(handler))
	t.Cleanup(ts.Close)

	// Fast default route succeeds.
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(ts.URL + "/api/websites/abc/stats")
	if err != nil {
		t.Fatalf("fast default request: %v", err)
	}
	_ = resp.Body.Close()

	// Default route exceeds the short write deadline.
	slowReq, err := http.NewRequest(http.MethodGet, ts.URL+"/api/websites/abc/stats", nil)
	if err != nil {
		t.Fatalf("new slow request: %v", err)
	}
	slowReq.Header.Set("X-Slow", "1")
	resp, err = client.Do(slowReq)
	if err == nil {
		_, bodyErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if bodyErr == nil {
			t.Fatal("default route slow write unexpectedly completed")
		}
	}

	// Export route gets the extended write budget.
	resp, err = client.Get(ts.URL + "/api/websites/abc/export")
	if err != nil {
		t.Fatalf("slow export request: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("slow export = status %d body %q err %v", resp.StatusCode, body, err)
	}

	// A slow request body succeeds on the upload route (extended read deadline)
	// but fails on a normal route (short read deadline).
	slowUpload := slowBodyPost(t, ts.Listener.Addr().String(), "/api/settings/geoip/local/upload", 200*time.Millisecond, "hello")
	if !strings.HasPrefix(slowUpload, "HTTP/1.1 200") || !strings.Contains(slowUpload, "got:hello") {
		t.Fatalf("slow upload response = %q", slowUpload)
	}
	slowDefault := slowBodyPost(t, ts.Listener.Addr().String(), "/api/websites/abc/stats", 200*time.Millisecond, "hello")
	if strings.HasPrefix(slowDefault, "HTTP/1.1 200") {
		t.Fatalf("slow default route unexpectedly succeeded: %q", slowDefault)
	}
}

// slowBodyPost sends the headers immediately and the body after delay, like a
// client on a slow link.
func slowBodyPost(t *testing.T, addr, path string, delay time.Duration, body string) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	req := "POST " + path + " HTTP/1.1\r\nHost: test\r\nContent-Length: " +
		itoa(len(body)) + "\r\nContent-Type: text/plain\r\nConnection: close\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatalf("write headers: %v", err)
	}
	time.Sleep(delay)
	_, _ = conn.Write([]byte(body))

	var b strings.Builder
	reader := bufio.NewReader(conn)
	for {
		line, err := reader.ReadString('\n')
		b.WriteString(line)
		if err != nil {
			break
		}
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestExportRejectsInvalidRequestsBeforeHeaders(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now().Add(-3 * time.Hour)

	// Range longer than five years is rejected by q.normalized(), which used to
	// happen after the CSV headers were already written.
	start := base.Add(-6 * 365 * 24 * time.Hour)
	status, header, body := doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/export?"+queryRange(start, base), nil, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("long range status = %d, body = %s", status, body)
	}
	if strings.Contains(header.Get("Content-Type"), "text/csv") {
		t.Fatalf("long range returned CSV content type: %q", header.Get("Content-Type"))
	}

	// Unknown export type must also be a 400 JSON error.
	status, header, body = doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/export?type=bogus&"+queryRange(base, base.Add(time.Hour)), nil, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("bad type status = %d, body = %s", status, body)
	}
	if strings.Contains(header.Get("Content-Type"), "text/csv") {
		t.Fatalf("bad type returned CSV content type: %q", header.Get("Content-Type"))
	}

	// Invalid filter is validated before headers too.
	status, _, body = doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/export?filter=nope:eq:x&"+queryRange(base, base.Add(time.Hour)), nil, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("bad filter status = %d, body = %s", status, body)
	}
}

func TestExportValidStreamsCSV(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now()
	s.seedDashboard(t, base)

	status, header, body := doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/export?"+queryRange(base.Add(-3*time.Hour), base.Add(time.Minute)), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("export status = %d, body = %s", status, body)
	}
	if !strings.HasPrefix(header.Get("Content-Type"), "text/csv") {
		t.Fatalf("content type = %q", header.Get("Content-Type"))
	}
	if !strings.Contains(string(body), "created_at,date,url_path") {
		t.Fatalf("missing csv header: %s", body)
	}
}

func TestExportMidStreamErrorAbortsConnection(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now()
	s.seedDashboard(t, base)

	s.srv.exportStream = func(w io.Writer, _ *analytics.ExportPlan) error {
		_, _ = w.Write([]byte("partial-csv-body"))
		return errors.New("simulated database failure")
	}

	req, err := http.NewRequest(http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/export?"+queryRange(base.Add(-3*time.Hour), base.Add(time.Minute)), nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		_, err = io.ReadAll(resp.Body)
	}
	if err == nil {
		t.Fatal("expected the truncated export connection to be aborted")
	}
}
