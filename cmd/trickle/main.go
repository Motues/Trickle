// Command trickle is the single binary that serves the tracker, the JSON API
// and (from M5) the Vue dashboard.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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
	"text/tabwriter"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/httpapi"
	"github.com/Motues/trickle/internal/importer"
	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/internal/retention"
	"github.com/Motues/trickle/internal/selfcheck"
	"github.com/Motues/trickle/internal/store"
	"github.com/Motues/trickle/internal/webhook"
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
		dbPath        = flag.String("db", "", "SQLite database path (overrides TRICKLE_DB)")
		addr          = flag.String("addr", "", "listen address (overrides TRICKLE_ADDR)")
		migrateDown   = flag.Bool("migrate-down", false, "roll back every migration and exit (destructive)")
		showVersion   = flag.Bool("version", false, "print the version and exit")
		check         = flag.Bool("check", false, "validate configuration, database, embedded assets and GeoIP, then exit (read-only)")
		createSite    = flag.String("create-website", "", "create a website with this name, print its ID and exit")
		createUser    = flag.String("create-user", "", "create a dashboard user with this username and exit")
		userPass      = flag.String("user-password", "", "password for -create-user/-reset-password (generated when empty)")
		backupPath    = flag.String("backup", "", "write a consistent database snapshot to this path and exit")
		listSites     = flag.Bool("list-websites", false, "list all websites (live and in the recycle bin) with row counts and exit")
		resetPass     = flag.String("reset-password", "", "set a password for this dashboard user and revoke their sessions, then exit")
		reset2FA      = flag.String("reset-2fa", "", "disable two-factor authentication for this dashboard user, revoke their sessions and exit")
		purgeSite     = flag.String("purge-website", "", "permanently delete this soft-deleted website and its data (requires -yes)")
		cleanupNow    = flag.Bool("cleanup", false, "run one retention cleanup pass using TRICKLE_RETENTION_DAYS and exit")
		importPath    = flag.String("import", "", "import an Umami or Plausible export file and exit")
		importFormat  = flag.String("import-format", "auto", "import file format: auto, umami or plausible")
		importWebsite = flag.String("import-website", "", "existing website ID to import every record into")
		importDryRun  = flag.Bool("import-dry-run", false, "preview an import without writing to the database")
		importRestart = flag.Bool("import-restart", false, "ignore a saved import checkpoint and start over")
		verifyDB      = flag.String("verify", "", "verify an existing database file (integrity and schema) and exit")
		confirmYes    = flag.Bool("yes", false, "confirm destructive commands such as -purge-website")
		asJSON        = flag.Bool("json", false, "emit machine-readable JSON for the operator commands")
	)
	flag.Parse()

	if *showVersion {
		fmt.Println("trickle", version)
		return nil
	}
	if err := validateModes(
		modeFlag{name: "-backup", set: *backupPath != ""},
		modeFlag{name: "-migrate-down", set: *migrateDown},
		modeFlag{name: "-check", set: *check},
		modeFlag{name: "-create-website", set: *createSite != ""},
		modeFlag{name: "-create-user", set: *createUser != ""},
		modeFlag{name: "-list-websites", set: *listSites},
		modeFlag{name: "-reset-password", set: *resetPass != ""},
		modeFlag{name: "-reset-2fa", set: *reset2FA != ""},
		modeFlag{name: "-purge-website", set: *purgeSite != ""},
		modeFlag{name: "-cleanup", set: *cleanupNow},
		modeFlag{name: "-import", set: *importPath != ""},
		modeFlag{name: "-verify", set: *verifyDB != ""},
	); err != nil {
		return err
	}
	if *importPath == "" && (*importFormat != "auto" || *importWebsite != "" || *importDryRun || *importRestart) {
		return errors.New("-import-format, -import-website, -import-dry-run and -import-restart require -import")
	}

	if *check {
		return selfcheck.Run(context.Background(), os.Stdout, *dbPath, *addr)
	}
	if *verifyDB != "" {
		return verifyDatabaseFile(context.Background(), *verifyDB, *asJSON, os.Stdout)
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

	logger := newLogger(cfg)
	slog.SetDefault(logger)

	// -backup opens the database without migrating, so it can snapshot a live
	// server (or an older schema before an upgrade) and never mutates the source.
	if *backupPath != "" {
		return backupDatabase(cfg.DBPath, *backupPath, logger, os.Stdout)
	}

	storeOpts := store.DefaultOptions()
	storeOpts.MigrateBackup = cfg.MigrateBackup
	storeOpts.MigrateBackupKeep = cfg.MigrateBackupKeep
	// One-off administrative flags are short-lived and intentionally allowed to
	// operate against a database that a serving instance currently holds.
	if *migrateDown || *createSite != "" || *createUser != "" || *listSites || *resetPass != "" || *reset2FA != "" || *purgeSite != "" || *cleanupNow || *importPath != "" {
		storeOpts.SkipLock = true
	}
	storeOpts.CacheSizeKiB = cfg.DBCacheMiB * 1024
	storeOpts.ReadCacheSizeKiB = cfg.DBReadCacheMiB * 1024
	storeOpts.ReadConns = cfg.DBReadConns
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
		user, err := st.CreateUserWithPasswordChange(context.Background(), *createUser, hash, "admin", generated)
		if err != nil {
			return err
		}
		fmt.Printf("user_id=%s\nusername=%s\n", user.ID, user.Username)
		if generated {
			fmt.Printf("password=%s\n", password)
		}
		return nil
	}
	if *listSites {
		return listWebsitesCLI(context.Background(), st, *asJSON, os.Stdout)
	}
	if *resetPass != "" {
		return resetPasswordCLI(context.Background(), st, *resetPass, *userPass, *asJSON, os.Stdout)
	}
	if *reset2FA != "" {
		return resetTwoFactorCLI(context.Background(), st, *reset2FA, *asJSON, os.Stdout)
	}
	if *purgeSite != "" {
		return purgeWebsiteCLI(context.Background(), st, *purgeSite, *confirmYes, *asJSON, os.Stdout)
	}
	if *cleanupNow {
		return cleanupCLI(context.Background(), st, cfg, logger, *asJSON, os.Stdout)
	}
	if *importPath != "" {
		return importCLI(context.Background(), st, *importPath, importer.Options{
			Format:          *importFormat,
			TargetWebsiteID: *importWebsite,
			DryRun:          *importDryRun,
			Restart:         *importRestart,
		}, *asJSON, os.Stdout)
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

	analyticsSvc := analytics.New(st, analytics.Options{Logger: logger})
	notifications := webhook.New(st, analyticsSvc, webhook.Options{Logger: logger})

	ing := ingest.New(st, ingest.Options{
		QueueSize:     cfg.QueueSize,
		BatchSize:     cfg.BatchSize,
		FlushInterval: cfg.FlushInterval,
		Logger:        logger,
		OnWriteFailure: func(failure ingest.WriteFailure) {
			notifications.EmitWriteFailure(context.Background(), failure.Kind, failure.WebsiteID,
				failure.Events, failure.Sessions, failure.Attempts, failure.Err)
		},
	})
	ing.Start()

	ret := retention.New(st, retention.Options{
		RetentionDays:      cfg.RetentionDays,
		ErrorsEnabled:      cfg.ErrorsEnabled,
		ErrorRetentionDays: cfg.ErrorRetentionDays,
		Interval:           cfg.RetentionInterval,
		VacuumThreshold:    cfg.RetentionVacuumThreshold,
		Logger:             logger,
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
		EnableClientSalt:    cfg.EnableClientSalt,
		DisableBotCheck:     cfg.DisableBotCheck,
		IgnoreLocalhost:     cfg.IgnoreLocalhost,
		Logger:              logger,
		GeoProvider:         geoConfig.Provider,
		GeoToken:            geoConfig.Token,
		GeoAllowInsecure:    geoConfig.AllowInsecure,
		QueryParams:         cfg.QueryParams,
		QueryParamAllowlist: cfg.QueryParamAllowlist,
		ErrorsEnabled:       cfg.ErrorsEnabled,
	})
	logger.Info("geoip provider", "provider", geoConfig.Provider)

	authMgr := auth.NewManager(secret, cfg.SessionTTL, st)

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
		Webhooks:  notifications,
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
	api.StartGeoAutoUpdate(ctx)
	notifications.Start(ctx)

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

func writeJSONResult(out io.Writer, value any) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(value)
}

