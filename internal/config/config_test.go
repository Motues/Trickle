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
