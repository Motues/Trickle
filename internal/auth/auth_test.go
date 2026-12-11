package auth

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(hash, "pbkdf2-sha256$") {
		t.Fatalf("hash = %q", hash)
	}
	if !VerifyPassword(hash, "correct horse battery staple") {
		t.Fatal("correct password rejected")
	}
	if VerifyPassword(hash, "wrong password") {
		t.Fatal("wrong password accepted")
	}

	second, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if second == hash {
		t.Fatal("hashes are identical; salt is not random")
	}
}

func TestHashPasswordValidation(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
	if _, err := HashPassword(strings.Repeat("x", 2000)); err == nil {
		t.Fatal("oversized password accepted")
	}

	malformed := []string{
		"",
		"plain",
		"pbkdf2-sha256$abc$c2FsdA$aGFzaA",
		"pbkdf2-sha256$0$c2FsdA$aGFzaA",
		"pbkdf2-sha256$210000$***$aGFzaA",
		"bcrypt$210000$c2FsdA$aGFzaA",
	}
	for _, encoded := range malformed {
		if VerifyPassword(encoded, "whatever") {
			t.Errorf("VerifyPassword(%q) = true", encoded)
		}
	}
}

func TestTokenRoundTrip(t *testing.T) {
	manager := NewManager([]byte("token-test-secret"), DefaultTTL)
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	manager.SetClock(func() time.Time { return now })

	user := &store.User{ID: "user-1", Username: "admin", Role: "admin", UpdatedAt: 100}
	token, expires, err := manager.Issue(user)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if !expires.After(now) {
		t.Fatalf("expires = %v", expires)
	}

	claims, err := manager.Parse(token)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if claims.UserID != "user-1" || claims.Username != "admin" || claims.Version != PasswordVersion(user) {
		t.Fatalf("claims = %+v", claims)
	}
}

func TestTokenRejectsTamperingAndExpiry(t *testing.T) {
	manager := NewManager([]byte("token-test-secret"), time.Hour)
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	manager.SetClock(func() time.Time { return now })

	user := &store.User{ID: "user-1", Username: "admin", Role: "admin", UpdatedAt: 1}
	token, _, err := manager.Issue(user)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	if _, err := manager.Parse(token + "x"); err == nil {
		t.Fatal("tampered token accepted")
	}
	parts := strings.Split(token, ".")
	parts[1] = parts[1] + "a"
	if _, err := manager.Parse(strings.Join(parts, ".")); err == nil {
		t.Fatal("tampered payload accepted")
	}

	manager.SetClock(func() time.Time { return now.Add(2 * time.Hour) })
	if _, err := manager.Parse(token); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestTokenRequiresSecret(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewManager with empty secret did not panic")
		}
	}()
	NewManager(nil, time.Hour)
}

func TestEnsureAdminWithPassword(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	if err := EnsureAdmin(ctx, st, "bootstrap-password", slog.New(slog.NewTextHandler(newDiscard(), nil))); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}

	user, err := st.GetUserByUsername(ctx, BootstrapUsername)
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if !VerifyPassword(user.PasswordHash, "bootstrap-password") {
		t.Fatal("bootstrap password does not verify")
	}

	// Second call is a no-op, including when a different password is passed.
	if err := EnsureAdmin(ctx, st, "another-password", nil); err != nil {
		t.Fatalf("second EnsureAdmin: %v", err)
	}
	again, err := st.GetUserByUsername(ctx, BootstrapUsername)
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if again.PasswordHash != user.PasswordHash {
		t.Fatal("second EnsureAdmin changed the password")
	}
}

func TestEnsureAdminGeneratesPassword(t *testing.T) {
	st := newTestStore(t)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))

	if err := EnsureAdmin(context.Background(), st, "", log); err != nil {
		t.Fatalf("EnsureAdmin: %v", err)
	}

	re := regexp.MustCompile(`password=([A-Za-z0-9_-]+)`)
	match := re.FindStringSubmatch(logs.String())
	if match == nil {
		t.Fatalf("generated password was not logged: %s", logs.String())
	}
	password := match[1]
	if len(password) < 16 {
		t.Fatalf("generated password is too short: %q", password)
	}

	user, err := st.GetUserByUsername(context.Background(), BootstrapUsername)
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if !VerifyPassword(user.PasswordHash, password) {
		t.Fatal("logged password does not verify")
	}
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "auth.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func newDiscard() *bytes.Buffer { return &bytes.Buffer{} }