func listWebsitesCLI(ctx context.Context, st *store.Store, asJSON bool, out io.Writer) error {
	usage, err := st.ListWebsiteUsage(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSONResult(out, map[string]any{"websites": usage})
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tDOMAIN\tEVENTS\tSESSIONS\tSTATE")
	for _, u := range usage {
		state := "live"
		if u.DeletedAt != nil {
			state = "deleted@" + time.Unix(*u.DeletedAt, 0).UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%s\n", u.ID, u.Name, u.Domain, u.Events, u.Sessions, state)
	}
	return tw.Flush()
}

func resetPasswordCLI(ctx context.Context, st *store.Store, username, password string, asJSON bool, out io.Writer) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("reset-password: username is empty")
	}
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
	user, err := st.SetPasswordByUsername(ctx, username, hash, generated)
	if err != nil {
		return fmt.Errorf("reset-password: %w", err)
	}
	if _, err := st.RevokeUserAuthSessions(ctx, user.ID, time.Now().Unix()); err != nil {
		return fmt.Errorf("reset-password: %w", err)
	}
	if asJSON {
		payload := map[string]any{
			"userId":             user.ID,
			"username":           user.Username,
			"mustChangePassword": user.MustChangePassword,
		}
		if generated {
			payload["password"] = password
		}
		return writeJSONResult(out, payload)
	}
	fmt.Fprintf(out, "user_id=%s\nusername=%s\n", user.ID, user.Username)
	if generated {
		fmt.Fprintf(out, "password=%s\n", password)
	}
	fmt.Fprintf(out, "must_change_password=%t\n", user.MustChangePassword)
	return nil
}

