package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Webhook is one outbound notification endpoint. Secret is never serialized to
// API responses directly; handlers expose only HasSecret and return the
// plaintext once on creation or rotation.
type Webhook struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	URL              string   `json:"url"`
	Secret           string   `json:"-"`
	Events           []string `json:"events"`
	Enabled          bool     `json:"enabled"`
	MaxRetries       int      `json:"maxRetries"`
	TimeoutSeconds   int      `json:"timeoutSeconds"`
	LastDeliveryAt   *int64   `json:"lastDeliveryAt"`
	LastDeliveryCode *int     `json:"lastDeliveryStatus"`
	LastDeliveryErr  string   `json:"lastDeliveryError"`
	CreatedAt        int64    `json:"createdAt"`
	UpdatedAt        int64    `json:"updatedAt"`
}

// WebhookInput creates a webhook. Secret must be non-empty; the caller either
// supplies one or generates it.
type WebhookInput struct {
	Name           string
	URL            string
	Secret         string
	Events         []string
	Enabled        *bool
	MaxRetries     *int
	TimeoutSeconds *int
}

// WebhookUpdate carries optional fields for a partial update.
type WebhookUpdate struct {
	Name           *string
	URL            *string
	Events         *[]string
	Enabled        *bool
	MaxRetries     *int
	TimeoutSeconds *int
}

const (
	DefaultWebhookMaxRetries     = 3
	maxWebhookMaxRetries         = 5
	DefaultWebhookTimeoutSeconds = 10
	minWebhookTimeoutSeconds     = 1
	maxWebhookTimeoutSeconds     = 60
	maxWebhookURLBytes           = 2048
	maxWebhookEvents             = 32
)

func normalizeWebhookURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: webhook URL is required", ErrInvalid)
	}
	if len(raw) > maxWebhookURLBytes {
		return "", fmt.Errorf("%w: webhook URL is longer than %d bytes", ErrInvalid, maxWebhookURLBytes)
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: webhook URL contains control characters", ErrInvalid)
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("%w: webhook URL must be an absolute http or https URL", ErrInvalid)
	}
	return raw, nil
}

func normalizeWebhookFields(name, rawURL, secret string, events []string, maxRetries, timeoutSeconds int) (string, string, string, []string, int, int, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", "", nil, 0, 0, fmt.Errorf("%w: webhook name is required", ErrInvalid)
	}
	if len(name) > 100 {
		return "", "", "", nil, 0, 0, fmt.Errorf("%w: webhook name is longer than 100 bytes", ErrInvalid)
	}
	normalizedURL, err := normalizeWebhookURL(rawURL)
	if err != nil {
		return "", "", "", nil, 0, 0, err
	}
	secret = strings.TrimSpace(secret)
	if len(secret) < 16 || len(secret) > 256 {
		return "", "", "", nil, 0, 0, fmt.Errorf("%w: webhook secret must be 16-256 bytes", ErrInvalid)
	}
	if len(events) == 0 {
		return "", "", "", nil, 0, 0, fmt.Errorf("%w: at least one webhook event is required", ErrInvalid)
	}
	if len(events) > maxWebhookEvents {
		return "", "", "", nil, 0, 0, fmt.Errorf("%w: too many webhook events (max %d)", ErrInvalid, maxWebhookEvents)
	}
	seen := make(map[string]struct{}, len(events))
	cleanEvents := make([]string, 0, len(events))
	for _, event := range events {
		event = strings.TrimSpace(event)
		if event == "" || len(event) > 64 {
			return "", "", "", nil, 0, 0, fmt.Errorf("%w: invalid webhook event", ErrInvalid)
		}
		if _, dup := seen[event]; dup {
			continue
		}
		seen[event] = struct{}{}
		cleanEvents = append(cleanEvents, event)
	}
	if maxRetries < 0 || maxRetries > maxWebhookMaxRetries {
		return "", "", "", nil, 0, 0, fmt.Errorf("%w: maxRetries must be between 0 and %d", ErrInvalid, maxWebhookMaxRetries)
	}
	if timeoutSeconds < minWebhookTimeoutSeconds || timeoutSeconds > maxWebhookTimeoutSeconds {
		return "", "", "", nil, 0, 0, fmt.Errorf("%w: timeoutSeconds must be between %d and %d", ErrInvalid, minWebhookTimeoutSeconds, maxWebhookTimeoutSeconds)
	}
	return name, normalizedURL, secret, cleanEvents, maxRetries, timeoutSeconds, nil
}

