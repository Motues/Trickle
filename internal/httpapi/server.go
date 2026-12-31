// Package httpapi wires the HTTP surface: the collection endpoints used by the
// Umami tracker, the tracker script itself, the dashboard API and a health
// check.
package httpapi

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/internal/retention"
	"github.com/Motues/trickle/internal/store"
	"github.com/Motues/trickle/internal/webhook"
)

// Deps are the dependencies shared by all handlers.
type Deps struct {
	Config    config.Config
	Store     *store.Store
	Collector *collect.Collector
	Ingester  *ingest.Ingester
	Auth      *auth.Manager
	Analytics *analytics.Service
	// Retention serves the storage status and pause/resume controls. Nil makes
	// those endpoints answer 503 instead of crashing older test servers.
	Retention *retention.Manager
	// Webhooks delivers outbound notifications and runs the summary/anomaly
	// scheduler. Nil makes the webhook test endpoint answer 503.
	Webhooks *webhook.Manager
	Logger   *slog.Logger
	Version  string
	// WebFS optionally serves the built Vue dashboard. Nil means the binary was
	// built without web/dist (or the checkout has no build); `/` then returns a
	// helpful 404 instead of the SPA.
	WebFS fs.FS
}

// Server holds the dependencies shared by all handlers.
type Server struct {
	cfg       config.Config
	st        *store.Store
	col       *collect.Collector
	ing       *ingest.Ingester
	auth      *auth.Manager
	analytics *analytics.Service
	retention *retention.Manager
	webhooks  *webhook.Manager
	log       *slog.Logger
	version   string
	started   time.Time
	cache     *responseCache
	limiter   *loginLimiter
	// totpLimiter bounds failed second-factor attempts per account separately
	// from the password/IP limiter so password failures and TOTP guessing do
	// not share one budget.
	totpLimiter *loginLimiter
	// shareLimiter throttles public password unlocks separately from dashboard
	// logins, so a brute-force attack on one share link cannot lock the admin
	// out of the dashboard (and vice versa).
	shareLimiter *loginLimiter
	// ingestLimit throttles the public collection endpoints per client IP.
	// Nil disables throttling.
	ingestLimit *tokenLimiter
	// inflight bounds concurrent collection requests. Nil disables the cap.
	inflight chan struct{}
	// geoLib owns the city database downloaded or uploaded from the settings
	// page.
	geoLib *collect.GeoLibrary
	// badgeLimit throttles public badge requests per client IP. Nil disables
	// throttling (tests replace it to exercise 429 responses cheaply).
	badgeLimit *tokenLimiter
	// tokenUsage throttles last_used_at writes for read-only API tokens.
	tokenUsage *usageTracker
	web        fs.FS
	handler    http.Handler
	// exportStream is overridden by tests to inject a mid-stream failure.
	exportStream func(io.Writer, *analytics.ExportPlan) error
	// ioTimeouts are the per-route read/write deadlines. The HTTP server leaves
	// its global ReadTimeout/WriteTimeout unset so long uploads and exports can
	// opt out of the short defaults without weakening every other endpoint.
	ioTimeouts ioTimeouts
	// obs holds request metrics and the recent-write-failure window used by
	// /metrics and /readyz.
	obs *observability
}

// ioTimeouts groups the read/write deadlines applied per route. A zero value
// disables that deadline.
type ioTimeouts struct {
	DefaultRead  time.Duration
	DefaultWrite time.Duration
	UploadRead   time.Duration
	UploadWrite  time.Duration
	ExportRead   time.Duration
	ExportWrite  time.Duration
}

const (
	defaultReadTimeout  = 15 * time.Second
	defaultWriteTimeout = 20 * time.Second
	uploadTimeout       = 30 * time.Minute
	exportTimeout       = 30 * time.Minute
)

// Public badge requests are throttled per client IP. A README badge is loaded
// by GitHub's image proxy and by readers' browsers, so 120/min with one minute
// of burst absorbs normal traffic while bounding a flood.
const (
	badgeRatePerMin = 120
	badgeBurst      = 120
)

func defaultIOTimeouts() ioTimeouts {
	return ioTimeouts{
		DefaultRead:  defaultReadTimeout,
		DefaultWrite: defaultWriteTimeout,
		UploadRead:   uploadTimeout,
		UploadWrite:  uploadTimeout,
		ExportRead:   defaultReadTimeout,
		ExportWrite:  exportTimeout,
	}
}

