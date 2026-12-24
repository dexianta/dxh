package backend

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// The window protocol over the server's socket (docs/server.md §7): WebSocket messages, one JSON
// frame each, every frame naming its type.
//
//	→ hello    the window introduces itself; first frame on a connection
//	← welcome  the server accepts it (or says why it refuses, then closes)
//	→ call     a Backend method (wire.go's Call)
//	← result   its answer (wire.go's Result); results come back in any order
//	→ cancel   the window gave up on a call: its context is canceled on the server
//	← update   change notifications, coalesced
//
// Each call runs in its own goroutine on the server, so a slow one (a fork, a peer view waiting
// for its next frame) never holds up the rest.

// ProtocolVersion is the window protocol's version (docs/server.md §7.4). A server accepts its
// own version and the one before.
const ProtocolVersion = 1

const (
	frameHello   = "hello"
	frameWelcome = "welcome"
	frameCall    = "call"
	frameResult  = "result"
	frameCancel  = "cancel"
	frameUpdate  = "update"

	// maxFrame bounds one message. A snapshot with a long timeline runs to megabytes; the
	// library's default (32 KiB) would cut it off.
	maxFrame = 256 << 20
	// PeerMaxFrame caps an inbound peer-window frame (32 MiB covers 20 MiB base64 uploads
	// without allowing a remote peer to send 256 MiB frames).
	PeerMaxFrame = 32 << 20
	// writeTimeout drops a peer that stops reading.
	writeTimeout = 30 * time.Second
	// helloTimeout drops a connection that never says hello.
	helloTimeout = 10 * time.Second
	// windowPath is the HTTP path windows connect on.
	windowPath = "/window"
	// PeerWindowPath is the HTTP path on the local server socket that bridges an authenticated
	// window connection to a paired peer's /api/peer/window endpoint.
	PeerWindowPath = "/peer-window"
	// PeerProxyHeader is set by the local /peer-window proxy on responses so DialPeerProxy can
	// tell an older local server (404 without header) from an older remote peer (404 with header).
	PeerProxyHeader = "X-DXH-Peer-Proxy"
)

// MaxSocketPath is the longest Unix socket path every supported OS accepts (macOS allows 104
// bytes including the terminator).
const MaxSocketPath = 103

// Why a server lets its windows go: the reason in the close frame it sends them. A window that
// gets none (the server crashed, or was killed) reconnects, starting a server if need be.
const (
	ByeStopped    = "stopped"    // stopped on purpose (dxh server stop): its windows end
	ByeRestarting = "restarting" // back in a moment: its windows reconnect
	ByeUpgrading  = "upgrading"  // a newer dxh takes over: its windows reconnect
)

// ErrDisconnected is returned by every call once the connection to the server is gone.
var ErrDisconnected = errors.New("lost the connection to the dxh server")

type frame struct {
	Type     string        `json:"type"`
	Features *Capabilities `json:"features,omitempty"`
	Mutation *MutationRef  `json:"mutation,omitempty"`

	// hello and welcome (§7.2)
	Protocol   int       `json:"protocol,omitempty"`
	Client     string    `json:"client,omitempty"`
	DxhVersion string    `json:"dxh_version,omitempty"`
	Scope      string    `json:"scope,omitempty"`
	Env        []string  `json:"env,omitempty"`
	DB         string    `json:"db,omitempty"`
	ServerID   string    `json:"server_id,omitempty"`
	Identity   *Identity `json:"identity,omitempty"`
	Draining   bool      `json:"draining,omitempty"`
	Refused    string    `json:"refused,omitempty"`

	// call, result, cancel
	ID      uint64                     `json:"id,omitempty"`
	Method  string                     `json:"method,omitempty"`
	Args    map[string]json.RawMessage `json:"args,omitempty"`
	Results []json.RawMessage          `json:"results,omitempty"`
	Err     *WireError                 `json:"error,omitempty"`

	// update
	Updates []wireUpdate `json:"updates,omitempty"`
}

type wireUpdate struct {
	TaskID string `json:"task_id,omitempty"`
	Kind   string `json:"kind"`
}

// Hello is what a window says about itself when it connects.
type Hello struct {
	// Client is "window" for a dxh window.
	Client string
	// DxhVersion is the window's dxh version.
	DxhVersion string
	// Scope is the folder a `dxh .` window shows. It is advisory: the server may push less for
	// it, but it is never a boundary (§7.2).
	Scope string
	// Env is the window's environment. The harnesses of the sessions it drives run with it
	// (§8.5), so it holds the user's keys: the server keeps it in memory and never logs it.
	Env []string
	// DB is the database the window wants. A server for another one refuses it: two databases in
	// one folder must never share a server. Empty (a window before 0.3.1) checks nothing.
	DB string
}

