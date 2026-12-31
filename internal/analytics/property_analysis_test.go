package analytics

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

// propAnalysisEvent builds one custom event for the property analysis tests.
func propAnalysisEvent(siteID, session, event, props string, createdAt int64, path string) store.Event {
	if path == "" {
		path = "/"
	}
	return store.Event{
		WebsiteID: siteID,
		SessionID: session,
		VisitID:   "av-" + session,
		CreatedAt: createdAt,
		EventType: 2,
		EventName: event,
		URLPath:   path,
		Hostname:  "example.com",
		Props:     props,
	}
}

func findPropertyKey(t *testing.T, keys []PropertyKey, key string) PropertyKey {
	t.Helper()
	for _, k := range keys {
		if k.Key == key {
			return k
		}
	}
	t.Fatalf("property key %q not found in %+v", key, keys)
	return PropertyKey{}
}

func hasPropertyValue(values []PropertyValue, value string) bool {
	for _, v := range values {
		if v.Value == value {
			return true
		}
	}
	return false
}

// TestPropertyAnalysisStringConsistency proves the property analysis top
// values use the same grouping/display semantics as EventProperties, and that
// pageviews, other events, empty props and invalid JSON are excluded.
func TestPropertyAnalysisStringConsistency(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	events := []store.Event{
		propAnalysisEvent(d.site.ID, "sA", "prop_string", `{"plan":"pro"}`, at(10, 10, 0), "/signup"),
		propAnalysisEvent(d.site.ID, "sA", "prop_string", `{"plan":"pro"}`, at(10, 10, 1), "/signup"),
		propAnalysisEvent(d.site.ID, "sB", "prop_string", `{"plan":"free"}`, at(10, 10, 2), "/signup"),
		propAnalysisEvent(d.site.ID, "sC", "prop_string", `{"plan":"team"}`, at(10, 10, 3), "/signup"),
		propAnalysisEvent(d.site.ID, "sD", "prop_string", `{"plan":"pro"}`, at(10, 10, 4), "/signup"),
		// Key absent, empty props and invalid JSON must not contribute.
		propAnalysisEvent(d.site.ID, "sA", "prop_string", `{"other":"x"}`, at(10, 10, 5), "/signup"),
		propAnalysisEvent(d.site.ID, "sB", "prop_string", `{}`, at(10, 10, 6), "/signup"),
		propAnalysisEvent(d.site.ID, "sC", "prop_string", `not-json`, at(10, 10, 7), "/signup"),
		// A pageview and a different custom event must not contribute either.
		{WebsiteID: d.site.ID, SessionID: "sA", VisitID: "pv", CreatedAt: at(10, 10, 8), EventType: 1, EventName: "", URLPath: "/", Props: `{"plan":"pro"}`},
		propAnalysisEvent(d.site.ID, "sA", "other_event", `{"plan":"pro"}`, at(10, 10, 9), "/"),
	}
	if err := d.st.WriteBatch(ctx, nil, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := d.dayQuery(10)
	got, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "prop_string", Key: "plan"})
	if err != nil {
		t.Fatalf("PropertyAnalysis: %v", err)
	}
	if got.Event != "prop_string" || got.Key != "plan" {
		t.Fatalf("event/key = %q/%q", got.Event, got.Key)
	}
	if got.Count != 5 || got.Visitors != 4 {
		t.Fatalf("count/visitors = %d/%d, want 5/4", got.Count, got.Visitors)
	}
	if got.Type != PropertyTypeString {
		t.Fatalf("type = %q, want %q", got.Type, PropertyTypeString)
	}
	if len(got.TypeCounts) != 1 || got.TypeCounts["text"] != 5 {
		t.Fatalf("typeCounts = %+v, want text:5", got.TypeCounts)
	}
	if got.Numeric != nil {
		t.Fatalf("numeric = %+v, want nil for a string property", got.Numeric)
	}
	if len(got.Values) != 3 {
		t.Fatalf("values = %+v, want 3", got.Values)
	}
	// Order: count DESC, value ASC (free before team on the count tie).
	want := []PropertyValue{
		{Value: "pro", Count: 3, Visitors: 2},
		{Value: "free", Count: 1, Visitors: 1},
		{Value: "team", Count: 1, Visitors: 1},
	}
	for i := range want {
		if got.Values[i] != want[i] {
			t.Fatalf("values[%d] = %+v, want %+v", i, got.Values[i], want[i])
		}
	}
	if got.Other.Count != 0 || got.Other.Visitors != 0 {
		t.Fatalf("other = %+v, want zero", got.Other)
	}
	// One day bucket with UTC midnight and all 5 matches.
	if got.Unit != UnitDay || got.Range.Timezone != "UTC" || len(got.Series) != 1 {
		t.Fatalf("unit/range/series = %q/%+v/%+v", got.Unit, got.Range, got.Series)
	}
	if got.Series[0] != (PropertySeriesPoint{T: at(10, 0, 0) * 1000, Count: 5}) {
		t.Fatalf("series[0] = %+v", got.Series[0])
	}

	// Same query through EventProperties must agree on count, visitors and every
	// top value.
	keys, err := d.svc.EventProperties(ctx, q, "prop_string", 10)
	if err != nil {
		t.Fatalf("EventProperties: %v", err)
	}
	plan := findPropertyKey(t, keys, "plan")
	if got.Count != plan.Count || got.Visitors != plan.Visitors {
		t.Fatalf("analysis count/visitors = %d/%d, EventProperties = %d/%d", got.Count, got.Visitors, plan.Count, plan.Visitors)
	}
	if len(got.Values) != len(plan.Values) {
		t.Fatalf("analysis values = %+v, EventProperties values = %+v", got.Values, plan.Values)
	}
	for i := range plan.Values {
		if got.Values[i] != plan.Values[i] {
			t.Fatalf("values[%d] = %+v, EventProperties = %+v", i, got.Values[i], plan.Values[i])
		}
	}
}

