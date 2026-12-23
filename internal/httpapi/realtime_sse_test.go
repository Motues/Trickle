package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRealtimeStreamSSE(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites/"+s.site.ID+"/realtime/stream", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated stream = %d, want 401", status)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/realtime/stream?minutes=5", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("stream content-type = %q, want text/event-stream", ct)
	}
	if resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", resp.Header.Get("X-Accel-Buffering"))
	}

	scanner := bufio.NewScanner(resp.Body)
	var eventName, data string
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			eventName = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		}
		if eventName != "" && data != "" {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan stream: %v", err)
	}
	if eventName != "realtime" {
		t.Fatalf("event name = %q, want realtime", eventName)
	}
	var payload struct {
		Series    []any `json:"series"`
		UpdatedAt int64 `json:"updatedAt"`
	}
	if err := json.Unmarshal([]byte(data), &payload); err != nil {
		t.Fatalf("decode stream data: %v (%q)", err, data)
	}
	if len(payload.Series) != 30 || payload.UpdatedAt == 0 {
		t.Fatalf("stream payload = %+v", payload)
	}
	cancel()
}
