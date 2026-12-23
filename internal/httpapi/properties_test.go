package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestEventPropertiesHTTP(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now().Truncate(time.Second)
	if err := s.st.WriteBatch(context.Background(),
		[]store.Session{{ID: "prop-s1", WebsiteID: s.site.ID, Browser: "Chrome", CreatedAt: base.Unix()}},
		[]store.Event{{
			WebsiteID: s.site.ID, SessionID: "prop-s1", VisitID: "prop-v1",
			CreatedAt: base.Add(-time.Minute).Unix(), EventType: 2, EventName: "signup",
			URLPath: "/signup", Props: `{"plan":"pro"}`,
		}},
	); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	rng := queryRange(base.Add(-time.Hour), base.Add(time.Minute))

	status, _, body := doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/properties?event=signup&"+rng, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("properties = %d, body = %s", status, body)
	}
	var payload struct {
		Event string `json:"event"`
		Keys  []struct {
			Key    string `json:"key"`
			Count  int64  `json:"count"`
			Values []struct {
				Value string `json:"value"`
				Count int64  `json:"count"`
			} `json:"values"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode properties: %v", err)
	}
	if payload.Event != "signup" || len(payload.Keys) != 1 || payload.Keys[0].Key != "plan" || len(payload.Keys[0].Values) != 1 || payload.Keys[0].Values[0].Value != "pro" {
		t.Fatalf("properties payload = %+v", payload)
	}

	status, _, body = doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/events?"+rng+"&filter="+url.QueryEscape("prop.plan:eq:pro"), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("events prop filter = %d, body = %s", status, body)
	}
	var events struct {
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(body, &events); err != nil || events.Total != 1 {
		t.Fatalf("filtered events = %+v, %v (body %s)", events, err, body)
	}

	status, _, _ = doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/properties?"+rng, nil, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("properties without event = %d, want 400", status)
	}
	status, _, _ = doClientJSON(t, client, http.MethodGet,
		s.ts.URL+"/api/websites/"+s.site.ID+"/events?"+rng+"&filter="+url.QueryEscape("prop.plan';DROP:eq:x"), nil, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("malformed prop filter = %d, want 400", status)
	}
}
