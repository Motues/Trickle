package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// CreateAuthSession inserts the server-side record for a newly issued
// dashboard token. The caller owns ID generation and the lifetime.
func (s *Store) CreateAuthSession(ctx context.Context, session AuthSession) error {
	if session.ID == "" || session.UserID == "" {
		return fmt.Errorf("%w: auth session needs an id and user", ErrInvalid)
	}
	if session.CreatedAt <= 0 || session.ExpiresAt <= session.CreatedAt {
		return fmt.Errorf("%w: auth session needs a positive lifetime", ErrInvalid)
	}

	_, err := s.w.ExecContext(ctx,
		`INSERT INTO auth_session (id, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		session.ID, session.UserID, session.CreatedAt, session.ExpiresAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: auth session %q already exists", ErrConflict, session.ID)
		}
		return fmt.Errorf("store: create auth session: %w", err)
	}
	return nil
}

// GetAuthSession returns a session by ID whether or not it is still active.
// Callers decide how to treat revoked or expired rows. Missing rows return
// ErrNotFound.
func (s *Store) GetAuthSession(ctx context.Context, id string) (*AuthSession, error) {
	var (
		session AuthSession
		revoked sql.NullInt64
	)
	err := s.w.QueryRowContext(ctx,
		`SELECT id, user_id, created_at, expires_at, revoked_at FROM auth_session WHERE id = ?`, id,
	).Scan(&session.ID, &session.UserID, &session.CreatedAt, &session.ExpiresAt, &revoked)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: auth session", ErrNotFound)
		}
		return nil, fmt.Errorf("store: get auth session: %w", err)
	}
	if revoked.Valid {
		at := revoked.Int64
		session.RevokedAt = &at
	}
	return &session, nil
}

// RevokeAuthSession marks one session revoked at the given Unix second.
// Revoking an unknown or already revoked session is a no-op, which keeps
// logout idempotent for callers holding a stale but validly signed cookie.
func (s *Store) RevokeAuthSession(ctx context.Context, id string, at int64) error {
	if id == "" {
		return nil
	}
	if _, err := s.w.ExecContext(ctx,
		`UPDATE auth_session SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`,
		at, id,
	); err != nil {
		return fmt.Errorf("store: revoke auth session: %w", err)
	}
	return nil
}

// RevokeUserAuthSessions marks every active session of userID revoked and
// reports how many rows changed.
func (s *Store) RevokeUserAuthSessions(ctx context.Context, userID string, at int64) (int64, error) {
	if userID == "" {
		return 0, fmt.Errorf("%w: empty user id", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`UPDATE auth_session SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
		at, userID,
	)
	if err != nil {
		return 0, fmt.Errorf("store: revoke user auth sessions: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: revoke user auth sessions: %w", err)
	}
	return affected, nil
}

// DeleteExpiredAuthSessions removes rows whose expiry has passed. Revoked
// rows stay until their original expiry so the revocation itself is retained
// across restarts; once the token could no longer be valid they are removed
// with the rest.
func (s *Store) DeleteExpiredAuthSessions(ctx context.Context, now int64) (int64, error) {
	res, err := s.w.ExecContext(ctx, `DELETE FROM auth_session WHERE expires_at <= ?`, now)
	if err != nil {
		return 0, fmt.Errorf("store: delete expired auth sessions: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: delete expired auth sessions: %w", err)
	}
	return affected, nil
}
