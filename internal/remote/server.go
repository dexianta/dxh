package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
)

//go:embed web/index.html web/manifest.webmanifest web/sw.js web/jsqr.min.js web/icons
var webFS embed.FS

const (
	maxTunnelsPerServer         = 1024
	maxClientsPerTunnel         = 32
	defaultOpenMaxTunnelsPerIP  = 16
	defaultOpenHostConnectBurst = 24
	defaultOpenHostConnectRate  = 2.0 // tokens/sec per client IP on open relays
	maxTrackedRateLimitIPs      = 1024

	// maxPendingConns caps WebSocket connections that have upgraded but not yet authenticated
	// (phones) or registered (hosts), so unauthenticated peers can't pile up goroutines/buffers.
	// Phones and hosts have separate pools so a flood on one can't lock out the other.
	maxPendingConns = 256
	// maxPendingUnknownTunnel is the (smaller) pool for phones dialing a tunnel no host has
	// registered: they still get through to hear "host offline", but a flood of them can't
	// use up the slots phones of live hosts need.
	maxPendingUnknownTunnel = 32
	// maxHostRegisterFrameBytes caps the host's first (register) frame.
	maxHostRegisterFrameBytes = 16 << 10
	// maxSecretLen bounds host-supplied client/reconnect secrets.
	maxSecretLen = 256
	// maxHostNameLen bounds the host-supplied display name.
	maxHostNameLen = 128
)