// resetTwoFactorCLI is the offline unlock for a lost authenticator or a
// changed TRICKLE_SECRET. It removes the TOTP secret, recovery codes and
// pending challenges, then revokes every dashboard session of the account.
func resetTwoFactorCLI(ctx context.Context, st *store.Store, username string, asJSON bool, out io.Writer) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("reset-2fa: username is empty")
	}
	user, err := st.GetUserByUsername(ctx, username)
	if err != nil {
		return fmt.Errorf("reset-2fa: %w", err)
	}
	if err := st.DisableTOTP(ctx, user.ID); err != nil {
		return fmt.Errorf("reset-2fa: %w", err)
	}
	if _, err := st.RevokeUserAuthSessions(ctx, user.ID, time.Now().Unix()); err != nil {
		return fmt.Errorf("reset-2fa: %w", err)
	}
	if asJSON {
		return writeJSONResult(out, map[string]any{
			"userId":         user.ID,
			"username":       user.Username,
			"twoFactorReset": true,
		})
	}
	fmt.Fprintf(out, "user_id=%s\nusername=%s\ntwo_factor_reset=true\n", user.ID, user.Username)
	return nil
}

func purgeWebsiteCLI(ctx context.Context, st *store.Store, id string, confirmed, asJSON bool, out io.Writer) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("purge-website: website id is empty")
	}
	if !confirmed {
		return fmt.Errorf("purge-website: refusing to permanently delete %s without -yes", id)
	}
	result, err := st.PurgeWebsite(ctx, id)
	if err != nil {
		return fmt.Errorf("purge-website: %w", err)
	}
	if err := st.ReclaimSpace(ctx); err != nil {
		return fmt.Errorf("purge-website: reclaim space: %w", err)
	}
	if asJSON {
		return writeJSONResult(out, result)
	}
	fmt.Fprintf(out, "events_deleted=%d\nsessions_deleted=%d\ntokens_deleted=%d\n",
		result.EventsDeleted, result.SessionsDeleted, result.TokensDeleted)
	return nil
}

type cleanupResult struct {
	Cutoff          int64 `json:"cutoff"`
	EventsDeleted   int64 `json:"eventsDeleted"`
	SessionsDeleted int64 `json:"sessionsDeleted"`
	Batches         int   `json:"batches"`
	Vacuumed        bool  `json:"vacuumed"`
	DurationMs      int64 `json:"durationMs"`
}

