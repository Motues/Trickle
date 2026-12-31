package analytics

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func parseAggregateExportCSV(t *testing.T, raw []byte) [][]string {
	t.Helper()
	if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("aggregate export is missing the UTF-8 BOM: %q", raw)
	}
	body := strings.TrimPrefix(string(raw), "\uFEFF")
	records, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("parse aggregate export CSV: %v", err)
	}
	return records
}

func runAggregateExport(t *testing.T, svc *Service, q Query, aq AggregateExportQuery) [][]string {
	t.Helper()
	plan, err := svc.PrepareAggregateExport(context.Background(), q, aq)
	if err != nil {
		t.Fatalf("PrepareAggregateExport: %v", err)
	}
	defer plan.Close()
	var buf bytes.Buffer
	if err := plan.Stream(&buf); err != nil {
		t.Fatalf("AggregateExportPlan.Stream: %v", err)
	}
	return parseAggregateExportCSV(t, buf.Bytes())
}

// newExportDataset returns a service with the golden seed plus a second,
// initially empty website that export tests can populate freely.
func newExportDataset(t *testing.T) (*Service, *store.Store, *store.Website) {
	t.Helper()
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	site, err := d.st.CreateWebsite(context.Background(), "Export", "export.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	return d.svc, d.st, site
}

func TestAggregateExportOverviewCSV(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := d.dayQuery(10)

	rows := runAggregateExport(t, d.svc, q, AggregateExportQuery{Report: "overview", Compare: ComparePrevious})
	wantHeader := []string{"section", "key", "value", "count", "visitors", "previous", "change", "unit"}
	if len(rows) == 0 || !reflect.DeepEqual(rows[0], wantHeader) {
		t.Fatalf("header = %v, want %v", rows[0], wantHeader)
	}

	wantKPI := [][]string{
		{"kpi", "pageviews", "6", "", "", "1", "500.00", "count"},
		{"kpi", "visitors", "3", "", "", "1", "200.00", "count"},
		{"kpi", "visits", "4", "", "", "1", "300.00", "count"},
		{"kpi", "bounceRate", "0.5000", "", "", "1.0000", "-50.00", "ratio"},
		{"kpi", "avgDuration", "240.0000", "", "", "0.0000", "", "seconds"},
	}
	if len(rows) < 6 {
		t.Fatalf("rows = %d, want at least 6", len(rows))
	}
	for i, want := range wantKPI {
		if !reflect.DeepEqual(rows[i+1], want) {
			t.Errorf("KPI row %d = %v, want %v", i, rows[i+1], want)
		}
	}

	// Collect dimension rows and verify the 10 dimensions are emitted in
	// OverviewMetricTypes order, each with at most ten rows.
	order := make(map[string]int, len(OverviewMetricTypes))
	for i, typ := range OverviewMetricTypes {
		order[typ] = i
	}
	byDimension := make(map[string][][]string)
	lastOrder := -1
	for _, row := range rows[6:] {
		if row[0] != "dimension" {
			t.Fatalf("row %v has section %q, want dimension", row, row[0])
		}
		if len(row) != 8 {
			t.Fatalf("row %v has %d columns, want 8", row, len(row))
		}
		idx, ok := order[row[1]]
		if !ok {
			t.Fatalf("unexpected dimension %q", row[1])
		}
		if idx < lastOrder {
			t.Fatalf("dimension %q emitted out of order", row[1])
		}
		lastOrder = idx
		for _, col := range []int{5, 6, 7} {
			if row[col] != "" {
				t.Errorf("dimension row %v column %d should be empty", row, col)
			}
		}
		if row[3] == "" || row[4] == "" {
			t.Errorf("dimension row %v is missing count/visitors", row)
		}
		byDimension[row[1]] = append(byDimension[row[1]], row)
	}

	wantDimensionRows := map[string]int{
		"path": 5, "referrer": 3, "browser": 2, "os": 3, "device": 2,
		"country": 2, "region": 3, "city": 3, "channel": 3, "event": 2,
	}
	total := 0
	for _, typ := range OverviewMetricTypes {
		got := len(byDimension[typ])
		if got != wantDimensionRows[typ] {
			t.Errorf("dimension %q rows = %d, want %d", typ, got, wantDimensionRows[typ])
		}
		if got > overviewMetricLimit {
			t.Errorf("dimension %q has %d rows, want at most %d", typ, got, overviewMetricLimit)
		}
		total += got
	}
	if total != 28 {
		t.Errorf("total dimension rows = %d, want 28", total)
	}

	if got := byDimension["path"][0]; !reflect.DeepEqual(got, []string{"dimension", "path", "/", "2", "2", "", "", ""}) {
		t.Errorf("top path row = %v", got)
	}
	if got := byDimension["country"][0]; got[2] != "CN" || got[3] != "5" || got[4] != "2" {
		t.Errorf("top country row = %v, want CN count 5 visitors 2", got)
	}
	if got := byDimension["event"]; len(got) != 2 || got[0][2] != "newsletter" || got[1][2] != "signup" {
		t.Errorf("event rows = %v, want newsletter then signup", got)
	}

	// Without compare, previous and change stay blank.
	rowsNoCompare := runAggregateExport(t, d.svc, q, AggregateExportQuery{Report: "overview"})
	prevCol, changeCol := 5, 6
	for _, row := range rowsNoCompare[1:6] {
		if row[prevCol] != "" || row[changeCol] != "" {
			t.Errorf("KPI row without compare = %v, want blank previous/change", row)
		}
	}
	if rowsNoCompare[1][2] != "6" {
		t.Errorf("pageviews without compare = %q, want 6", rowsNoCompare[1][2])
	}

	// Year-over-year has no data for the previous year: count baselines are
	// zero (change blank) and derived baselines are unavailable (blank).
	rowsYoy := runAggregateExport(t, d.svc, q, AggregateExportQuery{Report: "overview", Compare: CompareYear})
	wantYoy := [][]string{
		{"kpi", "pageviews", "6", "", "", "0", "", "count"},
		{"kpi", "visitors", "3", "", "", "0", "", "count"},
		{"kpi", "visits", "4", "", "", "0", "", "count"},
		{"kpi", "bounceRate", "0.5000", "", "", "", "", "ratio"},
		{"kpi", "avgDuration", "240.0000", "", "", "", "", "seconds"},
	}
	for i, want := range wantYoy {
		if !reflect.DeepEqual(rowsYoy[i+1], want) {
			t.Errorf("yoy KPI row %d = %v, want %v", i, rowsYoy[i+1], want)
		}
	}
}

func TestAggregateExportOverviewTopNTen(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	sessions := make([]store.Session, 0, 14)
	events := make([]store.Event, 0, 40)
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("sC%02d", i)
		country := fmt.Sprintf("C%02d", i)
		sessions = append(sessions, store.Session{ID: id, WebsiteID: d.site.ID, Country: country, CreatedAt: at(10, 14, i)})
		events = append(events, store.Event{WebsiteID: d.site.ID, SessionID: id, VisitID: "v" + id, CreatedAt: at(10, 14, i), EventType: 1, URLPath: "/c", Hostname: "example.com"})
	}
	sessions = append(sessions, store.Session{ID: "sTop", WebsiteID: d.site.ID, Country: "US", CreatedAt: at(10, 15, 0)})
	for i := 0; i < 12; i++ {
		events = append(events, store.Event{WebsiteID: d.site.ID, SessionID: "sTop", VisitID: "vTop", CreatedAt: at(10, 15, i), EventType: 1, URLPath: fmt.Sprintf("/top/%02d", i), Hostname: "example.com"})
	}
	for i := 0; i < 3; i++ {
		events = append(events, store.Event{WebsiteID: d.site.ID, SessionID: "sTop", VisitID: "vTop", CreatedAt: at(10, 16, i), EventType: 1, URLPath: "/top/hot", Hostname: "example.com"})
	}
	if err := d.st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	rows := runAggregateExport(t, d.svc, d.dayQuery(10), AggregateExportQuery{Report: "overview"})
	byDimension := make(map[string][][]string)
	for _, row := range rows[6:] {
		byDimension[row[1]] = append(byDimension[row[1]], row)
	}

	pathRows := byDimension["path"]
	if len(pathRows) != overviewMetricLimit {
		t.Fatalf("path rows = %d, want %d", len(pathRows), overviewMetricLimit)
	}
	wantPaths := [][]string{
		{"dimension", "path", "/c", "12", "12", "", "", ""},
		{"dimension", "path", "/top/hot", "3", "1", "", "", ""},
		{"dimension", "path", "/", "2", "2", "", "", ""},
		{"dimension", "path", "/about", "1", "1", "", "", ""},
		{"dimension", "path", "/blog", "1", "1", "", "", ""},
		{"dimension", "path", "/blog/1", "1", "1", "", "", ""},
		{"dimension", "path", "/pricing", "1", "1", "", "", ""},
		{"dimension", "path", "/top/00", "1", "1", "", "", ""},
		{"dimension", "path", "/top/01", "1", "1", "", "", ""},
		{"dimension", "path", "/top/02", "1", "1", "", "", ""},
	}
	for i, want := range wantPaths {
		if !reflect.DeepEqual(pathRows[i], want) {
			t.Errorf("path row %d = %v, want %v", i, pathRows[i], want)
		}
	}

	// country is also capped at ten rows even though Overview fetches 100.
	countryRows := byDimension["country"]
	if len(countryRows) != overviewMetricLimit {
		t.Fatalf("country rows = %d, want %d", len(countryRows), overviewMetricLimit)
	}
	seenCountries := make(map[string]bool, len(countryRows))
	for _, row := range countryRows {
		seenCountries[row[2]] = true
	}
	if !seenCountries["US"] || seenCountries["C08"] || seenCountries["C09"] || seenCountries["C10"] || seenCountries["C11"] {
		t.Errorf("country top ten = %v", seenCountries)
	}
}

