package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Motues/trickle/internal/store"
)

// websiteSummary is a website plus the counters shown on the list page.
type websiteSummary struct {
	store.Website
	Pageviews int64 `json:"pageviews"`
	Visitors  int64 `json:"visitors"`
}

type websiteListResponse struct {
	Data []websiteSummary `json:"data"`
}

func (s *Server) handleListWebsites(w http.ResponseWriter, r *http.Request) {
	sites, err := s.st.ListWebsites(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	// A website-scoped read-only token only sees its own website in the
	// list, matching the per-website scope enforced by requireReadAuth.
	if token := readTokenFrom(r.Context()); token != nil && token.WebsiteID != "" {
		filtered := make([]store.Website, 0, 1)
		for i := range sites {
			if sites[i].ID == token.WebsiteID {
				filtered = append(filtered, sites[i])
			}
		}
		sites = filtered
	}

	// A fixed two queries per request regardless of site count: the list above
	// and one grouped "today" aggregate across every site below.
	pointers := make([]*store.Website, len(sites))
	for i := range sites {
		pointers[i] = &sites[i]
	}
	totals, err := s.analytics.TodayByWebsites(r.Context(), pointers)
	if err != nil {
		s.log.Warn("website today stats", "sites", len(sites), "err", err)
	}

	data := make([]websiteSummary, 0, len(sites))
	for i := range sites {
		summary := websiteSummary{Website: sites[i]}
		if today, ok := totals[sites[i].ID]; ok {
			summary.Pageviews = today.Pageviews
			summary.Visitors = today.Visitors
		}
		data = append(data, summary)
	}

	writeJSON(w, http.StatusOK, websiteListResponse{Data: data})
}

type createWebsiteRequest struct {
	Name     string `json:"name"`
	Domain   string `json:"domain"`
	Timezone string `json:"timezone"`
}

func (s *Server) handleCreateWebsite(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req createWebsiteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	site, err := s.st.CreateWebsite(r.Context(), req.Name, req.Domain, req.Timezone)
	if err != nil {
		if errors.Is(err, store.ErrInvalid) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.writeStoreError(w, err)
		return
	}
	s.cache.flush()
	s.col.InvalidateWebsite(site.ID)
	writeJSON(w, http.StatusCreated, site)
}

func (s *Server) handleGetWebsite(w http.ResponseWriter, r *http.Request) {
	site, err := s.st.GetWebsite(r.Context(), chi.URLParam(r, "websiteID"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, site)
}

type updateWebsiteRequest struct {
	Name     *string `json:"name"`
	Domain   *string `json:"domain"`
	Timezone *string `json:"timezone"`
}

func (s *Server) handleUpdateWebsite(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req updateWebsiteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	site, err := s.st.UpdateWebsite(r.Context(), chi.URLParam(r, "websiteID"), store.WebsiteUpdate{
		Name:     req.Name,
		Domain:   req.Domain,
		Timezone: req.Timezone,
	})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.cache.flush()
	s.col.InvalidateWebsite(site.ID)
	writeJSON(w, http.StatusOK, site)
}

func (s *Server) handleDeleteWebsite(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	if err := s.st.SoftDeleteWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.cache.flush()
	s.col.InvalidateWebsite(websiteID)
	w.WriteHeader(http.StatusNoContent)
}

type deletedWebsitesResponse struct {
	Data []store.Website `json:"data"`
}

func (s *Server) handleListDeletedWebsites(w http.ResponseWriter, r *http.Request) {
	sites, err := s.st.ListDeletedWebsites(r.Context())
	if err != nil {
		s.log.Error("list deleted websites", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, deletedWebsitesResponse{Data: sites})
}

func (s *Server) handleRestoreWebsite(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	site, err := s.st.RestoreWebsite(r.Context(), websiteID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.cache.flush()
	s.col.InvalidateWebsite(websiteID)
	writeJSON(w, http.StatusOK, site)
}

func (s *Server) handlePurgeWebsite(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	result, err := s.st.PurgeWebsite(r.Context(), websiteID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.cache.flush()
	s.col.InvalidateWebsite(websiteID)
	if err := s.st.ReclaimSpace(r.Context()); err != nil {
		s.log.Warn("reclaim space after website purge", "website", websiteID, "err", err)
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleResetWebsite(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	// Reset is destructive but scoped; make sure the site exists first so a
	// typo does not silently succeed.
	if _, err := s.st.GetWebsite(r.Context(), websiteID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.st.ResetWebsiteData(r.Context(), websiteID); err != nil {
		s.log.Error("reset website data", "website", websiteID, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.cache.flush()
	w.WriteHeader(http.StatusNoContent)
}

// writeStoreError maps store sentinels to HTTP responses.
func (s *Server) writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, context.Canceled):
		writeError(w, http.StatusRequestTimeout, "request canceled")
	default:
		s.log.Error("store operation failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}