// Welcome is the server's answer to a Hello.
type Welcome struct {
	Features   Capabilities
	Protocol   int
	DxhVersion string
	ServerID   string
	Identity   Identity
	Draining   bool
}

// Identity is who the server acts for on a connection (§7.2).
type Identity struct {
	User string `json:"user"`
}

type peerUIDKey struct{}

// unknownPeer stands for a user the OS should have named and didn't: it is never let in.
const unknownPeer = -1

// withPeerUID is an http.Server ConnContext hook recording the user on the other end of a Unix
// socket connection, when the OS says.
func withPeerUID(ctx context.Context, c net.Conn) context.Context {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return ctx
	}
	uid, known := 0, false
	if raw, err := uc.SyscallConn(); err == nil {
		_ = raw.Control(func(fd uintptr) {
			if u, err := peerUIDFromFD(int(fd)); err == nil {
				uid, known = u, true
			}
		})
	}
	if !known {
		if !peerCredsKnown {
			return ctx // the file mode decides
		}
		uid = unknownPeer // fail closed: the socket is 0600 only from just after it is made
	}
	return context.WithValue(ctx, peerUIDKey{}, uid)
}

// allowedPeer reports whether the connection's user may drive this server: only its own user
// (or root). The socket is 0600 as well, but only from just after it is created.
func allowedPeer(ctx context.Context) (Identity, bool) {
	uid, known := ctx.Value(peerUIDKey{}).(int)
	if !known {
		uid = os.Getuid() // not a Unix socket, or an OS that doesn't say: the file mode decides
	}
	return Identity{User: "local:" + strconv.Itoa(uid)}, uid == os.Getuid() || uid == 0
}

func readFrame(ctx context.Context, ws *websocket.Conn) (frame, error) {
	_, data, err := ws.Read(ctx)
	if err != nil {
		return frame{}, err
	}
	var f frame
	if err := json.Unmarshal(data, &f); err != nil {
		return frame{}, fmt.Errorf("bad frame: %w", err)
	}
	return f, nil
}

// writeFrame writes f with its own timeout. The library closes the connection when a write's
// context ends mid-write, so a call's context is never used directly here.
func writeFrame(ws *websocket.Conn, f frame) error {
	return writeFrameTimeout(ws, f, writeTimeout)
}

func writeFrameTimeout(ws *websocket.Conn, f frame, timeout time.Duration) error {
	if timeout <= 0 || timeout > writeTimeout {
		timeout = writeTimeout
	}
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return ws.Write(ctx, websocket.MessageText, data)
}

// ---- server ----

// ServerOptions configures a Server.
type ServerOptions struct {
	// Open returns the Backend a newly connected window talks to, and a function that releases
	// it when the window goes.
	Open func(Hello) (Backend, func(), error)
	// DxhVersion is the server's dxh version.
	DxhVersion string
	// Logf reports what goes wrong with a connection; nil discards it.
	Logf func(format string, a ...any)
	// Control answers `dxh server status/stop/restart` (control.go); nil serves none.
	Control ControlFunc
	// Draining reports whether the server is on its way out, for the welcome; nil: never.
	Draining func() bool
	// PeerWindow handles authenticated /peer-window WebSocket proxy requests from local windows.
	PeerWindow http.HandlerFunc
	// MaxFrame overrides the per-message read limit when > 0 (defaults to maxFrame).
	MaxFrame int64
}

// Server serves windows over a listener, normally the Unix socket ListenUnix opens.
type Server struct {
	active   atomic.Int64
	rejected atomic.Uint64
	receipts receiptStore
	opts     ServerOptions
	serverID string
	http     *http.Server

	mu         sync.Mutex
	closed     bool
	connecting int // windows between their request and their place in windows
	windows    map[*websocket.Conn]struct{}
	wg         sync.WaitGroup
}

// NewServer returns a server that opens a Backend per window with opts.Open.
func NewServer(opts ServerOptions) *Server {
	var id [8]byte
	_, _ = rand.Read(id[:])
	s := &Server{opts: opts, serverID: hex.EncodeToString(id[:]), windows: map[*websocket.Conn]struct{}{}}
	mux := http.NewServeMux()
	mux.HandleFunc(windowPath, s.handleWindow)
	mux.HandleFunc(controlPath, s.handleControl)
	if opts.PeerWindow != nil {
		mux.HandleFunc(PeerWindowPath, s.handlePeerWindow)
	}
	s.http = &http.Server{Handler: mux, ReadHeaderTimeout: helloTimeout, ConnContext: withPeerUID}
	return s
}

