package collect

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"

	"github.com/Motues/trickle/internal/store"
)

// The settings page can download (or upload) a city-level database. Trickle
// keeps it in its own directory, validates it before it replaces the live file
// and swaps the resolver over to it without a restart. This file is the
// storage, download and hot-swap side of that feature.
const (
	// GeoLocalSettingKey is the app_setting key holding the managed database
	// metadata as JSON. An empty value means "not managed".
	GeoLocalSettingKey = "geoip_local"

	// GeoManagedFileName is the final file name inside the managed directory.
	GeoManagedFileName = "dbip-city-lite.mmdb"

	// DefaultGeoURLTemplate downloads the current month's DB-IP Lite city
	// database. {month} is replaced with a YYYY-MM month.
	DefaultGeoURLTemplate = "https://download.db-ip.com/free/dbip-city-lite-{month}.mmdb.gz"

	// MaxGeoURLTemplateBytes caps a stored download template.
	MaxGeoURLTemplateBytes = 512

	// MaxGeoDatabaseBytes caps the decompressed database, for downloads and
	// uploads alike. The city database is roughly 190 MB uncompressed.
	MaxGeoDatabaseBytes int64 = 512 << 20

	// geoDownloadTimeout bounds one download end to end. The compressed
	// database is about 60 MB, so even a slow link finishes in minutes.
	geoDownloadTimeout = 30 * time.Minute

	// geoProgressChunk is the copy buffer, and therefore the granularity of the
	// progress the settings page polls.
	geoProgressChunk = 64 << 10

	// geoMonthFallbacks is how many earlier months are tried when a month has
	// not been published yet (404/403).
	geoMonthFallbacks = 3

	// geoLatestCacheTTL bounds how long the newest published release found by a
	// check is reused before it is probed again.
	geoLatestCacheTTL = 15 * time.Minute

	// geoLatestProbeTimeout bounds one check for the newest published release.
	geoLatestProbeTimeout = 20 * time.Second

	geoMonthLayout = "2006-01"
)

// Download task states reported by the settings API.
const (
	GeoStateIdle        = "idle"
	GeoStateDownloading = "downloading"
	GeoStateValidating  = "validating"
	GeoStateReady       = "ready"
	GeoStateFailed      = "failed"
)

// geoDownloadUserAgent identifies Trickle when fetching the free database.
const geoDownloadUserAgent = "trickle-geoip"

// Errors returned by the managed database library.
var (
	// ErrGeoInvalidMonth is returned when a requested month is not YYYY-MM.
	ErrGeoInvalidMonth = errors.New("collect: invalid geoip month")
	// ErrGeoDownloadBusy is returned while another download or upload is
	// running: only one task may write the managed file at a time.
	ErrGeoDownloadBusy = errors.New("collect: geoip download already running")
	// ErrGeoInvalidURLTemplate is returned for an unusable download template.
	ErrGeoInvalidURLTemplate = errors.New("collect: invalid geoip url template")
	// ErrGeoChecksumMismatch is returned when the optional expected SHA-256 does
	// not match the downloaded archive. The old database stays mounted.
	ErrGeoChecksumMismatch = errors.New("collect: geoip download checksum mismatch")
	// ErrGeoInvalidDatabase is returned when the downloaded or uploaded bytes
	// are not a readable MaxMind database.
	ErrGeoInvalidDatabase = errors.New("collect: invalid geoip database")
	// ErrGeoDatabaseTooLarge is returned when a database exceeds
	// MaxGeoDatabaseBytes, decompressed or on the wire.
	ErrGeoDatabaseTooLarge = errors.New("collect: geoip database exceeds the size limit")
	// ErrGeoAlreadyCurrent is returned when a download would install the
	// release that is already mounted.
	ErrGeoAlreadyCurrent = errors.New("collect: geoip database is already up to date")
	// ErrGeoLibraryUnavailable is returned when no managed directory is
	// configured (the library was built without one).
	ErrGeoLibraryUnavailable = errors.New("collect: geoip library is not configured")
)

// geoMaxDatabaseBytes is MaxGeoDatabaseBytes, overridable in tests so the size
// limit can be exercised without moving half a gigabyte.
var geoMaxDatabaseBytes = MaxGeoDatabaseBytes

// GeoDownloadState is the progress of the single managed-database task. Times
// are Unix seconds; Error is a sanitised, single-line message.
type GeoDownloadState struct {
	State           string `json:"state"`
	Month           string `json:"month"`
	DownloadedBytes int64  `json:"downloadedBytes"`
	TotalBytes      int64  `json:"totalBytes"`
	StartedAt       int64  `json:"startedAt"`
	FinishedAt      int64  `json:"finishedAt"`
	Error           string `json:"error"`
}

// GeoResumeState describes a partially downloaded database that a retry can
// continue instead of downloading again.
type GeoResumeState struct {
	// Month is the release the partial file belongs to; empty when unknown.
	Month string `json:"month"`
	// Bytes is how much of the archive is already on disk.
	Bytes int64 `json:"bytes"`
	// TotalBytes is the announced archive size; 0 when the server did not say.
	TotalBytes int64 `json:"totalBytes"`
}

// GeoLatestRelease is the newest published database found by CheckLatest. The
// zero value means "never checked"; Error is set when the last check failed.
type GeoLatestRelease struct {
	Month     string `json:"month"`
	SizeBytes int64  `json:"sizeBytes"`
	CheckedAt int64  `json:"checkedAt"`
	Error     string `json:"error"`
}

// ManagedGeoMetadata is the persisted description of the managed database. It
// is stored under GeoLocalSettingKey; a missing or unparsable value means the
// installation is not managed.
type ManagedGeoMetadata struct {
	Month        string `json:"month"`
	SourceURL    string `json:"sourceUrl"`
	Size         int64  `json:"size"`
	DownloadedAt int64  `json:"downloadedAt"`
	// URLTemplate overrides DefaultGeoURLTemplate for future downloads. Empty
	// means the default.
	URLTemplate string `json:"urlTemplate,omitempty"`
}