// TestPropertyAnalysisNumeric covers the numeric summary: only integer/real
// values participate, while text, boolean, null, array, invalid JSON and empty
// objects do not.
func TestPropertyAnalysisNumeric(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	events := []store.Event{
		propAnalysisEvent(d.site.ID, "sA", "prop_number", `{"amount":10}`, at(10, 10, 0), "/"),
		propAnalysisEvent(d.site.ID, "sA", "prop_number", `{"amount":20}`, at(10, 10, 1), "/"),
		propAnalysisEvent(d.site.ID, "sB", "prop_number", `{"amount":5.5}`, at(10, 10, 2), "/"),
		propAnalysisEvent(d.site.ID, "sC", "prop_number", `{"amount":"10"}`, at(10, 10, 3), "/"),
		propAnalysisEvent(d.site.ID, "sD", "prop_number", `{"amount":null}`, at(10, 10, 4), "/"),
		propAnalysisEvent(d.site.ID, "sA", "prop_number", `{"amount":true}`, at(10, 10, 5), "/"),
		propAnalysisEvent(d.site.ID, "sB", "prop_number", `{"amount":[1,2]}`, at(10, 10, 6), "/"),
		propAnalysisEvent(d.site.ID, "sC", "prop_number", `{"other":1}`, at(10, 10, 7), "/"),
		propAnalysisEvent(d.site.ID, "sD", "prop_number", `{}`, at(10, 10, 8), "/"),
		propAnalysisEvent(d.site.ID, "sA", "prop_number", `{bad`, at(10, 10, 9), "/"),
	}
	if err := d.st.WriteBatch(ctx, nil, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	got, err := d.svc.PropertyAnalysis(ctx, d.dayQuery(10), PropertyAnalysisQuery{Event: "prop_number", Key: "amount"})
	if err != nil {
		t.Fatalf("PropertyAnalysis: %v", err)
	}
	// 7 events carry the key: 3 numbers, 1 text, 1 null, 1 boolean, 1 array.
	if got.Count != 7 || got.Visitors != 4 {
		t.Fatalf("count/visitors = %d/%d, want 7/4", got.Count, got.Visitors)
	}
	if got.Type != PropertyTypeMixed {
		t.Fatalf("type = %q, want %q", got.Type, PropertyTypeMixed)
	}
	wantTypes := map[string]int64{"integer": 2, "real": 1, "text": 1, "null": 1, "true": 1, "array": 1}
	if len(got.TypeCounts) != len(wantTypes) {
		t.Fatalf("typeCounts = %+v, want %+v", got.TypeCounts, wantTypes)
	}
	for raw, n := range wantTypes {
		if got.TypeCounts[raw] != n {
			t.Fatalf("typeCounts[%q] = %d, want %d (%+v)", raw, got.TypeCounts[raw], n, got.TypeCounts)
		}
	}
	if got.Numeric == nil {
		t.Fatal("numeric = nil, want stats")
	}
	num := got.Numeric
	if num.Samples != 3 || num.NonNumeric != 4 {
		t.Fatalf("samples/nonNumeric = %d/%d, want 3/4", num.Samples, num.NonNumeric)
	}
	if num.Min != 5.5 || num.Max != 20 || num.Sum != 35.5 {
		t.Fatalf("min/max/sum = %v/%v/%v, want 5.5/20/35.5", num.Min, num.Max, num.Sum)
	}
	if math.Abs(num.Avg-35.5/3) > 1e-9 {
		t.Fatalf("avg = %v, want %v", num.Avg, 35.5/3)
	}
	if len(got.Values) != 7 {
		t.Fatalf("values = %+v, want 7 distinct groups", got.Values)
	}
	var valueTotal int64
	for _, v := range got.Values {
		valueTotal += v.Count
	}
	if valueTotal != got.Count {
		t.Fatalf("sum of value counts = %d, want %d", valueTotal, got.Count)
	}
	// Numeric values are displayed through the same CAST(... AS TEXT) as
	// EventProperties; the boolean true serializes as "1".
	if !hasPropertyValue(got.Values, "5.5") || !hasPropertyValue(got.Values, "1") {
		t.Fatalf("values = %+v, want numeric 5.5 and boolean 1", got.Values)
	}
}

// TestPropertyAnalysisTypes covers boolean, date, string, array, object and
// mixed type detection.
func TestPropertyAnalysisTypes(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	events := []store.Event{
		propAnalysisEvent(d.site.ID, "sA", "prop_types", `{"flag":true,"day":"2026-01-10","maybe":"2026-01-10","numText":"12345","tags":["a","b"],"meta":{"tier":"gold"},"mixed":5}`, at(10, 10, 0), "/"),
		propAnalysisEvent(d.site.ID, "sB", "prop_types", `{"flag":false,"day":"2026-01-10T12:30:00Z","maybe":"hello","numText":"2026-99-99","tags":["c"],"meta":{"tier":"silver"},"mixed":"2026-01-10"}`, at(10, 10, 1), "/"),
		propAnalysisEvent(d.site.ID, "sC", "prop_types", `{"day":"2026-01-10T12:30:00+08:00","tags":[],"meta":{}}`, at(10, 10, 2), "/"),
		propAnalysisEvent(d.site.ID, "sD", "prop_types", `{"day":"2026-01-10 12:30:00"}`, at(10, 10, 3), "/"),
	}
	if err := d.st.WriteBatch(ctx, nil, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := d.dayQuery(10)
	analysis := func(key string) *PropertyAnalysis {
		t.Helper()
		a, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "prop_types", Key: key})
		if err != nil {
			t.Fatalf("PropertyAnalysis(%q): %v", key, err)
		}
		return a
	}

	// Boolean: true/false collapse to one boolean category; values keep the
	// json_each numeric representation ("1"/"0").
	flag := analysis("flag")
	if flag.Type != PropertyTypeBoolean || flag.Count != 2 || flag.Visitors != 2 {
		t.Fatalf("flag analysis = %+v", flag)
	}
	if flag.TypeCounts["true"] != 1 || flag.TypeCounts["false"] != 1 {
		t.Fatalf("flag typeCounts = %+v", flag.TypeCounts)
	}
	if len(flag.Values) != 2 || flag.Values[0].Value != "0" || flag.Values[1].Value != "1" {
		t.Fatalf("flag values = %+v, want 0 then 1", flag.Values)
	}
	if flag.Numeric != nil {
		t.Fatalf("flag numeric = %+v, want nil", flag.Numeric)
	}

	// Date: all text values are ISO dates/timestamps.
	day := analysis("day")
	if day.Type != PropertyTypeDate || day.Count != 4 || day.Visitors != 4 {
		t.Fatalf("day analysis = %+v", day)
	}
	if len(day.TypeCounts) != 1 || day.TypeCounts["text"] != 4 {
		t.Fatalf("day typeCounts = %+v", day.TypeCounts)
	}

	// A mix of date-like and plain text is mixed.
	maybe := analysis("maybe")
	if maybe.Type != PropertyTypeMixed || maybe.Count != 2 {
		t.Fatalf("maybe analysis = %+v", maybe)
	}

	// Bare numbers and impossible calendar dates are not ISO dates.
	numText := analysis("numText")
	if numText.Type != PropertyTypeString || numText.Count != 2 {
		t.Fatalf("numText analysis = %+v", numText)
	}

	// Array and object values are shown as their serialized JSON text.
	tags := analysis("tags")
	if tags.Type != PropertyTypeArray || tags.Count != 3 {
		t.Fatalf("tags analysis = %+v", tags)
	}
	if tags.TypeCounts["array"] != 3 {
		t.Fatalf("tags typeCounts = %+v", tags.TypeCounts)
	}
	if !hasPropertyValue(tags.Values, `["a","b"]`) || !hasPropertyValue(tags.Values, `["c"]`) {
		t.Fatalf("tags values = %+v", tags.Values)
	}

	meta := analysis("meta")
	if meta.Type != PropertyTypeObject || meta.Count != 3 {
		t.Fatalf("meta analysis = %+v", meta)
	}
	if meta.TypeCounts["object"] != 3 {
		t.Fatalf("meta typeCounts = %+v", meta.TypeCounts)
	}
	if !hasPropertyValue(meta.Values, `{"tier":"gold"}`) || !hasPropertyValue(meta.Values, `{}`) {
		t.Fatalf("meta values = %+v", meta.Values)
	}

	// Mixed: one number and one date text; numeric stats still summarize the
	// numeric row and report the text row as non-numeric.
	mixed := analysis("mixed")
	if mixed.Type != PropertyTypeMixed || mixed.Count != 2 {
		t.Fatalf("mixed analysis = %+v", mixed)
	}
	if mixed.Numeric == nil {
		t.Fatal("mixed numeric = nil, want stats")
	}
	if mixed.Numeric.Samples != 1 || mixed.Numeric.NonNumeric != 1 || mixed.Numeric.Min != 5 || mixed.Numeric.Max != 5 || mixed.Numeric.Sum != 5 || mixed.Numeric.Avg != 5 {
		t.Fatalf("mixed numeric = %+v", mixed.Numeric)
	}
}

