package collect

import (
	"context"
	"testing"

	"github.com/Motues/trickle/internal/store"
)

func filterRuleInput(websiteID, name, ruleType, value, action string, priority int) store.FilterRuleInput {
	return store.FilterRuleInput{
		WebsiteID: websiteID,
		Name:      name,
		Type:      ruleType,
		Value:     value,
		Action:    action,
		Priority:  priority,
	}
}

func TestFilterRulesExcludeAndPriority(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if _, err := env.st.CreateFilterRule(ctx, filterRuleInput("", "Global internal", "path_prefix", "/internal", "exclude", 10)); err != nil {
		t.Fatalf("create global rule: %v", err)
	}
	if _, err := env.st.CreateFilterRule(ctx, filterRuleInput(env.site.ID, "Site allow health", "path_prefix", "/internal/ok", "include", 20)); err != nil {
		t.Fatalf("create include rule: %v", err)
	}
	env.col.InvalidateFilterRules()

	res, err := env.col.Handle(ctx, env.pageview("https://example.com/internal/dashboard", ""), testClient())
	if err != nil {
		t.Fatalf("excluded Handle: %v", err)
	}
	if !res.Noop {
		t.Fatalf("excluded result = %+v, want Noop", res)
	}
	res, err = env.col.Handle(ctx, env.pageview("https://example.com/internal/ok", ""), testClient())
	if err != nil {
		t.Fatalf("included Handle: %v", err)
	}
	if res.Noop {
		t.Fatalf("include override result = %+v, want handled", res)
	}
	waitEvents(t, env.st, env.site.ID, 1)
	events, err := env.st.ListEvents(ctx, env.site.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(events) != 1 || events[0].URLPath != "/internal/ok" {
		t.Fatalf("events = %+v", events)
	}
}

func TestFilterRulesAreSiteScopedUnlessGlobal(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	other, err := env.st.CreateWebsite(ctx, "Other", "other.example", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	if _, err := env.st.CreateFilterRule(ctx, filterRuleInput(other.ID, "Other secret", "path_prefix", "/secret", "exclude", 5)); err != nil {
		t.Fatalf("create other rule: %v", err)
	}
	if _, err := env.st.CreateFilterRule(ctx, filterRuleInput("", "Global ip", "ip", "203.0.113.99/32", "exclude", 1)); err != nil {
		t.Fatalf("create global ip rule: %v", err)
	}
	env.col.InvalidateFilterRules()

	// A site rule for another website must not touch this site.
	res, err := env.col.Handle(ctx, env.pageview("https://example.com/secret", ""), testClient())
	if err != nil || res.Noop {
		t.Fatalf("site isolation: res=%+v err=%v", res, err)
	}
	waitEvents(t, env.st, env.site.ID, 1)

	// A global IP rule excludes matching IPs on every website.
	globalClient := testClient()
	globalClient.IP = "203.0.113.99"
	res, err = env.col.Handle(ctx, env.pageview("https://example.com/other", ""), globalClient)
	if err != nil {
		t.Fatalf("global ip Handle: %v", err)
	}
	if !res.Noop {
		t.Fatalf("global ip rule result = %+v, want Noop", res)
	}
	allowedClient := testClient()
	allowedClient.IP = "198.51.100.20"
	res, err = env.col.Handle(ctx, env.pageview("https://example.com/allowed", ""), allowedClient)
	if err != nil || res.Noop {
		t.Fatalf("non-matching IP: res=%+v err=%v", res, err)
	}
	waitEvents(t, env.st, env.site.ID, 2)

	// A user-agent substring rule excludes matching browsers.
	uaClient := testClient()
	uaClient.UserAgent = "Mozilla/5.0 TrickleInternalMonitor/1.0"
	if _, err := env.st.CreateFilterRule(ctx, filterRuleInput("", "Internal monitor", "user_agent", "trickleinternalmonitor", "exclude", 2)); err != nil {
		t.Fatalf("create ua rule: %v", err)
	}
	env.col.InvalidateFilterRules()
	res, err = env.col.Handle(ctx, env.pageview("https://example.com/monitor", ""), uaClient)
	if err != nil || !res.Noop {
		t.Fatalf("ua rule: res=%+v err=%v", res, err)
	}
	// Disabled rules are ignored.
	disabled := false
	input := filterRuleInput("", "Disabled api", "path_prefix", "/api", "exclude", 100)
	input.Enabled = &disabled
	if _, err := env.st.CreateFilterRule(ctx, input); err != nil {
		t.Fatalf("create disabled rule: %v", err)
	}
	env.col.InvalidateFilterRules()
	res, err = env.col.Handle(ctx, env.pageview("https://example.com/api/foo", ""), testClient())
	if err != nil || res.Noop {
		t.Fatalf("disabled rule: res=%+v err=%v", res, err)
	}
}
