package collect

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func waitErrorEvents(t *testing.T, env *testEnv, want int64) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		n, err := env.st.CountErrorEvents(context.Background(), env.site.ID)
		if err == nil && n >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	n, _ := env.st.CountErrorEvents(context.Background(), env.site.ID)
	t.Fatalf("timed out waiting for %d error events, have %d", want, n)
}

func errorRequest(env *testEnv) *Request {
	handled := false
	return &Request{
		Type: TypeError,
		Payload: Payload{
			Website:     env.site.ID,
			EventID:     "evt-1",
			Name:        "TypeError",
			Message:     "Cannot read properties of undefined for alice@example.com token=abc123 at https://example.com/app?token=secret123",
			Stack:       "TypeError: boom\n    at handler (https://example.com/app.js?token=secret123:10:5)\n    at next",
			URL:         "/checkout",
			Handled:     &handled,
			Release:     "v1.2.3",
			Environment: "staging",
			Tags:        json.RawMessage(`{"password":"hunter2","email":"a@b.com","safe":"ok","note":"Bearer secret-token"}`),
			Timestamp:   env.now.UnixMilli(),
		},
	}
}

func TestErrorsDisabledKeepsNoopBehaviour(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	res, err := env.col.Handle(ctx, errorRequest(env), testClient())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !res.Noop {
		t.Fatalf("result = %+v, want Noop", res)
	}
	time.Sleep(30 * time.Millisecond)
	if n, err := env.st.CountErrorEvents(ctx, env.site.ID); err != nil || n != 0 {
		t.Fatalf("stored errors = %d, err = %v", n, err)
	}
}

func TestErrorEventResolvedByDomainWithoutWebsiteID(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	col := New(env.st, env.ing, nil, Options{
		Secret:        []byte("test-secret"),
		SaltRotation:  "month",
		Now:           func() time.Time { return env.now },
		ErrorsEnabled: true,
	})

	// The tracker reports a page path plus hostname (no website ID) when the
	// snippet uses domain matching; the collector must still resolve the site.
	req := &Request{
		Type: TypeError,
		Payload: Payload{
			Hostname: "www.example.com",
			URL:      "/start",
			EventID:  "evt-domain",
			Name:     "Error",
			Message:  "Boom",
		},
	}
	if _, err := col.Handle(ctx, req, testClient()); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	waitErrorEvents(t, env, 1)

	var websiteID string
	if err := env.st.Reader().QueryRowContext(ctx,
		`SELECT website_id FROM error_event LIMIT 1`).Scan(&websiteID); err != nil {
		t.Fatalf("query error_event: %v", err)
	}
	if websiteID != env.site.ID {
		t.Errorf("website_id = %q, want %q", websiteID, env.site.ID)
	}
}

