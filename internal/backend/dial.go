package backend

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// cancelTimeout bounds telling the server a call was given up on.
const cancelTimeout = 5 * time.Second

// Redial backoff: the first retry comes quickly (a server restarting is back within a second or
// so), later ones settle at redialMax.
const (
	redialFirst = 100 * time.Millisecond
	redialMax   = time.Second
)

// UpdateConnection is the update a window gets when its connection to the server drops and when
// it comes back (the socket client's own, never the server's).
const UpdateConnection = "connection"

// UpdateUpgrade is the update a window gets when its server agreed to leave for the window's
// newer dxh once its work is done (Upgrading).
const UpdateUpgrade = "upgrade"

// UpdateCacheRefresh is a client-local update emitted when a background stale-while-revalidate
// refresh on a remote client finishes, waking the UI to re-render with fresh cached state.
const UpdateCacheRefresh = "cache_refresh"

// Upgrading is implemented by the socket client: a window newer than its server asks it, once,
// to leave for the newer dxh at its first idle moment (docs/server.md §8.4).
type Upgrading interface {
	// UpgradeWaiting reports the version of the server that agreed to leave for this window's
	// newer dxh and hasn't yet.
	UpgradeWaiting() (serverVersion string, waiting bool)
}

// ErrReconnecting is returned by calls made while the window is cut off from the server.
var ErrReconnecting = errors.New("not connected to the dxh server (reconnecting)")

// ErrServerStopped ends a window whose server was stopped on purpose (ByeStopped).
var ErrServerStopped = errors.New("the dxh server was stopped")

// A Spawner starts a dxh server for a socket nobody answers on. Dialing calls it again, at most
// once a second, for as long as nobody answers: it returns nil while a server it started is
// still coming up (or lost the race to another one), and an error once a server it started
// failed for another reason.
type Spawner func() error

// spawnEvery is how often dialing asks the spawner again while nobody answers.
const spawnEvery = time.Second

// restartGrace is how long a window whose server said it is restarting waits for it before
// starting one itself.
const restartGrace = 3 * time.Second

// errServerBusy: a server answered but is on its way out (Server.CloseIfIdle, Shutdown). Dial
// again in a moment: it will be gone, and the window starts the next one.
var errServerBusy = errors.New("the dxh server is shutting down")

// NobodyListening reports whether a dial failed because no server is listening on the socket.
func NobodyListening(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) || errors.Is(err, fs.ErrNotExist)
}

// IsConnectionError reports whether err is the window being cut off from the server, rather
// than the server answering with an error.
func IsConnectionError(err error) bool {
	return errors.Is(err, ErrReconnecting) || errors.Is(err, ErrDisconnected)
}

// Connectivity is implemented by a Backend reached over a connection that can drop and come
// back: the socket client. A window shows when it is cut off.
type Connectivity interface {
	// Reconnecting reports whether the window is cut off from the server, and since when.
	Reconnecting() (since time.Time, cutOff bool)
}

// Dial connects a window to the dxh server on the Unix socket at path and says hello. The
// returned Client is the window's Backend; Close it when the window goes.
//
// If the connection drops, the client reconnects by itself (docs/server.md §8.3). Meanwhile
// reads answer with what the window last saw, and commands fail with ErrReconnecting. Done is
// closed only when the window can't go on: Close, or a server that refuses it.
func Dial(ctx context.Context, path string, hello Hello) (*Client, Welcome, error) {
	return DialSpawning(ctx, path, hello, nil)
}

// DialWSFunc dials one WebSocket connection carrying the window protocol.
type DialWSFunc func(ctx context.Context) (*websocket.Conn, error)

// Remote read-cache TTLs and call timeout: over a 50+ ms WAN/relay link, push updates
// invalidate changed reads immediately, and a bounded default call timeout prevents a dead
// remote host from freezing the viewing window's input loop.
const (
	remoteCacheMaxAge = 30 * time.Second
	remoteListMaxAge  = 60 * time.Second
	remoteCallTimeout = 15 * time.Second
)