// tunnelIDPattern is the only accepted tunnel ID shape (relay-assigned IDs are 11 chars of
// base64url; hosts may re-claim a saved one).
var tunnelIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{6,64}$`)

// ValidTunnelID reports whether id is an acceptable tunnel ID.
func ValidTunnelID(id string) bool {
	return tunnelIDPattern.MatchString(id)
}

// NewHTTPServer returns an http.Server for h with conservative timeouts, used for both the
// standalone relay and the embedded local-mode relay. No Read/WriteTimeout: those would also
// cut long-lived (hijacked) WebSocket connections, which manage their own deadlines and pings.
func NewHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
}

// ServerConfig configures a standalone or embedded dxh remote relay server.
type ServerConfig struct {
	Devices *DeviceDirectory // optional phone-managed personal workspaces
	// PublicURL is the external base URL (e.g. "https://dxh.example.com") used when constructing share links.
	// When empty, it is inferred from incoming Host / X-Forwarded-* headers.
	PublicURL string
	// PreviewDomain is the DNS suffix for wildcard localhost preview origins.
	PreviewDomain string
	// HostToken optionally requires local dxh hosts to present "Authorization: Bearer <HostToken>"
	// when connecting to /ws/host. Leave empty for open/private-network relays.
	HostToken     string
	WorkspaceAuth map[string]string // host bearer -> directory bearer, one pair per user
	// EnablePeerHub opts into cross-host Peer Hub discovery and /ws/peer-* bridging among
	// machines sharing HostToken. Off by default (fail-closed) so HostToken acts strictly
	// as a relay admission gate and each machine stays isolated behind its own E2E QR code.
	EnablePeerHub bool
	// IsolateHosts disables Peer Hub even for per-user WorkspaceAuth namespaces.
	IsolateHosts bool
	// OpenRelay allows unauthenticated /ws/host connections in the isolated open scope
	// (each host protected by its own E2E QR code) even when WorkspaceAuth is configured.
	// Invalid non-empty tokens are still rejected with 401.
	OpenRelay bool
	// MaxTunnelsPerIP caps concurrent tunnels per client IP (defaults to 16 on open relays).
	MaxTunnelsPerIP int
	// HostConnectRatePerSec and HostConnectBurst rate-limit /ws/host upgrades per client IP
	// (defaults to 2/sec burst 24 on open relays).
	HostConnectRatePerSec float64
	HostConnectBurst      int
	// DisconnectGrace is how long a tunnel stays reserved for host reconnect after an unexpected drop.
	// Defaults to 5 minutes.
	DisconnectGrace time.Duration
	// TrustProxyHeaders enables reading X-Forwarded-Host / X-Forwarded-Proto when PublicURL is empty.
	// Leave false unless running strictly behind a trusted reverse proxy that strips client-supplied headers.
	TrustProxyHeaders bool
	// ServePWA enables serving the embedded mobile web app (used only for plain-HTTP local mode,
	// where the HTTPS GitHub Pages app cannot connect over ws://). Standalone relay servers leave
	// this false so phones always load the PWA from GitHub Pages.
	ServePWA bool
}

type tunnelClient struct {
	id       string
	e2e      bool
	sendQ    *boundedQueue
	revokeCh chan []byte
	cancel   context.CancelFunc
}

func (c *tunnelClient) revoke(reason string) {
	b, err := json.Marshal(ClientEnvelope{Type: "revoked", Reason: reason})
	if err == nil && c.revokeCh != nil {
		select {
		case c.revokeCh <- b:
			return
		default:
		}
	}
	c.cancel()
}

type tunnel struct {
	deviceCapable       bool
	offer               deviceOffer
	enrolledKey         string // accepted enrollment awaiting host reconnect
	workspace           string
	snapshot            *workspacePacket
	lastSnapshotRequest time.Time
	id                  string
	clientSecret        string
	reconnectSecret     string
	bridgeSecret        string // per-control-session secret proving /ws/peer-tunnel & /ws/peer-bridge ownership
	hostGen             uint64
	hostName            string
	peerName            string
	resolvedPeerName    string // current disambiguated name on the relay roster
	harnesses           []core.Harness
	dxhVersion          string
	shareBaseURL        string
	ownerIP             string
	sessionCount        int
	runningCount        int
	needsInputCount     int

	hostSendQ     *boundedQueue
	hostCtx       context.Context
	hostCancel    context.CancelFunc
	hostOnline    bool
	hostOfflineAt time.Time

	clients map[string]*tunnelClient
}

// Server is a stateless, in-memory WebSocket relay between local dxh instances and mobile browsers.
type Server struct {
	cfg            ServerConfig
	mu             sync.Mutex
	tunnels        map[string]*tunnel
	pendingBridges map[string]*pendingPeerBridge
	activeBridges  int
	activeByHost   map[string]int
	mux            *http.ServeMux
	previews       *PreviewBroker
	stopCh         chan struct{}
	stopOnce       sync.Once
	// Semaphores of not-yet-authenticated phone / not-yet-registered host WebSocket connections.
	pendingClients chan struct{}
	pendingUnknown chan struct{}
	pendingHosts   chan struct{}
	statusSem      chan struct{}
	deviceSem      chan struct{}
	hostLimiter    *ipRateLimiter
	deviceLimiter  *ipRateLimiter
	// Acquire deviceWriteMu before mu when changing the device directory.
	deviceWriteMu sync.Mutex
	deviceWriteID string // tunnel with an uncommitted directory write, guarded by mu
}

type ipRateBucket struct {
	tokens float64
	last   time.Time
}

type ipRateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[string]*ipRateBucket
}

func newIPRateLimiter(rate float64, burst int) *ipRateLimiter {
	if rate <= 0 || burst <= 0 {
		return nil
	}
	return &ipRateLimiter{
		rate:    rate,
		burst:   float64(burst),
		buckets: make(map[string]*ipRateBucket),
	}
}

func (l *ipRateLimiter) allow(ip string, now time.Time) bool {
	if l == nil || ip == "" {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[ip]
	if !ok {
		if len(l.buckets) >= maxTrackedRateLimitIPs {
			cutoff := now.Add(-5 * time.Minute)
			var oldestKey string
			var oldestTime time.Time
			for k, v := range l.buckets {
				if v.last.Before(cutoff) {
					delete(l.buckets, k)
					continue
				}
				if oldestKey == "" || v.last.Before(oldestTime) {
					oldestKey, oldestTime = k, v.last
				}
			}
			if len(l.buckets) >= maxTrackedRateLimitIPs && oldestKey != "" {
				delete(l.buckets, oldestKey)
			}
		}
		b = &ipRateBucket{tokens: l.burst, last: now}
		l.buckets[ip] = b
	}
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens = min(l.burst, b.tokens+elapsed*l.rate)
		b.last = now
	}
	if b.tokens < 1.0 {
		return false
	}
	b.tokens -= 1.0
	return true
}

// NewServer constructs a relay Server ready to mount on an http.Server or httptest.Server.
func NewServer(cfg ServerConfig) *Server {
	if cfg.DisconnectGrace <= 0 {
		cfg.DisconnectGrace = 5 * time.Minute
	}
	cfg.PublicURL = strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/")
	cfg.PreviewDomain, _ = ValidatePreviewDomain(cfg.PreviewDomain, cfg.PublicURL)
	cfg.HostToken = strings.TrimSpace(cfg.HostToken)

	s := &Server{
		cfg:            cfg,
		tunnels:        make(map[string]*tunnel),
		pendingBridges: make(map[string]*pendingPeerBridge),
		activeByHost:   make(map[string]int),
		mux:            http.NewServeMux(),
		stopCh:         make(chan struct{}),
		pendingClients: make(chan struct{}, maxPendingConns),
		pendingUnknown: make(chan struct{}, maxPendingUnknownTunnel),
		pendingHosts:   make(chan struct{}, maxPendingConns),
		statusSem:      make(chan struct{}, maxConcurrentStatusQueries),
	}
	s.previews = NewPreviewBroker(cfg.PreviewDomain, cfg.PublicURL, s.clientIP)
	if s.previews != nil {
		s.previews.publicBase = s.publicBaseURL
		s.mux.HandleFunc("GET "+previewBridgePath, s.previews.HandleBridgeWS)
	}
	rate := cfg.HostConnectRatePerSec
	burst := cfg.HostConnectBurst
	if s.isOpenRelay() {
		if rate <= 0 {
			rate = defaultOpenHostConnectRate
		}
		if burst <= 0 {
			burst = defaultOpenHostConnectBurst
		}
	}
	s.hostLimiter = newIPRateLimiter(rate, burst)
	if s.devicesEnabled() {
		s.deviceSem = make(chan struct{}, maxConcurrentStatusQueries)
		s.deviceLimiter = newIPRateLimiter(defaultOpenHostConnectRate, defaultOpenHostConnectBurst)
		s.phoneAPI("POST", "/api/devices", "Authorization, Content-Type", s.handleDevices)
	}
	s.phoneAPI("GET", "/api/workspace", "Authorization, If-None-Match", s.handleWorkspace)
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /api/host/check", s.handleHostCheck)
	s.phoneAPI("POST", "/api/hosts/status", "Content-Type", s.handleHostsStatus)
	if cfg.ServePWA {
		s.mux.HandleFunc("GET /manifest.webmanifest", s.handleManifest)
		s.mux.HandleFunc("GET /sw.js", s.handleServiceWorker)
		s.mux.HandleFunc("GET /jsqr.min.js", s.handleJsQR)
		s.mux.HandleFunc("GET /apple-touch-icon.png", serveIcon("icon-180.png", "image/png"))
		// The gateway also serves the shared static assets under /icons/.
		s.mux.HandleFunc("GET /icons/preview.html", serveIcon("preview.html", "text/html; charset=utf-8"))
		s.mux.HandleFunc("GET /icons/icon.svg", serveIcon("icon.svg", "image/svg+xml"))
		for _, name := range []string{"icon-180.png", "icon-192.png", "icon-512.png", "icon-maskable-512.png"} {
			s.mux.HandleFunc("GET /icons/"+name, serveIcon(name, "image/png"))
		}
		s.mux.HandleFunc("GET /", s.handleRoot)
		s.mux.HandleFunc("GET /oauth/callback", HandleWorkOAuthCallback)
		s.mux.HandleFunc("GET /r/{tunnelID}", s.handleRemotePage)
	} else {
		s.mux.HandleFunc("GET /", s.handleRelayRoot)
		s.mux.HandleFunc("GET /r/{tunnelID}", s.handleRelayNotice)
	}
	s.mux.HandleFunc("GET /ws/host", s.handleHostWS)
	s.mux.HandleFunc("GET /ws/client", s.handleClientWS)
	s.mux.HandleFunc("GET /ws/peer-tunnel", s.handlePeerTunnel)
	s.mux.HandleFunc("GET /ws/peer-bridge", s.handlePeerBridge)

	go s.reapLoop()
	return s
}

// Browser origins do not include paths. Only expose the two authenticated
// phone APIs to the account that publishes the DXH app. Never allow cookies.
const (
	pagesOrigin = "https://dexianta.github.io"
	pagesAppURL = pagesOrigin + "/dxh/"
)

func (s *Server) phoneAPI(method, path, headers string, handler http.HandlerFunc) {
	serve := func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Add("Vary", "Origin")
		allowed := r.Header.Get("Origin") == pagesOrigin
		if r.Method == http.MethodOptions {
			h.Add("Vary", "Access-Control-Request-Method")
			if !allowed || r.Header.Get("Access-Control-Request-Method") != method {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			h.Set("Access-Control-Allow-Origin", pagesOrigin)
			h.Set("Access-Control-Allow-Methods", method)
			h.Set("Access-Control-Allow-Headers", headers)
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if allowed {
			h.Set("Access-Control-Allow-Origin", pagesOrigin)
			h.Set("Access-Control-Expose-Headers", "ETag")
		}
		handler(w, r)
	}
	s.mux.HandleFunc(method+" "+path, serve)
	s.mux.HandleFunc("OPTIONS "+path, serve)
}

// Handler returns the HTTP handler for the relay server.
func (s *Server) Handler() http.Handler {
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.previews.MatchHost(r.Host); ok {
		s.previews.ServePreview(w, r, id)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// Close shuts down background maintenance and disconnects active tunnels.
func (s *Server) Close() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.previews.Close()
	for id, t := range s.tunnels {
		if t.hostCancel != nil {
			t.hostCancel()
		}
		for _, c := range t.clients {
			c.cancel()
		}
		delete(s.tunnels, id)
	}
}

func (s *Server) reapLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.reapExpiredTunnels(time.Now())
		}
	}
}

func (s *Server) reapExpiredTunnels(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, t := range s.tunnels {
		if !t.hostOnline && !t.hostOfflineAt.IsZero() && now.Sub(t.hostOfflineAt) > s.cfg.DisconnectGrace {
			for _, c := range t.clients {
				c.revoke("Host disconnected")
			}
			delete(s.tunnels, id)
		}
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	tunnels := len(s.tunnels)
	clients := 0
	for _, t := range s.tunnels {
		clients += len(t.clients)
	}
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":  "ok",
		"version": core.Version,
		"tunnels": tunnels,
		"clients": clients,
	})
}

func (s *Server) handleHostCheck(w http.ResponseWriter, r *http.Request) {
	if !s.checkHostAuth(r) {
		http.Error(w, "unauthorized host token", http.StatusUnauthorized)
		return
	}
	scope := s.cfg.WorkspaceAuth[bearerToken(r)]
	peerHub := s.peerAllowedForScope(scope)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":         "ok",
		"version":        core.Version,
		"auth_required":  s.hostAuthRequired() && !s.cfg.OpenRelay,
		"open_relay":     s.isOpenRelay(),
		"workspace":      scope != "",
		"hmac_auth":      true,
		"peer_hub":       peerHub,
		"isolated_hosts": !peerHub,
	})
}

func (s *Server) handleRelayRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	s.handleRelayNotice(w, r)
}

const relayNoticeHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer"><title>DXH Relay</title>
<style>body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:#14171c;color:#e6edf3;font:15px/1.5 -apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif}main{max-width:420px;background:#1b1f27;border:1px solid #2c3340;border-radius:14px;padding:22px}h1{margin:0 0 8px;font-size:18px}p{margin:0 0 14px;color:#9ca6b2}a{display:inline-block;padding:10px 14px;border-radius:10px;background:#79c0ff;color:#111;font-weight:650;text-decoration:none}</style>
</head><body><main><h1>DXH Relay Server</h1>
<p>This relay does not serve the mobile web app. Open DXH on GitHub Pages, then scan or paste your pairing link inside the app.</p>
<a href="` + pagesAppURL + `" rel="noopener noreferrer">Open DXH on GitHub Pages</a>
</main></body></html>
`

