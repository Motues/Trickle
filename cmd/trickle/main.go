// Command trickle is the single binary that serves the tracker, the JSON API
// and (from M5) the Vue dashboard.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/httpapi"
	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/internal/retention"
	"github.com/Motues/trickle/internal/store"
	"github.com/Motues/trickle/tracker"
	"github.com/Motues/trickle/web"
)

// version is injected at build time: -ldflags "-X main.version=v0.1.0".
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "trickle:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		dbPath      = flag.String("db", "", "SQLite database path (overrides TRICKLE_DB)")
		addr        = flag.String("addr", "", "listen address (overrides TRICKLE_ADDR)")
		migrateDown = flag.Bool("migrate-down", false, "roll back every migration and exit (destructive)")
		showVersion = flag.Bool("version", false, "print the version and exit")
		createSite  = flag.String("create-website", "", "create a website with this name, print its ID and exit")
		createUser  = flag.String("create-user", "", "create a dashboard user with this username and exit")
		userPass    = flag.String("user-password", "", "password for -create-user (generated when empty)")
		backupPath  = flag.String("backup", "", "write a consistent database snapshot to this path and exit")
	)
	flag.Parse()

	if *showVersion {
		fmt.Println("trickle", version)
		return nil
	}
	if err := validateModes(
		modeFlag{name: "-backup", set: *backupPath != ""},
		modeFlag{name: "-migrate-down", set: *migrateDown},
		modeFlag{name: "-create-website", set: *createSite != ""},
		modeFlag{name: "-create-user", set: *createUser != ""},
	); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *dbPath != "" {
		cfg.DBPath = *dbPath
	}
	if *addr != "" {
		cfg.Addr = *addr
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	// -backup opens the database without migrating, so it can snapshot a live
	// server (or an older schema before an upgrade) and never mutates the source.
	if *backupPath != "" {
		return backupDatabase(cfg.DBPath, *backupPath, logger, os.Stdout)
	}

	storeOpts := store.DefaultOptions()
	storeOpts.MigrateBackup = cfg.MigrateBackup
	storeOpts.MigrateBackupKeep = cfg.MigrateBackupKeep
	storeOpts.Logger = logger
	st, err := store.Open(cfg.DBPath, storeOpts)
	if err != nil {
		return err
	}
	defer func() {
		if err := st.Close(); err != nil {
			logger.Error("close database", "err", err)
		}
	}()

	if *migrateDown {
		if err := st.MigrateDown(context.Background()); err != nil {
			return err
		}
		logger.Warn("all migrations rolled back", "db", cfg.DBPath)
		return nil
	}

	if *createSite != "" {
		site, err := st.CreateWebsite(context.Background(), *createSite, "", "UTC")
		if err != nil {
			return err
		}
		fmt.Printf("website_id=%s\n", site.ID)
		return nil
	}

	if *createUser != "" {
		password := *userPass
		generated := false
		if password == "" {
			var err error
			password, err = auth.GeneratePassword(18)
			if err != nil {
				return err
			}
			generated = true
		}
		hash, err := auth.HashPassword(password)
		if err != nil {
			return err
		}
		user, err := st.CreateUser(context.Background(), *createUser, hash, "admin")
		if err != nil {
			return err
		}
		fmt.Printf("user_id=%s\nusername=%s\n", user.ID, user.Username)
		if generated {
			fmt.Printf("password=%s\n", password)
		}
		return nil
	}

	secret, err := resolveSecret(st, cfg.Secret)
	if err != nil {
		return err
	}

	if err := auth.EnsureAdmin(context.Background(), st, cfg.AdminPassword, logger); err != nil {
		return err
	}

	// The managed city database directory must exist before the settings page
	// can offer a download; a failure is not fatal, the download reports it.
	if err := os.MkdirAll(cfg.GeoIPStorageDir(), 0o755); err != nil {
		logger.Warn("create geoip directory; city database downloads will fail",
			"dir", cfg.GeoIPStorageDir(),
			"err", err,
		)
	}

	geo := openGeo(logger, cfg)
	defer func() {
		if err := geo.Close(); err != nil {
			logger.Warn("close geoip", "err", err)
		}
	}()

	ing := ingest.New(st, ingest.Options{
		QueueSize:     cfg.QueueSize,
		BatchSize:     cfg.BatchSize,
		FlushInterval: cfg.FlushInterval,
		Logger:        logger,
	})
	ing.Start()

	ret := retention.New(st, retention.Options{
		RetentionDays:   cfg.RetentionDays,
		Interval:        cfg.RetentionInterval,
		VacuumThreshold: cfg.RetentionVacuumThreshold,
		Logger:          logger,
	})
	if cfg.RetentionDays > 0 {
		logger.Info("data retention enabled",
			"days", cfg.RetentionDays,
			"interval", cfg.RetentionInterval,
			"vacuumThreshold", cfg.RetentionVacuumThreshold,
		)
	}
	ret.Start()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := ret.Stop(ctx); err != nil {
			logger.Warn("stop retention", "err", err)
		}
	}()

	geoConfig := loadGeoConfig(st, logger)
	col := collect.New(st, ing, geo, collect.Options{
		Secret:              secret,
		SaltRotation:        cfg.SaltRotation,
		DisableBotCheck:     cfg.DisableBotCheck,
		IgnoreLocalhost:     cfg.IgnoreLocalhost,
		Logger:              logger,
		GeoProvider:         geoConfig.Provider,
		GeoToken:            geoConfig.Token,
		QueryParams:         cfg.QueryParams,
		QueryParamAllowlist: cfg.QueryParamAllowlist,
	})
	logger.Info("geoip provider", "provider", geoConfig.Provider)

	authMgr := auth.NewManager(secret, cfg.SessionTTL, st)
	analyticsSvc := analytics.New(st, analytics.Options{Logger: logger})

	webFS, hasDashboard := web.Dist()
	if !hasDashboard {
		logger.Warn("dashboard assets are missing; run pnpm --dir web run build and rebuild to serve the UI")
	}

	api := httpapi.New(httpapi.Deps{
		Config:    cfg,
		Store:     st,
		Collector: col,
		Ingester:  ing,
		Auth:      authMgr,
		Analytics: analyticsSvc,
		Retention: ret,
		Logger:    logger,
		Version:   version,
		WebFS:     webFS,
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	// Read/write deadlines are applied per route by the HTTP API: the JSON API
	// keeps the short 15 s/20 s budgets while slow GeoIP uploads and long CSV
	// exports get a much longer one.

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("listening",
			"addr", cfg.Addr,
			"db", cfg.DBPath,
			"tracker", "umami-"+tracker.Version,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	httpCtx, cancelHTTP := context.WithTimeout(context.Background(), 10*time.Second)
	if err := srv.Shutdown(httpCtx); err != nil {
		logger.Warn("http shutdown", "err", err)
	}
	cancelHTTP()

	// Give the ingest queue its own budget: a slow HTTP drain must not eat the
	// time available to flush accepted events.
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), 30*time.Second)
	if err := ing.Stop(drainCtx); err != nil {
		logger.Warn("ingest drain", "err", err)
	}
	cancelDrain()

	stats := ing.Stats()
	logger.Info("stopped", "written", stats.Written, "batches", stats.Batches, "failed", stats.Failed)
	return nil
}

