package httpapi

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func parseAggregateHTTPCSV(t *testing.T, raw []byte) [][]string {
	t.Helper()
	if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("response is missing the UTF-8 BOM: %q", raw[:min(len(raw), 32)])
	}
	body := strings.TrimPrefix(string(raw), "\uFEFF")
	records, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV response: %v", err)
	}
	return records
}

func TestAggregateExportOverviewResponse(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now()
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-3*time.Hour), base.Add(time.Minute))

	uri := "/api/websites/" + s.site.ID + "/export/aggregate?report=overview&compare=prev&" + rng
	status, header, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+uri, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("overview export status = %d, body = %s", status, body)
	}
	if got := header.Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/csv; charset=utf-8", got)
	}
	wantCD := `attachment; filename="trickle-` + s.site.ID[:8] + `-overview.csv"`
	if got := header.Get("Content-Disposition"); got != wantCD {
		t.Errorf("Content-Disposition = %q, want %q", got, wantCD)
	}
	if got := header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if _, ok := s.srv.cache.get(uri); ok {
		t.Error("aggregate export response was stored in the response cache")
	}

	rows := parseAggregateHTTPCSV(t, body)
	wantHeader := []string{"section", "key", "value", "count", "visitors", "previous", "change", "unit"}
	if len(rows) == 0 || !reflect.DeepEqual(rows[0], wantHeader) {
		t.Fatalf("header = %v, want %v", rows[0], wantHeader)
	}
	wantKPI := [][]string{
		{"kpi", "pageviews", "3", "", "", "0", "", "count"},
		{"kpi", "visitors", "2", "", "", "0", "", "count"},
		{"kpi", "visits", "2", "", "", "0", "", "count"},
		{"kpi", "bounceRate", "0.5000", "", "", "", "", "ratio"},
		{"kpi", "avgDuration", "1800.0000", "", "", "", "", "seconds"},
	}
	if len(rows) < 6 {
		t.Fatalf("rows = %d, want at least header + 5 KPI rows", len(rows))
	}
	for i, want := range wantKPI {
		if !reflect.DeepEqual(rows[i+1], want) {
			t.Errorf("KPI row %d = %v, want %v", i, rows[i+1], want)
		}
	}
	var pathRows [][]string
	for _, row := range rows[6:] {
		if row[0] != "dimension" {
			t.Errorf("unexpected section %q in row %v", row[0], row)
		}
		if row[1] == "path" {
			pathRows = append(pathRows, row)
		}
	}
	wantPaths := [][]string{
		{"dimension", "path", "/", "2", "2", "", "", ""},
		{"dimension", "path", "/about", "1", "1", "", "", ""},
	}
	if !reflect.DeepEqual(pathRows, wantPaths) {
		t.Errorf("path rows = %v, want %v", pathRows, wantPaths)
	}
}

func TestAggregateExportMetricsResponseIgnoresPagination(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now()
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-3*time.Hour), base.Add(time.Minute))

	uri := "/api/websites/" + s.site.ID + "/export/aggregate?report=metrics&type=path&limit=1&offset=1&" + rng
	status, header, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+uri, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("metrics export status = %d, body = %s", status, body)
	}
	if got := header.Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	wantCD := `attachment; filename="trickle-` + s.site.ID[:8] + `-metrics.csv"`
	if got := header.Get("Content-Disposition"); got != wantCD {
		t.Errorf("Content-Disposition = %q, want %q", got, wantCD)
	}
	if got := header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}

	rows := parseAggregateHTTPCSV(t, body)
	want := [][]string{
		{"dimension", "value", "count", "visitors"},
		{"path", "/", "2", "2"},
		{"path", "/about", "1", "1"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("metrics rows = %v, want %v (limit/offset must be ignored)", rows, want)
	}
}

