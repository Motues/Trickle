package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/store"
)

// Event is the JSON envelope POSTed to a webhook endpoint.
type Event struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	CreatedAt int64  `json:"createdAt"`
	Version   int    `json:"version"`
	Data      any    `json:"data"`
}

// DeliveryResult describes one delivery attempt sequence. It is used by the
// test-send endpoint and by unit tests.
type DeliveryResult struct {
	OK         bool          `json:"ok"`
	StatusCode int           `json:"statusCode"`
	Attempts   int           `json:"attempts"`
	Error      string        `json:"error,omitempty"`
	Duration   time.Duration `json:"-"`
	DurationMs int64         `json:"durationMs"`
}

// Options tunes delivery retries, the scheduler and alert thresholds. The zero
// value uses production defaults.
type Options struct {
	Logger      *slog.Logger
	Now         func() time.Time
	Client      *http.Client
	RetryDelays []time.Duration
	// Synchronous makes Emit deliver inline before returning; tests use it to
	// avoid waiting on background goroutines.
	Synchronous       bool
	SchedulerInterval time.Duration
	SpikeWindow       time.Duration
	SpikeMinPageviews int64
	SpikeFactor       float64
	SpikeCooldown     time.Duration
	AlertCooldown     time.Duration
	DiskUsedPercent   float64
	DiskMinFreeBytes  int64
}

func (o Options) withDefaults() Options {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if len(o.RetryDelays) == 0 {
		o.RetryDelays = []time.Duration{2 * time.Second, 10 * time.Second, 60 * time.Second}
	}
	if o.SchedulerInterval <= 0 {
		o.SchedulerInterval = time.Minute
	}
	if o.SpikeWindow <= 0 {
		o.SpikeWindow = 10 * time.Minute
	}
	if o.SpikeMinPageviews <= 0 {
		o.SpikeMinPageviews = 100
	}
	if o.SpikeFactor <= 0 {
		o.SpikeFactor = 3
	}
	if o.SpikeCooldown <= 0 {
		o.SpikeCooldown = 30 * time.Minute
	}
	if o.AlertCooldown <= 0 {
		o.AlertCooldown = 6 * time.Hour
	}
	if o.DiskUsedPercent <= 0 {
		o.DiskUsedPercent = 90
	}
	if o.DiskMinFreeBytes <= 0 {
		o.DiskMinFreeBytes = 100 << 20
	}
	return o
}

// Manager owns webhook delivery and the periodic summary/anomaly scheduler.
type Manager struct {
	st   *store.Store
	an   *analytics.Service
	log  *slog.Logger
	now  func() time.Time
	opts Options

	client    *http.Client
	wg        sync.WaitGroup
	coolMu    sync.Mutex
	cooldowns map[string]time.Time
}

// New builds a Manager.
func New(st *store.Store, an *analytics.Service, opts Options) *Manager {
	opts = opts.withDefaults()
	client := opts.Client
	if client == nil {
		client = &http.Client{
			// Webhooks are outbound POSTs to an operator-selected URL. Do not
			// follow redirects: a redirect could turn the signed POST into a GET
			// to an unrelated host.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &Manager{
		st:        st,
		an:        an,
		log:       opts.Logger,
		now:       opts.Now,
		opts:      opts,
		client:    client,
		cooldowns: make(map[string]time.Time),
	}
}

// GenerateSecret returns a 32-byte random signing secret as hex.
func GenerateSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("webhook: generate secret: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Sign computes the X-Trickle-Signature header value. It signs the timestamp,
// a dot, and the exact request body:
//
//	sha256=hex(HMAC-SHA256(secret, "<unix-seconds>." + body))
func Sign(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Verify checks a signature produced by Sign in constant time.
func Verify(secret string, timestamp int64, body []byte, signature string) bool {
	expected := Sign(secret, timestamp, body)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) == 1
}

// RedactURL removes credentials, query strings and fragments from a URL so it
// can be written to logs without leaking tokens embedded in it.
func RedactURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "[invalid URL]"
	}
	parsed.User = nil
	if parsed.RawQuery != "" {
		parsed.RawQuery = "redacted"
	}
	parsed.Fragment = ""
	return parsed.String()
}

