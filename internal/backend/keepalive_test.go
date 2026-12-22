package backend

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestAStuckServerDoesntFreezeTheWindow: a server that stops answering (stopped with ^Z, or
// wedged) fails the window's waiting calls and leaves it reconnecting, instead of freezing it on
// replies that never come.
func TestAStuckServerDoesntFreezeTheWindow(t *testing.T) {
	oldEvery, oldTimeout := pingEvery, pingTimeout
	pingEvery, pingTimeout = 20*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { pingEvery, pingTimeout = oldEvery, oldTimeout })

	path := SocketPath(t)
	ln, err := ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	stuck := make(chan struct{})
	var conns atomic.Int32
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		if conns.Add(1) == 1 {
			if _, err := readFrame(r.Context(), ws); err != nil {
				return
			}
			_ = writeFrame(ws, frame{Type: frameWelcome, Protocol: ProtocolVersion, DxhVersion: "test", ServerID: "stuck"})
		}
		<-stuck // reads nothing more: no reply, no pong, no welcome for a reconnect
	})}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { close(stuck); _ = hs.Close() })

	c, _, err := Dial(context.Background(), path, Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	done := make(chan error, 1)
	go func() { done <- c.CancelTurn("t1") }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrDisconnected) {
			t.Fatalf("the waiting call returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a call to a stuck server never came back")
	}
	waitFor(t, func() bool { _, cut := c.Reconnecting(); return cut })
}

// TestClosingWaitsForCallsInFlight: a server closing under a call waits for it to return, so the
// database isn't closed under a write the call is making.
func TestClosingWaitsForCallsInFlight(t *testing.T) {
	started := make(chan struct{})
	var finished atomic.Bool
	b := sockStub{q: NewUpdateQueue(), stub: stub{cancelTurn: func(string) error {
		close(started)
		time.Sleep(300 * time.Millisecond) // a write that doesn't look at its context
		finished.Store(true)
		return nil
	}}}
	path, srv, _ := serve(t, b)
	c := dial(t, path)
	go func() { _ = c.CancelTurn("t1") }()
	<-started
	_ = srv.Close()
	if !finished.Load() {
		t.Fatal("the server closed with a call still running")
	}
}
