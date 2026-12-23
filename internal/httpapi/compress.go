package httpapi

import (
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const gzipEncoding = "gzip"

// gzipPool reuses compressors across requests. The pool is keyed on the
// default compression level, which is plenty for JSON/HTML/CSV.
var gzipPool = sync.Pool{
	New: func() any { return gzip.NewWriter(io.Discard) },
}

func acquireGzip(w io.Writer) *gzip.Writer {
	gz := gzipPool.Get().(*gzip.Writer)
	gz.Reset(w)
	return gz
}

func releaseGzip(gz *gzip.Writer) {
	gz.Reset(io.Discard)
	gzipPool.Put(gz)
}

// compress adds gzip content negotiation to every response. Compression is
// decided per response from the final Content-Type and the request's
// Accept-Encoding, so images, fonts, archives and anything the handler already
// encoded pass through untouched. Vary: Accept-Encoding is sent for every
// compressible representation, including identity ones, so shared caches do
// not serve a gzipped body to a client that cannot decode it.
//
// The wrapper commits headers lazily: a handler may call WriteHeader before it
// sets Content-Type, and responses that never write a body (204/304, HEAD)
// must not gain a Content-Encoding or a stale Content-Length. Writes flow
// through gzip directly, so streaming responses such as the CSV export stay
// streamed instead of being buffered in full.
func (s *Server) compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cw := &compressResponseWriter{ResponseWriter: w, r: r}
		defer func() {
			if rec := recover(); rec != nil {
				// A panic (including ErrAbortHandler after a mid-stream export
				// failure) must not finish the gzip stream: a complete trailer
				// would make truncated data look valid.
				cw.abort()
				panic(rec)
			}
			cw.close()
		}()
		next.ServeHTTP(cw, r)
	})
}

type compressResponseWriter struct {
	http.ResponseWriter
	r *http.Request

	// status is the code passed to WriteHeader (or the implicit 200).
	status      int
	headerReady bool // handler announced a status
	committed   bool // underlying ResponseWriter.WriteHeader was called
	gz          *gzip.Writer
}

// Unwrap lets http.ResponseController reach the underlying connection for
// deadlines and flushing.
func (w *compressResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *compressResponseWriter) WriteHeader(status int) {
	if w.headerReady {
		return
	}
	w.headerReady = true
	w.status = status
	// Hold the header until the first Write so a missing Content-Type can be
	// sniffed from the body and a body-less response never gets Content-Encoding.
}

func (w *compressResponseWriter) ensureHeader(first []byte) {
	if w.committed {
		return
	}
	if !w.headerReady {
		w.headerReady = true
		w.status = http.StatusOK
	}
	h := w.Header()
	if h.Get("Content-Type") == "" && len(first) > 0 {
		h.Set("Content-Type", http.DetectContentType(first))
	}
	w.decide()
	w.ResponseWriter.WriteHeader(w.status)
	w.committed = true
}

// decide sets Vary and, when appropriate, switches the body to gzip. It runs
// once, just before the header is committed.
func (w *compressResponseWriter) decide() {
	h := w.Header()
	// Never double-encode a handler that already negotiated its own encoding
	// (the tracker script sets Content-Encoding: gzip itself and owns its ETag).
	if h.Get("Content-Encoding") != "" {
		return
	}
	if w.status < 200 || w.status == http.StatusNoContent ||
		w.status == http.StatusResetContent || w.status == http.StatusNotModified ||
		w.status == http.StatusPartialContent {
		return
	}
	if !isCompressibleContentType(h.Get("Content-Type")) {
		return
	}
	appendVary(h, "Accept-Encoding")
	if w.r.Method == http.MethodHead || !acceptsGzip(w.r.Header.Get("Accept-Encoding")) {
		return
	}
	// The compressed length is unknown up front; a handler-supplied length
	// describes the identity body and must never survive.
	h.Del("Content-Length")
	h.Set("Content-Encoding", gzipEncoding)
	w.gz = acquireGzip(w.ResponseWriter)
}