// GeoLibraryStatus is the settings page view of the managed database and the
// running task. The JSON field names are part of the HTTP contract.
type GeoLibraryStatus struct {
	Source             string `json:"source"`
	Managed            bool   `json:"managed"`
	Path               string `json:"path"`
	CityAvailable      bool   `json:"cityAvailable"`
	DatabaseType       string `json:"databaseType"`
	BuildTime          int64  `json:"buildTime"`
	SizeBytes          int64  `json:"sizeBytes"`
	URLTemplate        string `json:"urlTemplate"`
	DefaultURLTemplate string `json:"defaultUrlTemplate"`
	// InstalledMonth is the release month of the managed database; empty when
	// nothing is managed or the file was uploaded.
	InstalledMonth string `json:"installedMonth"`
	// LatestMonth is the newest published release found by the last check.
	// UpdateAvailable reports that the installed copy is older than it.
	LatestMonth     string `json:"latestMonth"`
	LatestCheckedAt int64  `json:"latestCheckedAt"`
	LatestError     string `json:"latestError,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	// Resume describes an interrupted download a retry can continue.
	Resume   *GeoResumeState  `json:"resume,omitempty"`
	Download GeoDownloadState `json:"download"`
}

// SettingStore is the subset of the settings store the library needs.
type SettingStore interface {
	GetSetting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// LocalGeoSwapper is the hot-swap target for the managed database. The
// Collector implements it.
type LocalGeoSwapper interface {
	SetLocalGeo(*Geo)
	LocalGeoStatus() GeoLocalStatus
}

// GeoLibraryOptions configures a GeoLibrary.
type GeoLibraryOptions struct {
	// Dir is the directory holding the managed database. Empty disables the
	// library.
	Dir string
	// Store persists the metadata and the download template.
	Store SettingStore
	// Swapper receives a newly installed database. Nil means the database is
	// installed on disk but not used.
	Swapper LocalGeoSwapper
	// FallbackFile is the explicitly configured database (TRICKLE_GEOIP_DB),
	// used again after the managed database is removed.
	FallbackFile string
	// Embedded allows falling back to the compiled-in country database.
	Embedded bool
	// Logger defaults to slog.Default().
	Logger *slog.Logger
	// HTTPClient overrides the download client; nil uses a 30 minute timeout.
	HTTPClient *http.Client
	// Now is injectable for tests.
	Now func() time.Time
	// AutoUpdate enables the periodic monthly release check/download loop when
	// StartAutoUpdate is called. Default false.
	AutoUpdate bool
	// UpdateInterval is how often auto-update checks; zero uses 24 hours.
	UpdateInterval time.Duration
	// ExpectedSHA256 is an optional lowercase hex SHA-256 of the downloaded
	// archive file (.mmdb.gz or plain .mmdb) as fetched from the URL.
	ExpectedSHA256 string
	// OnUpdateFailure is called when an automatic update check or a download
	// fails. It should return quickly; notification dispatch is asynchronous.
	OnUpdateFailure func(err error)
}

// GeoLibrary owns the managed database file, its metadata and the single
// download task. All methods are safe on a nil receiver and for concurrent use.
type GeoLibrary struct {
	dir             string
	st              SettingStore
	swapper         LocalGeoSwapper
	fallbackFile    string
	embedded        bool
	log             *slog.Logger
	client          *http.Client
	now             func() time.Time
	autoUpdate      bool
	updateEvery     time.Duration
	expectedSHA     string
	onUpdateFailure func(err error)
	autoOnce        sync.Once

	mu    sync.Mutex
	state GeoDownloadState
	// snapMu keeps Status from mixing the mounted database with a task state
	// observed on the other side of a publish or remove transition.
	snapMu sync.RWMutex
	// wg tracks the background download so tests and shutdown can wait for it.
	wg sync.WaitGroup

	// latestMu guards the cached release check; probeMu serialises the probes so
	// a busy settings page cannot start several requests at once.
	latestMu sync.Mutex
	latest   GeoLatestRelease
	probeMu  sync.Mutex
}

// NewGeoLibrary builds the managed database library. The directory is made
// absolute so the reported path is stable and usable from the settings page.
func NewGeoLibrary(opts GeoLibraryOptions) *GeoLibrary {
	dir := opts.Dir
	if dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
	}

	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	client := opts.HTTPClient
	if client == nil {
		// A dedicated client: the download is long and must not inherit the
		// short timeouts used for API requests.
		client = &http.Client{Timeout: geoDownloadTimeout}
	}
	updateEvery := opts.UpdateInterval
	if updateEvery <= 0 {
		updateEvery = 24 * time.Hour
	}

	return &GeoLibrary{
		dir:             dir,
		st:              opts.Store,
		swapper:         opts.Swapper,
		fallbackFile:    opts.FallbackFile,
		embedded:        opts.Embedded,
		log:             log,
		client:          client,
		now:             now,
		autoUpdate:      opts.AutoUpdate,
		updateEvery:     updateEvery,
		expectedSHA:     strings.ToLower(strings.TrimSpace(opts.ExpectedSHA256)),
		onUpdateFailure: opts.OnUpdateFailure,
		state:           GeoDownloadState{State: GeoStateIdle},
	}
}

// ManagedGeoPath returns the final path of the managed database inside dir.
func ManagedGeoPath(dir string) string {
	return filepath.Join(dir, GeoManagedFileName)
}

// Dir returns the managed database directory.
func (l *GeoLibrary) Dir() string {
	if l == nil {
		return ""
	}
	return l.dir
}

// Path returns the final path of the managed database.
func (l *GeoLibrary) Path() string {
	if l == nil {
		return ""
	}
	return ManagedGeoPath(l.dir)
}

// partPath is the file downloads and uploads are written to before validation.
// It lives next to the final file so promoting it is a single atomic rename.
func (l *GeoLibrary) partPath() string {
	return l.Path() + ".part"
}

// EnsureDir creates the managed directory with the same permissions the
// database directory gets. It runs at startup so a permission problem shows up
// in the log instead of on the first download.
func (l *GeoLibrary) EnsureDir() error {
	if l == nil || l.dir == "" {
		return ErrGeoLibraryUnavailable
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return fmt.Errorf("collect: create geoip directory %q: %w", l.dir, err)
	}
	return nil
}

// Wait blocks until a running download finishes. Uploads are synchronous, so
// they are already done. It is used by tests and by shutdown.
func (l *GeoLibrary) Wait() {
	if l == nil {
		return
	}
	l.wg.Wait()
}

// Status reports the mounted database, the configured template and the current
// task. Reading the metadata is best effort: a broken setting only loses the
// template and size, never the whole page.
func (l *GeoLibrary) Status(ctx context.Context) GeoLibraryStatus {
	status := GeoLibraryStatus{
		Source:             GeoSourceNone,
		URLTemplate:        DefaultGeoURLTemplate,
		DefaultURLTemplate: DefaultGeoURLTemplate,
		Download:           GeoDownloadState{State: GeoStateIdle},
	}
	if l == nil {
		return status
	}
	l.snapMu.RLock()
	defer l.snapMu.RUnlock()

	if l.swapper != nil {
		local := l.swapper.LocalGeoStatus()
		status.Source = local.Source
		status.CityAvailable = local.CityAvailable
		status.DatabaseType = local.DatabaseType
		status.BuildTime = local.BuildTime
		if local.Source == GeoSourceManaged {
			status.Managed = true
			status.Path = local.Path
		}
	}

	meta, ok := l.loadMetadata(ctx)
	if ok && meta.URLTemplate != "" {
		status.URLTemplate = meta.URLTemplate
	}
	if ok {
		status.InstalledMonth = meta.Month
	}
	if status.Managed {
		if info, err := os.Stat(status.Path); err == nil {
			status.SizeBytes = info.Size()
		} else if ok {
			status.SizeBytes = meta.Size
		}
	}

	l.latestMu.Lock()
	latest := l.latest
	l.latestMu.Unlock()
	status.LatestMonth = latest.Month
	status.LatestCheckedAt = latest.CheckedAt
	status.LatestError = latest.Error
	// Release months are zero padded, so a plain string comparison orders them.
	status.UpdateAvailable = status.Managed && status.InstalledMonth != "" &&
		latest.Month != "" && latest.Month > status.InstalledMonth

	l.mu.Lock()
	status.Download = l.state
	running := l.runningLocked()
	l.mu.Unlock()
	if status.Download.State == "" {
		status.Download.State = GeoStateIdle
	}
	if !running {
		// The .part file of an interrupted attempt is offered as "continue".
		status.Resume = l.pendingResume()
	}
	return status
}

// StartDownload fetches a city database in the background. It returns
// immediately with the task started; the settings page polls Status. requested
// may be empty, which selects the current UTC month. force downloads even when
// the newest release is already mounted (a repair, or a re-download).
func (l *GeoLibrary) StartDownload(requested string, force bool) error {
	if l == nil || l.dir == "" {
		return ErrGeoLibraryUnavailable
	}
	month, err := NormalizeGeoMonth(requested, l.now())
	if err != nil {
		return err
	}
	if err := l.EnsureDir(); err != nil {
		return err
	}
	if !force && strings.TrimSpace(requested) == "" && l.blankAlreadyCurrent(month) {
		return ErrGeoAlreadyCurrent
	}

	l.mu.Lock()
	if l.runningLocked() {
		l.mu.Unlock()
		return ErrGeoDownloadBusy
	}
	l.state = GeoDownloadState{
		State:     GeoStateDownloading,
		Month:     month,
		StartedAt: l.now().Unix(),
	}
	l.mu.Unlock()

	// The download must outlive the HTTP request that started it, so it runs on
	// a background context.
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		l.download(context.Background(), month)
	}()
	return nil
}

// download tries the requested month and then up to geoMonthFallbacks earlier
// ones. Only 404/403 fall back; any other failure stops with a message.
func (l *GeoLibrary) download(ctx context.Context, requested string) {
	template := l.urlTemplate(ctx)
	candidates := geoMonthCandidates(requested)
	var lastErr error

	for i, month := range candidates {
		l.beginAttempt(month)
		err := l.fetch(ctx, month, template)
		if err == nil {
			if err := l.verifyDownloadChecksum(); err != nil {
				l.discardPart()
				l.finish(GeoStateFailed, err)
				l.log.Warn("geoip download checksum failed", "month", month, "err", err)
				l.notifyUpdateFailure(err)
				return
			}
			l.setState(GeoStateValidating)
			meta := ManagedGeoMetadata{Month: month, SourceURL: RenderGeoURL(template, month)}
			if template != DefaultGeoURLTemplate {
				meta.URLTemplate = template
			}
			if err := l.install(ctx, meta); err != nil {
				l.finish(GeoStateFailed, err)
				l.log.Warn("install geoip city database", "month", month, "err", err)
				l.notifyUpdateFailure(err)
				return
			}
			// install works on a copy of the metadata; report the size it measured.
			if info, statErr := os.Stat(l.Path()); statErr == nil {
				meta.Size = info.Size()
			}
			l.log.Info("geoip city database installed",
				"source", GeoSourceManaged,
				"path", l.Path(),
				"month", month,
				"size", meta.Size,
			)
			l.finish(GeoStateReady, nil)
			return
		}

		lastErr = err
		var statusErr *geoHTTPStatusError
		if !errors.As(err, &statusErr) ||
			(statusErr.status != http.StatusNotFound && statusErr.status != http.StatusForbidden) {
			break
		}
		if i == len(candidates)-1 {
			break
		}
		l.log.Warn("geoip database month is not published; trying an earlier month",
			"month", month,
			"status", statusErr.status,
		)
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("%w: no month available", ErrGeoInvalidDatabase)
	}
	l.finish(GeoStateFailed, lastErr)
	l.log.Warn("geoip download failed", "err", lastErr, "total_bytes", l.totalBytes())
	l.notifyUpdateFailure(lastErr)
}

// verifyDownloadChecksum checks the optional operator-configured SHA-256 over
// the downloaded archive bytes. It runs before validation or installation, so
// a mismatch leaves the currently mounted database untouched.
func (l *GeoLibrary) verifyDownloadChecksum() error {
	if l.expectedSHA == "" {
		return nil
	}
	f, err := os.Open(l.partPath())
	if err != nil {
		return fmt.Errorf("collect: open geoip download for checksum: %w", err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("collect: hash geoip download: %w", err)
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(actual), []byte(l.expectedSHA)) != 1 {
		return fmt.Errorf("%w: expected %s, got %s", ErrGeoChecksumMismatch, l.expectedSHA, actual)
	}
	return nil
}

// StartAutoUpdate starts the periodic monthly release check when auto-update
// is enabled. It is safe to call more than once and does nothing on nil,
// disabled or directory-less libraries. The loop stops when ctx is canceled.
func (l *GeoLibrary) StartAutoUpdate(ctx context.Context) {
	if l == nil || l.dir == "" || !l.autoUpdate {
		return
	}
	l.autoOnce.Do(func() { go l.autoUpdateLoop(ctx) })
}

func (l *GeoLibrary) autoUpdateLoop(ctx context.Context) {
	l.log.Info("geoip auto-update enabled", "interval", l.updateEvery)
	l.runAutoUpdate(ctx)
	ticker := time.NewTicker(l.updateEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			l.runAutoUpdate(ctx)
		}
	}
}

func (l *GeoLibrary) runAutoUpdate(ctx context.Context) {
	if err := l.AutoUpdateOnce(ctx); err != nil {
		l.log.Warn("geoip auto-update failed; keeping the current database", "err", err)
		l.notifyUpdateFailure(err)
	}
}

func (l *GeoLibrary) notifyUpdateFailure(err error) {
	if l != nil && l.onUpdateFailure != nil && err != nil {
		l.onUpdateFailure(err)
	}
}

// AutoUpdateOnce probes for the latest published release and starts a download
// only when it differs from the mounted metadata. It is exported so tests and
// operations can trigger the same path used by the background loop.
func (l *GeoLibrary) AutoUpdateOnce(ctx context.Context) error {
	if l == nil || l.dir == "" {
		return ErrGeoLibraryUnavailable
	}
	release, err := l.CheckLatest(ctx, true)
	if err != nil {
		return err
	}
	if release.Month == "" {
		return nil
	}
	if meta, ok := l.loadMetadata(ctx); ok && meta.Month == release.Month {
		if _, err := os.Stat(l.Path()); err == nil {
			return nil
		}
	}
	err = l.StartDownload(release.Month, false)
	if errors.Is(err, ErrGeoAlreadyCurrent) || errors.Is(err, ErrGeoDownloadBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	l.log.Info("geoip auto-update started", "month", release.Month)
	return nil
}

// fetch streams one month into the .part file, reporting progress as it goes. A
// partial file left by an interrupted attempt for the same release is continued
// with a Range request instead of being downloaded again.
func (l *GeoLibrary) fetch(ctx context.Context, month, template string) error {
	endpoint := RenderGeoURL(template, month)
	resume := l.resumeFor(month, endpoint)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("geoip download %s: build request: %w", month, err)
	}
	req.Header.Set("User-Agent", geoDownloadUserAgent)
	// The archive is already compressed; asking for an identity encoding keeps
	// the byte offsets of a resumed download meaningful.
	req.Header.Set("Accept-Encoding", "identity")
	if resume.offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", resume.offset))
		if resume.validator != "" {
			// If the release was republished the server answers 200 with the
			// whole file instead of a range that would not match.
			req.Header.Set("If-Range", resume.validator)
		}
	}

	resp, err := l.client.Do(req)
	if err != nil {
		// The partial file stays: the next attempt continues from it.
		return fmt.Errorf("geoip download %s: %w", month, err)
	}
	defer func() { _ = resp.Body.Close() }()

	offset := resume.offset
	total := resume.total
	appendTo := false

	switch resp.StatusCode {
	case http.StatusPartialContent:
		start, size, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || start != offset || size <= 0 || (total > 0 && size != total) {
			// The file on the server changed underneath the partial download.
			l.discardPart()
			return l.fetch(ctx, month, template)
		}
		total = size
		appendTo = true
	case http.StatusRequestedRangeNotSatisfiable:
		if offset == 0 {
			return &geoHTTPStatusError{status: resp.StatusCode}
		}
		// The partial file is longer than the release: start over.
		l.discardPart()
		return l.fetch(ctx, month, template)
	default:
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			// Drain a little so the connection can be reused; the body itself is
			// not interesting.
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
			return &geoHTTPStatusError{status: resp.StatusCode}
		}
		// A full response: the server ignored the range, so restart the file.
		offset = 0
		total = resp.ContentLength
	}
	if total < 0 {
		// Unknown size: the progress bar has nothing to divide by.
		total = 0
	}

	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if appendTo && offset > 0 {
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	part := l.partPath()
	file, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return fmt.Errorf("collect: create %q: %w", part, err)
	}

	// Describe the partial file before writing, so an attempt interrupted by a
	// crash or a lost connection can still be continued later.
	l.writeResumeMeta(geoResumeMeta{
		Month:        month,
		URL:          endpoint,
		Total:        total,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
	})
	if offset > 0 {
		l.log.Info("resuming geoip download", "month", month, "offset", offset, "total", total)
	}

	// A compressed database cannot legitimately exceed the decompressed cap.
	body := io.LimitReader(resp.Body, geoMaxDatabaseBytes+1)
	progress := &geoProgressWriter{dst: file, lib: l, month: month, written: offset}
	l.setProgress(month, offset, total)

	written, copyErr := io.CopyBuffer(progress, body, make([]byte, geoProgressChunk))
	closeErr := file.Close()
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		// Keep the partial file so the settings page can offer "continue".
		return fmt.Errorf("geoip download %s: %w", month, copyErr)
	}
	if written > geoMaxDatabaseBytes {
		l.discardPart()
		return fmt.Errorf("%w: download exceeds %d bytes", ErrGeoDatabaseTooLarge, geoMaxDatabaseBytes)
	}
	l.removeResumeMeta()
	return nil
}

// Upload stores a database supplied by the operator. The reader is streamed to
// the .part file, so an oversized upload never touches the live database.
func (l *GeoLibrary) Upload(ctx context.Context, body io.Reader) error {
	if l == nil || l.dir == "" {
		return ErrGeoLibraryUnavailable
	}
	if err := l.EnsureDir(); err != nil {
		return err
	}

	l.mu.Lock()
	if l.runningLocked() {
		l.mu.Unlock()
		return ErrGeoDownloadBusy
	}
	// The file is already being written and validated, so report the state that
	// matches the work the task is doing.
	l.state = GeoDownloadState{State: GeoStateValidating, StartedAt: l.now().Unix()}
	l.mu.Unlock()

	// An upload replaces the partial download completely; a leftover resume
	// record must not let a later download append to it.
	l.removeResumeMeta()
	part := l.partPath()
	file, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		l.finish(GeoStateFailed, err)
		return fmt.Errorf("collect: create %q: %w", part, err)
	}

	progress := &geoProgressWriter{dst: file}
	written, copyErr := io.CopyBuffer(progress, io.LimitReader(body, geoMaxDatabaseBytes+1), make([]byte, geoProgressChunk))
	closeErr := file.Close()
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		l.removePart()
		err := fmt.Errorf("collect: store geoip upload: %w", copyErr)
		l.finish(GeoStateFailed, err)
		return err
	}
	if written > geoMaxDatabaseBytes {
		l.removePart()
		err := fmt.Errorf("%w: upload exceeds %d bytes", ErrGeoDatabaseTooLarge, geoMaxDatabaseBytes)
		l.finish(GeoStateFailed, err)
		return err
	}
	l.setProgress("", written, written)

	if err := l.install(ctx, ManagedGeoMetadata{}); err != nil {
		l.finish(GeoStateFailed, err)
		return err
	}
	l.log.Info("geoip city database uploaded", "source", GeoSourceManaged, "path", l.Path())
	l.finish(GeoStateReady, nil)
	return nil
}

// install validates the .part file, promotes it to the final path and swaps the
// resolver over to it. The live database is only replaced once the new file has
// been read and opened successfully.
func (l *GeoLibrary) install(ctx context.Context, meta ManagedGeoMetadata) error {
	part := l.partPath()

	data, compressed, err := readGeoDatabase(part)
	if err != nil {
		l.discardPart()
		return err
	}

	// Validate the whole database before it replaces a working one: a truncated
	// download must not leave the server without geolocation.
	reader, err := maxminddb.OpenBytes(data)
	if err != nil {
		l.discardPart()
		return fmt.Errorf("%w: %v", ErrGeoInvalidDatabase, err)
	}
	databaseType := reader.Metadata.DatabaseType
	buildEpoch := reader.Metadata.BuildEpoch
	if err := reader.Close(); err != nil {
		l.discardPart()
		return fmt.Errorf("collect: close validated geoip database: %w", err)
	}
	if databaseType == "" {
		l.discardPart()
		return fmt.Errorf("%w: missing database type", ErrGeoInvalidDatabase)
	}
	l.log.Debug("validated geoip database",
		"database_type", databaseType,
		"build_epoch", buildEpoch,
		"compressed", compressed,
	)
	if compressed {
		// The managed file is always a plain database so it can be mmapped and
		// read without decompressing on every start. Write the unpacked copy
		// back before promoting the file.
		if err := os.WriteFile(part, data, 0o644); err != nil {
			l.discardPart()
			return fmt.Errorf("collect: unpack geoip database: %w", err)
		}
	}
	// Release the decompressed copy before the file is mapped: the city
	// database is large and there is no reason to keep both.
	data = nil

	path := l.Path()
	if err := os.Rename(part, path); err != nil {
		l.discardPart()
		return fmt.Errorf("collect: install geoip database: %w", err)
	}
	// The partial file is gone; a resume record would only be stale.
	l.removeResumeMeta()

	// The managed reader is mmap-backed, so lookups do not hold the database in
	// the heap.
	geo, err := OpenManagedGeo(path)
	if err != nil {
		_ = os.Remove(path)
		return err
	}

	info, err := os.Stat(path)
	if err != nil {
		_ = geo.Close()
		return fmt.Errorf("collect: inspect installed geoip database: %w", err)
	}
	meta.Size = info.Size()
	meta.DownloadedAt = l.now().Unix()
	if meta.URLTemplate == "" {
		// An upload, or a download with the default template: keep whatever
		// template the operator already configured.
		if previous, ok := l.loadMetadata(ctx); ok {
			meta.URLTemplate = previous.URLTemplate
		}
	}
	l.snapMu.Lock()
	defer l.snapMu.Unlock()
	if l.st != nil {
		if err := l.saveMetadata(ctx, meta); err != nil {
			_ = geo.Close()
			return err
		}
	}

	if l.swapper != nil {
		l.swapper.SetLocalGeo(geo)
	}
	l.mu.Lock()
	l.state.Month = meta.Month
	l.mu.Unlock()
	return nil
}

// Remove deletes the managed database and its metadata, then falls back to the
// configured file or the compiled-in country database. The old reader is
// released before the file is deleted so the removal also works while the
// database is mapped (Windows keeps a mapped file open).
func (l *GeoLibrary) Remove(ctx context.Context) error {
	if l == nil || l.dir == "" {
		return ErrGeoLibraryUnavailable
	}

	l.mu.Lock()
	if l.runningLocked() {
		l.mu.Unlock()
		return ErrGeoDownloadBusy
	}
	l.mu.Unlock()

	l.snapMu.Lock()
	defer l.snapMu.Unlock()
	fallback := l.fallbackGeo()
	if l.swapper != nil {
		l.swapper.SetLocalGeo(fallback)
	}

	var removeErr error
	for _, path := range l.staleFiles() {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) && removeErr == nil {
			removeErr = fmt.Errorf("collect: remove %q: %w", path, err)
		}
	}
	if l.st != nil {
		// Clearing the value is the delete: the settings table has no removal
		// API, and an empty value means "not managed".
		if err := l.st.SetSetting(ctx, GeoLocalSettingKey, ""); err != nil && removeErr == nil {
			removeErr = fmt.Errorf("collect: clear geoip_local setting: %w", err)
		}
	}

	l.mu.Lock()
	l.state = GeoDownloadState{State: GeoStateIdle}
	l.mu.Unlock()

	if removeErr != nil {
		return removeErr
	}
	l.log.Info("geoip city database removed", "source", l.sourceOf(fallback))
	return nil
}

// SetURLTemplate stores the download template. An empty value restores the
// default, and is not persisted when nothing was configured.
func (l *GeoLibrary) SetURLTemplate(ctx context.Context, raw string) error {
	if l == nil || l.st == nil {
		return ErrGeoLibraryUnavailable
	}
	template, err := ValidateGeoURLTemplate(raw)
	if err != nil {
		return err
	}
	meta, ok := l.loadMetadata(ctx)
	if !ok && template == "" {
		return nil
	}
	meta.URLTemplate = template
	return l.saveMetadata(ctx, meta)
}

// loadMetadata reads the persisted metadata. The boolean is false when the value
// is missing or unparsable; a broken value is logged once and ignored, so a bad
// setting cannot stop the server.
func (l *GeoLibrary) loadMetadata(ctx context.Context) (ManagedGeoMetadata, bool) {
	if l == nil || l.st == nil {
		return ManagedGeoMetadata{}, false
	}
	raw, err := l.st.GetSetting(ctx, GeoLocalSettingKey)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			l.log.Warn("read geoip_local setting; treating the city database as unmanaged", "err", err)
		}
		return ManagedGeoMetadata{}, false
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ManagedGeoMetadata{}, false
	}
	var meta ManagedGeoMetadata
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		l.log.Warn("invalid geoip_local setting; treating the city database as unmanaged", "err", err)
		return ManagedGeoMetadata{}, false
	}
	return meta, true
}

// saveMetadata persists the metadata as JSON.
func (l *GeoLibrary) saveMetadata(ctx context.Context, meta ManagedGeoMetadata) error {
	if l.st == nil {
		return nil
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("collect: encode geoip_local setting: %w", err)
	}
	if err := l.st.SetSetting(ctx, GeoLocalSettingKey, string(raw)); err != nil {
		return fmt.Errorf("collect: persist geoip_local setting: %w", err)
	}
	return nil
}

// urlTemplate returns the template to download from: the stored override when
// it is still valid, the default otherwise.
func (l *GeoLibrary) urlTemplate(ctx context.Context) string {
	meta, ok := l.loadMetadata(ctx)
	if !ok || meta.URLTemplate == "" {
		return DefaultGeoURLTemplate
	}
	template, err := ValidateGeoURLTemplate(meta.URLTemplate)
	if err != nil {
		l.log.Warn("stored geoip url template is invalid; using the default", "err", err)
		return DefaultGeoURLTemplate
	}
	return template
}

// blankAlreadyCurrent reports whether a request without an explicit month would
// install the release that is already mounted. current is the UTC month a blank
// request starts from; the cached release check wins when it found an older one,
// which is what the fallback download would install.
func (l *GeoLibrary) blankAlreadyCurrent(current string) bool {
	target := current
	l.latestMu.Lock()
	if l.latest.Month != "" {
		target = l.latest.Month
	}
	l.latestMu.Unlock()

	meta, ok := l.loadMetadata(context.Background())
	if !ok || meta.Month == "" || meta.Month != target {
		return false
	}
	_, err := os.Stat(l.Path())
	return err == nil
}

// CheckLatest probes for the newest published release and caches the result for
// geoLatestCacheTTL. force ignores the cache. Status never probes: the settings
// page calls this from its own request, so a slow network cannot stall polling.
func (l *GeoLibrary) CheckLatest(ctx context.Context, force bool) (GeoLatestRelease, error) {
	if l == nil || l.dir == "" {
		return GeoLatestRelease{}, ErrGeoLibraryUnavailable
	}
	if release, ok := l.cachedLatest(force); ok {
		return release, nil
	}

	// Serialise the probes: concurrent page loads share a single check.
	l.probeMu.Lock()
	defer l.probeMu.Unlock()
	if release, ok := l.cachedLatest(force); ok {
		return release, nil
	}

	probeCtx, cancel := context.WithTimeout(ctx, geoLatestProbeTimeout)
	defer cancel()
	month, size, err := l.probeLatest(probeCtx)

	release := GeoLatestRelease{Month: month, SizeBytes: size, CheckedAt: l.now().Unix()}
	if err != nil {
		release.Error = sanitizeGeoError(err)
	}
	l.latestMu.Lock()
	l.latest = release
	l.latestMu.Unlock()
	if err != nil {
		l.log.Warn("check newest geoip release", "err", err)
		return release, err
	}
	l.log.Info("newest geoip release found", "month", month, "size", size)
	return release, nil
}

// cachedLatest returns the last check when it is younger than the cache TTL.
func (l *GeoLibrary) cachedLatest(force bool) (GeoLatestRelease, bool) {
	if force {
		return GeoLatestRelease{}, false
	}
	l.latestMu.Lock()
	defer l.latestMu.Unlock()
	if l.latest.CheckedAt == 0 {
		return GeoLatestRelease{}, false
	}
	age := l.now().Unix() - l.latest.CheckedAt
	if age < 0 || age >= int64(geoLatestCacheTTL/time.Second) {
		return GeoLatestRelease{}, false
	}
	return l.latest, true
}

// probeLatest walks back from the current UTC month until a release exists,
// mirroring the fallback the download itself performs.
func (l *GeoLibrary) probeLatest(ctx context.Context) (string, int64, error) {
	template := l.urlTemplate(ctx)
	for _, month := range geoMonthCandidates(l.now().UTC().Format(geoMonthLayout)) {
		size, found, err := l.probeRelease(ctx, RenderGeoURL(template, month))
		if err != nil {
			return "", 0, err
		}
		if found {
			return month, size, nil
		}
	}
	return "", 0, fmt.Errorf("no release published in the last %d months", geoMonthFallbacks+1)
}

// probeRelease asks a release URL whether it exists and how large it is. found
// is false for a release that is simply not published (404/403). A mirror that
// refuses HEAD is asked for a single byte instead.
func (l *GeoLibrary) probeRelease(ctx context.Context, endpoint string) (int64, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, endpoint, nil)
	if err != nil {
		return 0, false, fmt.Errorf("geoip probe: build request: %w", err)
	}
	req.Header.Set("User-Agent", geoDownloadUserAgent)

	resp, err := l.client.Do(req)
	if err != nil {
		return 0, false, fmt.Errorf("geoip probe: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))

	switch resp.StatusCode {
	case http.StatusOK:
		return resp.ContentLength, true, nil
	case http.StatusForbidden, http.StatusNotFound:
		return 0, false, nil
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return l.probeReleaseRange(ctx, endpoint)
	default:
		return 0, false, &geoHTTPStatusError{status: resp.StatusCode}
	}
}

// probeReleaseRange is the one-byte fallback for a mirror that rejects HEAD.
func (l *GeoLibrary) probeReleaseRange(ctx context.Context, endpoint string) (int64, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, false, fmt.Errorf("geoip probe: build request: %w", err)
	}
	req.Header.Set("User-Agent", geoDownloadUserAgent)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", "bytes=0-0")

	resp, err := l.client.Do(req)
	if err != nil {
		return 0, false, fmt.Errorf("geoip probe: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))

	switch resp.StatusCode {
	case http.StatusPartialContent:
		_, size, _ := parseContentRange(resp.Header.Get("Content-Range"))
		return size, true, nil
	case http.StatusOK:
		return resp.ContentLength, true, nil
	case http.StatusForbidden, http.StatusNotFound:
		return 0, false, nil
	default:
		return 0, false, &geoHTTPStatusError{status: resp.StatusCode}
	}
}

// fallbackGeo opens the database used once no managed copy is installed: the
// configured file first, then the compiled-in country database.
func (l *GeoLibrary) fallbackGeo() *Geo {
	if l.fallbackFile != "" {
		geo, err := OpenGeo(l.fallbackFile)
		if err == nil {
			return geo
		}
		l.log.Warn("configured geoip database unusable; falling back to the embedded copy",
			"path", l.fallbackFile,
			"err", err,
		)
	}
	if !l.embedded {
		return nil
	}
	geo, err := OpenEmbeddedGeo()
	if err != nil {
		l.log.Warn("embedded geoip unusable", "err", err)
		return nil
	}
	return geo
}

// staleFiles lists the managed database and every leftover next to it. The
// json entries cover a metadata file written by an older layout.
func (l *GeoLibrary) staleFiles() []string {
	path := l.Path()
	return []string{
		path,
		path + ".part",
		path + ".part.json",
		path + ".json",
		strings.TrimSuffix(path, ".mmdb") + ".json",
	}
}

// sourceOf describes a database for a log line.
func (l *GeoLibrary) sourceOf(geo *Geo) string {
	if geo == nil {
		return GeoSourceNone
	}
	return geo.Source()
}

// runningLocked reports whether a task owns the .part file. The caller holds mu.
func (l *GeoLibrary) runningLocked() bool {
	return l.state.State == GeoStateDownloading || l.state.State == GeoStateValidating
}

// beginAttempt resets the progress for a new month attempt. totalBytes is kept
// until the response announces its size.
func (l *GeoLibrary) beginAttempt(month string) {
	l.mu.Lock()
	l.state.Month = month
	l.state.DownloadedBytes = 0
	l.state.TotalBytes = 0
	l.mu.Unlock()
}

// setProgress records the transferred bytes. A zero total keeps the previously
// announced size.
func (l *GeoLibrary) setProgress(month string, downloaded, total int64) {
	l.mu.Lock()
	if month != "" {
		l.state.Month = month
	}
	l.state.DownloadedBytes = downloaded
	if total > 0 {
		l.state.TotalBytes = total
	}
	l.mu.Unlock()
}

// totalBytes reports the announced size of the current attempt.
func (l *GeoLibrary) totalBytes() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state.TotalBytes
}

// setState switches the task state, keeping the rest of the progress.
func (l *GeoLibrary) setState(state string) {
	l.mu.Lock()
	l.state.State = state
	l.mu.Unlock()
}

// finish records the terminal state of a task.
func (l *GeoLibrary) finish(state string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.state.State = state
	l.state.FinishedAt = l.now().Unix()
	if err != nil {
		l.state.Error = sanitizeGeoError(err)
	} else {
		l.state.Error = ""
	}
}

// removePart drops a half-written database. It is best effort: the next attempt
// truncates the file anyway.
func (l *GeoLibrary) removePart() {
	if err := os.Remove(l.partPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.log.Warn("remove partial geoip download", "path", l.partPath(), "err", err)
	}
}

// discardPart drops the partial database together with the record describing it.
func (l *GeoLibrary) discardPart() {
	l.removePart()
	l.removeResumeMeta()
}

// geoResumeMeta describes the partial file so a later attempt can continue it
// instead of downloading the whole archive again. It lives next to the .part
// file and is removed once the download is complete.
type geoResumeMeta struct {
	Month        string `json:"month"`
	URL          string `json:"url"`
	Total        int64  `json:"total"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
}

