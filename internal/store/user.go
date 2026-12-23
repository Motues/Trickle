package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// CreateUser inserts a dashboard account. The caller is responsible for
// hashing the password (see internal/auth).
func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string) (*User, error) {
	return s.CreateUserWithPasswordChange(ctx, username, passwordHash, role, false)
}

// CreateUserWithPasswordChange inserts an account and optionally marks it as
// requiring a password change on first login (used when a generated password
// was printed to a log).
func (s *Store) CreateUserWithPasswordChange(ctx context.Context, username, passwordHash, role string, mustChangePassword bool) (*User, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 255 {
		return nil, fmt.Errorf("%w: invalid username", ErrInvalid)
	}
	if passwordHash == "" {
		return nil, fmt.Errorf("%w: empty password hash", ErrInvalid)
	}
	if role == "" {
		role = "admin"
	}

	now := nowUnix()
	u := &User{
		ID:                 NewID(),
		Username:           username,
		PasswordHash:       passwordHash,
		Role:               role,
		MustChangePassword: mustChangePassword,
		CreatedAt:          now,
		UpdatedAt:          now,
	}

	_, err := s.w.ExecContext(ctx,
		`INSERT INTO app_user (id, username, password_hash, role, must_change_password, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.PasswordHash, u.Role, u.MustChangePassword, u.CreatedAt, u.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, fmt.Errorf("%w: username %q already exists", ErrConflict, username)
		}
		return nil, fmt.Errorf("store: create user: %w", err)
	}
	return u, nil
}

// GetUserByUsername returns a user by login name. It reads through the
// read-only pool.
func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	return s.scanUser(ctx,
		`SELECT id, username, password_hash, role, must_change_password, created_at, updated_at
		 FROM app_user WHERE username = ?`, username)
}

// GetUserByID returns a user by primary key. It reads through the read-only
// pool.
func (s *Store) GetUserByID(ctx context.Context, id string) (*User, error) {
	return s.scanUser(ctx,
		`SELECT id, username, password_hash, role, must_change_password, created_at, updated_at
		 FROM app_user WHERE id = ?`, id)
}

func (s *Store) scanUser(ctx context.Context, query string, arg any) (*User, error) {
	var u User
	var mustChange int
	err := s.r.QueryRowContext(ctx, query, arg).
		Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &mustChange, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: user", ErrNotFound)
		}
		return nil, fmt.Errorf("store: get user: %w", err)
	}
	u.MustChangePassword = mustChange != 0
	return &u, nil
}

// UpdateUserPassword replaces the password hash, clears the forced-change flag
// and bumps updated_at.
func (s *Store) UpdateUserPassword(ctx context.Context, id, passwordHash string) error {
	if passwordHash == "" {
		return fmt.Errorf("%w: empty password hash", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`UPDATE app_user SET password_hash = ?, must_change_password = 0, updated_at = ? WHERE id = ?`,
		passwordHash, nowUnix(), id,
	)
	if err != nil {
		return fmt.Errorf("store: update password: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update password: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: user %s", ErrNotFound, id)
	}
	return nil
}

// SetPasswordByUsername replaces a user's password hash by login name and
// sets whether the next login must change it again. It returns the updated
// user. Used by the operator password-reset CLI; it does not revoke existing
// dashboard sessions, callers should call RevokeUserAuthSessions too.
func (s *Store) SetPasswordByUsername(ctx context.Context, username, passwordHash string, mustChange bool) (*User, error) {
	username = strings.TrimSpace(username)
	if username == "" || passwordHash == "" {
		return nil, fmt.Errorf("%w: username and password hash are required", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`UPDATE app_user SET password_hash = ?, must_change_password = ?, updated_at = ? WHERE username = ?`,
		passwordHash, mustChange, nowUnix(), username,
	)
	if err != nil {
		return nil, fmt.Errorf("store: reset user password: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("store: reset user password: %w", err)
	}
	if affected == 0 {
		return nil, fmt.Errorf("%w: user %q", ErrNotFound, username)
	}
	return s.GetUserByUsername(ctx, username)
}

// UpdateUsername renames an account and bumps updated_at. Usernames are unique;
// a clash returns ErrConflict. The session token embeds the username, so callers
// must reissue the current session after a successful rename.
func (s *Store) UpdateUsername(ctx context.Context, id, username string) error {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 255 {
		return fmt.Errorf("%w: invalid username", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`UPDATE app_user SET username = ?, updated_at = ? WHERE id = ?`,
		username, nowUnix(), id,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: username %q already exists", ErrConflict, username)
		}
		return fmt.Errorf("store: update username: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update username: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: user %s", ErrNotFound, id)
	}
	return nil
}

// CountUsers reports how many accounts exist. The first-run bootstrap uses it
// to decide whether to create the initial admin. It reads through the read-only
// pool.
func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var n int64
	if err := s.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_user`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count users: %w", err)
	}
	return n, nil
}

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
// modernc surfaces the message rather than a typed error, so matching on the
// message keeps this dependency-free.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint failed")
}
