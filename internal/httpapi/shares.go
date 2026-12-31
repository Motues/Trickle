package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/store"
)

const (
	// shareTokenPrefix identifies a Trickle share token and makes leaked tokens
	// easy to recognise in logs or secret scanners.
	shareTokenPrefix = "trickle_sh_"
	// shareTokenRandomBytes is the entropy of the bearer token. Only its SHA-256
	// hash is stored, so a database leak cannot be replayed against the API.
	shareTokenRandomBytes = 32
	// shareTokenPrefixChars is how many random token characters are kept in
	// clear for display in the management list.
	shareTokenPrefixChars = 8
	// shareGrantHeader carries the short-lived unlock grant issued by
	// POST /api/public/share/{token}/unlock.
	shareGrantHeader = "X-Trickle-Share-Grant"
)

// shareLinkResponse is the management/list shape. It deliberately omits the
// token, token hash and password hash: the plaintext token is only returned
// once from create/rotate.
type shareLinkResponse struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Prefix             string   `json:"prefix"`
	Filters            []string `json:"filters"`
	Match              string   `json:"match"`
	IncludeAnnotations bool     `json:"includeAnnotations"`
	ExpiresAt          *int64   `json:"expiresAt"`
	HasPassword        bool     `json:"hasPassword"`
	CreatedAt          int64    `json:"createdAt"`
	LastUsedAt         *int64   `json:"lastUsedAt"`
	RevokedAt          *int64   `json:"revokedAt"`
}

// shareCreatedResponse adds the one-time secrets returned by create and
// rotate. They are never persisted in plaintext or returned again.
type shareCreatedResponse struct {
	shareLinkResponse
	Token string `json:"token"`
	Link  string `json:"link"`
}

type shareListResponse struct {
	Data []shareLinkResponse `json:"data"`
}

func unixSecondsPtrToMillis(value *int64) *int64 {
	if value == nil {
		return nil
	}
	ms := *value * 1000
	return &ms
}

func millisPtr(value *int64) *int64 {
	if value == nil {
		return nil
	}
	ms := *value
	return &ms
}

func shareLinkToResponse(link *store.ShareLink) shareLinkResponse {
	filters := link.Filters
	if filters == nil {
		filters = []string{}
	}
	return shareLinkResponse{
		ID:                 link.ID,
		Name:               link.Name,
		Prefix:             link.TokenPrefix,
		Filters:            append([]string{}, filters...),
		Match:              link.Match,
		IncludeAnnotations: link.IncludeAnnotations,
		ExpiresAt:          millisPtr(link.ExpiresAt),
		HasPassword:        link.HasPassword(),
		CreatedAt:          link.CreatedAt * 1000,
		LastUsedAt:         unixSecondsPtrToMillis(link.LastUsedAt),
		RevokedAt:          unixSecondsPtrToMillis(link.RevokedAt),
	}
}

func generateShareToken() (token, tokenHash, tokenPrefix string, err error) {
	buf := make([]byte, shareTokenRandomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", "", fmt.Errorf("httpapi: generate share token: %w", err)
	}
	token = shareTokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), token[:len(shareTokenPrefix)+shareTokenPrefixChars], nil
}

func hashShareToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func validShareToken(token string) bool {
	if !strings.HasPrefix(token, shareTokenPrefix) {
		return false
	}
	// 32 random bytes encode to 43 base64url characters; keep some room for
	// future formats while rejecting absurd URLs before hashing.
	return len(token) > len(shareTokenPrefix) && len(token) <= 128
}

// isShareUnlockPath reports whether path is exactly the public password unlock
// route. It is the only state-changing /api route exempt from the dashboard
// CSRF header besides the collection endpoints.
func isShareUnlockPath(path string) bool {
	const prefix = "/api/public/share/"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, "/unlock") {
		return false
	}
	token := strings.TrimSuffix(strings.TrimPrefix(path, prefix), "/unlock")
	return token != "" && !strings.Contains(token, "/")
}