func TestAggregateExportOverviewEmptyData(t *testing.T) {
	svc, _, site := newExportDataset(t)
	q := Query{
		WebsiteID: site.ID,
		Start:     at(10, 0, 0),
		End:       at(11, 0, 0),
		Unit:      UnitDay,
		Loc:       time.UTC,
	}

	rows := runAggregateExport(t, svc, q, AggregateExportQuery{Report: "overview", Compare: ComparePrevious})
	if len(rows) != 6 {
		t.Fatalf("empty overview rows = %d, want header + 5 KPI rows", len(rows))
	}
	wantKPI := [][]string{
		{"kpi", "pageviews", "0", "", "", "0", "", "count"},
		{"kpi", "visitors", "0", "", "", "0", "", "count"},
		{"kpi", "visits", "0", "", "", "0", "", "count"},
		{"kpi", "bounceRate", "0.0000", "", "", "", "", "ratio"},
		{"kpi", "avgDuration", "0.0000", "", "", "", "", "seconds"},
	}
	for i, want := range wantKPI {
		if !reflect.DeepEqual(rows[i+1], want) {
			t.Errorf("empty KPI row %d = %v, want %v", i, rows[i+1], want)
		}
	}

	metricsRows := runAggregateExport(t, svc, q, AggregateExportQuery{Report: "metrics", Type: "path"})
	if len(metricsRows) != 1 || !reflect.DeepEqual(metricsRows[0], []string{"dimension", "value", "count", "visitors"}) {
		t.Fatalf("empty metrics rows = %v, want header only", metricsRows)
	}
}

