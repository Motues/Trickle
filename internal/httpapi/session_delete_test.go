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

func TestDeleteSessionCascadeAndUV(t *testing.T) {
	s := newTestServer(t)
	base := time.Now()
	s.seedDashboard(t, base)
	if _, err := s.st.InsertErrorEvent(context.Background(), store.ErrorEvent{
		WebsiteID: s.site.ID, SessionID: "dash-s2", VisitID: "dash-v2",
		CreatedAt: base.Add(-29 * time.Minute).Unix(), Fingerprint: "s2-error",
		Name: "Error", Message: "boom", PagePath: "/",
	}); err != nil {
		t.Fatalf("InsertErrorEvent: %v", err)
	}
	client := s.login(t)
	rangeQuery := queryRange(base.Add(-3*time.Hour), base.Add(time.Minute))
	statsURL := s.ts.URL + "/api/websites/" + s.site.ID + "/stats?" + rangeQuery

	type statsPayload struct {
		Pageviews int64 `json:"pageviews"`
		Visitors  int64 `json:"visitors"`
		Visits    int64 `json:"visits"`
		Bounces   int64 `json:"bounces"`
	}
	stats := func() statsPayload {
		t.Helper()
		status, _, body := doClientJSON(t, client, http.MethodGet, statsURL, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("stats = %d, body = %s", status, body)
		}
		var out statsPayload
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode stats: %v (%s)", err, body)
		}
		return out
	}
	before := stats()
	if before.Visitors != 2 || before.Pageviews != 3 || before.Visits != 2 || before.Bounces != 1 {
		t.Fatalf("before stats = %+v", before)
	}

	url := s.ts.URL + "/api/websites/" + s.site.ID + "/sessions/dash-s2"

	// Read-only tokens can never delete, even with their own website scope.
	token, _ := insertStoredToken(t, s, "read", s.site.ID, nil)
	bearer := bearerHeaders(token)
	bearer["X-Trickle-Client"] = "dashboard"
	if status, _, body := doJSON(t, http.MethodDelete, url, nil, bearer); status != http.StatusUnauthorized {
		t.Fatalf("bearer DELETE = %d, body = %s, want 401", status, body)
	}
	// Administrator mutations still need the dashboard CSRF header.
	if status, _, body := doClientJSON(t, client, http.MethodDelete, url, nil, nil); status != http.StatusForbidden {
		t.Fatalf("DELETE without CSRF = %d, body = %s, want 403", status, body)
	}

	status, _, body := doClientJSON(t, client, http.MethodDelete, url, nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("DELETE = %d, body = %s", status, body)
	}
	var result store.SessionDeleteResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode delete result: %v (%s)", err, body)
	}
	if result != (store.SessionDeleteResult{EventsDeleted: 1, ErrorsDeleted: 1, VisitSourcesDeleted: 1, ErrorIssuesDeleted: 1}) {
		t.Fatalf("result = %+v", result)
	}

	// Stats were cached before the delete; the mutation must invalidate that
	// cache so UV and pageviews drop immediately.
	after := stats()
	if after.Visitors != 1 || after.Pageviews != 2 || after.Visits != 1 || after.Bounces != 0 {
		t.Fatalf("after stats = %+v", after)
	}

	// The deleted session is gone and a repeat returns 404.
	if status, _, body := doClientJSON(t, client, http.MethodGet, url, nil, nil); status != http.StatusNotFound {
		t.Fatalf("GET deleted session = %d, body = %s, want 404", status, body)
	}
	if status, _, _ := doClientJSON(t, client, http.MethodDelete, url, nil, csrf()); status != http.StatusNotFound {
		t.Fatalf("repeat DELETE = %d, want 404", status)
	}

	// Unknown session and cross-site attempts are 404; the other site's session
	// is never touched.
	other, err := s.st.CreateWebsite(context.Background(), "Other", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	wrong := fmt.Sprintf("%s/api/websites/%s/sessions/dash-s1", s.ts.URL, other.ID)
	if status, _, _ := doClientJSON(t, client, http.MethodDelete, wrong, nil, csrf()); status != http.StatusNotFound {
		t.Fatalf("cross-site DELETE = %d, want 404", status)
	}
	if status, _, _ := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/"+s.site.ID+"/sessions/dash-s1", nil, nil); status != http.StatusOK {
		t.Fatalf("remaining session = %d, want 200", status)
	}
}