// shareURL builds the browser URL of a public share. It uses the request host
// and scheme; X-Forwarded-Proto is honoured for deployments behind a TLS
// terminating reverse proxy, and TRICKLE_COOKIE_SECURE forces https.
func (s *Server) shareURL(r *http.Request, token string) string {
	scheme := "http"
	if r.TLS != nil || s.cfg.CookieSecure {
		scheme = "https"
	}
	if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); strings.EqualFold(proto, "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host + "/#/share/" + token
}

func (s *Server) shareCreatedResponse(r *http.Request, link *store.ShareLink, token string) shareCreatedResponse {
	return shareCreatedResponse{
		shareLinkResponse: shareLinkToResponse(link),
		Token:             token,
		Link:              s.shareURL(r, token),
	}
}

// canonicalShareFilters validates the requested filters through the analytics
// parser and stores them as canonical field:op:value strings. This is the
// server-side allowlist enforced on every public query.
func canonicalShareFilters(raw []string) ([]string, error) {
	filters, err := parseFilters(raw)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(filters))
	for _, f := range filters {
		value := f.Value
		if f.Op == "in" {
			parts := strings.Split(value, ",")
			trimmed := make([]string, 0, len(parts))
			for _, part := range parts {
				if part = strings.TrimSpace(part); part != "" {
					trimmed = append(trimmed, part)
				}
			}
			value = strings.Join(trimmed, ",")
		}
		out = append(out, f.Field+":"+f.Op+":"+value)
	}
	return out, nil
}

type createShareRequest struct {
	Name               string   `json:"name"`
	Filters            []string `json:"filters"`
	Match              string   `json:"match"`
	IncludeAnnotations bool     `json:"includeAnnotations"`
	ExpiresAt          *int64   `json:"expiresAt"`
	Password           string   `json:"password"`
}