func TestAggregateExportOverviewFiltersAndMatch(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))

	// browser=Chrome: totals match Stats.
	qChrome := d.dayQuery(10)
	qChrome.Filters = []Filter{{Field: "browser", Op: "eq", Value: "Chrome"}}
	rows := runAggregateExport(t, d.svc, qChrome, AggregateExportQuery{Report: "overview"})
	wantKPI := [][]string{
		{"kpi", "pageviews", "5", "", "", "", "", "count"},
		{"kpi", "visitors", "2", "", "", "", "", "count"},
		{"kpi", "visits", "3", "", "", "", "", "count"},
		{"kpi", "bounceRate", "0.3333", "", "", "", "", "ratio"},
		{"kpi", "avgDuration", "320.0000", "", "", "", "", "seconds"},
	}
	for i, want := range wantKPI {
		if !reflect.DeepEqual(rows[i+1], want) {
			t.Errorf("Chrome KPI row %d = %v, want %v", i, rows[i+1], want)
		}
	}
	for _, row := range rows[6:] {
		if row[1] == "browser" && row[2] != "Chrome" {
			t.Errorf("Chrome filter exported browser row %v", row)
		}
	}
	// Chrome includes sA (/, /about, /pricing) and sC (/blog, /blog/1); the
	// Firefox-only page view "/" from sB is excluded, but "/" still appears from sA.
	var chromePaths []string
	for _, row := range rows[6:] {
		if row[1] == "path" {
			chromePaths = append(chromePaths, row[2])
		}
	}
	if want := []string{"/", "/about", "/blog", "/blog/1", "/pricing"}; !reflect.DeepEqual(chromePaths, want) {
		t.Errorf("Chrome filter path rows = %v, want %v", chromePaths, want)
	}

	// search=blog: stats search the event fields while dimension search
	// matches the dimension value, exactly like OverviewMode.
	qSearch := d.dayQuery(10)
	qSearch.Search = "blog"
	rows = runAggregateExport(t, d.svc, qSearch, AggregateExportQuery{Report: "overview"})
	if got := rows[1]; got[2] != "2" || got[7] != "count" {
		t.Errorf("search pageviews row = %v, want value 2 with count unit", got)
	}
	var searchDims [][]string
	for _, row := range rows[6:] {
		searchDims = append(searchDims, row)
	}
	wantDims := [][]string{
		{"dimension", "path", "/blog", "1", "1", "", "", ""},
		{"dimension", "path", "/blog/1", "1", "1", "", "", ""},
	}
	if !reflect.DeepEqual(searchDims, wantDims) {
		t.Errorf("search dimension rows = %v, want %v", searchDims, wantDims)
	}

	// match=any: (path contains blog) OR (browser is Firefox).
	qAny := d.dayQuery(10)
	qAny.Match = FilterMatchAny
	qAny.Filters = []Filter{
		{Field: "path", Op: "contains", Value: "blog"},
		{Field: "browser", Op: "eq", Value: "Firefox"},
	}
	rows = runAggregateExport(t, d.svc, qAny, AggregateExportQuery{Report: "overview"})
	wantAny := [][]string{
		{"kpi", "pageviews", "3", "", "", "", "", "count"},
		{"kpi", "visitors", "2", "", "", "", "", "count"},
		{"kpi", "visits", "2", "", "", "", "", "count"},
		{"kpi", "bounceRate", "0.5000", "", "", "", "", "ratio"},
		{"kpi", "avgDuration", "300.0000", "", "", "", "", "seconds"},
	}
	for i, want := range wantAny {
		if !reflect.DeepEqual(rows[i+1], want) {
			t.Errorf("match=any KPI row %d = %v, want %v", i, rows[i+1], want)
		}
	}
	var anyPaths []string
	for _, row := range rows[6:] {
		if row[1] == "path" {
			anyPaths = append(anyPaths, row[2])
		}
	}
	if want := []string{"/", "/blog", "/blog/1"}; !reflect.DeepEqual(anyPaths, want) {
		t.Errorf("match=any path rows = %v, want %v", anyPaths, want)
	}
}

