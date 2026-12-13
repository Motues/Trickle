package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func newLoggingCollector(t *testing.T, env *testEnv, buf *bytes.Buffer) *Collector {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	col := New(env.st, env.ing, nil, Options{
		Secret:       []byte("test-secret"),
		SaltRotation: "month",
		Now:          func() time.Time { return env.now },
		Logger:       logger,
	})
	env.col = col
	return col
}

func TestUnconfiguredDomainLoggedOnce(t *testing.T) {
	env := newTestEnv(t)
	var buf bytes.Buffer
	col := newLoggingCollector(t, env, &buf)
	ctx := context.Background()

	for _, page := range []string{
		"https://unknown.example.net/pricing?utm_source=private&token=secret",
		"https://unknown.example.net/other?token=secret",
	} {
		_, err := col.Handle(ctx, requestWithoutID(page, "unknown.example.net"), testClient())
		if !errors.Is(err, ErrWebsiteNotFound) {
			t.Fatalf("Handle(%q) = %v, want ErrWebsiteNotFound", page, err)
		}
	}

	logs := buf.String()
	if got := strings.Count(logs, "unconfigured website domain"); got != 1 {
		t.Fatalf("logged %d unconfigured-domain warnings, want 1: %s", got, logs)
	}
	if !strings.Contains(logs, "host=unknown.example.net") {
		t.Errorf("log is missing the host: %s", logs)
	}
	if !strings.Contains(logs, "path=/pricing") {
		t.Errorf("log is missing the page path: %s", logs)
	}
	if !strings.Contains(logs, "ip=203.0.113.7") {
		t.Errorf("log is missing the client IP: %s", logs)
	}
	// The query string must never be logged.
	for _, secret := range []string{"utm_source", "token=secret", "private"} {
		if strings.Contains(logs, secret) {
			t.Errorf("log leaks query data %q: %s", secret, logs)
		}
	}

	// After the deduplication window the same host is reported again.
	env.now = env.now.Add(31 * time.Second)
	if _, err := col.Handle(ctx, requestWithoutID("https://unknown.example.net/next", "unknown.example.net"), testClient()); !errors.Is(err, ErrWebsiteNotFound) {
		t.Fatalf("second Handle = %v", err)
	}
	if got := strings.Count(buf.String(), "unconfigured website domain"); got != 2 {
		t.Fatalf("logged %d warnings after the window, want 2: %s", got, buf.String())
	}
}

func TestUnknownWebsiteIDIsNotLoggedAsDomain(t *testing.T) {
	env := newTestEnv(t)
	var buf bytes.Buffer
	col := newLoggingCollector(t, env, &buf)

	req := env.pageview("https://example.com/", "")
	req.Payload.Website = "00000000-0000-4000-8000-000000000000"
	if _, err := col.Handle(context.Background(), req, testClient()); !errors.Is(err, ErrWebsiteNotFound) {
		t.Fatalf("Handle = %v, want ErrWebsiteNotFound", err)
	}
	if strings.Contains(buf.String(), "unconfigured website domain") {
		t.Fatalf("request with data-website-id was logged as an unconfigured domain: %s", buf.String())
	}
}

func TestUnconfiguredDomainLogMapBounded(t *testing.T) {
	env := newTestEnv(t)
	var buf bytes.Buffer
	col := newLoggingCollector(t, env, &buf)
	col.domainMissLimit = 4

	for i := 0; i < 20; i++ {
		col.logUnconfiguredDomain(fmt.Sprintf("host%d.example.net", i), "/", "203.0.113.7")
	}

	col.domainMissMu.Lock()
	size := len(col.domainMisses)
	col.domainMissMu.Unlock()
	if size > col.domainMissLimit {
		t.Fatalf("deduplication map has %d entries, limit is %d", size, col.domainMissLimit)
	}
}
