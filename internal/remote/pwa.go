package remote

import (
	"io/fs"
	"net/http"
	"net/url"
)

// WebFS provides read-only access to the PWA with paths relative to web/.
func WebFS() fs.FS {
	assets, _ := fs.Sub(webFS, "web")
	return assets
}

// Shared by the gateway and embedded PWA. Only sandboxed HTML previews use blob frames.
const previewFramePolicy = "frame-src 'self' blob:"

// PageCSPForHTML restricts connections to the page origin, including its WebSocket endpoint.
func PageCSPForHTML(html []byte, publicURL string) string {
	connect := "'self'"
	if u, err := url.Parse(publicURL); err == nil && safeHostPattern.MatchString(u.Host) {
		scheme := "wss://"
		if u.Scheme == "http" {
			scheme = "ws://"
		}
		connect += " " + scheme + u.Host
	}
	return pagePolicy(connect, inlineScriptSources(html))
}

// Only sandboxed HTML previews use blob frames.
const previewFramePolicy = "frame-src 'self' blob:"

func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("web/manifest.webmanifest")
	if err != nil {
		http.Error(w, "manifest unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (s *Server) handleServiceWorker(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("web/sw.js")
	if err != nil {
		http.Error(w, "service worker unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Service-Worker-Allowed", "/")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (s *Server) handleJsQR(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("web/jsqr.min.js")
	if err != nil {
		http.Error(w, "qr decoder unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func serveIcon(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := webFS.ReadFile("web/icons/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	}
}
