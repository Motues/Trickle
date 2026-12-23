package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	st := newTestStore(t)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "admin", "hash-1", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	manager := NewManager([]byte("token-test-secret"), DefaultTTL, st)
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	manager.SetClock(func() time.Time { return now })

	token, expires, err := manager.Issue(ctx, user)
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
	if claims.UserID != user.ID || claims.Username != "admin" || claims.Version != PasswordVersion(user) {
		t.Fatalf("claims = %+v", claims)
	}
	if claims.SessionID == "" {
		t.Fatal("token has no jti")
	}
	if claims.IssuedAt != now.Unix() || claims.ExpiresAt != expires.Unix() {
		t.Fatalf("lifetime claims = %+v, expires %v", claims, expires)
	}

	session, err := st.GetAuthSession(ctx, claims.SessionID)
	if err != nil {
		t.Fatalf("GetAuthSession: %v", err)
	}
	if session.UserID != user.ID || session.CreatedAt != now.Unix() || session.ExpiresAt != expires.Unix() {
		t.Fatalf("session = %+v", session)
	}
	if session.RevokedAt != nil {
		t.Fatalf("fresh session is revoked: %+v", session)
	}
	if err := manager.ValidateSession(ctx, claims); err != nil {
		t.Fatalf("ValidateSession: %v", err)
	}

	// Every login gets its own jti and row, so revoking one does not touch
	// the others.
	second, _, err := manager.Issue(ctx, user)
	if err != nil {
		t.Fatalf("second Issue: %v", err)
	}
	secondClaims, err := manager.Parse(second)
	if err != nil {
		t.Fatalf("Parse second: %v", err)
	}
	if secondClaims.SessionID == claims.SessionID {
		t.Fatal("two logins reused the same session id")
	}
	if _, err := st.GetAuthSession(ctx, secondClaims.SessionID); err != nil {
		t.Fatalf("second session was not persisted: %v", err)
	}
}

func TestTokenRejectsTamperingAndExpiry(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "admin", "hash-1", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	manager := NewManager([]byte("token-test-secret"), time.Hour, st)
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	manager.SetClock(func() time.Time { return now })

	token, _, err := manager.Issue(ctx, user)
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

	// A correctly signed token without the jti claim is refused: it could
	// never name a server-side session.
	noSession := signTestClaims(t, manager, Claims{
		UserID:    user.ID,
		Username:  user.Username,
		Role:      user.Role,
		Version:   PasswordVersion(user),
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(time.Hour).Unix(),
	})
	if _, err := manager.Parse(noSession); err == nil {
		t.Fatal("token without jti accepted")
	}

	manager.SetClock(func() time.Time { return now.Add(2 * time.Hour) })
	if _, err := manager.Parse(token); err == nil {
		t.Fatal("expired token accepted")
	}
}

