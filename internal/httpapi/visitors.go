package httpapi

import (
	"net/http"
	"strings"

	"github.com/Motues/trickle/internal/analytics"
)

// handleVisitorProfile serves the read-only cross-session view for one
// distinct ID. Sessions and the merged timeline are paginated independently.
func (s *Server) handleVisitorProfile(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}
	distinctID := strings.TrimSpace(r.URL.Query().Get("distinctId"))
	if distinctID == "" {
		writeError(w, http.StatusBadRequest, "distinctId is required")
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
	timelinePage, err := queryInt(r, "timelinePage", 1)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	timelinePageSize, err := queryInt(r, "timelinePageSize", 20)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := s.analytics.VisitorProfile(r.Context(), q, analytics.VisitorQuery{
		DistinctID:       distinctID,
		Page:             page,
		PageSize:         pageSize,
		TimelinePage:     timelinePage,
		TimelinePageSize: timelinePageSize,
	})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
