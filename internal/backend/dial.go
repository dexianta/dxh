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

// Dial connects a window to the dxh server on the Unix socket at path and says hello. The
// returned Client is the window's Backend; Close it when the window goes.
func Dial(ctx context.Context, path string, hello Hello) (*Client, Welcome, error) {
	ws, err := dialWS(ctx, path)
	if err != nil {
		return nil, Welcome{}, err
	}
	if hello.Client == "" {
		hello.Client = "window"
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
		return nil, Welcome{}, fmt.Errorf("the dxh server refused this window: %s", f.Refused)
	}
	w := Welcome{Protocol: f.Protocol, DxhVersion: f.DxhVersion, ServerID: f.ServerID, Draining: f.Draining}
	if f.Identity != nil {
		w.Identity = *f.Identity
	}
	cache := newReadCache()
	t := &socketTransport{
		ws:      ws,
		cache:   cache,
		pending: map[uint64]chan Result{},
		updates: NewUpdateQueue(),
		done:    make(chan struct{}),
	}
	go t.read()
	return &Client{t: t, updates: t.updates.C(), conn: t, cache: cache}, w, nil
}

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

// socketTransport carries calls over a window's connection to the server. One goroutine reads:
// results go to the call waiting for them, updates into a queue the window drains at its own
// pace, so the reader never waits on the window.
type socketTransport struct {
	ws      *websocket.Conn
	cache   *readCache // invalidated by each update as it arrives, before the window hears of it
	updates *UpdateQueue

	mu      sync.Mutex
	pending map[uint64]chan Result
	err     error
	done    chan struct{}
}

func (t *socketTransport) RoundTrip(ctx context.Context, call Call) (Result, error) {
	ch := make(chan Result, 1)
	t.mu.Lock()
	if t.err != nil {
		err := t.err
		t.mu.Unlock()
		return Result{}, err
	}
	t.pending[call.ID] = ch
	t.mu.Unlock()
	forget := func() {
		t.mu.Lock()
		delete(t.pending, call.ID)
		t.mu.Unlock()
	}
	if err := writeFrame(t.ws, frame{Type: frameCall, ID: call.ID, Method: call.Method, Args: call.Args}); err != nil {
		forget()
		t.fail(err)
		return Result{}, t.Err()
	}
	select {
	case r := <-ch:
		return r, nil
	case <-ctx.Done():
		forget()
		go func() { _ = writeFrame(t.ws, frame{Type: frameCancel, ID: call.ID}) }()
		return Result{}, ctx.Err()
	case <-t.done:
		return Result{}, t.Err()
	}
}

func (t *socketTransport) read() {
	for {
		f, err := readFrame(context.Background(), t.ws)
		if err != nil {
			t.fail(err)
			return
		}
		switch f.Type {
		case frameResult:
			t.mu.Lock()
			ch := t.pending[f.ID]
			delete(t.pending, f.ID)
			t.mu.Unlock()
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

// fail records why the connection ended and wakes every call waiting on it.
func (t *socketTransport) fail(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err != nil {
		return
	}
	t.cache.clear() // nothing cached is known to be current once the connection is gone
	switch {
	case websocket.CloseStatus(err) == websocket.StatusNormalClosure, errors.Is(err, net.ErrClosed):
		t.err = ErrDisconnected
	case errors.Is(err, io.EOF), websocket.CloseStatus(err) == websocket.StatusGoingAway:
		t.err = fmt.Errorf("%w (the server stopped)", ErrDisconnected)
	default:
		t.err = fmt.Errorf("%w: %v", ErrDisconnected, err)
	}
	close(t.done)
}

func (t *socketTransport) Done() <-chan struct{} { return t.done }

func (t *socketTransport) Err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

func (t *socketTransport) Close() error {
	err := t.ws.Close(websocket.StatusNormalClosure, "")
	t.fail(net.ErrClosed)
	return err
}
