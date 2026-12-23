package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

type vitalsStatPayload struct {
	P75     *float64 `json:"p75"`
	Samples int64    `json:"samples"`
	Rating  *string  `json:"rating"`
}

type vitalsMetricsPayload struct {
	LCP  vitalsStatPayload `json:"lcp"`
	INP  vitalsStatPayload `json:"inp"`
	CLS  vitalsStatPayload `json:"cls"`
	FCP  vitalsStatPayload `json:"fcp"`
	TTFB vitalsStatPayload `json:"ttfb"`
}

type vitalsGroupPayload struct {
	Value   string               `json:"value"`
	Samples int64                `json:"samples"`
	Metrics vitalsMetricsPayload `json:"metrics"`
}

type vitalsPayload struct {
	Range struct {
		StartAt  int64  `json:"startAt"`
		EndAt    int64  `json:"endAt"`
		Unit     string `json:"unit"`
		Timezone string `json:"timezone"`
	} `json:"range"`
	Overall  vitalsMetricsPayload `json:"overall"`
	Pages    []vitalsGroupPayload `json:"pages"`
	Devices  []vitalsGroupPayload `json:"devices"`
	Browsers []vitalsGroupPayload `json:"browsers"`
}

func decodeVitals(t *testing.T, body []byte) vitalsPayload {
	t.Helper()
	var payload vitalsPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode vitals: %v (body: %s)", err, body)
	}
	return payload
}

func findVitalsGroup(t *testing.T, groups []vitalsGroupPayload, value string) vitalsGroupPayload {
	t.Helper()
	for _, group := range groups {
		if group.Value == value {
			return group
		}
	}
	t.Fatalf("group %q not found in %+v", value, groups)
	return vitalsGroupPayload{}
}

func vitalsGroupValues(groups []vitalsGroupPayload) []string {
	values := make([]string, len(groups))
	for i, group := range groups {
		values[i] = group.Value
	}
	return values
}

func assertVitalsStat(t *testing.T, label string, got vitalsStatPayload, samples int64, p75 float64, rating string) {
	t.Helper()
	if got.Samples != samples {
		t.Errorf("%s samples = %d, want %d", label, got.Samples, samples)
	}
	if samples == 0 {
		if got.P75 != nil || got.Rating != nil {
			t.Errorf("%s = %+v, want null p75/rating", label, got)
		}
		return
	}
	if got.P75 == nil || *got.P75 != p75 {
		t.Errorf("%s p75 = %v, want %v", label, got.P75, p75)
	}
	if got.Rating == nil || *got.Rating != rating {
		t.Errorf("%s rating = %v, want %s", label, got.Rating, rating)
	}
}

// seedVitalsFixture writes six performance events on "/": four from Chrome
// desktop and two from Safari mobile. LCP has six samples and INP three.
func (s *testServer) seedVitalsFixture(t *testing.T, base time.Time) {
	t.Helper()

	sessions := []store.Session{
		{ID: "v-s1", WebsiteID: s.site.ID, Browser: "Chrome", OS: "Windows", Device: "desktop", CreatedAt: base.Add(-4 * time.Hour).Unix()},
		{ID: "v-s2", WebsiteID: s.site.ID, Browser: "Safari", OS: "iOS", Device: "mobile", CreatedAt: base.Add(-4 * time.Hour).Unix()},
	}
	lcp := []float64{1000, 1500, 2000, 2200, 2400, 2600}
	inp := []float64{100, 150, 250}
	events := make([]store.Event, 0, len(lcp))
	for i, value := range lcp {
		event := store.Event{
			WebsiteID: s.site.ID,
			SessionID: "v-s2",
			VisitID:   "v-visit-2",
			CreatedAt: base.Add(-time.Duration(6-i) * 10 * time.Minute).Unix(),
			EventType: store.EventTypePerformance,
			URLPath:   "/",
		}
		if i < 4 {
			event.SessionID = "v-s1"
			event.VisitID = "v-visit-1"
		}
		lcpValue := value
		event.LCP = &lcpValue
		if i < len(inp) {
			inpValue := inp[i]
			event.INP = &inpValue
		}
		events = append(events, event)
	}
	if err := s.st.WriteBatch(context.Background(), sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

func TestVitalsEndpointAuthAndValidation(t *testing.T) {
	s := newTestServer(t)
	base := time.Now().Truncate(time.Hour)
	s.seedVitalsFixture(t, base)
	rng := queryRange(base.Add(-2*time.Hour), base.Add(time.Minute))

	// Unauthenticated requests are rejected before touching the store.
	status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/websites/"+s.site.ID+"/vitals?"+rng, nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated vitals = %d, want 401", status)
	}

	client := s.login(t)
	cases := []struct {
		path string
		want int
	}{
		{"/api/websites/" + s.site.ID + "/vitals?" + rng + "&limit=abc", http.StatusBadRequest},
		{"/api/websites/" + s.site.ID + "/vitals?" + rng + "&minSamples=abc", http.StatusBadRequest},
		{"/api/websites/" + s.site.ID + "/vitals?" + rng + "&filter=entry:eq:/", http.StatusBadRequest},
		{"/api/websites/" + s.site.ID + "/vitals?startAt=2&endAt=1", http.StatusBadRequest},
		{"/api/websites/does-not-exist/vitals?" + rng, http.StatusNotFound},
	}
	for _, tc := range cases {
		status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+tc.path, nil, nil)
		if status != tc.want {
			t.Errorf("GET %s = %d, want %d (%s)", tc.path, status, tc.want, body)
		}
	}
}