// New builds the router.
func New(deps Deps) *Server {
	s := &Server{
		cfg:          deps.Config,
		st:           deps.Store,
		col:          deps.Collector,
		ing:          deps.Ingester,
		auth:         deps.Auth,
		analytics:    deps.Analytics,
		retention:    deps.Retention,
		webhooks:     deps.Webhooks,
		log:          deps.Logger,
		version:      deps.Version,
		started:      time.Now(),
		cache:        newResponseCache(30*time.Second, 256),
		limiter:      newLoginLimiter(5, 15*time.Minute),
		totpLimiter:  newLoginLimiter(5, 15*time.Minute),
		shareLimiter: newLoginLimiter(5, 15*time.Minute),
		badgeLimit:   newTokenLimiter(badgeRatePerMin, badgeBurst),
		tokenUsage:   newUsageTracker(),
		web:          deps.WebFS,
		ioTimeouts:   defaultIOTimeouts(),
	}
	s.ingestLimit = newTokenLimiter(deps.Config.IngestRatePerMin, deps.Config.IngestBurst)
	if deps.Config.MaxInflight > 0 {
		s.inflight = make(chan struct{}, deps.Config.MaxInflight)
	}
	// The managed database lives next to the SQLite file unless configured
	// elsewhere. Building the library here keeps the collector the only party
	// that swaps the live database.
	s.geoLib = collect.NewGeoLibrary(collect.GeoLibraryOptions{
		Dir:            deps.Config.GeoIPStorageDir(),
		Store:          deps.Store,
		Swapper:        deps.Collector,
		FallbackFile:   deps.Config.GeoIPDB,
		Embedded:       deps.Config.GeoIPEmbedded,
		Logger:         deps.Logger,
		AutoUpdate:     deps.Config.GeoIPAutoUpdate,
		UpdateInterval: deps.Config.GeoIPUpdateInterval,
		ExpectedSHA256: deps.Config.GeoIPChecksumSHA256,
		OnUpdateFailure: func(err error) {
			if s.webhooks != nil && err != nil {
				s.webhooks.EmitGeoIPFailure(context.Background(), err)
			}
		},
	})
	s.obs = newObservability()
	s.handler = s.routes()
	return s
}

// StartGeoAutoUpdate starts the managed city-database update loop when
// TRICKLE_GEOIP_AUTO_UPDATE is enabled. It returns immediately.
func (s *Server) StartGeoAutoUpdate(ctx context.Context) {
	if s != nil && s.geoLib != nil {
		s.geoLib.StartAutoUpdate(ctx)
	}
}