// Serve accepts windows on ln until Close. It returns nil after Close.
func (s *Server) Serve(ln net.Listener) error {
	err := s.http.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// ID is the server's id, as each window's welcome carries it.
func (s *Server) ID() string { return s.serverID }

// Windows is how many windows are connected or connecting.
func (s *Server) Windows() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.windows) + s.connecting
}

// CloseIfIdle closes the server, as Close does, if no window is connected or connecting and
// idle still reports true once new windows are held off; otherwise it changes nothing. A window
// held off meanwhile is told to try again (errServerBusy), and by then finds nobody listening
// and starts the next server. It reports whether it closed.
func (s *Server) CloseIfIdle(idle func() bool) bool {
	s.mu.Lock()
	if s.closed || s.connecting > 0 || len(s.windows) > 0 {
		s.mu.Unlock()
		return false
	}
	s.closed = true
	s.mu.Unlock()
	if !idle() {
		s.mu.Lock()
		s.closed = false
		s.mu.Unlock()
		return false
	}
	_ = s.Close()
	return true
}

// Close stops accepting, disconnects every window and waits until each has been released.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	windows := make([]*websocket.Conn, 0, len(s.windows))
	for ws := range s.windows {
		windows = append(windows, ws)
	}
	s.mu.Unlock()
	err := s.http.Close()
	for _, ws := range windows {
		_ = ws.CloseNow()
	}
	s.wg.Wait()
	return err
}

// Shutdown tells every window why the server is going (one of the Bye reasons), gives them a
// moment to hear it, and closes as Close does.
func (s *Server) Shutdown(bye string) error {
	s.mu.Lock()
	s.closed = true
	windows := make([]*websocket.Conn, 0, len(s.windows))
	for ws := range s.windows {
		windows = append(windows, ws)
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, ws := range windows {
		wg.Add(1)
		go func(ws *websocket.Conn) {
			defer wg.Done()
			_ = ws.Close(websocket.StatusGoingAway, bye)
		}(ws)
	}
	told := make(chan struct{})
	go func() { wg.Wait(); close(told) }()
	select {
	case <-told:
	case <-time.After(time.Second):
	}
	return s.Close()
}

func (s *Server) logf(format string, a ...any) {
	if s.opts.Logf != nil {
		s.opts.Logf(format, a...)
	}
}

func (s *Server) handlePeerWindow(w http.ResponseWriter, r *http.Request) {
	id, ok := allowedPeer(r.Context())
	if !ok {
		s.logf("peer-window: refused %s", id.User)
		http.Error(w, "not this server's user", http.StatusForbidden)
		return
	}
	s.opts.PeerWindow(w, r)
}

func (s *Server) handleWindow(w http.ResponseWriter, r *http.Request) {
	id, ok := allowedPeer(r.Context())
	if !ok {
		s.logf("window: refused %s", id.User)
		http.Error(w, "not this server's user", http.StatusForbidden)
		return
	}
	s.serveAuthenticatedWindow(w, r, id, s.opts.Open, nil)
}

// ServeAuthenticatedWindow upgrades an already-authenticated HTTP request (for example a
// peer-token-authenticated /api/peer/window request) and runs the standard window protocol
// against the Backend opened by open, with WebSocket compression enabled.
func (s *Server) ServeAuthenticatedWindow(w http.ResponseWriter, r *http.Request, id Identity, open func(Hello) (Backend, func(), error)) {
	if open == nil {
		open = s.opts.Open
	}
	s.serveAuthenticatedWindow(w, r, id, open, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionContextTakeover,
	})
}

func (s *Server) serveAuthenticatedWindow(w http.ResponseWriter, r *http.Request, id Identity, open func(Hello) (Backend, func(), error), acceptOpts *websocket.AcceptOptions) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		http.Error(w, "server is shutting down", http.StatusServiceUnavailable)
		return
	}
	s.wg.Add(1)
	s.connecting++
	s.mu.Unlock()
	defer s.wg.Done()
	connected := false
	defer func() {
		if !connected {
			s.mu.Lock()
			s.connecting--
			s.mu.Unlock()
		}
	}()

	ws, err := websocket.Accept(w, r, acceptOpts)
	if err != nil {
		s.logf("window: accept: %v", err)
		return
	}
	limit := s.opts.MaxFrame
	if limit <= 0 {
		limit = maxFrame
	}
	ws.SetReadLimit(limit)
	s.mu.Lock()
	closed := s.closed
	if !closed {
		s.windows[ws] = struct{}{}
	}
	s.connecting--
	connected = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.windows, ws)
		s.mu.Unlock()
		_ = ws.CloseNow()
	}()
	if closed {
		return
	}

	b, updates, release, ok := s.greet(ws, id, open)
	if !ok {
		return
	}
	defer release()
	defer updates.stop()
	stopWatch := context.AfterFunc(r.Context(), func() {
		_ = ws.Close(websocket.StatusPolicyViolation, "connection closed by host")
	})
	defer stopWatch()
	if err := s.serveWindow(r.Context(), ws, b, updates, s.logf); err != nil {
		s.mu.Lock()
		closing := s.closed
		s.mu.Unlock()
		if !closing {
			s.logf("window: %v", err)
		}
	}
}