func TestManagerSessionValidationAndRevocation(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "admin", "hash-1", "admin")
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	other, err := st.CreateUser(ctx, "other", "hash-2", "admin")
	if err != nil {
		t.Fatalf("CreateUser other: %v", err)
	}

	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	manager := NewManager([]byte("token-test-secret"), time.Hour, st)
	manager.SetClock(func() time.Time { return now })

	issue := func(u *store.User) *Claims {
		t.Helper()
		token, _, err := manager.Issue(ctx, u)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		claims, err := manager.Parse(token)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return claims
	}
	first := issue(user)
	second := issue(user)
	otherClaims := issue(other)
	for _, claims := range []*Claims{first, second, otherClaims} {
		if err := manager.ValidateSession(ctx, claims); err != nil {
			t.Fatalf("ValidateSession fresh: %v", err)
		}
	}

	// Revoking one session leaves the account's other sessions alone and the
	// row stays visible (with revoked_at) so the decision survives restarts.
	if err := manager.RevokeSession(ctx, first.SessionID); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	if err := manager.ValidateSession(ctx, first); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("revoked session ValidateSession = %v, want ErrInvalidToken", err)
	}
	if err := manager.ValidateSession(ctx, second); err != nil {
		t.Fatalf("sibling session after revoke: %v", err)
	}
	session, err := st.GetAuthSession(ctx, first.SessionID)
	if err != nil {
		t.Fatalf("GetAuthSession revoked: %v", err)
	}
	if session.RevokedAt == nil || *session.RevokedAt != now.Unix() {
		t.Fatalf("revoked_at = %v, want %d", session.RevokedAt, now.Unix())
	}
	if n, err := manager.PruneSessions(ctx); err != nil || n != 0 {
		t.Fatalf("PruneSessions before expiry = %d, %v; want 0, nil", n, err)
	}

	// Revoke-all touches only the target account.
	n, err := manager.RevokeAllSessions(ctx, user.ID)
	if err != nil {
		t.Fatalf("RevokeAllSessions: %v", err)
	}
	if n != 1 {
		t.Fatalf("RevokeAllSessions affected %d rows, want 1 (the still-active session)", n)
	}
	if err := manager.ValidateSession(ctx, second); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("session after revoke-all = %v, want ErrInvalidToken", err)
	}
	if err := manager.ValidateSession(ctx, otherClaims); err != nil {
		t.Fatalf("other account's session after revoke-all: %v", err)
	}
	if n, err := manager.RevokeAllSessions(ctx, user.ID); err != nil || n != 0 {
		t.Fatalf("second RevokeAllSessions = %d, %v; want 0, nil", n, err)
	}

	// A claims object naming one account with a session row belonging to
	// another must not validate.
	mismatch := *otherClaims
	mismatch.SessionID = second.SessionID
	if err := manager.ValidateSession(ctx, &mismatch); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("mismatched user/session = %v, want ErrInvalidToken", err)
	}

	// The persisted expiry is enforced even when the token signature and
	// timestamps still look fine to Parse.
	third := issue(user)
	manager.SetClock(func() time.Time { return now.Add(2 * time.Hour) })
	if err := manager.ValidateSession(ctx, third); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expired server-side session = %v, want ErrInvalidToken", err)
	}
	// Expired rows (revoked or not) are cleaned up; 4 rows were created.
	if n, err := manager.PruneSessions(ctx); err != nil || n != 4 {
		t.Fatalf("PruneSessions after expiry = %d, %v; want 4, nil", n, err)
	}
	if _, err := st.GetAuthSession(ctx, first.SessionID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired session still present: %v", err)
	}
}

func TestManagerClampsTTL(t *testing.T) {
	st := newTestStore(t)
	if got := NewManager([]byte("token-test-secret"), 0, st).TTL(); got != DefaultTTL {
		t.Fatalf("zero TTL = %s, want %s", got, DefaultTTL)
	}
	if got := NewManager([]byte("token-test-secret"), 365*24*time.Hour, st).TTL(); got != MaxTTL {
		t.Fatalf("over-long TTL = %s, want %s", got, MaxTTL)
	}
}

func TestTokenRequiresSecret(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewManager with empty secret did not panic")
		}
	}()
	NewManager(nil, time.Hour, nil)
}

func TestNewManagerRequiresSessionStore(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewManager with a nil session store did not panic")
		}
	}()
	NewManager([]byte("token-test-secret"), time.Hour, nil)
}

// signTestClaims signs an arbitrary claims payload so tests can exercise tokens
// the Issue path would never produce, such as one missing its jti.
func signTestClaims(t *testing.T, manager *Manager, claims Claims) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	return tokenPrefix + "." + encoded + "." + manager.sign(encoded)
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
	if user.MustChangePassword {
		t.Fatal("explicit TRICKLE_ADMIN_PASSWORD set MustChangePassword")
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
	if !user.MustChangePassword {
		t.Fatal("generated bootstrap password did not set MustChangePassword")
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
