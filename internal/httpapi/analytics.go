package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/store"
)

// analyticsQuery resolves the website, time range, bucket unit and filters
// shared by most dashboard endpoints. It writes the error response itself and
// reports false when the request is invalid.
func (s *Server) analyticsQuery(w http.ResponseWriter, r *http.Request) (*store.Website, analytics.Query, bool) {
	site, err := s.st.GetWebsite(r.Context(), chi.URLParam(r, "websiteID"))
	if err != nil {
		s.writeStoreError(w, err)
		return nil, analytics.Query{}, false
	}

	loc, err := analytics.Location(site.Timezone)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, analytics.Query{}, false
	}

	now := s.analytics.Now()
	startAt, hasStart, err := parseMillis(r.URL.Query().Get("startAt"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "startAt must be unix milliseconds")
		return nil, analytics.Query{}, false
	}
	endAt, hasEnd, err := parseMillis(r.URL.Query().Get("endAt"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "endAt must be unix milliseconds")
		return nil, analytics.Query{}, false
	}
	if !hasEnd {
		endAt = now.UnixMilli()
	}
	if !hasStart {
		startAt = endAt - int64(24*time.Hour/time.Millisecond)
	}
	if endAt <= startAt {
		writeError(w, http.StatusBadRequest, "endAt must be after startAt")
		return nil, analytics.Query{}, false
	}

	var unit analytics.Unit
	if raw := r.URL.Query().Get("unit"); raw != "" {
		unit, err = analytics.ParseUnit(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "unit must be hour, day, week or month")
			return nil, analytics.Query{}, false
		}
	}

	filters, err := parseFilters(r.URL.Query()["filter"])
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, analytics.Query{}, false
	}
	matchMode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("match")))
	if matchMode != "" && matchMode != analytics.FilterMatchAll && matchMode != analytics.FilterMatchAny {
		writeError(w, http.StatusBadRequest, "match must be all or any")
		return nil, analytics.Query{}, false
	}

	q := analytics.Query{
		WebsiteID: site.ID,
		Start:     startAt / 1000,
		End:       (endAt + 999) / 1000,
		Unit:      unit,
		Loc:       loc,
		Filters:   filters,
		Search:    strings.TrimSpace(r.URL.Query().Get("search")),
		Match:     matchMode,
	}
	return site, q, true
}

func parseFilters(raw []string) ([]analytics.Filter, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > 10 {
		return nil, fmt.Errorf("too many filters (max 10)")
	}
	filters := make([]analytics.Filter, 0, len(raw))
	for _, item := range raw {
		f, err := analytics.ParseFilter(item)
		if err != nil {
			return nil, err
		}
		filters = append(filters, f)
	}
	return filters, nil
}

func parseMillis(raw string) (int64, bool, error) {
	if raw == "" {
		return 0, false, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return 0, false, errors.New("invalid timestamp")
	}
	// Be forgiving: values below 1e12 are seconds, not milliseconds.
	if value < 1_000_000_000_000 {
		value *= 1000
	}
	return value, true, nil
}

func queryInt(r *http.Request, key string, fallback int) (int, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return value, nil
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}
	compare, ok := parseCompareParam(w, r)
	if !ok {
		return
	}

	stats, err := s.analytics.StatsMode(r.Context(), q, compare)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.writeCachedJSON(w, r, stats)
}

// handleOverview serves the dashboard overview in one response: stats (with
// the previous period when compare=prev), the pageviews series, ten top-10
// dimension breakdowns and the full country list for the map. It accepts the
// same startAt/endAt/unit/filter/search parameters as the dedicated endpoints,
// and its sections are identical to what those endpoints return.
func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}
	compare, ok := parseCompareParam(w, r)
	if !ok {
		return
	}

	result, err := s.analytics.OverviewMode(r.Context(), q, compare)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.writeCachedJSON(w, r, result)
}

func (s *Server) handlePageviews(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}
	compare, ok := parseCompareParam(w, r)
	if !ok {
		return
	}
	result, err := s.analytics.PageviewsMode(r.Context(), q, compare)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.writeCachedJSON(w, r, result)
}

// parseCompareParam validates compare=prev|yoy for the admin analytics routes.
// An absent value disables comparison.
func parseCompareParam(w http.ResponseWriter, r *http.Request) (analytics.CompareMode, bool) {
	mode, err := analytics.ParseCompare(r.URL.Query().Get("compare"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "compare must be prev or yoy")
		return analytics.CompareNone, false
	}
	return mode, true
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}

	typ := strings.TrimSpace(r.URL.Query().Get("type"))
	if typ == "" {
		writeError(w, http.StatusBadRequest, "type is required")
		return
	}
	limit, err := queryInt(r, "limit", 20)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	values, err := s.analytics.Metrics(r.Context(), q, analytics.MetricsQuery{
		Type:   typ,
		Limit:  limit,
		Offset: offset,
		Search: strings.TrimSpace(r.URL.Query().Get("search")),
	})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.writeCachedJSON(w, r, map[string]any{"type": typ, "values": values})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}

	page, err := queryInt(r, "page", 1)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	pageSize, err := queryInt(r, "pageSize", 50)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	result, err := s.analytics.Events(r.Context(), q, analytics.EventsQuery{
		Page:     page,
		PageSize: pageSize,
		Cursor:   strings.TrimSpace(r.URL.Query().Get("cursor")),
		Event:    strings.TrimSpace(r.URL.Query().Get("event")),
		Type:     strings.TrimSpace(r.URL.Query().Get("type")),
		Search:   q.Search,
	})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleVitals serves the Core Web Vitals panel. The page cap and minimum