func TestAggregateExportMetricsAllRows(t *testing.T) {
	svc, st, site := newExportDataset(t)
	ctx := context.Background()

	sessions := []store.Session{
		{ID: "s1", WebsiteID: site.ID, Browser: "Chrome", OS: "Linux", Device: "desktop", Country: "CN", City: "Beijing", CreatedAt: at(10, 0, 0)},
		{ID: "s2", WebsiteID: site.ID, Browser: "Firefox", OS: "Linux", Device: "desktop", Country: "US", City: "New York", CreatedAt: at(10, 0, 0)},
	}
	events := make([]store.Event, 0, 110)
	for i := 0; i < 105; i++ {
		events = append(events, store.Event{
			WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", CreatedAt: at(10, 0, i),
			EventType: 1, URLPath: fmt.Sprintf("/p%03d", i), Hostname: "example.com",
		})
	}
	for i := 0; i < 3; i++ {
		events = append(events, store.Event{
			WebsiteID: site.ID, SessionID: "s1", VisitID: "v1", CreatedAt: at(10, 3, i),
			EventType: 1, URLPath: "/zzz", Hostname: "example.com",
		})
	}
	events = append(events, store.Event{
		WebsiteID: site.ID, SessionID: "s2", VisitID: "v2", CreatedAt: at(10, 4, 0),
		EventType: 1, URLPath: "/firefox", Hostname: "example.com",
	})
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := Query{WebsiteID: site.ID, Start: at(10, 0, 0), End: at(11, 0, 0), Unit: UnitDay, Loc: time.UTC}
	rows := runAggregateExport(t, svc, q, AggregateExportQuery{Report: "metrics", Type: "path"})
	if len(rows) != 1+107 {
		t.Fatalf("metrics rows = %d, want header + 107 (not capped at 100)", len(rows))
	}
	if !reflect.DeepEqual(rows[0], []string{"dimension", "value", "count", "visitors"}) {
		t.Fatalf("metrics header = %v", rows[0])
	}
	if !reflect.DeepEqual(rows[1], []string{"path", "/zzz", "3", "1"}) {
		t.Errorf("first metrics row = %v, want /zzz count 3", rows[1])
	}
	if !reflect.DeepEqual(rows[2], []string{"path", "/firefox", "1", "1"}) {
		t.Errorf("second metrics row = %v, want /firefox count 1", rows[2])
	}
	if !reflect.DeepEqual(rows[3], []string{"path", "/p000", "1", "1"}) {
		t.Errorf("third metrics row = %v, want /p000 count 1", rows[3])
	}
	if !reflect.DeepEqual(rows[len(rows)-1], []string{"path", "/p104", "1", "1"}) {
		t.Errorf("last metrics row = %v, want /p104 count 1", rows[len(rows)-1])
	}

	// Filter applies before aggregation.
	qFiltered := q
	qFiltered.Filters = []Filter{{Field: "browser", Op: "eq", Value: "Firefox"}}
	rows = runAggregateExport(t, svc, qFiltered, AggregateExportQuery{Report: "metrics", Type: "path"})
	if len(rows) != 2 || !reflect.DeepEqual(rows[1], []string{"path", "/firefox", "1", "1"}) {
		t.Errorf("browser=Firefox rows = %v, want only /firefox", rows)
	}

	// Search matches the dimension value, like GET .../metrics.
	qSearch := q
	qSearch.Search = "p10"
	rows = runAggregateExport(t, svc, qSearch, AggregateExportQuery{Report: "metrics", Type: "path"})
	if len(rows) != 6 {
		t.Fatalf("search p10 rows = %d, want header + 5", len(rows))
	}
	for i, want := range []string{"/p100", "/p101", "/p102", "/p103", "/p104"} {
		if rows[i+1][1] != want {
			t.Errorf("search row %d = %v, want %s", i, rows[i+1], want)
		}
	}

	// match=any combines the filter predicates with OR.
	qAny := q
	qAny.Match = FilterMatchAny
	qAny.Filters = []Filter{
		{Field: "path", Op: "contains", Value: "zzz"},
		{Field: "browser", Op: "eq", Value: "Firefox"},
	}
	rows = runAggregateExport(t, svc, qAny, AggregateExportQuery{Report: "metrics", Type: "path"})
	if len(rows) != 3 {
		t.Fatalf("match=any rows = %d, want header + 2", len(rows))
	}
	if rows[1][1] != "/zzz" || rows[2][1] != "/firefox" {
		t.Errorf("match=any rows = %v, want /zzz then /firefox", rows[1:])
	}
}

