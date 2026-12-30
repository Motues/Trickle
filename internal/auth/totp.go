package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// TOTPPeriod is the standard 30-second TOTP time step.
	TOTPPeriod = 30 * time.Second
	// TOTPDigits is the standard six-digit TOTP code length.
	TOTPDigits = 6
	// TOTPSkew is how many adjacent time steps are accepted to tolerate clock
	// drift between the server and the authenticator app.
	TOTPSkew = 1
	// TOTPSecretBytes is the size of the raw shared secret (160 bits, the RFC
	// 4226 recommendation and the size authenticator apps expect).
	TOTPSecretBytes = 20
	// RecoveryCodeCount is how many single-use recovery codes are issued.
	RecoveryCodeCount = 10
	// recoveryCodeBytes gives 80 bits of entropy per recovery code.
	recoveryCodeBytes = 10
)

var (
	// ErrInvalidCode means a TOTP or recovery code did not match.
	ErrInvalidCode = errors.New("auth: invalid verification code")
	// ErrInvalidSecret means an encrypted TOTP secret could not be opened.
	ErrInvalidSecret = errors.New("auth: invalid two-factor secret")
)

var base32NoPadding = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret returns a new random base32-encoded TOTP secret without
// padding, suitable for manual entry and otpauth URIs.
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, TOTPSecretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generate totp secret: %w", err)
	}
	return base32NoPadding.EncodeToString(buf), nil
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	secret = strings.ToUpper(strings.TrimSpace(secret))
	secret = strings.ReplaceAll(secret, " ", "")
	secret = strings.ReplaceAll(secret, "-", "")
	if secret == "" {
		return nil, fmt.Errorf("%w: empty secret", ErrInvalidSecret)
	}
	// Accept padded input too, since users may paste a formatted key.
	decoded, err := base32NoPadding.DecodeString(strings.TrimRight(secret, "="))
	if err != nil {
		return nil, fmt.Errorf("%w: decode secret", ErrInvalidSecret)
	}
	return decoded, nil
}

// TOTPStep returns the RFC 6238 time step for now.
func TOTPStep(now time.Time) int64 {
	return now.Unix() / int64(TOTPPeriod/time.Second)
}

// TOTPCodeAt computes the six-digit TOTP code for step using HMAC-SHA1.
func TOTPCodeAt(secret []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", TOTPDigits, value%1_000_000)
}

// VerifyTOTP checks code against secret with a ±TOTPSkew step window and
// returns the matched step. The caller must persist the step to reject
// replays. The comparison is constant-time for each candidate.
func VerifyTOTP(secret, code string, now time.Time) (int64, bool) {
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return 0, false
	}
	code = strings.TrimSpace(code)
	if len(code) != TOTPDigits {
		return 0, false
	}
	for _, b := range []byte(code) {
		if b < '0' || b > '9' {
			return 0, false
		}
	}
	current := TOTPStep(now)
	for delta := int64(-TOTPSkew); delta <= TOTPSkew; delta++ {
		step := current + delta
		if step < 0 {
			continue
		}
		want := TOTPCodeAt(key, step)
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// TOTPUri builds the otpauth:// URI consumed by authenticator apps. The
// account label is bounded so the resulting QR code stays within the encoder's
// supported capacity; the secret and issuer are unaffected.
func TOTPUri(issuer, account, secret string) string {
	const maxAccountRunes = 64
	account = strings.TrimSpace(account)
	if utf8.RuneCountInString(account) > maxAccountRunes {
		account = string([]rune(account)[:maxAccountRunes])
	}
	label := issuer
	if account != "" {
		label = issuer + ":" + account
	}
	escaped := url.PathEscape(label)
	escaped = strings.ReplaceAll(escaped, "%3A", ":")
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + escaped + "?" + q.Encode()
}

// deriveTOTPKey turns TRICKLE_SECRET into a dedicated AES-256 key. The label
// keeps this key independent from the session and share-grant HMAC domains.
func deriveTOTPKey(secret []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("trickle.totp.key.v1"))
	return mac.Sum(nil)
}

// SealTOTPSecret encrypts a TOTP secret with AES-256-GCM. The returned string
// is base64(nonce || ciphertext || tag).
func (m *Manager) SealTOTPSecret(secret string) (string, error) {
	if m == nil || len(m.totpKey) == 0 {
		return "", fmt.Errorf("%w: missing totp key", ErrInvalidSecret)
	}
	block, err := aes.NewCipher(m.totpKey)
	if err != nil {
		return "", fmt.Errorf("auth: totp cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("auth: totp gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("auth: totp nonce: %w", err)
	}
	sealed := gcm.Seal(nil, nonce, []byte(secret), []byte("trickle-totp-v1"))
	out := append(nonce, sealed...)
	return base64.RawStdEncoding.EncodeToString(out), nil
}

// OpenTOTPSecret opens a value produced by SealTOTPSecret.
func (m *Manager) OpenTOTPSecret(encoded string) (string, error) {
	if m == nil || len(m.totpKey) == 0 {
		return "", fmt.Errorf("%w: missing totp key", ErrInvalidSecret)
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", fmt.Errorf("%w: decode ciphertext", ErrInvalidSecret)
	}
	block, err := aes.NewCipher(m.totpKey)
	if err != nil {
		return "", fmt.Errorf("auth: open totp cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("auth: open totp gcm: %w", err)
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("%w: short ciphertext", ErrInvalidSecret)
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, []byte("trickle-totp-v1"))
	if err != nil {
		return "", fmt.Errorf("%w: decrypt", ErrInvalidSecret)
	}
	return string(plain), nil
}

// GenerateRecoveryCodes returns RecoveryCodeCount formatted one-time codes and
// their normalized form (uppercase, separators removed). Only the normalized
// values are hashed for storage.
func GenerateRecoveryCodes() (display []string, normalized []string, err error) {
	seen := make(map[string]struct{}, RecoveryCodeCount)
	for len(display) < RecoveryCodeCount {
		buf := make([]byte, recoveryCodeBytes)
		if _, err := rand.Read(buf); err != nil {
			return nil, nil, fmt.Errorf("auth: generate recovery code: %w", err)
		}
		code := base32NoPadding.EncodeToString(buf)
		if _, dup := seen[code]; dup {
			continue
		}
		seen[code] = struct{}{}
		var groups []string
		for i := 0; i < len(code); i += 4 {
			end := i + 4
			if end > len(code) {
				end = len(code)
			}
			groups = append(groups, code[i:end])
		}
		normalized = append(normalized, code)
		display = append(display, strings.Join(groups, "-"))
	}
	return display, normalized, nil
}

// NormalizeRecoveryCode canonicalizes user input so spacing, hyphens and case
// differences still match the stored hash.
func NormalizeRecoveryCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, "-", "")
	code = strings.ReplaceAll(code, " ", "")
	return code
}

// HashRecoveryCode returns the hex SHA-256 digest stored for a recovery code.
// Codes carry 80 bits of entropy, so a fast digest is sufficient and lets a
// login attempt scan the small set of unused hashes.
func HashRecoveryCode(normalized string) string {
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}