func TestVitalsEndpointShape(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now().Truncate(time.Hour)
	s.seedVitalsFixture(t, base)
	start := base.Add(-2 * time.Hour)
	end := base.Add(time.Minute)
	rng := queryRange(start, end)

	get := func(query string) (int, []byte) {
		status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites/"+s.site.ID+"/vitals?"+query, nil, nil)
		return status, body
	}

	status, body := get(rng)
	if status != http.StatusOK {
		t.Fatalf("vitals = %d, body = %s", status, body)
	}
	payload := decodeVitals(t, body)

	if payload.Range.StartAt != start.UnixMilli() || payload.Range.EndAt != end.UnixMilli() {
		t.Errorf("range = %+v, want %d..%d", payload.Range, start.UnixMilli(), end.UnixMilli())
	}
	if payload.Range.Timezone != "UTC" || payload.Range.Unit != "hour" {
		t.Errorf("range unit/timezone = %q/%q", payload.Range.Unit, payload.Range.Timezone)
	}

	assertVitalsStat(t, "overall lcp", payload.Overall.LCP, 6, 2400, "good")
	assertVitalsStat(t, "overall inp", payload.Overall.INP, 3, 250, "needs-improvement")
	assertVitalsStat(t, "overall cls", payload.Overall.CLS, 0, 0, "")
	assertVitalsStat(t, "overall fcp", payload.Overall.FCP, 0, 0, "")
	assertVitalsStat(t, "overall ttfb", payload.Overall.TTFB, 0, 0, "")

	if got := vitalsGroupValues(payload.Pages); len(got) != 1 || got[0] != "/" {
		t.Fatalf("pages = %v, want [/]", got)
	}
	page := payload.Pages[0]
	if page.Samples != 6 {
		t.Errorf("page samples = %d, want 6", page.Samples)
	}
	assertVitalsStat(t, "page lcp", page.Metrics.LCP, 6, 2400, "good")
	assertVitalsStat(t, "page inp", page.Metrics.INP, 3, 250, "needs-improvement")

	if got := vitalsGroupValues(payload.Devices); len(got) != 2 || got[0] != "desktop" || got[1] != "mobile" {
		t.Fatalf("devices = %v, want [desktop mobile]", got)
	}
	desktop := findVitalsGroup(t, payload.Devices, "desktop")
	if desktop.Samples != 4 {
		t.Errorf("desktop samples = %d, want 4", desktop.Samples)
	}
	assertVitalsStat(t, "desktop lcp", desktop.Metrics.LCP, 4, 2000, "good")
	assertVitalsStat(t, "desktop inp", desktop.Metrics.INP, 3, 250, "needs-improvement")
	mobile := findVitalsGroup(t, payload.Devices, "mobile")
	if mobile.Samples != 2 {
		t.Errorf("mobile samples = %d, want 2", mobile.Samples)
	}
	assertVitalsStat(t, "mobile lcp", mobile.Metrics.LCP, 2, 2600, "needs-improvement")
	assertVitalsStat(t, "mobile inp", mobile.Metrics.INP, 0, 0, "")

	if got := vitalsGroupValues(payload.Browsers); len(got) != 2 || got[0] != "Chrome" || got[1] != "Safari" {
		t.Fatalf("browsers = %v, want [Chrome Safari]", got)
	}
	chrome := findVitalsGroup(t, payload.Browsers, "Chrome")
	assertVitalsStat(t, "Chrome lcp", chrome.Metrics.LCP, 4, 2000, "good")
	safari := findVitalsGroup(t, payload.Browsers, "Safari")
	assertVitalsStat(t, "Safari lcp", safari.Metrics.LCP, 2, 2600, "needs-improvement")

	// minSamples only filters the page breakdown; overall and the other
	// dimensions still cover the whole range.
	status, body = get(rng + "&minSamples=7")
	if status != http.StatusOK {
		t.Fatalf("vitals minSamples=7 = %d, body = %s", status, body)
	}
	payload = decodeVitals(t, body)
	if len(payload.Pages) != 0 {
		t.Errorf("minSamples=7 pages = %v, want none", vitalsGroupValues(payload.Pages))
	}
	assertVitalsStat(t, "overall lcp minSamples", payload.Overall.LCP, 6, 2400, "good")
	if len(payload.Devices) != 2 {
		t.Errorf("minSamples=7 devices = %v, want both", vitalsGroupValues(payload.Devices))
	}

	// Filters narrow every breakdown consistently.
	status, body = get(rng + "&filter=browser:eq:Safari&minSamples=1")
	if status != http.StatusOK {
		t.Fatalf("filtered vitals = %d, body = %s", status, body)
	}
	payload = decodeVitals(t, body)
	assertVitalsStat(t, "filtered lcp", payload.Overall.LCP, 2, 2600, "needs-improvement")
	if got := vitalsGroupValues(payload.Pages); len(got) != 1 || got[0] != "/" {
		t.Errorf("filtered pages = %v, want [/]", got)
	}
	if got := vitalsGroupValues(payload.Devices); len(got) != 1 || got[0] != "mobile" {
		t.Errorf("filtered devices = %v, want [mobile]", got)
	}
	if got := vitalsGroupValues(payload.Browsers); len(got) != 1 || got[0] != "Safari" {
		t.Errorf("filtered browsers = %v, want [Safari]", got)
	}

	// An empty result keeps the fixed shapes and null stats.
	status, body = get(rng + "&search=no-such-page")
	if status != http.StatusOK {
		t.Fatalf("empty vitals = %d, body = %s", status, body)
	}
	payload = decodeVitals(t, body)
	assertVitalsStat(t, "empty lcp", payload.Overall.LCP, 0, 0, "")
	if len(payload.Pages) != 0 || len(payload.Devices) != 0 || len(payload.Browsers) != 0 {
		t.Errorf("empty groups = %v / %v / %v", payload.Pages, payload.Devices, payload.Browsers)
	}
	for _, want := range []string{"\"pages\":[]", "\"p75\":null", "\"rating\":null"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("empty vitals missing %s: %s", want, body)
		}
	}
}

