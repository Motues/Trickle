package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestSegmentsAPI(t *testing.T) {
	s := newTestServer(t)
	base := s.ts.URL + "/api/segments"

	status, _, _ := doJSON(t, http.MethodGet, base+"?websiteId="+s.site.ID, nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d, want 401", status)
	}
	client := s.login(t)
	status, _, _ = doClientJSON(t, client, http.MethodPost, base, map[string]any{"name": "x"}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("create without CSRF = %d, want 403", status)
	}

	status, _, raw := doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"websiteId": s.site.ID,
		"name":      "Paid",
		"filters":   []string{"channel:eq:Paid Search"},
	}, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create site segment = %d body=%s", status, raw)
	}
	var siteSeg segmentResponse
	if err := json.Unmarshal(raw, &siteSeg); err != nil {
		t.Fatalf("decode segment: %v", err)
	}
	if siteSeg.WebsiteID == nil || *siteSeg.WebsiteID != s.site.ID {
		t.Fatalf("segment website = %v", siteSeg.WebsiteID)
	}

	status, _, raw = doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"name":    "Mobile",
		"filters": []string{"device:eq:mobile"},
	}, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create global segment = %d body=%s", status, raw)
	}
	var globalSeg segmentResponse
	if err := json.Unmarshal(raw, &globalSeg); err != nil {
		t.Fatalf("decode global segment: %v", err)
	}
	if globalSeg.WebsiteID != nil {
		t.Fatalf("global segment website = %v, want nil", *globalSeg.WebsiteID)
	}

	status, _, _ = doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"websiteId": s.site.ID,
		"name":      "paid",
	}, csrf())
	if status != http.StatusConflict {
		t.Fatalf("duplicate segment = %d, want 409", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodPost, base, map[string]any{
		"name":    "Bad",
		"filters": []string{"bogus:eq:/"},
	}, csrf())
	if status != http.StatusBadRequest {
		t.Fatalf("invalid filter = %d, want 400", status)
	}

	status, _, raw = doClientJSON(t, client, http.MethodGet, base+"?websiteId="+s.site.ID, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list segments = %d", status)
	}
	var list segmentListResponse
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("decode segments: %v", err)
	}
	if len(list.Data) != 2 {
		t.Fatalf("segment count = %d, want 2", len(list.Data))
	}

	status, _, raw = doClientJSON(t, client, http.MethodPatch, base+"/"+siteSeg.ID, map[string]any{
		"name":    "Paid campaigns",
		"filters": []string{"channel:eq:Paid Search", "country:eq:CN"},
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("rename segment = %d body=%s", status, raw)
	}
	if err := json.Unmarshal(raw, &siteSeg); err != nil || siteSeg.Name != "Paid campaigns" || len(siteSeg.Filters) != 2 {
		t.Fatalf("updated segment = %+v err=%v", siteSeg, err)
	}

	status, _, _ = doClientJSON(t, client, http.MethodDelete, base+"/"+siteSeg.ID, nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("delete segment = %d, want 204", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodDelete, base+"/missing", nil, csrf())
	if status != http.StatusNotFound {
		t.Fatalf("delete missing segment = %d, want 404", status)
	}
}

func TestAnnotationsAPIAndShareVisibility(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	path := fmt.Sprintf("%s/api/websites/%s/annotations", s.ts.URL, s.site.ID)
	at := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC).UnixMilli()

	status, _, raw := doClientJSON(t, client, http.MethodPost, path, map[string]any{
		"title":       "v1.0 release",
		"description": "shipped",
		"category":    "release",
		"at":          at,
	}, csrf())
	if status != http.StatusCreated {
		t.Fatalf("create annotation = %d body=%s", status, raw)
	}
	var annotation annotationResponse
	if err := json.Unmarshal(raw, &annotation); err != nil {
		t.Fatalf("decode annotation: %v", err)
	}
	if annotation.At != at || annotation.Category != "release" {
		t.Fatalf("annotation = %+v", annotation)
	}

	status, _, _ = doClientJSON(t, client, http.MethodPost, path, map[string]any{
		"title":    "bad",
		"category": "nope",
		"at":       at,
	}, csrf())
	if status != http.StatusBadRequest {
		t.Fatalf("invalid category = %d, want 400", status)
	}

	query := fmt.Sprintf("startAt=%d&endAt=%d", at-3600_000, at+3600_000)
	status, _, raw = doClientJSON(t, client, http.MethodGet, path+"?"+query, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list annotations = %d body=%s", status, raw)
	}
	var list annotationListResponse
	if err := json.Unmarshal(raw, &list); err != nil || len(list.Data) != 1 {
		t.Fatalf("annotation list = %+v err=%v", list, err)
	}

	status, _, raw = doClientJSON(t, client, http.MethodPatch, path+"/"+annotation.ID, map[string]any{
		"title": "v1.1 release",
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("update annotation = %d body=%s", status, raw)
	}

	// Shares hide annotations by default.
	hidden := s.createShare(t, client, map[string]any{"name": "Hidden"})
	status, _, _ = doJSON(t, http.MethodGet, s.ts.URL+"/api/public/share/"+hidden.Token+"/annotations?"+query, nil, nil)
	if status != http.StatusForbidden {
		t.Fatalf("annotations on hidden share = %d, want 403", status)
	}

	// Explicit opt-in exposes them, and PATCH can toggle the flag.
	shown := s.createShare(t, client, map[string]any{"name": "Shown", "includeAnnotations": true})
	sharePath := fmt.Sprintf("%s/api/websites/%s/shares/%s", s.ts.URL, s.site.ID, shown.ID)
	status, _, raw = doClientJSON(t, client, http.MethodPatch, sharePath, map[string]any{
		"includeAnnotations": false,
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("patch share = %d body=%s", status, raw)
	}
	var updated shareLinkResponse
	if err := json.Unmarshal(raw, &updated); err != nil || updated.IncludeAnnotations {
		t.Fatalf("patched share = %+v err=%v", updated, err)
	}
	status, _, _ = doJSON(t, http.MethodGet, s.ts.URL+"/api/public/share/"+shown.Token+"/annotations?"+query, nil, nil)
	if status != http.StatusForbidden {
		t.Fatalf("annotations after disabling = %d, want 403", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodPatch, sharePath, map[string]any{
		"includeAnnotations": true,
	}, csrf())
	if status != http.StatusOK {
		t.Fatalf("re-enable share = %d", status)
	}
	status, _, raw = doJSON(t, http.MethodGet, s.ts.URL+"/api/public/share/"+shown.Token+"/annotations?"+query, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("public annotations = %d body=%s", status, raw)
	}
	var publicList annotationListResponse
	if err := json.Unmarshal(raw, &publicList); err != nil || len(publicList.Data) != 1 {
		t.Fatalf("public annotation list = %+v err=%v", publicList, err)
	}
	if publicList.Data[0].Title != "v1.1 release" {
		t.Fatalf("public annotation title = %q", publicList.Data[0].Title)
	}

	// Another website cannot update or delete this annotation.
	other, err := s.st.CreateWebsite(context.Background(), "Other", "", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	foreignPath := fmt.Sprintf("%s/api/websites/%s/annotations/%s", s.ts.URL, other.ID, annotation.ID)
	status, _, _ = doClientJSON(t, client, http.MethodPatch, foreignPath, map[string]any{"title": "x"}, csrf())
	if status != http.StatusNotFound {
		t.Fatalf("foreign update = %d, want 404", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodDelete, path+"/"+annotation.ID, nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("delete annotation = %d, want 204", status)
	}
}

func TestPageviewsComparison(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	s.seedDashboard(t, base)
	query := fmt.Sprintf("startAt=%d&endAt=%d&unit=hour&compare=prev",
		base.Add(-3*time.Hour).UnixMilli(), base.UnixMilli())
	status, _, raw := doClientJSON(t, client, http.MethodGet,
		fmt.Sprintf("%s/api/websites/%s/pageviews?%s", s.ts.URL, s.site.ID, query), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("pageviews compare = %d body=%s", status, raw)
	}
	var result struct {
		Series     []map[string]any `json:"series"`
		Comparison *struct {
			Series []map[string]any `json:"series"`
		} `json:"comparison"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode pageviews: %v", err)
	}
	if len(result.Series) == 0 || result.Comparison == nil || len(result.Comparison.Series) == 0 {
		t.Fatalf("comparison missing: %s", raw)
	}
}