func sanitizeError(err error, rawURL, secret string) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if rawURL != "" {
		message = strings.ReplaceAll(message, rawURL, RedactURL(rawURL))
	}
	// The http client quotes the request URL; redact any leftover query strings
	// in case url.Parse canonicalised the URL before formatting the error.
	if parsed, parseErr := url.Parse(rawURL); parseErr == nil {
		if canonical := parsed.String(); canonical != "" {
			message = strings.ReplaceAll(message, canonical, RedactURL(rawURL))
		}
	}
	if secret != "" {
		message = strings.ReplaceAll(message, secret, "[redacted]")
	}
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > 300 {
		message = message[:300]
	}
	return message
}

func hookSubscribes(hook *store.Webhook, eventType string) bool {
	for _, event := range hook.Events {
		if event == eventType {
			return true
		}
	}
	return false
}

// Emit queues an event for every enabled webhook subscribed to eventType. It is
// safe to call from hot paths: delivery happens in a background goroutine unless
// Synchronous was configured.
func (m *Manager) Emit(ctx context.Context, eventType string, data any) {
	if m == nil {
		return
	}
	if m.opts.Synchronous {
		if err := m.Dispatch(ctx, eventType, data); err != nil {
			m.log.Warn("webhook dispatch failed", "event", eventType, "err", sanitizeError(err, "", ""))
		}
		return
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		if err := m.Dispatch(context.Background(), eventType, data); err != nil {
			m.log.Warn("webhook dispatch failed", "event", eventType, "err", sanitizeError(err, "", ""))
		}
	}()
}

// Wait blocks until all background deliveries started by Emit have finished.
func (m *Manager) Wait() { m.wg.Wait() }

// Dispatch synchronously delivers an event to matching enabled webhooks.
func (m *Manager) Dispatch(ctx context.Context, eventType string, data any) error {
	hooks, err := m.st.ListEnabledWebhooks(ctx)
	if err != nil {
		return err
	}
	if len(hooks) == 0 {
		return nil
	}
	event := Event{
		ID:        store.NewID(),
		Type:      eventType,
		CreatedAt: m.now().UnixMilli(),
		Version:   1,
		Data:      data,
	}
	for i := range hooks {
		hook := &hooks[i]
		if !hookSubscribes(hook, eventType) {
			continue
		}
		m.deliver(ctx, hook, event, true)
	}
	return nil
}

// Test sends a test event to one webhook with a single attempt.
func (m *Manager) Test(ctx context.Context, hook *store.Webhook) DeliveryResult {
	event := Event{
		ID:        store.NewID(),
		Type:      EventTest,
		CreatedAt: m.now().UnixMilli(),
		Version:   1,
		Data: map[string]any{
			"message":   "Trickle webhook test",
			"webhookId": hook.ID,
		},
	}
	return m.deliverSingle(ctx, hook, event)
}

