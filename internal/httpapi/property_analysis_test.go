package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestPropertyAnalysisHTTP(t *testing.T) {
	s := newTestServer(t)
	base := time.Now().Truncate(time.Hour)
	s.seedDashboard(t, base)
	sessions := []store.Session{
		{ID: "pa1", WebsiteID: s.site.ID, CreatedAt: base.Add(-50 * time.Minute).Unix()},
		{ID: "pa2", WebsiteID: s.site.ID, CreatedAt: base.Add(-40 * time.Minute).Unix()},
	}
	events := []store.Event{
		{WebsiteID: s.site.ID, SessionID: "pa1", VisitID: "pav1", CreatedAt: base.Add(-50 * time.Minute).Unix(), EventType: 2, URLPath: "/", EventName: "purchase", Props: `{"plan":"pro","amount":10}`},
		{WebsiteID: s.site.ID, SessionID: "pa1", VisitID: "pav1", CreatedAt: base.Add(-49 * time.Minute).Unix(), EventType: 2, URLPath: "/", EventName: "purchase", Props: `{"plan":"pro","amount":20}`},
		{WebsiteID: s.site.ID, SessionID: "pa2", VisitID: "pav2", CreatedAt: base.Add(-40 * time.Minute).Unix(), EventType: 2, URLPath: "/", EventName: "purchase", Props: `{"plan":"free","amount":5.5}`},
	}
	if err := s.st.WriteBatch(t.Context(), sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	client := s.login(t)
	rng := queryRange(base.Add(-24*time.Hour), base.Add(time.Minute))
	baseURL := s.ts.URL + "/api/websites/" + s.site.ID + "/properties/analysis?" + rng

	status, _, body := doClientJSON(t, client, http.MethodGet,
		baseURL+"&event=purchase&key=plan&limit=1", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET property analysis = %d, body %s", status, body)
	}
	var analysis struct {
		Event    string `json:"event"`
		Key      string `json:"key"`
		Count    int64  `json:"count"`
		Visitors int64  `json:"visitors"`
		Type     string `json:"type"`
		Values   []struct {
			Value string `json:"value"`
			Count int64  `json:"count"`
		} `json:"values"`
		Other struct {
			Count    int64 `json:"count"`
			Visitors int64 `json:"visitors"`
		} `json:"other"`
		Series []struct {
			T     int64 `json:"t"`
			Count int64 `json:"count"`
		} `json:"series"`
		Unit string `json:"unit"`
	}
	if err := json.Unmarshal(body, &analysis); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if analysis.Event != "purchase" || analysis.Key != "plan" || analysis.Count != 3 || analysis.Visitors != 2 || analysis.Type != "string" {
		t.Fatalf("analysis header = %+v", analysis)
	}
	if len(analysis.Values) != 1 || analysis.Values[0].Value != "pro" || analysis.Values[0].Count != 2 {
		t.Fatalf("values = %+v", analysis.Values)
	}
	if analysis.Other.Count != 1 || analysis.Other.Visitors != 1 {
		t.Fatalf("other = %+v", analysis.Other)
	}
	if len(analysis.Series) == 0 || analysis.Unit == "" {
		t.Fatalf("series/unit = %v/%q", analysis.Series, analysis.Unit)
	}

	// Filters and match are forwarded like every other analytics endpoint.
	status, _, body = doClientJSON(t, client, http.MethodGet,
		baseURL+"&event=purchase&key=plan&"+url.Values{"filter": []string{"prop.plan:eq:pro"}}.Encode(), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered analysis = %d, body %s", status, body)
	}
	analysis = struct {
		Event    string `json:"event"`
		Key      string `json:"key"`
		Count    int64  `json:"count"`
		Visitors int64  `json:"visitors"`
		Type     string `json:"type"`
		Values   []struct {
			Value string `json:"value"`
			Count int64  `json:"count"`
		} `json:"values"`
		Other struct {
			Count    int64 `json:"count"`
			Visitors int64 `json:"visitors"`
		} `json:"other"`
		Series []struct {
			T     int64 `json:"t"`
			Count int64 `json:"count"`
		} `json:"series"`
		Unit string `json:"unit"`
	}{}
	if err := json.Unmarshal(body, &analysis); err != nil {
		t.Fatalf("decode filtered: %v", err)
	}
	if analysis.Count != 2 || analysis.Visitors != 1 || len(analysis.Values) != 1 || analysis.Values[0].Value != "pro" {
		t.Fatalf("filtered analysis = %+v", analysis)
	}

	// Numeric summaries are emitted only when numeric samples exist.
	status, _, body = doClientJSON(t, client, http.MethodGet,
		baseURL+"&event=purchase&key=amount", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("numeric analysis = %d, body %s", status, body)
	}
	var numeric struct {
		Type    string `json:"type"`
		Numeric *struct {
			Min     float64 `json:"min"`
			Max     float64 `json:"max"`
			Samples int64   `json:"samples"`
		} `json:"numeric"`
	}
	if err := json.Unmarshal(body, &numeric); err != nil {
		t.Fatalf("decode numeric: %v", err)
	}
	if numeric.Type != "number" || numeric.Numeric == nil || numeric.Numeric.Min != 5.5 || numeric.Numeric.Max != 20 || numeric.Numeric.Samples != 3 {
		t.Fatalf("numeric = %+v", numeric)
	}

	bad := []string{
		baseURL + "&key=plan",
		baseURL + "&event=purchase",
		baseURL + "&event=purchase&key=" + strings.Repeat("k", 256),
		baseURL + "&event=purchase&key=plan&limit=abc",
	}
	for _, target := range bad {
		if status, _, _ := doClientJSON(t, client, http.MethodGet, target, nil, nil); status != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400", target, status)
		}
	}
}
