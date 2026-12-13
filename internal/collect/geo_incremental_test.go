package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// recordedRelease is one request the fake release host answered.
type recordedRelease struct {
	method string
	month  string
	rng    string
}

// releaseHost simulates the download host. It answers HEAD and ranged GET for
// the months currently published, and can abort a download halfway so the resume
// path is exercised for real.
type releaseHost struct {
	srv     *httptest.Server
	payload []byte

	mu        sync.Mutex
	months    map[string]bool
	seen      []recordedRelease
	truncate  bool
	ignoreRng bool
	refuseRng bool
}

func newReleaseHost(t *testing.T, payload []byte, months ...string) *releaseHost {
	t.Helper()
	host := &releaseHost{payload: payload, months: make(map[string]bool)}
	host.publish(months...)
	host.srv = httptest.NewServer(http.HandlerFunc(host.serveHTTP))
	t.Cleanup(host.srv.Close)
	return host
}

// template is the URL template a test configures on the library.
func (h *releaseHost) template() string {
	return h.srv.URL + "/dbip-city-lite-{month}.mmdb.gz"
}

// publish adds the months the host serves.
func (h *releaseHost) publish(months ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, month := range months {
		h.months[month] = true
	}
}

// abortNextDownload makes the next GET deliver half of the archive and then
// close the connection, which is what an interrupted download looks like.
func (h *releaseHost) abortNextDownload() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.truncate = true
}

// ignoreRanges answers range requests with the whole file, like a mirror that
// does not support resuming.
func (h *releaseHost) ignoreRanges() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ignoreRng = true
}

// refuseRanges answers range requests with 416, like a file that was republished.
func (h *releaseHost) refuseRanges() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refuseRng = true
}

func (h *releaseHost) requests() []recordedRelease {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]recordedRelease(nil), h.seen...)
}

func (h *releaseHost) serveHTTP(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.URL.Path)
	month := strings.TrimSuffix(strings.TrimPrefix(name, "dbip-city-lite-"), ".mmdb.gz")

	h.mu.Lock()
	h.seen = append(h.seen, recordedRelease{
		method: r.Method,
		month:  month,
		rng:    r.Header.Get("Range"),
	})
	published := h.months[month]
	truncate := h.truncate
	if truncate {
		h.truncate = false
	}
	ignoreRange := h.ignoreRng
	refuseRange := h.refuseRng
	h.mu.Unlock()

	if !published {
		http.NotFound(w, r)
		return
	}

	if r.Method == http.MethodGet && truncate {
		// Write a valid response header and half the body, then drop the
		// connection: the client reports an unexpected EOF, not a short file.
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			panic("releaseHost: hijack: " + err.Error())
		}
		half := len(h.payload) / 2
		_, _ = fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nETag: %q\r\n\r\n",
			len(h.payload), `"release-1"`)
		_, _ = buf.Write(h.payload[:half])
		_ = buf.Flush()
		_ = conn.Close()
		return
	}

	w.Header().Set("ETag", `"release-1"`)
	if r.Header.Get("Range") != "" && refuseRange {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if ignoreRange {
		r.Header.Del("Range")
		r.Header.Del("If-Range")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(h.payload))
}

// resumeBytes reads how much of the partial download is on disk.
func resumeBytes(t *testing.T, lib *GeoLibrary) int64 {
	t.Helper()
	info, err := os.Stat(lib.partPath())
	if err != nil {
		t.Fatalf("stat partial download: %v", err)
	}
	return info.Size()
}

func installedDatabase(t *testing.T, lib *GeoLibrary) []byte {
	t.Helper()
	raw, err := os.ReadFile(lib.Path())
	if err != nil {
		t.Fatalf("read installed database: %v", err)
	}
	return raw
}