// DialCustom connects a window over a caller-supplied WebSocket dialer (for example a remote
// peer's /api/peer/window endpoint or the local server's /peer-window bridge). The returned
// Client caches reads with remote-friendly TTLs, negotiates delta timelines and mutation
// receipts, and reconnects automatically on transient disconnects.
func DialCustom(ctx context.Context, dialFn DialWSFunc, hello Hello) (*Client, Welcome, error) {
	if hello.Client == "" {
		hello.Client = "window"
	}
	l, w, err := connect(ctx, dialFn, hello)
	if err != nil {
		return nil, Welcome{}, err
	}
	cache := newReadCacheWithTTL(remoteCacheMaxAge, remoteListMaxAge)
	cache.swr = true
	t := &socketTransport{
		dial:    dialFn,
		remote:  true,
		hello:   hello,
		cache:   cache,
		updates: NewUpdateQueue(),
		done:    make(chan struct{}),
		quit:    make(chan struct{}),

		pingEvery:   pingEvery,
		pingTimeout: pingTimeout,
	}
	c := &Client{
		t:         t,
		updates:   t.updates.C(),
		conn:      t,
		cache:     cache,
		onRefresh: func(taskID string) { t.updates.Add(manager.Update{TaskID: taskID, Kind: UpdateCacheRefresh}) },
	}
	t.reconnected = c.replayWindowState
	t.attach(l, w, false)
	return c, w, nil
}

// DialPeerProxy dials a paired peer's /api/peer/window endpoint through the local dxh
// server's Unix socket /peer-window bridge, so peer credentials and relay tunnels never leave
// the local server process.
func DialPeerProxy(ctx context.Context, socketPath string, target PeerRef, hello Hello) (*Client, Welcome, error) {
	q := url.Values{}
	if target.Name != "" {
		q.Set("peer_name", target.Name)
	}
	if target.ID != "" {
		q.Set("peer_id", target.ID)
	}
	if target.URL != "" {
		q.Set("peer_url", target.URL)
	}
	wsURL := "ws://dxh" + PeerWindowPath
	if enc := q.Encode(); enc != "" {
		wsURL += "?" + enc
	}
	dialFn := func(dctx context.Context) (*websocket.Conn, error) {
		tr := &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socketPath)
			},
		}
		hc := &http.Client{Transport: tr}
		ws, resp, err := websocket.Dial(dctx, wsURL, &websocket.DialOptions{
			HTTPClient:      hc,
			CompressionMode: websocket.CompressionDisabled, // local Unix socket: WAN leg compresses instead
		})
		if err != nil {
			tr.CloseIdleConnections()
			bodyMsg := ""
			if resp != nil && resp.Body != nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
				_ = resp.Body.Close()
				bodyMsg = strings.TrimSpace(string(b))
			}
			if resp != nil {
				switch resp.StatusCode {
				case http.StatusNotFound:
					if resp.Header.Get(PeerProxyHeader) == "" {
						return nil, &RefusedError{Reason: "local dxh server does not support /peer-window yet — run /reload"}
					}
					return nil, &RefusedError{Reason: fmt.Sprintf("peer %q does not support remote host attach yet — update it with /peer update %s", target.Name, target.Name)}
				case http.StatusNotImplemented:
					return nil, &RefusedError{Reason: fmt.Sprintf("peer %q does not support remote host attach yet — update it with /peer update %s", target.Name, target.Name)}
				case http.StatusGone:
					if bodyMsg == "" {
						bodyMsg = fmt.Sprintf("peer %q is no longer available", target.Name)
					}
					return nil, &RefusedError{Reason: bodyMsg}
				case http.StatusUnauthorized, http.StatusForbidden:
					if bodyMsg == "" {
						bodyMsg = "peer rejected authentication (pairing revoked or invalid)"
					}
					return nil, &RefusedError{Reason: bodyMsg}
				case http.StatusServiceUnavailable:
					// The relay roster may still be refreshing. Keep the original
					// ID and URL in wsURL and let redial retry the same window.
					if bodyMsg == "" {
						return nil, errServerBusy
					}
				}
				if bodyMsg != "" {
					return nil, fmt.Errorf("%s", bodyMsg)
				}
			}
			return nil, err
		}
		ws.SetReadLimit(maxFrame)
		return ws, nil
	}
	return DialCustom(ctx, dialFn, hello)
}