// Handler returns the root http.Handler.
func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) routes() http.Handler {
	mux := chi.NewRouter()
	mux.Use(middleware.Recoverer)
	mux.Use(s.withRequestID)
	mux.Use(s.securityHeaders)
	mux.Use(s.requestDeadlines)
	mux.Use(s.observeRequests)
	mux.Use(s.accessLog)
	mux.Use(s.compress)
	mux.Use(s.csrfProtection)

	mux.Get("/healthz", s.handleHealth)
	mux.Get("/readyz", s.handleReady)
	mux.Get("/metrics", s.handlePrometheusMetrics)
	mux.Get("/script.js", s.handleScript)
	mux.Head("/script.js", s.handleScript)

	// Registered with Handle (not Post) so the CORS wrapper also sees the
	// preflight OPTIONS request before chi's method routing rejects it. The
	// in-flight cap and per-IP throttle wrap the collector, not the preflight.
	mux.Handle("/api/send", s.withCORS(s.limitInflight(s.limitCollection(s.handleSend))))
	mux.Handle("/api/batch", s.withCORS(s.limitInflight(s.limitCollection(s.handleBatch))))

	mux.Get("/badge/{websiteID}.svg", s.handleBadge)
	mux.Head("/badge/{websiteID}.svg", s.handleBadge)

	mux.Route("/api", func(r chi.Router) {
		r.Get("/auth/status", s.handleAuthStatus)
		r.Post("/auth/login", s.handleLogin)
		r.Post("/auth/login/2fa", s.handleLoginTwoFactor)
		r.Post("/auth/logout", s.handleLogout)

		// Public read-only share endpoints. They never require the dashboard
		// session; password-protected shares use the short-lived grant header.
		r.Get("/public/share/{token}", s.handlePublicShareMeta)
		r.Post("/public/share/{token}/unlock", s.handlePublicShareUnlock)
		r.Get("/public/share/{token}/stats", s.handlePublicShareStats)
		r.Get("/public/share/{token}/pageviews", s.handlePublicSharePageviews)
		r.Get("/public/share/{token}/metrics", s.handlePublicShareMetrics)
		r.Get("/public/share/{token}/annotations", s.handlePublicShareAnnotations)

		// Administrative endpoints: cookie session only. A read-only Bearer
		// token is never accepted here, including for token management.
		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)

			r.Post("/auth/logout-all", s.handleLogoutAll)
			r.Get("/auth/me", s.handleMe)
			r.Patch("/auth/me", s.handleUpdateUsername)
			r.Post("/auth/password", s.handleChangePassword)
			r.Get("/auth/2fa", s.handleTwoFactorStatus)
			r.Post("/auth/2fa/setup", s.handleTwoFactorSetup)
			r.Post("/auth/2fa/enable", s.handleTwoFactorEnable)
			r.Post("/auth/2fa/disable", s.handleTwoFactorDisable)
			r.Post("/auth/2fa/recovery-codes", s.handleRegenerateRecoveryCodes)

			r.Get("/settings/geoip", s.handleGetGeoIPSettings)
			r.Put("/settings/geoip", s.handleUpdateGeoIPSettings)
			r.Post("/settings/geoip/test", s.handleTestGeoIP)

			r.Get("/settings/geoip/local", s.handleGetLocalGeo)
			r.Get("/settings/geoip/local/latest", s.handleCheckLocalGeoLatest)
			r.Put("/settings/geoip/local/source", s.handleUpdateLocalGeoSource)
			r.Post("/settings/geoip/local/download", s.handleDownloadLocalGeo)
			r.Post("/settings/geoip/local/upload", s.handleUploadLocalGeo)
			r.Post("/settings/geoip/local/remove", s.handleRemoveLocalGeo)

			r.Get("/settings/system/storage", s.handleGetStorage)
			r.Post("/settings/system/storage/pause", s.handlePauseRetention)
			r.Post("/settings/system/storage/resume", s.handleResumeRetention)

			r.Get("/settings/webhooks", s.handleListWebhooks)
			r.Post("/settings/webhooks", s.handleCreateWebhook)
			r.Patch("/settings/webhooks/{webhookID}", s.handleUpdateWebhook)
			r.Delete("/settings/webhooks/{webhookID}", s.handleDeleteWebhook)
			r.Post("/settings/webhooks/{webhookID}/rotate-secret", s.handleRotateWebhookSecret)
			r.Post("/settings/webhooks/{webhookID}/test", s.handleTestWebhook)

			r.Post("/websites", s.handleCreateWebsite)
			r.Get("/websites/deleted", s.handleListDeletedWebsites)
			r.Patch("/websites/{websiteID}", s.handleUpdateWebsite)
			r.Delete("/websites/{websiteID}", s.handleDeleteWebsite)
			r.Delete("/websites/{websiteID}/sessions/{sessionID}", s.handleDeleteSession)
			r.Post("/websites/{websiteID}/reset", s.handleResetWebsite)
			r.Post("/websites/{websiteID}/restore", s.handleRestoreWebsite)
			r.Post("/websites/{websiteID}/purge", s.handlePurgeWebsite)

			r.Get("/tokens", s.handleListTokens)
			r.Post("/tokens", s.handleCreateToken)
			r.Post("/tokens/{tokenID}/rotate", s.handleRotateToken)
			r.Delete("/tokens/{tokenID}", s.handleRevokeToken)

			r.Get("/websites/{websiteID}/shares", s.handleListShares)
			r.Post("/websites/{websiteID}/shares", s.handleCreateShare)
			r.Patch("/websites/{websiteID}/shares/{shareID}", s.handleUpdateShare)
			r.Post("/websites/{websiteID}/shares/{shareID}/rotate", s.handleRotateShare)
			r.Delete("/websites/{websiteID}/shares/{shareID}", s.handleRevokeShare)

			r.Get("/segments", s.handleListSegments)
			r.Post("/segments", s.handleCreateSegment)
			r.Patch("/segments/{segmentID}", s.handleUpdateSegment)
			r.Delete("/segments/{segmentID}", s.handleDeleteSegment)

			r.Get("/filter-rules", s.handleListFilterRules)
			r.Post("/filter-rules", s.handleCreateFilterRule)
			r.Patch("/filter-rules/{ruleID}", s.handleUpdateFilterRule)
			r.Delete("/filter-rules/{ruleID}", s.handleDeleteFilterRule)
			r.Post("/filter-rules/preview", s.handlePreviewFilterRule)

			r.Post("/websites/{websiteID}/annotations", s.handleCreateAnnotation)
			r.Patch("/websites/{websiteID}/annotations/{annotationID}", s.handleUpdateAnnotation)
			r.Delete("/websites/{websiteID}/annotations/{annotationID}", s.handleDeleteAnnotation)

			r.Patch("/websites/{websiteID}/errors/{fingerprint}", s.handleUpdateErrorStatus)
		})

		// Read-only endpoints: accept a dashboard session cookie or a
		// read-only API token. requireReadAuth enforces GET/HEAD and scopes
		// tokens to their configured website.
		r.Group(func(r chi.Router) {
			r.Use(s.requireReadAuth)

			readRoutes := []struct {
				pattern string
				handler http.HandlerFunc
			}{
				{"/websites", s.handleListWebsites},
				{"/websites/{websiteID}", s.handleGetWebsite},
				{"/websites/{websiteID}/stats", s.handleStats},
				{"/websites/{websiteID}/overview", s.handleOverview},
				{"/websites/{websiteID}/pageviews", s.handlePageviews},
				{"/websites/{websiteID}/metrics", s.handleMetrics},
				{"/websites/{websiteID}/vitals", s.handleVitals},
				{"/websites/{websiteID}/ai", s.handleAITraffic},
				{"/websites/{websiteID}/events", s.handleEvents},
				{"/websites/{websiteID}/sessions", s.handleSessions},
				{"/websites/{websiteID}/sessions/{sessionID}", s.handleSession},
				{"/websites/{websiteID}/visitors", s.handleVisitorProfile},
				{"/websites/{websiteID}/realtime", s.handleRealtime},
				{"/websites/{websiteID}/realtime/stream", s.handleRealtimeStream},
				{"/websites/{websiteID}/properties", s.handleEventProperties},
				{"/websites/{websiteID}/properties/analysis", s.handlePropertyAnalysis},
				{"/websites/{websiteID}/export", s.handleExport},
				{"/websites/{websiteID}/export/aggregate", s.handleAggregateExport},
				{"/websites/{websiteID}/annotations", s.handleListAnnotations},
				{"/websites/{websiteID}/errors", s.handleErrors},
				{"/websites/{websiteID}/errors/{fingerprint}", s.handleErrorDetail},
			}
			for _, route := range readRoutes {
				r.Get(route.pattern, route.handler)
				r.Head(route.pattern, route.handler)
			}
		})
	})

	mux.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") ||
			strings.HasPrefix(r.URL.Path, "/badge/") ||
			r.URL.Path == "/healthz" ||
			r.URL.Path == "/readyz" ||
			r.URL.Path == "/metrics" ||
			r.URL.Path == "/script.js" {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		s.serveSPA(w, r)
	})
	mux.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	})

	return mux
}