const webhookColumns = `id, name, url, secret, events, enabled, max_retries, timeout_seconds,
	last_delivery_at, last_delivery_status, last_delivery_error, created_at, updated_at`

type webhookScanner interface {
	Scan(dest ...any) error
}

func scanWebhook(row webhookScanner) (*Webhook, error) {
	var (
		hook       Webhook
		rawEvents  string
		enabled    int
		lastAt     sql.NullInt64
		lastStatus sql.NullInt64
	)
	if err := row.Scan(
		&hook.ID, &hook.Name, &hook.URL, &hook.Secret, &rawEvents, &enabled,
		&hook.MaxRetries, &hook.TimeoutSeconds, &lastAt, &lastStatus,
		&hook.LastDeliveryErr, &hook.CreatedAt, &hook.UpdatedAt,
	); err != nil {
		return nil, err
	}
	hook.Enabled = enabled != 0
	if rawEvents == "" {
		rawEvents = "[]"
	}
	if err := json.Unmarshal([]byte(rawEvents), &hook.Events); err != nil {
		return nil, fmt.Errorf("decode webhook events: %w", err)
	}
	if hook.Events == nil {
		hook.Events = []string{}
	}
	if lastAt.Valid {
		value := lastAt.Int64
		hook.LastDeliveryAt = &value
	}
	if lastStatus.Valid {
		value := int(lastStatus.Int64)
		hook.LastDeliveryCode = &value
	}
	return &hook, nil
}

// ListWebhooks returns every configured webhook, newest first.
func (s *Store) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	rows, err := s.r.QueryContext(ctx,
		`SELECT `+webhookColumns+` FROM webhook ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("store: list webhooks: %w", err)
	}
	defer rows.Close()
	out := make([]Webhook, 0, 4)
	for rows.Next() {
		hook, err := scanWebhook(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan webhook: %w", err)
		}
		out = append(out, *hook)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list webhooks: %w", err)
	}
	return out, nil
}

// ListEnabledWebhooks returns only enabled delivery endpoints. The dispatcher
// filters them by event type in memory.
func (s *Store) ListEnabledWebhooks(ctx context.Context) ([]Webhook, error) {
	rows, err := s.r.QueryContext(ctx,
		`SELECT `+webhookColumns+` FROM webhook WHERE enabled = 1 ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list enabled webhooks: %w", err)
	}
	defer rows.Close()
	out := make([]Webhook, 0, 4)
	for rows.Next() {
		hook, err := scanWebhook(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan enabled webhook: %w", err)
		}
		out = append(out, *hook)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list enabled webhooks: %w", err)
	}
	return out, nil
}

// GetWebhook returns one webhook by ID.
func (s *Store) GetWebhook(ctx context.Context, id string) (*Webhook, error) {
	return s.getWebhook(ctx, s.r, id)
}

func (s *Store) getWebhook(ctx context.Context, q rowQuerier, id string) (*Webhook, error) {
	hook, err := scanWebhook(q.QueryRowContext(ctx,
		`SELECT `+webhookColumns+` FROM webhook WHERE id = ?`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: webhook %s", ErrNotFound, id)
		}
		return nil, fmt.Errorf("store: get webhook: %w", err)
	}
	return hook, nil
}