// modeFlag names one action that cannot be combined with another. The -backup,
// -create-website, -create-user and -migrate-down flags each run a one-off
// action and exit; running two at once would be ambiguous (for example, whether
// a backup should happen before or after -migrate-down destroys the schema).
type modeFlag struct {
	name string
	set  bool
}

func validateModes(flags ...modeFlag) error {
	var set []string
	for _, flag := range flags {
		if flag.set {
			set = append(set, flag.name)
		}
	}
	if len(set) > 1 {
		return fmt.Errorf("%s cannot be combined", strings.Join(set, " and "))
	}
	return nil
}

// backupDatabase writes a consistent snapshot of dbPath to dst with VACUUM
// INTO. It opens the database without running migrations, so a backup taken
// while another Trickle process is serving traffic reflects that process's
// current schema and committed data. The target must not exist yet.
func backupDatabase(dbPath, dst string, logger *slog.Logger, out io.Writer) error {
	if logger == nil {
		logger = slog.Default()
	}
	if dbPath == "" {
		return errors.New("backup: database path is empty")
	}
	if dst == "" {
		return errors.New("backup: backup path is empty")
	}
	info, err := os.Stat(dbPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("backup: database %s does not exist", dbPath)
		}
		return fmt.Errorf("backup: inspect database: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("backup: database %s is a directory", dbPath)
	}

	opts := store.DefaultOptions()
	opts.SkipMigrate = true
	// The source stays owned by the running server; do not make this short
	// process wait for its WAL readers during shutdown.
	opts.SkipCloseCheckpoint = true
	opts.Logger = logger
	st, err := store.Open(dbPath, opts)
	if err != nil {
		return fmt.Errorf("backup: open database: %w", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			logger.Warn("close backup source", "err", err)
		}
	}()

	if err := st.VacuumInto(context.Background(), dst); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	if snapshot, err := os.Stat(dst); err == nil {
		fmt.Fprintf(out, "backup written: %s (%d bytes)\n", dst, snapshot.Size())
	} else {
		fmt.Fprintf(out, "backup written: %s\n", dst)
	}
	logger.Info("backup created", "backup", dst, "db", dbPath)
	return nil
}

