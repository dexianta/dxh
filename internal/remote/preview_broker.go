package remote

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	previewOriginHeader = "X-DXH-Preview-Origin"
	previewBridgePath   = "/ws/preview-bridge"
	previewBridgeLimit  = 4 << 20
	previewDialTimeout  = 10 * time.Second
)

var (
	previewIDPattern       = regexp.MustCompile(`^pv-[a-f0-9]{16,32}$`)
	previewDNSLabelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

func previewRandomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b) // crypto/rand.Read always fills b or terminates the process.
	return hex.EncodeToString(b)
}

// ValidatePreviewDomain normalizes the suffix used for preview origins and
// checks that its wildcard cannot include the public control origin.
func ValidatePreviewDomain(raw, publicURL string) (string, error) {
	domain := strings.TrimSpace(raw)
	if domain == "" {
		return "", nil
	}
	domain = strings.TrimSuffix(strings.ToLower(domain), ".")
	public, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil {
		return "", fmt.Errorf("invalid public URL for preview domain: %w", err)
	}
	publicHost := strings.TrimSuffix(strings.ToLower(public.Hostname()), ".")
	local := publicHost == "localhost" || publicHost == "127.0.0.1"
	if len(domain) > 225 || net.ParseIP(domain) != nil || (!strings.Contains(domain, ".") && !(local && domain == "localhost")) {
		return "", fmt.Errorf("invalid preview domain %q", raw)
	}
	for label := range strings.SplitSeq(domain, ".") {
		if !previewDNSLabelPattern.MatchString(label) {
			return "", fmt.Errorf("invalid preview domain %q", raw)
		}
	}
	if strings.HasSuffix(domain, ".localhost") && !local {
		return "", errors.New("a .localhost preview domain requires a localhost or 127.0.0.1 public URL")
	}
	if publicHost == domain || strings.HasSuffix(publicHost, "."+domain) {
		return "", errors.New("preview domain must be separate from the public URL host")
	}
	return domain, nil
}

// PreviewBroker routes wildcard origins to authenticated host bridge streams.
type PreviewBroker struct {
	domain      string
	https       bool
	publicBase  func(*http.Request) string
	clientIP    func(*http.Request) string
	rate        *ipRateLimiter
	pendingSem  chan struct{}
	mu          sync.Mutex
	entries     map[string]*brokerPreview
	ownerCounts map[string]int
	pending     map[string]*pendingPreviewStream
	closed      bool
}

type brokerPreview struct {
	ownerID   string
	ctx       context.Context
	cancel    context.CancelFunc
	dial      func(streamID, streamSecret string) error
	proxy     *httputil.ReverseProxy
	transport *http.Transport
}

type pendingPreviewStream struct {
	ctx     context.Context
	preview *brokerPreview
	secret  string
	conn    chan net.Conn
}

func NewPreviewBroker(domain, publicURL string, clientIP func(*http.Request) string) *PreviewBroker {
	if domain == "" {
		return nil
	}
	return &PreviewBroker{
		domain:      domain,
		https:       strings.HasPrefix(strings.ToLower(publicURL), "https://"),
		clientIP:    clientIP,
		rate:        newIPRateLimiter(60, 180),
		pendingSem:  make(chan struct{}, 128),
		entries:     make(map[string]*brokerPreview),
		ownerCounts: make(map[string]int),
		pending:     make(map[string]*pendingPreviewStream),
	}
}

func (b *PreviewBroker) MatchHost(hostHeader string) (string, bool) {
	if b == nil {
		return "", false
	}
	host, port, err := net.SplitHostPort(hostHeader)
	if err != nil {
		host = hostHeader
	} else if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return "", false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	id, found := strings.CutSuffix(host, "."+b.domain)
	return id, found && previewIDPattern.MatchString(id)
}

func (b *PreviewBroker) Register(ownerID, previewID string, dial func(streamID, streamSecret string) error) error {
	if b == nil || !previewIDPattern.MatchString(previewID) || ownerID == "" || dial == nil {
		return errors.New("invalid preview registration")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return net.ErrClosed
	}
	if p := b.entries[previewID]; p != nil {
		if p.ownerID != ownerID {
			return errors.New("preview ID already registered")
		}
		return nil
	}
	if b.ownerCounts[ownerID] >= 32 {
		return errors.New("preview registration limit reached")
	}

	ctx, cancel := context.WithCancel(context.Background())
	p := &brokerPreview{ownerID: ownerID, ctx: ctx, cancel: cancel, dial: dial}
	p.transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return b.dialStream(ctx, p)
		},
		MaxIdleConnsPerHost:   6,
		MaxConnsPerHost:       16,
		IdleConnTimeout:       45 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	p.proxy = &httputil.ReverseProxy{
		Transport:     p.transport,
		FlushInterval: -1,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme = "http"
			r.Out.URL.Host = "preview.invalid"
			scheme := "http"
			if b.https || r.In.TLS != nil || b.publicBase != nil && strings.HasPrefix(b.publicBase(r.In), "https://") {
				scheme = "https"
			}
			r.Out.Header.Set(previewOriginHeader, scheme+"://"+r.In.Host)
		},
	}
	b.entries[previewID] = p
	b.ownerCounts[ownerID]++
	return nil
}

