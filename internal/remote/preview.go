package remote

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	previewCookie    = "_dxh_pv"
	previewAuthPath  = "/_dxh_preview_auth"
	previewIdleTTL   = 2 * time.Hour
	previewTicketTTL = 60 * time.Second
	previewAuthLimit = 64
	maxHostPreviews  = 16
)

type previewManager struct {
	ctx         context.Context
	mu          sync.Mutex
	broadcastMu sync.Mutex
	wg          sync.WaitGroup

	entries     map[string]*hostPreview
	closed      bool
	domain      string
	relayBase   *url.URL
	relayCtx    context.Context
	relayCancel context.CancelFunc
	relayQueue  *boundedQueue
	bridgeSem   chan struct{}
}

type hostPreview struct {
	view           PreviewView // guarded by previewManager.mu
	directPort     int
	local          bool
	ctx            context.Context
	cancel         context.CancelFunc
	bridgeListener *previewListener
	bridgeServer   *http.Server
	directListener net.Listener
	directServer   *http.Server
	transport      *http.Transport
	proxy          *httputil.ReverseProxy
	lastActive     atomic.Int64

	authMu   sync.Mutex
	tickets  map[string]time.Time
	sessions map[string]time.Time
}

type previewDirect struct {
	listenIP, publicHost string
	cert                 *atomic.Pointer[tls.Certificate]
}

func newPreviewManager(ctx context.Context) *previewManager {
	return &previewManager{
		ctx:       ctx,
		entries:   make(map[string]*hostPreview),
		bridgeSem: make(chan struct{}, 64),
	}
}

func (a *Agent) previewDirectAddress() previewDirect {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.activeCert != nil {
		return previewDirect{a.directListenIP, a.directPublicHost, a.activeCert}
	}
	return previewDirect{listenIP: a.localListenIP, publicHost: a.localPublicHost}
}

func (a *Agent) previewExcludedPorts() map[int]bool {
	a.mu.RLock()
	exclude := map[int]bool{a.directPort: true, a.localPort: true}
	a.mu.RUnlock()
	m := a.previews
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.entries {
		exclude[p.directPort] = true
	}
	return exclude
}

func (a *Agent) activePreviews() []PreviewView {
	_, previews := a.previews.state()
	return previews
}

func (m *previewManager) state() (string, []PreviewView) {
	out := make([]PreviewView, 0)
	if m == nil {
		return "", out
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.entries {
		out = append(out, p.snapshot())
	}
	slices.SortFunc(out, func(a, b PreviewView) int { return a.Port - b.Port })
	return m.domain, out
}

func (p *hostPreview) snapshot() PreviewView {
	v := p.view
	v.LastActiveAt = time.Unix(0, p.lastActive.Load())
	v.ExpiresAt = v.LastActiveAt.Add(previewIdleTTL)
	switch {
	case v.RelayURL != "":
		v.Transport = "relay"
	case p.local:
		v.Transport = "local"
	case v.DirectURL != "":
		v.Transport = "direct"
	}
	return v
}

func (p *hostPreview) touch() {
	now := time.Now().UnixNano()
	for last := p.lastActive.Load(); last < now; last = p.lastActive.Load() {
		if p.lastActive.CompareAndSwap(last, now) {
			return
		}
	}
}

func (p *hostPreview) idle(now time.Time) bool {
	return now.Sub(time.Unix(0, p.lastActive.Load())) >= previewIdleTTL
}

func (m *previewManager) setRelay(ctx context.Context, cancel context.CancelFunc, q *boundedQueue, rawDomain, baseURL string) bool {
	domain, _ := ValidatePreviewDomain(rawDomain, baseURL)
	base, _ := url.Parse(relayHTTPBase(baseURL))
	if base == nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") {
		domain = ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	changed := m.domain != domain || m.relayCtx != ctx
	if !changed {
		return false
	}
	m.domain, m.relayBase, m.relayCtx, m.relayCancel, m.relayQueue = domain, base, ctx, cancel, q
	for _, p := range m.entries {
		m.registerLocked(p)
	}
	return changed
}

func (m *previewManager) clearRelay(ctx context.Context) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.relayCtx != ctx {
		return false
	}
	changed := m.domain != ""
	m.domain, m.relayBase, m.relayCtx, m.relayCancel, m.relayQueue = "", nil, nil, nil, nil
	for _, p := range m.entries {
		p.view.RelayURL = ""
		p.closeBridge()
	}
	return changed
}