// CreateWebhook validates and inserts a webhook endpoint.
func (s *Store) CreateWebhook(ctx context.Context, in WebhookInput) (*Webhook, error) {
	maxRetries := DefaultWebhookMaxRetries
	if in.MaxRetries != nil {
		maxRetries = *in.MaxRetries
	}
	timeout := DefaultWebhookTimeoutSeconds
	if in.TimeoutSeconds != nil {
		timeout = *in.TimeoutSeconds
	}
	name, rawURL, secret, events, maxRetries, timeout, err := normalizeWebhookFields(
		in.Name, in.URL, in.Secret, in.Events, maxRetries, timeout)
	if err != nil {
		return nil, err
	}
	rawEvents, err := json.Marshal(events)
	if err != nil {
		return nil, fmt.Errorf("store: encode webhook events: %w", err)
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := nowUnix()
	hook := &Webhook{
		ID:             NewID(),
		Name:           name,
		URL:            rawURL,
		Secret:         secret,
		Events:         events,
		Enabled:        enabled,
		MaxRetries:     maxRetries,
		TimeoutSeconds: timeout,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	_, err = s.w.ExecContext(ctx,
		`INSERT INTO webhook (id, name, url, secret, events, enabled, max_retries, timeout_seconds,
			last_delivery_at, last_delivery_status, last_delivery_error, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, '', ?, ?)`,
		hook.ID, hook.Name, hook.URL, hook.Secret, string(rawEvents), enabledInt,
		hook.MaxRetries, hook.TimeoutSeconds, hook.CreatedAt, hook.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("store: create webhook: %w", err)
	}
	return hook, nil
}

// UpdateWebhook applies the non-nil fields and returns the updated webhook.
func (s *Store) UpdateWebhook(ctx context.Context, id string, in WebhookUpdate) (*Webhook, error) {
	hook, err := s.getWebhook(ctx, s.w, id)
	if err != nil {
		return nil, err
	}
	name := hook.Name
	rawURL := hook.URL
	events := hook.Events
	enabled := hook.Enabled
	maxRetries := hook.MaxRetries
	timeout := hook.TimeoutSeconds
	if in.Name != nil {
		name = *in.Name
	}
	if in.URL != nil {
		rawURL = *in.URL
	}
	if in.Events != nil {
		events = *in.Events
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if in.MaxRetries != nil {
		maxRetries = *in.MaxRetries
	}
	if in.TimeoutSeconds != nil {
		timeout = *in.TimeoutSeconds
	}
	name, rawURL, secret, events, maxRetries, timeout, err := normalizeWebhookFields(
		name, rawURL, hook.Secret, events, maxRetries, timeout)
	if err != nil {
		return nil, err
	}
	if in.Name == nil && in.URL == nil && in.Events == nil && in.Enabled == nil && in.MaxRetries == nil && in.TimeoutSeconds == nil {
		return hook, nil
	}
	rawEvents, err := json.Marshal(events)
	if err != nil {
		return nil, fmt.Errorf("store: encode webhook events: %w", err)
	}
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	hook.Name, hook.URL, hook.Secret, hook.Events = name, rawURL, secret, events
	hook.Enabled, hook.MaxRetries, hook.TimeoutSeconds = enabled, maxRetries, timeout
	hook.UpdatedAt = nowUnix()
	_, err = s.w.ExecContext(ctx,
		`UPDATE webhook SET name = ?, url = ?, secret = ?, events = ?, enabled = ?,
			max_retries = ?, timeout_seconds = ?, updated_at = ? WHERE id = ?`,
		hook.Name, hook.URL, hook.Secret, string(rawEvents), enabledInt,
		hook.MaxRetries, hook.TimeoutSeconds, hook.UpdatedAt, id,
	)
	if err != nil {
		return nil, fmt.Errorf("store: update webhook: %w", err)
	}
	return hook, nil
}

// DeleteWebhook removes a webhook endpoint.
func (s *Store) DeleteWebhook(ctx context.Context, id string) error {
	res, err := s.w.ExecContext(ctx, `DELETE FROM webhook WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete webhook: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete webhook: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: webhook %s", ErrNotFound, id)
	}
	return nil
}

// RotateWebhookSecret replaces the signing secret and returns the updated hook.
func (s *Store) RotateWebhookSecret(ctx context.Context, id, secret string) (*Webhook, error) {
	secret = strings.TrimSpace(secret)
	if len(secret) < 16 || len(secret) > 256 {
		return nil, fmt.Errorf("%w: webhook secret must be 16-256 bytes", ErrInvalid)
	}
	res, err := s.w.ExecContext(ctx,
		`UPDATE webhook SET secret = ?, updated_at = ? WHERE id = ?`, secret, nowUnix(), id)
	if err != nil {
		return nil, fmt.Errorf("store: rotate webhook secret: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("store: rotate webhook secret: %w", err)
	}
	if affected == 0 {
		return nil, fmt.Errorf("%w: webhook %s", ErrNotFound, id)
	}
	return s.getWebhook(ctx, s.w, id)
}

// RecordWebhookDelivery stores the final result of a delivery attempt (the
// last attempt after retries). Error messages are truncated before storage.
func (s *Store) RecordWebhookDelivery(ctx context.Context, id string, at int64, status int, errMessage string) error {
	if len(errMessage) > 500 {
		errMessage = errMessage[:500]
	}
	_, err := s.w.ExecContext(ctx,
		`UPDATE webhook SET last_delivery_at = ?, last_delivery_status = ?, last_delivery_error = ?
		 WHERE id = ?`,
		at, status, errMessage, id,
	)
	if err != nil {
		return fmt.Errorf("store: record webhook delivery: %w", err)
	}
	return nil
}