func TestAggregateExportReadOnlyTokenAndHead(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now()
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-3*time.Hour), base.Add(time.Minute))

	token := createTokenHTTP(t, s, client, map[string]any{"name": "Export reader", "websiteId": s.site.ID})
	reader := &http.Client{}

	uri := "/api/websites/" + s.site.ID + "/export/aggregate?report=overview&" + rng
	status, header, body := doClientJSON(t, reader, http.MethodGet, s.ts.URL+uri, nil, bearerHeaders(token.Token))
	if status != http.StatusOK {
		t.Fatalf("read-only token export status = %d, body = %s", status, body)
	}
	if !strings.HasPrefix(header.Get("Content-Type"), "text/csv") {
		t.Errorf("read-only token Content-Type = %q", header.Get("Content-Type"))
	}
	if !bytes.HasPrefix(body, []byte{0xEF, 0xBB, 0xBF}) {
		t.Error("read-only token export is missing the UTF-8 BOM")
	}

	// HEAD is registered alongside GET and returns the same headers.
	status, header, _ = doClientJSON(t, reader, http.MethodHead, s.ts.URL+uri, nil, bearerHeaders(token.Token))
	if status != http.StatusOK {
		t.Fatalf("HEAD export status = %d", status)
	}
	if got := header.Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Errorf("HEAD Content-Type = %q", got)
	}
	if got := header.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") {
		t.Errorf("HEAD Content-Disposition = %q", got)
	}

	// Unauthenticated requests stay JSON 401, not CSV.
	status, header, body = doJSON(t, http.MethodGet, s.ts.URL+uri, nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", status)
	}
	if strings.Contains(header.Get("Content-Type"), "text/csv") {
		t.Errorf("unauthenticated response is CSV: %q", header.Get("Content-Type"))
	}
	if !strings.Contains(header.Get("Content-Type"), "application/json") {
		t.Errorf("unauthenticated Content-Type = %q, want JSON", header.Get("Content-Type"))
	}
}

func TestAggregateExportRejectsInvalidRequestsBeforeHeaders(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now()
	s.seedDashboard(t, base)
	rng := queryRange(base.Add(-3*time.Hour), base.Add(time.Minute))
	longRng := queryRange(base.Add(-6*365*24*time.Hour), base)
	url := s.ts.URL + "/api/websites/" + s.site.ID + "/export/aggregate?"

	cases := []struct {
		name  string
		query string
	}{
		{"missing report", ""},
		{"unknown report", "report=bogus&" + rng},
		{"metrics missing type", "report=metrics&" + rng},
		{"metrics unknown type", "report=metrics&type=bogus&" + rng},
		{"metrics bad prop type", "report=metrics&type=prop.bad-key&" + rng},
		{"overview bad compare", "report=overview&compare=sideways&" + rng},
		{"overview invalid filter", "report=overview&filter=nope:eq:x&" + rng},
		{"metrics invalid filter", "report=metrics&type=path&filter=nope:eq:x&" + rng},
		{"overview invalid match", "report=overview&match=maybe&" + rng},
		{"overview long range", "report=overview&" + longRng},
		{"metrics long range", "report=metrics&type=path&" + longRng},
		{"reversed range", "report=overview&" + queryRange(base, base.Add(-time.Hour))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, header, body := doClientJSON(t, client, http.MethodGet, url+tc.query, nil, nil)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s, want 400", status, body)
			}
			if ct := header.Get("Content-Type"); !strings.Contains(ct, "application/json") || strings.Contains(ct, "text/csv") {
				t.Errorf("Content-Type = %q, want JSON error", ct)
			}
			if got := header.Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			if bytes.HasPrefix(body, []byte{0xEF, 0xBB, 0xBF}) {
				t.Error("error response unexpectedly starts with a UTF-8 BOM")
			}
			var parsed errorBody
			if err := json.Unmarshal(body, &parsed); err != nil {
				t.Fatalf("decode error body: %v (%s)", err, body)
			}
			if parsed.Error.Code != "400" || parsed.Error.Message == "" {
				t.Errorf("error body = %+v, want code 400 and a message", parsed.Error)
			}
		})
	}
}

func TestTimeoutsForAggregateExportRoute(t *testing.T) {
	srv := &Server{ioTimeouts: defaultIOTimeouts()}
	for _, path := range []string{
		"/api/websites/abc/export",
		"/api/websites/abc/export/aggregate",
	} {
		read, write := srv.timeoutsFor(path)
		if read != defaultReadTimeout || write != exportTimeout {
			t.Errorf("timeoutsFor(%q) = (%v, %v), want (%v, %v)", path, read, write, defaultReadTimeout, exportTimeout)
		}
	}
}