func TestAggregateExportMetricsMatchesMetricsQuery(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	check := func(t *testing.T, q Query, typ string, search string) {
		t.Helper()
		query := q
		query.Search = search
		values, err := d.svc.Metrics(ctx, query, MetricsQuery{Type: typ, Limit: maxMetricsLimit, Search: search})
		if err != nil {
			t.Fatalf("Metrics(%s): %v", typ, err)
		}
		want := [][]string{{"dimension", "value", "count", "visitors"}}
		for _, value := range values {
			want = append(want, []string{typ, csvSafe(value.Value), formatExportInt(value.Count), formatExportInt(value.Visitors)})
		}
		got := runAggregateExport(t, d.svc, query, AggregateExportQuery{Report: "metrics", Type: typ})
		if !reflect.DeepEqual(got, want) {
			t.Errorf("type=%s search=%q export = %v, want %v", typ, search, got, want)
		}
	}

	for _, typ := range []string{"path", "entry", "exit", "browser", "referrer", "channel", "event", "country", "prop.plan"} {
		check(t, d.dayQuery(10), typ, "")
	}
	check(t, d.dayQuery(10), "path", "blog")
	check(t, d.dayQuery(10), "entry", "blog")

	qFiltered := d.dayQuery(10)
	qFiltered.Filters = []Filter{{Field: "browser", Op: "eq", Value: "Firefox"}}
	check(t, qFiltered, "path", "")
}

