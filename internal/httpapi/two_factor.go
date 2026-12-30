package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Motues/trickle/internal/auth"
	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/qrcode"
	"github.com/Motues/trickle/internal/store"
)

const (
	challengeTTL      = 5 * time.Minute
	challengeTokenLen = 32
)

type twoFactorStatusResponse struct {
	Enabled                bool `json:"enabled"`
	Pending                bool `json:"pending"`
	RecoveryCodesRemaining int  `json:"recoveryCodesRemaining"`
}

type twoFactorSetupRequest struct {
	CurrentPassword string `json:"currentPassword"`
}

type twoFactorSetupResponse struct {
	Secret     string `json:"secret"`
	OTPAuthURI string `json:"otpauthUri"`
	QRCode     string `json:"qrCode"`
}

type twoFactorCodeRequest struct {
	Code string `json:"code"`
}

type twoFactorProofRequest struct {
	CurrentPassword string `json:"currentPassword"`
	Code            string `json:"code"`
}

type twoFactorRecoveryCodesResponse struct {
	RecoveryCodes []string `json:"recoveryCodes"`
}

type loginTwoFactorRequest struct {
	Challenge string `json:"challenge"`
	Code      string `json:"code"`
}

func newChallengeToken() (string, string, error) {
	buf := make([]byte, challengeTokenLen)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

func challengeHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Server) twoFactorLimiterKey(userID string) string {
	return "totp:" + userID
}

func (s *Server) writeRetryAfter(w http.ResponseWriter, retry time.Duration) {
	seconds := int(math.Ceil(retry.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
}

// verifySecondFactor accepts a six-digit TOTP code or a one-time recovery
// code. A successful TOTP check advances the stored step; a successful recovery
// check marks the code used. Both state changes are atomic, so concurrent
// requests cannot replay the same credential.
func (s *Server) verifySecondFactor(ctx context.Context, userID, code string, now time.Time) (bool, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return false, nil
	}
	if isTOTPCode(code) {
		totp, err := s.st.GetUserTOTP(ctx, userID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return false, nil
			}
			return false, err
		}
		if !totp.Enabled() {
			return false, nil
		}
		secret, err := s.auth.OpenTOTPSecret(totp.SecretCipher)
		if err != nil {
			return false, err
		}
		step, ok := auth.VerifyTOTP(secret, code, now)
		if !ok {
			return false, nil
		}
		advanced, err := s.st.AdvanceTOTPStep(ctx, userID, step, now.Unix())
		if err != nil {
			return false, err
		}
		return advanced, nil
	}

	normalized := auth.NormalizeRecoveryCode(code)
	if normalized == "" {
		return false, nil
	}
	hash := auth.HashRecoveryCode(normalized)
	codes, err := s.st.ListUnusedRecoveryCodes(ctx, userID)
	if err != nil {
		return false, err
	}
	matchID := ""
	for _, stored := range codes {
		if subtle.ConstantTimeCompare([]byte(stored.CodeHash), []byte(hash)) == 1 && matchID == "" {
			matchID = stored.ID
		}
	}
	if matchID == "" {
		return false, nil
	}
	consumed, err := s.st.ConsumeRecoveryCode(ctx, matchID, now.Unix())
	if err != nil {
		return false, err
	}
	return consumed, nil
}

func isTOTPCode(code string) bool {
	if len(code) != auth.TOTPDigits {
		return false
	}
	for _, b := range []byte(code) {
		if b < '0' || b > '9' {
			return false
		}
	}
	return true
}

// verifyAccountProof accepts either the current password or a valid second
// factor. The UI asks for one of them when disabling or rotating recovery
// codes.
func (s *Server) verifyAccountProof(ctx context.Context, user *store.User, currentPassword, code string, now time.Time) (bool, error) {
	if currentPassword != "" && auth.VerifyPassword(user.PasswordHash, currentPassword) {
		return true, nil
	}
	if strings.TrimSpace(code) == "" {
		return false, nil
	}
	return s.verifySecondFactor(ctx, user.ID, code, now)
}

// checkTwoFactorLimiter reports whether the per-account TOTP budget allows an
// attempt and writes a 429 when it does not.
func (s *Server) checkTwoFactorLimiter(w http.ResponseWriter, userID string, now time.Time) bool {
	if ok, retry := s.totpLimiter.allow(s.twoFactorLimiterKey(userID), now); !ok {
		s.writeRetryAfter(w, retry)
		writeError(w, http.StatusTooManyRequests, "too many failed verification attempts")
		return false
	}
	return true
}

