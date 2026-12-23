// Package selfcheck implements `trickle -check`: a read-only startup
// self-check that validates configuration, the database, embedded assets and
// the GeoIP database before the server is started. It never creates, migrates
// or writes to the database.
package selfcheck

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/store"
	"github.com/Motues/trickle/migrations"
	"github.com/Motues/trickle/web"
)

const (
	tagOK   = "OK"
	tagWarn = "WARN"
	tagFail = "FAIL"
	tagSkip = "SKIP"
	tagInfo = "INFO"
)

// Run executes the startup self-check and prints one line per check to out.
// dbPath and addr mirror the -db and -addr flags, overriding TRICKLE_DB and
// TRICKLE_ADDR the same way the server does. It returns a non-nil error when a
// critical check fails; warnings do not fail the check.
func Run(ctx context.Context, out io.Writer, dbPath, addr string) error {
	if out == nil {
		out = io.Discard
	}
	cfg, err := config.Load()
	if err != nil {
		r := &reporter{out: out}
		r.fail("config: %s", strings.TrimPrefix(err.Error(), "config: "))
		return fmt.Errorf("self-check: %w", err)
	}
	if dbPath != "" {
		cfg.DBPath = dbPath
	}
	if addr != "" {
		cfg.Addr = addr
	}
	return check(ctx, cfg, out)
}

// check runs every check against an already loaded configuration. It is split
// from Run so tests can exercise the branches without touching the process
// environment.
func check(ctx context.Context, cfg config.Config, out io.Writer) error {
	r := &reporter{out: out}

	r.okf("config: addr=%s log_level=%s log_format=%s", cfg.Addr, cfg.LogLevel, cfg.LogFormat)
	checkSecret(cfg, r)
	checkMetricsAuth(cfg, r)
	checkDatabase(ctx, cfg, r)
	webFS, hasDashboard := web.Dist()
	checkWebAssets(webFS, hasDashboard, r)
	checkGeo(cfg, r)

	if r.failures > 0 {
		r.line(tagFail, "self-check failed: %d critical issue(s), %d warning(s)", r.failures, r.warnings)
		return fmt.Errorf("self-check failed: %d critical issue(s)", r.failures)
	}
	if r.warnings > 0 {
		r.line(tagOK, "self-check passed with %d warning(s)", r.warnings)
	} else {
		r.line(tagOK, "self-check passed")
	}
	return nil
}

func checkSecret(cfg config.Config, r *reporter) {
	switch {
	case cfg.Secret == "":
		r.info("secret: TRICKLE_SECRET is not set; a random secret will be generated and stored on first start")
	case len(cfg.Secret) < config.MinSecretBytes:
		r.fail("secret: TRICKLE_SECRET is %d bytes; at least %d are required", len(cfg.Secret), config.MinSecretBytes)
	default:
		r.okf("secret: configured (%d bytes)", len(cfg.Secret))
	}
}

func checkMetricsAuth(cfg config.Config, r *reporter) {
	if cfg.MetricsToken != "" {
		r.okf("metrics: TRICKLE_METRICS_TOKEN is configured; /metrics requires that bearer token or an administrator session")
		return
	}
	r.info("metrics: TRICKLE_METRICS_TOKEN is not set; /metrics requires an administrator session")
}

func checkDatabase(ctx context.Context, cfg config.Config, r *reporter) {
	path := cfg.DBPath
	if strings.TrimSpace(path) == "" {
		r.fail("database: TRICKLE_DB is empty")
		return
	}

	stat, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			r.warn("database: %s not found; it will be created and migrated on first start", path)
			r.skip("schema: no database file yet")
			r.skip("integrity: no database file yet")
			return
		}
		r.fail("database: inspect %s: %v", path, err)
		return
	}
	if stat.IsDir() {
		r.fail("database: %s is a directory, not a SQLite file", path)
		return
	}

	inspected, err := store.InspectReadOnly(ctx, path)
	if err != nil {
		r.fail("database: cannot read %s: %v", path, err)
		r.skip("schema: database could not be read")
		r.skip("integrity: database could not be read")
		return
	}
	r.okf("database: %s (readable, read-only)", path)

	latest, err := migrations.LatestVersion()
	switch {
	case err != nil:
		r.fail("schema: %v", err)
	case inspected.SchemaVersion > latest:
		r.fail("schema: version %d is newer than this binary supports (%d); upgrade Trickle", inspected.SchemaVersion, latest)
	case inspected.SchemaVersion < latest:
		r.warn("schema: version %d, %d migration(s) pending; they are applied automatically on next start", inspected.SchemaVersion, latest-inspected.SchemaVersion)
	default:
		r.okf("schema: version %d (latest)", inspected.SchemaVersion)
	}

	switch {
	case inspected.IntegrityErr != nil:
		r.fail("integrity: %v", inspected.IntegrityErr)
	case inspected.Integrity != "ok":
		r.fail("integrity: %s", inspected.Integrity)
	default:
		r.okf("integrity: ok")
	}
}