// resumeInfo is what a continued download needs: where to continue and how to
// notice that the remote file changed under it.
type resumeInfo struct {
	offset    int64
	total     int64
	validator string
}

// resumeMetaPath is the sidecar naming what the .part file belongs to.
func (l *GeoLibrary) resumeMetaPath() string {
	return l.partPath() + ".json"
}

// resumeFor reports how much of the given release is already on disk. A partial
// file that belongs to another release, or that has no record, is dropped: an
// unknown prefix cannot be validated.
func (l *GeoLibrary) resumeFor(month, endpoint string) resumeInfo {
	meta, ok := l.readResumeMeta()
	if !ok {
		if info, err := os.Stat(l.partPath()); err == nil && info.Size() > 0 {
			l.removePart()
		}
		return resumeInfo{}
	}
	if meta.Month != month || meta.URL != endpoint {
		l.discardPart()
		return resumeInfo{}
	}
	info, err := os.Stat(l.partPath())
	if err != nil || info.Size() <= 0 {
		l.removeResumeMeta()
		return resumeInfo{}
	}
	validator := meta.ETag
	if validator == "" {
		validator = meta.LastModified
	}
	return resumeInfo{offset: info.Size(), total: meta.Total, validator: validator}
}

// pendingResume describes the partial file the settings page can continue.
func (l *GeoLibrary) pendingResume() *GeoResumeState {
	info, err := os.Stat(l.partPath())
	if err != nil || info.Size() <= 0 {
		return nil
	}
	state := &GeoResumeState{Bytes: info.Size()}
	if meta, ok := l.readResumeMeta(); ok {
		state.Month = meta.Month
		state.TotalBytes = meta.Total
	}
	return state
}

