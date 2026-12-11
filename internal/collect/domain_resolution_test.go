package collect

import (
	"context"
	"errors"
	"testing"

	"github.com/Motues/trickle/internal/store"
)

func setWebsiteDomain(t *testing.T, env *testEnv, domain string) {
	t.Helper()
	if _, err := env.st.UpdateWebsite(context.Background(), env.site.ID, store.WebsiteUpdate{
		Domain: &domain,
	}); err != nil {
		t.Fatalf("UpdateWebsite: %v", err)
	}
	env.site.Domain = domain
	env.col.InvalidateWebsite(env.site.ID)
}

func requestWithoutID(url, hostname string) *Request {
	return &Request{
		Type: TypeEvent,
		Payload: Payload{
			URL:      url,
			Hostname: hostname,
			Title:    "Domain page",
			Screen:   "1920x1080",
			Language: "zh-CN",
		},
	}
}

func TestPageViewResolvedByDomain(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	req := requestWithoutID("https://www.example.com/pricing", "www.example.com")
	res, err := env.col.Handle(ctx, req, testClient())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if res.SessionID == "" || res.VisitID == "" || res.Cache == "" {
		t.Fatalf("incomplete result: %#v", res)
	}

	waitEvents(t, env.st, env.site.ID, 1)
	events, err := env.st.ListEvents(ctx, env.site.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	if events[0].WebsiteID != env.site.ID {
		t.Errorf("website_id = %q, want %q", events[0].WebsiteID, env.site.ID)
	}
	if events[0].URLPath != "/pricing" {
		t.Errorf("url_path = %q, want /pricing", events[0].URLPath)
	}

	// The cache token is signed with the resolved website ID, so the next
	// request without data-website-id must reuse the same visit.
	client := testClient()
	client.CacheToken = res.Cache
	next, err := env.col.Handle(ctx, requestWithoutID("https://www.example.com/about", "www.example.com"), client)
	if err != nil {
		t.Fatalf("second Handle: %v", err)
	}
	if next.VisitID != res.VisitID || next.SessionID != res.SessionID {
		t.Errorf("visit/session changed across domain requests: %q/%q -> %q/%q",
			res.SessionID, res.VisitID, next.SessionID, next.VisitID)
	}
}

func TestDomainResolutionUsesHostnameWhenURLIsMissing(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	req := &Request{Type: TypeIdentify, Payload: Payload{
		Hostname: "example.com",
		ID:       "user-42",
	}}
	res, err := env.col.Handle(ctx, req, testClient())
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if res.SessionID == "" {
		t.Fatal("empty session ID")
	}
}

func TestUnknownDomainIsRejected(t *testing.T) {
	env := newTestEnv(t)

	_, err := env.col.Handle(context.Background(),
		requestWithoutID("https://unknown.example.net/", "unknown.example.net"), testClient())
	if !errors.Is(err, ErrWebsiteNotFound) {
		t.Fatalf("Handle = %v, want ErrWebsiteNotFound", err)
	}
}

func TestWebsiteIDWinsOverDomain(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	other, err := env.st.CreateWebsite(ctx, "Other", "other.test", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}

	req := requestWithoutID("https://other.test/", "other.test")
	req.Payload.Website = env.site.ID
	if _, err := env.col.Handle(ctx, req, testClient()); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	waitEvents(t, env.st, env.site.ID, 1)
	if n, err := env.st.CountEvents(ctx, other.ID); err != nil {
		t.Fatalf("CountEvents other: %v", err)
	} else if n != 0 {
		t.Fatalf("other website received %d events, want 0", n)
	}
}

func TestDomainWildcardAndMultipleDomains(t *testing.T) {
	tests := []struct {
		name    string
		domain  string
		url     string
		host    string
		wantErr bool
	}{
		{
			name:   "wildcard subdomain",
			domain: "*.example.com",
			url:    "https://blog.example.com/post",
			host:   "blog.example.com",
		},
		{
			name:   "wildcard apex",
			domain: "*.example.com",
			url:    "https://example.com/",
			host:   "example.com",
		},
		{
			name:    "wildcard does not leak suffix",
			domain:  "*.example.com",
			url:     "https://notexample.com/",
			host:    "notexample.com",
			wantErr: true,
		},
		{
			name:   "second domain in list",
			domain: "example.com, shop.example.net",
			url:    "https://shop.example.net/cart",
			host:   "shop.example.net",
		},
		{
			name:   "case and trailing dot",
			domain: "example.com",
			url:    "https://WWW.Example.COM./pricing",
			host:   "WWW.Example.COM.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newTestEnv(t)
			setWebsiteDomain(t, env, tt.domain)

			_, err := env.col.Handle(context.Background(),
				requestWithoutID(tt.url, tt.host), testClient())
			if tt.wantErr {
				if !errors.Is(err, ErrWebsiteNotFound) {
					t.Fatalf("Handle = %v, want ErrWebsiteNotFound", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Handle: %v", err)
			}
			waitEvents(t, env.st, env.site.ID, 1)
		})
	}
}

func TestDuplicateDomainOldestWins(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	other, err := env.st.CreateWebsite(ctx, "Duplicate", "example.com", "UTC")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	// Creation timestamps have second precision; make the ordering explicit.
	if _, err := env.st.Writer().ExecContext(ctx,
		`UPDATE website SET created_at = 100 WHERE id = ?`, env.site.ID); err != nil {
		t.Fatalf("update first created_at: %v", err)
	}
	if _, err := env.st.Writer().ExecContext(ctx,
		`UPDATE website SET created_at = 200 WHERE id = ?`, other.ID); err != nil {
		t.Fatalf("update second created_at: %v", err)
	}
	env.col.InvalidateWebsite(env.site.ID)

	if _, err := env.col.Handle(ctx,
		requestWithoutID("https://example.com/", "example.com"), testClient()); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	waitEvents(t, env.st, env.site.ID, 1)
	if n, err := env.st.CountEvents(ctx, other.ID); err != nil {
		t.Fatalf("CountEvents duplicate: %v", err)
	} else if n != 0 {
		t.Fatalf("duplicate website received %d events, want 0", n)
	}
}

func TestDomainChangeIsVisibleAfterInvalidate(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	if _, err := env.col.Handle(ctx,
		requestWithoutID("https://example.com/", "example.com"), testClient()); err != nil {
		t.Fatalf("Handle old domain: %v", err)
	}

	setWebsiteDomain(t, env, "new.example.net")

	if _, err := env.col.Handle(ctx,
		requestWithoutID("https://example.com/", "example.com"), testClient()); !errors.Is(err, ErrWebsiteNotFound) {
		t.Fatalf("old domain Handle = %v, want ErrWebsiteNotFound", err)
	}
	if _, err := env.col.Handle(ctx,
		requestWithoutID("https://new.example.net/", "new.example.net"), testClient()); err != nil {
		t.Fatalf("new domain Handle: %v", err)
	}
}

func TestValidateOptionalWebsiteID(t *testing.T) {
	tests := []struct {
		name    string
		req     Request
		wantErr bool
	}{
		{
			name: "domain mode event",
			req: Request{Type: TypeEvent, Payload: Payload{
				URL: "https://example.com/", Hostname: "example.com",
			}},
		},
		{
			name: "domain mode identify with hostname only",
			req: Request{Type: TypeIdentify, Payload: Payload{
				Hostname: "example.com",
			}},
		},
		{
			name: "event with URL only",
			req: Request{Type: TypeEvent, Payload: Payload{
				URL: "https://example.com/",
			}},
		},
		{
			name:    "event without website host or URL",
			req:     Request{Type: TypeEvent, Payload: Payload{}},
			wantErr: true,
		},
		{
			name:    "identify without website or host",
			req:     Request{Type: TypeIdentify, Payload: Payload{}},
			wantErr: true,
		},
		{
			name: "invalid non-uuid website",
			req: Request{Type: TypeEvent, Payload: Payload{
				Website: "not-a-uuid", URL: "https://example.com/",
			}},
			wantErr: true,
		},
		{
			name:    "event without url",
			req:     Request{Type: TypeEvent, Payload: Payload{Website: "00000000-0000-4000-8000-000000000000"}},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.req.Validate()
			if tt.wantErr && !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("Validate = %v, want ErrInvalidPayload", err)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("Validate = %v, want nil", err)
			}
		})
	}
}