func (m *previewManager) registerLocked(p *hostPreview) {
	p.view.RelayURL = ""
	if m.domain == "" || m.relayCtx.Err() != nil {
		return
	}
	if p.bridgeServer == nil {
		p.bridgeListener = &previewListener{ctx: p.ctx, conns: make(chan net.Conn), closed: make(chan struct{})}
		p.bridgeServer = p.newServer(true)
		m.serve(p.bridgeServer, p.bridgeListener)
	}
	if !m.relayQueue.PushJSON(HostEnvelope{Type: "preview_register", PreviewID: p.view.ID}, "") {
		m.relayCancel() // Reconnect and re-register when the control queue is usable.
		return
	}
	host := p.view.ID + "." + m.domain
	if port := m.relayBase.Port(); port != "" &&
		!(port == "443" && m.relayBase.Scheme == "https" || port == "80" && m.relayBase.Scheme == "http") {
		host = net.JoinHostPort(host, port)
	}
	p.view.RelayURL = m.relayBase.Scheme + "://" + host
}

func (m *previewManager) findLocked(id string, port int) *hostPreview {
	if id != "" {
		return m.entries[id]
	}
	for _, p := range m.entries {
		if p.view.Port == port {
			return p
		}
	}
	return nil
}

func (a *Agent) openPreview(clientID string, port int, path, label string) (PreviewView, error) {
	if port < 1 || port > 65535 {
		return PreviewView{}, errors.New("Preview port must be between 1 and 65535")
	}
	if a.previewExcludedPorts()[port] {
		return PreviewView{}, errors.New("Cannot preview a DXH listener port")
	}
	probe, err := dialPreviewLoopback(a.ctx, port)
	if err != nil {
		return PreviewView{}, fmt.Errorf("Nothing is listening on localhost:%d", port)
	}
	_ = probe.Close()

	m := a.previews
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.ctx.Err() != nil {
		return PreviewView{}, net.ErrClosed
	}
	a.mu.RLock()
	controlPort := port == a.directPort || port == a.localPort
	a.mu.RUnlock()
	if controlPort {
		return PreviewView{}, errors.New("Cannot preview a DXH listener port")
	}
	// A concurrent open may have created a listener while the probe was running.
	for _, p := range m.entries {
		if p.directPort == port {
			return PreviewView{}, errors.New("Cannot preview a DXH listener port")
		}
		if p.idle(time.Now()) {
			m.removeLocked(p)
		}
	}
	p := m.findLocked("", port)
	if p == nil {
		if len(m.entries) >= maxHostPreviews {
			return PreviewView{}, errors.New("At most 16 localhost previews can be open at once")
		}
		p = newHostPreview(m.ctx, port)
		m.entries[p.view.ID] = p
	}
	m.startDirectLocked(p, a.previewDirectAddress())
	if p.view.RelayURL == "" {
		m.registerLocked(p)
	}
	if p.view.DirectURL == "" && p.view.RelayURL == "" {
		m.removeLocked(p)
		return PreviewView{}, errors.New("Preview requires Tailscale direct TLS on this computer or --preview-domain on your relay/gateway.")
	}
	p.view.Path = sanitizePreviewPath(path)
	p.view.Label = truncateRunesSingleLine(label, 120)
	p.touch()
	ticket := p.newTicket()
	v := p.snapshot()
	v.DirectAuthURL = previewAuthURL(v.DirectURL, ticket, v.Path)
	v.RelayAuthURL = previewAuthURL(v.RelayURL, ticket, v.Path)
	switch {
	case strings.HasPrefix(clientID, "ts:") && v.DirectAuthURL != "":
		v.AuthURL, v.Transport = v.DirectAuthURL, "direct"
	case v.RelayAuthURL != "":
		v.AuthURL, v.Transport = v.RelayAuthURL, "relay"
	default:
		v.AuthURL = v.DirectAuthURL
	}
	return v, nil
}