func TestAggregateExportNeutralizesFormulaCells(t *testing.T) {
	svc, st, site := newExportDataset(t)
	ctx := context.Background()

	sessions := []store.Session{{
		ID: "sFormula", WebsiteID: site.ID,
		Browser: "=SUM(A1)", OS: "+1", Device: "-2+3",
		Country: "@cmd", Region: "=r", City: "+c",
		CreatedAt: at(10, 0, 0),
	}}
	events := []store.Event{
		{WebsiteID: site.ID, SessionID: "sFormula", VisitID: "v1", CreatedAt: at(10, 0, 0), EventType: 1, URLPath: "/safe", ReferrerDomain: "=evil.example", Hostname: "example.com"},
		{WebsiteID: site.ID, SessionID: "sFormula", VisitID: "v2", CreatedAt: at(10, 0, 1), EventType: 1, URLPath: "=1+1", Hostname: "example.com"},
		{WebsiteID: site.ID, SessionID: "sFormula", VisitID: "v2", CreatedAt: at(10, 0, 2), EventType: 2, URLPath: "=1+1", EventName: "=cmd", Props: `{"x":"-1+1"}`, Hostname: "example.com"},
	}
	if err := st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	q := Query{WebsiteID: site.ID, Start: at(10, 0, 0), End: at(11, 0, 0), Unit: UnitDay, Loc: time.UTC}

	rows := runAggregateExport(t, svc, q, AggregateExportQuery{Report: "overview"})
	dimensionValues := make(map[string]string)
	for _, row := range rows[6:] {
		dimensionValues[row[1]] = row[2]
	}
	wantOverview := map[string]string{
		"path":     "'=1+1",
		"referrer": "'=evil.example",
		"browser":  "'=SUM(A1)",
		"os":       "'+1",
		"device":   "'-2+3",
		"country":  "'@cmd",
		"region":   "'=r",
		"city":     "'+c",
		"event":    "'=cmd",
	}
	for dim, want := range wantOverview {
		if got := dimensionValues[dim]; got != want {
			t.Errorf("overview %s value = %q, want %q", dim, got, want)
		}
	}
	if !strings.Contains(fmt.Sprint(rows), "/safe") {
		t.Errorf("safe path missing from overview rows: %v", rows)
	}

	metricsCases := map[string]string{
		"path":    "'=1+1",
		"browser": "'=SUM(A1)",
		"os":      "'+1",
		"event":   "'=cmd",
		"prop.x":  "'-1+1",
	}
	for typ, want := range metricsCases {
		gotRows := runAggregateExport(t, svc, q, AggregateExportQuery{Report: "metrics", Type: typ})
		found := false
		for _, row := range gotRows[1:] {
			if row[1] == want {
				found = true
				break
			}
			if strings.HasPrefix(row[1], "=") || strings.HasPrefix(row[1], "+") || strings.HasPrefix(row[1], "@") ||
				(strings.HasPrefix(row[1], "-") && row[1] != "-1") {
				t.Errorf("metrics %s value %q was not formula-escaped", typ, row[1])
			}
		}
		if !found {
			t.Errorf("metrics %s rows = %v, want value %q", typ, gotRows, want)
		}
	}
}