func TestVitalsEndpointCache(t *testing.T) {
	s := newTestServer(t)
	client := s.login(t)
	base := time.Now().Truncate(time.Hour)
	s.seedVitalsFixture(t, base)
	rng := queryRange(base.Add(-2*time.Hour), base.Add(time.Minute))
	path := "/api/websites/" + s.site.ID + "/vitals?" + rng + "&minSamples=1"

	get := func() vitalsPayload {
		t.Helper()
		status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+path, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("vitals = %d, body = %s", status, body)
		}
		return decodeVitals(t, body)
	}

	first := get()
	assertVitalsStat(t, "initial lcp", first.Overall.LCP, 6, 2400, "good")

	// The 30 s response cache serves the old payload even after a new event.
	extra := store.Event{
		WebsiteID: s.site.ID,
		SessionID: "v-s1",
		VisitID:   "v-visit-1",
		CreatedAt: base.Add(-5 * time.Minute).Unix(),
		EventType: store.EventTypePerformance,
		URLPath:   "/new",
	}
	lcp := 2800.0
	extra.LCP = &lcp
	if err := s.st.WriteBatch(context.Background(), nil, []store.Event{extra}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	cached := get()
	assertVitalsStat(t, "cached lcp", cached.Overall.LCP, 6, 2400, "good")
	if got := vitalsGroupValues(cached.Pages); len(got) != 1 || got[0] != "/" {
		t.Errorf("cached pages = %v, want [/]", got)
	}

	// A different query string is a fresh cache key and sees the new event.
	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+path+"&limit=5", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("fresh vitals = %d, body = %s", status, body)
	}
	fresh := decodeVitals(t, body)
	assertVitalsStat(t, "fresh lcp", fresh.Overall.LCP, 7, 2600, "needs-improvement")
	if got := vitalsGroupValues(fresh.Pages); len(got) != 2 || got[0] != "/" || got[1] != "/new" {
		t.Errorf("fresh pages = %v, want [/ /new]", got)
	}
}