func (s *Server) previewDomain(publicURL string) string {
	domain, _ := ValidatePreviewDomain(s.cfg.PreviewDomain, publicURL)
	return domain
}

func (s *Server) handlePreviewRegistration(id string, queue *boundedQueue, env HostEnvelope) {
	if s.previews == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tunnels[id]
	if t == nil || t.hostSendQ != queue || !t.hostOnline || t.hostCtx.Err() != nil {
		return
	}
	if env.Type == "preview_unregister" {
		s.previews.Unregister(id, env.PreviewID)
		return
	}
	if s.previewDomain(t.shareBaseURL) == "" {
		return
	}
	_ = s.previews.Register(id, env.PreviewID, func(streamID, secret string) error {
		if !queue.PushJSON(HostEnvelope{Type: "preview_connect", PreviewID: env.PreviewID, StreamID: streamID, StreamSecret: secret}, "") {
			return errors.New("preview host is unavailable")
		}
		return nil
	})
}

func (b *PreviewBroker) unregisterLocked(id string, p *brokerPreview) {
	delete(b.entries, id)
	b.ownerCounts[p.ownerID]--
	if b.ownerCounts[p.ownerID] == 0 {
		delete(b.ownerCounts, p.ownerID)
	}
	p.cancel()
	p.transport.CloseIdleConnections()
}

func (b *PreviewBroker) Unregister(ownerID, previewID string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.entries[previewID]; p != nil && p.ownerID == ownerID {
		b.unregisterLocked(previewID, p)
	}
}

func (b *PreviewBroker) UnregisterOwner(ownerID string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ownerCounts[ownerID] == 0 {
		return
	}
	for id, p := range b.entries {
		if p.ownerID == ownerID {
			b.unregisterLocked(id, p)
		}
	}
}

func (b *PreviewBroker) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for id, p := range b.entries {
		b.unregisterLocked(id, p)
	}
}

func (b *PreviewBroker) ServePreview(w http.ResponseWriter, r *http.Request, previewID string) {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if b.clientIP != nil {
		ip = b.clientIP(r)
	}
	if !b.rate.allow(ip, time.Now()) {
		http.Error(w, "Too many preview requests", http.StatusTooManyRequests)
		return
	}
	b.mu.Lock()
	p := b.entries[previewID]
	b.mu.Unlock()
	if p == nil {
		previewHTML(w, http.StatusNotFound, "Preview not found or stopped")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	defer cancel()
	servePreviewProxy(w, r.WithContext(ctx), p.proxy)
}

func (b *PreviewBroker) dialStream(parent context.Context, p *brokerPreview) (net.Conn, error) {
	release, ok := acquirePending(b.pendingSem)
	if !ok {
		return nil, errors.New("too many pending preview streams")
	}
	defer release()
	ctx, cancel := context.WithTimeout(parent, previewDialTimeout)
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	defer cancel()
	if p.ctx.Err() != nil {
		return nil, net.ErrClosed
	}

	id := previewRandomHex(16)
	slot := &pendingPreviewStream{ctx: ctx, preview: p, secret: previewRandomHex(32), conn: make(chan net.Conn)}
	b.mu.Lock()
	b.pending[id] = slot
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
	}()

	if err := p.dial(id, slot.secret); err != nil {
		return nil, err
	}
	select {
	case conn := <-slot.conn:
		return conn, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *PreviewBroker) HandleBridgeWS(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("stream")
	secret, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	b.mu.Lock()
	slot := b.pending[id]
	if slot != nil && slot.ctx.Err() == nil && slot.preview.ctx.Err() == nil &&
		subtle.ConstantTimeCompare([]byte(secret), []byte(slot.secret)) == 1 {
		delete(b.pending, id)
	} else {
		slot = nil
	}
	b.mu.Unlock()
	if slot == nil {
		http.Error(w, "Invalid preview stream", http.StatusUnauthorized)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn := newPreviewBridgeConn(slot.preview.ctx, ws)
	defer conn.Close()
	select {
	case slot.conn <- conn:
	case <-slot.ctx.Done():
		return
	}
	// Keep the upgrade handler alive until the transport closes this connection.
	select {
	case <-conn.done:
	case <-slot.preview.ctx.Done():
	}
}

type notifyCloseConn struct {
	net.Conn
	ws   *websocket.Conn
	done chan struct{}
	once sync.Once
}

func newPreviewBridgeConn(ctx context.Context, ws *websocket.Conn) *notifyCloseConn {
	conn := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	ws.SetReadLimit(previewBridgeLimit) // NetConn resets the limit.
	return &notifyCloseConn{Conn: conn, ws: ws, done: make(chan struct{})}
}

func (c *notifyCloseConn) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n, err := c.Conn.Write(p[:min(len(p), 64<<10)])
		written += n
		if err != nil {
			return written, err
		}
		p = p[n:]
	}
	return written, nil
}

func (c *notifyCloseConn) Close() error {
	c.once.Do(func() {
		defer close(c.done)
		_ = c.ws.CloseNow()
		_ = c.Conn.Close()
	})
	return nil
}
