package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"

	"github.com/Motues/trickle/internal/collect"
)

// maxGeoLocalBody bounds the small JSON bodies of the managed database
// endpoints: a month or a download template.
const maxGeoLocalBody = 8 << 10

// maxGeoUploadBody bounds a multipart upload. It is a variable so tests can
// shrink it instead of streaming half a gigabyte.
var maxGeoUploadBody = collect.MaxGeoDatabaseBytes + (1 << 20)

type updateLocalGeoSourceRequest struct {
	URLTemplate string `json:"urlTemplate"`
}

type downloadLocalGeoRequest struct {
	Month string `json:"month"`
	// Force downloads even when the newest release is already mounted.
	Force bool `json:"force"`
}

// handleGetLocalGeo returns the managed database status: which database is in
// use, where it lives and how the running task is doing.
func (s *Server) handleGetLocalGeo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.geoLib.Status(r.Context()))
}

// handleCheckLocalGeoLatest probes for the newest published release and answers
// with the full status, so the page gets the fresh update flag in one round
// trip. `refresh=1` ignores the server-side cache. A failed probe still answers
// 200: the status carries the message in latestError.
func (s *Server) handleCheckLocalGeoLatest(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh") == "1"
	if _, err := s.geoLib.CheckLatest(r.Context(), refresh); errors.Is(err, collect.ErrGeoLibraryUnavailable) {
		s.writeGeoLibraryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.geoLib.Status(r.Context()))
}

// handleUpdateLocalGeoSource stores the download template. An empty value
// restores the default.
func (s *Server) handleUpdateLocalGeoSource(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGeoLocalBody)
	var req updateLocalGeoSourceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := s.geoLib.SetURLTemplate(r.Context(), req.URLTemplate); err != nil {
		s.writeGeoLibraryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.geoLib.Status(r.Context()))
}

// handleDownloadLocalGeo starts a background download and answers 202: the task
// is reported through GET /settings/geoip/local from then on.
func (s *Server) handleDownloadLocalGeo(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGeoLocalBody)
	var req downloadLocalGeoRequest
	// The body is optional: no month means the current UTC month.
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if err := s.geoLib.StartDownload(req.Month, req.Force); err != nil {
		s.writeGeoLibraryError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.geoLib.Status(r.Context()))
}

// handleUploadLocalGeo accepts a multipart upload with a "file" field holding a
// .mmdb or .mmdb.gz database. The part is streamed straight into the .part file,
// so a rejected upload never replaces a working database.
func (s *Server) handleUploadLocalGeo(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGeoUploadBody)

	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "request must be multipart/form-data")
		return
	}

	var part *multipart.Part
	for {
		next, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// A body over the limit surfaces here.
			s.writeGeoLibraryError(w, err)
			return
		}
		if next.FormName() == "file" {
			part = next
			break
		}
		_ = next.Close()
	}
	if part == nil {
		writeError(w, http.StatusBadRequest, `multipart field "file" is required`)
		return
	}
	defer func() { _ = part.Close() }()

	if err := s.geoLib.Upload(r.Context(), part); err != nil {
		s.writeGeoLibraryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.geoLib.Status(r.Context()))
}

// handleRemoveLocalGeo deletes the managed database and falls back to the
// configured file or the compiled-in country database.
func (s *Server) handleRemoveLocalGeo(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGeoLocalBody)
	if err := s.geoLib.Remove(r.Context()); err != nil {
		s.writeGeoLibraryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.geoLib.Status(r.Context()))
}

// writeGeoLibraryError maps managed-database errors onto HTTP statuses. Details
// are logged rather than echoed, because a download error can contain the
// download URL.
func (s *Server) writeGeoLibraryError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, collect.ErrGeoInvalidMonth):
		writeError(w, http.StatusBadRequest, "month must be formatted as YYYY-MM")
	case errors.Is(err, collect.ErrGeoInvalidURLTemplate):
		writeError(w, http.StatusBadRequest,
			"urlTemplate must be an http or https URL containing {month} and at most 512 bytes")
	case errors.Is(err, collect.ErrGeoDownloadBusy):
		writeError(w, http.StatusConflict, "a geoip download is already running")
	case errors.Is(err, collect.ErrGeoAlreadyCurrent):
		writeErrorCode(w, http.StatusConflict, "geo_already_current",
			"the geoip database is already up to date")
	case errors.Is(err, collect.ErrGeoDatabaseTooLarge), errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "geoip database is too large")
	case errors.Is(err, collect.ErrGeoInvalidDatabase):
		writeError(w, http.StatusBadRequest, "file is not a valid MaxMind database")
	case errors.Is(err, collect.ErrGeoLibraryUnavailable):
		writeError(w, http.StatusServiceUnavailable, "geoip storage is not configured")
	default:
		s.log.Error("geoip database operation failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}