func (m *previewManager) startDirectLocked(p *hostPreview, direct previewDirect) {
	if direct.publicHost == "" || p.directServer != nil {
		return
	}
	var ln net.Listener
	for range 4 {
		tcp, err := net.Listen("tcp", net.JoinHostPort(direct.listenIP, "0"))
		if err != nil {
			return
		}
		port := tcp.Addr().(*net.TCPAddr).Port
		if m.findLocked("", port) == nil {
			ln, p.directPort = tcp, port
			break
		}
		_ = tcp.Close()
	}
	if ln == nil {
		return
	}
	scheme := "http"
	p.local = direct.cert == nil
	if !p.local {
		scheme = "https"
		ln = tls.NewListener(ln, &tls.Config{
			MinVersion: tls.VersionTLS12,
			GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
				return direct.cert.Load(), nil
			},
		})
	}
	p.view.DirectURL = scheme + "://" + net.JoinHostPort(direct.publicHost, strconv.Itoa(p.directPort))
	p.directListener = ln
	p.directServer = p.newServer(false)
	m.serve(p.directServer, ln)
}

func (a *Agent) refreshDirectPreviews() {
	direct := a.previewDirectAddress()
	m := a.previews
	m.mu.Lock()
	changed := false
	for _, p := range m.entries {
		if p.view.DirectURL == "" {
			m.startDirectLocked(p, direct)
			changed = changed || p.view.DirectURL != ""
		}
	}
	m.mu.Unlock()
	if changed {
		a.broadcastPreviews()
	}
}

func (m *previewManager) serve(s *http.Server, ln net.Listener) {
	m.wg.Go(func() { _ = s.Serve(ln) })
}

func (m *previewManager) removeLocked(p *hostPreview) {
	delete(m.entries, p.view.ID)
	if p.view.RelayURL != "" && !m.relayQueue.PushJSON(HostEnvelope{Type: "preview_unregister", PreviewID: p.view.ID}, "") {
		m.relayCancel()
	}
	p.cancel()
	p.transport.CloseIdleConnections()
	if p.directServer != nil {
		_ = p.directListener.Close()
		_ = p.directServer.Close()
	}
	p.closeBridge()
}

func (p *hostPreview) closeBridge() {
	if p.bridgeServer == nil {
		return
	}
	_ = p.bridgeListener.Close()
	_ = p.bridgeServer.Close()
	p.bridgeListener, p.bridgeServer = nil, nil
}

func (m *previewManager) closePreview(id string, port int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.findLocked(id, port); p != nil {
		m.removeLocked(p)
	}
}

func (m *previewManager) close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	for _, p := range m.entries {
		m.removeLocked(p)
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func (a *Agent) reapPreviews() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case now := <-ticker.C:
			m := a.previews
			m.mu.Lock()
			count := len(m.entries)
			for _, p := range m.entries {
				if p.idle(now) {
					m.removeLocked(p)
				}
			}
			changed := count != len(m.entries)
			m.mu.Unlock()
			if changed {
				a.broadcastPreviews()
			}
		}
	}
}

func (a *Agent) broadcastPreviews() {
	a.previews.broadcastMu.Lock()
	defer a.previews.broadcastMu.Unlock()
	a.connMu.Lock()
	ids := slices.Collect(maps.Keys(a.clientTasks))
	a.connMu.Unlock()
	domain, previews := a.previews.state()
	update := ClientEnvelope{Type: "preview_update", PreviewDomain: domain, Previews: previews}
	for _, id := range ids {
		a.sendToClient(id, update)
	}
}

