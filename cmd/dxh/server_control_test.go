package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/manager"
)

// drainOwner stands in for the host in control tests.
type drainOwner struct {
	mu    sync.Mutex
	work  string
	drain string
}

func (o *drainOwner) WorkReason() string { o.mu.Lock(); defer o.mu.Unlock(); return o.work }
func (o *drainOwner) BusyReason() string { return o.WorkReason() }
func (o *drainOwner) Drain(why string)   { o.mu.Lock(); o.drain = why; o.mu.Unlock() }
func (o *drainOwner) Undrain()           { o.Drain("") }
func (o *drainOwner) Draining() string   { o.mu.Lock(); defer o.mu.Unlock(); return o.drain }
func (o *drainOwner) setWork(w string)   { o.mu.Lock(); o.work = w; o.mu.Unlock() }

// TestStopWaitsForTheWork: a stop refuses new prompts at once, says what it waits for, and asks
// the server to leave only after its answer is out; called off, it lets prompts in again;
// --now doesn't wait.
func TestStopWaitsForTheWork(t *testing.T) {
	owner := &drainOwner{work: "a session (working)"}
	sc := newServerControl(owner, nil, "/tmp/x/dxh.db", time.Minute, t.Logf)
	sc.poll = 10 * time.Millisecond

	var waits []string
	var mu sync.Mutex
	type answer struct {
		then func()
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		_, then, err := sc.handle(context.Background(), backend.ControlRequest{Command: backend.ControlStop}, func(ev backend.ControlEvent) {
			mu.Lock()
			waits = append(waits, ev.Waiting)
			mu.Unlock()
		})
		done <- answer{then, err}
	}()
	time.Sleep(50 * time.Millisecond)
	if owner.Draining() != manager.DrainStopping {
		t.Fatalf("not refusing prompts while it waits: %q", owner.Draining())
	}
	select {
	case <-done:
		t.Fatal("stopped with work in flight")
	default:
	}
	owner.setWork("")
	a := <-done
	if a.err != nil {
		t.Fatal(a.err)
	}
	select {
	case k := <-sc.leave:
		t.Fatalf("asked to leave (%v) before its answer was out", k)
	default:
	}
	a.then()
	if k := <-sc.leave; k != leaveStop {
		t.Fatalf("left as %v", k)
	}
	mu.Lock()
	if !slices.Equal(waits, []string{"a session (working)"}) {
		t.Fatalf("said it waits for %q", waits)
	}
	mu.Unlock()

	// Called off: prompts come in again, and it doesn't leave.
	owner.setWork("a session (working)")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	if _, _, err := sc.handle(ctx, backend.ControlRequest{Command: backend.ControlRestart}, func(backend.ControlEvent) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("called off: %v", err)
	}
	if owner.Draining() != "" {
		t.Fatal("still refusing prompts after the restart was called off")
	}

	// --now: no waiting.
	_, then, err := sc.handle(context.Background(), backend.ControlRequest{Command: backend.ControlRestart, Now: true}, nil)
	if err != nil || owner.Draining() != "" {
		t.Fatalf("restart --now: %v, draining %q", err, owner.Draining())
	}
	then()
	if k := <-sc.leave; k != leaveRestartNow {
		t.Fatalf("left as %v", k)
	}
}

func TestServerArgsDropTheReadyFd(t *testing.T) {
	got := serverArgs(true, "/tmp/x/dxh.db", "5m")
	want := []string{"_server", "--spawned", "--db", "/tmp/x/dxh.db", "--idle", "5m"}
	if !slices.Equal(got, want) {
		t.Fatalf("serverArgs = %q", got)
	}
	if got := serverArgs(false, "", ""); !slices.Equal(got, []string{"_server"}) {
		t.Fatalf("serverArgs = %q", got)
	}
}

// runTestServer runs a whole server in this process on a temporary database, returning its
// socket, its database and a channel with what runSessionServer returned.
func runTestServer(t *testing.T) (sock, db string, ret <-chan error) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "dxsc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	db = filepath.Join(dir, "dxh.db")
	sock = serverSocketPath(db)
	out := make(chan error, 1)
	go func() { out <- runSessionServer([]string{"--db", db, "--idle", "0"}, testWriter{t}) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := backend.Control(context.Background(), sock, backend.ControlRequest{Command: backend.ControlStatus}, nil); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server never came up")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return sock, db, out
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// TestServerStopEndsItsWindows: `stop` on an idle server ends its windows, which start nothing,
// and the server returns with its lock free.
func TestServerStopEndsItsWindows(t *testing.T) {
	sock, db, ret := runTestServer(t)
	c, _, err := backend.Dial(context.Background(), sock, backend.Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	ev, err := backend.Control(context.Background(), sock, backend.ControlRequest{Command: backend.ControlStop}, nil)
	if err != nil || ev.Status == nil || ev.Status.Windows != 1 {
		t.Fatalf("stop: %+v, %v", ev, err)
	}
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the window outlived its stopped server")
	}
	if !errors.Is(c.Err(), backend.ErrServerStopped) {
		t.Fatalf("window ended with %v", c.Err())
	}
	if err := <-ret; err != nil {
		t.Fatal(err)
	}
	release, sole, _, _ := acquireServerLock(db)
	release()
	if !sole {
		t.Fatal("the lock is still held after the server returned")
	}
}

// TestServerRestartRunsItselfAgain: `restart` tells windows it is restarting, closes everything
// and frees the lock before running the binary again, with its arguments minus --ready-fd.
func TestServerRestartRunsItselfAgain(t *testing.T) {
	type execCall struct {
		exe      string
		args     []string
		lockFree bool
		sockGone bool
	}
	calls := make(chan execCall, 1)
	var db, sock string
	old := execServer
	execServer = func(exe string, args []string) error {
		release, sole, _, _ := acquireServerLock(db)
		release()
		_, statErr := os.Stat(sock)
		calls <- execCall{exe, args, sole, errors.Is(statErr, os.ErrNotExist)}
		return errors.New("not in a test")
	}
	t.Cleanup(func() { execServer = old })

	var ret <-chan error
	sock, db, ret = runTestServer(t)
	c, _, err := backend.Dial(context.Background(), sock, backend.Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := backend.Control(context.Background(), sock, backend.ControlRequest{Command: backend.ControlRestart}, nil); err != nil {
		t.Fatal(err)
	}
	var call execCall
	select {
	case call = <-calls:
	case <-time.After(10 * time.Second):
		t.Fatal("never ran itself again")
	}
	if !call.lockFree || !call.sockGone {
		t.Fatalf("ran itself again before letting go: lock free %v, socket gone %v", call.lockFree, call.sockGone)
	}
	if want := []string{"_server", "--db", db, "--idle", "0"}; !slices.Equal(call.args, want) {
		t.Fatalf("ran itself again with %q, want %q", call.args, want)
	}
	if err := <-ret; err == nil || !strings.Contains(err.Error(), "not in a test") {
		t.Fatalf("a failed exec returned %v", err)
	}
	// The window was told the server is restarting: it waits to reconnect rather than ending.
	waitUntilT(t, func() bool { _, cut := c.Reconnecting(); return cut })
	select {
	case <-c.Done():
		t.Fatalf("a restarting server's window ended: %v", c.Err())
	default:
	}
}

func waitUntilT(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
