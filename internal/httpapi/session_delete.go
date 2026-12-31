package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

const sessionDeleteFlushTimeout = 10 * time.Second

// handleDeleteSession permanently deletes one visitor session and its
// cascade. It is an administrator-only mutation, never available to read-only
// tokens. Queued ingestion is flushed first so events already accepted before
// the request cannot land after the deletion; a timeout aborts the deletion
// instead of reporting success while data is still in flight.
func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	websiteID := chi.URLParam(r, "websiteID")
	sessionID := chi.URLParam(r, "sessionID")
	if websiteID == "" || sessionID == "" {
		writeError(w, http.StatusBadRequest, "website and session are required")
		return
	}

	if s.ing != nil {
		ctx, cancel := context.WithTimeout(r.Context(), sessionDeleteFlushTimeout)
		err := s.ing.Flush(ctx)
		cancel()
		if err != nil {
			s.log.Warn("flush ingest before session delete", "website", websiteID, "session", sessionID, "err", err)
			writeError(w, http.StatusServiceUnavailable, "ingest queue unavailable")
			return
		}
	}

	result, err := s.st.DeleteSession(r.Context(), websiteID, sessionID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.cache.flush()
	writeJSON(w, http.StatusOK, result)
}