// DialSpawning is Dial that starts a server through spawn when nobody answers, both now and
// whenever the window later finds its server gone (docs/server.md §8.1). It keeps dialing
// until ctx ends.
func DialSpawning(ctx context.Context, path string, hello Hello, spawn Spawner) (*Client, Welcome, error) {
	if hello.Client == "" {
		hello.Client = "window"
	}
	dialFn := func(dctx context.Context) (*websocket.Conn, error) { return dialWS(dctx, path) }
	var spawned time.Time
	var l *link
	var w Welcome
	for {
		var err error
		l, w, err = connect(ctx, dialFn, hello)
		if err == nil {
			break
		}
		var refused *RefusedError
		if errors.As(err, &refused) || !(NobodyListening(err) || errors.Is(err, errServerBusy)) {
			return nil, Welcome{}, err
		}
		if spawn == nil && !errors.Is(err, errServerBusy) {
			return nil, Welcome{}, err
		}
		if spawn != nil && NobodyListening(err) && time.Since(spawned) >= spawnEvery {
			if serr := spawn(); serr != nil {
				return nil, Welcome{}, serr
			}
			spawned = time.Now()
		}
		select {
		case <-ctx.Done():
			return nil, Welcome{}, fmt.Errorf("the dxh server didn't come up: %w", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	cache := newReadCache()
	t := &socketTransport{
		path:    path,
		dial:    dialFn,
		hello:   hello,
		spawn:   spawn,
		cache:   cache,
		updates: NewUpdateQueue(),
		done:    make(chan struct{}),
		quit:    make(chan struct{}),

		pingEvery:   pingEvery,
		pingTimeout: pingTimeout,
	}
	c := &Client{t: t, updates: t.updates.C(), conn: t, cache: cache}
	t.reconnected = c.replayWindowState
	t.attach(l, w, false)
	return c, w, nil
}

// connect dials the server and says hello, returning the link it made.
func connect(ctx context.Context, dialFn DialWSFunc, hello Hello) (*link, Welcome, error) {
	ws, err := dialFn(ctx)
	if err != nil {
		return nil, Welcome{}, err
	}
	if err := writeFrame(ws, frame{Type: frameHello, Features: &Capabilities{QueueIDs: true, Receipts: true, BulkReads: true}, Protocol: ProtocolVersion, Client: hello.Client, DxhVersion: hello.DxhVersion, Scope: hello.Scope, Env: hello.Env, DB: hello.DB}); err != nil {
		_ = ws.CloseNow()
		return nil, Welcome{}, fmt.Errorf("%w (hello: %v)", errServerBusy, err) // it went as the window came
	}
	hctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	f, err := readFrame(hctx, ws)
	if err != nil {
		_ = ws.CloseNow()
		if ctx.Err() == nil && hctx.Err() == nil {
			// Closed under the window as it said hello: a server on its way out.
			return nil, Welcome{}, fmt.Errorf("%w (waiting for the server's welcome: %v)", errServerBusy, err)
		}
		return nil, Welcome{}, fmt.Errorf("waiting for the server's welcome: %w", err)
	}
	if f.Type != frameWelcome {
		_ = ws.CloseNow()
		return nil, Welcome{}, fmt.Errorf("expected welcome, got %q", f.Type)
	}
	if f.Refused != "" {
		_ = ws.CloseNow()
		return nil, Welcome{}, &RefusedError{Reason: f.Refused}
	}
	w := Welcome{Protocol: f.Protocol, DxhVersion: f.DxhVersion, ServerID: f.ServerID, Draining: f.Draining}
	if f.Features != nil {
		w.Features = *f.Features
	}
	if f.Identity != nil {
		w.Identity = *f.Identity
	}
	return &link{ws: ws, pending: map[uint64]chan Result{}, done: make(chan struct{})}, w, nil
}

// RefusedError is a server turning a window away (another protocol, say). Trying again won't help.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return "the dxh server refused this window: " + e.Reason }

func dialWS(ctx context.Context, path string) (*websocket.Conn, error) {
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
	}
	hc := &http.Client{Transport: tr}
	ws, resp, err := websocket.Dial(ctx, "ws://dxh"+windowPath, &websocket.DialOptions{HTTPClient: hc})
	if err != nil {
		tr.CloseIdleConnections()
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		// An idle server can close an accepted socket before writing its 503.
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || (resp != nil && resp.StatusCode == http.StatusServiceUnavailable) {
			return nil, errServerBusy
		}
		return nil, err
	}
	ws.SetReadLimit(maxFrame)
	return ws, nil
}

// socketTransport carries a window's calls to the server over its current link, and makes a new
// link when one drops. Each link has one reader goroutine: results go to the call waiting for
// them, updates into a queue the window drains at its own pace (the same queue across links),
// so the reader never waits on the window.
type socketTransport struct {
	path        string
	dial        DialWSFunc
	remote      bool // remote peer backend: never sends local ControlUpgrade requests
	hello       Hello
	spawn       Spawner    // nil: never start a server
	cache       *readCache // invalidated by each update as it arrives, before the window hears of it
	updates     *UpdateQueue
	reconnected func() // replays the window's own state on a new link

	pingEvery, pingTimeout time.Duration // the keepalive's pace, from the package's at dial

	mu       sync.Mutex
	attached chan struct{} // closed on the next successful reconnect
	cur      *link         // nil while cut off
	welcome  Welcome       // from the server cur is to
	cutSince time.Time     // when cur went
	err      error         // why the window can't go on, once done is closed
	done     chan struct{}
	quit     chan struct{} // closed by Close: stop reconnecting

	upgradeAsked   map[string]bool // servers (by id) asked to leave for this dxh: once each
	upgradeWaiting string          // the version of the server that agreed to, until it has
}

// maxUpgradeAsks caps how many servers one window asks to leave for its dxh, so a newer window
// whose own server keeps losing the race to older windows' can't keep asking.
const maxUpgradeAsks = 3

// link is one connection to the server.
type link struct {
	ws      *websocket.Conn
	mu      sync.Mutex
	pending map[uint64]chan Result
	done    chan struct{} // closed when the link drops
	err     error
}

// attach makes l the current link unless the transport has already ended or been closed.
// On a reconnect (fresh), nothing cached is known to be current and the server that patched
// the window's sessions is gone, so the cache starts over, in the same step: no read sees an
// empty cache with no link to fill it.
func (t *socketTransport) attach(l *link, w Welcome, fresh bool) bool {
	t.mu.Lock()
	if t.err != nil {
		t.mu.Unlock()
		_ = l.ws.CloseNow()
		return false
	}
	select {
	case <-t.quit:
		t.mu.Unlock()
		_ = l.ws.CloseNow()
		return false
	default:
	}
	if fresh {
		t.cache.clear()
	}
	if t.attached != nil {
		close(t.attached)
	}
	t.attached = make(chan struct{})
	t.cur, t.welcome = l, w
	t.cutSince = time.Time{}
	older := !t.remote && serverOlder(w.DxhVersion, t.hello.DxhVersion)
	ask := older && !t.upgradeAsked[w.ServerID] && len(t.upgradeAsked) < maxUpgradeAsks
	if ask {
		if t.upgradeAsked == nil {
			t.upgradeAsked = map[string]bool{}
		}
		t.upgradeAsked[w.ServerID] = true
	}
	if !older {
		t.upgradeWaiting = ""
	}
	t.mu.Unlock()
	go t.read(l)
	go t.keepalive(l)
	if ask {
		go t.askUpgrade(w.DxhVersion)
	}
	return true
}

// serverOlder reports whether a server of version server is older than a window of version
// window. A version either can't read (a dev build) is never older.
func serverOlder(server, window string) bool {
	c, ok := core.CompareVersions(server, window)
	return ok && c < 0
}

// askUpgrade asks the server, of version serverVersion, to leave for this window's dxh once
// its work is done. It doesn't ask again if that fails: the window works with the server it has.
func (t *socketTransport) askUpgrade(serverVersion string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := Control(ctx, t.path, ControlRequest{Command: ControlUpgrade, Version: t.hello.DxhVersion}, nil); err != nil {
		return
	}
	t.mu.Lock()
	still := t.welcome.DxhVersion == serverVersion && t.cur != nil
	if still {
		t.upgradeWaiting = serverVersion
	}
	t.mu.Unlock()
	if still {
		t.updates.Add(manager.Update{Kind: UpdateUpgrade})
	}
}

// UpgradeWaiting implements Upgrading.
func (t *socketTransport) UpgradeWaiting() (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.upgradeWaiting, t.upgradeWaiting != ""
}

// Welcome is what the server the window is connected to (or last was) said in its welcome.
func (t *socketTransport) Welcome() Welcome {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.welcome
}

func (t *socketTransport) RoundTrip(ctx context.Context, call Call) (Result, error) {
	t.mu.Lock()
	l, err := t.cur, t.err
	w, attached := t.welcome, t.attached
	t.mu.Unlock()
	if err != nil {
		return Result{}, err
	}
	if l == nil {
		return Result{}, ErrReconnecting
	}
	if t.remote {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, remoteCallTimeout)
			defer cancel()
		}
	}
	switch call.Method {
	case "QueuedDraft", "RemoveQueuedPrompt", "MoveQueuedPromptToSubagent":
		if !w.Features.QueueIDs {
			return Result{}, errors.New("queue selection requires an updated dxh server")
		}
	}
	var ref *MutationRef
	if w.Features.Receipts && tracksMutation(call.Method) {
		var id [16]byte
		rand.Read(id[:])
		ref = &MutationRef{ID: hex.EncodeToString(id[:]), ServerID: w.ServerID}
	}
	res, err := t.roundTrip(ctx, l, call, ref)
	if ref != nil && errors.Is(err, context.DeadlineExceeded) {
		// A timed-out tracked mutation over a stalled link may already have executed on the host.
		return Result{}, ErrUnknownOutcome
	}
	if ref == nil || !errors.Is(err, ErrDisconnected) {
		return res, err
	}
	// A reconnect can recover an answer, never resubmit a command. Bound the
	// wait because some callers are on the window's input loop.
	recovery, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	for {
		select {
		case <-attached:
		case <-recovery.Done():
			return Result{}, ErrUnknownOutcome
		case <-t.done:
			return Result{}, ErrUnknownOutcome
		}
		t.mu.Lock()
		next, w := t.cur, t.welcome
		attached = t.attached
		t.mu.Unlock()
		if next == nil {
			continue
		}
		if w.ServerID != ref.ServerID || !w.Features.Receipts {
			return Result{}, ErrUnknownOutcome
		}
		for {
			res, err = t.roundTrip(recovery, next, Call{ID: call.ID, Method: lookupMutation}, ref)
			if err != nil {
				break
			}
			if res.Err == nil || res.Err.Code != "overloaded" {
				return res, nil
			}
			select {
			case <-recovery.Done():
				return Result{}, ErrUnknownOutcome
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
}

func (t *socketTransport) roundTrip(ctx context.Context, l *link, call Call, ref *MutationRef) (Result, error) {
	ch := make(chan Result, 1)
	l.mu.Lock()
	if l.err != nil {
		l.mu.Unlock()
		return Result{}, ErrReconnecting // nothing written on this link
	}
	l.pending[call.ID] = ch
	l.mu.Unlock()
	forget := func() {
		l.mu.Lock()
		delete(l.pending, call.ID)
		l.mu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		forget()
		return Result{}, err
	}
	wTimeout := writeTimeout
	if t.remote && remoteCallTimeout < wTimeout {
		wTimeout = remoteCallTimeout
	}
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl)
		if rem <= 0 {
			forget()
			return Result{}, context.DeadlineExceeded
		}
		if rem < wTimeout {
			wTimeout = rem
		}
	}
	if err := writeFrameTimeout(l.ws, frame{Type: frameCall, Mutation: ref, ID: call.ID, Method: call.Method, Args: call.Args}, wTimeout); err != nil {
		forget()
		// The link may be going because the server said why (a stop, a restart), which its
		// reader is about to hear: dropping on this bare error first would lose that, and
		// start a server the user just stopped. Give the reader a moment.
		select {
		case <-l.done:
		case <-time.After(time.Second):
			t.drop(l, err)
		}
		return Result{}, l.failure()
	}
	select {
	case r := <-ch:
		return r, nil
	case <-ctx.Done():
		forget()
		go func() { _ = writeFrame(l.ws, frame{Type: frameCancel, ID: call.ID}) }()
		return Result{}, ctx.Err()
	case <-l.done:
		return Result{}, l.failure()
	}
}

func (l *link) failure() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

func (t *socketTransport) read(l *link) {
	for {
		f, err := readFrame(context.Background(), l.ws)
		if err != nil {
			t.drop(l, err)
			return
		}
		switch f.Type {
		case frameResult:
			l.mu.Lock()
			ch := l.pending[f.ID]
			delete(l.pending, f.ID)
			l.mu.Unlock()
			if ch != nil { // nil: a call given up on
				ch <- Result{ID: f.ID, Results: f.Results, Err: f.Err}
			}
		case frameUpdate:
			for _, u := range f.Updates {
				mu := manager.Update{TaskID: u.TaskID, Kind: u.Kind}
				t.cache.invalidate(mu)
				t.updates.Add(mu)
			}
		default:
			// A newer server's frame this window doesn't know: ignore it.
		}
	}
}

// pingEvery and pingTimeout pace a link's keepalive (vars for tests; a window reads them when
// it dials).
var pingEvery, pingTimeout = 10 * time.Second, 15 * time.Second

// keepalive pings the server over l every pingEvery. A server that doesn't answer in
// pingTimeout is stuck (stopped with ^Z, or wedged): the link drops, and the window says it's
// reconnecting rather than freezing on calls that will never come back.
func (t *socketTransport) keepalive(l *link) {
	tick := time.NewTicker(t.pingEvery)
	defer tick.Stop()
	for {
		select {
		case <-l.done:
			return
		case <-tick.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), t.pingTimeout)
		err := l.ws.Ping(ctx)
		cancel()
		if err != nil {
			t.drop(l, fmt.Errorf("the server stopped answering: %w", err))
			return
		}
	}
}