// TestPropertyAnalysisTopNOther checks the Top N limit, ordering tie-break and
// the aggregate of the remaining values.
func TestPropertyAnalysisTopNOther(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	add := func(session string, minute int, value string) store.Event {
		return propAnalysisEvent(d.site.ID, session, "prop_top", `{"v":"`+value+`"}`, at(10, 10, minute), "/")
	}
	events := []store.Event{
		add("sA", 0, "a"), add("sA", 1, "a"), add("sA", 2, "a"), add("sB", 3, "a"),
		add("sB", 4, "b"), add("sB", 5, "b"), add("sC", 6, "b"),
		add("sC", 7, "c"), add("sC", 8, "c"),
		add("sA", 9, "d"),
		add("sD", 10, "e"),
	}
	if err := d.st.WriteBatch(ctx, nil, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := d.dayQuery(10)
	got, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "prop_top", Key: "v", Limit: 3})
	if err != nil {
		t.Fatalf("PropertyAnalysis: %v", err)
	}
	if got.Count != 11 || got.Visitors != 4 {
		t.Fatalf("count/visitors = %d/%d, want 11/4", got.Count, got.Visitors)
	}
	wantTop := []PropertyValue{
		{Value: "a", Count: 4, Visitors: 2},
		{Value: "b", Count: 3, Visitors: 2},
		{Value: "c", Count: 2, Visitors: 1},
	}
	if len(got.Values) != len(wantTop) {
		t.Fatalf("values = %+v, want %+v", got.Values, wantTop)
	}
	var topTotal int64
	for i := range wantTop {
		if got.Values[i] != wantTop[i] {
			t.Fatalf("values[%d] = %+v, want %+v", i, got.Values[i], wantTop[i])
		}
		topTotal += got.Values[i].Count
	}
	// Remaining values d (sA) and e (sD): 2 events, 2 distinct sessions.
	if got.Other.Count != 2 || got.Other.Visitors != 2 {
		t.Fatalf("other = %+v, want count 2 visitors 2", got.Other)
	}
	if topTotal+got.Other.Count != got.Count {
		t.Fatalf("top %d + other %d != count %d", topTotal, got.Other.Count, got.Count)
	}

	// Limit 4 includes "d" before "e" on the value ASC tie-break, leaving only e.
	got4, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "prop_top", Key: "v", Limit: 4})
	if err != nil {
		t.Fatalf("PropertyAnalysis limit 4: %v", err)
	}
	if len(got4.Values) != 4 || got4.Values[3] != (PropertyValue{Value: "d", Count: 1, Visitors: 1}) {
		t.Fatalf("limit 4 values = %+v", got4.Values)
	}
	if got4.Other.Count != 1 || got4.Other.Visitors != 1 {
		t.Fatalf("limit 4 other = %+v, want 1/1", got4.Other)
	}

	// Limit 5: everything fits, so other is zero.
	got5, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "prop_top", Key: "v", Limit: 5})
	if err != nil {
		t.Fatalf("PropertyAnalysis limit 5: %v", err)
	}
	if len(got5.Values) != 5 || got5.Other.Count != 0 || got5.Other.Visitors != 0 {
		t.Fatalf("limit 5 values = %+v, other = %+v", got5.Values, got5.Other)
	}
}

