// Package auth implements dashboard authentication: password hashing, signed
// session cookies and first-run bootstrap.
//
// Passwords use PBKDF2-HMAC-SHA256 from the standard library (Go 1.24+), which
// keeps the binary dependency-free. Cookies are HMAC-signed, opaque strings;
// the payload carries the user ID, a version that changes when the password
// does and the ID of a server-side auth_session row. Logout and sign-out-
// everywhere revoke that row, while password and username changes alter the
// version/username claims, so old cookies stop working immediately and the
// revocation survives restarts.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// passwordScheme is stored as the first field so hashes can be upgraded
	// later without guessing.
	passwordScheme = "pbkdf2-sha256"
	// pbkdf2Iterations is roughly 0.2 s on a modern desktop; high enough for
	// a single-admin tool without making tests painful.
	pbkdf2Iterations = 210_000
	passwordKeyLen   = 32
	passwordSaltLen  = 16
)

// Password-related sentinel errors.
var (
	ErrWeakPassword = errors.New("auth: password must be at least 8 characters")
	ErrInvalidHash  = errors.New("auth: invalid password hash")
	ErrInvalidToken = errors.New("auth: invalid token")
)

// HashPassword derives a salted PBKDF2 hash in the format
// pbkdf2-sha256$<iterations>$<salt>$<key>.
func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", ErrWeakPassword
	}
	if len(password) > 1024 {
		return "", fmt.Errorf("auth: password is too long")
	}

	salt := make([]byte, passwordSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: random salt: %w", err)
	}

	key, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, passwordKeyLen)
	if err != nil {
		return "", fmt.Errorf("auth: derive password: %w", err)
	}

	return fmt.Sprintf("%s$%d$%s$%s",
		passwordScheme,
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPassword reports whether password matches the encoded hash. It is safe
// against malformed hashes and uses a constant-time comparison.
func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != passwordScheme {
		return false
	}

	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 || iterations > 2_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}

	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// GeneratePassword returns a URL-safe random password. It is used for the
// first-run admin and for `-create-user` without an explicit password.
func GeneratePassword(bytes int) (string, error) {
	if bytes < 12 {
		bytes = 12
	}
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generate password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
