package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/config"
	"github.com/Motues/trickle/internal/retention"
	"github.com/Motues/trickle/internal/store"
)

func TestStorageEndpointsRequireAuth(t *testing.T) {
	s := newTestServer(t)
	url := s.ts.URL + "/api/settings/system/storage"

	if status, _, _ := doJSON(t, http.MethodGet, url, nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("GET without login = %d, want 401", status)
	}
	if status, _, _ := doJSON(t, http.MethodPost, url+"/pause", nil, csrf()); status != http.StatusUnauthorized {
		t.Fatalf("POST pause without login = %d, want 401", status)
	}
	if status, _, _ := doJSON(t, http.MethodPost, url+"/pause", nil, nil); status != http.StatusForbidden {
		t.Fatalf("POST pause without client header = %d, want 403", status)
	}
}

func TestStorageStatusAndRetentionControls(t *testing.T) {
	s := newTestServerConfig(t, func(c *config.Config) {
		c.RetentionDays = 7
	})
	client := s.login(t)
	url := s.ts.URL + "/api/settings/system/storage"
	ctx := context.Background()

	now := time.Now()
	old := now.Add(-10 * 24 * time.Hour).Unix()
	recent := now.Add(-time.Hour).Unix()
	if err := s.st.WriteBatch(ctx,
		[]store.Session{
			{ID: "old", WebsiteID: s.site.ID, CreatedAt: old},
			{ID: "recent", WebsiteID: s.site.ID, CreatedAt: recent},
		},
		[]store.Event{
			{WebsiteID: s.site.ID, SessionID: "old", VisitID: "v1", CreatedAt: old},
			{WebsiteID: s.site.ID, SessionID: "recent", VisitID: "v2", CreatedAt: recent},
		},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	getStatus := func() (retention.Status, []byte) {
		t.Helper()
		status, _, body := doClientJSON(t, client, http.MethodGet, url, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("GET storage = %d, body = %s", status, body)
		}
		var got retention.Status
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("decode storage: %v (%s)", err, body)
		}
		return got, body
	}

	got, body := getStatus()
	if !got.Enabled || got.RetentionDays != 7 {
		t.Errorf("enabled=%v days=%d, want true/7", got.Enabled, got.RetentionDays)
	}
	if got.Events != 2 || got.Sessions != 2 {
		t.Errorf("counts = %d/%d, want 2/2", got.Events, got.Sessions)
	}
	if got.OldestEventAt != old || got.NewestEventAt != recent {
		t.Errorf("event times = %d..%d, want %d..%d", got.OldestEventAt, got.NewestEventAt, old, recent)
	}
	if got.DatabaseBytes <= 0 || got.WALBytes < 0 || got.TotalBytes != got.DatabaseBytes+got.WALBytes {
		t.Errorf("sizes = db %d wal %d total %d", got.DatabaseBytes, got.WALBytes, got.TotalBytes)
	}
	if got.Paused || got.Running || got.LastCleanupAt != 0 {
		t.Errorf("initial state = %+v", got)
	}
	// The authenticated status endpoint exposes sizes and counts, never paths.
	if strings.Contains(string(body), filepath.Base(s.st.Path())) || strings.Contains(string(body), `"path"`) {
		t.Fatalf("storage status leaks a filesystem path: %s", body)
	}

	// Pause stops the job and persists the flag.
	status, _, body := doClientJSON(t, client, http.MethodPost, url+"/pause", nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("POST pause = %d, body = %s", status, body)
	}
	var paused retention.Status
	if err := json.Unmarshal(body, &paused); err != nil {
		t.Fatalf("decode pause: %v", err)
	}
	if !paused.Paused {
		t.Fatal("pause response has paused=false")
	}
	if raw, err := s.st.GetSetting(ctx, "retention.paused"); err != nil || raw != "true" {
		t.Fatalf("stored pause flag = %q, %v; want true", raw, err)
	}
	if _, err := s.retention.RunOnce(ctx); !errors.Is(err, retention.ErrPaused) {
		t.Fatalf("RunOnce while paused = %v, want ErrPaused", err)
	}
	got, _ = getStatus()
	if !got.Paused || got.Events != 2 {
		t.Fatalf("paused status = %+v", got)
	}

	// Resume re-enables cleanup; RunOnce deletes the expired event and session.
	status, _, body = doClientJSON(t, client, http.MethodPost, url+"/resume", nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("POST resume = %d, body = %s", status, body)
	}
	var resumed retention.Status
	if err := json.Unmarshal(body, &resumed); err != nil {
		t.Fatalf("decode resume: %v", err)
	}
	if resumed.Paused {
		t.Fatal("resume response has paused=true")
	}
	if raw, err := s.st.GetSetting(ctx, "retention.paused"); err != nil || raw != "false" {
		t.Fatalf("stored resume flag = %q, %v; want false", raw, err)
	}

	res, err := s.retention.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce after resume: %v", err)
	}
	if res.EventsDeleted != 1 || res.SessionsDeleted != 1 {
		t.Fatalf("deleted = %d/%d, want 1/1", res.EventsDeleted, res.SessionsDeleted)
	}

	got, _ = getStatus()
	if got.Events != 1 || got.Sessions != 1 {
		t.Errorf("counts after cleanup = %d/%d, want 1/1", got.Events, got.Sessions)
	}
	if got.OldestEventAt != recent || got.NewestEventAt != recent {
		t.Errorf("event times after cleanup = %d..%d, want %d", got.OldestEventAt, got.NewestEventAt, recent)
	}
	if got.LastCleanupAt == 0 {
		t.Error("LastCleanupAt was not recorded")
	}
	if got.LastCleanupEvents != 1 || got.LastCleanupSessions != 1 {
		t.Errorf("last cleanup = %d/%d, want 1/1", got.LastCleanupEvents, got.LastCleanupSessions)
	}
	if got.TotalEventsDeleted != 1 || got.TotalSessionsDeleted != 1 {
		t.Errorf("totals = %d/%d, want 1/1", got.TotalEventsDeleted, got.TotalSessionsDeleted)
	}
	if got.LastCleanupError != "" || got.Paused || got.Running {
		t.Errorf("unexpected final state = %+v", got)
	}
}