func (s *Server) handleTwoFactorStatus(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	resp := twoFactorStatusResponse{}
	totp, err := s.st.GetUserTOTP(r.Context(), user.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.log.Error("two-factor status", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if totp != nil {
		resp.Enabled = totp.Enabled()
		resp.Pending = !totp.Enabled()
		if resp.Enabled {
			remaining, err := s.st.CountUnusedRecoveryCodes(r.Context(), user.ID)
			if err != nil {
				s.log.Error("two-factor status: count recovery codes", "err", err)
				writeError(w, http.StatusInternalServerError, "internal error")
				return
			}
			resp.RecoveryCodesRemaining = remaining
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req twoFactorSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.CurrentPassword == "" {
		writeError(w, http.StatusBadRequest, "current password is required")
		return
	}

	now := time.Now()
	if !s.checkTwoFactorLimiter(w, user.ID, now) {
		return
	}
	if !auth.VerifyPassword(user.PasswordHash, req.CurrentPassword) {
		s.totpLimiter.fail(s.twoFactorLimiterKey(user.ID), now)
		writeError(w, http.StatusUnauthorized, "current password is incorrect")
		return
	}
	s.totpLimiter.reset(s.twoFactorLimiterKey(user.ID))

	if existing, err := s.st.GetUserTOTP(r.Context(), user.ID); err == nil && existing.Enabled() {
		writeError(w, http.StatusConflict, "two-factor authentication is already enabled")
		return
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.log.Error("two-factor setup: read state", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		s.log.Error("two-factor setup: generate secret", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	sealed, err := s.auth.SealTOTPSecret(secret)
	if err != nil {
		s.log.Error("two-factor setup: seal secret", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.st.UpsertPendingTOTP(r.Context(), user.ID, sealed, now.Unix()); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "two-factor authentication is already enabled")
			return
		}
		s.log.Error("two-factor setup: save secret", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	uri := auth.TOTPUri("Trickle", user.Username, secret)
	code, err := qrcode.Encode(uri)
	if err != nil {
		s.log.Error("two-factor setup: encode qr", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	svg, err := code.SVG(8)
	if err != nil {
		s.log.Error("two-factor setup: render qr", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	dataURL := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
	writeJSON(w, http.StatusOK, twoFactorSetupResponse{
		Secret:     secret,
		OTPAuthURI: uri,
		QRCode:     dataURL,
	})
}

func (s *Server) handleTwoFactorEnable(w http.ResponseWriter, r *http.Request) {
	user := userFrom(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req twoFactorCodeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Code = strings.TrimSpace(req.Code)
	if req.Code == "" {
		writeError(w, http.StatusBadRequest, "verification code is required")
		return
	}

	now := time.Now()
	if !s.checkTwoFactorLimiter(w, user.ID, now) {
		return
	}
	totp, err := s.st.GetUserTOTP(r.Context(), user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "two-factor authentication setup has not started")
			return
		}
		s.log.Error("two-factor enable: read state", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if totp.Enabled() {
		writeError(w, http.StatusConflict, "two-factor authentication is already enabled")
		return
	}
	secret, err := s.auth.OpenTOTPSecret(totp.SecretCipher)
	if err != nil {
		s.log.Error("two-factor enable: open secret", "err", err)
		writeError(w, http.StatusInternalServerError, "two-factor authentication is unavailable; restart with the original TRICKLE_SECRET or reset it offline")
		return
	}
	step, ok := auth.VerifyTOTP(secret, req.Code, now)
	if !ok {
		s.totpLimiter.fail(s.twoFactorLimiterKey(user.ID), now)
		writeError(w, http.StatusUnauthorized, "invalid verification code")
		return
	}

	display, normalized, err := auth.GenerateRecoveryCodes()
	if err != nil {
		s.log.Error("two-factor enable: generate recovery codes", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	hashes := make([]string, len(normalized))
	for i, code := range normalized {
		hashes[i] = auth.HashRecoveryCode(code)
	}
	if err := s.st.EnableTOTP(r.Context(), user.ID, now.Unix(), step, hashes); err != nil {
		s.log.Error("two-factor enable: persist", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.revokeOtherSessionsAndReissue(w, r, user); err != nil {
		s.log.Error("two-factor enable: revoke sessions", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.totpLimiter.reset(s.twoFactorLimiterKey(user.ID))
	s.pruneAuthSessions(r.Context())
	writeJSON(w, http.StatusOK, twoFactorRecoveryCodesResponse{RecoveryCodes: display})
}

func (s *Server) handleTwoFactorDisable(w http.ResponseWriter, r *http.Request) {
	s.handleTwoFactorProofAction(w, r, func(user *store.User) (any, error) {
		return nil, s.st.DisableTOTP(r.Context(), user.ID)
	})
}

func (s *Server) handleRegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	s.handleTwoFactorProofAction(w, r, func(user *store.User) (any, error) {
		display, normalized, err := auth.GenerateRecoveryCodes()
		if err != nil {
			return nil, err
		}
		hashes := make([]string, len(normalized))
		for i, code := range normalized {
			hashes[i] = auth.HashRecoveryCode(code)
		}
		if err := s.st.ReplaceRecoveryCodes(r.Context(), user.ID, hashes, time.Now().Unix()); err != nil {
			return nil, err
		}
		return twoFactorRecoveryCodesResponse{RecoveryCodes: display}, nil
	})
}

// handleTwoFactorProofAction runs a password-or-code protected account change,
// revokes every other dashboard session and reissues this browser's cookie.
func (s *Server) handleTwoFactorProofAction(w http.ResponseWriter, r *http.Request, action func(user *store.User) (any, error)) {
	user := userFrom(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req twoFactorProofRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.CurrentPassword == "" && strings.TrimSpace(req.Code) == "" {
		writeError(w, http.StatusBadRequest, "current password or verification code is required")
		return
	}

	now := time.Now()
	if !s.checkTwoFactorLimiter(w, user.ID, now) {
		return
	}
	totp, err := s.st.GetUserTOTP(r.Context(), user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "two-factor authentication is not enabled")
			return
		}
		s.log.Error("two-factor action: read state", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !totp.Enabled() {
		writeError(w, http.StatusBadRequest, "two-factor authentication is not enabled")
		return
	}
	ok, err := s.verifyAccountProof(r.Context(), user, req.CurrentPassword, req.Code, now)
	if err != nil {
		s.log.Error("two-factor action: verify proof", "err", err)
		writeError(w, http.StatusInternalServerError, "two-factor authentication is unavailable; use the current password or reset it offline")
		return
	}
	if !ok {
		s.totpLimiter.fail(s.twoFactorLimiterKey(user.ID), now)
		writeError(w, http.StatusUnauthorized, "invalid password or verification code")
		return
	}
	payload, err := action(user)
	if err != nil {
		s.log.Error("two-factor action: persist", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.revokeOtherSessionsAndReissue(w, r, user); err != nil {
		s.log.Error("two-factor action: revoke sessions", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.totpLimiter.reset(s.twoFactorLimiterKey(user.ID))
	s.pruneAuthSessions(r.Context())
	if payload != nil {
		writeJSON(w, http.StatusOK, payload)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) revokeOtherSessionsAndReissue(w http.ResponseWriter, r *http.Request, user *store.User) error {
	if _, err := s.auth.RevokeAllSessions(r.Context(), user.ID); err != nil {
		return err
	}
	token, expires, err := s.auth.Issue(r.Context(), user)
	if err != nil {
		return err
	}
	s.setSessionCookie(w, token, expires)
	return nil
}

func (s *Server) handleLoginTwoFactor(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req loginTwoFactorRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Challenge = strings.TrimSpace(req.Challenge)
	req.Code = strings.TrimSpace(req.Code)
	if req.Challenge == "" || req.Code == "" {
		writeError(w, http.StatusBadRequest, "challenge and code are required")
		return
	}

	now := time.Now()
	key := collect.ClientIP(r, s.cfg.ClientIPHeader, s.cfg.TrustedProxies)
	if ok, retry := s.limiter.allow(key, now); !ok {
		s.writeRetryAfter(w, retry)
		writeError(w, http.StatusTooManyRequests, "too many failed login attempts")
		return
	}

	challenge, err := s.st.GetAuthChallenge(r.Context(), challengeHash(req.Challenge))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.limiter.fail(key, now)
			writeError(w, http.StatusUnauthorized, "invalid or expired login challenge")
			return
		}
		s.log.Error("login two-factor: read challenge", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if challenge.UsedAt != nil || challenge.ExpiresAt <= now.Unix() {
		s.limiter.fail(key, now)
		writeError(w, http.StatusUnauthorized, "invalid or expired login challenge")
		return
	}
	user, err := s.st.GetUserByID(r.Context(), challenge.UserID)
	if err != nil {
		s.limiter.fail(key, now)
		writeError(w, http.StatusUnauthorized, "invalid or expired login challenge")
		return
	}
	if ok, retry := s.totpLimiter.allow(s.twoFactorLimiterKey(user.ID), now); !ok {
		s.writeRetryAfter(w, retry)
		writeError(w, http.StatusTooManyRequests, "too many failed verification attempts")
		return
	}

	ok, err := s.verifySecondFactor(r.Context(), user.ID, req.Code, now)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidSecret) {
			s.log.Error("login two-factor: open totp secret", "err", err)
			writeError(w, http.StatusInternalServerError, "two-factor authentication is unavailable; use a recovery code or reset it offline")
			return
		}
		s.log.Error("login two-factor: verify", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !ok {
		s.limiter.fail(key, now)
		s.totpLimiter.fail(s.twoFactorLimiterKey(user.ID), now)
		writeError(w, http.StatusUnauthorized, "invalid verification code")
		return
	}
	consumed, err := s.st.ConsumeAuthChallenge(r.Context(), challenge.ID, now.Unix())
	if err != nil {
		s.log.Error("login two-factor: consume challenge", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !consumed {
		s.limiter.fail(key, now)
		writeError(w, http.StatusUnauthorized, "invalid or expired login challenge")
		return
	}

	token, expires, err := s.auth.Issue(r.Context(), user)
	if err != nil {
		s.log.Error("login two-factor: issue token", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.limiter.reset(key)
	s.totpLimiter.reset(s.twoFactorLimiterKey(user.ID))
	s.pruneAuthSessions(r.Context())
	s.setSessionCookie(w, token, expires)
	w.WriteHeader(http.StatusNoContent)
}
