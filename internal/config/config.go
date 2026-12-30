// Package config loads Trickle's runtime configuration from environment
// variables. Flags in cmd/trickle override the matching fields.
package config

import (
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/auth"
)

// Config is the fully resolved runtime configuration.
type Config struct {
	// Addr is the HTTP listen address, e.g. ":3000".
	Addr string
	// DBPath is the SQLite file.
	DBPath string
	// Secret overrides the HMAC secret. When empty a secret is generated once
	// and stored in the database.
	Secret string
	// SaltRotation is "month" (default), "day" or "none".
	SaltRotation string
	// EnableClientSalt mixes a validated tracker payload salt into the session
	// HMAC. Off by default so session IDs stay byte-for-byte unchanged.
	EnableClientSalt bool
	// ClientIPHeader is the header carrying the real client IP behind a proxy.
	ClientIPHeader string
	// TrustedProxies are the CIDRs whose ClientIPHeader is honoured.
	TrustedProxies []netip.Prefix
	// DisableBotCheck turns off user-agent based bot filtering.
	DisableBotCheck bool
	// IgnoreLocalhost drops requests from loopback/private addresses. Off by
	// default so local testing works.
	IgnoreLocalhost bool
	// QueryParams controls how page URL query strings are stored: "all"
	// (default, keeps the pre-policy behaviour), "redact" or "strip".
	QueryParams string
	// QueryParamAllowlist, when non-empty, restricts the stored URL query
	// string to these parameter names (case-insensitive). An empty list keeps
	// every allowed parameter. strip mode ignores the list.
	QueryParamAllowlist []string
	// GeoIPDB is an optional MaxMind-format database (DB-IP Lite, GeoLite2).
	// Empty means use the compiled-in country database instead, unless
	// GeoIPEmbedded is false.
	GeoIPDB string
	// GeoIPEmbedded enables the country database compiled into the binary. It
	// is used when GeoIPDB is empty and as a fallback when GeoIPDB cannot be
	// opened. Country lookups only: no region or city.
	GeoIPEmbedded bool
	// GeoIPDir holds the city database Trickle downloads or uploads itself.
	// Empty means <dir of DBPath>/geoip, see GeoIPStorageDir.
	GeoIPDir string
	// GeoIPAutoUpdate downloads a newer monthly city database automatically
	// while the server runs. Disabled by default.
	GeoIPAutoUpdate bool
	// GeoIPUpdateInterval is how often auto-update checks for a new release.
	GeoIPUpdateInterval time.Duration
	// GeoIPChecksumSHA256 is an optional expected SHA-256 of the downloaded
	// archive file; a mismatch discards the download and keeps the old database.
	GeoIPChecksumSHA256 string
	// AdminPassword seeds the first-run admin. When empty a random password is
	// generated and logged once. It is ignored once a user exists.
	AdminPassword string
	// CookieSecure marks the session cookie Secure. Enable behind HTTPS.
	CookieSecure bool
	// SessionTTL is how long a dashboard login lasts. Default 30 days; the
	// accepted range is positive to 90 days. Existing cookies keep their
	// original expiry, so a change applies to logins from then on.
	SessionTTL time.Duration
	// DBCacheMiB is the SQLite page cache of the single write connection.
	DBCacheMiB int
	// DBReadCacheMiB is the SQLite page cache of each read-only connection.
	DBReadCacheMiB int
	// DBReadConns is the size of the read-only connection pool.
	DBReadConns int

	QueueSize     int
	BatchSize     int
	FlushInterval time.Duration

	// IngestRatePerMin is the per-client-IP request budget for the public
	// collection endpoints. Zero disables throttling.
	IngestRatePerMin int
	// IngestBurst is the token-bucket burst. Zero reuses IngestRatePerMin.
	IngestBurst int
	// MaxInflight bounds concurrent collection requests; excess requests are
	// answered with 503. Zero disables the cap.
	MaxInflight int

	// MigrateBackup writes a pre-migration snapshot of an existing database
	// before pending migrations run. It is on by default; a snapshot failure
	// aborts the upgrade.
	MigrateBackup bool
	// MigrateBackupKeep is how many pre-migration snapshots are kept next to
	// the database before the oldest ones are deleted.
	MigrateBackupKeep int
	// RetentionDays deletes events and sessions older than this many days.
	// Zero (the default) disables automatic cleanup so upgrades never delete
	// data until the operator opts in.
	RetentionDays int
	// RetentionInterval is how often the cleanup job runs, and how long after
	// startup its first run happens.
	RetentionInterval time.Duration
	// RetentionVacuumThreshold is the number of deleted rows since startup or
	// the last VACUUM that triggers a space-reclaiming VACUUM at the end of a
	// cleanup run. Zero disables automatic VACUUM.
	RetentionVacuumThreshold int
	// ErrorsEnabled stores browser exception reports sent by the tracker.
	// Disabled by default so error logs are never collected unless opted in.
	ErrorsEnabled bool
	// ErrorRetentionDays deletes stored error events older than this many days.
	// It is separate from RetentionDays; zero disables error cleanup.
	ErrorRetentionDays int

	// LogFormat is "text" (key=value, default) or "json".
	LogFormat string
	// LogLevel is the minimum level slog emits.
	LogLevel slog.Level
	// MetricsToken protects /metrics with `Authorization: Bearer <token>`. When
	// empty, /metrics is only available to authenticated administrators.
	MetricsToken string
}

