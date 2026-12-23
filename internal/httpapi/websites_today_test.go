package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestListWebsitesTodayStats(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)

	now := time.Now().Unix()
	ctx := context.Background()
	other, err := s.st.CreateWebsite(ctx, "Other", "", "Asia/Shanghai")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if err := s.st.WriteBatch(ctx,
		[]store.Session{
			{ID: "today-s1", WebsiteID: s.site.ID, CreatedAt: now},
			{ID: "today-s2", WebsiteID: other.ID, CreatedAt: now},
		},
		[]store.Event{
			{WebsiteID: s.site.ID, SessionID: "today-s1", VisitID: "v1", CreatedAt: now, EventType: 1, URLPath: "/"},
			{WebsiteID: other.ID, SessionID: "today-s2", VisitID: "v1", CreatedAt: now, EventType: 1, URLPath: "/"},
			{WebsiteID: other.ID, SessionID: "today-s2", VisitID: "v1", CreatedAt: now, EventType: 1, URLPath: "/pricing"},
		},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", status, body)
	}
	var list websiteListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	got := map[string]websiteSummary{}
	for _, item := range list.Data {
		got[item.ID] = item
	}
	if got[s.site.ID].Pageviews != 1 || got[s.site.ID].Visitors != 1 {
		t.Errorf("main site summary = %+v", got[s.site.ID])
	}
	if got[other.ID].Pageviews != 2 || got[other.ID].Visitors != 1 {
		t.Errorf("other site summary = %+v", got[other.ID])
	}
}
