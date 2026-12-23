package httpapi

import (
	"net/http"
)

// handleGetStorage returns the storage and retention status used by the
// system settings page. The payload deliberately contains sizes, row counts,
// ages and cleanup state but no filesystem paths.
func (s *Server) handleGetStorage(w http.ResponseWriter, r *http.Request) {
	if s.retention == nil {
		writeError(w, http.StatusServiceUnavailable, "retention is not configured")
		return
	}
	status, err := s.retention.Status(r.Context())
	if err != nil {
		s.log.Error("storage status", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, status)
}

// handlePauseRetention pauses scheduled cleanup and stops an in-flight run at
// its next batch boundary. The pause flag is persisted by the manager.
func (s *Server) handlePauseRetention(w http.ResponseWriter, r *http.Request) {
	s.writeRetentionAction(w, r, func() error {
		return s.retention.Pause(r.Context())
	})
}

// handleResumeRetention clears the persisted pause flag and lets the scheduler
// run again.
func (s *Server) handleResumeRetention(w http.ResponseWriter, r *http.Request) {
	s.writeRetentionAction(w, r, func() error {
		return s.retention.Resume(r.Context())
	})
}

func (s *Server) writeRetentionAction(w http.ResponseWriter, r *http.Request, action func() error) {
	if s.retention == nil {
		writeError(w, http.StatusServiceUnavailable, "retention is not configured")
		return
	}
	if err := action(); err != nil {
		s.log.Error("retention action", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	status, err := s.retention.Status(r.Context())
	if err != nil {
		s.log.Error("storage status", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, status)
}