func cleanupCLI(ctx context.Context, st *store.Store, cfg config.Config, logger *slog.Logger, asJSON bool, out io.Writer) error {
	if cfg.RetentionDays <= 0 {
		return errors.New("cleanup: TRICKLE_RETENTION_DAYS is 0 (disabled); set a positive number of days")
	}
	mgr := retention.New(st, retention.Options{
		RetentionDays:   cfg.RetentionDays,
		Interval:        cfg.RetentionInterval,
		VacuumThreshold: cfg.RetentionVacuumThreshold,
		Logger:          logger,
	})
	res, err := mgr.RunOnce(ctx)
	if err != nil {
		return fmt.Errorf("cleanup: %w", err)
	}
	view := cleanupResult{
		Cutoff:          res.Cutoff,
		EventsDeleted:   res.EventsDeleted,
		SessionsDeleted: res.SessionsDeleted,
		Batches:         res.Batches,
		Vacuumed:        res.Vacuumed,
		DurationMs:      res.Duration.Milliseconds(),
	}
	if asJSON {
		return writeJSONResult(out, view)
	}
	fmt.Fprintf(out, "cutoff=%d\nevents_deleted=%d\nsessions_deleted=%d\nbatches=%d\nvacuumed=%t\nduration_ms=%d\n",
		view.Cutoff, view.EventsDeleted, view.SessionsDeleted, view.Batches, view.Vacuumed, view.DurationMs)
	return nil
}

func importCLI(ctx context.Context, st *store.Store, path string, opts importer.Options, asJSON bool, out io.Writer) error {
	result, err := importer.Run(ctx, st, path, opts)
	if err != nil {
		return fmt.Errorf("import: %w", err)
	}
	if asJSON {
		return writeJSONResult(out, result)
	}
	fmt.Fprintf(out, "format=%s\ndry_run=%t\nwebsites_matched=%d\nwebsites_created=%s\nsessions=%d\nevents=%d\nevents_inserted=%d\nevents_duplicate=%d\nevents_skipped=%d\nrecords_processed=%d\nresumed_from=%d\n",
		result.Format,
		result.DryRun,
		result.WebsitesMatched,
		strings.Join(result.WebsitesCreated, ","),
		result.Sessions,
		result.Events,
		result.EventsInserted,
		result.EventsDuplicate,
		result.EventsSkipped,
		result.RecordsProcessed,
		result.ResumedFrom,
	)
	if len(result.Warnings) > 0 {
		fmt.Fprintln(out, "warnings:")
		for _, warning := range result.Warnings {
			fmt.Fprintf(out, "  [%s] x%d: %s\n", warning.Code, warning.Count, warning.Message)
		}
	}
	return nil
}

type verifyResult struct {
	Path          string `json:"path"`
	SchemaVersion int64  `json:"schemaVersion"`
	Integrity     string `json:"integrity"`
	OK            bool   `json:"ok"`
}

func verifyDatabaseFile(ctx context.Context, path string, asJSON bool, out io.Writer) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("verify: database path is empty")
	}
	res, err := store.InspectReadOnly(ctx, path)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	if res.IntegrityErr != nil {
		return fmt.Errorf("verify: %w", res.IntegrityErr)
	}
	ok := strings.EqualFold(res.Integrity, "ok") && res.SchemaVersion > 0
	view := verifyResult{Path: path, SchemaVersion: res.SchemaVersion, Integrity: res.Integrity, OK: ok}
	if asJSON {
		if err := writeJSONResult(out, view); err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("verify: integrity=%q schema_version=%d", res.Integrity, res.SchemaVersion)
		}
		return nil
	}
	if !ok {
		return fmt.Errorf("verify: %s failed: integrity=%q schema_version=%d", path, res.Integrity, res.SchemaVersion)
	}
	fmt.Fprintf(out, "database ok: %s (schema version %d, integrity %s)\n", path, res.SchemaVersion, res.Integrity)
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
	opts.SkipLock = true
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
	if conf.Provider == collect.GeoProviderIPAPI && !conf.AllowInsecure {
		logger.Warn("geoip provider ipapi uses plaintext HTTP and is disabled until allowInsecure is confirmed in system settings")
	}
	return conf
}

// resolveSecret returns the HMAC key, generating and persisting one on first
// start so session IDs survive restarts and deploys.
func resolveSecret(st *store.Store, configured string) ([]byte, error) {
	if configured != "" {
		if len(configured) < config.MinSecretBytes {
			return nil, fmt.Errorf("config: TRICKLE_SECRET must be at least %d bytes", config.MinSecretBytes)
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
