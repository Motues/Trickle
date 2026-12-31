package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/store"
)

type segmentResponse struct {
	ID        string   `json:"id"`
	WebsiteID *string  `json:"websiteId"`
	Name      string   `json:"name"`
	Filters   []string `json:"filters"`
	Match     string   `json:"match"`
	CreatedAt int64    `json:"createdAt"`
	UpdatedAt int64    `json:"updatedAt"`
}

func segmentToResponse(segment *store.SavedSegment) segmentResponse {
	filters := segment.Filters
	if filters == nil {
		filters = []string{}
	}
	return segmentResponse{
		ID:        segment.ID,
		WebsiteID: segment.WebsiteID,
		Name:      segment.Name,
		Filters:   append([]string{}, filters...),
		Match:     segment.Match,
		CreatedAt: segment.CreatedAt * 1000,
		UpdatedAt: segment.UpdatedAt * 1000,
	}
}

type segmentListResponse struct {
	Data []segmentResponse `json:"data"`
}

// handleListSegments returns global segments plus the segments of one website
// when the websiteId query parameter is present.
func (s *Server) handleListSegments(w http.ResponseWriter, r *http.Request) {
	websiteID := strings.TrimSpace(r.URL.Query().Get("websiteId"))
	if websiteID != "" {
		if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
			s.writeStoreError(w, err)
			return
		}
	}
	segments, err := s.st.ListSegments(r.Context(), websiteID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	data := make([]segmentResponse, 0, len(segments))
	for i := range segments {
		data = append(data, segmentToResponse(&segments[i]))
	}
	writeJSON(w, http.StatusOK, segmentListResponse{Data: data})
}

type createSegmentRequest struct {
	WebsiteID string   `json:"websiteId"`
	Name      string   `json:"name"`
	Filters   []string `json:"filters"`
	Match     string   `json:"match"`
}

func (s *Server) handleCreateSegment(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req createSegmentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	filters, err := canonicalShareFilters(req.Filters)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	segment, err := s.st.CreateSegment(r.Context(), store.SavedSegmentInput{
		WebsiteID: strings.TrimSpace(req.WebsiteID),
		Name:      req.Name,
		Filters:   filters,
		Match:     req.Match,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, segmentToResponse(segment))
}

type updateSegmentRequest struct {
	Name    *string   `json:"name"`
	Filters *[]string `json:"filters"`
	Match   *string   `json:"match"`
}

func (s *Server) handleUpdateSegment(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req updateSegmentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	var filters *[]string
	if req.Filters != nil {
		canonical, err := canonicalShareFilters(*req.Filters)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		filters = &canonical
	}
	if req.Name == nil && filters == nil && req.Match == nil {
		writeError(w, http.StatusBadRequest, "name, filters or match is required")
		return
	}
	segment, err := s.st.UpdateSegment(r.Context(), chi.URLParam(r, "segmentID"), store.SavedSegmentUpdate{
		Name:    req.Name,
		Filters: filters,
		Match:   req.Match,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, segmentToResponse(segment))
}

func (s *Server) handleDeleteSegment(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteSegment(r.Context(), chi.URLParam(r, "segmentID")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.writeStoreError(w, err)
			return
		}
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
