package httpapi

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/store"
)

type badgeMetric string

const (
	badgeMetricPageviews badgeMetric = "pageviews"
	badgeMetricVisitors  badgeMetric = "visitors"
)

type badgePeriod string

const (
	badgePeriodToday badgePeriod = "today"
	badgePeriod24h   badgePeriod = "24h"
	badgePeriod7d    badgePeriod = "7d"
	badgePeriod30d   badgePeriod = "30d"
)

const maxBadgeLabelRunes = 64

type badgeOptions struct {
	metric      badgeMetric
	period      badgePeriod
	label       string
	customLabel bool
}

// displayLabel returns the custom label when one was supplied, otherwise a
// stable English label that reads well in a README badge.
func (o badgeOptions) displayLabel() string {
	if o.customLabel {
		return o.label
	}
	if o.metric == badgeMetricVisitors {
		return "Visitors"
	}
	return "Pageviews"
}

func hasInvalidXMLRunes(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == 0xfffe || r == 0xffff {
			return true
		}
	}
	return false
}

// parseBadgeOptions validates the small presentation-only query surface. Token
// validation happens before this so an unauthenticated caller cannot probe
// parameter handling.
func parseBadgeOptions(r *http.Request) (badgeOptions, error) {
	query := r.URL.Query()
	opts := badgeOptions{metric: badgeMetricPageviews, period: badgePeriodToday}

	switch raw := query.Get("metric"); raw {
	case "", string(badgeMetricPageviews):
		opts.metric = badgeMetricPageviews
	case string(badgeMetricVisitors):
		opts.metric = badgeMetricVisitors
	default:
		return badgeOptions{}, fmt.Errorf("metric must be pageviews or visitors")
	}

	switch raw := query.Get("period"); raw {
	case "", string(badgePeriodToday):
		opts.period = badgePeriodToday
	case string(badgePeriod24h):
		opts.period = badgePeriod24h
	case string(badgePeriod7d):
		opts.period = badgePeriod7d
	case string(badgePeriod30d):
		opts.period = badgePeriod30d
	default:
		return badgeOptions{}, fmt.Errorf("period must be today, 24h, 7d or 30d")
	}

	if raw := query.Get("label"); raw != "" {
		label := strings.TrimSpace(raw)
		if label != "" {
			if !utf8.ValidString(label) {
				return badgeOptions{}, fmt.Errorf("label must be valid UTF-8")
			}
			if utf8.RuneCountInString(label) > maxBadgeLabelRunes {
				return badgeOptions{}, fmt.Errorf("label is longer than %d characters", maxBadgeLabelRunes)
			}
			if hasInvalidXMLRunes(label) {
				return badgeOptions{}, fmt.Errorf("label contains unsupported control characters")
			}
			opts.label = label
			opts.customLabel = true
		}
	}
	return opts, nil
}

// badgeValue computes the number shown on the badge. today uses the same
// local-day helper as the website list; the rolling periods use the same
// Stats totals as the overview. The range end includes the current second
// (End is exclusive, hence +1) so a visit recorded "now" is not missed.
func (s *Server) badgeValue(ctx context.Context, site *store.Website, opts badgeOptions) (int64, error) {
	if opts.period == badgePeriodToday {
		totals, err := s.analytics.Today(ctx, site)
		if err != nil {
			return 0, err
		}
		if opts.metric == badgeMetricVisitors {
			return totals.Visitors, nil
		}
		return totals.Pageviews, nil
	}

	loc, err := analytics.Location(site.Timezone)
	if err != nil {
		return 0, err
	}
	var duration time.Duration
	switch opts.period {
	case badgePeriod24h:
		duration = 24 * time.Hour
	case badgePeriod7d:
		duration = 7 * 24 * time.Hour
	case badgePeriod30d:
		duration = 30 * 24 * time.Hour
	default:
		return 0, fmt.Errorf("unknown badge period %q", opts.period)
	}
	now := s.analytics.Now()
	end := now.Unix() + 1
	start := end - int64(duration/time.Second)
	stats, err := s.analytics.Stats(ctx, analytics.Query{
		WebsiteID: site.ID,
		Start:     start,
		End:       end,
		Loc:       loc,
	}, false)
	if err != nil {
		return 0, err
	}
	if opts.metric == badgeMetricVisitors {
		return stats.Visitors, nil
	}
	return stats.Pageviews, nil
}

