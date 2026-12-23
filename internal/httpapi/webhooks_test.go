package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Motues/trickle/internal/webhook"
)

func TestWebhooksAPI(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := s.ts.URL + "/api/settings/webhooks"

	status, _, _ := doJSON(t, http.MethodGet, base, nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d, want 401", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodPost, base, map[string]any{"name": "x"}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("create without CSRF = %d, want 403", status)
	}

	// Validation errors.
	for _, body := range []any{
		map[string]any{"name": "bad", "url": "ftp://example.com", "events": []string{"summary.daily"}},
		map[string]any{"name": "bad", "url": "https://example.com/hook", "events": []string{}},
		map[string]any{"name": "bad", "url": "https://example.com/hook", "events": []string{"unknown.event"}},
		map[string]any{"name": "bad", "url": "https://example.com/hook", "events": []string{"summary.daily"}, "secret": "short"},
		map[string]any{"name": "bad", "url": "https://example.com/hook", "events": []string{"summary.daily"}, "maxRetries": 9},
	} {
		status, _, raw := doClientJSON(t, client, http.MethodPost, base, body, csrf())
		if status != http.StatusBadRequest {
			t.Errorf("invalid webhook = %d, want 400 (%s)", status, raw)
		}
	}

	var receiverRequests []string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		receiverRequests = append(receiverRequests, string(body))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()

	status, _, raw := doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"name":    "Release alerts",
		"url":     receiver.URL,
		"events":  []string{"summary.daily", "alert.write_failure"},
		"enabled": true,
	}, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create webhook = %d body=%s", status, raw)
	}
	var created webhookSecretResponse
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatalf("decode created webhook: %v", err)
	}
	if created.Secret == "" || len(created.Secret) < 32 || !created.HasSecret {
		t.Fatalf("created webhook secret = %q", created.Secret)
	}
	if created.MaxRetries != 3 || created.TimeoutSeconds != 10 || !created.Enabled {
		t.Fatalf("defaults = %+v", created)
	}

	// The list never returns the secret.
	status, _, raw = doClientJSON(t, client, http.MethodGet, base, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list webhooks = %d", status)
	}
	if strings.Contains(string(raw), created.Secret) {
		t.Fatalf("list leaked webhook secret: %s", raw)
	}
	var list webhookListResponse
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Data) != 1 {
		t.Fatalf("webhook list = %+v err=%v", list, err)
	}

	// Update: rename and disable.
	hookPath := base + "/" + created.ID
	status, _, raw = doClientJSON(t, client, http.MethodPatch, hookPath, map[string]any{
		"name":    "Renamed",
		"enabled": false,
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("update webhook = %d body=%s", status, raw)
	}
	var updated webhookResponse
	if err := json.Unmarshal(raw, &updated); err != nil || updated.Name != "Renamed" || updated.Enabled {
		t.Fatalf("updated webhook = %+v err=%v", updated, err)
	}
	status, _, _ = doClientJSON(t, client, http.MethodPatch, hookPath, map[string]any{"events": []string{"nope"}}, csrf())
	if status != http.StatusBadRequest {
		t.Fatalf("invalid event update = %d, want 400", status)
	}

	// Rotate secret returns a fresh secret once.
	status, _, raw = doClientJSON(t, client, http.MethodPost, hookPath+"/rotate-secret", nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("rotate secret = %d body=%s", status, raw)
	}
	var rotated webhookSecretResponse
	if err := json.Unmarshal(raw, &rotated); err != nil || rotated.Secret == "" || rotated.Secret == created.Secret {
		t.Fatalf("rotated secret = %+v err=%v", rotated, err)
	}

	// Test send uses the delivery manager and signs the request.
	s.srv.webhooks = webhook.New(s.st, s.srv.analytics, webhook.Options{
		Logger:      quietLogger(),
		Synchronous: true,
		RetryDelays: nil,
	})
	status, _, raw = doClientJSON(t, client, http.MethodPost, hookPath+"/test", nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("test webhook = %d body=%s", status, raw)
	}
	var result webhook.DeliveryResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode test result: %v", err)
	}
	if !result.OK || result.StatusCode != http.StatusNoContent {
		t.Fatalf("test result = %+v", result)
	}
	if len(receiverRequests) != 1 {
		t.Fatalf("receiver requests = %d, want 1", len(receiverRequests))
	}
	var event webhook.Event
	if err := json.Unmarshal([]byte(receiverRequests[0]), &event); err != nil || event.Type != webhook.EventTest {
		t.Fatalf("test event = %+v err=%v", event, err)
	}
	if strings.Contains(receiverRequests[0], rotated.Secret) {
		t.Fatal("test payload leaked the signing secret")
	}

	status, _, _ = doClientJSON(t, client, http.MethodDelete, hookPath, nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("delete webhook = %d, want 204", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodDelete, hookPath, nil, csrf())
	if status != http.StatusNotFound {
		t.Fatalf("delete missing webhook = %d, want 404", status)
	}
}