func (s *Server) handleRelayNotice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	_, _ = w.Write([]byte(relayNoticeHTML))
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	s.handleRemotePage(w, r)
}

func (s *Server) handleRemotePage(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "ui asset unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", s.pageCSP(r))
	// Like Pages, declare the asset base for this CSP-protected installation.
	data = bytes.Replace(data, []byte(`<html lang="en">`), []byte(`<html lang="en" data-app-base="/">`), 1)
	_, _ = w.Write(data)
}

var (
	inlineScriptHashesOnce sync.Once
	inlineScriptHashes     []string
	safeHostPattern        = regexp.MustCompile(`^[A-Za-z0-9.:\[\]-]+$`)
)

// inlineScriptSources returns 'sha256-…' CSP sources for every inline <script> in html, so the
// page's own script runs while injected scripts / inline handlers / javascript: URLs don't.
// Computed from the embedded file, so edits to index.html never desync the policy.
func inlineScriptSources(html []byte) []string {
	lower := bytes.ToLower(html)
	var out []string
	for i := 0; ; {
		start := bytes.Index(lower[i:], []byte("<script"))
		if start < 0 {
			return out
		}
		start += i
		tagEnd := bytes.IndexByte(lower[start:], '>')
		if tagEnd < 0 {
			return out
		}
		tagEnd += start
		end := bytes.Index(lower[tagEnd:], []byte("</script"))
		if end < 0 {
			return out
		}
		end += tagEnd
		if !bytes.Contains(lower[start:tagEnd], []byte("src=")) {
			sum := sha256.Sum256(html[tagEnd+1 : end])
			out = append(out, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
		}
		i = end
	}
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) trustProxyHeaders(r *http.Request) bool {
	return s.cfg.TrustProxyHeaders || isLoopbackRemoteAddr(r.RemoteAddr)
}

func (s *Server) clientIP(r *http.Request) string {
	if s.trustProxyHeaders(r) {
		if cfIP := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cfIP != "" {
			if ip := net.ParseIP(cfIP); ip != nil {
				return ip.String()
			}
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if ip := net.ParseIP(first); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return host
}

func (s *Server) isOpenRelay() bool {
	return s.cfg.OpenRelay || (s.cfg.HostToken == "" && len(s.cfg.WorkspaceAuth) == 0)
}

func (s *Server) maxTunnelsPerIP() int {
	if s.cfg.MaxTunnelsPerIP > 0 {
		return s.cfg.MaxTunnelsPerIP
	}
	if s.isOpenRelay() {
		return defaultOpenMaxTunnelsPerIP
	}
	return 0
}

// pageCSP is the Content-Security-Policy for the phone page: only its own inline script, inline
// styles (style attributes are used throughout), Google Fonts, and WebSockets to this origin.
func (s *Server) pageCSP(r *http.Request) string {
	inlineScriptHashesOnce.Do(func() {
		if data, err := webFS.ReadFile("web/index.html"); err == nil {
			inlineScriptHashes = inlineScriptSources(data)
		}
	})
	connect := "'self'"
	host := ""
	if s.cfg.PublicURL != "" {
		if u, err := url.Parse(s.cfg.PublicURL); err == nil && u.Host != "" {
			host = u.Host
		}
	}
	if host == "" {
		host = r.Host
		if s.trustProxyHeaders(r) {
			if xfHost := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); xfHost != "" && safeHostPattern.MatchString(xfHost) {
				host = xfHost
			}
		}
	}
	if host != "" && safeHostPattern.MatchString(host) {
		// Older Safari doesn't treat ws(s): as covered by 'self'.
		connect += " wss://" + host + " ws://" + host
	}
	// Allow direct Tailscale MagicDNS WSS and HTTPS health probes for Tailscale-first routing.
	connect += " wss://*.ts.net:* wss://*.ts.net https://*.ts.net:* https://*.ts.net"
	return pagePolicy(connect, inlineScriptHashes)
}

func pagePolicy(connect string, hashes []string) string {
	// 'self' covers the page's own script files (the QR scanner loads /jsqr.min.js on demand);
	// inline scripts are allowed only by hash.
	scripts := "'self'"
	if len(hashes) > 0 {
		scripts += " " + strings.Join(hashes, " ")
	}
	return strings.Join([]string{
		"default-src 'none'",
		"script-src " + scripts,
		"style-src 'self' 'unsafe-inline'",
		"font-src 'self'",
		"img-src 'self' data: blob:", // blob: = a QR photo picked from the library
		"media-src 'self' blob: mediastream:",
		previewFramePolicy,
		"connect-src " + connect,
		"manifest-src 'self'",
		"worker-src 'self'",
		"base-uri 'none'",
		"form-action 'none'",
		"frame-ancestors 'none'",
	}, "; ")
}

func (s *Server) publicBaseURL(r *http.Request) string {
	if s.cfg.PublicURL != "" {
		return s.cfg.PublicURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if s.trustProxyHeaders(r) {
		if xfProto := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])); xfProto == "http" || xfProto == "https" {
			scheme = xfProto
		}
	}
	host := r.Host
	if s.trustProxyHeaders(r) {
		if xfHost := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); xfHost != "" && safeHostPattern.MatchString(xfHost) {
			host = xfHost
		}
	}
	return scheme + "://" + host
}

