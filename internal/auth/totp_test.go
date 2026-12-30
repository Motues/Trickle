package auth

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestTOTPMatchesRFC6238Vectors(t *testing.T) {
	// RFC 6238 Appendix B secret for HMAC-SHA1 (ASCII "12345678901234567890").
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	vectors := []struct {
		unix int64
		code string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	}
	for _, v := range vectors {
		now := time.Unix(v.unix, 0).UTC()
		step, ok := VerifyTOTP(secret, v.code, now)
		if !ok {
			t.Errorf("VerifyTOTP at %d rejected %s", v.unix, v.code)
			continue
		}
		if step != TOTPStep(now) {
			t.Errorf("VerifyTOTP at %d matched step %d, want %d", v.unix, step, TOTPStep(now))
		}
	}
}

func TestVerifyTOTPWindowAndShape(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		t.Fatalf("decodeTOTPSecret: %v", err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	step := TOTPStep(now)
	current := TOTPCodeAt(key, step)

	if got, ok := VerifyTOTP(secret, current, now); !ok || got != step {
		t.Fatalf("current code = (%d, %v), want (%d, true)", got, ok, step)
	}
	// One step in either direction is accepted to tolerate clock drift.
	for _, delta := range []int64{-1, 1} {
		code := TOTPCodeAt(key, step+delta)
		if _, ok := VerifyTOTP(secret, code, now); !ok {
			t.Errorf("code for step delta %d rejected", delta)
		}
	}
	// Two steps away is outside the accepted window.
	for _, delta := range []int64{-2, 2} {
		code := TOTPCodeAt(key, step+delta)
		if _, ok := VerifyTOTP(secret, code, now); ok {
			t.Errorf("code for step delta %d accepted", delta)
		}
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef", "12 34 56"} {
		if _, ok := VerifyTOTP(secret, bad, now); ok {
			t.Errorf("VerifyTOTP accepted malformed code %q", bad)
		}
	}
	// Whitespace and lower-case input are tolerated for secrets pasted from a
	// formatted manual key.
	formatted := strings.ToLower(secret[:4] + " " + secret[4:])
	if _, ok := VerifyTOTP(formatted, current, now); !ok {
		t.Fatal("formatted secret rejected")
	}
}

func TestTOTPSecretEncryptionRoundTripAndSecretChange(t *testing.T) {
	st := newTestStore(t)
	manager := NewManager([]byte("totp-encryption-secret"), DefaultTTL, st)
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	sealed, err := manager.SealTOTPSecret(secret)
	if err != nil {
		t.Fatalf("SealTOTPSecret: %v", err)
	}
	if strings.Contains(sealed, secret) {
		t.Fatal("sealed value contains the plaintext secret")
	}
	opened, err := manager.OpenTOTPSecret(sealed)
	if err != nil {
		t.Fatalf("OpenTOTPSecret: %v", err)
	}
	if opened != secret {
		t.Fatalf("opened = %q, want %q", opened, secret)
	}
	// A second sealing uses a fresh nonce.
	sealedAgain, err := manager.SealTOTPSecret(secret)
	if err != nil {
		t.Fatalf("SealTOTPSecret second: %v", err)
	}
	if sealedAgain == sealed {
		t.Fatal("two seals produced identical ciphertext")
	}
	// Changing TRICKLE_SECRET changes the derived key: old ciphertext cannot
	// be opened.
	other := NewManager([]byte("totp-encryption-secret-changed"), DefaultTTL, st)
	if _, err := other.OpenTOTPSecret(sealed); err == nil {
		t.Fatal("ciphertext opened with a different server secret")
	}
	if _, err := manager.OpenTOTPSecret("not-base64!"); err == nil {
		t.Fatal("malformed ciphertext opened")
	}
}

func TestRecoveryCodesFormatAndNormalization(t *testing.T) {
	display, normalized, err := GenerateRecoveryCodes()
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes: %v", err)
	}
	if len(display) != RecoveryCodeCount || len(normalized) != RecoveryCodeCount {
		t.Fatalf("got %d display / %d normalized codes, want %d", len(display), len(normalized), RecoveryCodeCount)
	}
	seen := make(map[string]struct{})
	for i, code := range display {
		if !strings.Contains(code, "-") {
			t.Errorf("display code %q is not grouped", code)
		}
		norm := NormalizeRecoveryCode(code)
		if norm != normalized[i] {
			t.Errorf("normalized display code = %q, want %q", norm, normalized[i])
		}
		if _, dup := seen[norm]; dup {
			t.Errorf("duplicate recovery code %q", norm)
		}
		seen[norm] = struct{}{}
		if HashRecoveryCode(norm) == norm {
			t.Error("recovery code hash is the plaintext")
		}
	}
	if NormalizeRecoveryCode(" abcd-efgh ") != "ABCDEFGH" {
		t.Fatal("NormalizeRecoveryCode did not trim, uppercase and strip hyphens")
	}
}