// withCORS answers the browser preflight for the cross-origin tracker. The
// collection endpoints are public by design; the website ID (or the page
// hostname when the ID is omitted) identifies the destination and an unknown
// website is rejected.
func (s *Server) withCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Access-Control-Allow-Origin", "*")
		header.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		header.Set("Access-Control-Allow-Headers", "Content-Type, X-Umami-Cache, X-Umami-Website-Id, X-Umami-Hostname")
		header.Set("Access-Control-Max-Age", "86400")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

// contentSecurityPolicy locks the dashboard down to same-origin assets. The
// built SPA only loads its own hashed JS/CSS plus a data: URL background, so
// 'unsafe-inline' is limited to styles (Vue binds element styles) and scripts
// stay strict.
const contentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; " +
	"font-src 'self'; " +
	"connect-src 'self'; " +
	"object-src 'none'; " +
	"base-uri 'none'; " +
	"frame-ancestors 'none'; " +
	"form-action 'self'"

// securityHeaders applies the browser-side hardening headers to every
// response. frame-ancestors/X-Frame-Options matter because the dashboard has
// destructive actions: framing it would let a third-party page trick a signed
// in administrator into clicking them, which the CSRF header cannot prevent.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=()")
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		// HSTS is only meaningful (and only correct) when the browser reaches
		// the dashboard over HTTPS, which is exactly when the session cookie is
		// marked Secure.
		if s.cfg.CookieSecure {
			header.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// requestDeadlines applies the per-route read/write deadlines. The upload
// endpoint accepts large databases over slow links and the CSV export streams
// an unbounded number of rows, so both get a much longer budget than the JSON
// API.
func (s *Server) requestDeadlines(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read, write := s.timeoutsFor(r.URL.Path)
		controller := http.NewResponseController(w)
		now := time.Now()
		if read > 0 {
			_ = controller.SetReadDeadline(now.Add(read))
		} else {
			_ = controller.SetReadDeadline(time.Time{})
		}
		if write > 0 {
			_ = controller.SetWriteDeadline(now.Add(write))
		} else {
			_ = controller.SetWriteDeadline(time.Time{})
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) timeoutsFor(path string) (read, write time.Duration) {
	t := s.ioTimeouts
	switch {
	case strings.HasPrefix(path, "/api/websites/") && strings.HasSuffix(path, "/realtime/stream"):
		return 0, 0
	case path == "/api/settings/geoip/local/upload":
		return t.UploadRead, t.UploadWrite
	case strings.HasPrefix(path, "/api/websites/") && (strings.HasSuffix(path, "/export") || strings.HasSuffix(path, "/export/aggregate")):
		return t.ExportRead, t.ExportWrite
	default:
		return t.DefaultRead, t.DefaultWrite
	}
}

// limitCollection charges one token per collection request before the body is
// decoded. /api/batch additionally charges for the number of events it
// carries (see handleBatch).
func (s *Server) limitCollection(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.allowIngest(w, r, 1) {
			return
		}
		next(w, r)
	}
}

// limitInflight keeps a flood of collection requests from pinning an unbounded
// number of goroutines while the ingest queue applies backpressure.
func (s *Server) limitInflight(next http.HandlerFunc) http.HandlerFunc {
	if s.inflight == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case s.inflight <- struct{}{}:
			defer func() { <-s.inflight }()
			next(w, r)
		default:
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusServiceUnavailable, "server busy")
		}
	}
}