func bearerToken(r *http.Request) string {
	got := ""
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		got = strings.TrimSpace(auth[7:])
	}
	if got == "" {
		got = strings.TrimSpace(r.Header.Get("X-DXH-Host-Token"))
	}
	return got
}

func (s *Server) checkHostAuth(r *http.Request) bool {
	if !s.hostAuthRequired() {
		return true
	}
	got := bearerToken(r)
	if got == "" {
		return s.cfg.OpenRelay
	}
	if s.cfg.WorkspaceAuth[got] != "" {
		return true
	}
	if s.cfg.HostToken == "" || len(got) != len(s.cfg.HostToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.HostToken)) == 1
}

// acquirePending reserves a slot for a connection that hasn't authenticated yet. The returned
// release func is idempotent.
func acquirePending(pool chan struct{}) (release func(), ok bool) {
	select {
	case pool <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-pool }) }, true
	default:
		return nil, false
	}
}

func (s *Server) handleHostWS(w http.ResponseWriter, r *http.Request) {
	if !s.checkHostAuth(r) {
		http.Error(w, "unauthorized host token", http.StatusUnauthorized)
		return
	}
	ownerIP := s.clientIP(r)
	if !s.hostLimiter.allow(ownerIP, time.Now()) {
		http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	release, ok := acquirePending(s.pendingHosts)
	if !ok {
		http.Error(w, "too many pending connections", http.StatusServiceUnavailable)
		return
	}
	defer release()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Host connects from CLI (non-browser).
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(maxHostRegisterFrameBytes)
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Wait up to 10s for initial registration frame.
	regCtx, regCancel := context.WithTimeout(ctx, 10*time.Second)
	_, raw, err := conn.Read(regCtx)
	regCancel()
	release()
	if err != nil {
		return
	}
	conn.SetReadLimit(MaxHostFrameBytes)
	var reg HostEnvelope
	if err := json.Unmarshal(raw, &reg); err != nil || reg.Type != "register" {
		_ = writeWSJSON(ctx, conn, HostEnvelope{Type: "error", Error: "expected register frame"})
		_ = conn.Close(websocket.StatusPolicyViolation, "expected register")
		return
	}
	if strings.TrimSpace(reg.ClientSecret) == "" {
		sec, err := core.RandomToken(24)
		if err != nil {
			return
		}
		reg.ClientSecret = sec
	}
	if strings.TrimSpace(reg.ReconnectSecret) == "" {
		sec, err := core.RandomToken(24)
		if err != nil {
			return
		}
		reg.ReconnectSecret = sec
	}

	sendQ := newBoundedQueue(defaultQueueMaxFrames, defaultQueueMaxBytes)
	baseURL := s.publicBaseURL(r)

	reg.workspaceScope = s.cfg.WorkspaceAuth[bearerToken(r)]
	reg.DeviceCapable = reg.DeviceCapable && s.devicesEnabled() && bearerToken(r) == "" && !s.peerAllowedForScope(reg.workspaceScope)
	t, _, _, err := s.registerHost(reg, baseURL, ownerIP, sendQ, ctx, cancel)
	if err != nil {
		_ = writeWSJSON(ctx, conn, HostEnvelope{Type: "error", Error: err.Error()})
		_ = conn.Close(websocket.StatusPolicyViolation, err.Error())
		return
	}

	// Start dedicated writer + ping goroutine for this host connection.
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer sendQ.Close()
		pingTicker := time.NewTicker(25 * time.Second)
		defer pingTicker.Stop()
		for {
			if msg, ok := sendQ.Pop(); ok {
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, msg)
				wcancel()
				if err != nil {
					cancel()
					return
				}
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-sendQ.Notify():
			case <-pingTicker.C:
				pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	revoked := false
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			break
		}
		var env HostEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		switch env.Type {
		case "device_offer":
			s.offerDevice(t, sendQ, env)
		case "workspace_snapshot":
			s.storeWorkspace(t, sendQ, env.Workspace)
		case "host_counts":
			s.updateTunnelCounts(t.id, sendQ, env.SessionCount, env.RunningCount, env.NeedsInputCount)
		case "relay":
			s.relayHostToClients(t.id, sendQ, env.ClientID, env.Payload)
		case "preview_register", "preview_unregister":
			s.handlePreviewRegistration(t.id, sendQ, env)
		case "rotate":
			if newSec := strings.TrimSpace(env.ClientSecret); newSec != "" {
				newURL := s.rotateTunnelSecret(t.id, sendQ, newSec)
				if newURL != "" {
					sendQ.PushJSON(HostEnvelope{
						Type:          "registered",
						Protocol:      ProtocolVersion,
						TunnelID:      t.id,
						ShareURL:      newURL,
						PreviewDomain: s.previewDomain(newURL),
					}, "")
				}
			}
		case "revoke_client":
			if cid := strings.TrimSpace(env.ClientID); cid != "" {
				s.revokeClient(t.id, sendQ, cid, "Device disconnected by host")
			}
		case "revoke":
			err := s.revokeTunnel(t.id, sendQ, "Remote control stopped by host")
			if env.ReqID != "" {
				result := HostEnvelope{Type: "revoke_result", ReqID: env.ReqID}
				if err != nil {
					result.Error = err.Error()
				}
				wctx, done := context.WithTimeout(ctx, 2*time.Second)
				_ = writeWSJSON(wctx, conn, result)
				done()
			}
			if err != nil {
				log.Printf("dxh relay: tunnel %s revocation failed: %v", t.id, err)
				continue
			}
			revoked = true
			cancel()
		case "peer_dial_reject":
			if sid := strings.TrimSpace(env.StreamID); sid != "" {
				s.rejectPendingBridge(t.id, sid)
			}
		case "ping":
			sendQ.PushJSON(HostEnvelope{Type: "pong"}, "")
		}
	}

	cancel()
	<-writerDone
	if !revoked {
		s.markHostOffline(t.id, sendQ)
	}
}

