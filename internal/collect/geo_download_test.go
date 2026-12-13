package collect

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// testMonth is the "current" month of the test clock. The download fallback is
// asserted against it, so no test depends on the real date.
const testMonth = "2026-12"

func testNow() time.Time {
	return time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
}

func quietGeoLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeSettingStore is an in-memory SettingStore.
type fakeSettingStore struct {
	mu     sync.Mutex
	values map[string]string
}

func newFakeSettingStore() *fakeSettingStore {
	return &fakeSettingStore{values: make(map[string]string)}
}

func (s *fakeSettingStore) GetSetting(_ context.Context, key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.values[key]
	if !ok {
		return "", fmt.Errorf("%w: setting %q", store.ErrNotFound, key)
	}
	return value, nil
}

func (s *fakeSettingStore) SetSetting(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = value
	return nil
}

func (s *fakeSettingStore) get(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[key]
}

// recordingSwapper stands in for the Collector: it records the database the
// library installs and closes the previous one, exactly like the resolver does.
type recordingSwapper struct {
	mu  sync.Mutex
	geo *Geo
}

func (s *recordingSwapper) SetLocalGeo(geo *Geo) {
	s.mu.Lock()
	old := s.geo
	s.geo = geo
	s.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

func (s *recordingSwapper) LocalGeoStatus() GeoLocalStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := GeoLocalStatus{Source: GeoSourceNone}
	if s.geo == nil {
		return status
	}
	status.Source = s.geo.Source()
	status.CityAvailable = s.geo.HasCity()
	status.Path = s.geo.Path()
	status.DatabaseType = s.geo.DatabaseType()
	status.BuildTime = s.geo.BuildTime()
	return status
}

// Close releases the mounted database. Windows refuses to delete a mapped
// file, so the temporary directory cleanup depends on it.
func (s *recordingSwapper) Close() {
	s.mu.Lock()
	geo := s.geo
	s.geo = nil
	s.mu.Unlock()
	if geo != nil {
		_ = geo.Close()
	}
}

func newTestGeoLibrary(t *testing.T, mutate func(*GeoLibraryOptions)) (*GeoLibrary, *fakeSettingStore, *recordingSwapper) {
	t.Helper()
	settings := newFakeSettingStore()
	swapper := &recordingSwapper{}
	opts := GeoLibraryOptions{
		Dir:     t.TempDir(),
		Store:   settings,
		Swapper: swapper,
		Logger:  quietGeoLogger(),
		Now:     testNow,
	}
	if mutate != nil {
		mutate(&opts)
	}
	lib := NewGeoLibrary(opts)
	t.Cleanup(func() {
		lib.Wait()
		swapper.Close()
	})
	return lib, settings, swapper
}

// embeddedGzip returns the compiled-in database, which is a valid gzip stream
// of a valid MaxMind database: a realistic download payload.
func embeddedGzip(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("data", "dbip-country-lite.mmdb.gz"))
	if err != nil {
		t.Fatalf("read embedded database: %v", err)
	}
	return data
}

func embeddedRaw(t *testing.T) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(embeddedGzip(t)))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer func() { _ = zr.Close() }()
	data, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read embedded database: %v", err)
	}
	return data
}

// downloadServer serves the payload only for the listed months and records every
// month it was asked for. A month outside the list answers 404.
func downloadServer(t *testing.T, payload []byte, months ...string) (*httptest.Server, func() []string) {
	t.Helper()
	var (
		mu    sync.Mutex
		asked []string
	)
	allowed := make(map[string]bool, len(months))
	for _, month := range months {
		allowed[month] = true
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The path is /dbip-city-lite-<month>.mmdb.gz.
		name := filepath.Base(r.URL.Path)
		month := strings.TrimSuffix(strings.TrimPrefix(name, "dbip-city-lite-"), ".mmdb.gz")
		mu.Lock()
		asked = append(asked, month)
		mu.Unlock()

		if !allowed[month] {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)

	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), asked...)
	}
}

func waitForDownload(t *testing.T, lib *GeoLibrary) GeoDownloadState {
	t.Helper()
	lib.Wait()
	state := downloadState(lib)
	if state.State != GeoStateReady && state.State != GeoStateFailed {
		t.Fatalf("unexpected terminal state %q", state.State)
	}
	return state
}

