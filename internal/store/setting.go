package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// GetSetting returns a stored setting. It reads through the read-only pool.
func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	return s.getSetting(ctx, s.r, key)
}

// getSetting reads a setting from an explicit connection. GetOrCreateSetting
// passes the write connection so a value it just inserted is immediately
// visible even if a replica/reader connection lags.
func (s *Store) getSetting(ctx context.Context, q rowQuerier, key string) (string, error) {
	var value string
	err := q.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, key).Scan(&value)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: setting %q", ErrNotFound, key)
		}
		return "", fmt.Errorf("store: get setting: %w", err)
	}
	return value, nil
}

// SetSetting inserts or replaces a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.w.ExecContext(ctx,
		`INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, nowUnix(),
	)
	if err != nil {
		return fmt.Errorf("store: set setting: %w", err)
	}
	return nil
}

// GetOrCreateSetting returns the value of key, generating and persisting it
// with gen when it does not exist yet. It is used for the server secret, so it
// must be safe against two processes racing on first start: the INSERT is
// guarded by ON CONFLICT and the winner's value is read back.
func (s *Store) GetOrCreateSetting(ctx context.Context, key string, gen func() (string, error)) (string, error) {
	// All reads here use the write connection: after the guarded INSERT the
	// caller must observe the winning row, not a stale read snapshot.
	value, err := s.getSetting(ctx, s.w, key)
	if err == nil {
		return value, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return "", err
	}

	generated, err := gen()
	if err != nil {
		return "", fmt.Errorf("store: generate setting %q: %w", key, err)
	}

	_, err = s.w.ExecContext(ctx,
		`INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT (key) DO NOTHING`,
		key, generated, nowUnix(),
	)
	if err != nil {
		return "", fmt.Errorf("store: create setting: %w", err)
	}

	// Re-read so that a racing writer's value wins.
	return s.getSetting(ctx, s.w, key)
}
