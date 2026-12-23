package collect

import (
	"strings"
	"testing"
)

func TestNormalizeGeoProvider(t *testing.T) {
	tests := map[string]string{
		"":         "",
		" local ":  GeoProviderLocal,
		"IPINFO":   GeoProviderIPInfo,
		"ipapi":    GeoProviderIPAPI,
		"maxmind":  "",
		"embedded": "",
	}
	for raw, want := range tests {
		if got := NormalizeGeoProvider(raw); got != want {
			t.Errorf("NormalizeGeoProvider(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestParseGeoConfiguration(t *testing.T) {
	cfg, err := ParseGeoConfiguration("")
	if err != nil || cfg.Provider != GeoProviderLocal || cfg.Token != "" {
		t.Fatalf("empty setting = (%+v, %v)", cfg, err)
	}

	cfg, err = ParseGeoConfiguration(`{"provider":"IPINFO","token":" abc "}`)
	if err != nil {
		t.Fatalf("valid setting: %v", err)
	}
	if cfg.Provider != GeoProviderIPInfo || cfg.Token != "abc" {
		t.Fatalf("valid setting = %+v", cfg)
	}
	cfg, err = ParseGeoConfiguration(`{"provider":"ipapi","allowInsecure":true}`)
	if err != nil || cfg.Provider != GeoProviderIPAPI || !cfg.AllowInsecure {
		t.Fatalf("ipapi confirmed setting = (%+v, %v)", cfg, err)
	}
	cfg, err = ParseGeoConfiguration(`{"provider":"ipapi"}`)
	if err != nil || cfg.Provider != GeoProviderIPAPI || cfg.AllowInsecure {
		t.Fatalf("ipapi unconfirmed setting = (%+v, %v)", cfg, err)
	}

	for name, raw := range map[string]string{
		"malformed":   `{"provider":`,
		"unsupported": `{"provider":"maxmind","token":"x"}`,
		"oversized":   `{"provider":"ipinfo","token":"` + strings.Repeat("a", MaxGeoTokenBytes+1) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := ParseGeoConfiguration(raw)
			if err == nil {
				t.Fatal("expected an error")
			}
			if cfg.Provider != GeoProviderLocal || cfg.Token != "" {
				t.Fatalf("fallback = %+v, want local", cfg)
			}
		})
	}
}

func TestMaskToken(t *testing.T) {
	tests := map[string]string{
		"":             "",
		"abc":          "••••",
		"abcd":         "••••",
		"abcde":        "••••bcde",
		"token-123456": "••••3456",
	}
	for token, want := range tests {
		if got := MaskToken(token); got != want {
			t.Errorf("MaskToken(%q) = %q, want %q", token, got, want)
		}
	}
}