// Log formats accepted by TRICKLE_LOG_FORMAT.
const (
	LogFormatText = "text"
	LogFormatJSON = "json"
)

// MinSecretBytes is the shortest accepted TRICKLE_SECRET. The secret is the
// only thing standing between an attacker and a forged administrator session,
// so a short value must fail loudly instead of silently weakening every token.
const MinSecretBytes = 32

// SQLite connection tuning bounds. The defaults keep a small instance inside
// the "tens of megabytes" memory target: 16 MiB writer cache plus 4 readers x
// 4 MiB = 32 MiB of page cache in total.
const (
	DefaultDBCacheMiB     = 16
	DefaultDBReadCacheMiB = 4
	DefaultDBReadConns    = 4
	maxDBCacheMiB         = 4096
	maxDBReadConns        = 64
)

// Load reads the environment and validates it.
func Load() (Config, error) {
	c := Config{
		Addr:                     env("TRICKLE_ADDR", ":3000"),
		DBPath:                   env("TRICKLE_DB", "data.db"),
		Secret:                   env("TRICKLE_SECRET", ""),
		SaltRotation:             strings.ToLower(env("TRICKLE_SALT_ROTATION", "month")),
		ClientIPHeader:           env("TRICKLE_CLIENT_IP_HEADER", "X-Forwarded-For"),
		GeoIPDB:                  env("TRICKLE_GEOIP_DB", ""),
		GeoIPDir:                 env("TRICKLE_GEOIP_DIR", ""),
		GeoIPUpdateInterval:      24 * time.Hour,
		GeoIPChecksumSHA256:      strings.ToLower(strings.TrimSpace(env("TRICKLE_GEOIP_SHA256", ""))),
		AdminPassword:            env("TRICKLE_ADMIN_PASSWORD", ""),
		SessionTTL:               auth.DefaultTTL,
		DBCacheMiB:               DefaultDBCacheMiB,
		DBReadCacheMiB:           DefaultDBReadCacheMiB,
		DBReadConns:              DefaultDBReadConns,
		QueueSize:                8192,
		BatchSize:                512,
		FlushInterval:            250 * time.Millisecond,
		IngestRatePerMin:         120,
		IngestBurst:              60,
		MaxInflight:              512,
		MigrateBackup:            true,
		MigrateBackupKeep:        3,
		RetentionDays:            0,
		RetentionInterval:        time.Hour,
		RetentionVacuumThreshold: 50_000,
		ErrorRetentionDays:       30,
		LogFormat:                strings.ToLower(env("TRICKLE_LOG_FORMAT", LogFormatText)),
		MetricsToken:             strings.TrimSpace(env("TRICKLE_METRICS_TOKEN", "")),
	}

	switch c.SaltRotation {
	case "month", "day", "none":
	default:
		return Config{}, fmt.Errorf("config: TRICKLE_SALT_ROTATION must be month, day or none, got %q", c.SaltRotation)
	}
	switch c.LogFormat {
	case LogFormatText, LogFormatJSON:
	default:
		return Config{}, fmt.Errorf("config: TRICKLE_LOG_FORMAT must be text or json, got %q", c.LogFormat)
	}

	c.QueryParams = strings.ToLower(strings.TrimSpace(env("TRICKLE_QUERY_PARAMS", "all")))
	if c.QueryParams == "" {
		c.QueryParams = "all"
	}
	switch c.QueryParams {
	case "all", "redact", "strip":
	default:
		return Config{}, fmt.Errorf("config: TRICKLE_QUERY_PARAMS must be all, redact or strip, got %q", c.QueryParams)
	}
	c.QueryParamAllowlist = parseQueryParamAllowlist(env("TRICKLE_QUERY_PARAM_ALLOWLIST", ""))

	var err error
	if c.EnableClientSalt, err = envBool("TRICKLE_ENABLE_CLIENT_SALT", false); err != nil {
		return Config{}, err
	}
	if c.TrustedProxies, err = parsePrefixes(env("TRICKLE_TRUSTED_PROXIES", defaultTrustedProxies)); err != nil {
		return Config{}, err
	}
	if c.DisableBotCheck, err = envBool("TRICKLE_DISABLE_BOT_CHECK", false); err != nil {
		return Config{}, err
	}
	if c.GeoIPEmbedded, err = envBool("TRICKLE_GEOIP_EMBEDDED", true); err != nil {
		return Config{}, err
	}
	if c.GeoIPAutoUpdate, err = envBool("TRICKLE_GEOIP_AUTO_UPDATE", false); err != nil {
		return Config{}, err
	}
	if c.GeoIPUpdateInterval, err = envDuration("TRICKLE_GEOIP_UPDATE_INTERVAL", c.GeoIPUpdateInterval); err != nil {
		return Config{}, err
	}
	if c.GeoIPUpdateInterval <= 0 {
		return Config{}, fmt.Errorf("config: TRICKLE_GEOIP_UPDATE_INTERVAL must be positive, got %s", c.GeoIPUpdateInterval)
	}
	if c.GeoIPChecksumSHA256 != "" {
		if len(c.GeoIPChecksumSHA256) != 64 {
			return Config{}, fmt.Errorf("config: TRICKLE_GEOIP_SHA256 must be a 64-character hex SHA-256, got %d characters", len(c.GeoIPChecksumSHA256))
		}
		if _, err := hex.DecodeString(c.GeoIPChecksumSHA256); err != nil {
			return Config{}, fmt.Errorf("config: TRICKLE_GEOIP_SHA256 is not valid hex: %v", err)
		}
	}
	if c.IgnoreLocalhost, err = envBool("TRICKLE_IGNORE_LOCALHOST", false); err != nil {
		return Config{}, err
	}
	if c.CookieSecure, err = envBool("TRICKLE_COOKIE_SECURE", false); err != nil {
		return Config{}, err
	}
	if c.SessionTTL, err = envDuration("TRICKLE_SESSION_TTL", c.SessionTTL); err != nil {
		return Config{}, err
	}
	if c.SessionTTL > auth.MaxTTL {
		return Config{}, fmt.Errorf("config: TRICKLE_SESSION_TTL must not exceed %s, got %s", auth.MaxTTL, c.SessionTTL)
	}
	if c.DBCacheMiB, err = envIntMin("TRICKLE_DB_CACHE_MIB", c.DBCacheMiB, 1); err != nil {
		return Config{}, err
	}
	if c.DBCacheMiB > maxDBCacheMiB {
		return Config{}, fmt.Errorf("config: TRICKLE_DB_CACHE_MIB must be between 1 and %d, got %d", maxDBCacheMiB, c.DBCacheMiB)
	}
	if c.DBReadCacheMiB, err = envIntMin("TRICKLE_DB_READ_CACHE_MIB", c.DBReadCacheMiB, 1); err != nil {
		return Config{}, err
	}
	if c.DBReadCacheMiB > maxDBCacheMiB {
		return Config{}, fmt.Errorf("config: TRICKLE_DB_READ_CACHE_MIB must be between 1 and %d, got %d", maxDBCacheMiB, c.DBReadCacheMiB)
	}
	if c.DBReadConns, err = envIntMin("TRICKLE_DB_READ_CONNS", c.DBReadConns, 1); err != nil {
		return Config{}, err
	}
	if c.DBReadConns > maxDBReadConns {
		return Config{}, fmt.Errorf("config: TRICKLE_DB_READ_CONNS must be between 1 and %d, got %d", maxDBReadConns, c.DBReadConns)
	}
	if c.QueueSize, err = envInt("TRICKLE_QUEUE_SIZE", c.QueueSize); err != nil {
		return Config{}, err
	}
	if c.BatchSize, err = envInt("TRICKLE_BATCH_SIZE", c.BatchSize); err != nil {
		return Config{}, err
	}
	if c.BatchSize > c.QueueSize {
		return Config{}, fmt.Errorf("config: TRICKLE_BATCH_SIZE (%d) must not exceed TRICKLE_QUEUE_SIZE (%d)", c.BatchSize, c.QueueSize)
	}
	if c.FlushInterval, err = envDuration("TRICKLE_FLUSH_INTERVAL", c.FlushInterval); err != nil {
		return Config{}, err
	}
	if c.IngestRatePerMin, err = envIntMin("TRICKLE_INGEST_RATE_PER_MIN", c.IngestRatePerMin, 0); err != nil {
		return Config{}, err
	}
	if c.IngestBurst, err = envIntMin("TRICKLE_INGEST_BURST", c.IngestBurst, 0); err != nil {
		return Config{}, err
	}
	if c.MaxInflight, err = envIntMin("TRICKLE_MAX_INFLIGHT", c.MaxInflight, 0); err != nil {
		return Config{}, err
	}
	if c.IngestRatePerMin > 0 && c.IngestBurst <= 0 {
		c.IngestBurst = c.IngestRatePerMin
	}
	if c.MigrateBackup, err = envBool("TRICKLE_MIGRATE_BACKUP", c.MigrateBackup); err != nil {
		return Config{}, err
	}
	if c.MigrateBackupKeep, err = envIntMin("TRICKLE_MIGRATE_BACKUP_KEEP", c.MigrateBackupKeep, 1); err != nil {
		return Config{}, err
	}
	if c.RetentionDays, err = envIntMin("TRICKLE_RETENTION_DAYS", c.RetentionDays, 0); err != nil {
		return Config{}, err
	}
	if c.RetentionDays > maxRetentionDays {
		return Config{}, fmt.Errorf("config: TRICKLE_RETENTION_DAYS must be between 0 and %d, got %d", maxRetentionDays, c.RetentionDays)
	}
	if c.RetentionInterval, err = envDuration("TRICKLE_RETENTION_INTERVAL", c.RetentionInterval); err != nil {
		return Config{}, err
	}
	if c.RetentionVacuumThreshold, err = envIntMin("TRICKLE_RETENTION_VACUUM_THRESHOLD", c.RetentionVacuumThreshold, 0); err != nil {
		return Config{}, err
	}
	if c.ErrorsEnabled, err = envBool("TRICKLE_ERRORS_ENABLED", false); err != nil {
		return Config{}, err
	}
	if c.ErrorRetentionDays, err = envIntMin("TRICKLE_ERROR_RETENTION_DAYS", c.ErrorRetentionDays, 0); err != nil {
		return Config{}, err
	}
	if c.ErrorRetentionDays > maxRetentionDays {
		return Config{}, fmt.Errorf("config: TRICKLE_ERROR_RETENTION_DAYS must be between 0 and %d, got %d", maxRetentionDays, c.ErrorRetentionDays)
	}
	if c.LogLevel, err = parseLevel(env("TRICKLE_LOG_LEVEL", "info")); err != nil {
		return Config{}, err
	}

	return c, nil
}

