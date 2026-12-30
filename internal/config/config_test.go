package config

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/auth"
)

func TestLoadSessionTTL(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{name: "default", raw: "", want: auth.DefaultTTL},
		{name: "custom", raw: "48h", want: 48 * time.Hour},
		{name: "maximum", raw: "2160h", want: auth.MaxTTL},
		{name: "zero", raw: "0s", wantErr: true},
		{name: "negative", raw: "-1h", wantErr: true},
		{name: "above maximum", raw: "2161h", wantErr: true},
		{name: "not a duration", raw: "forever", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("TRICKLE_SESSION_TTL", tt.raw)
			cfg, err := Load()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Load with TRICKLE_SESSION_TTL=%q succeeded, want an error", tt.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.SessionTTL != tt.want {
				t.Fatalf("SessionTTL = %s, want %s", cfg.SessionTTL, tt.want)
			}
		})
	}
}

func TestLoadQueryParams(t *testing.T) {
	t.Run("defaults to all without allowlist", func(t *testing.T) {
		t.Setenv("TRICKLE_QUERY_PARAMS", "")
		t.Setenv("TRICKLE_QUERY_PARAM_ALLOWLIST", "")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.QueryParams != "all" {
			t.Errorf("QueryParams = %q, want all", cfg.QueryParams)
		}
		if len(cfg.QueryParamAllowlist) != 0 {
			t.Errorf("QueryParamAllowlist = %#v, want empty", cfg.QueryParamAllowlist)
		}
	})

	modeCases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "all", raw: "all", want: "all"},
		{name: "redact case-insensitive", raw: "Redact", want: "redact"},
		{name: "strip trimmed", raw: " strip ", want: "strip"},
		{name: "blank falls back to all", raw: "   ", want: "all"},
	}
	for _, tc := range modeCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TRICKLE_QUERY_PARAMS", tc.raw)
			t.Setenv("TRICKLE_QUERY_PARAM_ALLOWLIST", "")
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.QueryParams != tc.want {
				t.Errorf("QueryParams = %q, want %q", cfg.QueryParams, tc.want)
			}
		})
	}

	t.Run("rejects unknown mode", func(t *testing.T) {
		t.Setenv("TRICKLE_QUERY_PARAMS", "truncate")
		t.Setenv("TRICKLE_QUERY_PARAM_ALLOWLIST", "")
		_, err := Load()
		if err == nil {
			t.Fatal("Load succeeded, want error")
		}
		if !strings.Contains(err.Error(), "TRICKLE_QUERY_PARAMS") {
			t.Errorf("error = %v, want TRICKLE_QUERY_PARAMS", err)
		}
	})

	t.Run("allowlist trims, lowercases and deduplicates", func(t *testing.T) {
		t.Setenv("TRICKLE_QUERY_PARAMS", "redact")
		t.Setenv("TRICKLE_QUERY_PARAM_ALLOWLIST", " UTM_Source, token ,, utm_source, page")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.QueryParams != "redact" {
			t.Errorf("QueryParams = %q, want redact", cfg.QueryParams)
		}
		want := []string{"utm_source", "token", "page"}
		if !reflect.DeepEqual(cfg.QueryParamAllowlist, want) {
			t.Errorf("QueryParamAllowlist = %#v, want %#v", cfg.QueryParamAllowlist, want)
		}
	})

	t.Run("allowlist with no names is unset", func(t *testing.T) {
		t.Setenv("TRICKLE_QUERY_PARAMS", "all")
		t.Setenv("TRICKLE_QUERY_PARAM_ALLOWLIST", " , ,")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.QueryParamAllowlist != nil {
			t.Errorf("QueryParamAllowlist = %#v, want nil", cfg.QueryParamAllowlist)
		}
	})
}