// TestPropertyAnalysisLimitClamp checks that non-positive limits default to
// 100 and larger limits clamp to 100.
func TestPropertyAnalysisLimitClamp(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	events := make([]store.Event, 0, 101)
	for i := 0; i < 101; i++ {
		value := "v" + string([]byte{'0' + byte(i/100%10), '0' + byte(i/10%10), '0' + byte(i%10)})
		events = append(events, propAnalysisEvent(d.site.ID, "sA", "prop_many", `{"v":"`+value+`"}`, at(10, 10, i), "/"))
	}
	if err := d.st.WriteBatch(ctx, nil, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := d.dayQuery(10)
	for _, limit := range []int{0, -5, 500} {
		got, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "prop_many", Key: "v", Limit: limit})
		if err != nil {
			t.Fatalf("PropertyAnalysis(limit %d): %v", limit, err)
		}
		if len(got.Values) != 100 {
			t.Fatalf("limit %d: %d values, want 100", limit, len(got.Values))
		}
		if got.Values[0].Value != "v000" || got.Values[99].Value != "v099" {
			t.Fatalf("limit %d: values = %q..%q", limit, got.Values[0].Value, got.Values[99].Value)
		}
		if got.Other.Count != 1 || got.Other.Visitors != 1 {
			t.Fatalf("limit %d: other = %+v, want 1/1", limit, got.Other)
		}
	}

	got, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "prop_many", Key: "v", Limit: 3})
	if err != nil {
		t.Fatalf("PropertyAnalysis(limit 3): %v", err)
	}
	if len(got.Values) != 3 || got.Other.Count != 98 || got.Other.Visitors != 1 {
		t.Fatalf("limit 3: values = %+v, other = %+v", got.Values, got.Other)
	}
}

