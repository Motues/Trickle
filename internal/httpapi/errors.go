package httpapi

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/analytics"
)

// handleErrors serves the browser error overview when error monitoring is
// enabled. It returns an empty payload with errorsEnabled=false when disabled.
func (s *Server) handleErrors(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}
	if !s.cfg.ErrorsEnabled {
		writeJSON(w, http.StatusOK, analytics.ErrorsResult{
			Range:    q.RangeInfo(),
			Groups:   []analytics.ErrorGroup{},
			Series:   []analytics.ErrorTrendPoint{},
			Releases: []analytics.ErrorDimension{},
			Pages:    []analytics.ErrorDimension{},
			Browsers: []analytics.ErrorDimension{},
		})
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
	result, err := s.analytics.Errors(r.Context(), q, analytics.ErrorsQuery{
		Fingerprint: strings.TrimSpace(r.URL.Query().Get("fingerprint")),
		Release:     strings.TrimSpace(r.URL.Query().Get("release")),
		Page:        strings.TrimSpace(r.URL.Query().Get("page")),
		Browser:     strings.TrimSpace(r.URL.Query().Get("browser")),
		Search:      strings.TrimSpace(r.URL.Query().Get("search")),
		Limit:       limit,
		Offset:      offset,
	})
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleErrorDetail(w http.ResponseWriter, r *http.Request) {
	_, q, ok := s.analyticsQuery(w, r)
	if !ok {
		return
	}
	if !s.cfg.ErrorsEnabled {
		writeError(w, http.StatusNotFound, "error monitoring is disabled")
		return
	}
	result, err := s.analytics.ErrorDetail(r.Context(), q, chi.URLParam(r, "fingerprint"))
	if err != nil {
		s.writeAnalyticsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