// handleBadge serves a README-friendly SVG badge. It is intentionally outside
// /api: GitHub can embed it with the read-only token in the query string, while
// scripts can keep using Authorization: Bearer. The token itself is never
// logged (access logs record the path only, not the query string) and error
// bodies never include it or the website name.
func (s *Server) handleBadge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	if s.badgeLimit != nil {
		ip := collect.ClientIP(r, s.cfg.ClientIPHeader, s.cfg.TrustedProxies)
		if ok, retry := s.badgeLimit.allow(ip, 1, time.Now()); !ok {
			seconds := int(math.Ceil(retry.Seconds()))
			if seconds < 1 {
				seconds = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			writeError(w, http.StatusTooManyRequests, "too many requests")
			return
		}
	}

	raw := tokenFromBadgeRequest(r)
	if raw == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	token, err := s.authenticateAPIToken(r.Context(), raw)
	if err != nil {
		s.writeTokenAuthError(w, err)
		return
	}

	websiteID := chi.URLParam(r, "websiteID")
	if !tokenAllowsWebsite(token, websiteID) {
		// Do not reveal whether the website exists or its name.
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}

	opts, err := parseBadgeOptions(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	site, err := s.st.GetWebsite(r.Context(), websiteID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		s.writeStoreError(w, err)
		return
	}

	value, err := s.badgeValue(r.Context(), site, opts)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.noteAPITokenUsage(r.Context(), token)

	body := renderBadgeSVG(opts.displayLabel(), strconv.FormatInt(value, 10))
	header := w.Header()
	header.Set("Content-Type", "image/svg+xml; charset=utf-8")
	header.Set("Cache-Control", "public, max-age=60")
	header.Set("Vary", "Authorization")
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := w.Write(body); err != nil {
		s.log.Debug("write badge svg", "err", err)
	}
}

func xmlEscapeText(text string) string {
	var buf bytes.Buffer
	// EscapeText only fails on write errors; a bytes.Buffer never fails.
	_ = xml.EscapeText(&buf, []byte(text))
	return buf.String()
}

// badgeTextWidth estimates the rendered width of 11px sans-serif text. ASCII
// characters use shield-style 6.6px; CJK and other wide runes get 11px.
func badgeTextWidth(text string) float64 {
	width := 0.0
	for _, r := range text {
		if r >= 0x2e80 {
			width += 11
		} else {
			width += 6.6
		}
	}
	return width
}

func badgeSegmentWidth(text string) int {
	width := int(math.Ceil(badgeTextWidth(text))) + 12
	if width < 28 {
		width = 28
	}
	return width
}

func formatBadgeCoord(value float64) string {
	return strconv.FormatFloat(value, 'f', 1, 64)
}

// renderBadgeSVG builds a flat, accessible label/value badge. Both the visible
// text and the title/aria-label pass through XML escaping; width is derived
// from the unescaped display text so entities such as &amp; do not inflate the
// layout.
func renderBadgeSVG(label, value string) []byte {
	labelEsc := xmlEscapeText(label)
	valueEsc := xmlEscapeText(value)
	labelWidth := badgeSegmentWidth(label)
	valueWidth := badgeSegmentWidth(value)
	totalWidth := labelWidth + valueWidth
	labelX := formatBadgeCoord(float64(labelWidth) / 2)
	valueX := formatBadgeCoord(float64(labelWidth) + float64(valueWidth)/2)
	title := labelEsc + ": " + valueEsc

	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" viewBox="0 0 %d 20" role="img" aria-label="%s">
  <title>%s</title>
  <defs><clipPath id="trickle-badge-clip"><rect width="%d" height="20" rx="3"/></clipPath></defs>
  <g clip-path="url(#trickle-badge-clip)">
    <rect width="%d" height="20" fill="#555"/>
    <rect x="%d" width="%d" height="20" fill="#007ec6"/>
  </g>
  <g fill="#fff" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" font-size="11" text-anchor="middle">
    <text x="%s" y="14">%s</text>
    <text x="%s" y="14">%s</text>
  </g>
</svg>
`, totalWidth, totalWidth, title, title, totalWidth,
		labelWidth, labelWidth, valueWidth, labelX, labelEsc, valueX, valueEsc))
}