// Client-facing auth errors. The phone keeps retrying on remoteErrHostOffline and stops only
// when the link itself is no longer valid (remoteErrLinkRevoked / "rotated").
const (
	remoteErrHostOffline = "dxh host is offline — waiting for it to come back"
	remoteErrLinkRevoked = "This link was revoked or rotated — scan the new QR"
	// Not "revoked": the phone keeps retrying, and gets in once another device leaves.
	remoteErrTooManyClients = "Too many devices are connected to this dxh — retrying"
)

type reconnectedClient struct {
	id  string
	e2e bool
}

func (s *Server) registerHost(reg HostEnvelope, baseURL, ownerIP string, sendQ *boundedQueue, hostCtx context.Context, cancel context.CancelFunc) (*tunnel, []reconnectedClient, string, error) {
	sendQ.cancelOnOverflow = cancel
	tid := strings.TrimSpace(reg.TunnelID)
	if tid != "" && !ValidTunnelID(tid) {
		return nil, nil, "", errors.New("invalid tunnel_id (want 6-64 chars of A-Z a-z 0-9 _ -)")
	}
	if len(reg.ClientSecret) > maxSecretLen || len(reg.ReconnectSecret) > maxSecretLen {
		return nil, nil, "", errors.New("secret too long")
	}
	if len(reg.HostName) > maxHostNameLen {
		reg.HostName = truncateRunesSingleLine(reg.HostName, maxHostNameLen/4)
	}
	reg.DXHVersion = sanitizePrintableASCII(reg.DXHVersion, 32)

	s.mu.Lock()
	defer s.mu.Unlock()
	if tid != "" && s.deviceWriteID == tid {
		return nil, nil, "", errors.New("device directory update in progress; retry registration")
	}
	if reg.DeviceCapable && s.devicesEnabled() && validDeviceToken(reg.DeviceKey) {
		if rec, ok := s.cfg.Devices.Devices[tid]; ok && rec.Key == deviceDigest(reg.DeviceKey) {
			reg.workspaceScope = devicePrefix + rec.Owner
		}
	}
	var bridgeSec string
	if s.peerAllowedForScope(reg.workspaceScope) {
		var err error
		bridgeSec, err = core.RandomToken(24)
		if err != nil {
			return nil, nil, "", err
		}
	}

	if tid != "" {
		if existing, ok := s.tunnels[tid]; ok {
			if len(existing.reconnectSecret) != len(reg.ReconnectSecret) ||
				subtle.ConstantTimeCompare([]byte(existing.reconnectSecret), []byte(reg.ReconnectSecret)) != 1 {
				return nil, nil, "", errors.New("tunnel_id already in use")
			}
			// Reclaim existing tunnel cleanly (including when the same host switches between
			// workspace-key and open-relay mode on this server).
			if existing.hostCancel != nil {
				existing.hostCancel()
			}
			s.previews.UnregisterOwner(tid)
			existing.deviceCapable = reg.DeviceCapable
			existing.offer = deviceOffer{}
			existing.enrolledKey = ""
			previousScope := existing.workspace
			existing.workspace = reg.workspaceScope
			if previousScope != existing.workspace {
				s.broadcastPeersLocked(previousScope)
			}
			existing.snapshot = nil
			existing.hostSendQ = sendQ
			existing.hostCtx = hostCtx
			existing.hostCancel = cancel
			existing.hostGen++
			existing.bridgeSecret = bridgeSec
			existing.hostOnline = true
			existing.hostOfflineAt = time.Time{}
			existing.shareBaseURL = baseURL
			existing.ownerIP = ownerIP
			if reg.HostName != "" {
				existing.hostName = reg.HostName
			}
			if reg.PeerName != "" {
				existing.peerName = sanitizeRelayPeerName(reg.PeerName, existing.hostName)
			} else if existing.peerName == "" {
				existing.peerName = sanitizeRelayPeerName("", existing.hostName)
			}
			if len(reg.Harnesses) > 0 {
				existing.harnesses = sanitizeRelayHarnesses(reg.Harnesses)
			}
			if reg.DXHVersion != "" {
				existing.dxhVersion = reg.DXHVersion
			}
			existing.sessionCount = clampHostCount(reg.SessionCount)
			existing.runningCount = clampHostCount(reg.RunningCount)
			existing.needsInputCount = clampHostCount(reg.NeedsInputCount)
			// If the host rotated its client secret while offline, apply it and revoke stale clients.
			// The same secret in its other form (raw ↔ derived, when the host's capability probe
			// comes out differently on a reconnect) is not a rotation: keep the phones, and keep
			// the derived form, which never reveals the raw secret.
			switch {
			case reg.ClientSecret == "":
			case sameRelaySecret(reg.ClientSecret, existing.clientSecret):
				if relaySecretMatches(existing.clientSecret, reg.ClientSecret) && reg.ClientSecret == DeriveRelayAuthToken(existing.clientSecret) {
					existing.clientSecret = reg.ClientSecret // upgrade a raw secret to its derived form
				}
			default:
				existing.clientSecret = reg.ClientSecret
				for cid, c := range existing.clients {
					c.revoke("Share link rotated by host")
					delete(existing.clients, cid)
				}
			}
			rcs := make([]reconnectedClient, 0, len(existing.clients))
			for cid, c := range existing.clients {
				rcs = append(rcs, reconnectedClient{id: cid, e2e: c.e2e})
				c.sendQ.PushJSON(ClientEnvelope{
					Type:     "host_status",
					Online:   true,
					HostName: existing.hostName,
				}, "")
			}
			s.announceRegistrationLocked(existing)
			// Replay membership before unlocking. A waiting phone's next
			// command or departure must follow its join on the new stream.
			for _, rc := range rcs {
				sendQ.PushJSON(HostEnvelope{
					Type:        "client_joined",
					ClientID:    rc.id,
					ClientCount: len(rcs),
					E2E:         rc.e2e,
				}, "")
			}
			return existing, rcs, bridgeSec, nil
		}
	} else {
		if len(s.tunnels) >= maxTunnelsPerServer {
			return nil, nil, "", errors.New("server tunnel limit reached")
		}
		for range 8 {
			cand, err := core.RandomToken(8)
			if err != nil {
				return nil, nil, "", err
			}
			if _, exists := s.tunnels[cand]; !exists {
				tid = cand
				break
			}
		}
		if tid == "" {
			return nil, nil, "", errors.New("could not allocate tunnel id")
		}
	}

	if len(s.tunnels) >= maxTunnelsPerServer {
		return nil, nil, "", errors.New("server tunnel limit reached")
	}
	if maxPerIP := s.maxTunnelsPerIP(); maxPerIP > 0 && ownerIP != "" {
		ipCount := 0
		for _, existing := range s.tunnels {
			if existing.ownerIP == ownerIP {
				ipCount++
			}
		}
		if ipCount >= maxPerIP {
			return nil, nil, "", errors.New("per-IP tunnel limit reached")
		}
	}

	t := &tunnel{
		deviceCapable:   reg.DeviceCapable,
		workspace:       reg.workspaceScope,
		id:              tid,
		clientSecret:    reg.ClientSecret,
		reconnectSecret: reg.ReconnectSecret,
		bridgeSecret:    bridgeSec,
		hostGen:         1,
		hostName:        reg.HostName,
		peerName:        sanitizeRelayPeerName(reg.PeerName, reg.HostName),
		harnesses:       sanitizeRelayHarnesses(reg.Harnesses),
		dxhVersion:      reg.DXHVersion,
		shareBaseURL:    baseURL,
		ownerIP:         ownerIP,
		sessionCount:    clampHostCount(reg.SessionCount),
		runningCount:    clampHostCount(reg.RunningCount),
		needsInputCount: clampHostCount(reg.NeedsInputCount),
		hostSendQ:       sendQ,
		hostCtx:         hostCtx,
		hostCancel:      cancel,
		hostOnline:      true,
		clients:         make(map[string]*tunnelClient),
	}
	s.tunnels[tid] = t
	s.announceRegistrationLocked(t)
	return t, nil, bridgeSec, nil
}