func (a *Agent) previewAction(clientID string, msg ClientEnvelope) {
	reply := ClientEnvelope{Type: "action_result", ReqID: msg.ReqID, Action: msg.Type, OK: true}
	switch msg.Type {
	case "preview_ports":
		reply.PreviewPorts = DiscoverListeningPorts(a.ctx, a.previewExcludedPorts())
	case "preview_open":
		p, err := a.openPreview(clientID, msg.Port, msg.PreviewPath, msg.Text)
		if err != nil {
			reply.OK, reply.Error = false, err.Error()
		} else {
			reply.Preview = &p
		}
	case "preview_close":
		a.previews.closePreview(msg.PreviewID, msg.Port)
	}
	reply.Previews = a.activePreviews()
	for i := range reply.PreviewPorts {
		for _, p := range reply.Previews {
			if reply.PreviewPorts[i].Port == p.Port {
				reply.PreviewPorts[i].Active, reply.PreviewPorts[i].PreviewID = true, p.ID
				break
			}
		}
	}
	a.sendToClient(clientID, reply)
	if reply.OK && (msg.Type == "preview_open" || msg.Type == "preview_close") {
		a.broadcastPreviews()
	}
}

func sanitizePreviewPath(path string) string {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, "\\") {
		return "/"
	}
	if _, err := url.Parse(path); err != nil {
		return "/"
	}
	return path
}

func previewAuthURL(origin, ticket, path string) string {
	if origin == "" {
		return ""
	}
	q := url.Values{"ticket": {ticket}, "next": {path}}
	return origin + previewAuthPath + "?" + q.Encode()
}

func dialPreviewLoopback(ctx context.Context, port int) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 800 * time.Millisecond}
	targetPort := strconv.Itoa(port)
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", targetPort))
	if err == nil {
		return conn, nil
	}
	return dialer.DialContext(ctx, "tcp", net.JoinHostPort("::1", targetPort))
}

type previewActivityConn struct {
	net.Conn
	preview *hostPreview
}

func (c previewActivityConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.preview.touch()
	}
	return n, err
}

func (c previewActivityConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if n > 0 {
		c.preview.touch()
	}
	return n, err
}

type previewOriginKey struct{}

func newHostPreview(parent context.Context, port int) *hostPreview {
	ctx, cancel := context.WithCancel(parent)
	p := &hostPreview{
		view:     PreviewView{ID: "pv-" + previewRandomHex(12), Port: port},
		ctx:      ctx,
		cancel:   cancel,
		tickets:  make(map[string]time.Time),
		sessions: make(map[string]time.Time),
	}
	p.touch()
	authority := net.JoinHostPort("localhost", strconv.Itoa(port))
	p.transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := dialPreviewLoopback(ctx, port)
			if err != nil {
				return nil, err
			}
			return previewActivityConn{Conn: conn, preview: p}, nil
		},
		MaxIdleConnsPerHost: 6,
		IdleConnTimeout:     45 * time.Second,
	}
	p.proxy = &httputil.ReverseProxy{
		Transport:     p.transport,
		FlushInterval: -1,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme = "http"
			r.Out.URL.Host = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
			r.Out.Host = authority
			r.Out.Header.Del(previewOriginHeader)
			origin, _ := r.In.Context().Value(previewOriginKey{}).(url.URL)
			for _, name := range []string{"Origin", "Referer"} {
				raw := r.Out.Header.Get(name)
				u, err := url.Parse(raw)
				if err == nil && u.User == nil && samePreviewOrigin(u, &origin) {
					u.Scheme, u.Host = "http", authority
					r.Out.Header.Set(name, u.String())
				}
			}
			stripPreviewCookie(r.Out.Header)
		},
		ModifyResponse: func(r *http.Response) error {
			location, err := url.Parse(r.Header.Get("Location"))
			if err != nil || location.Scheme != "http" || location.User != nil || location.Port() != strconv.Itoa(port) {
				return nil
			}
			switch strings.ToLower(location.Hostname()) {
			case "localhost", "127.0.0.1", "::1":
				origin, _ := r.Request.Context().Value(previewOriginKey{}).(url.URL)
				location.Scheme, location.Host = origin.Scheme, origin.Host
				r.Header.Set("Location", location.String())
			}
			return nil
		},
	}
	return p
}