func TestGeoLibraryResumesInterruptedDownload(t *testing.T) {
	host := newReleaseHost(t, embeddedGzip(t), testMonth)
	lib, _, _ := newTestGeoLibrary(t, nil)
	ctx := context.Background()
	if err := lib.SetURLTemplate(ctx, host.template()); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	host.abortNextDownload()
	if err := lib.StartDownload(testMonth, false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateFailed {
		t.Fatalf("interrupted download state = %q (%s)", state.State, state.Error)
	}

	status := lib.Status(ctx)
	if status.Resume == nil {
		t.Fatal("interrupted download is not offered for resuming")
	}
	if status.Resume.Month != testMonth || status.Resume.Bytes <= 0 {
		t.Errorf("resume = %+v", *status.Resume)
	}
	if status.Resume.TotalBytes != int64(len(host.payload)) {
		t.Errorf("resume total = %d, want %d", status.Resume.TotalBytes, len(host.payload))
	}
	partial := resumeBytes(t, lib)

	// The second attempt continues where the first one stopped.
	if err := lib.StartDownload(testMonth, false); err != nil {
		t.Fatalf("StartDownload after interruption: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("resumed download state = %q (%s)", state.State, state.Error)
	}

	requests := host.requests()
	if len(requests) != 2 {
		t.Fatalf("requests = %+v, want the aborted one and the resumed one", requests)
	}
	if want := fmt.Sprintf("bytes=%d-", partial); requests[1].rng != want {
		t.Errorf("resume range = %q, want %q", requests[1].rng, want)
	}
	if got := installedDatabase(t, lib); !bytes.Equal(got, embeddedRaw(t)) {
		t.Error("the resumed download installed a corrupt database")
	}
	if status := lib.Status(ctx); status.Resume != nil {
		t.Errorf("resume is still offered after installing: %+v", *status.Resume)
	}
}

func TestGeoLibraryResumeRestartsWhenRangesAreIgnored(t *testing.T) {
	host := newReleaseHost(t, embeddedGzip(t), testMonth)
	lib, _, _ := newTestGeoLibrary(t, nil)
	ctx := context.Background()
	if err := lib.SetURLTemplate(ctx, host.template()); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	host.abortNextDownload()
	if err := lib.StartDownload(testMonth, false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	waitForDownload(t, lib)

	// The mirror ignores the range and sends the whole archive again: the file
	// must be rewritten, not appended to.
	host.ignoreRanges()
	if err := lib.StartDownload(testMonth, false); err != nil {
		t.Fatalf("StartDownload after interruption: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("state = %q (%s)", state.State, state.Error)
	}
	if got := installedDatabase(t, lib); !bytes.Equal(got, embeddedRaw(t)) {
		t.Error("an ignored range corrupted the installed database")
	}
}

func TestGeoLibraryResumeRestartsWhenRangeIsStale(t *testing.T) {
	host := newReleaseHost(t, embeddedGzip(t), testMonth)
	lib, _, _ := newTestGeoLibrary(t, nil)
	ctx := context.Background()
	if err := lib.SetURLTemplate(ctx, host.template()); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	host.abortNextDownload()
	if err := lib.StartDownload(testMonth, false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	waitForDownload(t, lib)

	// 416 means the partial file does not belong to the current release: drop
	// it and download from the beginning within the same attempt.
	host.refuseRanges()
	if err := lib.StartDownload(testMonth, false); err != nil {
		t.Fatalf("StartDownload after interruption: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("state = %q (%s)", state.State, state.Error)
	}

	requests := host.requests()
	if len(requests) != 3 {
		t.Fatalf("requests = %+v, want abort, rejected range and full download", requests)
	}
	if requests[2].rng != "" {
		t.Errorf("restart still sent a range: %q", requests[2].rng)
	}
	if got := installedDatabase(t, lib); !bytes.Equal(got, embeddedRaw(t)) {
		t.Error("the restarted download installed a corrupt database")
	}
}

func TestGeoLibraryDiscardsResumeForAnotherRelease(t *testing.T) {
	host := newReleaseHost(t, embeddedGzip(t), testMonth, "2026-11")
	lib, _, _ := newTestGeoLibrary(t, nil)
	ctx := context.Background()
	if err := lib.SetURLTemplate(ctx, host.template()); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	host.abortNextDownload()
	if err := lib.StartDownload("2026-11", false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	waitForDownload(t, lib)

	// A partial file of another month cannot be continued.
	if err := lib.StartDownload(testMonth, false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("state = %q (%s)", state.State, state.Error)
	}
	requests := host.requests()
	if len(requests) < 2 {
		t.Fatalf("requests = %+v", requests)
	}
	if last := requests[len(requests)-1]; last.rng != "" {
		t.Errorf("continued a partial download of another release: %q", last.rng)
	}
	if got := installedDatabase(t, lib); !bytes.Equal(got, embeddedRaw(t)) {
		t.Error("installed database is corrupt")
	}
}

func TestGeoLibraryChecksNewestRelease(t *testing.T) {
	host := newReleaseHost(t, embeddedGzip(t), "2026-10")
	lib, _, _ := newTestGeoLibrary(t, nil)
	ctx := context.Background()
	if err := lib.SetURLTemplate(ctx, host.template()); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	release, err := lib.CheckLatest(ctx, false)
	if err != nil {
		t.Fatalf("CheckLatest: %v", err)
	}
	if release.Month != "2026-10" {
		t.Errorf("latest month = %q, want the newest published one", release.Month)
	}
	if release.SizeBytes != int64(len(host.payload)) {
		t.Errorf("latest size = %d, want %d", release.SizeBytes, len(host.payload))
	}
	// The probe walks back from the current month: two 404s and one hit.
	probes := host.requests()
	if len(probes) != 3 || probes[0].method != http.MethodHead {
		t.Fatalf("probes = %+v, want three HEAD requests", probes)
	}

	// The result is cached: polling the status endpoint must not probe.
	if _, err := lib.CheckLatest(ctx, false); err != nil {
		t.Fatalf("cached CheckLatest: %v", err)
	}
	if got := len(host.requests()); got != len(probes) {
		t.Errorf("cached check sent %d extra requests", got-len(probes))
	}

	// force ignores the cache, for the "check again" button.
	if _, err := lib.CheckLatest(ctx, true); err != nil {
		t.Fatalf("forced CheckLatest: %v", err)
	}
	if got := len(host.requests()); got <= len(probes) {
		t.Error("forced check did not probe the host")
	}

	status := lib.Status(ctx)
	if status.LatestMonth != "2026-10" || status.LatestCheckedAt == 0 {
		t.Errorf("status latest = %+v", status)
	}
	if status.UpdateAvailable {
		t.Error("update is offered although nothing is installed")
	}
}

func TestGeoLibraryReportsAvailableUpdate(t *testing.T) {
	host := newReleaseHost(t, embeddedGzip(t), "2026-10")
	lib, _, _ := newTestGeoLibrary(t, nil)
	ctx := context.Background()
	if err := lib.SetURLTemplate(ctx, host.template()); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	if _, err := lib.CheckLatest(ctx, false); err != nil {
		t.Fatalf("CheckLatest: %v", err)
	}
	// A plain download installs the cached release.
	if err := lib.StartDownload("", false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("state = %q (%s)", state.State, state.Error)
	}
	status := lib.Status(ctx)
	if status.InstalledMonth != "2026-10" || status.UpdateAvailable {
		t.Fatalf("status right after installing = %+v", status)
	}

	// A newer release appears on the host.
	host.publish(testMonth)
	if _, err := lib.CheckLatest(ctx, true); err != nil {
		t.Fatalf("CheckLatest: %v", err)
	}
	status = lib.Status(ctx)
	if status.LatestMonth != testMonth {
		t.Fatalf("latest month = %q", status.LatestMonth)
	}
	if !status.UpdateAvailable {
		t.Error("an update is available but was not reported")
	}

	// A plain request upgrades to the newest release...
	if err := lib.StartDownload("", false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("state = %q (%s)", state.State, state.Error)
	}
	status = lib.Status(ctx)
	if status.InstalledMonth != testMonth || status.UpdateAvailable {
		t.Errorf("status after updating = %+v", status)
	}
	// ...and is a no-op once that release is mounted.
	if err := lib.StartDownload("", false); !errors.Is(err, ErrGeoAlreadyCurrent) {
		t.Fatalf("StartDownload = %v, want ErrGeoAlreadyCurrent", err)
	}
	// A forced request re-downloads anyway.
	if err := lib.StartDownload("", true); err != nil {
		t.Fatalf("forced StartDownload: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("forced state = %q (%s)", state.State, state.Error)
	}
}

func TestGeoLibraryUploadClearsResume(t *testing.T) {
	host := newReleaseHost(t, embeddedGzip(t), testMonth)
	lib, _, _ := newTestGeoLibrary(t, nil)
	ctx := context.Background()
	if err := lib.SetURLTemplate(ctx, host.template()); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	host.abortNextDownload()
	if err := lib.StartDownload(testMonth, false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	waitForDownload(t, lib)
	if status := lib.Status(ctx); status.Resume == nil {
		t.Fatal("no resume recorded")
	}

	if err := lib.Upload(ctx, bytes.NewReader(embeddedGzip(t))); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if status := lib.Status(ctx); status.Resume != nil {
		t.Errorf("upload kept the resume record: %+v", *status.Resume)
	}
	if _, err := os.Stat(lib.resumeMetaPath()); !os.IsNotExist(err) {
		t.Errorf("resume record still on disk: %v", err)
	}
}

func TestParseContentRange(t *testing.T) {
	tests := []struct {
		value     string
		start     int64
		size      int64
		ok        bool
		complaint string
	}{
		{value: "bytes 100-199/200", start: 100, size: 200, ok: true},
		{value: "bytes 0-0/1234", start: 0, size: 1234, ok: true},
		{value: "bytes 5-9/*", start: 5, size: 0, ok: true},
		{value: "bytes */200", ok: false},
		{value: "", ok: false},
		{value: "items 0-1/2", ok: false},
		{value: "bytes 0-1/0", ok: false},
	}
	for _, test := range tests {
		start, size, ok := parseContentRange(test.value)
		if ok != test.ok || (ok && (start != test.start || size != test.size)) {
			t.Errorf("parseContentRange(%q) = (%d, %d, %t)", test.value, start, size, ok)
		}
	}
}
