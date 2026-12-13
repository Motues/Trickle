package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Motues/trickle/internal/collect"
	"github.com/Motues/trickle/internal/ingest"
	"github.com/Motues/trickle/tracker"
)

// maxBatchSize mirrors Umami's /api/batch limit.
const maxBatchSize = 500

// sendResponse is the JSON the tracker expects. It reads "cache" and
// "disabled"; the IDs are extra diagnostics for the dashboard.
type sendResponse struct {
	Cache     string `json:"cache,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	VisitID   string `json:"visitId,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, collect.MaxBodyBytes)
	var req collect.Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	res, err := s.col.Handle(r.Context(), &req, s.clientOf(r))
	if err != nil {
		s.writeCollectError(w, err)
		return
	}

	if res.Bot {
		// Same reply as Umami: bots get a friendly no-op so they do not retry.
		writeJSON(w, http.StatusOK, map[string]string{"beep": "boop"})
		return
	}
	if res.Noop {
		writeJSON(w, http.StatusOK, map[string]any{})
		return
	}

	writeJSON(w, http.StatusOK, sendResponse{
		Cache:     res.Cache,
		SessionID: res.SessionID,
		VisitID:   res.VisitID,
	})
}

func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	var requests []collect.Request
	if err := json.NewDecoder(r.Body).Decode(&requests); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(requests) > maxBatchSize {
		writeError(w, http.StatusBadRequest, "batch too large")
		return
	}

	// A batch hides up to 500 events behind one request, so charge the rate
	// limiter for the work it actually represents (the middleware already
	// charged the base token for the request itself).
	if extra := float64(len(requests)) / 25; extra >= 1 {
		if !s.allowIngest(w, r, extra) {
			return
		}
	}

	client := s.clientOf(r)
	var (
		rejected int
		firstErr error
	)
	for i := range requests {
		if _, err := s.col.Handle(r.Context(), &requests[i], client); err != nil {
			// Batch is best effort: one bad item must not reject the rest. Log
			// the whole batch once instead of per item so a crafted request
			// cannot flood the log by itself.
			rejected++
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if rejected > 0 {
		s.log.Warn("batch items rejected",
			"rejected", rejected,
			"total", len(requests),
			"err", firstErr,
		)
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) clientOf(r *http.Request) collect.Client {
	return collect.Client{
		IP:         collect.ClientIP(r, s.cfg.ClientIPHeader, s.cfg.TrustedProxies),
		UserAgent:  r.UserAgent(),
		CacheToken: r.Header.Get("X-Umami-Cache"),
	}
}

func (s *Server) writeCollectError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, collect.ErrInvalidPayload):
		writeError(w, http.StatusBadRequest, "invalid payload")
	case errors.Is(err, collect.ErrWebsiteNotFound):
		// Umami answers 400 here as well; the tracker silently drops it.
		writeError(w, http.StatusBadRequest, "website not found")
	case errors.Is(err, ingest.ErrClosed):
		writeError(w, http.StatusServiceUnavailable, "shutting down")
	case errors.Is(err, context.Canceled):
		writeError(w, http.StatusRequestTimeout, "request canceled")
	default:
		s.log.Error("collect failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func (s *Server) handleScript(w http.ResponseWriter, r *http.Request) {
	etag := fmt.Sprintf(`"umami-%s-%d"`, tracker.Version, len(tracker.Script))

	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	if _, err := w.Write(tracker.Script); err != nil {
		s.log.Debug("write tracker script", "err", err)
	}
}

type healthResponse struct {
	OK       bool         `json:"ok"`
	Version  string       `json:"version"`
	UptimeS  int64        `json:"uptimeSeconds"`
	Database string       `json:"database"`
	Ingest   ingest.Stats `json:"ingest"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	resp := healthResponse{
		OK:       true,
		Version:  s.version,
		UptimeS:  int64(time.Since(s.started).Seconds()),
		Database: filepath.Base(s.cfg.DBPath),
		Ingest:   s.ing.Stats(),
	}

	if err := s.st.Ping(ctx); err != nil {
		resp.OK = false
		s.log.Error("health: database ping failed", "err", err)
		writeJSONStatus(w, http.StatusServiceUnavailable, resp)
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	writeJSONStatus(w, status, payload)
}

func writeJSONStatus(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, `{"error":{"code":"internal","message":"encoding failed"}}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		// Client went away; nothing to do but avoid a noisy panic.
		fmt.Fprintf(os.Stderr, "httpapi: write response: %v\n", err)
	}
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeErrorCode(w, status, strconv.Itoa(status), message)
}

// writeErrorCode is writeError with a stable machine-readable code, for the few
// errors a client has to tell apart within one status class.
func writeErrorCode(w http.ResponseWriter, status int, code, message string) {
	var body errorBody
	body.Error.Code = code
	body.Error.Message = message
	writeJSONStatus(w, status, body)
}
