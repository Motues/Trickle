package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/Motues/trickle/internal/store"
)

// BootstrapUsername is the account created on an empty database.
const BootstrapUsername = "admin"

// EnsureAdmin creates the first dashboard account when the database has none.
// When password is empty a random one is generated and logged once; that is
// the only way to get into a fresh deployment without setting
// TRICKLE_ADMIN_PASSWORD.
func EnsureAdmin(ctx context.Context, st *store.Store, password string, log *slog.Logger) error {
	if log == nil {
		log = slog.Default()
	}

	count, err := st.CountUsers(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	generated := false
	if password == "" {
		password, err = GeneratePassword(18)
		if err != nil {
			return err
		}
		generated = true
	}

	hash, err := HashPassword(password)
	if err != nil {
		return fmt.Errorf("bootstrap admin: %w", err)
	}

	_, err = st.CreateUserWithPasswordChange(ctx, BootstrapUsername, hash, "admin", generated)
	if err != nil {
		// Another process won the race; that is fine.
		if errors.Is(err, store.ErrConflict) {
			return nil
		}
		return fmt.Errorf("bootstrap admin: %w", err)
	}

	if generated {
		log.Warn("created first-run admin with a generated password; a password change is required after login",
			"username", BootstrapUsername, "password", password)
	} else {
		log.Info("created first-run admin from TRICKLE_ADMIN_PASSWORD", "username", BootstrapUsername)
	}
	return nil
}