// TestPropertyAnalysisSeriesFiltersAndTimezone uses an Asia/Shanghai website
// to prove the series buckets follow local midnight, are zero-filled, and
// respect filters, match=all/any and search.
func TestPropertyAnalysisSeriesFiltersAndTimezone(t *testing.T) {
	d := newDataset(t, "Asia/Shanghai", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	// Local Jan 11 2026 00:00 is Jan 10 16:00 UTC; local Jan 14 00:00 is
	// Jan 13 16:00 UTC. The range covers local Jan 11, Jan 12 and Jan 13.
	events := []store.Event{
		// Local Jan 10 23:30 -> before the range.
		propAnalysisEvent(d.site.ID, "sA", "trend", `{"tier":"gold"}`, at(10, 15, 30), "/promo"),
		// Local Jan 11 00:30 and 23:30 -> bucket 0.
		propAnalysisEvent(d.site.ID, "sA", "trend", `{"tier":"gold"}`, at(10, 16, 30), "/promo"),
		propAnalysisEvent(d.site.ID, "sA", "trend", `{"tier":"gold"}`, at(11, 15, 30), "/promo"),
		// Local Jan 12 00:30 -> bucket 1 (Firefox session, /other path).
		propAnalysisEvent(d.site.ID, "sB", "trend", `{"tier":"gold"}`, at(11, 16, 30), "/other"),
	}
	if err := d.st.WriteBatch(ctx, nil, events); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := Query{
		WebsiteID: d.site.ID,
		Start:     at(10, 16, 0),
		End:       at(13, 16, 0),
		Unit:      UnitDay,
		Loc:       d.loc,
	}
	got, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "trend", Key: "tier"})
	if err != nil {
		t.Fatalf("PropertyAnalysis: %v", err)
	}
	if got.Count != 3 || got.Visitors != 2 {
		t.Fatalf("count/visitors = %d/%d, want 3/2", got.Count, got.Visitors)
	}
	wantSeries := []PropertySeriesPoint{
		{T: at(10, 16, 0) * 1000, Count: 2},
		{T: at(11, 16, 0) * 1000, Count: 1},
		{T: at(12, 16, 0) * 1000, Count: 0},
	}
	if len(got.Series) != len(wantSeries) {
		t.Fatalf("series = %+v, want %+v", got.Series, wantSeries)
	}
	for i := range wantSeries {
		if got.Series[i] != wantSeries[i] {
			t.Fatalf("series[%d] = %+v, want %+v", i, got.Series[i], wantSeries[i])
		}
	}
	if got.Unit != UnitDay || got.Range.Timezone != "Asia/Shanghai" || got.Range.StartAt != at(10, 16, 0)*1000 || got.Range.EndAt != at(13, 16, 0)*1000 {
		t.Fatalf("unit/range = %q/%+v", got.Unit, got.Range)
	}

	// Session-attribute filter: only the Chrome session sA remains, so bucket 1
	// is empty and still returned.
	qChrome := q
	qChrome.Filters = []Filter{{Field: "browser", Op: "eq", Value: "Chrome"}}
	chrome, err := d.svc.PropertyAnalysis(ctx, qChrome, PropertyAnalysisQuery{Event: "trend", Key: "tier"})
	if err != nil {
		t.Fatalf("PropertyAnalysis Chrome: %v", err)
	}
	if chrome.Count != 2 || chrome.Visitors != 1 {
		t.Fatalf("chrome count/visitors = %d/%d, want 2/1", chrome.Count, chrome.Visitors)
	}
	if len(chrome.Series) != 3 || chrome.Series[0].Count != 2 || chrome.Series[1].Count != 0 || chrome.Series[2].Count != 0 {
		t.Fatalf("chrome series = %+v", chrome.Series)
	}

	// Search matches e.url_path like Pageviews does: /promo selects sA only.
	qSearch := q
	qSearch.Search = "promo"
	search, err := d.svc.PropertyAnalysis(ctx, qSearch, PropertyAnalysisQuery{Event: "trend", Key: "tier"})
	if err != nil {
		t.Fatalf("PropertyAnalysis search: %v", err)
	}
	if search.Count != 2 || len(search.Series) != 3 || search.Series[0].Count != 2 || search.Series[1].Count != 0 {
		t.Fatalf("search count/series = %d/%+v", search.Count, search.Series)
	}

	// match=all requires both predicates; no event is Firefox AND /promo.
	qAll := q
	qAll.Filters = []Filter{{Field: "browser", Op: "eq", Value: "Firefox"}, {Field: "path", Op: "eq", Value: "/promo"}}
	qAll.Match = FilterMatchAll
	all, err := d.svc.PropertyAnalysis(ctx, qAll, PropertyAnalysisQuery{Event: "trend", Key: "tier"})
	if err != nil {
		t.Fatalf("PropertyAnalysis match all: %v", err)
	}
	if all.Count != 0 || len(all.Series) != 3 || all.Series[0].Count != 0 || all.Series[1].Count != 0 || all.Series[2].Count != 0 {
		t.Fatalf("match all count/series = %d/%+v", all.Count, all.Series)
	}
	if all.Type != PropertyTypeUnknown || all.Numeric != nil || len(all.Values) != 0 {
		t.Fatalf("empty analysis = %+v", all)
	}

	// match=any unions both predicates, matching all three in-range events.
	qAny := qAll
	qAny.Match = FilterMatchAny
	any, err := d.svc.PropertyAnalysis(ctx, qAny, PropertyAnalysisQuery{Event: "trend", Key: "tier"})
	if err != nil {
		t.Fatalf("PropertyAnalysis match any: %v", err)
	}
	if any.Count != 3 || len(any.Series) != 3 || any.Series[0].Count != 2 || any.Series[1].Count != 1 || any.Series[2].Count != 0 {
		t.Fatalf("match any count/series = %d/%+v", any.Count, any.Series)
	}
}

