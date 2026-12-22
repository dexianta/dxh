package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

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

// ErrReconnecting is returned by calls made while the window is cut off from the server.
var ErrReconnecting = errors.New("not connected to the dxh server (reconnecting)")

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
	if hello.Client == "" {
		hello.Client = "window"
	}
	l, w, err := connect(ctx, path, hello)
	if err != nil {
		return nil, Welcome{}, err
	}
	cache := newReadCache()
	t := &socketTransport{
		path:    path,
		hello:   hello,
		cache:   cache,
		updates: NewUpdateQueue(),
		done:    make(chan struct{}),
		quit:    make(chan struct{}),
	}
	c := &Client{t: t, updates: t.updates.C(), conn: t, cache: cache}
	t.reconnected = c.replayWindowState
	t.attach(l, w, false)
	return c, w, nil
}

// connect dials the server and says hello, returning the link it made.
func connect(ctx context.Context, path string, hello Hello) (*link, Welcome, error) {
	ws, err := dialWS(ctx, path)
	if err != nil {
		return nil, Welcome{}, err
	}
	if err := writeFrame(ws, frame{Type: frameHello, Protocol: ProtocolVersion, Client: hello.Client, DxhVersion: hello.DxhVersion, Scope: hello.Scope, Env: hello.Env}); err != nil {
		_ = ws.CloseNow()
		return nil, Welcome{}, fmt.Errorf("hello: %w", err)
	}
	hctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	f, err := readFrame(hctx, ws)
	if err != nil {
		_ = ws.CloseNow()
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
	if f.Identity != nil {
		w.Identity = *f.Identity
	}
	return &link{ws: ws, pending: map[uint64]chan Result{}, done: make(chan struct{})}, w, nil
}

// RefusedError is a server turning a window away (another protocol, say). Trying again won't help.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return "the dxh server refused this window: " + e.Reason }

func dialWS(ctx context.Context, path string) (*websocket.Conn, error) {
	hc := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
	}}
	ws, _, err := websocket.Dial(ctx, "ws://dxh"+windowPath, &websocket.DialOptions{HTTPClient: hc})
	if err != nil {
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
	hello       Hello
	cache       *readCache // invalidated by each update as it arrives, before the window hears of it
	updates     *UpdateQueue
	reconnected func() // replays the window's own state on a new link

	mu       sync.Mutex
	cur      *link     // nil while cut off
	welcome  Welcome   // from the server cur is to
	cutSince time.Time // when cur went
	err      error     // why the window can't go on, once done is closed
	done     chan struct{}
	quit     chan struct{} // closed by Close: stop reconnecting
}

// link is one connection to the server.
type link struct {
	ws      *websocket.Conn
	mu      sync.Mutex
	pending map[uint64]chan Result
	done    chan struct{} // closed when the link drops
	err     error
}

// attach makes l the current link. On a reconnect (fresh), nothing cached is known to be current
// and the server that patched the window's sessions is gone, so the cache starts over, in the
// same step: no read sees an empty cache with no link to fill it.
func (t *socketTransport) attach(l *link, w Welcome, fresh bool) {
	t.mu.Lock()
	if fresh {
		t.cache.clear()
	}
	t.cur, t.welcome = l, w
	t.cutSince = time.Time{}
	t.mu.Unlock()
	go t.read(l)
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
	t.mu.Unlock()
	if err != nil {
		return Result{}, err
	}
	if l == nil {
		return Result{}, ErrReconnecting
	}
	ch := make(chan Result, 1)
	l.mu.Lock()
	if l.err != nil {
		l.mu.Unlock()
		return Result{}, l.err
	}
	l.pending[call.ID] = ch
	l.mu.Unlock()
	forget := func() {
		l.mu.Lock()
		delete(l.pending, call.ID)
		l.mu.Unlock()
	}
	if err := writeFrame(l.ws, frame{Type: frameCall, ID: call.ID, Method: call.Method, Args: call.Args}); err != nil {
		forget()
		t.drop(l, err)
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

// drop ends link l, waking every call waiting on it, and starts reconnecting unless the window
// is closing.
func (t *socketTransport) drop(l *link, cause error) {
	l.mu.Lock()
	if l.err != nil {
		l.mu.Unlock()
		return
	}
	switch {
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
	t.mu.Unlock()
	select {
	case <-t.quit:
		closing = true
	default:
	}
	if closing {
		return
	}
	t.updates.Add(manager.Update{Kind: UpdateConnection})
	go t.redial()
}

// redial makes a new link, backing off between tries, until it has one or the window closes or
// is refused.
func (t *socketTransport) redial() {
	wait := redialFirst
	for {
		select {
		case <-t.quit:
			return
		case <-time.After(wait):
		}
		ctx, cancel := context.WithTimeout(context.Background(), helloTimeout)
		l, w, err := connect(ctx, t.path, t.hello)
		cancel()
		var refused *RefusedError
		if errors.As(err, &refused) {
			t.end(err)
			return
		}
		if err == nil {
			select {
			case <-t.quit:
				_ = l.ws.CloseNow()
				return
			default:
			}
			t.attach(l, w, true)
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
		err = l.ws.Close(websocket.StatusNormalClosure, "")
	}
	t.end(ErrDisconnected)
	return err
}