// readResumeMeta loads the sidecar; a missing or broken file means "no resume".
func (l *GeoLibrary) readResumeMeta() (geoResumeMeta, bool) {
	raw, err := os.ReadFile(l.resumeMetaPath())
	if err != nil {
		return geoResumeMeta{}, false
	}
	var meta geoResumeMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return geoResumeMeta{}, false
	}
	return meta, true
}

// writeResumeMeta is best effort: losing the sidecar only costs restarting the
// download, never correctness.
func (l *GeoLibrary) writeResumeMeta(meta geoResumeMeta) {
	raw, err := json.Marshal(meta)
	if err != nil {
		return
	}
	if err := os.WriteFile(l.resumeMetaPath(), raw, 0o644); err != nil {
		l.log.Warn("record geoip download progress", "path", l.resumeMetaPath(), "err", err)
	}
}

// removeResumeMeta drops the sidecar and leaves the .part file alone.
func (l *GeoLibrary) removeResumeMeta() {
	if err := os.Remove(l.resumeMetaPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		l.log.Warn("remove geoip download record", "path", l.resumeMetaPath(), "err", err)
	}
}

// parseContentRange reads "bytes 100-199/200" into the start offset and the
// total size. ok is false for a malformed or unsatisfied range.
func parseContentRange(value string) (int64, int64, bool) {
	spec, found := strings.CutPrefix(strings.TrimSpace(value), "bytes ")
	if !found {
		return 0, 0, false
	}
	rangePart, sizePart, found := strings.Cut(strings.TrimSpace(spec), "/")
	if !found {
		return 0, 0, false
	}
	startPart, _, found := strings.Cut(strings.TrimSpace(rangePart), "-")
	if !found {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startPart), 10, 64)
	if err != nil || start < 0 {
		return 0, 0, false
	}
	sizePart = strings.TrimSpace(sizePart)
	if sizePart == "*" {
		return start, 0, true
	}
	size, err := strconv.ParseInt(sizePart, 10, 64)
	if err != nil || size <= 0 {
		return start, 0, false
	}
	return start, size, true
}