// allowIngest charges cost tokens to the caller's address and writes a 429
// when the budget is exhausted.
func (s *Server) allowIngest(w http.ResponseWriter, r *http.Request, cost float64) bool {
	if s.ingestLimit == nil {
		return true
	}
	key := collect.ClientIP(r, s.cfg.ClientIPHeader, s.cfg.TrustedProxies)
	if ok, retry := s.ingestLimit.allow(key, cost, time.Now()); !ok {
		seconds := int(math.Ceil(retry.Seconds()))
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeError(w, http.StatusTooManyRequests, "too many collection requests")
		return false
	}
	return true
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// RequestID forwards the id assigned by withRequestID; writeError uses it to
// add requestId to JSON errors without receiving the *http.Request.
func (r *statusRecorder) RequestID() string { return requestIDFromWriter(r.ResponseWriter) }

// Unwrap lets http.ResponseController reach the underlying writer (for
// example to flush a streaming export).
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// slowRequestThreshold promotes a completed request to a warning. The dashboard
// is a small admin UI, so a request over a second means a slow query or a
// struggling disk.
const slowRequestThreshold = time.Second

func isCollectionPath(path string) bool {
	return path == "/api/send" || path == "/api/batch"
}

// peerHost returns the address part of a RemoteAddr value.
func peerHost(remote string) string {
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	return remote
}

// accessLog keeps the log focused on what an operator acts on. Successful
// requests are logged at debug: the public collection endpoints can produce
// thousands of lines per hour, which buries startup messages, warnings and
// errors. Client errors on the dashboard API, server errors and slow requests
// stay visible at their own level.
//
// The logged ip is the resolved client address (honouring the trusted-proxy
// configuration), not the raw TCP peer. Behind a reverse proxy the peer is the
// proxy itself — the 172.x address that used to fill the log — so the peer is
// only printed when it differs from the resolved client.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Health checks would otherwise dominate the log.
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			next.ServeHTTP(w, r)
			return
		}

		rec := &statusRecorder{ResponseWriter: w}
		start := time.Now()
		next.ServeHTTP(rec, r)
		elapsed := time.Since(start)

		level := slog.LevelDebug
		switch {
		case rec.status >= 500:
			level = slog.LevelError
		case rec.status >= 400 && !isCollectionPath(r.URL.Path):
			// Malformed tracker payloads are not actionable; dashboard API
			// client errors are.
			level = slog.LevelWarn
		case elapsed >= slowRequestThreshold:
			level = slog.LevelWarn
		}
		if !s.log.Enabled(r.Context(), level) {
			return
		}

		ip := collect.ClientIP(r, s.cfg.ClientIPHeader, s.cfg.TrustedProxies)
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", elapsed.Milliseconds(),
			"ip", ip,
		}
		if id := requestIDFromContext(r.Context()); id != "" {
			attrs = append(attrs, "request_id", id)
		}
		// "ip=1.2.3.4 peer=172.18.0.1" is how a reverse proxy that does not
		// forward the client address is recognised.
		if peer := peerHost(r.RemoteAddr); peer != "" && peer != ip {
			attrs = append(attrs, "peer", peer)
		}
		s.log.Log(r.Context(), level, "http", attrs...)
	})
}
