package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/store"
)

// maxGeoSettingBody bounds the settings payload. A token is at most
// collect.MaxGeoTokenBytes; everything else is a few short fields.
const maxGeoSettingBody = 8 << 10

// geoIPSettingsResponse is the flat shape the dashboard consumes. The stored
// token is never returned, only whether one exists and a display hint.
type geoIPSettingsResponse struct {
	Provider           string `json:"provider"`
	TokenConfigured    bool   `json:"tokenConfigured"`
	TokenHint          string `json:"tokenHint"`
	AllowInsecure      bool   `json:"allowInsecure"`
	LocalSource        string `json:"localSource"`
	LocalCityAvailable bool   `json:"localCityAvailable"`
	UpdatedAt          int64  `json:"updatedAt"`
}

type updateGeoIPSettingsRequest struct {
	Provider      string `json:"provider"`
	Token         string `json:"token"`
	ClearToken    bool   `json:"clearToken"`
	AllowInsecure bool   `json:"allowInsecure"`
}

type testGeoIPRequest struct {
	IP string `json:"ip"`
}

type testGeoIPResponse struct {
	IP        string `json:"ip"`
	Country   string `json:"country"`
	Region    string `json:"region"`
	City      string `json:"city"`
	Source    string `json:"source"`
	LatencyMs int64  `json:"latencyMs"`
}

func (s *Server) handleGetGeoIPSettings(w http.ResponseWriter, r *http.Request) {
	cfg, updatedAt := s.loadGeoConfiguration(r.Context())
	writeJSON(w, http.StatusOK, s.geoIPSettingsResponse(cfg, updatedAt))
}

func (s *Server) handleUpdateGeoIPSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGeoSettingBody)
	var req updateGeoIPSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	provider := collect.NormalizeGeoProvider(req.Provider)
	if provider == "" {
		writeError(w, http.StatusBadRequest, "provider must be one of local, ipinfo, ipapi")
		return
	}

	existing, _ := s.loadGeoConfiguration(r.Context())
	token := strings.TrimSpace(req.Token)
	switch {
	case req.ClearToken:
		// Removing the credential only makes sense for the local provider:
		// an online provider without a token would silently stop working.
		token = ""
		provider = collect.GeoProviderLocal
	case token == "":
		// An omitted token keeps the stored one, so the dashboard never has to
		// round-trip the secret.
		token = existing.Token
	}
	if len(token) > collect.MaxGeoTokenBytes {
		writeError(w, http.StatusBadRequest, "token is too long")
		return
	}
	if provider == collect.GeoProviderIPInfo && token == "" {
		writeError(w, http.StatusBadRequest, "ipinfo requires a token")
		return
	}
	if provider == collect.GeoProviderIPAPI && !req.AllowInsecure {
		writeError(w, http.StatusBadRequest, "ipapi uses plaintext HTTP; confirm allowInsecure to enable it")
		return
	}

	cfg := collect.GeoConfiguration{Provider: provider, Token: token, AllowInsecure: req.AllowInsecure}
	raw, err := cfg.Encode()
	if err != nil {
		s.log.Error("encode geoip setting", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.st.SetSetting(r.Context(), collect.GeoSettingKey, raw); err != nil {
		s.log.Error("save geoip setting", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	// Apply immediately: the collector keeps a resolver in memory.
	s.col.ConfigureGeo(provider, token, req.AllowInsecure)
	updatedAt := s.geoSettingUpdatedAt(r.Context())
	writeJSON(w, http.StatusOK, s.geoIPSettingsResponse(cfg, updatedAt))
}

func (s *Server) handleTestGeoIP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGeoSettingBody)
	var req testGeoIPRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	ip := strings.TrimSpace(req.IP)
	if !collect.IsPublicIP(ip) {
		writeError(w, http.StatusBadRequest, "ip must be a public IP address")
		return
	}

	// Test exactly the saved configuration. Re-applying it also covers a
	// settings change made while this process was running outside the API.
	cfg, _ := s.loadGeoConfiguration(r.Context())
	s.col.ConfigureGeo(cfg.Provider, cfg.Token, cfg.AllowInsecure)

	start := time.Now()
	result, err := s.col.TestGeo(r.Context(), ip)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		if errors.Is(err, collect.ErrGeoInvalidIP) {
			writeError(w, http.StatusBadRequest, "ip must be a public IP address")
			return
		}
		message := "geoip lookup failed"
		if detail := safeGeoError(err, cfg.Token); detail != "" {
			message += ": " + detail
		}
		writeError(w, http.StatusBadGateway, message)
		return
	}

	writeJSON(w, http.StatusOK, testGeoIPResponse{
		IP:        ip,
		Country:   result.Country,
		Region:    result.Region,
		City:      result.City,
		Source:    result.Source,
		LatencyMs: latency,
	})
}

// loadGeoConfiguration reads the stored setting. Missing or invalid values
// fall back to local-only, matching startup behaviour.
func (s *Server) loadGeoConfiguration(ctx context.Context) (collect.GeoConfiguration, int64) {
	defaults := collect.GeoConfiguration{Provider: collect.GeoProviderLocal}

	raw, err := s.st.GetSetting(ctx, collect.GeoSettingKey)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Warn("read geoip setting", "err", err)
		}
		return defaults, 0
	}

	updatedAt := s.geoSettingUpdatedAt(ctx)
	cfg, err := collect.ParseGeoConfiguration(raw)
	if err != nil {
		s.log.Warn("invalid geoip setting; using the local database", "err", err)
		return defaults, updatedAt
	}
	return cfg, updatedAt
}

func (s *Server) geoIPSettingsResponse(cfg collect.GeoConfiguration, updatedAt int64) geoIPSettingsResponse {
	status := s.col.GeoStatus()
	return geoIPSettingsResponse{
		Provider:           cfg.Provider,
		TokenConfigured:    cfg.Token != "",
		TokenHint:          collect.MaskToken(cfg.Token),
		AllowInsecure:      cfg.AllowInsecure,
		LocalSource:        status.LocalSource,
		LocalCityAvailable: status.LocalCityAvailable,
		UpdatedAt:          updatedAt,
	}
}

// geoSettingUpdatedAt reads the row timestamp so the dashboard can show when
// the configuration last changed. A read failure is not worth failing the
// request over; 0 simply means unknown.
func (s *Server) geoSettingUpdatedAt(ctx context.Context) int64 {
	var updatedAt int64
	if err := s.st.Reader().QueryRowContext(ctx,
		`SELECT updated_at FROM app_setting WHERE key = ?`, collect.GeoSettingKey).Scan(&updatedAt); err != nil {
		return 0
	}
	return updatedAt
}

// safeGeoError makes a provider error readable without ever echoing the token.
func safeGeoError(err error, token string) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if token != "" {
		message = strings.ReplaceAll(message, token, "[redacted]")
	}
	if len(message) > 300 {
		message = message[:300]
	}
	return message
}