// downloadState reads the task progress through the same path the settings page
// uses, so the test also covers the JSON-facing status.
func downloadState(lib *GeoLibrary) GeoDownloadState {
	return lib.Status(context.Background()).Download
}

func TestGeoLibraryDownloadFallsBackToEarlierMonth(t *testing.T) {
	payload := embeddedGzip(t)
	srv, asked := downloadServer(t, payload, "2026-10")

	lib, settings, swapper := newTestGeoLibrary(t, nil)
	ctx := context.Background()
	if err := lib.SetURLTemplate(ctx, srv.URL+"/dbip-city-lite-{month}.mmdb.gz"); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	if err := lib.StartDownload("", false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	state := waitForDownload(t, lib)

	if got := strings.Join(asked(), ","); got != "2026-12,2026-11,2026-10" {
		t.Errorf("requested months = %s, want the current month and two fallbacks", got)
	}
	if state.State != GeoStateReady {
		t.Fatalf("state = %q (%s)", state.State, state.Error)
	}
	if state.Month != "2026-10" {
		t.Errorf("month = %q, want the month that was published", state.Month)
	}
	if state.DownloadedBytes != int64(len(payload)) || state.TotalBytes != int64(len(payload)) {
		t.Errorf("progress = %d/%d, want %d", state.DownloadedBytes, state.TotalBytes, len(payload))
	}
	if state.StartedAt == 0 || state.FinishedAt < state.StartedAt {
		t.Errorf("timestamps = %d..%d", state.StartedAt, state.FinishedAt)
	}
	if state.Error != "" {
		t.Errorf("error = %q", state.Error)
	}

	// The database is installed at the final path, with no partial file left.
	path := lib.Path()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("managed database missing: %v", err)
	}
	if _, err := os.Stat(path + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".part file still exists (err = %v)", err)
	}

	// The resolver was switched over without a restart.
	status := lib.Status(ctx)
	if !status.Managed || status.Source != GeoSourceManaged {
		t.Fatalf("status = %+v", status)
	}
	if status.Path != path {
		t.Errorf("path = %q, want %q", status.Path, path)
	}
	if status.SizeBytes <= 0 {
		t.Errorf("sizeBytes = %d", status.SizeBytes)
	}
	if !strings.Contains(status.DatabaseType, "DBIP") {
		t.Errorf("databaseType = %q", status.DatabaseType)
	}
	if status.CityAvailable {
		t.Error("the country-level test database reports city support")
	}
	if local := swapper.LocalGeoStatus(); local.Path != path || local.Source != GeoSourceManaged {
		t.Errorf("swapper = %+v", local)
	}

	// The metadata records what was installed, including the custom template.
	raw := settings.get(GeoLocalSettingKey)
	var meta ManagedGeoMetadata
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		t.Fatalf("decode metadata %q: %v", raw, err)
	}
	if meta.Month != "2026-10" {
		t.Errorf("metadata month = %q", meta.Month)
	}
	if !strings.Contains(meta.SourceURL, "2026-10") {
		t.Errorf("metadata sourceUrl = %q", meta.SourceURL)
	}
	if meta.Size != status.SizeBytes {
		t.Errorf("metadata size = %d, status size = %d", meta.Size, status.SizeBytes)
	}
	if meta.URLTemplate != srv.URL+"/dbip-city-lite-{month}.mmdb.gz" {
		t.Errorf("metadata urlTemplate = %q", meta.URLTemplate)
	}
	if meta.DownloadedAt != testNow().Unix() {
		t.Errorf("metadata downloadedAt = %d", meta.DownloadedAt)
	}
	if status.URLTemplate != meta.URLTemplate {
		t.Errorf("status urlTemplate = %q", status.URLTemplate)
	}
}

