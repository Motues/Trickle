# Trickle Go client (read-only)

`github.com/Motues/trickle/client` is a thin, typed Go client generated from
[`docs/openapi.yaml`](../docs/openapi.yaml). It covers only the read-only
analytics API: a dashboard session cookie or a read-only API token
(`Authorization: Bearer trickle_ro_...`), plus the token-authenticated badge
endpoint. Management writes, auth flows, token management, shares, session
deletion and MCP are intentionally out of scope.

## Generation

The generator is a small repo-local Go program in `scripts/openapigen` that
reads `docs/openapi.yaml` with `gopkg.in/yaml.v3` and writes the generated
files in this directory. It is a separate Go module so it adds no runtime or
test dependency to the main module (`go.mod` is unchanged).

```bash
# regenerate types.gen.go and client.gen.go
make openapi-client

# verify the committed generated files match the spec, then run the tests
make openapi-check
```

Equivalent direct command:

```bash
cd scripts/openapigen
go run . -spec ../../docs/openapi.yaml -out ../../client
# add -check to verify instead of writing
```

The generator rejects non-GET operations, operations without
`x-trickle-read-only: true`, duplicate operation IDs, unresolved `$ref`s and
inline response schemas, so the contract cannot drift from the read-only
surface. `internal/httpapi/openapi_coverage_test.go` additionally compares the
GET `/api/websites...` paths in the spec with the `readRoutes` literal in
`internal/httpapi/server.go`.

Files:

- `client.go` — hand-written runtime: base URL, bearer token, custom
  `*http.Client`, `*APIError` decoding and streaming helpers.
- `types.gen.go` — generated models and enums (including the six click IDs).
- `client.gen.go` — generated query-parameter structs and endpoint methods.
- `doc.go` — package documentation and a `go:generate` directive.

## Usage

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/Motues/trickle/client"
)

func main() {
	c, err := client.NewClient("http://localhost:3000",
		client.WithToken(os.Getenv("TRICKLE_TOKEN")),
		client.WithHTTPClient(&http.Client{Timeout: 30 * time.Second}),
	)
	if err != nil {
		panic(err)
	}
	ctx := context.Background()

	// Repeated filter parameters, range and comparison.
	stats, err := c.GetStats(ctx, "<website-id>", &client.GetStatsParams{
		StartAt: 1736500000000,
		EndAt:   1736586400000,
		Unit:    client.UnitDay,
		Filter:  []string{"path:eq:/pricing", "country:in:CN,US"},
		Match:   client.FilterMatchAll,
		Compare: client.CompareModePrev,
	})
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) {
			fmt.Println(apiErr.StatusCode, apiErr.Code, apiErr.Message, apiErr.RequestID)
		}
		panic(err)
	}
	fmt.Println(stats.Pageviews, stats.Comparison)

	// Click ID dimensions are typed enum values; prop.<key> works via MetricType.
	clicks, err := c.GetMetrics(ctx, "<website-id>", client.MetricTypeGclid, nil)
	if err == nil {
		fmt.Println(clicks.Values)
	}
	_, _ = c.GetMetrics(ctx, "<website-id>", client.MetricType("prop.plan"), nil)

	// CSV exports and SSE return io.ReadCloser: stream and close it yourself.
	body, err := c.ExportAggregate(ctx, "<website-id>", client.AggregateReportOverview,
		&client.ExportAggregateParams{Compare: client.CompareModePrev})
	if err == nil {
		defer body.Close()
		_, _ = io.Copy(os.Stdout, body)
	}

	stream, err := c.StreamRealtime(ctx, "<website-id>", &client.StreamRealtimeParams{Minutes: 5})
	if err == nil {
		defer stream.Close()
		// read SSE frames with bufio.Scanner or an SSE parser
		_ = stream
	}
}
```

Pass `nil` for the params pointer to use the server defaults. A non-nil
`*http.Client` should usually leave `Timeout` unset (or long) for SSE and CSV
streams and rely on the request context instead.

## Error handling

Any non-2xx response returns `*client.APIError`:

```go
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RequestID  string
}
```

`Code` and `Message` come from the standard
`{"error":{"code":"...","message":"..."},"requestId":"..."}` body. When the
body is not JSON, `Code` falls back to the HTTP status string and `Message` to
the trimmed body (or the HTTP status text when the body is empty).

## Streaming

`ExportEvents`, `ExportAggregate`, `StreamRealtime` and `GetBadge` send the
endpoint's `Accept` header and return the successful response body as an
`io.ReadCloser` without buffering it. The caller must close it. `GetBadge`
also accepts the README query token via `GetBadgeParams.Token`.

## Tests

```bash
GOCACHE="$PWD/.gocache" go test ./client/... -count=1
GOCACHE="$PWD/.gocache" go test ./internal/httpapi -run TestOpenAPIReadRouteCoverage -count=1
```