func (s *Server) handleListShares(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	links, err := s.st.ListShareLinks(r.Context(), websiteID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	data := make([]shareLinkResponse, 0, len(links))
	for i := range links {
		data = append(data, shareLinkToResponse(&links[i]))
	}
	writeJSON(w, http.StatusOK, shareListResponse{Data: data})
}

func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req createShareRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "share link name is required")
		return
	}
	if len(name) > 100 {
		writeError(w, http.StatusBadRequest, "share link name is longer than 100 characters")
		return
	}

	filters, err := canonicalShareFilters(req.Filters)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var expiresAt *int64
	if req.ExpiresAt != nil {
		if *req.ExpiresAt <= s.now().UnixMilli() {
			writeError(w, http.StatusBadRequest, "expiresAt must be in the future")
			return
		}
		if *req.ExpiresAt > 1<<62 {
			writeError(w, http.StatusBadRequest, "expiresAt is too large")
			return
		}
		value := *req.ExpiresAt
		expiresAt = &value
	}

	var passwordHash string
	if req.Password != "" {
		hash, err := auth.HashPassword(req.Password)
		if err != nil {
			if errors.Is(err, auth.ErrWeakPassword) {
				writeError(w, http.StatusBadRequest, "password must be at least 8 characters")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid password")
			return
		}
		passwordHash = hash
	}

	token, tokenHash, tokenPrefix, err := generateShareToken()
	if err != nil {
		s.log.Error("create share: generate token", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	link, err := s.st.CreateShareLink(r.Context(), store.ShareLinkInput{
		WebsiteID:          websiteID,
		Name:               name,
		TokenHash:          tokenHash,
		TokenPrefix:        tokenPrefix,
		Filters:            filters,
		Match:              req.Match,
		IncludeAnnotations: req.IncludeAnnotations,
		PasswordHash:       passwordHash,
		ExpiresAt:          expiresAt,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.shareCreatedResponse(r, link, token))
}

func (s *Server) handleRotateShare(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	shareID := chi.URLParam(r, "shareID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	link, err := s.st.GetShareLink(r.Context(), shareID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if link.WebsiteID != websiteID {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if link.RevokedAt != nil {
		writeError(w, http.StatusConflict, "share link is revoked")
		return
	}
	if link.Expired(s.now().UnixMilli()) {
		writeError(w, http.StatusConflict, "share link is expired")
		return
	}

	token, tokenHash, tokenPrefix, err := generateShareToken()
	if err != nil {
		s.log.Error("rotate share: generate token", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	updated, err := s.st.RotateShareLink(r.Context(), websiteID, shareID, tokenHash, tokenPrefix, s.now().UnixMilli())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.shareCreatedResponse(r, updated, token))
}

func (s *Server) handleRevokeShare(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	shareID := chi.URLParam(r, "shareID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.st.RevokeShareLink(r.Context(), websiteID, shareID, s.now().Unix()); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type updateShareRequest struct {
	IncludeAnnotations *bool `json:"includeAnnotations"`
}

func (s *Server) handleUpdateShare(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	shareID := chi.URLParam(r, "shareID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var req updateShareRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.IncludeAnnotations == nil {
		writeError(w, http.StatusBadRequest, "includeAnnotations is required")
		return
	}
	link, err := s.st.UpdateShareAnnotations(r.Context(), websiteID, shareID, *req.IncludeAnnotations)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, shareLinkToResponse(link))
}

// -- public endpoints -------------------------------------------------------

// resolvePublicShare maps the token in the URL to an active share link and its
// website. Invalid/missing tokens and deleted websites are 404; revoked or
// expired links are 410. Every public endpoint starts here so revocation and
// expiry take effect immediately, without any response cache.
func (s *Server) resolvePublicShare(w http.ResponseWriter, r *http.Request) (*store.ShareLink, *store.Website, bool) {
	token := chi.URLParam(r, "token")
	if !validShareToken(token) {
		writeErrorCode(w, http.StatusNotFound, "share_not_found", "share link not found")
		return nil, nil, false
	}
	link, err := s.st.GetShareLinkByTokenHash(r.Context(), hashShareToken(token))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErrorCode(w, http.StatusNotFound, "share_not_found", "share link not found")
			return nil, nil, false
		}
		s.log.Error("public share: lookup link", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return nil, nil, false
	}
	if link.RevokedAt != nil {
		writeErrorCode(w, http.StatusGone, "share_revoked", "share link has been revoked")
		return nil, nil, false
	}
	if link.Expired(s.now().UnixMilli()) {
		writeErrorCode(w, http.StatusGone, "share_expired", "share link has expired")
		return nil, nil, false
	}
	site, err := s.st.GetWebsite(r.Context(), link.WebsiteID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErrorCode(w, http.StatusNotFound, "share_not_found", "share link not found")
			return nil, nil, false
		}
		s.log.Error("public share: lookup website", "share", link.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return nil, nil, false
	}
	return link, site, true
}

// requirePublicShareGrant enforces the password unlock for protected shares.
// The grant is bound to the share ID and expires after auth.ShareGrantTTL.
func (s *Server) requirePublicShareGrant(w http.ResponseWriter, r *http.Request, link *store.ShareLink) bool {
	if !link.HasPassword() {
		return true
	}
	grant := r.Header.Get(shareGrantHeader)
	if grant == "" || s.auth == nil || s.auth.ValidateShareGrant(grant, link.ID) != nil {
		writeErrorCode(w, http.StatusUnauthorized, "password_required", "password required")
		return false
	}
	return true
}

// touchShare records the successful use. A failure only affects the displayed
// "last used" timestamp, so it is logged and never fails the response.
func (s *Server) touchShare(r *http.Request, link *store.ShareLink) {
	if err := s.st.TouchShareLink(r.Context(), link.ID, s.now().Unix()); err != nil {
		s.log.Warn("public share: touch last_used_at", "share", link.ID, "err", err)
	}
}

type publicShareMeta struct {
	WebsiteName        string   `json:"websiteName"`
	Timezone           string   `json:"timezone"`
	Filters            []string `json:"filters"`
	Match              string   `json:"match"`
	IncludeAnnotations bool     `json:"includeAnnotations"`
	HasPassword        bool     `json:"hasPassword"`
	ExpiresAt          *int64   `json:"expiresAt"`
}

func (s *Server) handlePublicShareMeta(w http.ResponseWriter, r *http.Request) {
	link, site, ok := s.resolvePublicShare(w, r)
	if !ok {
		return
	}
	if !s.requirePublicShareGrant(w, r, link) {
		return
	}
	filters := link.Filters
	if filters == nil {
		filters = []string{}
	}
	s.touchShare(r, link)
	writeJSON(w, http.StatusOK, publicShareMeta{
		WebsiteName:        site.Name,
		Timezone:           site.Timezone,
		Filters:            append([]string{}, filters...),
		Match:              link.Match,
		IncludeAnnotations: link.IncludeAnnotations,
		HasPassword:        link.HasPassword(),
		ExpiresAt:          millisPtr(link.ExpiresAt),
	})
}

type unlockShareRequest struct {
	Password string `json:"password"`
}

type unlockShareResponse struct {
	Grant     string `json:"grant"`
	ExpiresAt int64  `json:"expiresAt"`
}

func (s *Server) handlePublicShareUnlock(w http.ResponseWriter, r *http.Request) {
	link, _, ok := s.resolvePublicShare(w, r)
	if !ok {
		return
	}
	if !link.HasPassword() {
		writeErrorCode(w, http.StatusBadRequest, "password_not_required", "share link is not password protected")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req unlockShareRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Password == "" {
		writeError(w, http.StatusBadRequest, "password is required")
		return
	}
	if len(req.Password) > 1024 {
		writeError(w, http.StatusBadRequest, "password is too long")
		return
	}

	now := time.Now()
	key := collect.ClientIP(r, s.cfg.ClientIPHeader, s.cfg.TrustedProxies)
	if s.shareLimiter != nil {
		if allowed, retry := s.shareLimiter.allow(key, now); !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
			writeError(w, http.StatusTooManyRequests, "too many failed password attempts")
			return
		}
	}

	if !auth.VerifyPassword(link.PasswordHash, req.Password) {
		if s.shareLimiter != nil {
			s.shareLimiter.fail(key, now)
		}
		writeErrorCode(w, http.StatusUnauthorized, "invalid_password", "invalid password")
		return
	}
	if s.shareLimiter != nil {
		s.shareLimiter.reset(key)
	}

	if s.auth == nil {
		s.log.Error("public share: auth manager is not configured", "share", link.ID)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	grant, expires, err := s.auth.IssueShareGrant(link.ID)
	if err != nil {
		s.log.Error("public share: issue grant", "share", link.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.touchShare(r, link)
	writeJSON(w, http.StatusOK, unlockShareResponse{Grant: grant, ExpiresAt: expires.UnixMilli()})
}

// parsePublicShareQuery builds an analytics.Query constrained to the share's
// website and saved filters. Callers cannot pass filter parameters: the stored
// filters are the only filter set. Time/unit/compare/search rules match the
// admin analytics endpoints with stricter validation on compare/search.
func (s *Server) parsePublicShareQuery(w http.ResponseWriter, r *http.Request, link *store.ShareLink, site *store.Website) (analytics.Query, analytics.CompareMode, bool) {
	params := r.URL.Query()
	if params.Has("filter") {
		writeError(w, http.StatusBadRequest, "filter is fixed by the share link")
		return analytics.Query{}, analytics.CompareNone, false
	}
	if params.Has("match") {
		writeError(w, http.StatusBadRequest, "match is fixed by the share link")
		return analytics.Query{}, analytics.CompareNone, false
	}

	loc, err := analytics.Location(site.Timezone)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return analytics.Query{}, analytics.CompareNone, false
	}

	startAt, hasStart, err := parseMillis(params.Get("startAt"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "startAt must be unix milliseconds")
		return analytics.Query{}, analytics.CompareNone, false
	}
	endAt, hasEnd, err := parseMillis(params.Get("endAt"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "endAt must be unix milliseconds")
		return analytics.Query{}, analytics.CompareNone, false
	}
	if !hasEnd {
		endAt = s.now().UnixMilli()
	}
	if !hasStart {
		startAt = endAt - int64(24*time.Hour/time.Millisecond)
	}
	if endAt <= startAt {
		writeError(w, http.StatusBadRequest, "endAt must be after startAt")
		return analytics.Query{}, "", false
	}

	var unit analytics.Unit
	if raw := params.Get("unit"); raw != "" {
		unit, err = analytics.ParseUnit(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "unit must be hour, day, week or month")
			return analytics.Query{}, analytics.CompareNone, false
		}
	}

	compareMode, err := analytics.ParseCompare(params.Get("compare"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "compare must be prev or yoy when set")
		return analytics.Query{}, analytics.CompareNone, false
	}

	search := strings.TrimSpace(params.Get("search"))
	if len(search) > 200 {
		writeError(w, http.StatusBadRequest, "search is longer than 200 characters")
		return analytics.Query{}, analytics.CompareNone, false
	}

	filters, err := parseFilters(link.Filters)
	if err != nil {
		s.log.Error("public share: invalid stored filters", "share", link.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return analytics.Query{}, analytics.CompareNone, false
	}

	q := analytics.Query{
		WebsiteID: site.ID,
		Start:     startAt / 1000,
		End:       (endAt + 999) / 1000,
		Unit:      unit,
		Loc:       loc,
		Filters:   filters,
		Search:    search,
		Match:     link.Match,
	}
	return q, compareMode, true
}

func (s *Server) handlePublicShareStats(w http.ResponseWriter, r *http.Request) {
	link, site, ok := s.resolvePublicShare(w, r)
	if !ok {
		return
	}
	if !s.requirePublicShareGrant(w, r, link) {
		return
	}
	q, compare, ok := s.parsePublicShareQuery(w, r, link, site)
	if !ok {
		return
	}
	stats, err := s.analytics.StatsMode(r.Context(), q, compare)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.touchShare(r, link)
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handlePublicSharePageviews(w http.ResponseWriter, r *http.Request) {
	link, site, ok := s.resolvePublicShare(w, r)
	if !ok {
		return
	}
	if !s.requirePublicShareGrant(w, r, link) {
		return
	}
	q, compare, ok := s.parsePublicShareQuery(w, r, link, site)
	if !ok {
		return
	}
	result, err := s.analytics.PageviewsMode(r.Context(), q, compare)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.touchShare(r, link)
	writeJSON(w, http.StatusOK, result)
}

// shareMetricTypes is the aggregate-only metric allowlist for public shares.
// It mirrors analytics.metrics metricSpec: every entry is a grouped dimension
// (value plus count/visitors), never raw events, sessions, props or exports.
var shareMetricTypes = map[string]struct{}{
	"path": {}, "entry": {}, "exit": {}, "referrer": {}, "channel": {},
	"country": {}, "region": {}, "city": {}, "browser": {}, "os": {},
	"device": {}, "screen": {}, "language": {}, "hostname": {}, "event": {},
	"tag": {}, "utm_source": {}, "utm_medium": {}, "utm_campaign": {},
	"utm_content": {}, "utm_term": {},
	"gclid": {}, "fbclid": {}, "msclkid": {}, "ttclid": {}, "li_fat_id": {}, "twclid": {},
}

func (s *Server) handlePublicShareMetrics(w http.ResponseWriter, r *http.Request) {
	link, site, ok := s.resolvePublicShare(w, r)
	if !ok {
		return
	}
	if !s.requirePublicShareGrant(w, r, link) {
		return
	}
	q, _, ok := s.parsePublicShareQuery(w, r, link, site)
	if !ok {
		return
	}

	params := r.URL.Query()
	typ := strings.TrimSpace(params.Get("type"))
	if typ == "" {
		writeError(w, http.StatusBadRequest, "type is required")
		return
	}
	if _, allowed := shareMetricTypes[typ]; !allowed {
		writeError(w, http.StatusBadRequest, "unknown metric type")
		return
	}

	limit := 20
	if raw := params.Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 100 {
			writeError(w, http.StatusBadRequest, "limit must be an integer between 1 and 100")
			return
		}
		limit = value
	}
	offset := 0
	if raw := params.Get("offset"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			writeError(w, http.StatusBadRequest, "offset must be a non-negative integer")
			return
		}
		offset = value
	}

	values, err := s.analytics.Metrics(r.Context(), q, analytics.MetricsQuery{
		Type:   typ,
		Limit:  limit,
		Offset: offset,
		Search: q.Search,
	})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.touchShare(r, link)
	writeJSON(w, http.StatusOK, map[string]any{"type": typ, "values": values})
}