// geoProgressWriter reports cumulative progress while copying a database.
type geoProgressWriter struct {
	dst     io.Writer
	lib     *GeoLibrary
	month   string
	written int64
}

func (w *geoProgressWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if n > 0 {
		w.written += int64(n)
		if w.lib != nil {
			w.lib.setProgress(w.month, w.written, 0)
		}
	}
	return n, err
}

// geoHTTPStatusError carries the response status of a download so the month
// fallback can tell "not published yet" from a real failure.
type geoHTTPStatusError struct {
	status int
}

func (e *geoHTTPStatusError) Error() string {
	return fmt.Sprintf("geoip download: HTTP %d", e.status)
}

// NormalizeGeoMonth validates a YYYY-MM value. An empty value selects the
// current UTC month.
func NormalizeGeoMonth(raw string, now time.Time) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return now.UTC().Format(geoMonthLayout), nil
	}
	if len(raw) != len(geoMonthLayout) || raw[4] != '-' {
		return "", fmt.Errorf("%w: %q is not YYYY-MM", ErrGeoInvalidMonth, raw)
	}
	parsed, err := time.Parse(geoMonthLayout, raw)
	if err != nil {
		return "", fmt.Errorf("%w: %q is not YYYY-MM", ErrGeoInvalidMonth, raw)
	}
	return parsed.Format(geoMonthLayout), nil
}