// drop ends link l, waking every call waiting on it, and starts reconnecting unless the window
// is closing.
func (t *socketTransport) drop(l *link, cause error) {
	l.mu.Lock()
	if l.err != nil {
		l.mu.Unlock()
		return
	}
	var ce websocket.CloseError
	bye := ""
	if errors.As(cause, &ce) {
		bye = ce.Reason
	}
	switch {
	case bye == ByeStopped:
		l.err = ErrServerStopped
	case bye == ByeRestarting || bye == ByeUpgrading:
		l.err = fmt.Errorf("%w (the server is %s)", ErrDisconnected, bye)
	case websocket.CloseStatus(cause) == websocket.StatusNormalClosure, errors.Is(cause, net.ErrClosed):
		l.err = ErrDisconnected
	case errors.Is(cause, io.EOF), websocket.CloseStatus(cause) == websocket.StatusGoingAway:
		l.err = fmt.Errorf("%w (the server stopped)", ErrDisconnected)
	default:
		l.err = fmt.Errorf("%w: %v", ErrDisconnected, cause)
	}
	close(l.done)
	l.mu.Unlock()
	_ = l.ws.CloseNow()

	t.mu.Lock()
	if t.cur != l {
		t.mu.Unlock()
		return
	}
	t.cur, t.cutSince = nil, time.Now()
	t.cache.goOffline() // with cur, so no read sees no link and a cache that isn't offline
	closing := t.err != nil
	// A server leaving for this window's newer dxh: this window starts it at once, before an
	// older window's start could win; the others give it the grace. Asking is enough: an idle
	// server leaves before the window has read its answer.
	planned := bye != "" && !(bye == ByeUpgrading && t.upgradeAsked[t.welcome.ServerID])
	t.mu.Unlock()
	select {
	case <-t.quit:
		closing = true
	default:
	}
	if closing {
		return
	}
	if bye == ByeStopped {
		t.end(ErrServerStopped)
		return
	}
	t.updates.Add(manager.Update{Kind: UpdateConnection})
	go t.redial(planned)
}

