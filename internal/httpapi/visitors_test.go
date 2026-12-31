package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestVisitorProfileHTTP(t *testing.T) {
	s := newTestServer(t)
	base := time.Now().Truncate(time.Hour)
	s.seedDashboard(t, base)
	sessions := []store.Session{
		{ID: "vis1", WebsiteID: s.site.ID, DistinctID: "visitor-http", CreatedAt: base.Add(-50 * time.Minute).Unix()},
		{ID: "vis2", WebsiteID: s.site.ID, DistinctID: "visitor-http", CreatedAt: base.Add(-20 * time.Minute).Unix()},
	}
	events := []store.Event{
		{WebsiteID: s.site.ID, SessionID: "vis1", VisitID: "vv1", CreatedAt: base.Add(-50 * time.Minute).Unix(), EventType: 1, URLPath: "/landing"},
		{WebsiteID: s.site.ID, SessionID: "vis1", VisitID: "vv1", CreatedAt: base.Add(-45 * time.Minute).Unix(), EventType: 2, URLPath: "/landing", EventName: "signup"},
		{WebsiteID: s.site.ID, SessionID: "vis2", VisitID: "vv2", CreatedAt: base.Add(-20 * time.Minute).Unix(), EventType: 1, URLPath: "/pricing"},
	}
	if err := s.st.WriteBatch(t.Context(), sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	client := s.login(t)
	rng := queryRange(base.Add(-24*time.Hour), base.Add(time.Minute))
	url := s.ts.URL + "/api/websites/" + s.site.ID + "/visitors?distinctId=visitor-http&" + rng

	status, _, body := doClientJSON(t, client, http.MethodGet, url, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET visitors = %d, body %s", status, body)
	}
	var profile struct {
		DistinctID    string `json:"distinctId"`
		SessionTotal  int64  `json:"sessionTotal"`
		TimelineTotal int64  `json:"timelineTotal"`
		Totals        struct {
			Sessions  int64 `json:"sessions"`
			Pageviews int64 `json:"pageviews"`
			Events    int64 `json:"events"`
		} `json:"totals"`
		Sessions []struct {
			ID string `json:"id"`
		} `json:"sessions"`
		Timeline []struct {
			URLPath string `json:"urlPath"`
		} `json:"timeline"`
	}
	if err := json.Unmarshal(body, &profile); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if profile.DistinctID != "visitor-http" || profile.Totals.Sessions != 2 || profile.Totals.Pageviews != 2 || profile.Totals.Events != 1 {
		t.Fatalf("profile totals = %+v", profile)
	}
	if len(profile.Sessions) != 2 || profile.Sessions[0].ID != "vis2" || len(profile.Timeline) != 3 || profile.Timeline[0].URLPath != "/pricing" {
		t.Fatalf("profile lists = %+v", profile)
	}

	status, _, _ = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/"+s.site.ID+"/visitors?"+rng, nil, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("missing distinctId = %d, want 400", status)
	}
	for _, extra := range []string{"page=abc", "pageSize=abc", "timelinePage=abc", "timelinePageSize=abc"} {
		status, _, _ = doClientJSON(t, client, http.MethodGet, url+"&"+extra, nil, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("GET visitors&%s = %d, want 400", extra, status)
		}
	}
	if status, _, _ := doClientJSON(t, client, http.MethodGet, url, nil, nil); status != http.StatusOK {
		t.Fatalf("authenticated visitor profile = %d", status)
	}
	if status, _, _ := doClientJSON(t, http.DefaultClient, http.MethodGet, url, nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated visitors = %d, want 401", status)
	}
}