func TestGeoLibraryDownloadReplacesExistingDatabase(t *testing.T) {
	payload := embeddedGzip(t)
	srv, _ := downloadServer(t, payload, testMonth)

	lib, _, _ := newTestGeoLibrary(t, nil)
	if err := lib.SetURLTemplate(context.Background(), srv.URL+"/dbip-city-lite-{month}.mmdb.gz"); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	for attempt := 1; attempt <= 2; attempt++ {
		// The second attempt is forced: the first one mounted the release.
		if err := lib.StartDownload("", attempt == 2); err != nil {
			t.Fatalf("StartDownload %d: %v", attempt, err)
		}
		if state := waitForDownload(t, lib); state.State != GeoStateReady {
			t.Fatalf("attempt %d state = %q (%s)", attempt, state.State, state.Error)
		}
		if attempt == 1 {
			// The same release is mounted now: a plain request is a no-op
			// instead of downloading the archive again.
			if err := lib.StartDownload("", false); !errors.Is(err, ErrGeoAlreadyCurrent) {
				t.Fatalf("repeat StartDownload = %v, want ErrGeoAlreadyCurrent", err)
			}
		}
	}
	// The second install renames over a database that is still mapped; the old
	// reader must have been closed and replaced cleanly.
	if _, err := os.Stat(lib.Path() + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".part file still exists after replacing")
	}
}

