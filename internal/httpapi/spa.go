package httpapi

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

var webContentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".map":   "application/json; charset=utf-8",
	".txt":   "text/plain; charset=utf-8",
}

// serveSPA serves the embedded dashboard. Hash routing means the server mostly
// sees "/", but unknown extension-less paths fall back to index.html so the
// shell also works if a path-based router is introduced later.
func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.web == nil {
		writeError(w, http.StatusNotFound, "dashboard assets are not built; run pnpm --dir web run build and rebuild the binary")
		return
	}

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}

	data, err := fs.ReadFile(s.web, name)
	if err != nil {
		// Client-side routes have no file extension; serve the shell.
		if path.Ext(name) != "" {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		data, err = fs.ReadFile(s.web, "index.html")
		if err != nil {
			writeError(w, http.StatusNotFound, "dashboard assets are incomplete")
			return
		}
		name = "index.html"
	}

	contentType := webContentTypes[strings.ToLower(path.Ext(name))]
	if contentType == "" {
		contentType = mime.TypeByExtension(path.Ext(name))
	}
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch {
	case name == "index.html":
		w.Header().Set("Cache-Control", "no-cache")
	case strings.HasPrefix(name, "assets/"):
		// Vite fingerprints asset names, so they are immutable.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	default:
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