// redial makes a new link, backing off between tries, until it has one or the window closes or
// is refused. While nobody answers it starts a server, after restartGrace if the server said it
// was coming back (planned) and at once if it just went.
func (t *socketTransport) redial(planned bool) {
	wait := redialFirst
	spawnFrom := time.Now()
	if planned {
		spawnFrom = spawnFrom.Add(restartGrace)
	}
	var spawned time.Time
	spawnGap := spawnEvery
	for {
		select {
		case <-t.quit:
			return
		case <-time.After(wait):
		}
		ctx, cancel := context.WithTimeout(context.Background(), helloTimeout)
		l, w, err := connect(ctx, t.dial, t.hello)
		cancel()
		var refused *RefusedError
		if errors.As(err, &refused) {
			t.end(err)
			return
		}
		if err != nil && t.spawn != nil && NobodyListening(err) && time.Now().After(spawnFrom) && time.Since(spawned) >= spawnGap {
			// A server that won't start: the window keeps saying it's reconnecting, and tries
			// again now and then rather than every second.
			spawnGap = spawnEvery
			if t.spawn() != nil {
				spawnGap = 10 * spawnEvery
			}
			spawned = time.Now()
			wait = redialFirst
		}
		if err == nil {
			if !t.attach(l, w, true) {
				return
			}
			if t.reconnected != nil {
				t.reconnected()
			}
			t.updates.Add(manager.Update{Kind: UpdateConnection})
			return
		}
		wait = min(2*wait, redialMax)
	}
}