func TestGeoLibraryDownloadMissingMonthFails(t *testing.T) {
	srv, asked := downloadServer(t, embeddedGzip(t))
	lib, settings, _ := newTestGeoLibrary(t, nil)
	if err := lib.SetURLTemplate(context.Background(), srv.URL+"/dbip-city-lite-{month}.mmdb.gz"); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	if err := lib.StartDownload("2026-03", false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	state := waitForDownload(t, lib)
	if state.State != GeoStateFailed {
		t.Fatalf("state = %q", state.State)
	}
	if !strings.Contains(state.Error, "404") {
		t.Errorf("error = %q, want the HTTP status", state.Error)
	}
	// Four attempts: the requested month plus three fallbacks.
	if got := asked(); len(got) != 4 || got[0] != "2026-03" {
		t.Errorf("requested months = %v", got)
	}
	if state.FinishedAt == 0 {
		t.Error("finishedAt was not recorded")
	}
	if _, err := os.Stat(lib.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Error("a failed download installed a database")
	}
	if _, err := os.Stat(lib.Path() + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Error("a failed download left the .part file behind")
	}
	// Only the configured template is stored; no database description.
	var meta ManagedGeoMetadata
	if err := json.Unmarshal([]byte(settings.get(GeoLocalSettingKey)), &meta); err != nil {
		t.Fatalf("metadata: %v", err)
	}
	if meta.Month != "" || meta.Size != 0 || meta.SourceURL != "" {
		t.Errorf("a failed download wrote metadata: %+v", meta)
	}
}

func TestGeoLibraryDownloadRejectsInvalidDatabase(t *testing.T) {
	payload := []byte("this is not a MaxMind database, it only pretends to be gzip")
	srv, _ := downloadServer(t, payload, testMonth)

	lib, _, _ := newTestGeoLibrary(t, nil)
	if err := lib.SetURLTemplate(context.Background(), srv.URL+"/dbip-city-lite-{month}.mmdb.gz"); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	if err := lib.StartDownload("", false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	state := waitForDownload(t, lib)
	if state.State != GeoStateFailed {
		t.Fatalf("state = %q", state.State)
	}
	if !strings.Contains(state.Error, "invalid geoip database") {
		t.Errorf("error = %q", state.Error)
	}
	if _, err := os.Stat(lib.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Error("an invalid download was installed")
	}
	if _, err := os.Stat(lib.Path() + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Error("an invalid download left the .part file behind")
	}
	status := lib.Status(context.Background())
	if status.Managed || status.Source != GeoSourceNone {
		t.Errorf("status after a failed download = %+v", status)
	}
}

func TestGeoLibraryRejectsConcurrentDownload(t *testing.T) {
	payload := embeddedGzip(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)

	lib, _, _ := newTestGeoLibrary(t, nil)
	if err := lib.SetURLTemplate(context.Background(), srv.URL+"/dbip-city-lite-{month}.mmdb.gz"); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}

	if err := lib.StartDownload("", false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	if state := downloadState(lib); state.State != GeoStateDownloading {
		t.Fatalf("state after start = %q", state.State)
	}
	if err := lib.StartDownload("", false); !errors.Is(err, ErrGeoDownloadBusy) {
		t.Fatalf("second StartDownload = %v, want ErrGeoDownloadBusy", err)
	}

	close(release)
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("state = %q (%s)", state.State, state.Error)
	}
}

func TestGeoLibraryUpload(t *testing.T) {
	lib, settings, swapper := newTestGeoLibrary(t, func(opts *GeoLibraryOptions) {
		opts.Embedded = true
	})
	ctx := context.Background()

	// A gzipped database is accepted, exactly like a download.
	if err := lib.Upload(ctx, bytes.NewReader(embeddedGzip(t))); err != nil {
		t.Fatalf("Upload gzip: %v", err)
	}
	if state := downloadState(lib); state.State != GeoStateReady || state.Error != "" {
		t.Fatalf("state = %+v", state)
	}
	status := lib.Status(ctx)
	if !status.Managed || status.Source != GeoSourceManaged {
		t.Fatalf("status after upload = %+v", status)
	}
	if status.SizeBytes != int64(len(embeddedRaw(t))) {
		t.Errorf("sizeBytes = %d, want the decompressed size", status.SizeBytes)
	}
	if err := lib.Upload(ctx, bytes.NewReader(embeddedRaw(t))); err != nil {
		t.Fatalf("Upload plain mmdb: %v", err)
	}
	if strings.Contains(settings.get(GeoLocalSettingKey), "{month}") {
		t.Error("an upload invented a download template")
	}

	// Garbage is rejected and the installed database survives.
	before, err := os.Stat(lib.Path())
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	err = lib.Upload(ctx, strings.NewReader("nope"))
	if !errors.Is(err, ErrGeoInvalidDatabase) {
		t.Fatalf("Upload garbage = %v, want ErrGeoInvalidDatabase", err)
	}
	if state := downloadState(lib); state.State != GeoStateFailed || state.Error == "" {
		t.Fatalf("state after a rejected upload = %+v", state)
	}
	if _, err := os.Stat(lib.Path() + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Error("a rejected upload left the .part file behind")
	}
	after, err := os.Stat(lib.Path())
	if err != nil {
		t.Fatalf("stat after rejection: %v", err)
	}
	if after.Size() != before.Size() {
		t.Error("a rejected upload changed the installed database")
	}
	if local := swapper.LocalGeoStatus(); local.Source != GeoSourceManaged {
		t.Errorf("swapper lost the installed database: %+v", local)
	}
}

func TestGeoLibraryUploadSizeLimit(t *testing.T) {
	original := geoMaxDatabaseBytes
	geoMaxDatabaseBytes = 1024
	t.Cleanup(func() { geoMaxDatabaseBytes = original })

	// The compressed payload is larger than the shrunk limit on the wire.
	lib, _, _ := newTestGeoLibrary(t, nil)
	err := lib.Upload(context.Background(), bytes.NewReader(embeddedGzip(t)))
	if !errors.Is(err, ErrGeoDatabaseTooLarge) {
		t.Fatalf("Upload oversized = %v, want ErrGeoDatabaseTooLarge", err)
	}
	if _, statErr := os.Stat(lib.Path() + ".part"); !errors.Is(statErr, os.ErrNotExist) {
		t.Error("an oversized upload left the .part file behind")
	}
}

func TestValidateGeoURLTemplate(t *testing.T) {
	valid := map[string]string{
		"":                                 "",
		"  ":                               "",
		DefaultGeoURLTemplate:              DefaultGeoURLTemplate,
		"http://example.com/db-{month}.gz": "http://example.com/db-{month}.gz",
		"https://example.com/a/{month}":    "https://example.com/a/{month}",
	}
	for raw, want := range valid {
		got, err := ValidateGeoURLTemplate(raw)
		if err != nil {
			t.Errorf("ValidateGeoURLTemplate(%q) = %v", raw, err)
			continue
		}
		if got != want {
			t.Errorf("ValidateGeoURLTemplate(%q) = %q, want %q", raw, got, want)
		}
	}

	invalid := map[string]string{
		"ftp template":   "ftp://example.com/db-{month}.gz",
		"no placeholder": "https://example.com/db.mmdb.gz",
		"relative":       "/dbip-city-lite-{month}.mmdb.gz",
		"missing host":   "https:///db-{month}.gz",
		"not a url":      "https://exa mple.com/{month}",
		"too long":       "https://example.com/" + strings.Repeat("a", MaxGeoURLTemplateBytes) + "/{month}",
		"empty scheme":   "//example.com/db-{month}.gz",
	}
	for name, raw := range invalid {
		if _, err := ValidateGeoURLTemplate(raw); !errors.Is(err, ErrGeoInvalidURLTemplate) {
			t.Errorf("%s: ValidateGeoURLTemplate = %v, want ErrGeoInvalidURLTemplate", name, err)
		}
	}
}

func TestGeoLibrarySetURLTemplate(t *testing.T) {
	lib, settings, _ := newTestGeoLibrary(t, nil)
	ctx := context.Background()

	// Restoring the default when nothing was configured writes nothing.
	if err := lib.SetURLTemplate(ctx, ""); err != nil {
		t.Fatalf("SetURLTemplate default: %v", err)
	}
	if raw := settings.get(GeoLocalSettingKey); raw != "" {
		t.Errorf("stored setting = %q, want nothing", raw)
	}
	if got := lib.Status(ctx).URLTemplate; got != DefaultGeoURLTemplate {
		t.Errorf("urlTemplate = %q", got)
	}

	custom := "https://mirror.example.com/dbip-{month}.mmdb.gz"
	if err := lib.SetURLTemplate(ctx, custom); err != nil {
		t.Fatalf("SetURLTemplate custom: %v", err)
	}
	if got := lib.Status(ctx).URLTemplate; got != custom {
		t.Errorf("urlTemplate = %q, want %q", got, custom)
	}
	if err := lib.SetURLTemplate(ctx, "ftp://example.com/{month}"); !errors.Is(err, ErrGeoInvalidURLTemplate) {
		t.Fatalf("invalid template = %v", err)
	}

	// Back to the default: the override is dropped but the record is kept.
	if err := lib.SetURLTemplate(ctx, ""); err != nil {
		t.Fatalf("SetURLTemplate reset: %v", err)
	}
	if _, ok := lib.loadMetadata(ctx); !ok {
		t.Error("metadata record disappeared")
	}
	if got := lib.Status(ctx).URLTemplate; got != DefaultGeoURLTemplate {
		t.Errorf("urlTemplate after reset = %q", got)
	}
}

func TestGeoLibraryRemove(t *testing.T) {
	srv, _ := downloadServer(t, embeddedGzip(t), testMonth)
	lib, settings, swapper := newTestGeoLibrary(t, func(opts *GeoLibraryOptions) {
		opts.Embedded = true
	})
	ctx := context.Background()
	if err := lib.SetURLTemplate(ctx, srv.URL+"/dbip-city-lite-{month}.mmdb.gz"); err != nil {
		t.Fatalf("SetURLTemplate: %v", err)
	}
	if err := lib.StartDownload("", false); err != nil {
		t.Fatalf("StartDownload: %v", err)
	}
	if state := waitForDownload(t, lib); state.State != GeoStateReady {
		t.Fatalf("state = %q (%s)", state.State, state.Error)
	}
	path := lib.Path()

	// Leftovers from earlier attempts are cleaned up as well.
	if err := os.WriteFile(path+".part", []byte("stale"), 0o644); err != nil {
		t.Fatalf("write stale part: %v", err)
	}
	if err := os.WriteFile(path+".json", []byte("{}"), 0o644); err != nil {
		t.Fatalf("write stale json: %v", err)
	}

	if err := lib.Remove(ctx); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	for _, leftover := range []string{path, path + ".part", path + ".json"} {
		if _, err := os.Stat(leftover); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was not removed (err = %v)", leftover, err)
		}
	}
	if raw := settings.get(GeoLocalSettingKey); raw != "" {
		t.Errorf("metadata was not cleared: %s", raw)
	}

	status := lib.Status(ctx)
	if status.Managed || status.Path != "" || status.SizeBytes != 0 {
		t.Errorf("status after remove = %+v", status)
	}
	if status.Source != GeoSourceEmbedded {
		t.Errorf("source after remove = %q, want the embedded fallback", status.Source)
	}
	if local := swapper.LocalGeoStatus(); local.Source != GeoSourceEmbedded {
		t.Errorf("swapper after remove = %+v", local)
	}
	if status.Download.State != GeoStateIdle {
		t.Errorf("download state after remove = %q", status.Download.State)
	}
}

