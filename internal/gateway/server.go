package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/remote"
)

type Server struct {
	cfg      Config
	store    *Store
	mux      *http.ServeMux
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	limit    limiter
	mail     chan loginMail
	google   googleAuth
	previews *remote.PreviewBroker
	hub
}

func NewServer(cfg Config) (*Server, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	assets := remote.WebFS()
	page, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return nil, err
	}
	page = bytes.Replace(page, []byte("<head>"), []byte(`<head><meta name="dxh-gateway" content="1">`), 1)
	csp := remote.PageCSPForHTML(page, cfg.PublicURL)
	if cfg.OpenRelayCoexist {
		// Allow Direct Tailscale MagicDNS WSS/HTTPS probes when personal/normal mode coexists on this server.
		csp = strings.Replace(csp, "connect-src 'self'", "connect-src 'self' wss://*.ts.net:* wss://*.ts.net https://*.ts.net:* https://*.ts.net", 1)
	}
	gsiMode := cfg.GoogleClientID != "" && cfg.GoogleClientSecret == ""
	if gsiMode {
		csp = withGoogleGSICSP(csp)
	}
	store, err := OpenStore(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	if _, err = store.db.Exec("INSERT OR REPLACE INTO gateway_settings(key,value) VALUES('public_url',?)", cfg.PublicURL); err != nil {
		store.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	mux := http.NewServeMux()
	s := &Server{cfg: cfg, store: store, ctx: ctx, cancel: cancel, mux: mux, mail: make(chan loginMail, 128)}
	s.previews = remote.NewPreviewBroker(cfg.PreviewDomain, cfg.PublicURL, s.ip)
	if s.previews != nil {
		mux.HandleFunc("GET /ws/preview-bridge", s.previews.HandleBridgeWS)
	}
	s.pendingAuth = make(chan struct{}, 64)
	s.online = make(map[string]*liveHost)
	s.direct = make(map[string]*liveDirectClient)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		if gsiMode {
			w.Header().Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
		}
		_, _ = w.Write(page)
	})
	asset := func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "apple-touch-icon.png" {
			name = "icons/icon-180.png"
		}
		b, err := fs.ReadFile(assets, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		t := mime.TypeByExtension(path.Ext(name))
		switch path.Ext(name) {
		case ".js":
			t = "application/javascript; charset=utf-8"
		case ".webmanifest":
			t = "application/manifest+json"
		}
		w.Header().Set("Content-Type", t)
		_, _ = w.Write(b)
	}
	for _, p := range []string{"manifest.webmanifest", "sw.js", "jsqr.min.js", "icons/{icon}", "apple-touch-icon.png"} {
		mux.HandleFunc("GET /"+p, asset)
	}
	mux.HandleFunc("GET /oauth/callback", remote.HandleWorkOAuthCallback)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, map[string]string{"status": "ok", "version": core.Version})
	})
	mux.HandleFunc("GET /api/gateway/config", s.config)
	mux.HandleFunc("GET /api/gateway/auth/me", s.me)
	mux.HandleFunc("POST /api/gateway/auth/email/start", s.startEmail)
	mux.HandleFunc("POST /api/gateway/auth/email/verify", s.verifyEmail)
	mux.HandleFunc("GET /api/gateway/auth/magic", s.magicLink)
	mux.HandleFunc("POST /api/gateway/auth/magic", s.magic)
	mux.HandleFunc("GET /api/gateway/auth/google/start", s.googleStart)
	mux.HandleFunc("GET "+callbackPath, s.googleCallback)
	mux.HandleFunc("POST /api/gateway/auth/google/nonce", s.googleNonce)
	mux.HandleFunc("POST /api/gateway/auth/google/token", s.googleToken)
	mux.HandleFunc("POST /api/gateway/auth/exchange", s.exchange)
	mux.HandleFunc("POST /api/gateway/auth/logout", s.logout)
	mux.HandleFunc("POST /api/gateway/hosts/join", s.join)
	mux.HandleFunc("POST /api/gateway/hosts/enroll", s.enrollOwnHost)
	mux.HandleFunc("GET /api/gateway/hosts", s.hosts)
	mux.HandleFunc("GET /api/host/check", s.hostCheck)
	mux.HandleFunc("GET /ws/host", s.hostWS)
	mux.HandleFunc("GET /ws/gateway/client", s.clientWS)

	s.wg.Go(func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.Sync()
			}
		}
	})
	s.wg.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-s.mail:
				if err := cfg.sendLogin(ctx, m); err != nil {
					fmt.Fprintln(cfg.LogWriter, "gateway email delivery failed")
				}
			}
		}
	})
	return s, nil
}

func (s *Server) Handler() http.Handler { return s }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.previews.MatchHost(r.Host); ok {
		s.previews.ServePreview(w, r, id)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if strings.HasPrefix(r.URL.Path, "/api/gateway/") {
		h := w.Header()
		h.Add("Vary", "Origin")
		join := r.Method == "POST" && r.URL.Path == "/api/gateway/hosts/join"
		switch {
		case s.sameOrigin(r):
			// The portal needs no CORS headers.
		case s.allowedCrossOrigin(r):
			h.Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
			h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Max-Age", "600")
			if join {
				reject(w, 403)
				return
			}
		case len(r.Header.Values("Origin")) != 0 || r.Method == "OPTIONS" || r.Method == "POST" && !join:
			// Only native enrollment can POST without a browser origin.
			reject(w, 403)
			return
		}
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
	} else if r.Method == "POST" && !s.sameOrigin(r) {
		reject(w, 403)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") {
		s.syncChanges(false)
	}
	s.mux.ServeHTTP(w, r)
}
func (s *Server) sameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	return len(origins) == 1 && origins[0] == s.cfg.PublicURL
}

