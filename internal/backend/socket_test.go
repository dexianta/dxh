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
	"sync"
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
	srv, released = serveAt(t, path, b)
	return path, srv, released
}

// serveAt starts a server for b on the socket at path, as a server restarting would.
func serveAt(t *testing.T, path string, b Backend) (srv *Server, released *atomic.Int32) {
	t.Helper()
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
	return srv, released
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

// openStub records the session each window says it has open.
type openStub struct {
	sockStub
	opened chan string
}

func (s openStub) SetOpenTask(id string) { s.opened <- id }

// TestSocketDisconnects: a window that closes is released. A server that goes fails the calls
// waiting on it, but the window carries on: cut off, its reads answer with what it last saw
// and its commands fail, until a server is back on the socket, when it reconnects by itself
// and tells the new server which session it has open. Only closing, or a server that refuses
// it, ends the window's connection for good.
func TestSocketDisconnects(t *testing.T) {
	b := openStub{opened: make(chan string, 8), sockStub: sockStub{q: NewUpdateQueue(), stub: stub{
		setting:    func(k string) string { return "v:" + k },
		cancelTurn: func(string) error { return nil },
		discover: func(ctx context.Context, _ core.Harness, _ discover.Options) ([]discover.Session, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}}}
	path, srv, released := serve(t, b)

	c := dial(t, path)
	if srv.Windows() != 1 {
		t.Fatalf("windows = %d", srv.Windows())
	}
	_ = c.Close()
	waitFor(t, func() bool { return released.Load() == 1 && srv.Windows() == 0 })

	c = dial(t, path)
	c.SetOpenTask("t_open")
	if id := <-b.opened; id != "t_open" {
		t.Fatalf("opened %q", id)
	}
	if got := c.Setting("theme"); got != "v:theme" {
		t.Fatalf("Setting = %q", got)
	}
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
	waitFor(t, func() bool { _, cut := c.Reconnecting(); return cut })
	select {
	case <-c.Done():
		t.Fatalf("a dropped connection ended the window: %v", c.Err())
	default:
	}
	if got := c.Setting("theme"); got != "v:theme" {
		t.Fatalf("cut off, Setting = %q: a read should answer with what the window last saw", got)
	}
	if err := c.CancelTurn("t"); !errors.Is(err, ErrReconnecting) {
		t.Fatalf("a command while cut off returned %v", err)
	}

	// A server back on the socket.
	srv2, _ := serveAt(t, path, b)
	waitFor(t, func() bool { _, cut := c.Reconnecting(); return !cut })
	select {
	case id := <-b.opened:
		if id != "t_open" {
			t.Fatalf("the new server was told %q is open", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the window never told the new server which session it has open")
	}
	if err := c.CancelTurn("t"); err != nil {
		t.Fatalf("a command after reconnecting returned %v", err)
	}
	heard := false
	for !heard {
		select {
		case u := <-c.Updates():
			heard = u.Kind == UpdateConnection && u.TaskID == ""
		case <-time.After(2 * time.Second):
			t.Fatal("the window never heard it was cut off and back")
		}
	}

	// Closing while cut off ends it, and stops the reconnecting.
	_ = srv2.Close()
	waitFor(t, func() bool { _, cut := c.Reconnecting(); return cut })
	_ = c.Close()
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		t.Fatal("Done not closed after Close")
	}
	if _, cut := c.Reconnecting(); cut {
		t.Fatal("a closed window still says it's reconnecting")
	}
}

// TestSocketRefusalEndsTheWindow: a server back on the socket that turns the window away ends
// its connection for good, saying why; trying again wouldn't help.
func TestSocketRefusalEndsTheWindow(t *testing.T) {
	b := sockStub{q: NewUpdateQueue()}
	path, srv, _ := serve(t, b)
	c := dial(t, path)
	_ = srv.Close()
	waitFor(t, func() bool { _, cut := c.Reconnecting(); return cut })
	ln, err := ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	refusing := NewServer(ServerOptions{DxhVersion: "test", Open: func(Hello) (Backend, func(), error) {
		return nil, nil, errors.New("this server is draining")
	}})
	go func() { _ = refusing.Serve(ln) }()
	t.Cleanup(func() { _ = refusing.Close() })
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a refused window kept reconnecting")
	}
	var refused *RefusedError
	if !errors.As(c.Err(), &refused) || !strings.Contains(refused.Reason, "draining") {
		t.Fatalf("Err = %v", c.Err())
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

// orderedStub is a Backend whose updates the server takes synchronously, as host.Conn's.
type orderedStub struct {
	sockStub
}

func (s orderedStub) PendingUpdates() *UpdateQueue { return s.q }

// TestCacheNeverOutlivesACommandsChange: a command that changes a setting and notifies, then
// returns. Every read after it returns must see the change: the update reaches the client, and
// drops the cached read, before the command's result does.
func TestCacheNeverOutlivesACommandsChange(t *testing.T) {
	var value atomic.Int64
	q := NewUpdateQueue()
	b := orderedStub{sockStub{q: q, stub: stub{
		setting: func(string) string { return strconv.FormatInt(value.Load(), 10) },
		cancelTurn: func(string) error {
			value.Add(1)
			q.Add(manager.Update{Kind: "settings"})
			return nil
		},
	}}}
	path, _, _ := serve(t, b)
	c := dial(t, path)
	for i := 0; i < 300; i++ {
		_ = c.Setting("k")
		if got := c.Setting("k"); got != strconv.Itoa(i) { // a hit
			t.Fatalf("round %d: cached %q", i, got)
		}
		if err := c.CancelTurn("t"); err != nil {
			t.Fatal(err)
		}
		if got, want := c.Setting("k"), strconv.Itoa(i+1); got != want {
			t.Fatalf("round %d: read after the command = %q, want %q", i, got, want)
		}
	}
	if s := c.Stats()["Setting"]; s.Hits < 300 {
		t.Fatalf("cache unused: %+v", s)
	}
}

// TestCacheKeepsOtherSessions: an update about one session drops that session's reads and
// global ones, but not another session's.
func TestCacheKeepsOtherSessions(t *testing.T) {
	rc := newReadCache()
	rc.put("snap-a", "a", nil, 0)
	rc.put("snap-b", "b", nil, 0)
	rc.put("counts", "", nil, 0)
	rc.invalidate(manager.Update{TaskID: "a", Kind: "event"})
	_, a := rc.get("snap-a")
	_, b := rc.get("snap-b")
	_, g := rc.get("counts")
	if a || !b || g {
		t.Fatalf("after an update about a: a=%v b=%v global=%v; want false true false", a, b, g)
	}
	gen := rc.generation()
	rc.invalidate(manager.Update{Kind: "settings"})
	rc.put("late", "", nil, gen) // a read sent before that update
	if _, ok := rc.get("late"); ok {
		t.Fatal("stored a read that may predate an update")
	}
	if _, ok := rc.get("snap-b"); ok {
		t.Fatal("an update about no session must drop every read")
	}
}

// TestCacheDomainInvalidationKeepsUnrelatedGlobalsHot verifies that high-frequency streaming
// events on one task never wipe unrelated catalog/chat global reads (ListParked, AllSessionMeta,
// KilledNative, PinnedFolders, ArchivedFolders, ProviderPermissions, AllLinkedNativeKeys,
// AllInterruptedWork, Draining, InstalledHarnesses) or abort their in-flight cache puts.
func TestCacheDomainInvalidationKeepsUnrelatedGlobalsHot(t *testing.T) {
	rc := newReadCache()
	keys := []string{
		"ListParked",
		"AllSessionMeta",
		"KilledNative",
		"AllLinkedNativeKeys",
		"AllInterruptedWork",
		"PinnedFolders",
		"ArchivedFolders",
		"ProviderPermissions\x00\"claude\"",
		"ProviderUsageSnapshot",
		"Draining",
		"InstalledHarnesses",
	}
	for _, k := range keys {
		rc.put(k, "", nil, rc.generationFor(k, ""))
	}
	inFlightGen := rc.generationFor("AllSessionMeta", "")
	// Streaming token on task "a" must keep every unrelated domain hot AND allow in-flight put.
	rc.invalidate(manager.Update{TaskID: "a", Kind: "event"})
	for _, k := range keys {
		if _, ok := rc.get(k); !ok {
			t.Fatalf("streaming event wrongly invalidated %q", k)
		}
	}
	rc.put("AllSessionMeta", "", nil, inFlightGen)
	if _, ok := rc.get("AllSessionMeta"); !ok {
		t.Fatal("streaming event wrongly aborted in-flight AllSessionMeta put")
	}
	// Parked update drops ONLY ListParked, leaving AllSessionMeta/PinnedFolders/etc. hot.
	rc.invalidate(manager.Update{TaskID: "pk_1", Kind: "parked"})
	if _, ok := rc.get("ListParked"); ok {
		t.Fatal("parked update must drop ListParked")
	}
	if _, ok := rc.get("AllSessionMeta"); !ok {
		t.Fatal("parked update must not drop AllSessionMeta")
	}
	// session_meta update drops ONLY AllSessionMeta, keeping KilledNative/PinnedFolders/ListParked hot.
	rc.put("ListParked", "", nil, rc.generationFor("ListParked", ""))
	rc.invalidate(manager.Update{TaskID: "", Kind: "session_meta"})
	if _, ok := rc.get("AllSessionMeta"); ok {
		t.Fatal("session_meta update must drop AllSessionMeta")
	}
	for _, kept := range []string{"KilledNative", "PinnedFolders", "ArchivedFolders", "ListParked"} {
		if _, ok := rc.get(kept); !ok {
			t.Fatalf("session_meta update must not drop %q", kept)
		}
	}
	// folders update drops ONLY PinnedFolders and ArchivedFolders.
	rc.invalidate(manager.Update{TaskID: "", Kind: "folders"})
	for _, dropped := range []string{"PinnedFolders", "ArchivedFolders"} {
		if _, ok := rc.get(dropped); ok {
			t.Fatalf("folders update must drop %q", dropped)
		}
	}
	if _, ok := rc.get("KilledNative"); !ok {
		t.Fatal("folders update must not drop KilledNative")
	}
	// Task lifecycle update drops AllSessionMeta, KilledNative, AllLinkedNativeKeys, AllInterruptedWork, PinnedFolders, ArchivedFolders, ListParked.
	rc.put("AllSessionMeta", "", nil, rc.generationFor("AllSessionMeta", ""))
	rc.put("PinnedFolders", "", nil, rc.generationFor("PinnedFolders", ""))
	rc.put("ArchivedFolders", "", nil, rc.generationFor("ArchivedFolders", ""))
	rc.invalidate(manager.Update{TaskID: "t_1", Kind: "tasks"})
	for _, dropped := range []string{"AllSessionMeta", "KilledNative", "AllLinkedNativeKeys", "AllInterruptedWork", "PinnedFolders", "ArchivedFolders", "ListParked"} {
		if _, ok := rc.get(dropped); ok {
			t.Fatalf("tasks update must drop %q", dropped)
		}
	}
	if _, ok := rc.get("ProviderPermissions\x00\"claude\""); !ok {
		t.Fatal("tasks update must not drop ProviderPermissions")
	}
}

// TestResultFollowsItsUpdates: with an update and a result both waiting, the writer always sends
// the update first.
func TestResultFollowsItsUpdates(t *testing.T) {
	for i := 0; i < 100; i++ {
		q := NewUpdateQueue()
		results := make(chan Result, 1)
		q.Add(manager.Update{TaskID: "t", Kind: "state"})
		results <- Result{ID: 1}
		ctx, cancel := context.WithCancel(context.Background())
		var got []string
		_ = writeWindow(ctx, func(f frame) error {
			got = append(got, f.Type)
			if f.Type == frameResult {
				cancel()
			}
			return nil
		}, q, results)
		cancel()
		if len(got) != 2 || got[0] != frameUpdate || got[1] != frameResult {
			t.Fatalf("frames %v; want the update before the result", got)
		}
	}
}

// TestDialStartsAServer: a window that finds nobody on the socket starts a server and attaches
// to it; a server that won't start says why.
func TestDialStartsAServer(t *testing.T) {
	path := SocketPath(t)
	b := sockStub{q: NewUpdateQueue(), stub: stub{setting: func(k string) string { return "v:" + k }}}
	var spawns atomic.Int32
	spawn := func() error {
		if spawns.Add(1) == 1 {
			go func() {
				time.Sleep(150 * time.Millisecond) // a server takes a moment to come up
				serveAt(t, path, b)
			}()
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := DialSpawning(ctx, path, Hello{DxhVersion: "test"}, spawn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if got := c.Setting("x"); got != "v:x" {
		t.Fatalf("Setting = %q", got)
	}
	if n := spawns.Load(); n < 1 || n > 2 {
		t.Fatalf("spawned %d times for one server coming up", n)
	}

	broken := errors.New("the dxh server exited: database is corrupt")
	_, _, err = DialSpawning(ctx, SocketPath(t), Hello{}, func() error { return broken })
	if !errors.Is(err, broken) {
		t.Fatalf("a server that won't start: %v", err)
	}
}

// TestWindowRestartsAGoneServer: a server that just goes (crashed, killed) is started again by
// its windows; one restarting on purpose is given a moment to come back by itself; one stopped
// on purpose ends its windows instead of being started again.
func TestWindowRestartsAGoneServer(t *testing.T) {
	b := sockStub{q: NewUpdateQueue(), stub: stub{setting: func(k string) string { return "v:" + k }}}
	path := SocketPath(t)
	srv, _ := serveAt(t, path, b)
	var spawns atomic.Int32
	var spawnServer atomic.Bool
	spawnServer.Store(true)
	var latest atomic.Pointer[Server]
	latest.Store(srv)
	spawn := func() error {
		spawns.Add(1)
		if spawnServer.Load() {
			s, _ := serveAt(t, path, b)
			latest.Store(s)
		}
		return nil
	}
	c, _, err := DialSpawning(context.Background(), path, Hello{DxhVersion: "test"}, spawn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	reconnectedTo := func(was string) {
		t.Helper()
		waitFor(t, func() bool {
			w, _ := c.Welcome()
			_, cut := c.Reconnecting()
			return !cut && w.ServerID != was
		})
	}

	// Gone without a word: the window starts one.
	w, _ := c.Welcome()
	_ = latest.Load().Close()
	reconnectedTo(w.ServerID)
	if spawns.Load() != 1 {
		t.Fatalf("spawned %d times", spawns.Load())
	}

	// Restarting: back by itself within the grace, so the window starts nothing.
	w, _ = c.Welcome()
	_ = latest.Load().Shutdown(ByeRestarting)
	time.Sleep(300 * time.Millisecond)
	s, _ := serveAt(t, path, b)
	latest.Store(s)
	reconnectedTo(w.ServerID)
	if spawns.Load() != 1 {
		t.Fatalf("a restarting server wasn't given its moment: spawned %d times", spawns.Load())
	}

	// Stopped: the window ends, saying so, and starts nothing.
	spawnServer.Store(false)
	_ = latest.Load().Shutdown(ByeStopped)
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a stopped server's window kept going")
	}
	if !errors.Is(c.Err(), ErrServerStopped) {
		t.Fatalf("Err = %v", c.Err())
	}
	time.Sleep(1200 * time.Millisecond)
	if spawns.Load() != 1 {
		t.Fatalf("a stopped server was started again: spawned %d times", spawns.Load())
	}
}

// TestServerClosesOnlyWhenIdle: CloseIfIdle leaves a server with a window alone, and one whose
// owner turns out busy; a window that comes while the server checks is held off and, the server
// gone, starts the next one.
func TestServerClosesOnlyWhenIdle(t *testing.T) {
	b := sockStub{q: NewUpdateQueue(), stub: stub{setting: func(k string) string { return "v:" + k }}}
	path := SocketPath(t)
	srv, _ := serveAt(t, path, b)
	never := func() bool { t.Fatal("idle asked with a window attached"); return false }

	c, _, err := Dial(context.Background(), path, Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if srv.CloseIfIdle(never) {
		t.Fatal("closed with a window attached")
	}
	_ = c.Close()
	waitFor(t, func() bool { return srv.Windows() == 0 })

	if srv.CloseIfIdle(func() bool { return false }) {
		t.Fatal("closed with the owner busy")
	}
	c, _, err = Dial(context.Background(), path, Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatalf("a server that stayed doesn't take windows: %v", err)
	}
	_ = c.Close()
	waitFor(t, func() bool { return srv.Windows() == 0 })

	// A window arriving while the owner is asked is held off, then starts the next server.
	var next atomic.Pointer[Server]
	spawn := func() error {
		if next.Load() == nil {
			s, _ := serveAt(t, path, b)
			next.Store(s)
		}
		return nil
	}
	dialed := make(chan error, 1)
	closed := srv.CloseIfIdle(func() bool {
		go func() {
			c, _, err := DialSpawning(context.Background(), path, Hello{DxhVersion: "test"}, spawn)
			if err == nil {
				t.Cleanup(func() { _ = c.Close() })
			}
			dialed <- err
		}()
		time.Sleep(200 * time.Millisecond) // the window's first tries hit this server, held off
		return true
	})
	if !closed {
		t.Fatal("an idle server didn't close")
	}
	select {
	case err := <-dialed:
		if err != nil {
			t.Fatalf("the window held off didn't get through: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the window held off never got through")
	}
	if next.Load() == nil || next.Load().Windows() != 1 {
		t.Fatal("the window held off didn't reach the next server")
	}
}

// serveVersion is serveAt for a server of dxh version v that answers control requests with
// control (nil: none).
func serveVersion(t *testing.T, path, v string, b Backend, control ControlFunc) *Server {
	t.Helper()
	ln, err := ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerOptions{
		DxhVersion: v,
		Open:       func(Hello) (Backend, func(), error) { return b, func() {}, nil },
		Logf:       t.Logf,
		Control:    control,
	})
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

// TestNewerWindowAsksItsServerToLeave: a window newer than its server asks it, once, to leave for
// the newer dxh, and starts that one itself the moment the server goes; a window as old as the
// server gives the newer one its moment instead. Nobody asks a server as new or newer.
func TestNewerWindowAsksItsServerToLeave(t *testing.T) {
	b := sockStub{q: NewUpdateQueue(), stub: stub{setting: func(k string) string { return "v:" + k }}}
	path := SocketPath(t)
	var mu sync.Mutex
	var asked []string
	control := func(_ context.Context, req ControlRequest, _ func(ControlEvent)) (ControlEvent, func(), error) {
		if req.Command == ControlUpgrade {
			mu.Lock()
			asked = append(asked, req.Version)
			mu.Unlock()
		}
		return ControlEvent{Status: &ServerStatus{}}, nil, nil
	}
	askedSoFar := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), asked...)
	}
	old := serveVersion(t, path, "0.2.0", b, control)

	var spawnedAt atomic.Int64
	newSpawn := func() error {
		if spawnedAt.CompareAndSwap(0, time.Now().UnixNano()) {
			serveVersion(t, path, "0.3.0", b, control)
		}
		return nil
	}
	newer, _, err := DialSpawning(context.Background(), path, Hello{DxhVersion: "0.3.0"}, newSpawn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = newer.Close() })
	var otherSpawns atomic.Int32
	same, _, err := DialSpawning(context.Background(), path, Hello{DxhVersion: "0.2.0"}, func() error { otherSpawns.Add(1); return nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = same.Close() })

	waitFor(t, func() bool { _, w := newer.UpgradeWaiting(); return w })
	if v, _ := newer.UpgradeWaiting(); v != "0.2.0" {
		t.Fatalf("waiting on server %q", v)
	}
	for heard := false; !heard; {
		select {
		case u := <-newer.Updates():
			heard = u.Kind == UpdateUpgrade
		case <-time.After(5 * time.Second):
			t.Fatal("the window never heard its server agreed")
		}
	}
	if got := askedSoFar(); len(got) != 1 || got[0] != "0.3.0" {
		t.Fatalf("asked %q", got)
	}
	if _, w := same.UpgradeWaiting(); w {
		t.Fatal("a window as old as its server is waiting on an upgrade")
	}

	left := time.Now()
	_ = old.Shutdown(ByeUpgrading)
	waitFor(t, func() bool {
		w, _ := newer.Welcome()
		_, cut := newer.Reconnecting()
		return !cut && w.DxhVersion == "0.3.0"
	})
	if took := time.Duration(spawnedAt.Load() - left.UnixNano()); took >= restartGrace {
		t.Fatalf("the window that asked took %v to start the newer server, as long as the grace", took)
	}
	if _, w := newer.UpgradeWaiting(); w {
		t.Fatal("still waiting after reaching the newer server")
	}
	waitFor(t, func() bool {
		w, _ := same.Welcome()
		_, cut := same.Reconnecting()
		return !cut && w.DxhVersion == "0.3.0"
	})
	if n := otherSpawns.Load(); n != 0 {
		t.Fatalf("the older window started %d servers instead of waiting for the newer one", n)
	}
	time.Sleep(200 * time.Millisecond)
	if got := askedSoFar(); len(got) != 1 {
		t.Fatalf("asked again: %q", got)
	}
}

// TestNewerWindowStartsTheServerAnIdleOneLeftFor: an idle server leaves the moment it agrees,
// before the window has read the answer; the window that asked still starts the newer server at
// once, and an older window doesn't get there first.
func TestNewerWindowStartsTheServerAnIdleOneLeftFor(t *testing.T) {
	b := sockStub{q: NewUpdateQueue(), stub: stub{setting: func(k string) string { return "v:" + k }}}
	path := SocketPath(t)
	var old *Server
	var leftAt atomic.Int64
	control := func(_ context.Context, req ControlRequest, _ func(ControlEvent)) (ControlEvent, func(), error) {
		if req.Command != ControlUpgrade {
			return ControlEvent{Status: &ServerStatus{}}, nil, nil
		}
		// Gone before the window reads the answer, as happened between two processes: the
		// window learns it was heard only from having asked.
		leftAt.Store(time.Now().UnixNano())
		_ = old.Shutdown(ByeUpgrading)
		return ControlEvent{Status: &ServerStatus{}}, nil, nil
	}
	old = serveVersion(t, path, "0.2.0", b, control)
	var spawnedAt atomic.Int64
	var oldWon atomic.Bool
	same, _, err := DialSpawning(context.Background(), path, Hello{DxhVersion: "0.2.0"}, func() error {
		if spawnedAt.CompareAndSwap(0, time.Now().UnixNano()) {
			oldWon.Store(true)
			serveVersion(t, path, "0.2.0", b, nil)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = same.Close() })
	newer, _, err := DialSpawning(context.Background(), path, Hello{DxhVersion: "0.3.0"}, func() error {
		if spawnedAt.CompareAndSwap(0, time.Now().UnixNano()) {
			serveVersion(t, path, "0.3.0", b, nil)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = newer.Close() })

	waitFor(t, func() bool {
		w, _ := newer.Welcome()
		_, cut := newer.Reconnecting()
		return !cut && leftAt.Load() != 0 && w.ServerID != ""
	})
	if oldWon.Load() {
		t.Fatal("the older window's server won")
	}
	if took := time.Duration(spawnedAt.Load() - leftAt.Load()); took >= restartGrace {
		t.Fatalf("the window that asked took %v to start the newer server", took)
	}
	waitFor(t, func() bool {
		w, _ := same.Welcome()
		_, cut := same.Reconnecting()
		return !cut && w.DxhVersion == "0.3.0"
	})
}

// TestAPeerTheOSCantNameIsRefused: on an OS that says who is on the other end of the socket, a
// connection it can't say that for is turned away, not taken for the server's own user.
func TestAPeerTheOSCantNameIsRefused(t *testing.T) {
	if !peerCredsKnown {
		t.Skip("this OS doesn't name socket peers")
	}
	path := SocketPath(t)
	ln, err := ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close() // the lookup on a closed socket fails
	if id, ok := allowedPeer(withPeerUID(context.Background(), c)); ok {
		t.Fatalf("let in %s, whom the OS didn't name", id.User)
	}
}