func TestGeoLibraryRemoveFallsBackToConfiguredFile(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "geoip.mmdb")
	if err := os.WriteFile(filePath, embeddedRaw(t), 0o644); err != nil {
		t.Fatalf("write database: %v", err)
	}

	lib, _, swapper := newTestGeoLibrary(t, func(opts *GeoLibraryOptions) {
		opts.FallbackFile = filePath
		opts.Embedded = true
		opts.Dir = t.TempDir()
	})
	if err := lib.Upload(context.Background(), bytes.NewReader(embeddedGzip(t))); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if local := swapper.LocalGeoStatus(); local.Source != GeoSourceManaged {
		t.Fatalf("source after upload = %q", local.Source)
	}

	if err := lib.Remove(context.Background()); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	local := swapper.LocalGeoStatus()
	if local.Source != GeoSourceFile || local.Path != filePath {
		t.Errorf("fallback = %+v, want the configured file", local)
	}
}

func TestGeoLibraryStatusIgnoresBrokenMetadata(t *testing.T) {
	lib, settings, _ := newTestGeoLibrary(t, nil)
	ctx := context.Background()

	// A stored value that cannot be parsed must not break the settings page.
	if err := settings.SetSetting(ctx, GeoLocalSettingKey, `{"month":`); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	status := lib.Status(ctx)
	if status.URLTemplate != DefaultGeoURLTemplate {
		t.Errorf("urlTemplate = %q, want the default", status.URLTemplate)
	}
	if status.Managed {
		t.Error("broken metadata reported a managed database")
	}
	if status.Download.State != GeoStateIdle {
		t.Errorf("download state = %q", status.Download.State)
	}
}

