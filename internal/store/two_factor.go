package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// UserTOTP is the persisted TOTP configuration for one account. EnabledAt is
// nil while setup is pending confirmation.
type UserTOTP struct {
	UserID       string
	SecretCipher string
	EnabledAt    *int64
	LastUsedStep *int64
	CreatedAt    int64
	UpdatedAt    int64
}

// Enabled reports whether the TOTP factor has been confirmed and is active.
func (t *UserTOTP) Enabled() bool { return t != nil && t.EnabledAt != nil }

// RecoveryCode is one hashed single-use recovery credential.
type RecoveryCode struct {
	ID        string
	UserID    string
	CodeHash  string
	UsedAt    *int64
	CreatedAt int64
}

// AuthChallenge is a short-lived second-factor login challenge. ID is the
// SHA-256 hash of the opaque token given to the client.
type AuthChallenge struct {
	ID        string
	UserID    string
	CreatedAt int64
	ExpiresAt int64
	UsedAt    *int64
}

// GetUserTOTP returns the TOTP row for userID. Missing rows return ErrNotFound.
func (s *Store) GetUserTOTP(ctx context.Context, userID string) (*UserTOTP, error) {
	var (
		row     UserTOTP
		enabled sql.NullInt64
		step    sql.NullInt64
	)
	err := s.w.QueryRowContext(ctx,
		`SELECT user_id, secret_cipher, enabled_at, last_used_step, created_at, updated_at
		 FROM user_totp WHERE user_id = ?`, userID,
	).Scan(&row.UserID, &row.SecretCipher, &enabled, &step, &row.CreatedAt, &row.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: user totp", ErrNotFound)
		}
		return nil, fmt.Errorf("store: get user totp: %w", err)
	}
	if enabled.Valid {
		at := enabled.Int64
		row.EnabledAt = &at
	}
	if step.Valid {
		v := step.Int64
		row.LastUsedStep = &v
	}
	return &row, nil
}

// UpsertPendingTOTP stores a new unconfirmed TOTP secret. It refuses to replace
// an already enabled factor and returns ErrConflict in that case.
func (s *Store) UpsertPendingTOTP(ctx context.Context, userID, secretCipher string, now int64) error {
	if userID == "" || secretCipher == "" {
		return fmt.Errorf("%w: user and secret are required", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`INSERT INTO user_totp (user_id, secret_cipher, enabled_at, last_used_step, created_at, updated_at)
		 VALUES (?, ?, NULL, NULL, ?, ?)
		 ON CONFLICT(user_id) DO UPDATE SET
		     secret_cipher = excluded.secret_cipher,
		     enabled_at = NULL,
		     last_used_step = NULL,
		     created_at = excluded.created_at,
		     updated_at = excluded.updated_at
		 WHERE user_totp.enabled_at IS NULL`,
		userID, secretCipher, now, now,
	)
	if err != nil {
		return fmt.Errorf("store: upsert pending totp: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: upsert pending totp: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: two-factor authentication is already enabled", ErrConflict)
	}
	return nil
}

// EnableTOTP promotes a pending secret to an active factor, records the step
// that confirmed it, and replaces the recovery codes atomically.
func (s *Store) EnableTOTP(ctx context.Context, userID string, at, lastUsedStep int64, recoveryHashes []string) error {
	if userID == "" {
		return fmt.Errorf("%w: empty user id", ErrInvalid)
	}
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: enable totp: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`UPDATE user_totp SET enabled_at = ?, last_used_step = ?, updated_at = ?
		 WHERE user_id = ? AND enabled_at IS NULL`,
		at, lastUsedStep, at, userID,
	)
	if err != nil {
		return fmt.Errorf("store: enable totp: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: enable totp: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: pending two-factor setup not found", ErrNotFound)
	}
	if err := replaceRecoveryCodesTx(ctx, tx, userID, recoveryHashes, at); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: enable totp: %w", err)
	}
	return nil
}

// AdvanceTOTPStep records step as used when it is strictly newer than the
// previously recorded step. It reports false for a replayed or stale code.
func (s *Store) AdvanceTOTPStep(ctx context.Context, userID string, step, now int64) (bool, error) {
	res, err := s.w.ExecContext(ctx,
		`UPDATE user_totp SET last_used_step = ?, updated_at = ?
		 WHERE user_id = ? AND enabled_at IS NOT NULL
		   AND (last_used_step IS NULL OR last_used_step < ?)`,
		step, now, userID, step,
	)
	if err != nil {
		return false, fmt.Errorf("store: advance totp step: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: advance totp step: %w", err)
	}
	return affected > 0, nil
}

// DisableTOTP removes the TOTP secret, every recovery code and pending login
// challenges for userID. It is idempotent.
func (s *Store) DisableTOTP(ctx context.Context, userID string) error {
	if userID == "" {
		return fmt.Errorf("%w: empty user id", ErrInvalid)
	}
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: disable totp: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, stmt := range []string{
		`DELETE FROM user_recovery_code WHERE user_id = ?`,
		`DELETE FROM auth_challenge WHERE user_id = ?`,
		`DELETE FROM user_totp WHERE user_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, userID); err != nil {
			return fmt.Errorf("store: disable totp: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: disable totp: %w", err)
	}
	return nil
}

// ReplaceRecoveryCodes replaces every recovery code for userID.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, recoveryHashes []string, now int64) error {
	if userID == "" {
		return fmt.Errorf("%w: empty user id", ErrInvalid)
	}
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: replace recovery codes: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := replaceRecoveryCodesTx(ctx, tx, userID, recoveryHashes, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: replace recovery codes: %w", err)
	}
	return nil
}

func replaceRecoveryCodesTx(ctx context.Context, tx *sql.Tx, userID string, hashes []string, now int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_recovery_code WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("store: replace recovery codes: %w", err)
	}
	for _, hash := range hashes {
		if hash == "" {
			return fmt.Errorf("%w: empty recovery code hash", ErrInvalid)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO user_recovery_code (id, user_id, code_hash, used_at, created_at)
			 VALUES (?, ?, ?, NULL, ?)`,
			NewID(), userID, hash, now,
		); err != nil {
			return fmt.Errorf("store: replace recovery codes: %w", err)
		}
	}
	return nil
}

