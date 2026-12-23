package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/store"
)

type badgeSVGInfo struct {
	width     string
	height    string
	role      string
	ariaLabel string
	title     string
	texts     []string
}

// parseBadgeSVG decodes the badge strictly as XML and collects the rendered
// text nodes so tests never rely on fragile substring matching inside markup.
func parseBadgeSVG(t *testing.T, body []byte) badgeSVGInfo {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(body))
	var (
		info    badgeSVGInfo
		stack   []string
		current strings.Builder
		inText  bool
		sawRoot bool
	)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("badge is not valid XML: %v\n%s", err, body)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			stack = append(stack, el.Name.Local)
			switch el.Name.Local {
			case "svg":
				if sawRoot || len(stack) != 1 {
					t.Fatalf("svg is not the single root element: %s", body)
				}
				sawRoot = true
				for _, attr := range el.Attr {
					switch attr.Name.Local {
					case "width":
						info.width = attr.Value
					case "height":
						info.height = attr.Value
					case "role":
						info.role = attr.Value
					case "aria-label":
						info.ariaLabel = attr.Value
					}
				}
			case "text":
				inText = true
				current.Reset()
			}
		case xml.CharData:
			if inText {
				current.Write(el)
			}
			if len(stack) > 0 && stack[len(stack)-1] == "title" {
				info.title += string(el)
			}
		case xml.EndElement:
			if el.Name.Local == "text" && inText {
				info.texts = append(info.texts, strings.TrimSpace(current.String()))
				inText = false
			}
			if len(stack) == 0 {
				t.Fatalf("unbalanced XML in badge: %s", body)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if !sawRoot {
		t.Fatalf("badge has no svg root: %s", body)
	}
	return info
}

func fixedClockServer(t *testing.T, fixed time.Time) *testServer {
	t.Helper()
	s := newTestServer(t)
	s.srv.analytics = analytics.New(s.st, analytics.Options{
		Now:    func() time.Time { return fixed },
		Logger: quietLogger(),
	})
	return s
}

