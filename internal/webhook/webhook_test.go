package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/store"
)

func newWebhookStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "wh.db"), store.DefaultOptions())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestSignAndVerify(t *testing.T) {
	secret := "0123456789abcdef"
	body := []byte(`{"type":"summary.daily"}`)
	now := int64(1_700_000_000)
	signature := Sign(secret, now, body)
	if !strings.HasPrefix(signature, "sha256=") || len(signature) != len("sha256=")+64 {
		t.Fatalf("signature = %q", signature)
	}
	if !Verify(secret, now, body, signature) {
		t.Fatal("Verify rejected a valid signature")
	}
	if Verify(secret, now+1, body, signature) {
		t.Fatal("Verify accepted a different timestamp")
	}
	if Verify("wrong-secret-123", now, body, signature) {
		t.Fatal("Verify accepted a different secret")
	}
}

func TestDeliveryRetriesSignsAndRecords(t *testing.T) {
	st := newWebhookStore(t)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Site", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	secret := "0123456789abcdef0123456789abcdef"
	var (
		mu       sync.Mutex
		requests []*http.Request
		bodies   [][]byte
	)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, r.Clone(context.Background()))
		bodies = append(bodies, body)
		count := len(requests)
		mu.Unlock()
		if count == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("temporary failure"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()

	maxRetries := 2
	timeout := 1
	hook, err := st.CreateWebhook(ctx, store.WebhookInput{
		Name:           "Test hook",
		URL:            receiver.URL,
		Secret:         secret,
		Events:         []string{EventSummaryDaily},
		MaxRetries:     &maxRetries,
		TimeoutSeconds: &timeout,
	})
	if err != nil {
		t.Fatalf("CreateWebhook: %v", err)
	}
	fixedNow := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	manager := New(st, analytics.New(st, analytics.Options{}), Options{
		Logger:      quietWebhookLogger(),
		Now:         func() time.Time { return fixedNow },
		RetryDelays: []time.Duration{time.Millisecond},
		Synchronous: true,
	})
	manager.Emit(ctx, EventSummaryDaily, map[string]any{"pageviews": 42})
	manager.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("delivery attempts = %d, want 2", len(requests))
	}
	for i, req := range requests {
		if req.Header.Get("X-Trickle-Event") != EventSummaryDaily {
			t.Errorf("attempt %d event header = %q", i+1, req.Header.Get("X-Trickle-Event"))
		}
		timestamp := req.Header.Get("X-Trickle-Timestamp")
		if timestamp != "1768478400" {
			t.Errorf("attempt %d timestamp = %q, want 1768478400", i+1, timestamp)
		}
		signature := req.Header.Get("X-Trickle-Signature")
		if !Verify(secret, fixedNow.Unix(), bodies[i], signature) {
			t.Errorf("attempt %d signature %q does not verify", i+1, signature)
		}
		var event Event
		if err := json.Unmarshal(bodies[i], &event); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		if event.Type != EventSummaryDaily || event.Version != 1 || event.ID == "" {
			t.Errorf("event = %+v", event)
		}
		data, ok := event.Data.(map[string]any)
		if !ok || data["pageviews"] != float64(42) {
			t.Errorf("data = %#v", event.Data)
		}
	}
	saved, err := st.GetWebhook(ctx, hook.ID)
	if err != nil {
		t.Fatalf("GetWebhook: %v", err)
	}
	if saved.LastDeliveryCode == nil || *saved.LastDeliveryCode != http.StatusNoContent {
		t.Fatalf("last delivery status = %v", saved.LastDeliveryCode)
	}
	if saved.LastDeliveryAt == nil || *saved.LastDeliveryAt != fixedNow.Unix() {
		t.Fatalf("last delivery at = %v", saved.LastDeliveryAt)
	}
	if site.ID == "" {
		t.Fatal("site missing")
	}
}

func quietWebhookLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestDeliveryLogsAreRedactedAndTimeoutIsRespected(t *testing.T) {
	st := newWebhookStore(t)
	ctx := context.Background()
	secret := "super-secret-signing-key-012345"
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer receiver.Close()
	urlWithToken := receiver.URL + "/hook?token=url-secret-token"

	maxRetries := 1
	timeout := 1
	hook, err := st.CreateWebhook(ctx, store.WebhookInput{
		Name:           "Redacted",
		URL:            urlWithToken,
		Secret:         secret,
		Events:         []string{EventSummaryDaily},
		MaxRetries:     &maxRetries,
		TimeoutSeconds: &timeout,
	})
	if err != nil {
		t.Fatalf("CreateWebhook: %v", err)
	}
	var logs bytes.Buffer
	manager := New(st, analytics.New(st, analytics.Options{}), Options{
		Logger:      slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		RetryDelays: []time.Duration{time.Millisecond},
		Synchronous: true,
	})
	if err := manager.Dispatch(ctx, EventSummaryDaily, map[string]any{"pageviews": 1}); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	logged := logs.String()
	for _, forbidden := range []string{secret, "url-secret-token"} {
		if strings.Contains(logged, forbidden) {
			t.Fatalf("logs leaked %q: %s", forbidden, logged)
		}
	}
	if !strings.Contains(logged, "redacted") {
		t.Fatalf("logs did not include redacted URL: %s", logged)
	}
	saved, err := st.GetWebhook(ctx, hook.ID)
	if err != nil {
		t.Fatalf("GetWebhook: %v", err)
	}
	if strings.Contains(saved.LastDeliveryErr, secret) || strings.Contains(saved.LastDeliveryErr, "url-secret-token") {
		t.Fatalf("stored delivery error leaked a secret: %q", saved.LastDeliveryErr)
	}

	// A parent deadline shorter than the hook timeout aborts the attempt.
	testCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	result := manager.Test(testCtx, hook)
	if result.OK || result.StatusCode != 0 || result.Attempts != 1 {
		t.Fatalf("canceled test result = %+v", result)
	}
	if strings.Contains(result.Error, secret) {
		t.Fatalf("test error leaked secret: %q", result.Error)
	}
}