func (m *Manager) deliver(ctx context.Context, hook *store.Webhook, event Event, record bool) DeliveryResult {
	payload, err := json.Marshal(event)
	if err != nil {
		return DeliveryResult{Error: "encode webhook payload"}
	}
	start := time.Now()
	maxAttempts := hook.MaxRetries + 1
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var last DeliveryResult
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		status, attemptErr := m.post(ctx, hook, event.Type, event.ID, payload)
		last.StatusCode = status
		last.Attempts = attempt
		if attemptErr == nil {
			last.OK = true
			last.Error = ""
			last.Duration = time.Since(start)
			last.DurationMs = last.Duration.Milliseconds()
			m.log.Info("webhook delivered",
				"webhook", hook.ID, "url", RedactURL(hook.URL), "event", event.Type,
				"delivery", event.ID, "attempts", attempt, "status", status)
			if record {
				m.record(hook.ID, status, "")
			}
			return last
		}
		last.Error = attemptErr.Error()
		if status != 0 && !retryableStatus(status) {
			break
		}
		if attempt >= maxAttempts || ctx.Err() != nil {
			break
		}
		delay := m.retryDelay(attempt - 1)
		m.log.Warn("webhook delivery failed; retrying",
			"webhook", hook.ID, "url", RedactURL(hook.URL), "event", event.Type,
			"delivery", event.ID, "attempt", attempt, "maxAttempts", maxAttempts,
			"status", status, "delay", delay, "err", sanitizeError(attemptErr, hook.URL, hook.Secret))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			last.Error = "delivery canceled"
			last.Duration = time.Since(start)
			last.DurationMs = last.Duration.Milliseconds()
			if record {
				m.record(hook.ID, status, last.Error)
			}
			return last
		case <-timer.C:
		}
	}
	last.Duration = time.Since(start)
	last.DurationMs = last.Duration.Milliseconds()
	m.log.Error("webhook delivery failed",
		"webhook", hook.ID, "url", RedactURL(hook.URL), "event", event.Type,
		"delivery", event.ID, "attempts", last.Attempts, "status", last.StatusCode,
		"err", last.Error)
	if record {
		m.record(hook.ID, last.StatusCode, last.Error)
	}
	return last
}

func (m *Manager) deliverSingle(ctx context.Context, hook *store.Webhook, event Event) DeliveryResult {
	payload, err := json.Marshal(event)
	if err != nil {
		return DeliveryResult{Error: "encode webhook payload"}
	}
	start := time.Now()
	status, attemptErr := m.post(ctx, hook, event.Type, event.ID, payload)
	result := DeliveryResult{
		OK:         attemptErr == nil,
		StatusCode: status,
		Attempts:   1,
		Duration:   time.Since(start),
	}
	result.DurationMs = result.Duration.Milliseconds()
	if attemptErr != nil {
		result.Error = sanitizeError(attemptErr, hook.URL, hook.Secret)
	}
	return result
}

func (m *Manager) retryDelay(index int) time.Duration {
	delays := m.opts.RetryDelays
	if len(delays) == 0 {
		return 2 * time.Second
	}
	if index >= len(delays) {
		index = len(delays) - 1
	}
	return delays[index]
}

func retryableStatus(status int) bool {
	if status == 0 {
		return true
	}
	if status == http.StatusRequestTimeout || status == http.StatusTooManyRequests {
		return true
	}
	return status >= 500
}

func (m *Manager) post(ctx context.Context, hook *store.Webhook, eventType, deliveryID string, payload []byte) (int, error) {
	timeout := time.Duration(hook.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = time.Duration(store.DefaultWebhookTimeoutSeconds) * time.Second
	}
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, hook.URL, bytes.NewReader(payload))
	if err != nil {
		return 0, fmt.Errorf("build request: %w", err)
	}
	timestamp := m.now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Trickle-Webhook/1")
	req.Header.Set("X-Trickle-Event", eventType)
	req.Header.Set("X-Trickle-Delivery", deliveryID)
	req.Header.Set("X-Trickle-Timestamp", strconv.FormatInt(timestamp, 10))
	req.Header.Set("X-Trickle-Signature", Sign(hook.Secret, timestamp, payload))
	resp, err := m.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("endpoint returned HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

func (m *Manager) record(hookID string, status int, errMessage string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.st.RecordWebhookDelivery(ctx, hookID, m.now().Unix(), status, errMessage); err != nil {
		m.log.Warn("record webhook delivery", "webhook", hookID, "err", sanitizeError(err, "", ""))
	}
}

// IsRetryableStatus is exposed for tests that exercise the retry policy.
func IsRetryableStatus(status int) bool { return retryableStatus(status) }

// ErrInvalidHook is returned by helpers when a webhook has no usable URL.
var ErrInvalidHook = errors.New("webhook: invalid hook")
