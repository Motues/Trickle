package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var generatedRequestIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestRequestIDGeneratedAndEchoed(t *testing.T) {
	s := newTestServer(t)

	status, header, _ := doJSON(t, http.MethodGet, s.ts.URL+"/healthz", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	generated := header.Get("X-Request-ID")
	if !generatedRequestIDPattern.MatchString(generated) {
		t.Fatalf("generated X-Request-ID = %q, want 32 hex characters", generated)
	}

	// A well-formed id from an upstream proxy is preserved end to end.
	const clientID = "req-abc.123:proxy"
	status, header, _ = doJSON(t, http.MethodGet, s.ts.URL+"/healthz", nil,
		map[string]string{"X-Request-ID": clientID})
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if got := header.Get("X-Request-ID"); got != clientID {
		t.Fatalf("echoed X-Request-ID = %q, want %q", got, clientID)
	}
}

func TestRequestIDRejectsInvalidValues(t *testing.T) {
	s := newTestServer(t)

	for i, raw := range []string{
		"bad id",
		"bad;id",
		"bad/id",
		strings.Repeat("a", maxRequestIDLength+1),
	} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			status, header, _ := doJSON(t, http.MethodGet, s.ts.URL+"/healthz", nil,
				map[string]string{"X-Request-ID": raw})
			if status != http.StatusOK {
				t.Fatalf("status = %d", status)
			}
			got := header.Get("X-Request-ID")
			if got == raw {
				t.Fatalf("server echoed invalid id %q", raw)
			}
			if !generatedRequestIDPattern.MatchString(got) {
				t.Fatalf("replacement X-Request-ID = %q, want 32 hex characters", got)
			}
		})
	}
}

func TestErrorResponseIncludesRequestID(t *testing.T) {
	s := newTestServer(t)

	cases := []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{name: "unauthenticated api", method: http.MethodGet, path: "/api/websites/missing", want: http.StatusUnauthorized},
		{name: "unknown api", method: http.MethodGet, path: "/api/nope", want: http.StatusNotFound},
		{name: "unknown method", method: http.MethodPost, path: "/healthz", want: http.StatusMethodNotAllowed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const requestID = "client-request-123"
			status, header, body := doJSON(t, tc.method, s.ts.URL+tc.path, nil,
				map[string]string{"X-Request-ID": requestID})
			if status != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", status, tc.want, body)
			}
			if got := header.Get("X-Request-ID"); got != requestID {
				t.Fatalf("X-Request-ID = %q, want %q", got, requestID)
			}

			var envelope struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
				RequestID string `json:"requestId"`
			}
			if err := json.Unmarshal(body, &envelope); err != nil {
				t.Fatalf("decode error response: %v (%s)", err, body)
			}
			if envelope.Error.Code == "" || envelope.Error.Message == "" {
				t.Fatalf("error envelope lost its existing fields: %s", body)
			}
			if envelope.RequestID != requestID {
				t.Fatalf("requestId = %q, want %q", envelope.RequestID, requestID)
			}
		})
	}
}

func TestAccessLogIncludesRequestID(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s := newTestServerLogging(t, nil, logger)

	const clientID = "log-request-42"
	status, _, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/auth/status", nil,
		map[string]string{"X-Request-ID": clientID})
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if logs := buf.String(); !strings.Contains(logs, "request_id="+clientID) {
		t.Errorf("access log missing inbound request id: %s", logs)
	}

	status, header, _ := doJSON(t, http.MethodGet, s.ts.URL+"/api/auth/status", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	generated := header.Get("X-Request-ID")
	if !generatedRequestIDPattern.MatchString(generated) {
		t.Fatalf("generated X-Request-ID = %q", generated)
	}
	if logs := buf.String(); !strings.Contains(logs, "request_id="+generated) {
		t.Errorf("access log missing generated request id %q: %s", generated, logs)
	}
}