// ListUnusedRecoveryCodes returns the unused recovery code hashes so the auth
// layer can compare candidate codes in constant time.
func (s *Store) ListUnusedRecoveryCodes(ctx context.Context, userID string) ([]RecoveryCode, error) {
	rows, err := s.w.QueryContext(ctx,
		`SELECT id, user_id, code_hash, used_at, created_at
		 FROM user_recovery_code WHERE user_id = ? AND used_at IS NULL ORDER BY id`, userID,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list recovery codes: %w", err)
	}
	defer rows.Close()
	var codes []RecoveryCode
	for rows.Next() {
		var code RecoveryCode
		if err := rows.Scan(&code.ID, &code.UserID, &code.CodeHash, &code.UsedAt, &code.CreatedAt); err != nil {
			return nil, fmt.Errorf("store: scan recovery code: %w", err)
		}
		codes = append(codes, code)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list recovery codes: %w", err)
	}
	return codes, nil
}

// ConsumeRecoveryCode marks one recovery code used and reports whether it was
// still unused. Concurrent logins using the same code cannot both win.
func (s *Store) ConsumeRecoveryCode(ctx context.Context, id string, at int64) (bool, error) {
	res, err := s.w.ExecContext(ctx,
		`UPDATE user_recovery_code SET used_at = ? WHERE id = ? AND used_at IS NULL`, at, id,
	)
	if err != nil {
		return false, fmt.Errorf("store: consume recovery code: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: consume recovery code: %w", err)
	}
	return affected > 0, nil
}

// CountUnusedRecoveryCodes reports how many recovery codes remain.
func (s *Store) CountUnusedRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	if err := s.w.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM user_recovery_code WHERE user_id = ? AND used_at IS NULL`, userID,
	).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count recovery codes: %w", err)
	}
	return n, nil
}

// CreateAuthChallenge persists a pending second-factor challenge.
func (s *Store) CreateAuthChallenge(ctx context.Context, challenge AuthChallenge) error {
	if challenge.ID == "" || challenge.UserID == "" {
		return fmt.Errorf("%w: challenge needs an id and user", ErrInvalid)
	}
	if challenge.CreatedAt <= 0 || challenge.ExpiresAt <= challenge.CreatedAt {
		return fmt.Errorf("%w: challenge needs a positive lifetime", ErrInvalid)
	}
	_, err := s.w.ExecContext(ctx,
		`INSERT INTO auth_challenge (id, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		challenge.ID, challenge.UserID, challenge.CreatedAt, challenge.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("store: create auth challenge: %w", err)
	}
	return nil
}

// GetAuthChallenge returns a challenge by its hashed id.
func (s *Store) GetAuthChallenge(ctx context.Context, id string) (*AuthChallenge, error) {
	var (
		challenge AuthChallenge
		usedAt    sql.NullInt64
	)
	err := s.w.QueryRowContext(ctx,
		`SELECT id, user_id, created_at, expires_at, used_at FROM auth_challenge WHERE id = ?`, id,
	).Scan(&challenge.ID, &challenge.UserID, &challenge.CreatedAt, &challenge.ExpiresAt, &usedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: auth challenge", ErrNotFound)
		}
		return nil, fmt.Errorf("store: get auth challenge: %w", err)
	}
	if usedAt.Valid {
		at := usedAt.Int64
		challenge.UsedAt = &at
	}
	return &challenge, nil
}

// ConsumeAuthChallenge marks a challenge used exactly once. It reports false
// when the row was already used, expired or missing.
func (s *Store) ConsumeAuthChallenge(ctx context.Context, id string, at int64) (bool, error) {
	res, err := s.w.ExecContext(ctx,
		`UPDATE auth_challenge SET used_at = ? WHERE id = ? AND used_at IS NULL AND expires_at > ?`,
		at, id, at,
	)
	if err != nil {
		return false, fmt.Errorf("store: consume auth challenge: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: consume auth challenge: %w", err)
	}
	return affected > 0, nil
}

// DeleteAuthChallengesForUser removes every challenge for one user.
func (s *Store) DeleteAuthChallengesForUser(ctx context.Context, userID string) error {
	if _, err := s.w.ExecContext(ctx, `DELETE FROM auth_challenge WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("store: delete auth challenges: %w", err)
	}
	return nil
}

// DeleteExpiredAuthChallenges removes challenges whose expiry has passed.
func (s *Store) DeleteExpiredAuthChallenges(ctx context.Context, now int64) (int64, error) {
	res, err := s.w.ExecContext(ctx, `DELETE FROM auth_challenge WHERE expires_at <= ?`, now)
	if err != nil {
		return 0, fmt.Errorf("store: delete expired auth challenges: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: delete expired auth challenges: %w", err)
	}
	return affected, nil
}