// sample threshold default in the analytics service; explicit zero or negative
// values also select those defaults.
func (s *Server) handleVitals(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}

	limit, err := queryInt(r, "limit", 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	minSamples, err := queryInt(r, "minSamples", 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	result, err := s.analytics.Vitals(r.Context(), q, analytics.VitalsQuery{
		PageLimit:  limit,
		MinSamples: minSamples,
	})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.writeCachedJSON(w, r, result)
}

// handleAITraffic serves the AI traffic report: AI visit totals, trend and
// provider/entry-page/channel/detection breakdowns.
func (s *Server) handleAITraffic(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}
	limit, err := queryInt(r, "limit", 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.analytics.AITraffic(r.Context(), q, analytics.AITrafficQuery{Limit: limit})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.writeCachedJSON(w, r, result)
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}

	page, err := queryInt(r, "page", 1)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	pageSize, err := queryInt(r, "pageSize", 20)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	result, err := s.analytics.Sessions(r.Context(), q, analytics.SessionsQuery{
		Page:     page,
		PageSize: pageSize,
		Cursor:   strings.TrimSpace(r.URL.Query().Get("cursor")),
		Search:   q.Search,
	})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleEventProperties(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}
	event := strings.TrimSpace(r.URL.Query().Get("event"))
	if event == "" {
		writeError(w, http.StatusBadRequest, "event is required")
		return
	}
	limit, err := queryInt(r, "limit", 20)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	keys, err := s.analytics.EventProperties(r.Context(), q, event, limit)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": event, "keys": keys})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}

	result, err := s.analytics.Session(r.Context(), websiteID, chi.URLParam(r, "sessionID"))
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleRealtime(w http.ResponseWriter, r *http.Request) {
	site, err := s.st.GetWebsite(r.Context(), chi.URLParam(r, "websiteID"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	loc, err := analytics.Location(site.Timezone)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	minutes, err := queryInt(r, "minutes", 5)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	result, err := s.analytics.Realtime(r.Context(), site.ID, loc, minutes)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

const (
	realtimeStreamInterval     = 5 * time.Second
	realtimeStreamWriteTimeout = 5 * time.Second
)

// handleRealtimeStream pushes the realtime snapshot over Server-Sent Events.
// It validates and builds the first snapshot before committing headers so bad
// parameters still produce a JSON 4xx/5xx. Every write gets a short deadline
// so a slow client is disconnected instead of pinning a goroutine forever.
func (s *Server) handleRealtimeStream(w http.ResponseWriter, r *http.Request) {
	site, err := s.st.GetWebsite(r.Context(), chi.URLParam(r, "websiteID"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	loc, err := analytics.Location(site.Timezone)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	minutes, err := queryInt(r, "minutes", 5)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	first, err := s.analytics.Realtime(r.Context(), site.ID, loc, minutes)
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Time{})

	writeEvent := func(snapshot *analytics.Realtime, initial bool) error {
		payload, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		if err := controller.SetWriteDeadline(time.Now().Add(realtimeStreamWriteTimeout)); err != nil {
			return err
		}
		if initial {
			if _, err := fmt.Fprint(w, "retry: 3000\n"); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "event: realtime\ndata: %s\n\n", payload); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	if err := writeEvent(first, true); err != nil {
		return
	}

	ticker := time.NewTicker(realtimeStreamInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			snapshot, err := s.analytics.Realtime(r.Context(), site.ID, loc, minutes)
			if err != nil {
				return
			}
			if err := writeEvent(snapshot, false); err != nil {
				return
			}
		}
	}
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	site, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}

	exportType := strings.TrimSpace(r.URL.Query().Get("type"))
	// Validate and prepare the query before committing any response headers:
	// an invalid range/type/filter must be a 4xx JSON error, never a 200 with
	// an empty or truncated CSV body.
	plan, err := s.analytics.PrepareExport(r.Context(), q, analytics.ExportQuery{
		Type:  exportType,
		Event: strings.TrimSpace(r.URL.Query().Get("event")),
	})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	defer plan.Close()

	filename := fmt.Sprintf("trickle-%s.csv", site.ID[:8])
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if s.exportStream != nil {
		err = s.exportStream(w, plan)
	} else {
		err = plan.Stream(w)
	}
	if err != nil {
		s.log.Error("export csv", "website", site.ID, "err", err)
		// Headers and possibly some rows are already on the wire. Abort the
		// connection instead of finishing normally, so the client can tell the
		// download is incomplete.
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) writeAnalyticsError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, analytics.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, analytics.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, context.Canceled):
		writeError(w, http.StatusRequestTimeout, "request canceled")
	default:
		s.log.Error("analytics query failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

// writeCachedJSON serves stats/pageviews/metrics/vitals/overview from the 30 s
// cache when possible and stores a freshly built payload otherwise.
func (s *Server) writeCachedJSON(w http.ResponseWriter, r *http.Request, payload any) {
	key := r.URL.RequestURI()
	if body, ok := s.cache.get(key); ok {
		writeJSONBytes(w, body)
		return
	}

	body, err := json.Marshal(payload)
	if err != nil {
		s.log.Error("encode analytics response", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.cache.set(key, body)
	writeJSONBytes(w, body)
}

func writeJSONBytes(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