// TestPropertyAnalysisValidation covers invalid event/key input, unknown
// events and the zero-valued analysis shape.
func TestPropertyAnalysisValidation(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	q := d.dayQuery(10)

	if _, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "", Key: "plan"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty event error = %v, want ErrInvalid", err)
	}
	if _, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "signup", Key: ""}); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty key error = %v, want ErrInvalid", err)
	}
	longKey := strings.Repeat("k", maxPropertyKeyLength+1)
	if _, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "signup", Key: longKey}); !errors.Is(err, ErrInvalid) {
		t.Errorf("long key error = %v, want ErrInvalid", err)
	}
	// A 255-byte key is accepted; it simply has no matches.
	maxKey := strings.Repeat("k", maxPropertyKeyLength)
	empty, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "signup", Key: maxKey})
	if err != nil {
		t.Fatalf("255-byte key: %v", err)
	}
	if empty.Count != 0 || empty.Visitors != 0 || empty.Type != PropertyTypeUnknown || len(empty.Values) != 0 || empty.Other.Count != 0 || empty.Other.Visitors != 0 || empty.Numeric != nil {
		t.Fatalf("empty analysis = %+v", empty)
	}
	if len(empty.Series) != 1 || empty.Series[0] != (PropertySeriesPoint{T: at(10, 0, 0) * 1000, Count: 0}) {
		t.Fatalf("empty series = %+v, want one zero bucket", empty.Series)
	}

	// An event that does not exist also yields a zero-filled, typed response.
	missing, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "missing", Key: "plan"})
	if err != nil {
		t.Fatalf("missing event: %v", err)
	}
	if missing.Count != 0 || missing.Type != PropertyTypeUnknown || len(missing.Series) != 1 || missing.Series[0].Count != 0 {
		t.Fatalf("missing event analysis = %+v", missing)
	}

	// The optional Units override takes precedence over the Query unit.
	byUnit, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "signup", Key: "plan", Unit: UnitHour})
	if err != nil {
		t.Fatalf("unit override: %v", err)
	}
	if byUnit.Unit != UnitHour || len(byUnit.Series) != 24 {
		t.Fatalf("unit override = %q with %d buckets, want hour with 24", byUnit.Unit, len(byUnit.Series))
	}
}