func samePreviewOrigin(a, b *url.URL) bool {
	if a.Scheme != b.Scheme || !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return port(a) == port(b)
}

func (p *hostPreview) cookieName() string {
	return previewCookie + "_" + strings.TrimPrefix(p.view.ID, "pv-")
}

func isPreviewCookieName(name string) bool {
	return name == previewCookie || strings.HasPrefix(name, previewCookie+"_")
}

func stripPreviewCookie(h http.Header) {
	values := slices.Clone(h.Values("Cookie"))
	h.Del("Cookie")
	for _, value := range values {
		var kept []string
		for part := range strings.SplitSeq(value, ";") {
			name, _, _ := strings.Cut(strings.TrimSpace(part), "=")
			if !isPreviewCookieName(strings.TrimSpace(name)) {
				kept = append(kept, part)
			}
		}
		if len(kept) != 0 {
			h.Add("Cookie", strings.TrimSpace(strings.Join(kept, ";")))
		}
	}
}

func (p *hostPreview) newServer(bridged bool) *http.Server {
	return &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p.serveHTTP(w, r, bridged)
		}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       50 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return p.ctx },
	}
}

func (p *hostPreview) serveHTTP(w http.ResponseWriter, r *http.Request, bridged bool) {
	origin := url.URL{Scheme: "http", Host: r.Host}
	if r.TLS != nil || r.URL.Scheme == "https" {
		origin.Scheme = "https"
	}
	if bridged {
		if r.Header.Get(previewOriginHeader) == "https://"+r.Host {
			origin.Scheme = "https"
		}
	}
	if r.URL.Path == previewAuthPath {
		p.authenticate(w, r, origin.Scheme == "https")
		return
	}
	cookie, err := r.Cookie(p.cookieName())
	if err != nil || !p.hasSession(cookie.Value) {
		previewHTML(w, http.StatusUnauthorized, "DXH preview session expired — reopen from DXH")
		return
	}
	p.touch()
	ctx := context.WithValue(r.Context(), previewOriginKey{}, origin)
	servePreviewProxy(w, r.WithContext(ctx), p.proxy)
}

type previewResponseWriter struct {
	http.ResponseWriter
	ctx  context.Context
	stop func() bool
}

func (w *previewResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *previewResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.stop = context.AfterFunc(w.ctx, func() { _ = conn.Close() })
	}
	return conn, rw, err
}

func servePreviewProxy(w http.ResponseWriter, r *http.Request, proxy *httputil.ReverseProxy) {
	writer := &previewResponseWriter{ResponseWriter: w, ctx: r.Context()}
	defer func() {
		if writer.stop != nil {
			writer.stop()
		}
	}()
	proxy.ServeHTTP(writer, r)
}

func (p *hostPreview) hasSession(token string) bool {
	p.authMu.Lock()
	defer p.authMu.Unlock()
	now := time.Now()
	return p.ctx.Err() == nil && !p.idle(now) && now.Before(p.sessions[token])
}

func putPreviewCredential(tokens map[string]time.Time, token string, now time.Time, ttl time.Duration) {
	var oldest string
	for key, expires := range tokens {
		if !now.Before(expires) {
			delete(tokens, key)
		} else if oldest == "" || expires.Before(tokens[oldest]) {
			oldest = key
		}
	}
	if len(tokens) >= previewAuthLimit {
		delete(tokens, oldest)
	}
	tokens[token] = now.Add(ttl)
}

func (p *hostPreview) newTicket() string {
	p.authMu.Lock()
	defer p.authMu.Unlock()
	ticket := "dpt_" + previewRandomHex(32)
	putPreviewCredential(p.tickets, ticket, time.Now(), previewTicketTTL)
	return ticket
}

func (p *hostPreview) redeemTicket(ticket string) string {
	p.authMu.Lock()
	defer p.authMu.Unlock()
	now := time.Now()
	if p.ctx.Err() != nil || p.idle(now) || !now.Before(p.tickets[ticket]) {
		return ""
	}
	delete(p.tickets, ticket)
	session := previewRandomHex(32)
	putPreviewCredential(p.sessions, session, now, previewIdleTTL)
	return session
}