// greet reads the window's hello and answers it. The window's update subscription starts before
// the welcome, so no change after the window could first call is missed.
func (s *Server) greet(ws *websocket.Conn, id Identity, open func(Hello) (Backend, func(), error)) (Backend, windowUpdates, func(), bool) {
	ctx, cancel := context.WithTimeout(context.Background(), helloTimeout)
	defer cancel()
	f, err := readFrame(ctx, ws)
	if err != nil {
		s.logf("window: hello: %v", err)
		return nil, windowUpdates{}, nil, false
	}
	refuse := func(why string) (Backend, windowUpdates, func(), bool) {
		_ = writeFrame(ws, frame{Type: frameWelcome, Protocol: ProtocolVersion, DxhVersion: s.opts.DxhVersion, Refused: why})
		_ = ws.Close(websocket.StatusPolicyViolation, why)
		return nil, windowUpdates{}, nil, false
	}
	if f.Type != frameHello {
		return refuse(fmt.Sprintf("expected hello, got %q", f.Type))
	}
	if f.Protocol < 1 || (f.Protocol != ProtocolVersion && f.Protocol != ProtocolVersion-1) {
		return refuse(fmt.Sprintf("window speaks protocol %d; this server speaks %d (dxh %s)", f.Protocol, ProtocolVersion, s.opts.DxhVersion))
	}
	b, release, err := open(Hello{Client: f.Client, DxhVersion: f.DxhVersion, Scope: f.Scope, Env: f.Env, DB: f.DB})
	if err != nil {
		return refuse(err.Error())
	}
	var updates windowUpdates
	updates.q, updates.stop = updatesOf(b)
	draining := s.opts.Draining != nil && s.opts.Draining()
	features := Capabilities{}
	if f.Features != nil {
		features = Capabilities{QueueIDs: f.Features.QueueIDs, Receipts: f.Features.Receipts, BulkReads: f.Features.BulkReads}
	}
	if err := writeFrame(ws, frame{Type: frameWelcome, Features: &features, Protocol: ProtocolVersion, DxhVersion: s.opts.DxhVersion, ServerID: s.serverID, Identity: &id, Draining: draining}); err != nil {
		updates.stop()
		release()
		return nil, windowUpdates{}, nil, false
	}
	return b, updates, release, true
}

// windowUpdates is a window's update queue on the server, and how to stop reading it.
type windowUpdates struct {
	q    *UpdateQueue
	stop func()
}