func TestNormalizeGeoMonth(t *testing.T) {
	month, err := NormalizeGeoMonth("", testNow())
	if err != nil || month != testMonth {
		t.Fatalf("empty month = (%q, %v), want the current UTC month", month, err)
	}
	if month, err := NormalizeGeoMonth(" 2026-12 ", testNow()); err != nil || month != "2026-12" {
		t.Fatalf("padded month = (%q, %v)", month, err)
	}
	for _, raw := range []string{"2026-13", "2026-00", "2026/12", "202612", "2026-1", "2026-12-01", "abc"} {
		if _, err := NormalizeGeoMonth(raw, testNow()); !errors.Is(err, ErrGeoInvalidMonth) {
			t.Errorf("NormalizeGeoMonth(%q) = %v, want ErrGeoInvalidMonth", raw, err)
		}
	}

	got := geoMonthCandidates("2026-01")
	want := []string{"2026-01", "2025-12", "2025-11", "2025-10"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("geoMonthCandidates = %v, want %v", got, want)
	}
}

func TestGeoLibraryStartDownloadRejectsInvalidMonth(t *testing.T) {
	lib, _, _ := newTestGeoLibrary(t, nil)
	if err := lib.StartDownload("2026-13", false); !errors.Is(err, ErrGeoInvalidMonth) {
		t.Fatalf("StartDownload = %v", err)
	}
	if state := downloadState(lib); state.State != GeoStateIdle {
		t.Errorf("state = %q, want idle", state.State)
	}
}

func TestGeoLibraryStatusWithoutStore(t *testing.T) {
	lib := NewGeoLibrary(GeoLibraryOptions{Dir: t.TempDir(), Logger: quietGeoLogger(), Now: testNow})
	status := lib.Status(context.Background())
	if status.Source != GeoSourceNone || status.Managed {
		t.Errorf("status = %+v", status)
	}
	if status.URLTemplate != DefaultGeoURLTemplate || status.DefaultURLTemplate != DefaultGeoURLTemplate {
		t.Errorf("templates = %q/%q", status.URLTemplate, status.DefaultURLTemplate)
	}
	if status.Download.State != GeoStateIdle || status.Download.Month != "" {
		t.Errorf("download = %+v", status.Download)
	}
}
