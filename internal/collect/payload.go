package collect

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Collection request types, matching Umami's tracker.
const (
	TypeEvent       = "event"
	TypeIdentify    = "identify"
	TypePerformance = "performance"
	TypeError       = "error"
)

// ErrInvalidPayload is returned for malformed or unsupported requests.
var ErrInvalidPayload = errors.New("collect: invalid payload")

// ErrWebsiteNotFound is returned when the tracker references an unknown or
// deleted website.
var ErrWebsiteNotFound = errors.New("collect: website not found")

// MaxBodyBytes caps a single collection request. Normal events are well under
// 2 KB; browser error reports may carry a stack trace, and the tracker caps its
// error body at 48 KB, so 64 KB keeps valid error reports deliverable while
// still bounding allocation.
const MaxBodyBytes = 64 << 10

// Payload mirrors the JSON body the Umami tracker sends. Unknown fields are
// ignored on purpose: the tracker may add fields in a patch release.
type Payload struct {
	Website   string          `json:"website"`
	Hostname  string          `json:"hostname"`
	Screen    string          `json:"screen"`
	Language  string          `json:"language"`
	Title     string          `json:"title"`
	URL       string          `json:"url"`
	Referrer  string          `json:"referrer"`
	Tag       string          `json:"tag"`
	ID        string          `json:"id"`
	Salt      string          `json:"salt"`
	Name      string          `json:"name"`
	Data      json.RawMessage `json:"data"`
	Timestamp int64           `json:"timestamp"`
	// Browser error reports (type=error). Name doubles as the exception name for
	// error requests and the custom event name for event requests.
	EventID     string          `json:"eventId"`
	Message     string          `json:"message"`
	Stack       string          `json:"stack"`
	Handled     *bool           `json:"handled"`
	Release     string          `json:"release"`
	Environment string          `json:"environment"`
	Tags        json.RawMessage `json:"tags"`
	Fingerprint []string        `json:"fingerprint"`

	// Web vitals, present on performance events.
	LCP      *float64 `json:"lcp"`
	INP      *float64 `json:"inp"`
	CLS      *float64 `json:"cls"`
	FCP      *float64 `json:"fcp"`
	TTFB     *float64 `json:"ttfb"`
	Duration *float64 `json:"duration"`
}

// Request is the envelope the tracker posts to /api/send.
type Request struct {
	Type    string  `json:"type"`
	Payload Payload `json:"payload"`
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Validate checks the envelope and the fields we rely on.
func (r *Request) Validate() error {
	switch r.Type {
	case TypeError:
		return nil
	case TypeEvent, TypeIdentify, TypePerformance:
	default:
		return fmt.Errorf("%w: unknown type %q", ErrInvalidPayload, r.Type)
	}

	website := strings.TrimSpace(r.Payload.Website)
	if website != "" {
		if !uuidPattern.MatchString(website) {
			return fmt.Errorf("%w: website is not a UUID", ErrInvalidPayload)
		}
	} else if strings.TrimSpace(r.Payload.URL) == "" && strings.TrimSpace(r.Payload.Hostname) == "" {
		// A snippet may omit data-website-id and let the collector identify the
		// site from the page hostname, but then it must send one of the two
		// fields the hostname is derived from.
		return fmt.Errorf("%w: missing website", ErrInvalidPayload)
	}
	if r.Type == TypeEvent || r.Type == TypePerformance {
		if r.Payload.URL == "" {
			return fmt.Errorf("%w: missing url", ErrInvalidPayload)
		}
	}
	return nil
}

// Props normalises the custom-event / identify properties into a JSON object
// string. Missing data becomes "{}" so the column always holds valid JSON.
func (r *Request) Props(maxBytes int) (string, error) {
	return normalizeProps(r.Payload.Data, maxBytes)
}

func normalizeProps(raw json.RawMessage, maxBytes int) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "{}", nil
	}
	if len(trimmed) > maxBytes {
		return "", fmt.Errorf("%w: properties exceed %d bytes", ErrInvalidPayload, maxBytes)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", fmt.Errorf("%w: properties must be a JSON object", ErrInvalidPayload)
	}
	return trimmed, nil
}

// trunc cuts a string to at most n bytes without splitting a UTF-8 rune.
func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n]
}
