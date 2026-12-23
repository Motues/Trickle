package collect

import (
	"encoding/json"
	"fmt"
	"strings"
)

// GeoSettingKey is the app_setting key that stores the geoip configuration.
// The value is a JSON object: {"provider":"local|ipinfo|ipapi","token":"..."}.
const GeoSettingKey = "geoip"

// Supported geolocation providers.
const (
	// GeoProviderLocal resolves locations only from the local database.
	GeoProviderLocal = "local"
	// GeoProviderIPInfo uses https://ipinfo.io (token required).
	GeoProviderIPInfo = "ipinfo"
	// GeoProviderIPAPI uses http://ip-api.com (no token required).
	GeoProviderIPAPI = "ipapi"
)

// MaxGeoTokenBytes caps a stored provider token. Real tokens are far shorter;
// the limit keeps a pasted blob out of the settings table.
const MaxGeoTokenBytes = 512

// GeoConfiguration is the persisted geoip setting.
type GeoConfiguration struct {
	Provider string `json:"provider"`
	Token    string `json:"token"`
	// AllowInsecure acknowledges that the selected provider endpoint uses
	// plaintext HTTP (ip-api.com does). It must be set explicitly for HTTP
	// endpoints; lookups are refused otherwise.
	AllowInsecure bool `json:"allowInsecure,omitempty"`
}

// NormalizeGeoProvider lowercases and trims a provider name, returning "" when
// it is not one of the supported providers.
func NormalizeGeoProvider(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case GeoProviderLocal:
		return GeoProviderLocal
	case GeoProviderIPInfo:
		return GeoProviderIPInfo
	case GeoProviderIPAPI:
		return GeoProviderIPAPI
	default:
		return ""
	}
}

// ParseGeoConfiguration decodes the stored setting. An empty value yields the
// local default. The returned configuration is always safe to use: malformed
// JSON, an unsupported provider and an oversized token all fall back to local
// and are reported through the error so the caller can log a warning.
func ParseGeoConfiguration(raw string) (GeoConfiguration, error) {
	fallback := GeoConfiguration{Provider: GeoProviderLocal}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}

	var stored GeoConfiguration
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return fallback, fmt.Errorf("collect: parse %s setting: %w", GeoSettingKey, err)
	}
	provider := NormalizeGeoProvider(stored.Provider)
	if provider == "" {
		return fallback, fmt.Errorf("collect: unsupported geoip provider %q", stored.Provider)
	}
	token := strings.TrimSpace(stored.Token)
	if len(token) > MaxGeoTokenBytes {
		return fallback, fmt.Errorf("collect: geoip token exceeds %d bytes", MaxGeoTokenBytes)
	}
	return GeoConfiguration{Provider: provider, Token: token, AllowInsecure: stored.AllowInsecure}, nil
}

// Encode serialises the configuration for app_setting.
func (c GeoConfiguration) Encode() (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("collect: encode geoip setting: %w", err)
	}
	return string(raw), nil
}

// MaskToken returns a display-only hint such as "••••abcd". The full token is
// never included, and a short token reveals nothing but its length class.
func MaskToken(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	runes := []rune(token)
	if len(runes) <= 4 {
		return "••••"
	}
	return "••••" + string(runes[len(runes)-4:])
}