// geoMonthCandidates lists the requested month followed by the earlier months
// that are tried when a database has not been published yet.
func geoMonthCandidates(month string) []string {
	base, err := time.Parse(geoMonthLayout, month)
	if err != nil {
		return []string{month}
	}
	months := make([]string, 0, geoMonthFallbacks+1)
	for i := 0; i <= geoMonthFallbacks; i++ {
		months = append(months, base.AddDate(0, -i, 0).Format(geoMonthLayout))
	}
	return months
}

// ValidateGeoURLTemplate normalises a download template. An empty string selects
// the default template; otherwise the value must be an absolute http(s) URL
// containing the {month} placeholder.
func ValidateGeoURLTemplate(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > MaxGeoURLTemplateBytes {
		return "", fmt.Errorf("%w: template must not exceed %d bytes", ErrGeoInvalidURLTemplate, MaxGeoURLTemplateBytes)
	}
	if !strings.Contains(raw, "{month}") {
		return "", fmt.Errorf("%w: template must contain {month}", ErrGeoInvalidURLTemplate)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrGeoInvalidURLTemplate, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("%w: scheme must be http or https", ErrGeoInvalidURLTemplate)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("%w: template must be an absolute URL", ErrGeoInvalidURLTemplate)
	}
	return raw, nil
}