func seedBadgeEvents(t *testing.T, st *store.Store, siteID string, events []store.Event) {
	t.Helper()
	seen := make(map[string]bool)
	sessions := make([]store.Session, 0, len(events))
	for _, ev := range events {
		if seen[ev.SessionID] {
			continue
		}
		seen[ev.SessionID] = true
		sessions = append(sessions, store.Session{
			ID:        ev.SessionID,
			WebsiteID: siteID,
			Browser:   "Chrome",
			OS:        "Linux",
			Device:    "desktop",
			CreatedAt: ev.CreatedAt,
		})
	}
	if err := st.WriteBatch(context.Background(), sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
}

func badgeFor(t *testing.T, s *testServer, siteID, token string, params url.Values) (int, http.Header, []byte) {
	t.Helper()
	q := url.Values{}
	for k, values := range params {
		for _, v := range values {
			q.Add(k, v)
		}
	}
	q.Set("token", token)
	status, header, body := doJSON(t, http.MethodGet, s.ts.URL+"/badge/"+siteID+".svg?"+q.Encode(), nil, nil)
	return status, header, body
}

func TestBadgeValuesMatchAnalytics(t *testing.T) {
	fixed := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s := fixedClockServer(t, fixed)
	client := s.login(t)
	token := createTokenHTTP(t, s, client, map[string]any{"name": "Badge values"})

	day := 24 * time.Hour
	dayEvent := func(id string, at time.Time, path string) store.Event {
		return store.Event{
			WebsiteID: s.site.ID, SessionID: id, VisitID: id + "-v",
			CreatedAt: at.Unix(), EventType: 1, URLPath: path,
		}
	}
	events := []store.Event{
		dayEvent("s0", fixed, "/a"),
		dayEvent("s0", fixed, "/b"),
		dayEvent("s1", fixed.Add(-2*time.Hour), "/c"),
		dayEvent("s2", fixed.Add(-2*day), "/d"),
		dayEvent("s3", fixed.Add(-10*day), "/e"),
		dayEvent("s4", fixed.Add(-40*day), "/f"),
	}
	seedBadgeEvents(t, s.st, s.site.ID, events)

	type expect struct {
		period    string
		pageviews int64
		visitors  int64
	}
	periods := []expect{
		{"today", 3, 2},
		{"24h", 3, 2},
		{"7d", 4, 3},
		{"30d", 5, 4},
	}

	ctx := context.Background()
	svc := s.srv.analytics
	rollingStart := func(period string) (int64, int64) {
		duration := map[string]time.Duration{"24h": day, "7d": 7 * day, "30d": 30 * day}[period]
		end := fixed.Unix() + 1
		return end - int64(duration/time.Second), end
	}

	for _, tc := range periods {
		// Compute the expected totals through the same analytics service the
		// dashboard uses, in addition to the hand-checked numbers.
		var (
			wantPV, wantV int64
			svcErr        error
		)
		if tc.period == "today" {
			var totals analytics.Totals
			totals, svcErr = svc.Today(ctx, s.site)
			wantPV, wantV = totals.Pageviews, totals.Visitors
		} else {
			start, end := rollingStart(tc.period)
			var stats *analytics.Stats
			stats, svcErr = svc.Stats(ctx, analytics.Query{
				WebsiteID: s.site.ID, Start: start, End: end, Loc: time.UTC,
			}, false)
			if svcErr == nil {
				wantPV, wantV = stats.Pageviews, stats.Visitors
			}
		}
		if svcErr != nil {
			t.Fatalf("analytics %s: %v", tc.period, svcErr)
		}
		if wantPV != tc.pageviews || wantV != tc.visitors {
			t.Fatalf("%s service totals = (%d, %d), want (%d, %d)", tc.period, wantPV, wantV, tc.pageviews, tc.visitors)
		}

		for _, metric := range []struct {
			name  string
			label string
			want  int64
		}{
			{"pageviews", "Pageviews", tc.pageviews},
			{"visitors", "Visitors", tc.visitors},
		} {
			status, header, body := badgeFor(t, s, s.site.ID, token.Token, url.Values{
				"metric": {metric.name},
				"period": {tc.period},
			})
			if status != http.StatusOK {
				t.Fatalf("badge %s/%s = %d, want 200 (%s)", tc.period, metric.name, status, body)
			}
			if got := header.Get("Content-Type"); got != "image/svg+xml; charset=utf-8" {
				t.Errorf("badge content-type = %q", got)
			}
			if got := header.Get("Cache-Control"); got != "public, max-age=60" {
				t.Errorf("badge cache-control = %q, want public, max-age=60", got)
			}
			if got := header.Get("Vary"); !strings.Contains(got, "Authorization") {
				t.Errorf("badge Vary = %q, want Authorization", got)
			}
			info := parseBadgeSVG(t, body)
			if info.role != "img" || info.width == "" || info.height != "20" {
				t.Errorf("badge svg attributes = %+v", info)
			}
			wantText := strconv.FormatInt(metric.want, 10)
			if len(info.texts) != 2 || info.texts[0] != metric.label || info.texts[1] != wantText {
				t.Errorf("%s/%s texts = %v, want [%s %s]", tc.period, metric.name, info.texts, metric.label, wantText)
			}
			if info.title != metric.label+": "+wantText {
				t.Errorf("%s/%s title = %q", tc.period, metric.name, info.title)
			}
			if info.ariaLabel != metric.label+": "+wantText {
				t.Errorf("%s/%s aria-label = %q", tc.period, metric.name, info.ariaLabel)
			}
		}

		// The overview endpoint (Stats) reports the same pageviews for the
		// equivalent range. endAt is the inclusive millisecond end, hence -1.
		if tc.period != "today" {
			start, end := rollingStart(tc.period)
			path := fmt.Sprintf("%s/api/websites/%s/stats?startAt=%d&endAt=%d",
				s.ts.URL, s.site.ID, start*1000, end*1000-1)
			status, _, body := doClientJSON(t, client, http.MethodGet, path, nil, nil)
			if status != http.StatusOK {
				t.Fatalf("overview stats %s = %d (%s)", tc.period, status, body)
			}
			var overview struct {
				Pageviews int64 `json:"pageviews"`
				Visitors  int64 `json:"visitors"`
			}
			if err := json.Unmarshal(body, &overview); err != nil {
				t.Fatalf("decode overview stats: %v (%s)", err, body)
			}
			if overview.Pageviews != tc.pageviews || overview.Visitors != tc.visitors {
				t.Errorf("overview %s = (%d, %d), badge expected (%d, %d)",
					tc.period, overview.Pageviews, overview.Visitors, tc.pageviews, tc.visitors)
			}
		}
	}

	// The website list shows today's totals through analytics.Today, matching
	// the default badge (pageviews/today).
	status, _, body := doClientJSON(t, client, http.MethodGet, s.ts.URL+"/api/websites", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list websites = %d", status)
	}
	var list websiteListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode websites: %v", err)
	}
	if len(list.Data) != 1 || list.Data[0].Pageviews != 3 || list.Data[0].Visitors != 2 {
		t.Fatalf("website list today totals = %+v", list.Data)
	}

	// Defaults: pageviews + today with no query parameters beyond the token.
	status, _, body = doJSON(t, http.MethodGet, s.ts.URL+"/badge/"+s.site.ID+".svg?token="+token.Token, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("default badge = %d (%s)", status, body)
	}
	info := parseBadgeSVG(t, body)
	if len(info.texts) != 2 || info.texts[0] != "Pageviews" || info.texts[1] != "3" {
		t.Fatalf("default badge texts = %v", info.texts)
	}
}

