package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// GetSetting returns a stored setting.
func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var value string
	err := s.w.QueryRowContext(ctx, `SELECT value FROM app_setting WHERE key = ?`, key).Scan(&value)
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
	value, err := s.GetSetting(ctx, key)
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
	return s.GetSetting(ctx, key)
}