func TestAggregateExportMetricsClickIDTypes(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()

	sessions := []store.Session{{ID: "click-export", WebsiteID: d.site.ID, CreatedAt: at(10, 13, 0)}}
	events := []store.Event{
		{WebsiteID: d.site.ID, SessionID: "click-export", VisitID: "vClick", CreatedAt: at(10, 13, 0), EventType: 1, URLPath: "/landing", Hostname: "example.com", Gclid: "G1"},
		{WebsiteID: d.site.ID, SessionID: "click-export", VisitID: "vClick", CreatedAt: at(10, 13, 1), EventType: 1, URLPath: "/next", Hostname: "example.com"},
	}
	if err := d.st.WriteBatch(ctx, sessions, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	q := d.dayQuery(10)

	values, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: "gclid", Limit: maxMetricsLimit})
	if err != nil {
		t.Fatalf("Metrics(gclid): %v", err)
	}
	want := [][]string{{"dimension", "value", "count", "visitors"}}
	for _, value := range values {
		want = append(want, []string{"gclid", csvSafe(value.Value), formatExportInt(value.Count), formatExportInt(value.Visitors)})
	}
	got := runAggregateExport(t, d.svc, q, AggregateExportQuery{Report: "metrics", Type: "gclid"})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("gclid export = %v, want %v", got, want)
	}

	// The click-ID filters added to the shared filter parser apply to exports
	// through baseWhere as well.
	qf := q
	qf.Filters = []Filter{{Field: "gclid", Op: "eq", Value: "G1"}}
	got = runAggregateExport(t, d.svc, qf, AggregateExportQuery{Report: "metrics", Type: "path"})
	wantFiltered := [][]string{
		{"dimension", "value", "count", "visitors"},
		{"path", "/landing", "1", "1"},
		{"path", "/next", "1", "1"},
	}
	if !reflect.DeepEqual(got, wantFiltered) {
		t.Fatalf("gclid-filtered path export = %v, want %v", got, wantFiltered)
	}
}

func TestAggregateExportInvalidRequests(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	q := d.dayQuery(10)

	badFilter := q
	badFilter.Filters = []Filter{{Field: "nope", Op: "eq", Value: "x"}}
	badMatch := q
	badMatch.Match = "maybe"
	longRange := q
	longRange.Start = q.Start - 6*365*24*3600

	cases := []struct {
		name string
		q    Query
		aq   AggregateExportQuery
	}{
		{"missing report", q, AggregateExportQuery{}},
		{"unknown report", q, AggregateExportQuery{Report: "bogus"}},
		{"overview bad compare", q, AggregateExportQuery{Report: "overview", Compare: CompareMode("sideways")}},
		{"metrics missing type", q, AggregateExportQuery{Report: "metrics"}},
		{"metrics unknown type", q, AggregateExportQuery{Report: "metrics", Type: "bogus"}},
		{"metrics invalid prop", q, AggregateExportQuery{Report: "metrics", Type: "prop.bad-key"}},
		{"metrics invalid filter", badFilter, AggregateExportQuery{Report: "metrics", Type: "path"}},
		{"metrics invalid match", badMatch, AggregateExportQuery{Report: "metrics", Type: "path"}},
		{"overview invalid filter", badFilter, AggregateExportQuery{Report: "overview"}},
		{"overview long range", longRange, AggregateExportQuery{Report: "overview"}},
		{"metrics long range", longRange, AggregateExportQuery{Report: "metrics", Type: "path"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := d.svc.PrepareAggregateExport(ctx, tc.q, tc.aq)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("PrepareAggregateExport error = %v, want ErrInvalid", err)
			}
			if plan != nil {
				t.Fatalf("PrepareAggregateExport returned a plan on error: %+v", plan)
			}
		})
	}
}

type failingAggregateWriter struct{ err error }

func (w failingAggregateWriter) Write([]byte) (int, error) { return 0, w.err }

func TestAggregateExportStreamErrors(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	q := d.dayQuery(10)
	writeErr := errors.New("disk full")

	for _, aq := range []AggregateExportQuery{
		{Report: "overview"},
		{Report: "metrics", Type: "path"},
	} {
		plan, err := d.svc.PrepareAggregateExport(context.Background(), q, aq)
		if err != nil {
			t.Fatalf("PrepareAggregateExport(%+v): %v", aq, err)
		}
		if err := plan.Stream(failingAggregateWriter{err: writeErr}); err == nil {
			t.Errorf("Stream(%+v) error = nil, want a write failure", aq)
		}
		plan.Close()
	}
}
