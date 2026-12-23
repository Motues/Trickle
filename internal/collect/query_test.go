package collect

import (
	"context"
	"testing"
	"time"
)

func TestQueryPolicyApply(t *testing.T) {
	tests := []struct {
		name      string
		mode      string
		allowlist []string
		raw       string
		want      string
	}{
		{
			name: "default mode keeps raw query verbatim",
			raw:  "token=secret&utm_source=hn&flag&bad=%ZZ",
			want: "token=secret&utm_source=hn&flag&bad=%ZZ",
		},
		{
			name: "all keeps order and duplicates",
			mode: QueryParamsAll,
			raw:  "b=2&a=1&a=3",
			want: "b=2&a=1&a=3",
		},
		{
			name: "empty query stays empty",
			mode: QueryParamsRedact,
			raw:  "",
			want: "",
		},
		{
			name:      "strip drops query and ignores allowlist",
			mode:      QueryParamsStrip,
			allowlist: []string{"utm_source"},
			raw:       "utm_source=hn&token=secret",
			want:      "",
		},
		{
			name: "redact masks common sensitive names and keeps utm",
			mode: QueryParamsRedact,
			raw: "utm_source=hn&token=abc&Token=DEF&access_token=1&refresh_token=2&id_token=3" +
				"&code=oauth&password=p&passwd=pw&secret=s&key=k&api_key=ak&apikey=ak2" +
				"&auth=a&session=sess&sessionid=sid1&session_id=sid2&sid=s&signature=sig&sig=s2" +
				"&utm_medium=social&utm_campaign=launch&utm_content=cta&utm_term=brand" +
				"&q=hello&promo_code=SAVE10&postal_code=12345",
			want: "utm_source=hn&token=redacted&Token=redacted&access_token=redacted" +
				"&refresh_token=redacted&id_token=redacted&code=redacted&password=redacted" +
				"&passwd=redacted&secret=redacted&key=redacted&api_key=redacted&apikey=redacted" +
				"&auth=redacted&session=redacted&sessionid=redacted&session_id=redacted&sid=redacted" +
				"&signature=redacted&sig=redacted&utm_medium=social&utm_campaign=launch" +
				"&utm_content=cta&utm_term=brand&q=hello&promo_code=SAVE10&postal_code=12345",
		},
		{
			name: "redact handles camelCase, separators, arrays and compounds",
			mode: QueryParamsRedact,
			raw:  "accessToken=1&api-key=2&X-Api-Key=3&token[]=4&reset_token=5&code_verifier=6&csrfmiddlewaretoken=7",
			want: "accessToken=redacted&api-key=redacted&X-Api-Key=redacted&token%5B%5D=redacted&reset_token=redacted&code_verifier=redacted&csrfmiddlewaretoken=redacted",
		},
		{
			name: "redact keeps duplicates, bare keys and utm prefix",
			mode: QueryParamsRedact,
			raw:  "token=a&utm_source=hn&token=b&utm_token=keep&token",
			want: "token=redacted&utm_source=hn&token=redacted&utm_token=keep&token=redacted",
		},
		{
			name: "redact tolerates malformed escapes and semicolons",
			mode: QueryParamsRedact,
			raw:  "token=%ZZ&search=%ZZ&good=a%20b&a=1;b=2&bad%ZZ=1",
			want: "token=redacted&search=%25ZZ&good=a+b&a=1%3Bb%3D2&bad%25ZZ=1",
		},
		{
			name:      "allowlist with all keeps only listed names",
			mode:      QueryParamsAll,
			allowlist: []string{"utm_source", "PAGE", "empty"},
			raw:       "utm_source=hn&token=abc&page=2&page=3&UTM_MEDIUM=email&empty=",
			want:      "utm_source=hn&page=2&page=3&empty=",
		},
		{
			name:      "allowlist matching is case-insensitive",
			mode:      QueryParamsAll,
			allowlist: []string{"utm_source"},
			raw:       "UTM_Source=hn&utm_medium=email",
			want:      "UTM_Source=hn",
		},
		{
			name:      "all with allowlist keeps an explicitly listed sensitive name untouched",
			mode:      QueryParamsAll,
			allowlist: []string{"token"},
			raw:       "token=abc&page=2",
			want:      "token=abc",
		},
		{
			name:      "redact with allowlist filters first and still redacts sensitive names",
			mode:      QueryParamsRedact,
			allowlist: []string{"utm_source", "token", "page", "code"},
			raw:       "utm_source=hn&token=abc&page=2&code=xyz&q=1&utm_medium=x",
			want:      "utm_source=hn&token=redacted&page=2&code=redacted",
		},
		{
			name:      "allowlist with no matches yields empty",
			mode:      QueryParamsRedact,
			allowlist: []string{"utm_source"},
			raw:       "token=abc&page=2",
			want:      "",
		},
		{
			name:      "empty allowlist entries do not restrict",
			mode:      QueryParamsAll,
			allowlist: []string{"", "  "},
			raw:       "a=1&token=2",
			want:      "a=1&token=2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy := newQueryPolicy(tt.mode, tt.allowlist)
			if got := policy.apply(tt.raw); got != tt.want {
				t.Errorf("apply(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func newQueryPolicyTestEnv(t *testing.T, mode string, allowlist []string) *testEnv {
	t.Helper()
	env := newTestEnv(t)
	env.col = New(env.st, env.ing, nil, Options{
		Secret:              []byte("test-secret"),
		SaltRotation:        "month",
		Now:                 func() time.Time { return env.now },
		QueryParams:         mode,
		QueryParamAllowlist: allowlist,
	})
	return env
}

func TestQueryPolicyStored(t *testing.T) {
	tests := []struct {
		name       string
		mode       string
		allowlist  []string
		url        string
		wantQuery  string
		wantSource string
	}{
		{
			name:       "all keeps raw query by default",
			mode:       QueryParamsAll,
			url:        "https://example.com/reset?token=secret&utm_source=hn",
			wantQuery:  "token=secret&utm_source=hn",
			wantSource: "hn",
		},
		{
			name:       "redact hides sensitive values before storage",
			mode:       QueryParamsRedact,
			url:        "https://example.com/reset?token=secret&utm_source=hn&code=abc&Token=UP&utm_medium=email",
			wantQuery:  "token=redacted&utm_source=hn&code=redacted&Token=redacted&utm_medium=email",
			wantSource: "hn",
		},
		{
			name:       "strip clears url_query but keeps utm attribution",
			mode:       QueryParamsStrip,
			url:        "https://example.com/reset?token=secret&utm_source=hn",
			wantQuery:  "",
			wantSource: "hn",
		},
		{
			name:       "allowlist filters without redaction in all mode",
			mode:       QueryParamsAll,
			allowlist:  []string{"utm_source", "page"},
			url:        "https://example.com/reset?utm_source=hn&token=secret&page=2",
			wantQuery:  "utm_source=hn&page=2",
			wantSource: "hn",
		},
		{
			name:       "redact still masks allowlisted sensitive names",
			mode:       QueryParamsRedact,
			allowlist:  []string{"utm_source", "token"},
			url:        "https://example.com/reset?utm_source=hn&token=secret&page=2",
			wantQuery:  "utm_source=hn&token=redacted",
			wantSource: "hn",
		},
		{
			name:       "duplicate sensitive parameters are all redacted",
			mode:       QueryParamsRedact,
			url:        "https://example.com/reset?token=a&utm_source=hn&token=b",
			wantQuery:  "token=redacted&utm_source=hn&token=redacted",
			wantSource: "hn",
		},
		{
			name:       "malformed escaped query is tolerated",
			mode:       QueryParamsRedact,
			url:        "https://example.com/reset?token=%ZZ&utm_source=hn&q=%ZZ",
			wantQuery:  "token=redacted&utm_source=hn&q=%25ZZ",
			wantSource: "hn",
		},
		{
			name:      "empty query stays empty",
			mode:      QueryParamsRedact,
			url:       "https://example.com/reset",
			wantQuery: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newQueryPolicyTestEnv(t, tt.mode, tt.allowlist)
			ctx := context.Background()
			if _, err := env.col.Handle(ctx, env.pageview(tt.url, ""), testClient()); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			waitEvents(t, env.st, env.site.ID, 1)
			events, err := env.st.ListEvents(ctx, env.site.ID, 10, 0)
			if err != nil {
				t.Fatalf("ListEvents: %v", err)
			}
			if len(events) != 1 {
				t.Fatalf("got %d events, want 1", len(events))
			}
			if events[0].URLQuery != tt.wantQuery {
				t.Errorf("url_query = %q, want %q", events[0].URLQuery, tt.wantQuery)
			}
			if events[0].UTMSource != tt.wantSource {
				t.Errorf("utm_source = %q, want %q", events[0].UTMSource, tt.wantSource)
			}
		})
	}
}