// minSecretBytes is the shortest accepted TRICKLE_SECRET. The secret is the
// only thing standing between an attacker and a forged administrator session,
// so a short value must fail loudly instead of silently weakening every token.
const minSecretBytes = 32

// openGeo picks the local database. The priority is the explicitly configured
// MaxMind file, then the city database the settings page installed, then the
// country database compiled into the binary. Geolocation is optional: a broken
// database is logged and collection continues without it.
func openGeo(logger *slog.Logger, cfg config.Config) *collect.Geo {
	if cfg.GeoIPDB != "" {
		geo, err := collect.OpenGeo(cfg.GeoIPDB)
		if err == nil {
			logger.Info("geoip enabled",
				"source", collect.GeoSourceFile,
				"path", cfg.GeoIPDB,
				"scope", scopeOf(geo),
			)
			return geo
		}
		logger.Warn("geoip database unusable; trying the managed copy", "path", cfg.GeoIPDB, "err", err)
	}

	managedPath := collect.ManagedGeoPath(cfg.GeoIPStorageDir())
	if _, err := os.Stat(managedPath); err == nil {
		geo, err := collect.OpenManagedGeo(managedPath)
		if err == nil {
			logger.Info("geoip enabled",
				"source", collect.GeoSourceManaged,
				"path", managedPath,
				"scope", scopeOf(geo),
			)
			return geo
		}
		logger.Warn("managed geoip database unusable; trying the embedded copy",
			"path", managedPath,
			"err", err,
		)
	} else if !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("inspect managed geoip database", "path", managedPath, "err", err)
	}

	if !cfg.GeoIPEmbedded {
		return nil
	}
	geo, err := collect.OpenEmbeddedGeo()
	if err != nil {
		logger.Warn("embedded geoip unusable", "err", err)
		return nil
	}
	logger.Info("geoip enabled", "source", collect.GeoSourceEmbedded, "scope", "country")
	return geo
}

// scopeOf describes what a database can answer, for the startup log.
func scopeOf(geo *collect.Geo) string {
	if geo != nil && geo.HasCity() {
		return "city"
	}
	return "country"
}

// loadGeoConfig reads the persisted geoip provider. The token is intentionally
// never logged: only the provider name is reported at startup. Missing or
// invalid configurations fall back to the local database so the server always
// starts.
func loadGeoConfig(st *store.Store, logger *slog.Logger) collect.GeoConfiguration {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	raw, err := st.GetSetting(ctx, collect.GeoSettingKey)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			logger.Warn("read geoip setting; using the local database", "err", err)
		}
		return collect.GeoConfiguration{Provider: collect.GeoProviderLocal}
	}

	conf, err := collect.ParseGeoConfiguration(raw)
	if err != nil {
		logger.Warn("invalid geoip setting; using the local database", "err", err)
		return collect.GeoConfiguration{Provider: collect.GeoProviderLocal}
	}
	if conf.Provider == collect.GeoProviderIPInfo && conf.Token == "" {
		logger.Warn("geoip provider ipinfo has no token; using the local database")
		return collect.GeoConfiguration{Provider: collect.GeoProviderLocal}
	}
	return conf
}

// resolveSecret returns the HMAC key, generating and persisting one on first
// start so session IDs survive restarts and deploys.
func resolveSecret(st *store.Store, configured string) ([]byte, error) {
	if configured != "" {
		if len(configured) < minSecretBytes {
			return nil, fmt.Errorf("config: TRICKLE_SECRET must be at least %d bytes", minSecretBytes)
		}
		return []byte(configured), nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	value, err := st.GetOrCreateSetting(ctx, "secret", func() (string, error) {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("generate secret: %w", err)
		}
		return hex.EncodeToString(buf), nil
	})
	if err != nil {
		return nil, err
	}
	return []byte(value), nil
}
