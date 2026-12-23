package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Motues/trickle/internal/store"
)

func TestWebsiteRecycleBinHTTP(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	ctx := context.Background()
	if err := s.st.WriteBatch(ctx,
		[]store.Session{{ID: "trash-s1", WebsiteID: s.site.ID, CreatedAt: 10}},
		[]store.Event{{WebsiteID: s.site.ID, SessionID: "trash-s1", VisitID: "v1", URLPath: "/", CreatedAt: 10}},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	status, _, body := doClientJSON(t, client, http.MethodDelete, s.ts.URL+"/api/websites/"+s.site.ID, nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("soft delete = %d, body = %s", status, body)
	}
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/deleted", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list deleted = %d, body = %s", status, body)
	}
	var deleted deletedWebsitesResponse
	if err := json.Unmarshal(body, &deleted); err != nil {
		t.Fatalf("decode deleted: %v", err)
	}
	if len(deleted.Data) != 1 || deleted.Data[0].ID != s.site.ID || deleted.Data[0].DeletedAt == nil {
		t.Fatalf("deleted websites = %+v", deleted.Data)
	}

	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/websites/"+s.site.ID+"/restore", nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("restore = %d, body = %s", status, body)
	}
	var restored store.Website
	if err := json.Unmarshal(body, &restored); err != nil {
		t.Fatalf("decode restored: %v", err)
	}
	if restored.ID != s.site.ID || restored.DeletedAt != nil {
		t.Fatalf("restored = %+v", restored)
	}
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(body), s.site.ID) {
		t.Fatalf("live list after restore = %d, body = %s", status, body)
	}

	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/websites/"+s.site.ID+"/purge", nil, csrf())
	if status != http.StatusNotFound {
		t.Fatalf("purge live = %d, body = %s; want 404", status, body)
	}
	status, _, body = doClientJSON(t, client, http.MethodDelete, s.ts.URL+"/api/websites/"+s.site.ID, nil, csrf())
	if status != http.StatusNoContent {
		t.Fatalf("second soft delete = %d, body = %s", status, body)
	}
	status, _, body = doClientJSON(t, client, http.MethodPost, s.ts.URL+"/api/websites/"+s.site.ID+"/purge", nil, csrf())
	if status != http.StatusOK {
		t.Fatalf("purge = %d, body = %s", status, body)
	}
	var result store.PurgeResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatalf("decode purge result: %v", err)
	}
	if result.EventsDeleted != 1 || result.SessionsDeleted != 1 {
		t.Fatalf("purge result = %+v", result)
	}
	status, _, body = doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/deleted", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("deleted list after purge = %d, body = %s", status, body)
	}
	if strings.Contains(string(body), s.site.ID) {
		t.Fatalf("purged site still in deleted list: %s", body)
	}
	status, _, _ = doJSON(t, http.MethodGet, s.ts.URL+"/api/websites/deleted", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("deleted list without login = %d, want 401", status)
	}
}
