package collect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/internal/store"
)

const (
	defaultErrorRatePerMinute = 60
	maxErrorMessageBytes      = 500
	maxErrorStackBytes        = 8000
	maxErrorNameBytes         = 100
	maxErrorReleaseBytes      = 100
	maxErrorEnvironmentBytes  = 50
	maxErrorPageBytes         = 500
	maxErrorTags              = 20
	maxErrorTagKeyBytes       = 50
	maxErrorTagValueBytes     = 200
)

var (
	errorEmailRe        = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	errorJWTRe          = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`)
	errorBearerRe       = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`)
	errorSecretPairRe   = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|authorization|api[_-]?key|access[_-]?token|cookie|session|sid|credit[_-]?card)\s*[:=]\s*[^\s,;&]+`)
	errorURLQueryRe     = regexp.MustCompile(`(https?://[^\s?#)]+)\?[^\s)]*`)
	errorCardLikeRe     = regexp.MustCompile(`\b(?:\d[ -]*?){13,16}\b`)
	errorSensitiveTagRe = regexp.MustCompile(`(?i)password|passwd|secret|token|authorization|cookie|email|api[_-]?key|credential`)
)

// scrubErrorText removes common secrets from error text before storage. The
// tracker scrubs in the browser already; this server-side pass protects the
// database from custom clients and older tracker builds.
func scrubErrorText(value string, limit int) string {
	if value == "" {
		return ""
	}
	text := errorURLQueryRe.ReplaceAllString(value, "$1?[redacted]")
	text = errorBearerRe.ReplaceAllString(text, "Bearer [redacted]")
	text = errorJWTRe.ReplaceAllString(text, "[token]")
	text = errorEmailRe.ReplaceAllString(text, "[email]")
	text = errorSecretPairRe.ReplaceAllString(text, "$1=[redacted]")
	text = errorCardLikeRe.ReplaceAllString(text, "[redacted]")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return trunc(text, limit)
}

func errorPagePath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/"
	}
	if parsed, err := url.Parse(raw); err == nil && parsed.Path != "" {
		return trunc(scrubErrorText(parsed.Path, maxErrorPageBytes), maxErrorPageBytes)
	}
	return trunc(scrubErrorText(raw, maxErrorPageBytes), maxErrorPageBytes)
}