func TestErrorEventScrubbingDedupAndRateLimit(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	col := New(env.st, env.ing, nil, Options{
		Secret:             []byte("test-secret"),
		SaltRotation:       "month",
		Now:                func() time.Time { return env.now },
		ErrorsEnabled:      true,
		ErrorRatePerMinute: 2,
	})
	req := errorRequest(env)
	res, err := col.Handle(ctx, req, testClient())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if res.Noop {
		t.Fatal("enabled error report became a no-op")
	}
	waitErrorEvents(t, env, 1)

	var (
		name, message, stack, tags, page, release, environment string
		handled                                                int
	)
	if err := env.st.Reader().QueryRowContext(ctx,
		`SELECT name, message, stack, tags, page_path, release, environment, handled FROM error_event LIMIT 1`).
		Scan(&name, &message, &stack, &tags, &page, &release, &environment, &handled); err != nil {
		t.Fatalf("query error_event: %v", err)
	}
	if name != "TypeError" || page != "/checkout" || release != "v1.2.3" || environment != "staging" {
		t.Fatalf("stored metadata = %q %q %q %q", name, page, release, environment)
	}
	if handled != 0 {
		t.Fatal("handled flag was not stored")
	}
	for _, secret := range []string{"alice@example.com", "abc123", "secret123", "hunter2", "secret-token", "a@b.com"} {
		if strings.Contains(message, secret) || strings.Contains(stack, secret) || strings.Contains(tags, secret) {
			t.Fatalf("stored error leaked %q: message=%q stack=%q tags=%q", secret, message, stack, tags)
		}
	}
	if !strings.Contains(message, "[email]") || !strings.Contains(message, "[redacted]") {
		t.Fatalf("message was not scrubbed: %q", message)
	}
	if !strings.Contains(stack, "\n") {
		t.Fatalf("stack newlines were collapsed: %q", stack)
	}
	var parsedTags map[string]string
	if err := json.Unmarshal([]byte(tags), &parsedTags); err != nil {
		t.Fatalf("tags JSON: %v (%q)", err, tags)
	}
	if parsedTags["safe"] != "ok" || parsedTags["password"] != "[redacted]" || parsedTags["email"] != "[redacted]" {
		t.Fatalf("tags = %#v", parsedTags)
	}
	if !strings.Contains(parsedTags["note"], "[redacted]") {
		t.Fatalf("tag text was not scrubbed: %#v", parsedTags)
	}

	// Same eventId is a retry/duplicate and must not create another row; it
	// also consumes a rate-limit slot but stays within the limit of 2.
	req.Payload.EventID = "evt-1"
	if _, err := col.Handle(ctx, req, testClient()); err != nil {
		t.Fatalf("duplicate Handle: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	if n, _ := env.st.CountErrorEvents(ctx, env.site.ID); n != 1 {
		t.Fatalf("duplicate error events = %d, want 1", n)
	}

	// The third report in the same minute exceeds the per-site cap of 2.
	req.Payload.EventID = "evt-2"
	res, err = col.Handle(ctx, req, testClient())
	if err != nil {
		t.Fatalf("rate-limited Handle: %v", err)
	}
	if !res.Noop {
		t.Fatalf("rate-limited result = %+v, want Noop", res)
	}
	time.Sleep(30 * time.Millisecond)
	if n, _ := env.st.CountErrorEvents(ctx, env.site.ID); n != 1 {
		t.Fatalf("rate-limited error events = %d, want 1", n)
	}
}

func TestErrorFingerprintGroupsEquivalentErrors(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	col := New(env.st, env.ing, nil, Options{
		Secret:        []byte("test-secret"),
		SaltRotation:  "month",
		Now:           func() time.Time { return env.now },
		ErrorsEnabled: true,
	})
	first := errorRequest(env)
	second := errorRequest(env)
	second.Payload.EventID = "evt-other"
	second.Payload.Name = "TypeError"
	second.Payload.URL = "/checkout"
	// Different timestamp still groups by fingerprint.
	if _, err := col.Handle(ctx, first, testClient()); err != nil {
		t.Fatalf("first Handle: %v", err)
	}
	env.now = env.now.Add(5 * time.Minute)
	if _, err := col.Handle(ctx, second, testClient()); err != nil {
		t.Fatalf("second Handle: %v", err)
	}
	waitErrorEvents(t, env, 2)
	rows, err := env.st.Reader().QueryContext(ctx,
		`SELECT fingerprint, COUNT(*) FROM error_event GROUP BY fingerprint`)
	if err != nil {
		t.Fatalf("query fingerprints: %v", err)
	}
	defer rows.Close()
	groups := 0
	for rows.Next() {
		groups++
	}
	if groups != 1 {
		t.Fatalf("fingerprint groups = %d, want 1", groups)
	}

	// Explicit tracker fingerprints override the automatic grouping.
	explicit := errorRequest(env)
	explicit.Payload.EventID = "evt-explicit"
	explicit.Payload.Fingerprint = []string{"checkout", "render"}
	if _, err := col.Handle(ctx, explicit, testClient()); err != nil {
		t.Fatalf("explicit Handle: %v", err)
	}
	waitErrorEvents(t, env, 3)
	var explicitFingerprint string
	if err := env.st.Reader().QueryRowContext(ctx,
		`SELECT fingerprint FROM error_event WHERE event_key = ?`, "err:evt-explicit").
		Scan(&explicitFingerprint); err != nil {
		t.Fatalf("query explicit fingerprint: %v", err)
	}
	if explicitFingerprint == "" {
		t.Fatal("explicit fingerprint was empty")
	}
}