// GeoIPStorageDir returns the directory that holds the city database Trickle
// manages from the settings page: GeoIPDir when configured, otherwise a geoip
// directory next to the SQLite file. Keeping it next to the database means a
// single volume holds all instance state.
func (c Config) GeoIPStorageDir() string {
	if c.GeoIPDir != "" {
		return c.GeoIPDir
	}
	return filepath.Join(filepath.Dir(c.DBPath), "geoip")
}

// defaultTrustedProxies covers the usual reverse-proxy setups: a proxy on the
// same host (loopback) or on a private network.
const defaultTrustedProxies = "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"

// maxRetentionDays bounds TRICKLE_RETENTION_DAYS so the cutoff calculation
// cannot overflow. It is far beyond any realistic data history (about 1000
// years).
const maxRetentionDays = 365000

func env(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) (bool, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("config: %s must be a boolean: %w", key, err)
	}
	return v, nil
}

func envInt(key string, fallback int) (int, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("config: %s must be an integer: %w", key, err)
	}
	if v <= 0 {
		return 0, fmt.Errorf("config: %s must be positive, got %d", key, v)
	}
	return v, nil
}

// envIntMin is envInt for settings where zero is a meaningful value (usually
// "disable the feature").
func envIntMin(key string, fallback, min int) (int, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("config: %s must be an integer: %w", key, err)
	}
	if v < min {
		return 0, fmt.Errorf("config: %s must be at least %d, got %d", key, min, v)
	}
	return v, nil
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		return fallback, nil
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("config: %s must be a duration: %w", key, err)
	}
	if v <= 0 {
		return 0, fmt.Errorf("config: %s must be positive, got %s", key, v)
	}
	return v, nil
}

// parseQueryParamAllowlist parses TRICKLE_QUERY_PARAM_ALLOWLIST. Names are
// trimmed, lowercased and deduplicated because query parameter matching is
// case-insensitive. Empty entries are ignored, and a value with no names is
// treated as unset so no allowlist is applied.
func parseQueryParamAllowlist(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	names := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

func parsePrefixes(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	prefixes := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("config: invalid trusted proxy %q: %w", part, err)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

func parseLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(raw) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("config: unknown log level %q", raw)
	}
}
