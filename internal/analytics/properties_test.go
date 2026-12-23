package analytics

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Motues/trickle/internal/store"
)

func TestEventPropertiesAndCustomPropertyFilters(t *testing.T) {
	d := newDataset(t, "UTC", baseDay.Add(12*time.Hour))
	ctx := context.Background()
	if err := d.st.WriteBatch(ctx, nil, []store.Event{{
		WebsiteID: d.site.ID, SessionID: "sD", VisitID: "v5", CreatedAt: at(10, 12, 30),
		EventType: 2, EventName: "signup", URLPath: "/signup", Hostname: "example.com",
		Props: `{"plan":"free","meta":{"tier":"gold"}}`,
	}}); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	keys, err := d.svc.EventProperties(ctx, d.dayQuery(10), "signup", 10)
	if err != nil {
		t.Fatalf("EventProperties: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("property keys = %+v, want 2", keys)
	}
	byKey := map[string]PropertyKey{}
	for _, k := range keys {
		byKey[k.Key] = k
	}
	plan := byKey["plan"]
	if plan.Count != 2 || plan.Visitors != 2 || len(plan.Values) != 2 {
		t.Fatalf("plan property = %+v", plan)
	}
	values := map[string]int64{}
	for _, v := range plan.Values {
		values[v.Value] = v.Count
	}
	if values["pro"] != 1 || values["free"] != 1 {
		t.Fatalf("plan values = %+v", plan.Values)
	}
	if meta := byKey["meta"]; meta.Count != 1 || len(meta.Values) != 1 || meta.Values[0].Value != `{"tier":"gold"}` {
		t.Fatalf("nested meta property = %+v", meta)
	}

	// Property filters apply across the query surface, including metrics.
	q := d.dayQuery(10)
	q.Filters = []Filter{{Field: "prop.plan", Op: "eq", Value: "pro"}}
	events, err := d.svc.Events(ctx, q, EventsQuery{PageSize: 10})
	if err != nil {
		t.Fatalf("Events with prop filter: %v", err)
	}
	if events.Total != 1 || events.Data[0].EventName != "signup" {
		t.Fatalf("prop filtered events = %+v", events)
	}

	q = d.dayQuery(10)
	q.Filters = []Filter{{Field: "prop.meta.tier", Op: "eq", Value: "gold"}}
	metrics, err := d.svc.Metrics(ctx, q, MetricsQuery{Type: "event"})
	if err != nil {
		t.Fatalf("Metrics with nested prop filter: %v", err)
	}
	if len(metrics) != 1 || metrics[0].Value != "signup" {
		t.Fatalf("nested prop metrics = %+v", metrics)
	}

	valuesByPlan, err := d.svc.Metrics(ctx, d.dayQuery(10), MetricsQuery{Type: "prop.plan"})
	if err != nil {
		t.Fatalf("Metrics prop.plan: %v", err)
	}
	if len(valuesByPlan) != 2 {
		t.Fatalf("prop.plan metrics = %+v", valuesByPlan)
	}

	for _, field := range []string{
		"prop.", "prop.a.b.c.d", "prop.plan'; DROP TABLE event;--", "prop.bad-key",
	} {
		q := d.dayQuery(10)
		q.Filters = []Filter{{Field: field, Op: "eq", Value: "x"}}
		if _, err := d.svc.Stats(ctx, q, false); !errors.Is(err, ErrInvalid) {
			t.Errorf("Stats with filter %q = %v, want ErrInvalid", field, err)
		}
	}
	if _, err := d.svc.Metrics(ctx, d.dayQuery(10), MetricsQuery{Type: "prop.bad-key"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("invalid prop metric error = %v, want ErrInvalid", err)
	}
	if _, err := d.svc.EventProperties(ctx, d.dayQuery(10), "", 10); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty event error = %v, want ErrInvalid", err)
	}
	empty, err := d.svc.EventProperties(ctx, d.dayQuery(10), "missing", 10)
	if err != nil || len(empty) != 0 {
		t.Fatalf("missing event properties = %+v, %v", empty, err)
	}
}