func (s *Server) allowedCrossOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	return len(origins) == 1 && origins[0] != s.cfg.PublicURL && slices.Contains(s.cfg.AllowedOrigins, origins[0])
}

func (s *Server) Close() {
	s.mu.Lock()
	s.closing = true
	for _, dc := range s.direct {
		dc.cancel()
	}
	s.mu.Unlock()
	s.previews.Close()
	s.cancel()
	s.wg.Wait()
	s.store.Close()
}

func (s *Server) join(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DirectHost != nil {
		reject(w, 404)
		return
	}
	if !s.limit.allow("join:"+s.ip(r), 20) {
		reject(w, 429)
		return
	}
	var in struct {
		Token   string `json:"token"`
		Name    string `json:"host_name"`
		Version string `json:"dxh_version"`
	}
	if !decode(w, r, &in) {
		return
	}
	var result Enrollment
	var err error
	switch {
	case strings.HasPrefix(in.Token, "dxgj_"):
		result, err = s.store.join(in.Token, in.Name, in.Version)
	case strings.HasPrefix(in.Token, "dxgw_"):
		result, err = s.store.joinShared(in.Token, in.Name, in.Version)
	default:
		reject(w, 401)
		return
	}
	if err != nil {
		reject(w, 401)
		return
	}
	jsonResponse(w, result)
}

// enrollOwnHost lets an authenticated user mint a short-lived personal coding-machine enrollment
// token (dxgj_...) strictly bound to their own account so they can connect normal `dxh` machines
// directly from the unified PWA without admin CLI access.
func (s *Server) enrollOwnHost(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DirectHost != nil {
		reject(w, 404)
		return
	}
	if !s.sameOrigin(r) {
		reject(w, 403)
		return
	}
	a, err := s.session(r)
	if err != nil {
		reject(w, 401)
		return
	}
	if !s.limit.allow("host-enroll:"+a.User.ID, 20) {
		reject(w, 429)
		return
	}
	var req struct {
		Name           string `json:"name"`
		ExpectedUserID string `json:"expected_user_id"`
	}
	if !decode(w, r, &req) {
		return
	}
	if exp := strings.TrimSpace(req.ExpectedUserID); exp != "" && exp != a.User.ID {
		reject(w, 409)
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) > 64 {
		name = name[:64]
	}
	const ttl = 15 * time.Minute
	raw, err := s.store.EnrollToken(a.User.Email, name, ttl)
	if err != nil {
		reject(w, 500)
		return
	}
	cmd := fmt.Sprintf("dxh server join %s --token %s", strings.TrimRight(s.cfg.PublicURL, "/"), raw)
	jsonResponse(w, map[string]any{
		"ok":         true,
		"token":      raw,
		"email":      a.User.Email,
		"command":    cmd,
		"expires_in": int(ttl.Seconds()),
	})
}

func (s *Server) hosts(w http.ResponseWriter, r *http.Request) {
	a, err := s.session(r)
	if err != nil {
		reject(w, 401)
		return
	}
	if dh := s.cfg.DirectHost; dh != nil {
		harnesses, _ := json.Marshal(dh.Harnesses)
		if len(dh.Harnesses) == 0 {
			harnesses = json.RawMessage("[]")
		}
		jsonResponse(w, []Host{{
			ID:        dh.HostID,
			Name:      dh.Name,
			Online:    true,
			Version:   core.Version,
			Harnesses: harnesses,
			LastSeen:  now(),
		}})
		return
	}
	hosts, err := s.store.hosts(a.User.ID, "")
	if err != nil {
		reject(w, 500)
		return
	}
	s.mu.Lock()
	for i, h := range hosts {
		hosts[i].Online = s.online[h.ID] != nil
	}
	s.mu.Unlock()
	jsonResponse(w, hosts)
}

func (s *Server) hostAuth(r *http.Request) (Host, error) {
	var h Host
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return h, errDenied
	}
	if strings.HasPrefix(secret, "dxgs_") {
		h.Shared = true
		err := s.store.db.QueryRow(`SELECT id,name FROM gateway_shared_hosts WHERE secret_hash=? AND revoked_at IS NULL`, hash(secret)).Scan(&h.ID, &h.Name)
		return h, err
	}
	if !strings.HasPrefix(secret, "dxgh_") {
		return h, errDenied
	}
	err := s.store.db.QueryRow(`SELECT h.id,h.user_id,h.name FROM gateway_hosts h JOIN gateway_users u ON h.user_id=u.id
 WHERE h.secret_hash=? AND h.revoked_at IS NULL AND u.status='active'`, hash(secret)).Scan(&h.ID, &h.UserID, &h.Name)
	return h, err
}

func (s *Server) hostCheck(w http.ResponseWriter, r *http.Request) {
	if s.cfg.DirectHost != nil {
		reject(w, 404)
		return
	}
	if !s.limit.allow("host-check:"+s.ip(r), 120) {
		reject(w, 429)
		return
	}
	if _, err := s.hostAuth(r); err != nil {
		reject(w, 401)
		return
	}
	jsonResponse(w, map[string]any{"status": "ok", "version": core.Version, "auth_required": true, "gateway": true, "hmac_auth": false, "peer_hub": false, "isolated_hosts": true})
}