func TestTOTPUri(t *testing.T) {
	uri := TOTPUri("Trickle", "admin", "JBSWY3DPEHPK3PXP")
	for _, want := range []string{
		"otpauth://totp/Trickle:admin?",
		"secret=JBSWY3DPEHPK3PXP",
		"issuer=Trickle",
		"algorithm=SHA1",
		"digits=6",
		"period=30",
	} {
		if !strings.Contains(uri, want) {
			t.Errorf("URI %q missing %q", uri, want)
		}
	}
	// Long account names are bounded so the QR code fits the encoder.
	long := TOTPUri("Trickle", strings.Repeat("u", 200), "JBSWY3DPEHPK3PXP")
	if len(long) > 300 {
		t.Fatalf("long URI length = %d, want a bounded value", len(long))
	}
}

func TestStoreTOTPAndChallenges(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "admin", "hash", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	now := time.Unix(1_700_000_000, 0).Unix()
	if err := st.UpsertPendingTOTP(ctx, user.ID, "cipher-1", now); err != nil {
		t.Fatalf("UpsertPendingTOTP: %v", err)
	}
	row, err := st.GetUserTOTP(ctx, user.ID)
	if err != nil || row.Enabled() || row.SecretCipher != "cipher-1" {
		t.Fatalf("pending row = %+v, %v", row, err)
	}
	hashes := []string{HashRecoveryCode("AAAABBBBCCCCDDDD")}
	if err := st.EnableTOTP(ctx, user.ID, now, 55, hashes); err != nil {
		t.Fatalf("EnableTOTP: %v", err)
	}
	row, err = st.GetUserTOTP(ctx, user.ID)
	if err != nil || !row.Enabled() || row.LastUsedStep == nil || *row.LastUsedStep != 55 {
		t.Fatalf("enabled row = %+v, %v", row, err)
	}
	if err := st.UpsertPendingTOTP(ctx, user.ID, "cipher-2", now); err == nil {
		t.Fatal("UpsertPendingTOTP replaced an enabled factor")
	}
	// Replaying or going backwards fails; a newer step succeeds once.
	if ok, err := st.AdvanceTOTPStep(ctx, user.ID, 55, now); err != nil || ok {
		t.Fatalf("replay step = (%v, %v), want (false, nil)", ok, err)
	}
	if ok, err := st.AdvanceTOTPStep(ctx, user.ID, 54, now); err != nil || ok {
		t.Fatalf("older step = (%v, %v), want (false, nil)", ok, err)
	}
	if ok, err := st.AdvanceTOTPStep(ctx, user.ID, 56, now); err != nil || !ok {
		t.Fatalf("newer step = (%v, %v), want (true, nil)", ok, err)
	}
	codes, err := st.ListUnusedRecoveryCodes(ctx, user.ID)
	if err != nil || len(codes) != 1 {
		t.Fatalf("ListUnusedRecoveryCodes = %d, %v; want 1", len(codes), err)
	}
	if ok, err := st.ConsumeRecoveryCode(ctx, codes[0].ID, now); err != nil || !ok {
		t.Fatalf("ConsumeRecoveryCode first = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := st.ConsumeRecoveryCode(ctx, codes[0].ID, now); err != nil || ok {
		t.Fatalf("ConsumeRecoveryCode replay = (%v, %v), want (false, nil)", ok, err)
	}
	if n, err := st.CountUnusedRecoveryCodes(ctx, user.ID); err != nil || n != 0 {
		t.Fatalf("CountUnusedRecoveryCodes = %d, %v; want 0", n, err)
	}

	if err := st.CreateAuthChallenge(ctx, store.AuthChallenge{
		ID: "challenge-1", UserID: user.ID, CreatedAt: now, ExpiresAt: now + 300,
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}
	if ok, err := st.ConsumeAuthChallenge(ctx, "challenge-1", now+1); err != nil || !ok {
		t.Fatalf("ConsumeAuthChallenge first = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := st.ConsumeAuthChallenge(ctx, "challenge-1", now+2); err != nil || ok {
		t.Fatalf("ConsumeAuthChallenge replay = (%v, %v), want (false, nil)", ok, err)
	}
	if err := st.DisableTOTP(ctx, user.ID); err != nil {
		t.Fatalf("DisableTOTP: %v", err)
	}
	if _, err := st.GetUserTOTP(ctx, user.ID); err == nil {
		t.Fatal("TOTP row still exists after DisableTOTP")
	}
}