func TestCheckOnceSendsDailyAndWeeklySummariesOnce(t *testing.T) {
	st := newWebhookStore(t)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Summary Site", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	// Two pageviews on the previous UTC day.
	day := time.Date(2026, 1, 14, 10, 0, 0, 0, time.UTC)
	if err := st.WriteBatch(ctx,
		[]store.Session{{ID: "summary-session", WebsiteID: site.ID, CreatedAt: day.Unix()}},
		[]store.Event{
			{WebsiteID: site.ID, SessionID: "summary-session", VisitID: "v1", CreatedAt: day.Unix(), EventType: 1, URLPath: "/"},
			{WebsiteID: site.ID, SessionID: "summary-session", VisitID: "v1", CreatedAt: day.Add(time.Minute).Unix(), EventType: 1, URLPath: "/about"},
		},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	var (
		mu     sync.Mutex
		events []Event
		raws   []string
	)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var event Event
		_ = json.Unmarshal(body, &event)
		mu.Lock()
		events = append(events, event)
		raws = append(raws, string(body))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer receiver.Close()

	timeout := 1
	if _, err := st.CreateWebhook(ctx, store.WebhookInput{
		Name:           "Summaries",
		URL:            receiver.URL,
		Secret:         "0123456789abcdef0123456789abcdef",
		Events:         []string{EventSummaryDaily, EventSummaryWeekly},
		TimeoutSeconds: &timeout,
	}); err != nil {
		t.Fatalf("CreateWebhook: %v", err)
	}
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	manager := New(st, analytics.New(st, analytics.Options{}), Options{
		Logger:      quietWebhookLogger(),
		Now:         func() time.Time { return now },
		Synchronous: true,
	})
	manager.CheckOnce(ctx)

	mu.Lock()
	if len(events) != 2 {
		mu.Unlock()
		t.Fatalf("summary events = %d, want 2: %+v", len(events), events)
	}
	typeCounts := map[string]int{}
	for i, event := range events {
		typeCounts[event.Type]++
		if strings.Contains(raws[i], "summary-session") || strings.Contains(raws[i], "192.168.") {
			t.Fatalf("summary payload contains session/IP details: %s", raws[i])
		}
		if event.Type == EventSummaryDaily {
			data, ok := event.Data.(map[string]any)
			if !ok {
				t.Fatalf("daily data = %#v", event.Data)
			}
			if data["pageviews"] != float64(2) || data["websiteId"] != site.ID {
				t.Fatalf("daily summary data = %#v", data)
			}
		}
	}
	if typeCounts[EventSummaryDaily] != 1 || typeCounts[EventSummaryWeekly] != 1 {
		t.Fatalf("summary type counts = %+v", typeCounts)
	}
	mu.Unlock()

	// Same day and same week: no duplicate summaries.
	manager.CheckOnce(ctx)
	mu.Lock()
	if len(events) != 2 {
		mu.Unlock()
		t.Fatalf("duplicate check sent %d events, want 2", len(events))
	}
	mu.Unlock()

	// Next day sends only a new daily summary.
	now = now.Add(24 * time.Hour)
	manager.CheckOnce(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 3 {
		t.Fatalf("next day events = %d, want 3", len(events))
	}
	if events[2].Type != EventSummaryDaily {
		t.Fatalf("next day event type = %q, want %q", events[2].Type, EventSummaryDaily)
	}
}

func TestCheckOnceAlertsTrafficSpikeAndDisk(t *testing.T) {
	st := newWebhookStore(t)
	ctx := context.Background()
	site, err := st.CreateWebsite(ctx, "Spike Site", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	previous := now.Add(-15 * time.Minute)
	current := now.Add(-5 * time.Minute)
	sessions := []store.Session{{ID: "spike-session", WebsiteID: site.ID, CreatedAt: previous.Unix()}}
	events := []store.Event{
		{WebsiteID: site.ID, SessionID: "spike-session", VisitID: "v1", CreatedAt: previous.Unix(), EventType: 1, URLPath: "/"},
	}
	for i := 0; i < 4; i++ {
		events = append(events, store.Event{
			WebsiteID: site.ID, SessionID: "spike-session", VisitID: "v1",
			CreatedAt: current.Add(time.Duration(i) * time.Second).Unix(), EventType: 1, URLPath: "/",
		})
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	var (
		mu         sync.Mutex
		eventsSeen []Event
	)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var event Event
		_ = json.Unmarshal(body, &event)
		mu.Lock()
		eventsSeen = append(eventsSeen, event)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer receiver.Close()

	timeout := 1
	if _, err := st.CreateWebhook(ctx, store.WebhookInput{
		Name:           "Alerts",
		URL:            receiver.URL,
		Secret:         "0123456789abcdef0123456789abcdef",
		Events:         []string{EventTrafficSpike, EventAlertDisk},
		TimeoutSeconds: &timeout,
	}); err != nil {
		t.Fatalf("CreateWebhook: %v", err)
	}
	manager := New(st, analytics.New(st, analytics.Options{}), Options{
		Logger:            quietWebhookLogger(),
		Now:               func() time.Time { return now },
		Synchronous:       true,
		SpikeWindow:       10 * time.Minute,
		SpikeMinPageviews: 3,
		SpikeFactor:       2,
		SpikeCooldown:     time.Hour,
		DiskUsedPercent:   0.000001,
		DiskMinFreeBytes:  1,
		AlertCooldown:     time.Hour,
	})
	manager.CheckOnce(ctx)

	mu.Lock()
	defer mu.Unlock()
	var spike, disk map[string]any
	for _, event := range eventsSeen {
		data, _ := event.Data.(map[string]any)
		switch event.Type {
		case EventTrafficSpike:
			spike = data
		case EventAlertDisk:
			disk = data
		}
	}
	if spike == nil {
		t.Fatalf("traffic spike event missing: %+v", eventsSeen)
	}
	if spike["currentPageviews"] != float64(4) || spike["previousPageviews"] != float64(1) {
		t.Fatalf("spike data = %#v", spike)
	}
	if disk == nil {
		t.Fatalf("disk alert event missing: %+v", eventsSeen)
	}
	if _, hasPath := disk["path"]; hasPath {
		t.Fatalf("disk alert leaked path: %#v", disk)
	}

	// Cooldown suppresses a second alert.
	before := len(eventsSeen)
	manager.CheckOnce(ctx)
	if len(eventsSeen) != before {
		t.Fatalf("cooldown sent %d extra events", len(eventsSeen)-before)
	}
}