func checkWebAssets(webFS fs.FS, hasDashboard bool, r *reporter) {
	if !hasDashboard || webFS == nil {
		r.warn("web assets: dashboard is not embedded; the API works but the UI is unavailable (build with: pnpm --dir web run build)")
		return
	}
	if _, err := fs.Stat(webFS, "index.html"); err != nil {
		r.warn("web assets: embedded dashboard is incomplete: %v", err)
		return
	}
	r.okf("web assets: embedded dashboard found")
}

// checkGeo follows the same precedence as the server: the configured file, the
// managed city database, then the embedded country database. GeoIP is optional,
// so an unusable database is a warning rather than a critical failure.
func checkGeo(cfg config.Config, r *reporter) {
	if cfg.GeoIPDB != "" {
		geo, err := collect.OpenGeo(cfg.GeoIPDB)
		if err != nil {
			r.warn("geoip: configured database %s could not be opened; startup will fall back (%v)", cfg.GeoIPDB, err)
		} else {
			r.okf("geoip: configured database %s (scope=%s)", cfg.GeoIPDB, geoScope(geo))
			closeGeo(geo, r)
			return
		}
	}

	managedPath := collect.ManagedGeoPath(cfg.GeoIPStorageDir())
	if _, err := os.Stat(managedPath); err == nil {
		geo, openErr := collect.OpenManagedGeo(managedPath)
		if openErr == nil {
			r.okf("geoip: managed database %s (scope=%s)", managedPath, geoScope(geo))
			closeGeo(geo, r)
			return
		}
		r.warn("geoip: managed database %s could not be opened: %v", managedPath, openErr)
	} else if !errors.Is(err, fs.ErrNotExist) {
		r.warn("geoip: inspect managed database %s: %v", managedPath, err)
	}

	if !cfg.GeoIPEmbedded {
		r.warn("geoip: no usable database and TRICKLE_GEOIP_EMBEDDED=false; country data will be empty")
		return
	}
	geo, err := collect.OpenEmbeddedGeo()
	if err != nil {
		r.warn("geoip: embedded database could not be opened: %v", err)
		return
	}
	r.okf("geoip: embedded country database")
	closeGeo(geo, r)
}

func geoScope(geo *collect.Geo) string {
	if geo != nil && geo.HasCity() {
		return "city"
	}
	return "country"
}

func closeGeo(geo *collect.Geo, r *reporter) {
	if err := geo.Close(); err != nil {
		r.warn("geoip: close database: %v", err)
	}
}

// reporter formats check lines and counts warnings and critical failures.
type reporter struct {
	out      io.Writer
	warnings int
	failures int
}

func (r *reporter) line(tag, format string, args ...any) {
	fmt.Fprintf(r.out, "%-5s %s\n", tag, fmt.Sprintf(format, args...))
}

func (r *reporter) okf(format string, args ...any)  { r.line(tagOK, format, args...) }
func (r *reporter) info(format string, args ...any) { r.line(tagInfo, format, args...) }
func (r *reporter) skip(format string, args ...any) { r.line(tagSkip, format, args...) }
func (r *reporter) warn(format string, args ...any) { r.warnings++; r.line(tagWarn, format, args...) }
func (r *reporter) fail(format string, args ...any) { r.failures++; r.line(tagFail, format, args...) }
