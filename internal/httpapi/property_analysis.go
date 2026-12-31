package httpapi

import (
	"net/http"
	"strings"

	"github.com/Motues/trickle/internal/analytics"
)

// handlePropertyAnalysis serves GET /api/websites/{websiteID}/properties/analysis:
// the property detail view for one custom event and one property key. It
// accepts the common analytics range/filter parameters (via analyticsQuery),
// plus event (required), key (required) and limit (top values, default and max
// 100). The property key is matched verbatim and always bound as a SQL
// parameter, so it may contain spaces or punctuation.
func (s *Server) handlePropertyAnalysis(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}

	event := strings.TrimSpace(r.URL.Query().Get("event"))
	if event == "" {
		writeError(w, http.StatusBadRequest, "event is required")
		return
	}
	// Do not trim the key: leading/trailing spaces are valid key characters.
	// Length and empty-key validation live in the analytics service.
	key := r.URL.Query().Get("key")
	if key == "" {
		writeError(w, http.StatusBadRequest, "key is required")
		return
	}
	limit, err := queryInt(r, "limit", 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	result, err := s.analytics.PropertyAnalysis(r.Context(), q, analytics.PropertyAnalysisQuery{
		Event: event,
		Key:   key,
		Limit: limit,
	})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	s.writeCachedJSON(w, r, result)
}