// RenderGeoURL fills the month placeholder of a template.
func RenderGeoURL(template, month string) string {
	if template == "" {
		template = DefaultGeoURLTemplate
	}
	return strings.ReplaceAll(template, "{month}", month)
}

// readGeoDatabase loads a database file, transparently decompressing gzip. A
// plain .mmdb file is accepted too, selected by the gzip magic rather than the
// file name. The decompressed size is capped so a gzip bomb cannot exhaust
// memory.
func readGeoDatabase(path string) ([]byte, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false, fmt.Errorf("collect: open %q: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	header := make([]byte, 2)
	if _, err := io.ReadFull(file, header); err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrGeoInvalidDatabase, err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, false, fmt.Errorf("collect: rewind %q: %w", path, err)
	}

	var reader io.Reader = file
	compressed := header[0] == 0x1f && header[1] == 0x8b
	if compressed {
		zr, err := gzip.NewReader(file)
		if err != nil {
			return nil, false, fmt.Errorf("%w: %v", ErrGeoInvalidDatabase, err)
		}
		defer func() { _ = zr.Close() }()
		reader = zr
	}

	data, err := io.ReadAll(io.LimitReader(reader, geoMaxDatabaseBytes+1))
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrGeoInvalidDatabase, err)
	}
	if int64(len(data)) > geoMaxDatabaseBytes {
		return nil, false, fmt.Errorf("%w: database exceeds %d bytes", ErrGeoDatabaseTooLarge, geoMaxDatabaseBytes)
	}
	if len(data) == 0 {
		return nil, false, fmt.Errorf("%w: empty database", ErrGeoInvalidDatabase)
	}
	return data, compressed, nil
}

// sanitizeGeoError turns a task error into a single-line message that is safe to
// show in the settings page: no control characters and a bounded length, so a
// long or multi-line transport error cannot break the layout or flood the UI.
func sanitizeGeoError(err error) string {
	if err == nil {
		return ""
	}
	message := strings.Join(strings.Fields(err.Error()), " ")
	if len(message) > 300 {
		message = message[:300]
	}
	return message
}