// serveWindow runs one window's connection until it ends: a reader that starts each call in its
// own goroutine, and a single writer for results and updates. When the connection ends, every
// call still running has its context canceled.
func (s *Server) serveWindow(parent context.Context, ws *websocket.Conn, b Backend, updates windowUpdates, logf func(string, ...any)) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	d := NewDispatcher(b)
	results := make(chan Result, 2*maxWindowCalls)

	var mu sync.Mutex
	inflight := map[uint64]context.CancelFunc{}
	var calls sync.WaitGroup

	var filter UpdateFilter
	if f, ok := b.(UpdateFilter); ok {
		filter = f
	}
	writerDone := make(chan error, 1)
	go func() {
		err := writeWindowFiltered(ctx, func(f frame) error { return writeFrame(ws, f) }, updates.q, results, filter)
		cancel() // a writer that failed (a window that stopped reading) ends the reader too
		writerDone <- err
	}()

	readErr := func() error {
		for {
			f, err := readFrame(ctx, ws)
			if err != nil {
				return err
			}
			switch f.Type {
			case frameCall:
				call := Call{ID: f.ID, Method: f.Method, Args: f.Args}
				cctx, ccancel := context.WithCancel(ctx)
				mu.Lock()
				if _, exists := inflight[call.ID]; exists {
					mu.Unlock()
					ccancel()
					return errors.New("duplicate in-flight call ID")
				}
				if len(inflight) >= maxWindowCalls || !s.admit() {
					mu.Unlock()
					ccancel()
					s.rejected.Add(1)
					select {
					case results <- Result{ID: call.ID, Err: toWireError(ErrOverloaded)}:
					case <-ctx.Done():
						return ctx.Err()
					default:
						// Never block the frame reader behind a stalled writer.
						return errors.New("window is not draining replies")
					}
					continue
				}
				inflight[call.ID] = ccancel
				mu.Unlock()
				calls.Add(1)
				go func() {
					defer calls.Done()
					defer func() {
						s.active.Add(-1)
						mu.Lock()
						delete(inflight, call.ID)
						mu.Unlock()
						ccancel()
					}()
					res := s.dispatch(cctx, d, call, f.Mutation, logf)
					select {
					case results <- res:
					case <-ctx.Done():
					}
				}()
			case frameCancel:
				mu.Lock()
				ccancel := inflight[f.ID]
				mu.Unlock()
				if ccancel != nil {
					ccancel()
				}
			default:
				// A newer window's frame this server doesn't know: ignore it, as the protocol grows.
			}
		}
	}()
	cancel()
	werr := <-writerDone
	// Calls still running have had their contexts canceled. Wait for them a while, so a
	// closing server doesn't shut the database under a write one is making.
	if !joinWithin(&calls, callDrain) {
		logf("window: a call is still running %s after the window went; going on without it", callDrain)
	}
	switch {
	case websocket.CloseStatus(readErr) == websocket.StatusNormalClosure, errors.Is(readErr, io.EOF):
		return nil // the window hung up
	case werr != nil && !errors.Is(werr, context.Canceled):
		return werr // the writer failed first and took the reader down with it
	}
	return readErr
}

// callDrain bounds how long a window's connection, once it ends, waits for its calls to return.
var callDrain = 10 * time.Second

// joinWithin waits for wg up to d, and reports whether it finished.
func joinWithin(wg *sync.WaitGroup, d time.Duration) bool {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// handleSafely runs one call; a panic in it fails that call instead of the whole server.
func handleSafely(ctx context.Context, d *Dispatcher, call Call, logf func(string, ...any)) (res Result) {
	defer func() {
		if r := recover(); r != nil {
			logf("window: %s panicked: %v\n%s", call.Method, r, debug.Stack())
			res = Result{ID: call.ID, Err: &WireError{Message: fmt.Sprintf("dxh server: %s failed: %v", call.Method, r)}}
		}
	}()
	return d.Handle(ctx, call)
}

// writeWindow is a window connection's only writer. A call's result goes out after every update
// added before the call returned, so a window that acts on a result (or caches what it read)
// has already heard about every change behind it.
func writeWindow(ctx context.Context, write func(frame) error, updates *UpdateQueue, results <-chan Result) error {
	return writeWindowFiltered(ctx, write, updates, results, nil)
}

func writeWindowFiltered(ctx context.Context, write func(frame) error, updates *UpdateQueue, results <-chan Result, filter UpdateFilter) error {
	flush := func() error {
		batch := updates.Take()
		if len(batch) == 0 {
			return nil
		}
		wire := make([]wireUpdate, 0, len(batch))
		for _, u := range batch {
			if filter != nil && !filter.AllowUpdate(u) {
				continue
			}
			wire = append(wire, wireUpdate{TaskID: u.TaskID, Kind: u.Kind})
		}
		if len(wire) == 0 {
			return nil
		}
		return write(frame{Type: frameUpdate, Updates: wire})
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-updates.Ready():
			if err := flush(); err != nil {
				return err
			}
		case r := <-results:
			if err := flush(); err != nil {
				return err
			}
			if err := write(frame{Type: frameResult, ID: r.ID, Results: r.Results, Err: r.Err}); err != nil {
				return err
			}
		}
	}
}

// ListenUnix listens on the Unix socket at path, readable only by this user. A socket file
// nobody answers on (left by a crash) is replaced; a live one is an error.
func ListenUnix(path string) (net.Listener, error) {
	if len(path) > MaxSocketPath {
		return nil, fmt.Errorf("socket path is %d bytes, longer than the %d a Unix socket allows: %s (use a shorter --db path)", len(path), MaxSocketPath, path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		if c, derr := net.DialTimeout("unix", path, time.Second); derr == nil {
			_ = c.Close()
			return nil, fmt.Errorf("a dxh server is already listening on %s", path)
		}
		_ = os.Remove(path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}
