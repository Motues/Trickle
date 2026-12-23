package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/store"
)

type annotationResponse struct {
	ID          string `json:"id"`
	WebsiteID   string `json:"websiteId"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Category    string `json:"category"`
	At          int64  `json:"at"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}

func annotationToResponse(annotation *store.Annotation) annotationResponse {
	return annotationResponse{
		ID:          annotation.ID,
		WebsiteID:   annotation.WebsiteID,
		Title:       annotation.Title,
		Description: annotation.Description,
		Category:    annotation.Category,
		At:          annotation.At * 1000,
		CreatedAt:   annotation.CreatedAt * 1000,
		UpdatedAt:   annotation.UpdatedAt * 1000,
	}
}

type annotationListResponse struct {
	Data []annotationResponse `json:"data"`
}

// parseAnnotationRange validates optional startAt/endAt query parameters. When
// neither is present and allowAll is true, both bounds are returned as zero so
// the store lists every annotation. Otherwise the same last-24-hours defaults
// as the analytics endpoints apply.
func (s *Server) parseAnnotationRange(w http.ResponseWriter, r *http.Request, allowAll bool) (int64, int64, bool) {
	rawStart := r.URL.Query().Get("startAt")
	rawEnd := r.URL.Query().Get("endAt")
	if allowAll && rawStart == "" && rawEnd == "" {
		return 0, 0, true
	}
	startAt, hasStart, err := parseMillis(rawStart)
	if err != nil {
		writeError(w, http.StatusBadRequest, "startAt must be unix milliseconds")
		return 0, 0, false
	}
	endAt, hasEnd, err := parseMillis(rawEnd)
	if err != nil {
		writeError(w, http.StatusBadRequest, "endAt must be unix milliseconds")
		return 0, 0, false
	}
	if !hasEnd {
		endAt = s.now().UnixMilli()
	}
	if !hasStart {
		startAt = endAt - int64(24*time.Hour/time.Millisecond)
	}
	if endAt <= startAt {
		writeError(w, http.StatusBadRequest, "endAt must be after startAt")
		return 0, 0, false
	}
	return startAt / 1000, (endAt + 999) / 1000, true
}

func (s *Server) handleListAnnotations(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	from, to, ok := s.parseAnnotationRange(w, r, true)
	if !ok {
		return
	}
	annotations, err := s.st.ListAnnotations(r.Context(), websiteID, from, to)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	data := make([]annotationResponse, 0, len(annotations))
	for i := range annotations {
		data = append(data, annotationToResponse(&annotations[i]))
	}
	writeJSON(w, http.StatusOK, annotationListResponse{Data: data})
}

type createAnnotationRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Category    string `json:"category"`
	At          int64  `json:"at"`
}

func (s *Server) handleCreateAnnotation(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req createAnnotationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.At <= 0 {
		writeError(w, http.StatusBadRequest, "at is required")
		return
	}
	if req.At > 1<<62 {
		writeError(w, http.StatusBadRequest, "at is too large")
		return
	}
	annotation, err := s.st.CreateAnnotation(r.Context(), store.AnnotationInput{
		WebsiteID:   websiteID,
		Title:       req.Title,
		Description: req.Description,
		Category:    req.Category,
		At:          req.At / 1000,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, annotationToResponse(annotation))
}

type updateAnnotationRequest struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Category    *string `json:"category"`
	At          *int64  `json:"at"`
}

func (s *Server) handleUpdateAnnotation(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	annotationID := chi.URLParam(r, "annotationID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req updateAnnotationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Title == nil && req.Description == nil && req.Category == nil && req.At == nil {
		writeError(w, http.StatusBadRequest, "no fields to update")
		return
	}
	var at *int64
	if req.At != nil {
		if *req.At <= 0 {
			writeError(w, http.StatusBadRequest, "at must be positive")
			return
		}
		if *req.At > 1<<62 {
			writeError(w, http.StatusBadRequest, "at is too large")
			return
		}
		value := *req.At / 1000
		at = &value
	}
	annotation, err := s.st.UpdateAnnotation(r.Context(), websiteID, annotationID, store.AnnotationUpdate{
		Title:       req.Title,
		Description: req.Description,
		Category:    req.Category,
		At:          at,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, annotationToResponse(annotation))
}

func (s *Server) handleDeleteAnnotation(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	annotationID := chi.URLParam(r, "annotationID")
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.st.DeleteAnnotation(r.Context(), websiteID, annotationID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.writeStoreError(w, err)
			return
		}
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePublicShareAnnotations exposes a website's annotations on a public
// share only when the share owner explicitly enabled them.
func (s *Server) handlePublicShareAnnotations(w http.ResponseWriter, r *http.Request) {
	link, site, ok := s.resolvePublicShare(w, r)
	if !ok {
		return
	}
	if !s.requirePublicShareGrant(w, r, link) {
		return
	}
	if !link.IncludeAnnotations {
		writeErrorCode(w, http.StatusForbidden, "annotations_disabled", "annotations are not enabled for this share")
		return
	}
	q, _, ok := s.parsePublicShareQuery(w, r, link, site)
	if !ok {
		return
	}
	annotations, err := s.st.ListAnnotations(r.Context(), site.ID, q.Start, q.End)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	data := make([]annotationResponse, 0, len(annotations))
	for i := range annotations {
		data = append(data, annotationToResponse(&annotations[i]))
	}
	s.touchShare(r, link)
	writeJSON(w, http.StatusOK, annotationListResponse{Data: data})
}