// Enqueue registration before a concurrent peer update can reach this host.
// The agent needs its registration result before it can accept the roster.
func (s *Server) announceRegistrationLocked(t *tunnel) {
	shareURL := ""
	if s.cfg.PublicURL != "" {
		shareURL = fmt.Sprintf("%s/r/%s#%s", s.cfg.PublicURL, t.id, t.clientSecret)
	}
	t.hostSendQ.PushJSON(HostEnvelope{
		Type:             "registered",
		Protocol:         ProtocolVersion,
		TunnelID:         t.id,
		ShareURL:         shareURL,
		PreviewDomain:    s.previewDomain(t.shareBaseURL),
		ClientCount:      len(t.clients),
		PeerHub:          s.peerAllowedForScope(t.workspace),
		WorkspaceEnabled: t.workspace != "" && !t.deviceCapable,
		DeviceCapable:    t.deviceCapable,
		BridgeSecret:     t.bridgeSecret,
	}, "")

	s.broadcastPeersLocked(t.workspace)
}

func clampHostCount(n int) int {
	if n < 0 {
		return 0
	}
	if n > 10000 {
		return 10000
	}
	return n
}

func (s *Server) updateTunnelCounts(tunnelID string, ownerQ *boundedQueue, sessions, running, needsInput int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tunnels[tunnelID]
	if !ok || t.hostSendQ != ownerQ {
		return
	}
	t.sessionCount = clampHostCount(sessions)
	t.runningCount = clampHostCount(running)
	t.needsInputCount = clampHostCount(needsInput)
}