// TestPropertyAnalysisKeyIsParameterized proves arbitrary key characters are
// matched literally through parameter binding and never reach SQL.
func TestPropertyAnalysisKeyIsParameterized(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	injectionKey := `plan'; DROP TABLE event;--`
	spaceKey := "key with space"
	dotKey := "a.b"
	props := `{"` + injectionKey + `":"x","` + spaceKey + `":"y","` + dotKey + `":"z"}`
	if err := d.st.WriteBatch(ctx, nil, []store.Event{
		propAnalysisEvent(d.site.ID, "sA", "prop_weird", props, at(10, 10, 0), "/"),
	}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	q := d.dayQuery(10)
	for _, key := range []string{injectionKey, spaceKey, dotKey} {
		got, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "prop_weird", Key: key})
		if err != nil {
			t.Fatalf("PropertyAnalysis(%q): %v", key, err)
		}
		if got.Count != 1 || got.Key != key {
			t.Fatalf("analysis(%q) = count %d key %q", key, got.Count, got.Key)
		}
	}

	// A nonexistent injection-shaped key must not drop or corrupt the table.
	got, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "prop_weird", Key: `nope'; DROP TABLE event;--`})
	if err != nil {
		t.Fatalf("nonexistent injection key: %v", err)
	}
	if got.Count != 0 {
		t.Fatalf("nonexistent injection key count = %d, want 0", got.Count)
	}
	// The event table is intact: the golden signup plan key is still readable.
	plan, err := d.svc.PropertyAnalysis(ctx, q, PropertyAnalysisQuery{Event: "signup", Key: "plan"})
	if err != nil {
		t.Fatalf("post-injection signup analysis: %v", err)
	}
	if plan.Count != 1 || plan.Values[0].Value != "pro" {
		t.Fatalf("post-injection signup = %+v", plan)
	}
}
