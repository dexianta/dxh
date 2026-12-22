package backend

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

// sockStub is a stub that also has an update stream, as every Backend a server serves does.
type sockStub struct {
	stub
	q *UpdateQueue
}

func (s sockStub) Updates() <-chan manager.Update { return s.q.C() }

// SocketPath returns a socket path short enough for macOS (t.TempDir under /var/folders is not).
func SocketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dxs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

// serve starts a server for b on a fresh socket. released counts windows the server let go.
func serve(t *testing.T, b Backend) (path string, srv *Server, released *atomic.Int32) {
	t.Helper()
	path = SocketPath(t)
	ln, err := ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	released = &atomic.Int32{}
	srv = NewServer(ServerOptions{
		DxhVersion: "test",
		Open: func(Hello) (Backend, func(), error) {
			return b, func() { released.Add(1) }, nil
		},
		Logf: t.Logf,
	})
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return path, srv, released
}

func dial(t *testing.T, path string) *Client {
	t.Helper()
	c, w, err := Dial(context.Background(), path, Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if w.Protocol != ProtocolVersion || w.ServerID == "" || w.Identity.User != "local:"+strconv.Itoa(os.Getuid()) {
		t.Fatalf("welcome %+v", w)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestSocketCallsRunConcurrentlyAndCancel(t *testing.T) {
	started := make(chan struct{})
	sawCancel := make(chan struct{})
	b := sockStub{q: NewUpdateQueue(), stub: stub{
		setting: func(k string) string { return "v:" + k },
		cancelTurn: func(id string) error {
			if id == "boom" {
				panic("kaboom")
			}
			return fmt.Errorf("task %s: %w", id, manager.ErrTurnRunning)
		},
		discover: func(ctx context.Context, _ core.Harness, _ discover.Options) ([]discover.Session, error) {
			close(started)
			<-ctx.Done()
			close(sawCancel)
			return nil, ctx.Err()
		},
	}}
	path, _, _ := serve(t, b)
	c := dial(t, path)

	if got := c.Setting("theme"); got != "v:theme" {
		t.Fatalf("Setting = %q", got)
	}
	if err := c.CancelTurn("t1"); !errors.Is(err, manager.ErrTurnRunning) {
		t.Fatalf("sentinel lost over the socket: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := c.DiscoverProvider(ctx, core.HarnessCodex, discover.Options{})
		done <- err
	}()
	<-started
	// The blocked call holds up nothing else.
	if got := c.Setting("x"); got != "v:x" {
		t.Fatalf("a call behind a blocked one: %q", got)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call returned %v", err)
	}
	select {
	case <-sawCancel:
	case <-time.After(2 * time.Second):
		t.Fatal("the server never canceled the call's context")
	}

	// A panic fails that call, not the server.
	if err := c.CancelTurn("boom"); err == nil || !strings.Contains(err.Error(), "kaboom") {
		t.Fatalf("panicking call returned %v", err)
	}
	if got := c.Setting("after"); got != "v:after" {
		t.Fatalf("server gone after a panic: %q", got)
	}
	if s := c.Stats()["Setting"]; s.Calls != 3 || s.Bytes == 0 {
		t.Fatalf("stats %+v", s)
	}
}

// TestSocketUpdatesAreNeverDropped: a window that isn't reading while thousands of changes
// happen still gets every distinct one once it does.
func TestSocketUpdatesAreNeverDropped(t *testing.T) {
	q := NewUpdateQueue()
	path, _, _ := serve(t, sockStub{q: q})
	c := dial(t, path)
	want := map[manager.Update]bool{}
	for i := 0; i < 20000; i++ {
		u := manager.Update{TaskID: fmt.Sprintf("t%d", i%2100), Kind: []string{"event", "state"}[i%2]}
		want[u] = true
		q.Add(u)
	}
	got := map[manager.Update]bool{}
	timeout := time.After(10 * time.Second)
	for len(got) < len(want) {
		select {
		case u := <-c.Updates():
			if !want[u] {
				t.Fatalf("unexpected update %+v", u)
			}
			got[u] = true
		case <-timeout:
			t.Fatalf("got %d of %d updates", len(got), len(want))
		}
	}
}

func TestSocketDisconnects(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	b := sockStub{q: NewUpdateQueue(), stub: stub{
		setting: func(string) string { <-block; return "" },
		discover: func(ctx context.Context, _ core.Harness, _ discover.Options) ([]discover.Session, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}}
	path, srv, released := serve(t, b)

	// A window that closes is released.
	c := dial(t, path)
	if srv.Windows() != 1 {
		t.Fatalf("windows = %d", srv.Windows())
	}
	_ = c.Close()
	waitFor(t, func() bool { return released.Load() == 1 && srv.Windows() == 0 })

	// A server that goes fails the calls waiting on it.
	c = dial(t, path)
	errc := make(chan error, 1)
	go func() {
		_, err := c.DiscoverProvider(context.Background(), core.HarnessCodex, discover.Options{})
		errc <- err
	}()
	time.Sleep(50 * time.Millisecond)
	go func() { _ = srv.Close() }()
	select {
	case err := <-errc:
		if !errors.Is(err, ErrDisconnected) {
			t.Fatalf("call on a closed server returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call never failed after the server closed")
	}
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		t.Fatal("Done not closed")
	}
	if err := c.CancelTurn("t"); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("call after disconnect returned %v", err)
	}
}

func TestSocketRefusesAnotherProtocol(t *testing.T) {
	path, _, released := serve(t, sockStub{q: NewUpdateQueue()})
	ws := rawDial(t, path)
	if err := writeFrame(ws, frame{Type: frameHello, Protocol: ProtocolVersion + 5}); err != nil {
		t.Fatal(err)
	}
	f, err := readFrame(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	if f.Type != frameWelcome || !strings.Contains(f.Refused, "protocol") {
		t.Fatalf("got %+v", f)
	}
	if released.Load() != 0 {
		t.Fatal("a refused window was opened")
	}
}

func rawDial(t *testing.T, path string) *websocket.Conn {
	t.Helper()
	ws, err := dialWS(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	return ws
}

func TestListenUnix(t *testing.T) {
	path := SocketPath(t)
	ln, err := ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v %v", fi.Mode(), err)
	}
	if _, err := ListenUnix(path); err == nil {
		t.Fatal("listened twice on a live socket")
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close() // leaves the file behind, as a crash would
	if _, err := os.Lstat(path); err != nil {
		t.Fatal(err)
	}
	ln, err = ListenUnix(path)
	if err != nil {
		t.Fatalf("stale socket not replaced: %v", err)
	}
	_ = ln.Close()
	if _, err := ListenUnix("/tmp/" + strings.Repeat("d", 120) + "/s.sock"); err == nil || !strings.Contains(err.Error(), "longer") {
		t.Fatalf("long path: %v", err)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestOnlyThisUserMayConnect: the peer's user id, read from the socket, must be the server's own
// (or root). The welcome above shows it is read; here another user is turned away.
func TestOnlyThisUserMayConnect(t *testing.T) {
	ctx := context.WithValue(context.Background(), peerUIDKey{}, os.Getuid()+1)
	if os.Getuid() == 0 {
		t.Skip("running as root")
	}
	if id, ok := allowedPeer(ctx); ok || id.User != "local:"+strconv.Itoa(os.Getuid()+1) {
		t.Fatalf("another user allowed: %+v %v", id, ok)
	}
	if _, ok := allowedPeer(context.WithValue(context.Background(), peerUIDKey{}, 0)); !ok {
		t.Fatal("root refused")
	}
}

func TestPeerUIDIsReadFromTheSocket(t *testing.T) {
	path := SocketPath(t)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := net.Dial("unix", path); err == nil {
			defer c.Close()
			time.Sleep(200 * time.Millisecond)
		}
	}()
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	uid, ok := withPeerUID(context.Background(), c).Value(peerUIDKey{}).(int)
	if !ok || uid != os.Getuid() {
		t.Fatalf("peer uid = %d, %v; want %d", uid, ok, os.Getuid())
	}
}
