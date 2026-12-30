package store

import (
	"context"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestTwoFactorMigrationRollbackKeepsUsers(t *testing.T) {
	st := newTestStore(t, true)
	ctx := context.Background()
	user, err := st.CreateUser(ctx, "operator", "hash", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := st.UpsertPendingTOTP(ctx, user.ID, "cipher", 1_700_000_000); err != nil {
		t.Fatalf("UpsertPendingTOTP: %v", err)
	}
	if err := st.CreateAuthChallenge(ctx, AuthChallenge{
		ID: "challenge", UserID: user.ID, CreatedAt: 1_700_000_000, ExpiresAt: 1_700_000_300,
	}); err != nil {
		t.Fatalf("CreateAuthChallenge: %v", err)
	}

	// Rolling back 00014 drops only the two-factor tables; accounts and other
	// data stay intact so the server can still run without 2FA after a rollback.
	if err := goose.DownToContext(ctx, st.Writer(), ".", 14-1); err != nil {
		t.Fatalf("rollback 00014: %v", err)
	}
	for _, table := range []string{"user_totp", "user_recovery_code", "auth_challenge"} {
		if tableExists(t, st, table) {
			t.Errorf("table %q still exists after rollback 00014", table)
		}
	}
	if _, err := st.GetUserByID(ctx, user.ID); err != nil {
		t.Fatalf("app_user lost during 00014 rollback: %v", err)
	}

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("re-apply migrations: %v", err)
	}
	for _, table := range []string{"user_totp", "user_recovery_code", "auth_challenge"} {
		if !tableExists(t, st, table) {
			t.Errorf("table %q missing after re-applying migrations", table)
		}
	}
}