// envKeys lists every variable Load reads so a test can start from a clean
// environment regardless of what the developer or CI exported.
var envKeys = []string{
	"TRICKLE_ADDR",
	"TRICKLE_DB",
	"TRICKLE_SECRET",
	"TRICKLE_SALT_ROTATION",
	"TRICKLE_ENABLE_CLIENT_SALT",
	"TRICKLE_CLIENT_IP_HEADER",
	"TRICKLE_TRUSTED_PROXIES",
	"TRICKLE_DISABLE_BOT_CHECK",
	"TRICKLE_IGNORE_LOCALHOST",
	"TRICKLE_GEOIP_DB",
	"TRICKLE_GEOIP_EMBEDDED",
	"TRICKLE_GEOIP_DIR",
	"TRICKLE_GEOIP_AUTO_UPDATE",
	"TRICKLE_GEOIP_UPDATE_INTERVAL",
	"TRICKLE_GEOIP_SHA256",
	"TRICKLE_ADMIN_PASSWORD",
	"TRICKLE_COOKIE_SECURE",
	"TRICKLE_SESSION_TTL",
	"TRICKLE_DB_CACHE_MIB",
	"TRICKLE_DB_READ_CACHE_MIB",
	"TRICKLE_DB_READ_CONNS",
	"TRICKLE_QUERY_PARAMS",
	"TRICKLE_QUERY_PARAM_ALLOWLIST",
	"TRICKLE_QUEUE_SIZE",
	"TRICKLE_BATCH_SIZE",
	"TRICKLE_FLUSH_INTERVAL",
	"TRICKLE_INGEST_RATE_PER_MIN",
	"TRICKLE_INGEST_BURST",
	"TRICKLE_MAX_INFLIGHT",
	"TRICKLE_LOG_LEVEL",
	"TRICKLE_LOG_FORMAT",
	"TRICKLE_METRICS_TOKEN",
	"TRICKLE_MIGRATE_BACKUP",
	"TRICKLE_MIGRATE_BACKUP_KEEP",
	"TRICKLE_RETENTION_DAYS",
	"TRICKLE_RETENTION_INTERVAL",
	"TRICKLE_RETENTION_VACUUM_THRESHOLD",
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, key := range envKeys {
		t.Setenv(key, "")
	}
}

func TestLoadLifecycleDefaults(t *testing.T) {
	clearEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.MigrateBackup {
		t.Error("MigrateBackup default = false, want true")
	}
	if cfg.MigrateBackupKeep != 3 {
		t.Errorf("MigrateBackupKeep default = %d, want 3", cfg.MigrateBackupKeep)
	}
	if cfg.RetentionDays != 0 {
		t.Errorf("RetentionDays default = %d, want 0", cfg.RetentionDays)
	}
	if cfg.RetentionInterval != time.Hour {
		t.Errorf("RetentionInterval default = %s, want 1h", cfg.RetentionInterval)
	}
	if cfg.RetentionVacuumThreshold != 50000 {
		t.Errorf("RetentionVacuumThreshold default = %d, want 50000", cfg.RetentionVacuumThreshold)
	}
}

func TestLoadLifecycleOverrides(t *testing.T) {
	clearEnv(t)
	t.Setenv("TRICKLE_MIGRATE_BACKUP", "false")
	t.Setenv("TRICKLE_MIGRATE_BACKUP_KEEP", "5")
	t.Setenv("TRICKLE_RETENTION_DAYS", "30")
	t.Setenv("TRICKLE_RETENTION_INTERVAL", "15m")
	t.Setenv("TRICKLE_RETENTION_VACUUM_THRESHOLD", "0")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MigrateBackup {
		t.Error("MigrateBackup = true, want false")
	}
	if cfg.MigrateBackupKeep != 5 {
		t.Errorf("MigrateBackupKeep = %d, want 5", cfg.MigrateBackupKeep)
	}
	if cfg.RetentionDays != 30 {
		t.Errorf("RetentionDays = %d, want 30", cfg.RetentionDays)
	}
	if cfg.RetentionInterval != 15*time.Minute {
		t.Errorf("RetentionInterval = %s, want 15m", cfg.RetentionInterval)
	}
	if cfg.RetentionVacuumThreshold != 0 {
		t.Errorf("RetentionVacuumThreshold = %d, want 0", cfg.RetentionVacuumThreshold)
	}
}

func TestLoadLifecycleAcceptsZeroRetention(t *testing.T) {
	clearEnv(t)
	t.Setenv("TRICKLE_RETENTION_DAYS", "0")
	t.Setenv("TRICKLE_RETENTION_VACUUM_THRESHOLD", "0")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.RetentionDays != 0 || cfg.RetentionVacuumThreshold != 0 {
		t.Errorf("retention = %d, vacuum = %d; want both 0", cfg.RetentionDays, cfg.RetentionVacuumThreshold)
	}
}

