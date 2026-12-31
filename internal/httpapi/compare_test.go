package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestCompareModesHTTP(t *testing.T) {
	s := newTestServer(t)
	base := time.Now()
	s.seedDashboard(t, base)
	client := s.login(t)
	rng := queryRange(base.Add(-24*time.Hour), base.Add(time.Minute))

	for _, path := range []string{"/stats", "/pageviews", "/overview"} {
		for _, mode := range []string{"prev", "yoy"} {
			status, _, body := doClientJSON(t, client, http.MethodGet,
				s.ts.URL+"/api/websites/"+s.site.ID+path+"?"+rng+"&unit=hour&compare="+mode, nil, nil)
			if status != http.StatusOK {
				t.Fatalf("GET %s compare=%s = %d, body %s", path, mode, status, body)
			}
		}
		status, _, body := doClientJSON(t, client, http.MethodGet,
			s.ts.URL+"/api/websites/"+s.site.ID+path+"?"+rng+"&unit=hour&compare=bogus", nil, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("GET %s compare=bogus = %d, want 400 (body %s)", path, status, body)
		}
	}

	created := s.createShare(t, client, map[string]any{
		"name":    "Year compare",
		"filters": []string{"path:eq:/"},
	})
	status, _, body := getPublicShare(t, s, created.Token, "/stats", shareRange(base, "compare=yoy"), nil)
	if status != http.StatusOK {
		t.Fatalf("public compare=yoy = %d, body %s", status, body)
	}
	var stats struct {
		Comparison      *json.RawMessage `json:"comparison"`
		ComparisonRange *json.RawMessage `json:"comparisonRange"`
	}
	if err := json.Unmarshal(body, &stats); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if stats.Comparison == nil || stats.ComparisonRange == nil {
		t.Fatalf("yoy comparison fields missing: %s", body)
	}
}
