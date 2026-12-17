package peer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/store"
)

// RelayURLScheme identifies a peer reachable through an authenticated dxh relay server
// using an on-demand WSS rendezvous bridge (dxh-relay://<target-tunnel-id>).
const RelayURLScheme = "dxh-relay"

var relayTargetIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{6,64}$`)

// FormatRelayPeerURL builds a canonical relay peer URL for targetTunnelID.
func FormatRelayPeerURL(targetTunnelID string) string {
	return RelayURLScheme + "://" + strings.TrimSpace(targetTunnelID)
}

// IsRelayPeerURL reports whether raw uses the dxh-relay:// scheme.
func IsRelayPeerURL(raw string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), RelayURLScheme+"://")
}

// ParseRelayTargetID extracts and validates the target tunnel ID from a dxh-relay://<id> URL.
func ParseRelayTargetID(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if !IsRelayPeerURL(raw) {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, RelayURLScheme) {
		return "", false
	}
	if u.Port() != "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return "", false
	}
	id := strings.TrimSpace(u.Host)
	if !relayTargetIDPattern.MatchString(id) {
		return "", false
	}
	return id, true
}

// RelayDialFunc opens a raw bidirectional connection to targetTunnelID via the active relay server.
type RelayDialFunc func(ctx context.Context, targetTunnelID string) (net.Conn, error)

var (
	relayDialerMu sync.RWMutex
	relayDialerFn RelayDialFunc
)

// SetRelayDialer registers the process-wide dialer used by peer.Client when talking to dxh-relay:// peers.
// Pass nil to clear when disconnecting from a relay.
func SetRelayDialer(fn RelayDialFunc) {
	relayDialerMu.Lock()
	relayDialerFn = fn
	relayDialerMu.Unlock()
}

func getRelayDialer() RelayDialFunc {
	relayDialerMu.RLock()
	fn := relayDialerFn
	relayDialerMu.RUnlock()
	return fn
}

type relayPeerInfo struct {
	ID   string
	Name string
}

type relayPeerCtxKey struct{}

func relayPeerFromContext(ctx context.Context) (relayPeerInfo, bool) {
	rp, ok := ctx.Value(relayPeerCtxKey{}).(relayPeerInfo)
	return rp, ok
}

// NewRelayServer creates an in-process peer Server that does not bind any TCP port and serves
// peer requests delivered over authenticated relay connections via ServeRelayConn.
func NewRelayServer(cfg ServerConfig) (*Server, error) {
	return newServer(cfg)
}

// ServeRelayConn serves a single HTTP/1.1 or WebSocket peer connection arriving over an
// authenticated relay bridge. It blocks until the connection closes or ctx is cancelled.
func (s *Server) ServeRelayConn(ctx context.Context, conn net.Conn, fromPeerID, fromPeerName string) {
	if s == nil || conn == nil {
		return
	}
	s.mu.Lock()
	stopped := s.stopped
	s.mu.Unlock()
	if stopped {
		_ = conn.Close()
		return
	}

	if ctx == nil {
		ctx = context.Background()
	}
	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()

	// Bridge through net.Pipe so http.Server.Hijack()'s SetReadDeadline(past) only aborts
	// net/http's background reader instead of cancelling websocket.NetConn's lifetime context.
	srvConn, pumpConn := net.Pipe()
	go func() {
		defer pumpConn.Close()
		defer conn.Close()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			buf := make([]byte, 32*1024)
			_, _ = io.CopyBuffer(pumpConn, conn, buf)
			_ = pumpConn.Close()
		}()
		go func() {
			defer wg.Done()
			buf := make([]byte, 32*1024)
			_, _ = io.CopyBuffer(conn, pumpConn, buf)
			_ = conn.Close()
		}()
		wg.Wait()
	}()

	ln := newSingleConnListener(connCtx, srvConn)
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    32 << 10,
		BaseContext: func(net.Listener) context.Context {
			return context.WithValue(connCtx, relayPeerCtxKey{}, relayPeerInfo{
				ID:   strings.TrimSpace(fromPeerID),
				Name: strings.TrimSpace(fromPeerName),
			})
		},
	}
	// Single-use bridge: close conn right after writing an HTTP response (WebSocket upgrades hijack before this).
	srv.SetKeepAlivesEnabled(false)

	done := make(chan struct{})
	go func() {
		select {
		case <-connCtx.Done():
			_ = srv.Close()
			_ = ln.Close()
		case <-done:
		}
	}()

	_ = srv.Serve(ln)
	close(done)
	_ = ln.Close()
}

func (s *Server) resolveRelayPeerRecord(rp relayPeerInfo) store.PeerRecord {
	name := SanitizePeerName(rp.Name)
	id := strings.TrimSpace(rp.ID)
	if id == "" {
		id = "relay:" + name
	}
	rec := store.PeerRecord{
		ID:   id,
		Name: name,
	}
	// Honor any local max_permission ceiling configured for a peer of the same name.
	if s.store != nil {
		if existing, err := s.store.GetPeerByName(name); err == nil && existing != nil && existing.MaxPermission != "" {
			rec.MaxPermission = existing.MaxPermission
		}
	}
	return rec
}

// notifyCloseConn wraps a net.Conn and closes doneCh the first time Close is called.
type notifyCloseConn struct {
	net.Conn
	doneCh chan struct{}
	once   sync.Once
}

func (c *notifyCloseConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { close(c.doneCh) })
	return err
}

// singleConnListener hands one net.Conn to http.Server.Serve and then waits until that
// connection closes (or ctx cancels) before returning net.ErrClosed, so Serve blocks for
// the full lifetime of the bridged connection.
type singleConnListener struct {
	ctx      context.Context
	conn     *notifyCloseConn
	accepted bool
	closed   chan struct{}
	mu       sync.Mutex
	once     sync.Once
}

func newSingleConnListener(ctx context.Context, conn net.Conn) *singleConnListener {
	return &singleConnListener{
		ctx:    ctx,
		conn:   &notifyCloseConn{Conn: conn, doneCh: make(chan struct{})},
		closed: make(chan struct{}),
	}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if !l.accepted {
		l.accepted = true
		c := l.conn
		l.mu.Unlock()
		return c, nil
	}
	l.mu.Unlock()

	select {
	case <-l.conn.doneCh:
	case <-l.closed:
	case <-l.ctx.Done():
	}
	return nil, net.ErrClosed
}

func (l *singleConnListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *singleConnListener) Addr() net.Addr {
	if l.conn != nil && l.conn.LocalAddr() != nil {
		return l.conn.LocalAddr()
	}
	return relayAddr("dxh-relay")
}

type relayAddr string

func (a relayAddr) Network() string { return RelayURLScheme }
func (a relayAddr) String() string  { return string(a) }

func rejectPeerRedirect(*http.Request, []*http.Request) error {
	return errors.New("redirects are not allowed on authenticated peer requests")
}

func (c *Client) effectiveRelayDialer() RelayDialFunc {
	if c != nil && c.relayDialer != nil {
		return c.relayDialer
	}
	return getRelayDialer()
}

func (c *Client) prepareRequest(p store.PeerRecord, pathAndQuery string) (reqURL string, hc *http.Client, cleanup func(), err error) {
	base, err := ValidatePeerURL(p.URL)
	if err != nil {
		return "", nil, nil, err
	}
	if targetID, ok := ParseRelayTargetID(base); ok {
		dialer := c.effectiveRelayDialer()
		if dialer == nil {
			return "", nil, nil, fmt.Errorf("relay peer %q unavailable — connect to your remote server first", p.Name)
		}
		tr := &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer(ctx, targetID)
			},
		}
		timeout := 2 * time.Minute
		if c != nil && c.http != nil && c.http.Timeout > 0 {
			timeout = c.http.Timeout
		}
		hc = &http.Client{
			Transport:     tr,
			Timeout:       timeout,
			CheckRedirect: rejectPeerRedirect,
		}
		return "http://relay.peer" + pathAndQuery, hc, tr.CloseIdleConnections, nil
	}
	return base + pathAndQuery, c.http, func() {}, nil
}