func TestLoadLifecycleValidation(t *testing.T) {
	tests := []struct {
		name string
		key  string
		val  string
		want string
	}{
		{name: "negative retention days", key: "TRICKLE_RETENTION_DAYS", val: "-1", want: "at least 0"},
		{name: "non-numeric retention days", key: "TRICKLE_RETENTION_DAYS", val: "week", want: "integer"},
		{name: "retention days too large", key: "TRICKLE_RETENTION_DAYS", val: "365001", want: "between 0 and"},
		{name: "invalid migrate backup bool", key: "TRICKLE_MIGRATE_BACKUP", val: "sometimes", want: "boolean"},
		{name: "zero keep", key: "TRICKLE_MIGRATE_BACKUP_KEEP", val: "0", want: "at least 1"},
		{name: "zero interval", key: "TRICKLE_RETENTION_INTERVAL", val: "0s", want: "positive"},
		{name: "invalid interval", key: "TRICKLE_RETENTION_INTERVAL", val: "hourly", want: "duration"},
		{name: "negative vacuum threshold", key: "TRICKLE_RETENTION_VACUUM_THRESHOLD", val: "-5", want: "at least 0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv(tt.key, tt.val)
			_, err := Load()
			if err == nil {
				t.Fatalf("Load succeeded for %s=%q, want an error", tt.key, tt.val)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestLoadObservabilityDefaults(t *testing.T) {
	clearEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LogFormat != LogFormatText {
		t.Errorf("LogFormat = %q, want %q", cfg.LogFormat, LogFormatText)
	}
	if cfg.MetricsToken != "" {
		t.Errorf("MetricsToken = %q, want empty", cfg.MetricsToken)
	}
}

func TestLoadObservabilityOverrides(t *testing.T) {
	clearEnv(t)
	t.Setenv("TRICKLE_LOG_FORMAT", "JSON")
	t.Setenv("TRICKLE_METRICS_TOKEN", "  secret-token  ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LogFormat != LogFormatJSON {
		t.Errorf("LogFormat = %q, want %q", cfg.LogFormat, LogFormatJSON)
	}
	if cfg.MetricsToken != "secret-token" {
		t.Errorf("MetricsToken = %q, want trimmed token", cfg.MetricsToken)
	}
}

func TestLoadRejectsUnknownLogFormat(t *testing.T) {
	clearEnv(t)
	t.Setenv("TRICKLE_LOG_FORMAT", "yaml")

	_, err := Load()
	if err == nil {
		t.Fatal("Load accepted TRICKLE_LOG_FORMAT=yaml")
	}
	if !strings.Contains(err.Error(), "TRICKLE_LOG_FORMAT") {
		t.Errorf("error = %v, want it to mention TRICKLE_LOG_FORMAT", err)
	}
}

func TestLoadEnableClientSalt(t *testing.T) {
	t.Run("default off", func(t *testing.T) {
		clearEnv(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.EnableClientSalt {
			t.Error("EnableClientSalt default = true, want false")
		}
	})

	for _, tc := range []struct {
		name string
		raw  string
		want bool
	}{
		{name: "true", raw: "true", want: true},
		{name: "1", raw: "1", want: true},
		{name: "false", raw: "false", want: false},
		{name: "0", raw: "0", want: false},
		{name: "blank keeps default", raw: "", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("TRICKLE_ENABLE_CLIENT_SALT", tc.raw)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.EnableClientSalt != tc.want {
				t.Errorf("EnableClientSalt = %v, want %v", cfg.EnableClientSalt, tc.want)
			}
		})
	}

	t.Run("invalid boolean", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("TRICKLE_ENABLE_CLIENT_SALT", "sometimes")
		_, err := Load()
		if err == nil {
			t.Fatal("Load accepted TRICKLE_ENABLE_CLIENT_SALT=sometimes")
		}
		if !strings.Contains(err.Error(), "TRICKLE_ENABLE_CLIENT_SALT") {
			t.Errorf("error = %v, want it to mention TRICKLE_ENABLE_CLIENT_SALT", err)
		}
	})
}

func TestLoadDatabaseTuning(t *testing.T) {
	t.Run("defaults keep the cache footprint small", func(t *testing.T) {
		clearEnv(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.DBCacheMiB != DefaultDBCacheMiB || cfg.DBReadCacheMiB != DefaultDBReadCacheMiB || cfg.DBReadConns != DefaultDBReadConns {
			t.Fatalf("db tuning defaults = %d/%d/%d, want %d/%d/%d",
				cfg.DBCacheMiB, cfg.DBReadCacheMiB, cfg.DBReadConns,
				DefaultDBCacheMiB, DefaultDBReadCacheMiB, DefaultDBReadConns)
		}
		if total := cfg.DBCacheMiB + cfg.DBReadConns*cfg.DBReadCacheMiB; total > 32 {
			t.Errorf("default page cache total = %d MiB, want at most 32 MiB", total)
		}
	})

	t.Run("overrides", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("TRICKLE_DB_CACHE_MIB", "8")
		t.Setenv("TRICKLE_DB_READ_CACHE_MIB", "2")
		t.Setenv("TRICKLE_DB_READ_CONNS", "2")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.DBCacheMiB != 8 || cfg.DBReadCacheMiB != 2 || cfg.DBReadConns != 2 {
			t.Fatalf("db tuning = %d/%d/%d, want 8/2/2", cfg.DBCacheMiB, cfg.DBReadCacheMiB, cfg.DBReadConns)
		}
	})

	for _, tc := range []struct {
		name string
		key  string
		val  string
		want string
	}{
		{name: "zero writer cache", key: "TRICKLE_DB_CACHE_MIB", val: "0", want: "at least 1"},
		{name: "writer cache too large", key: "TRICKLE_DB_CACHE_MIB", val: "4097", want: "between 1 and"},
		{name: "non-numeric read cache", key: "TRICKLE_DB_READ_CACHE_MIB", val: "big", want: "integer"},
		{name: "zero read connections", key: "TRICKLE_DB_READ_CONNS", val: "0", want: "at least 1"},
		{name: "too many read connections", key: "TRICKLE_DB_READ_CONNS", val: "65", want: "between 1 and"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv(tc.key, tc.val)
			_, err := Load()
			if err == nil {
				t.Fatalf("Load succeeded for %s=%q, want an error", tc.key, tc.val)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadGeoUpdateSettings(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		clearEnv(t)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.GeoIPAutoUpdate || cfg.GeoIPUpdateInterval != 24*time.Hour || cfg.GeoIPChecksumSHA256 != "" {
			t.Fatalf("geo defaults = auto %v interval %s sha %q", cfg.GeoIPAutoUpdate, cfg.GeoIPUpdateInterval, cfg.GeoIPChecksumSHA256)
		}
	})
	t.Run("overrides", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("TRICKLE_GEOIP_AUTO_UPDATE", "true")
		t.Setenv("TRICKLE_GEOIP_UPDATE_INTERVAL", "6h")
		t.Setenv("TRICKLE_GEOIP_SHA256", "  "+strings.Repeat("AB", 32)+"  ")
		cfg, err := Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !cfg.GeoIPAutoUpdate || cfg.GeoIPUpdateInterval != 6*time.Hour || cfg.GeoIPChecksumSHA256 != strings.Repeat("ab", 32) {
			t.Fatalf("geo overrides = auto %v interval %s sha %q", cfg.GeoIPAutoUpdate, cfg.GeoIPUpdateInterval, cfg.GeoIPChecksumSHA256)
		}
	})
	for _, tc := range []struct {
		name string
		key  string
		val  string
	}{
		{name: "invalid boolean", key: "TRICKLE_GEOIP_AUTO_UPDATE", val: "sometimes"},
		{name: "zero interval", key: "TRICKLE_GEOIP_UPDATE_INTERVAL", val: "0s"},
		{name: "negative interval", key: "TRICKLE_GEOIP_UPDATE_INTERVAL", val: "-1h"},
		{name: "short checksum", key: "TRICKLE_GEOIP_SHA256", val: "abcd"},
		{name: "non-hex checksum", key: "TRICKLE_GEOIP_SHA256", val: strings.Repeat("zz", 32)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv(tc.key, tc.val)
			if _, err := Load(); err == nil {
				t.Fatalf("Load accepted %s=%q", tc.key, tc.val)
			}
		})
	}
}