// end stops the window's connection for good: done closes, and every call fails with err.
func (t *socketTransport) end(err error) {
	t.mu.Lock()
	if t.err != nil {
		t.mu.Unlock()
		return
	}
	t.err = err
	l := t.cur
	t.mu.Unlock()
	close(t.done)
	t.updates.Close()
	if l != nil {
		t.drop(l, net.ErrClosed)
	}
}

func (t *socketTransport) Done() <-chan struct{} { return t.done }

func (t *socketTransport) Err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

// Reconnecting reports whether the window is cut off from the server, and since when.
func (t *socketTransport) Reconnecting() (time.Time, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cutSince, t.cur == nil && t.err == nil
}

func (t *socketTransport) Close() error {
	select {
	case <-t.quit:
	default:
		close(t.quit)
	}
	t.mu.Lock()
	l := t.cur
	t.mu.Unlock()
	var err error
	if l != nil {
		if t.remote {
			// Closing a remote/proxied WebSocket with StatusNormalClosure waits up to 5s for
			// the peer's close handshake, which can freeze Esc/detach on a slow or dead link.
			err = l.ws.CloseNow()
		} else {
			err = l.ws.Close(websocket.StatusNormalClosure, "")
		}
	}
	t.end(ErrDisconnected)
	return err
}