func (s *Server) relayHostToClients(tunnelID string, ownerQ *boundedQueue, targetClientID string, payload json.RawMessage) {
	if len(payload) == 0 {
		return
	}
	s.mu.Lock()
	t, ok := s.tunnels[tunnelID]
	if !ok || t.hostSendQ != ownerQ {
		s.mu.Unlock()
		return
	}
	var targets []*tunnelClient
	if targetClientID != "" {
		if c, ok := t.clients[targetClientID]; ok {
			targets = []*tunnelClient{c}
		}
	} else {
		targets = make([]*tunnelClient, 0, len(t.clients))
		for _, c := range t.clients {
			targets = append(targets, c)
		}
	}
	s.mu.Unlock()

	// Coalesce task_update frames (unencrypted) per client; E2E frames are opaque and ordered.
	var hdr struct {
		Type string `json:"type"`
	}
	replaceKey := ""
	if json.Unmarshal(payload, &hdr) == nil && hdr.Type == "task_update" {
		replaceKey = "task_update"
	}
	for _, c := range targets {
		c.sendQ.Push(payload, replaceKey)
	}
}

func (s *Server) rotateTunnelSecret(tunnelID string, ownerQ *boundedQueue, newSecret string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tunnels[tunnelID]
	if !ok || t.hostSendQ != ownerQ {
		return ""
	}
	t.snapshot = nil
	t.offer = deviceOffer{}
	t.clientSecret = newSecret
	for cid, c := range t.clients {
		c.revoke("Share link rotated by host")
		delete(t.clients, cid)
	}
	if s.cfg.PublicURL != "" {
		return fmt.Sprintf("%s/r/%s#%s", s.cfg.PublicURL, t.id, t.clientSecret)
	}
	return ""
}

func (s *Server) revokeClient(tunnelID string, ownerQ *boundedQueue, clientID, reason string) {
	s.mu.Lock()
	t, ok := s.tunnels[tunnelID]
	if !ok || t.hostSendQ != ownerQ {
		s.mu.Unlock()
		return
	}
	c, exists := t.clients[clientID]
	if !exists {
		s.mu.Unlock()
		return
	}
	delete(t.clients, clientID)
	s.mu.Unlock()
	c.revoke(reason)
}

func (s *Server) revokeTunnel(tunnelID string, ownerQ *boundedQueue, reason string) error {
	s.mu.Lock()
	if s.devicesEnabled() {
		_, enrolled := s.cfg.Devices.Devices[tunnelID]
		if enrolled || s.deviceWriteID == tunnelID {
			s.mu.Unlock()
			s.deviceWriteMu.Lock()
			defer s.deviceWriteMu.Unlock()
			s.mu.Lock()
		}
	}
	defer s.mu.Unlock()
	t, ok := s.tunnels[tunnelID]
	if !ok || t.hostSendQ != ownerQ {
		return errors.New("tunnel is no longer registered on this connection")
	}
	if s.devicesEnabled() {
		entry, enrolled := s.cfg.Devices.Devices[tunnelID]
		if enrolled && (t.workspace == devicePrefix+entry.Owner || t.enrolledKey == entry.Key) {
			if err := s.updateDeviceLocked(tunnelID, deviceRecord{}); err != nil {
				return errors.New("could not save workspace revocation; try again")
			}
		}
	}
	for _, c := range t.clients {
		c.revoke(reason)
	}
	s.previews.UnregisterOwner(tunnelID)
	delete(s.tunnels, tunnelID)
	s.broadcastPeersLocked(t.workspace)
	return nil
}

func (s *Server) markHostOffline(tunnelID string, ownerQ *boundedQueue) {
	s.mu.Lock()
	t, ok := s.tunnels[tunnelID]
	if !ok || t.hostSendQ != ownerQ {
		s.mu.Unlock()
		return
	}
	s.previews.UnregisterOwner(tunnelID)
	t.hostOnline = false
	t.hostOfflineAt = time.Now()
	t.hostSendQ = nil
	t.hostCtx = nil
	t.hostCancel = nil
	t.bridgeSecret = ""
	for _, c := range t.clients {
		c.sendQ.PushJSON(ClientEnvelope{
			Type:     "host_status",
			Online:   false,
			HostName: t.hostName,
		}, "")
	}
	s.broadcastPeersLocked(t.workspace)
	s.mu.Unlock()
}

