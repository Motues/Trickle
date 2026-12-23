package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestFilterRulesAPIAndPreview(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := s.ts.URL + "/api/filter-rules"
	status, _, _ := doJSON(t, http.MethodGet, base+"?websiteId="+s.site.ID, nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d, want 401", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodPost, base, map[string]any{"name": "x"}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("create without CSRF = %d, want 403", status)
	}

	status, _, raw := doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"websiteId": s.site.ID,
		"name":      "Internal paths",
		"type":      "path_prefix",
		"value":     "/internal",
		"action":    "exclude",
		"priority":  10,
	}, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create rule = %d body=%s", status, raw)
	}
	var rule filterRuleResponse
	if err := json.Unmarshal(raw, &rule); err != nil {
		t.Fatalf("decode rule: %v", err)
	}
	if rule.WebsiteID == nil || *rule.WebsiteID != s.site.ID || rule.Priority != 10 || !rule.Enabled {
		t.Fatalf("rule = %+v", rule)
	}
	status, _, raw = doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"name":   "Global internal",
		"type":   "country",
		"value":  "cn",
		"action": "exclude",
	}, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create global rule = %d body=%s", status, raw)
	}
	var globalRule filterRuleResponse
	if err := json.Unmarshal(raw, &globalRule); err != nil || globalRule.WebsiteID != nil || globalRule.Value != "CN" {
		t.Fatalf("global rule = %+v err=%v", globalRule, err)
	}

	// Validation errors.
	for _, body := range []any{
		map[string]any{"name": "bad", "type": "ip", "value": "not-an-ip"},
		map[string]any{"name": "bad", "type": "path_prefix", "value": "no-slash"},
		map[string]any{"name": "bad", "type": "country", "value": "CHN"},
		map[string]any{"name": "bad", "type": "unknown", "value": "x"},
		map[string]any{"name": "bad", "type": "ip", "value": "1.2.3.4", "action": "allow"},
	} {
		status, _, _ = doClientJSON(t, client, http.MethodPost, base, body, csrf())
		if status != http.StatusBadRequest {
			t.Errorf("invalid rule = %d, want 400", status)
		}
	}

	// List for this site sees its rules plus global rules.
	status, _, raw = doClientJSON(t, client, http.MethodGet, base+"?websiteId="+s.site.ID, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list rules = %d", status)
	}
	var list filterRuleListResponse
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Data) != 2 {
		t.Fatalf("rule list = %+v err=%v", list, err)
	}
	// Priority ordering puts the priority-10 site rule first.
	if list.Data[0].ID != rule.ID {
		t.Fatalf("rule order = %+v", list.Data)
	}

	// Another website sees only the global rule.
	other, err := s.st.CreateWebsite(context.Background(), "Other", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	status, _, raw = doClientJSON(t, client, http.MethodGet, base+"?websiteId="+other.ID, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("other list = %d", status)
	}
	list = filterRuleListResponse{}
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Data) != 1 || list.Data[0].ID != globalRule.ID {
		t.Fatalf("other site rules = %+v err=%v", list, err)
	}

	// Update and disable.
	rulePath := base + "/" + rule.ID
	status, _, raw = doClientJSON(t, client, http.MethodPatch, rulePath, map[string]any{
		"priority": 30,
		"enabled":  false,
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("update rule = %d body=%s", status, raw)
	}
	if err := json.Unmarshal(raw, &rule); err != nil || rule.Priority != 30 || rule.Enabled {
		t.Fatalf("updated rule = %+v err=%v", rule, err)
	}

	// Seed events for preview: two /pricing pageviews from a CN session.
	baseTime := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	if err := s.st.WriteBatch(context.Background(),
		[]store.Session{{ID: "preview-session", WebsiteID: s.site.ID, Country: "CN", CreatedAt: baseTime.Add(-2 * time.Hour).Unix()}},
		[]store.Event{
			{WebsiteID: s.site.ID, SessionID: "preview-session", VisitID: "v1", CreatedAt: baseTime.Add(-time.Hour).Unix(), EventType: 1, URLPath: "/pricing"},
			{WebsiteID: s.site.ID, SessionID: "preview-session", VisitID: "v1", CreatedAt: baseTime.Add(-30 * time.Minute).Unix(), EventType: 1, URLPath: "/pricing/plans"},
			{WebsiteID: s.site.ID, SessionID: "preview-session", VisitID: "v1", CreatedAt: baseTime.Add(-20 * time.Minute).Unix(), EventType: 1, URLPath: "/docs"},
		},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	startAt := baseTime.Add(-3 * time.Hour).UnixMilli()
	endAt := baseTime.UnixMilli()
	status, _, raw = doClientJSON(t, client, http.MethodPost, base+"/preview", map[string]any{
		"websiteId": s.site.ID, "name": "preview", "type": "path_prefix", "value": "/pricing",
		"startAt": startAt, "endAt": endAt,
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("preview path = %d body=%s", status, raw)
	}
	var preview filterRulePreviewResponse
	if err := json.Unmarshal(raw, &preview); err != nil || !preview.Supported || preview.Matched != 2 {
		t.Fatalf("path preview = %+v err=%v", preview, err)
	}
	status, _, raw = doClientJSON(t, client, http.MethodPost, base+"/preview", map[string]any{
		"websiteId": s.site.ID, "type": "country", "value": "CN", "startAt": startAt, "endAt": endAt,
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("preview country = %d body=%s", status, raw)
	}
	preview = filterRulePreviewResponse{}
	if err := json.Unmarshal(raw, &preview); err != nil || !preview.Supported || preview.Matched != 3 {
		t.Fatalf("country preview = %+v err=%v", preview, err)
	}
	status, _, raw = doClientJSON(t, client, http.MethodPost, base+"/preview", map[string]any{
		"websiteId": s.site.ID, "type": "ip", "value": "10.0.0.0/8", "startAt": startAt, "endAt": endAt,
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("preview ip = %d body=%s", status, raw)
	}
	preview = filterRulePreviewResponse{}
	if err := json.Unmarshal(raw, &preview); err != nil || preview.Supported || preview.Reason == "" {
		t.Fatalf("ip preview = %+v err=%v", preview, err)
	}

	// An excluded collection request answers normally but writes no events.
	status, _, raw = doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"websiteId": s.site.ID,
		"name":      "Internal",
		"type":      "path_prefix",
		"value":     "/internal",
		"action":    "exclude",
	}, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create active rule = %d body=%s", status, raw)
	}
	status, _, body := doJSON(t, http.MethodPost, s.ts.URL+"/api/send", s.event("", "https://example.com/internal/thing"), nil)
	if status != http.StatusOK {
		t.Fatalf("excluded send = %d body=%s", status, body)
	}
	if string(body) != "{}" {
		t.Fatalf("excluded response body = %s, want {}", body)
	}
	time.Sleep(30 * time.Millisecond)
	if count, _ := s.st.CountEvents(context.Background(), s.site.ID); count != 3 {
		t.Fatalf("excluded request changed event count to %d, want 3 seeded events", count)
	}
	// A non-excluded path still collects normally.
	status, _, _ = doJSON(t, http.MethodPost, s.ts.URL+"/api/send", s.event("", "https://example.com/public"), nil)
	if status != http.StatusOK {
		t.Fatalf("allowed send = %d", status)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if count, _ := s.st.CountEvents(context.Background(), s.site.ID); count == 4 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if count, _ := s.st.CountEvents(context.Background(), s.site.ID); count != 4 {
		t.Fatalf("allowed request events = %d, want 4", count)
	}

	status, _, _ = doClientJSON(t, client, http.MethodDelete, rulePath, nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("delete rule = %d, want 204", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodDelete, rulePath, nil, csrf())
	if status != http.StatusNotFound {
		t.Fatalf("delete missing rule = %d, want 404", status)
	}
	_ = fmt.Sprintf
}
