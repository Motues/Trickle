package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/analytics"
	"github.com/Motues/trickle/internal/store"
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
			Range:        q.RangeInfo(),
			Groups:       []analytics.ErrorGroup{},
			Series:       []analytics.ErrorTrendPoint{},
			Releases:     []analytics.ErrorDimension{},
			Pages:        []analytics.ErrorDimension{},
			Browsers:     []analytics.ErrorDimension{},
			Environments: []analytics.ErrorDimension{},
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
		Environment: strings.TrimSpace(r.URL.Query().Get("environment")),
		Status:      strings.TrimSpace(r.URL.Query().Get("status")),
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

type updateErrorStatusRequest struct {
	Status string `json:"status"`
}

type updateErrorStatusResponse struct {
	Fingerprint string `json:"fingerprint"`
	Status      string `json:"status"`
	UpdatedAt   int64  `json:"updatedAt"`
}

// handleUpdateErrorStatus persists the triage status of one error fingerprint.
// It is mounted in the admin session group, so read-only API tokens cannot
// reach it. Only fingerprints with at least one stored occurrence are valid.
func (s *Server) handleUpdateErrorStatus(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !s.cfg.ErrorsEnabled {
		writeError(w, http.StatusNotFound, "error monitoring is disabled")
		return
	}

	fingerprint := strings.TrimSpace(chi.URLParam(r, "fingerprint"))
	if !store.ValidErrorFingerprint(fingerprint) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req updateErrorStatusRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !store.ValidErrorStatus(req.Status) {
		writeError(w, http.StatusBadRequest, "status must be unresolved, resolved or ignored")
		return
	}

	exists, err := s.st.ErrorFingerprintExists(r.Context(), websiteID, fingerprint)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "not found")
		return
	}

	updatedAt, err := s.st.UpdateErrorIssue(r.Context(), websiteID, fingerprint, req.Status)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updateErrorStatusResponse{
		Fingerprint: fingerprint,
		Status:      req.Status,
		UpdatedAt:   updatedAt * 1000,
	})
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