func (s *Server) handleClientWS(w http.ResponseWriter, r *http.Request) {
	tunnelID := strings.TrimSpace(r.URL.Query().Get("tunnel"))
	if tunnelID == "" {
		http.Error(w, "missing tunnel parameter", http.StatusBadRequest)
		return
	}
	if !ValidTunnelID(tunnelID) {
		http.Error(w, "invalid tunnel parameter", http.StatusBadRequest)
		return
	}
	pool := s.pendingClients
	s.mu.Lock()
	_, known := s.tunnels[tunnelID]
	s.mu.Unlock()
	if !known {
		pool = s.pendingUnknown
	}
	release, ok := acquirePending(pool)
	if !ok {
		http.Error(w, "too many pending connections", http.StatusServiceUnavailable)
		return
	}
	defer release()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Auth is enforced via high-entropy capability secret in first frame.
	})
	if err != nil {
		return
	}
	// The auth frame is tiny; don't let unauthenticated peers make us buffer MiBs.
	conn.SetReadLimit(MaxClientAuthFrameBytes)
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Require capability secret in the first frame within 5s.
	authCtx, authCancel := context.WithTimeout(ctx, 5*time.Second)
	_, raw, err := conn.Read(authCtx)
	authCancel()
	release()
	if err != nil {
		return
	}
	var authMsg ClientEnvelope
	if err := json.Unmarshal(raw, &authMsg); err != nil || authMsg.Type != "auth" {
		_ = writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth_err", Error: "authentication required"})
		_ = conn.Close(websocket.StatusPolicyViolation, "auth required")
		return
	}

	cid, err := core.RandomToken(8)
	if err != nil {
		return
	}
	sendQ := newBoundedQueue(defaultQueueMaxFrames, defaultQueueMaxBytes)
	revokeCh := make(chan []byte, 1)

	if _, _, attached := s.attachClient(tunnelID, authMsg.Token, cid, authMsg.E2E, sendQ, revokeCh, cancel); !attached {
		// Tell the phone which failure this is: an unknown tunnel just means the dxh host is
		// offline/restarting (the same link works again once it re-registers), while a known
		// tunnel with a wrong secret means the link was rotated or revoked.
		msg := remoteErrHostOffline
		s.mu.Lock()
		if t, exists := s.tunnels[tunnelID]; exists {
			msg = remoteErrLinkRevoked
			if relaySecretMatches(t.clientSecret, authMsg.Token) {
				msg = remoteErrTooManyClients // a good link: only the device cap stopped it
			}
		}
		s.mu.Unlock()
		_ = writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth_err", Error: msg})
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid link")
		return
	}
	defer s.detachClient(tunnelID, cid)
	conn.SetReadLimit(MaxClientFrameBytes)

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer sendQ.Close()
		pingTicker := time.NewTicker(25 * time.Second)
		defer pingTicker.Stop()
		for {
			select {
			case finalMsg := <-revokeCh:
				wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = conn.Write(wctx, websocket.MessageText, finalMsg)
				_ = conn.Close(websocket.StatusNormalClosure, "revoked")
				wcancel()
				cancel()
				return
			default:
			}
			if msg, ok := sendQ.Pop(); ok {
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, msg)
				wcancel()
				if err != nil {
					cancel()
					return
				}
				continue
			}
			select {
			case <-ctx.Done():
				return
			case finalMsg := <-revokeCh:
				wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = conn.Write(wctx, websocket.MessageText, finalMsg)
				_ = conn.Close(websocket.StatusNormalClosure, "revoked")
				wcancel()
				cancel()
				return
			case <-sendQ.Notify():
			case <-pingTicker.C:
				pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			break
		}
		var env ClientEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		if env.Type == "ping" {
			sendQ.PushJSON(ClientEnvelope{Type: "pong"}, "")
			continue
		}
		s.relayClientToHost(tunnelID, cid, data)
	}

	cancel()
	<-writerDone
}

func (s *Server) attachClient(tunnelID, token, cid string, e2e bool, sendQ *boundedQueue, revokeCh chan []byte, cancel context.CancelFunc) (hostName string, hostOnline bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, exists := s.tunnels[tunnelID]
	if !exists {
		return "", false, false
	}
	if (t.workspace != "" && !e2e) || !relaySecretMatches(t.clientSecret, token) {
		return "", false, false
	}
	if len(t.clients) >= maxClientsPerTunnel {
		return "", false, false
	}
	// Enqueue auth_ok BEFORE exposing this client to the host (t.clients + client_joined)
	// so auth_ok is strictly guaranteed to precede the host's initial state_sync frame.
	sendQ.cancelOnOverflow = cancel
	if !sendQ.PushJSON(ClientEnvelope{
		Type:       "auth_ok",
		TunnelID:   tunnelID,
		HostName:   t.hostName,
		DXHVersion: core.Version,
		Online:     t.hostOnline,
		E2E:        e2e,
	}, "") {
		return "", false, false
	}
	t.clients[cid] = &tunnelClient{
		id:       cid,
		e2e:      e2e,
		sendQ:    sendQ,
		revokeCh: revokeCh,
		cancel:   cancel,
	}
	if t.hostOnline && t.hostSendQ != nil {
		t.hostSendQ.PushJSON(HostEnvelope{
			Type:        "client_joined",
			ClientID:    cid,
			ClientCount: len(t.clients),
			E2E:         e2e,
		}, "")
	}
	return t.hostName, t.hostOnline, true
}

func (s *Server) detachClient(tunnelID, cid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, exists := s.tunnels[tunnelID]
	if !exists {
		return
	}
	if _, ok := t.clients[cid]; !ok {
		return
	}
	delete(t.clients, cid)
	if t.hostOnline && t.hostSendQ != nil {
		t.hostSendQ.PushJSON(HostEnvelope{
			Type:        "client_left",
			ClientID:    cid,
			ClientCount: len(t.clients),
		}, "")
	}
}

func (s *Server) relayClientToHost(tunnelID, cid string, rawPayload []byte) {
	s.mu.Lock()
	t, exists := s.tunnels[tunnelID]
	if !exists || !t.hostOnline || t.hostSendQ == nil {
		s.mu.Unlock()
		return
	}
	hostQ := t.hostSendQ
	s.mu.Unlock()

	hostQ.PushJSON(HostEnvelope{
		Type:     "relay",
		ClientID: cid,
		Payload:  json.RawMessage(append([]byte(nil), rawPayload...)),
	}, "")
}

func writeWSJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, b)
}