func TestBadgeUsesWebsiteLocalDay(t *testing.T) {
	fixed := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s := fixedClockServer(t, fixed)
	client := s.login(t)
	ctx := context.Background()
	shanghai, err := s.st.CreateWebsite(ctx, "Shanghai", "sh.example", "Asia/Shanghai")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	token := createTokenHTTP(t, s, client, map[string]any{"name": "Local day"})

	// 2026-06-14 23:00 UTC is already 2026-06-15 07:00 in Asia/Shanghai, so it
	// belongs to Shanghai's local day but not to UTC's day. The second event is
	// inside both days.
	earlier := fixed.Add(-13 * time.Hour)
	recent := fixed.Add(-2 * time.Hour)
	for _, site := range []*store.Website{s.site, shanghai} {
		seedBadgeEvents(t, s.st, site.ID, []store.Event{
			{WebsiteID: site.ID, SessionID: "sh-early", VisitID: "sh-early-v", CreatedAt: earlier.Unix(), EventType: 1, URLPath: "/early"},
			{WebsiteID: site.ID, SessionID: "sh-recent", VisitID: "sh-recent-v", CreatedAt: recent.Unix(), EventType: 1, URLPath: "/recent"},
		})
	}

	shanghaiToday, err := s.srv.analytics.Today(ctx, shanghai)
	if err != nil {
		t.Fatalf("Today shanghai: %v", err)
	}
	utcToday, err := s.srv.analytics.Today(ctx, s.site)
	if err != nil {
		t.Fatalf("Today utc: %v", err)
	}
	if shanghaiToday.Pageviews != 2 || utcToday.Pageviews != 1 {
		t.Fatalf("today totals shanghai=%+v utc=%+v, want 2 and 1", shanghaiToday, utcToday)
	}

	status, _, body := badgeFor(t, s, shanghai.ID, token.Token, url.Values{"period": {"today"}})
	if status != http.StatusOK {
		t.Fatalf("shanghai badge = %d (%s)", status, body)
	}
	if info := parseBadgeSVG(t, body); len(info.texts) != 2 || info.texts[1] != "2" {
		t.Fatalf("shanghai badge texts = %v, want pageviews 2", info.texts)
	}
	status, _, body = badgeFor(t, s, s.site.ID, token.Token, url.Values{"period": {"today"}})
	if status != http.StatusOK {
		t.Fatalf("utc badge = %d (%s)", status, body)
	}
	if info := parseBadgeSVG(t, body); len(info.texts) != 2 || info.texts[1] != "1" {
		t.Fatalf("utc badge texts = %v, want pageviews 1", info.texts)
	}
}

func TestBadgeLabelAndParameterValidation(t *testing.T) {
	fixed := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s := fixedClockServer(t, fixed)
	client := s.login(t)
	token := createTokenHTTP(t, s, client, map[string]any{"name": "Badge params"})

	label := `Pages <b>"A&B"</b> 'now'`
	status, _, body := badgeFor(t, s, s.site.ID, token.Token, url.Values{"label": {label}})
	if status != http.StatusOK {
		t.Fatalf("custom label badge = %d, want 200 (%s)", status, body)
	}
	info := parseBadgeSVG(t, body)
	if len(info.texts) != 2 || info.texts[0] != label || info.texts[1] != "0" {
		t.Fatalf("custom label texts = %v, want [%q 0]", info.texts, label)
	}
	if info.title != label+": 0" || info.ariaLabel != label+": 0" {
		t.Fatalf("custom label title/aria = (%q, %q)", info.title, info.ariaLabel)
	}
	if strings.Contains(string(body), "<b>") || strings.Contains(string(body), "</b>") {
		t.Fatalf("label markup was not escaped: %s", body)
	}

	// Exactly 64 runes is accepted; one more is rejected.
	status, _, body = badgeFor(t, s, s.site.ID, token.Token, url.Values{"label": {strings.Repeat("x", 64)}})
	if status != http.StatusOK {
		t.Fatalf("64-rune label = %d, want 200 (%s)", status, body)
	}
	status, _, body = badgeFor(t, s, s.site.ID, token.Token, url.Values{"label": {strings.Repeat("x", 65)}})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "label is longer than 64 characters") {
		t.Fatalf("65-rune label = %d %s, want 400", status, body)
	}

	invalid := []struct {
		name   string
		params url.Values
		want   string
	}{
		{"metric", url.Values{"metric": {"views"}}, "metric must be pageviews or visitors"},
		{"period", url.Values{"period": {"1y"}}, "period must be today, 24h, 7d or 30d"},
		{"control label", url.Values{"label": {"a\nb"}}, "label contains unsupported control characters"},
		{"nul label", url.Values{"label": {"a\x00b"}}, "label contains unsupported control characters"},
	}
	for _, tc := range invalid {
		status, _, body := badgeFor(t, s, s.site.ID, token.Token, tc.params)
		if status != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400 (%s)", tc.name, status, body)
		}
		if !strings.Contains(string(body), tc.want) {
			t.Errorf("%s body = %s, want %q", tc.name, body, tc.want)
		}
	}

	// Optional parameters have no effect on authentication: an invalid token
	// still gets 401 before parameter validation.
	status, _, _ = badgeFor(t, s, s.site.ID, "bogus", url.Values{"metric": {"bad"}})
	if status != http.StatusUnauthorized {
		t.Fatalf("invalid token with bad metric = %d, want 401", status)
	}
}
