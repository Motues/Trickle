// Package client is a thin, typed Go client for the Trickle read-only HTTP API.
//
// The request and response types and the endpoint methods in types.gen.go and
// client.gen.go are generated from docs/openapi.yaml by scripts/openapigen;
// this file contains the hand-written runtime (base URL, bearer token, error
// decoding and streaming support).
//
// A client authenticates with a read-only API token created in the dashboard:
//
//	c, err := client.NewClient("http://localhost:3000", client.WithToken(os.Getenv("TRICKLE_TOKEN")))
//	if err != nil { ... }
//	stats, err := c.GetStats(ctx, websiteID, &client.GetStatsParams{
//		StartAt: 1736500000000,
//		EndAt:   1736586400000,
//		Filter:  []string{"path:eq:/pricing", "country:in:CN,US"},
//	})
//
// JSON error responses are returned as *APIError, which carries the HTTP status,
// the error code and message from the standard {"error":{...}} body and the
// optional requestId. CSV, SSE and badge endpoints return the response body as
// an io.ReadCloser so exports and streams are never buffered in memory; the
// caller must close it.
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Version is the client version reported in the default User-Agent header.
const Version = "0.1.0"

// DefaultUserAgent is sent when WithUserAgent is not supplied.
const DefaultUserAgent = "trickle-go-client/" + Version

// maxErrorBody bounds how much of a non-2xx response body is read while
// decoding an APIError.
const maxErrorBody = 1 << 20

// Client is a read-only Trickle API client. It is safe for concurrent use when
// its HTTPClient is.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
	userAgent  string
}

// Option configures a Client.
type Option func(*Client) error

// WithToken sets the read-only API token sent as Authorization: Bearer <token>.
// An empty token leaves requests unauthenticated (useful only with a custom
// transport that injects a dashboard session cookie).
func WithToken(token string) Option {
	return func(c *Client) error {
		c.token = strings.TrimSpace(token)
		return nil
	}
}

// WithHTTPClient replaces the HTTP client. A nil value is rejected.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) error {
		if hc == nil {
			return errors.New("client: nil http.Client")
		}
		c.httpClient = hc
		return nil
	}
}

// WithUserAgent overrides the User-Agent header. An empty value disables it.
func WithUserAgent(ua string) Option {
	return func(c *Client) error {
		c.userAgent = strings.TrimSpace(ua)
		return nil
	}
}

// NewClient creates a client for baseURL, for example http://localhost:3000.
// baseURL must be an absolute http(s) URL without a query or fragment; a path
// prefix (for example https://example.com/trickle) is preserved.
func NewClient(baseURL string, opts ...Option) (*Client, error) {
	c := &Client{
		httpClient: &http.Client{},
		userAgent:  DefaultUserAgent,
	}
	if err := c.setBaseURL(baseURL); err != nil {
		return nil, err
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(c); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (c *Client) setBaseURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("client: base URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("client: invalid base URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("client: base URL scheme must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("client: base URL host is required")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("client: base URL must not contain a query or fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	c.baseURL = strings.TrimRight(u.String(), "/")
	return nil
}

// BaseURL returns the normalized base URL.
func (c *Client) BaseURL() string { return c.baseURL }

// HTTPClient returns the HTTP client used for requests.
func (c *Client) HTTPClient() *http.Client { return c.httpClient }

// APIError is returned for any non-2xx response. It decodes the standard
// Trickle error body {"error":{"code":"...","message":"..."},"requestId":"..."}
// and falls back to the HTTP status and raw body when the body is not JSON.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RequestID  string
}

// Error implements the error interface.
func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		if e.Code != "" {
			return fmt.Sprintf("trickle: HTTP %d (code %s)", e.StatusCode, e.Code)
		}
		return fmt.Sprintf("trickle: HTTP %d", e.StatusCode)
	}
	if e.Code == "" || e.Code == strconv.Itoa(e.StatusCode) {
		return fmt.Sprintf("trickle: HTTP %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("trickle: HTTP %d %s: %s", e.StatusCode, e.Code, e.Message)
}

type errorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	RequestID string `json:"requestId"`
}

func parseAPIError(resp *http.Response) *APIError {
	apiErr := &APIError{StatusCode: resp.StatusCode}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if err != nil {
		body = nil
	}
	trimmed := strings.TrimSpace(string(body))
	var env errorEnvelope
	if len(trimmed) > 0 && json.Unmarshal([]byte(trimmed), &env) == nil && (env.Error.Code != "" || env.Error.Message != "") {
		apiErr.Code = env.Error.Code
		apiErr.Message = env.Error.Message
		apiErr.RequestID = env.RequestID
	} else {
		apiErr.Code = strconv.Itoa(resp.StatusCode)
		if trimmed != "" {
			apiErr.Message = trimmed
		} else {
			apiErr.Message = http.StatusText(resp.StatusCode)
		}
	}
	if apiErr.Code == "" {
		apiErr.Code = strconv.Itoa(resp.StatusCode)
	}
	if apiErr.Message == "" {
		apiErr.Message = http.StatusText(resp.StatusCode)
	}
	return apiErr
}

func (c *Client) newRequest(ctx context.Context, method, path string, query url.Values, accept string) (*http.Request, error) {
	if ctx == nil {
		return nil, errors.New("client: nil context")
	}
	rawURL := c.baseURL + path
	if len(query) > 0 {
		rawURL += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	return req, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, accept string, out any) error {
	req, err := c.newRequest(ctx, method, path, query, accept)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAPIError(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("client: decode response: %w", err)
	}
	return nil
}

// doStream sends a request and returns the body of a successful response
// without reading it. Non-2xx responses are decoded into *APIError and closed.
func (c *Client) doStream(ctx context.Context, method, path string, query url.Values, accept string) (io.ReadCloser, error) {
	req, err := c.newRequest(ctx, method, path, query, accept)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, parseAPIError(resp)
	}
	return resp.Body, nil
}

func setQuery(q url.Values, key, value string) {
	if value != "" {
		q.Set(key, value)
	}
}

func setQueryInt(q url.Values, key string, value int64) {
	if value != 0 {
		q.Set(key, strconv.FormatInt(value, 10))
	}
}

func addQuery(q url.Values, key string, values []string) {
	for _, v := range values {
		q.Add(key, v)
	}
}