func previewPrivateHeaders(h http.Header) {
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

func previewHTML(w http.ResponseWriter, status int, message string) {
	previewPrivateHeaders(w.Header())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="color-scheme" content="dark"><title>DXH preview</title><p>%s</p>`, message)
}

func (p *hostPreview) authenticate(w http.ResponseWriter, r *http.Request, secure bool) {
	previewPrivateHeaders(w.Header())
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Preview authentication requires GET", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	session := p.redeemTicket(q.Get("ticket"))
	if session == "" {
		previewHTML(w, http.StatusUnauthorized, "DXH preview session expired — reopen from DXH")
		return
	}
	p.touch()
	http.SetCookie(w, &http.Cookie{
		Name: p.cookieName(), Value: session, Path: "/", HttpOnly: true, Secure: secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(previewIdleTTL / time.Second),
	})
	http.Redirect(w, r, sanitizePreviewPath(q.Get("next")), http.StatusFound)
}

type previewListener struct {
	ctx    context.Context
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *previewListener) Accept() (net.Conn, error) {
	select {
	case <-l.ctx.Done():
		return nil, net.ErrClosed
	case <-l.closed:
		return nil, net.ErrClosed
	case conn := <-l.conns:
		return conn, nil
	}
}

func (l *previewListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *previewListener) Addr() net.Addr { return &net.TCPAddr{} }

func (a *Agent) startPreviewBridge(connCtx context.Context, env HostEnvelope) {
	if env.StreamID == "" || len(env.StreamSecret) != 64 {
		return
	}
	m := a.previews
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.entries[env.PreviewID]
	if p == nil || p.bridgeListener == nil || connCtx != m.relayCtx || m.domain == "" {
		return
	}
	release, ok := acquirePending(m.bridgeSem)
	if !ok {
		return
	}
	ln := p.bridgeListener
	m.wg.Go(func() {
		defer release()
		a.connectPreviewBridge(connCtx, p, ln, env)
	})
}

func (a *Agent) connectPreviewBridge(connCtx context.Context, p *hostPreview, ln *previewListener, env HostEnvelope) {
	base, err := buildHostWSURL(a.cfg.ServerURL)
	if err != nil {
		return
	}
	u, err := url.Parse(base)
	if err != nil {
		return
	}
	u.Path = strings.TrimSuffix(u.Path, "/ws/host") + previewBridgePath
	u.RawQuery = url.Values{"stream": {env.StreamID}}.Encode()
	ctx, cancel := context.WithCancel(connCtx)
	defer cancel()
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()

	dialCtx, stopDial := context.WithTimeout(ctx, previewDialTimeout)
	ws, _, err := websocket.Dial(dialCtx, u.String(), &websocket.DialOptions{
		HTTPClient: &http.Client{CheckRedirect: noGatewayRedirect},
		HTTPHeader: http.Header{"Authorization": {"Bearer " + env.StreamSecret}},
	})
	stopDial()
	if err != nil {
		return
	}
	conn := newPreviewBridgeConn(ctx, ws)
	defer conn.Close()
	// net/http uses temporary read deadlines to interrupt its background reader.
	// A deadline on websocket.NetConn would close the entire bridge permanently.
	httpSide, wsSide := net.Pipe()
	defer httpSide.Close()
	defer wsSide.Close()
	select {
	case <-ctx.Done():
		return
	case <-ln.closed:
		return
	case ln.conns <- httpSide:
	}
	var copies sync.WaitGroup
	done := make(chan struct{}, 2)
	copies.Go(func() {
		_, _ = io.Copy(wsSide, conn)
		done <- struct{}{}
	})
	copies.Go(func() {
		_, _ = io.Copy(conn, wsSide)
		done <- struct{}{}
	})
	select {
	case <-ctx.Done():
	case <-done:
	}
	_ = wsSide.Close()
	_ = conn.Close()
	copies.Wait()
}