func sanitizeErrorTags(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "{}"
	}
	var input map[string]any
	if err := json.Unmarshal([]byte(trimmed), &input); err != nil {
		return "{}"
	}
	if len(input) == 0 {
		return "{}"
	}
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) > maxErrorTags {
		keys = keys[:maxErrorTags]
	}
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		cleanKey := trunc(scrubErrorText(key, maxErrorTagKeyBytes), maxErrorTagKeyBytes)
		if cleanKey == "" {
			continue
		}
		if errorSensitiveTagRe.MatchString(key) {
			out[cleanKey] = "[redacted]"
			continue
		}
		var text string
		switch value := input[key].(type) {
		case string:
			text = value
		default:
			encoded, _ := json.Marshal(value)
			text = string(encoded)
		}
		out[cleanKey] = trunc(scrubErrorText(text, maxErrorTagValueBytes), maxErrorTagValueBytes)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func firstStackFrame(stack string) string {
	for _, line := range strings.Split(stack, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

// errorFingerprint groups equivalent exceptions. An explicit fingerprint array
// from the tracker wins; otherwise name, message, the first stack frame, page
// path, release and environment determine the group.
func errorFingerprint(payload *Payload, name, message, stack, page, release, environment string) string {
	hash := sha256.New()
	if len(payload.Fingerprint) > 0 {
		hash.Write([]byte("explicit\x00"))
		for i, part := range payload.Fingerprint {
			if i >= 5 {
				break
			}
			hash.Write([]byte(scrubErrorText(part, 200)))
			hash.Write([]byte{0})
		}
	} else {
		for _, part := range []string{name, message, firstStackFrame(stack), page, release, environment} {
			hash.Write([]byte(part))
			hash.Write([]byte{0})
		}
	}
	return hex.EncodeToString(hash.Sum(nil))[:32]
}

func (c *Collector) allowErrorReport(siteID string, nowUnix int64) bool {
	limit := c.opts.ErrorRatePerMinute
	if limit <= 0 {
		limit = defaultErrorRatePerMinute
	}
	minute := nowUnix / 60
	c.errorMu.Lock()
	defer c.errorMu.Unlock()
	window := c.errorWindows[siteID]
	if window.minute != minute {
		window = errorWindow{minute: minute}
	}
	if window.count >= limit {
		return false
	}
	window.count++
	if len(c.errorWindows) > 2048 {
		for key, value := range c.errorWindows {
			if value.minute != minute {
				delete(c.errorWindows, key)
			}
		}
		if len(c.errorWindows) > 2048 {
			c.errorWindows = make(map[string]errorWindow, 16)
		}
	}
	c.errorWindows[siteID] = window
	return true
}

func (c *Collector) handleError(ctx context.Context, req *Request, client Client) (*Result, error) {
	now := c.now()
	payload := &req.Payload
	site, err := c.siteFor(ctx, payload)
	if err != nil {
		if errors.Is(err, ErrWebsiteNotFound) && strings.TrimSpace(payload.Website) == "" {
			c.logUnconfiguredDomain(payloadHost(payload), payload.URL, client.IP)
		}
		return nil, err
	}
	if c.opts.IgnoreLocalhost && client.IsLocal() {
		return &Result{Bot: true}, nil
	}
	if !c.opts.DisableBotCheck && IsBotUA(client.UserAgent) {
		return &Result{Bot: true}, nil
	}
	ua := ParseUserAgent(client.UserAgent)
	if ua.Bot && !c.opts.DisableBotCheck {
		return &Result{Bot: true}, nil
	}
	country, _, _ := c.geo.Lookup(client.IP)
	if c.isFiltered(ctx, site.ID, client, country, payload) {
		return &Result{Noop: true}, nil
	}
	if !c.allowErrorReport(site.ID, now.Unix()) {
		return &Result{Noop: true}, nil
	}

	sessionID, visitID := c.resolveIdentity(site.ID, client, payload.Salt, now)

	name := scrubErrorText(strings.TrimSpace(payload.Name), maxErrorNameBytes)
	if name == "" {
		name = "Error"
	}
	message := scrubErrorText(payload.Message, maxErrorMessageBytes)
	stack := scrubErrorText(payload.Stack, maxErrorStackBytes)
	page := errorPagePath(payload.URL)
	release := scrubErrorText(payload.Release, maxErrorReleaseBytes)
	environment := scrubErrorText(payload.Environment, maxErrorEnvironmentBytes)
	if environment == "" {
		environment = "production"
	}
	fingerprint := errorFingerprint(payload, name, message, stack, page, release, environment)
	handled := true
	if payload.Handled != nil {
		handled = *payload.Handled
	}
	tags := sanitizeErrorTags(payload.Tags)

	eventID := strings.TrimSpace(payload.EventID)
	var eventKey string
	if eventID != "" {
		eventKey = "err:" + trunc(eventID, 100)
	} else {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d|%s", site.ID, fingerprint, sessionID, now.Unix(), message)))
		eventKey = "err:" + hex.EncodeToString(sum[:])[:40]
	}

	event := &store.ErrorEvent{
		WebsiteID:   site.ID,
		SessionID:   sessionID,
		VisitID:     visitID,
		CreatedAt:   now.Unix(),
		Fingerprint: fingerprint,
		Name:        name,
		Message:     message,
		Stack:       stack,
		PagePath:    page,
		Release:     release,
		Environment: environment,
		Browser:     ua.Browser,
		OS:          ua.OS,
		Device:      ua.Device,
		Country:     country,
		Handled:     handled,
		Tags:        tags,
		EventKey:    eventKey,
	}
	item := ingest.Item{Error: event}
	if err := c.ing.Submit(ctx, item); err != nil {
		return nil, err
	}
	return &Result{
		SessionID: sessionID,
		VisitID:   visitID,
		Cache: c.signer.sign(cachePayload{
			Website:   site.ID,
			SessionID: sessionID,
			VisitID:   visitID,
			IssuedAt:  now.Unix(),
		}),
	}, nil
}
