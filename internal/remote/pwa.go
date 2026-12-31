package remote

//go:generate go run ./webgen

import (
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// WebFS provides read-only access to the PWA with paths relative to web/.
func WebFS() fs.FS {
	assets, _ := fs.Sub(webFS, "web")
	return assets
}

const workOAuthCallbackHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer"><title>DXH — Completing Sign-In</title>
<style>body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:#14171c;color:#e6edf3;font:14px/1.5 -apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif}main{max-width:380px;background:#1b1f27;border:1px solid #2c3340;border-radius:14px;padding:20px;text-align:center}h1{margin:0 0 8px;font-size:16px}p{margin:0;color:#9ca6b2;font-size:13px}a{display:inline-block;margin-top:14px;padding:8px 14px;border-radius:8px;background:#2c3340;color:#e6edf3;text-decoration:none;font-weight:500}</style>
</head><body><main><h1 id="t">Completing sign-in…</h1><p id="m">Returning to DXH. You can close this window if it does not close automatically.</p><a id="b" href="/" hidden>Return to DXH</a></main>
<script>(function(){var p=new URLSearchParams(window.location.search);var payload={type:'dxh_work_oauth_callback',code:p.get('code')||'',state:p.get('state')||'',error:p.get('error')||'',error_description:p.get('error_description')||''};try{window.history.replaceState(null,'','/oauth/callback');}catch(_){}var h=new URLSearchParams();if(payload.code)h.set('work_oauth_code',payload.code);if(payload.state)h.set('work_oauth_state',payload.state);if(payload.error)h.set('work_oauth_error',payload.error);if(payload.error_description)h.set('work_oauth_error_desc',payload.error_description);var fallback='/#'+h.toString();var btn=document.getElementById('b');var title=document.getElementById('t');var msg=document.getElementById('m');if(btn)btn.href=fallback;var delivered=false;function finish(){delivered=true;if(title)title.textContent=payload.error?'Sign-in cancelled':'Authorization received';if(msg)msg.textContent='Returning to DXH. You can close this tab.';try{window.close();}catch(_){}}if(window.opener&&window.opener!==window){try{window.opener.postMessage(payload,window.location.origin);finish();}catch(_){}}if(typeof BroadcastChannel==='function'){try{var ch=new BroadcastChannel('dxh_work_oauth');ch.onmessage=function(ev){if(ev&&ev.data&&ev.data.type==='dxh_work_oauth_ack'&&(!payload.state||ev.data.state===payload.state)){finish();try{ch.close();}catch(_){}}};ch.postMessage(payload);}catch(_){}}setTimeout(function(){if(delivered){if(btn)btn.hidden=false;return;}window.location.replace(fallback);},350);})();</script>
</body></html>
`

var (
	workOAuthCallbackCSPOnce sync.Once
	workOAuthCallbackCSP     string
)

// HandleWorkOAuthCallback serves the static, zero-secret OAuth 2.0/2.1 redirect target
// (/oauth/callback) for per-user DXH Work integrations. It never stores or logs tokens;
// it hands the single-use authorization code and state back to the authenticated PWA over
// same-origin postMessage / BroadcastChannel (or same-tab URL fragment on mobile).
func HandleWorkOAuthCallback(w http.ResponseWriter, r *http.Request) {
	workOAuthCallbackCSPOnce.Do(func() {
		hashes := inlineScriptSources([]byte(workOAuthCallbackHTML))
		workOAuthCallbackCSP = "default-src 'none'; script-src " + strings.Join(hashes, " ") + "; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
	})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", workOAuthCallbackCSP)
	_, _ = w.Write([]byte(workOAuthCallbackHTML))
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