func (w *compressResponseWriter) Write(p []byte) (int, error) {
	if !w.headerReady {
		w.headerReady = true
		w.status = http.StatusOK
	}
	w.ensureHeader(p)
	if w.gz != nil {
		return w.gz.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

// Flush streams whatever has been written so far. http.ResponseController and
// http.Flusher assertions find this method instead of bypassing the gzip
// buffer through Unwrap.
func (w *compressResponseWriter) Flush() {
	if !w.headerReady {
		w.headerReady = true
		w.status = http.StatusOK
	}
	w.ensureHeader(nil)
	if w.gz != nil {
		_ = w.gz.Flush()
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
		return
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *compressResponseWriter) close() {
	if !w.committed {
		w.ensureHeader(nil)
	}
	if w.gz == nil {
		return
	}
	_ = w.gz.Close()
	releaseGzip(w.gz)
	w.gz = nil
}

func (w *compressResponseWriter) abort() {
	if w.gz != nil {
		// Drop buffered output; do not emit the gzip trailer.
		releaseGzip(w.gz)
		w.gz = nil
	}
}

// acceptsGzip reports whether the request's Accept-Encoding allows gzip.
// Quality values are honoured: gzip;q=0 (or q=0.000) opts out, and an explicit
// gzip entry overrides a wildcard. Unknown q values are treated as 0, matching
// the conservative behaviour of a missing entry.
func acceptsGzip(header string) bool {
	if strings.TrimSpace(header) == "" {
		return false
	}
	gzipQ := -1.0
	starQ := -1.0
	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		coding := strings.ToLower(strings.TrimSpace(fields[0]))
		if coding == "" {
			continue
		}
		q := 1.0
		for _, param := range fields[1:] {
			key, value, ok := strings.Cut(strings.TrimSpace(param), "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil || parsed < 0 {
				parsed = 0
			}
			if parsed > 1 {
				parsed = 1
			}
			q = parsed
		}
		switch coding {
		case "gzip", "x-gzip":
			if q > gzipQ {
				gzipQ = q
			}
		case "*":
			if q > starQ {
				starQ = q
			}
		}
	}
	if gzipQ >= 0 {
		return gzipQ > 0
	}
	return starQ > 0
}

// isCompressibleContentType selects text-like media types. Already-compressed
// images, fonts, archives and generic binary streams are excluded.
func isCompressibleContentType(contentType string) bool {
	if strings.TrimSpace(contentType) == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	}
	mediaType = strings.ToLower(mediaType)
	switch mediaType {
	case "text/event-stream":
		return false
	}
	if strings.HasPrefix(mediaType, "text/") {
		return true
	}
	if mediaType == "image/svg+xml" {
		return true
	}
	if strings.HasSuffix(mediaType, "+json") || strings.HasSuffix(mediaType, "+xml") {
		return true
	}
	switch mediaType {
	case "application/json", "application/javascript", "application/x-javascript",
		"application/xml", "application/xhtml+xml",
		"application/rss+xml", "application/atom+xml":
		return true
	}
	return false
}

// appendVary adds token to the Vary header unless it is already present.
func appendVary(h http.Header, token string) {
	for _, existing := range h.Values("Vary") {
		for _, part := range strings.Split(existing, ",") {
			candidate := strings.TrimSpace(part)
			if candidate == "*" || strings.EqualFold(candidate, token) {
				return
			}
		}
	}
	if existing := h.Get("Vary"); existing != "" {
		h.Set("Vary", existing+", "+token)
		return
	}
	h.Set("Vary", token)
}

// etagMatches implements the weak comparison If-None-Match uses. The header
// may list several tags (or "*") and clients may send a weak tag.
func etagMatches(header, etag string) bool {
	if strings.TrimSpace(header) == "" {
		return false
	}
	want := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, part := range strings.Split(header, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" {
			return true
		}
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == want {
			return true
		}
	}
	return false
}
