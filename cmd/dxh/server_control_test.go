package main

import (
	"context"
	"errors"
	"io"
	"net/http"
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
func (o *drainOwner) DrainIfNoWork() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.work != "" {
		return o.work
	}
	o.drain = manager.DrainLeaving
	return ""
}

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

// TestCallingOffOneRequestKeepsAnotherDraining: a stop waits on a turn while a restart from
// another terminal waits too; calling the restart off leaves prompts refused for the stop, and
// only calling both off lets them in again.
func TestCallingOffOneRequestKeepsAnotherDraining(t *testing.T) {
	owner := &drainOwner{work: "a session (working)"}
	sc := newServerControl(owner, nil, "/tmp/x/dxh.db", time.Minute, t.Logf)
	sc.poll = 10 * time.Millisecond
	waitFor := func(cmd string) (context.CancelFunc, chan error) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, _, err := sc.handle(ctx, backend.ControlRequest{Command: cmd}, func(backend.ControlEvent) {})
			done <- err
		}()
		return cancel, done
	}
	cancelStop, stopDone := waitFor(backend.ControlStop)
	time.Sleep(30 * time.Millisecond)
	cancelRestart, restartDone := waitFor(backend.ControlRestart)
	time.Sleep(30 * time.Millisecond)
	cancelRestart()
	if err := <-restartDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("restart called off: %v", err)
	}
	if owner.Draining() == "" {
		t.Fatal("calling off the restart let prompts in under the stop still waiting")
	}
	cancelStop()
	if err := <-stopDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("stop called off: %v", err)
	}
	if owner.Draining() != "" {
		t.Fatal("still refusing prompts with nothing waiting")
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

// TestUpgradeWaitsForTheFirstIdleMoment: asked by a newer window, the server refuses nothing
// meanwhile and leaves at its first moment with no work in flight; an older window's request is
// turned down.
func TestUpgradeWaitsForTheFirstIdleMoment(t *testing.T) {
	owner := &drainOwner{work: "a session (working)"}
	sc := newServerControl(owner, nil, "/tmp/x/dxh.db", time.Minute, t.Logf)
	sc.poll = 10 * time.Millisecond
	defer close(sc.quit)

	if _, _, err := sc.handle(context.Background(), backend.ControlRequest{Command: backend.ControlUpgrade, Version: "0.0.1"}, nil); err == nil {
		t.Fatal("agreed to leave for an older dxh")
	}
	ev, then, err := sc.handle(context.Background(), backend.ControlRequest{Command: backend.ControlUpgrade, Version: "99.0.0"}, nil)
	if err != nil || then == nil || ev.Status == nil || !strings.Contains(ev.Status.Leaving, "dxh 99.0.0") {
		t.Fatalf("upgrade: %+v, %v", ev.Status, err)
	}
	then()
	time.Sleep(50 * time.Millisecond)
	select {
	case k := <-sc.leave:
		t.Fatalf("left (%v) with work in flight", k)
	default:
	}
	if owner.Draining() != "" {
		t.Fatal("refusing prompts while waiting for an idle moment")
	}
	owner.setWork("")
	select {
	case k := <-sc.leave:
		if k != leaveUpgrade {
			t.Fatalf("left as %v", k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("never left once idle")
	}
	if owner.Draining() == "" {
		t.Fatal("left without closing the drain gate")
	}
}

// TestUpgradeLeavesItToTheWindows: a server leaving for a newer dxh lets its windows start it,
// and with no window runs the binary on disk again, so nothing is left without a server.
func TestUpgradeLeavesItToTheWindows(t *testing.T) {
	execs := make(chan []string, 1)
	old := execServer
	execServer = func(exe string, args []string) error {
		execs <- args
		return errors.New("not in a test")
	}
	t.Cleanup(func() { execServer = old })
	upgrade := backend.ControlRequest{Command: backend.ControlUpgrade, Version: "99.0.0"}

	sock, _, ret := runTestServer(t)
	c, _, err := backend.Dial(context.Background(), sock, backend.Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := backend.Control(context.Background(), sock, upgrade, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ret:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("an idle server never left for the newer dxh")
	}
	select {
	case args := <-execs:
		t.Fatalf("ran itself again (%q) with a window there to start the newer one", args)
	default:
	}
	waitUntilT(t, func() bool { _, cut := c.Reconnecting(); return cut })

	sock, _, ret = runTestServer(t)
	if _, err := backend.Control(context.Background(), sock, upgrade, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-execs:
	case <-time.After(10 * time.Second):
		t.Fatal("with no window, never ran the binary again")
	}
	<-ret
}

// TestRestartWhenIdle: `restart` for a binary updated in place (dxh update, a peer's update)
// refuses nothing and restarts at the first moment with no work in flight.
func TestRestartWhenIdle(t *testing.T) {
	owner := &drainOwner{work: "a session (working)"}
	sc := newServerControl(owner, nil, "/tmp/x/dxh.db", time.Minute, t.Logf)
	sc.poll = 10 * time.Millisecond
	defer close(sc.quit)
	ev, then, err := sc.handle(context.Background(), backend.ControlRequest{Command: backend.ControlRestart, WhenIdle: true}, nil)
	if err != nil || then == nil || ev.Status == nil || !strings.Contains(ev.Status.Leaving, "restarts") {
		t.Fatalf("restart when idle: %+v, %v", ev.Status, err)
	}
	then()
	time.Sleep(50 * time.Millisecond)
	if owner.Draining() != "" {
		t.Fatal("refusing prompts while waiting")
	}
	select {
	case k := <-sc.leave:
		t.Fatalf("left (%v) with work in flight", k)
	default:
	}
	owner.setWork("")
	select {
	case k := <-sc.leave:
		if k != leaveRestart {
			t.Fatalf("left as %v", k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("never restarted once idle")
	}
}

// TestIdleServerAnswersBeforeItLeaves: asked by a newer window or an install, a server with
// nothing going on leaves only once its answer is out, or the asker sees a dropped connection.
func TestIdleServerAnswersBeforeItLeaves(t *testing.T) {
	for _, req := range []backend.ControlRequest{
		{Command: backend.ControlUpgrade, Version: "99.0.0"},
		{Command: backend.ControlRestart, WhenIdle: true},
	} {
		sc := newServerControl(&drainOwner{}, nil, "/tmp/x/dxh.db", time.Minute, t.Logf)
		sc.poll = 5 * time.Millisecond
		t.Cleanup(func() { close(sc.quit) })
		_, then, err := sc.handle(context.Background(), req, nil)
		if err != nil || then == nil {
			t.Fatalf("%s: then set %v, %v", req.Command, then != nil, err)
		}
		time.Sleep(50 * time.Millisecond)
		select {
		case k := <-sc.leave:
			t.Fatalf("%s: left (%v) before its answer was out", req.Command, k)
		default:
		}
		then()
		select {
		case <-sc.leave:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: never left", req.Command)
		}
	}
}

// TestStatusOfAStuckServerGivesUp: a server that takes the request but never answers (stopped
// with ^Z, or wedged) doesn't hang `dxh server status`.
func TestStatusOfAStuckServerGivesUp(t *testing.T) {
	old := statusTimeout
	statusTimeout = 200 * time.Millisecond
	t.Cleanup(func() { statusTimeout = old })
	dir, err := os.MkdirTemp("/tmp", "dxst")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	db := filepath.Join(dir, "dxh.db")
	ln, err := backend.ListenUnix(serverSocketPath(db))
	if err != nil {
		t.Fatal(err)
	}
	stuck := make(chan struct{})
	hs := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stuck })}
	go func() { _ = hs.Serve(ln) }()
	t.Cleanup(func() { close(stuck); _ = hs.Close() })

	done := make(chan error, 1)
	go func() { done <- runServerControl(backend.ControlStatus, []string{"--db", db}, io.Discard, io.Discard) }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "didn't answer") {
			t.Fatalf("status of a stuck server returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("status hung on a stuck server")
	}
}

// TestAStopWinsOverAPendingRestart: an install asked the busy server to restart once idle, then
// someone ran `dxh server stop`. When the work ends the server stops: restarting in the same
// process would leave the stop waiting for a pid that never goes.
func TestAStopWinsOverAPendingRestart(t *testing.T) {
	owner := &drainOwner{work: "a session (working)"}
	sc := newServerControl(owner, nil, "/tmp/x/dxh.db", time.Minute, t.Logf)
	sc.poll = 5 * time.Millisecond
	t.Cleanup(func() { close(sc.quit) })
	sc.whenIdle(leaveRestart, "the dxh on disk")

	then := make(chan func(), 1)
	go func() {
		_, f, err := sc.handle(context.Background(), backend.ControlRequest{Command: backend.ControlStop}, func(backend.ControlEvent) {})
		if err != nil {
			t.Error(err)
		}
		then <- f
	}()
	waitUntilT(t, func() bool { return owner.Draining() == manager.DrainStopping })
	owner.setWork("")
	f := <-then
	time.Sleep(50 * time.Millisecond) // the pending restart's checks run meanwhile
	select {
	case k := <-sc.leave:
		t.Fatalf("left as %v under a stop", k)
	default:
	}
	f()
	if k := <-sc.leave; k != leaveStop {
		t.Fatalf("left as %v", k)
	}
}

// TestServerRestartCLIIsNonBlockingWhenBusy verifies `dxh server restart` (default) queues a
// when-idle restart on a busy server without entering drain mode or blocking user prompts.
func TestServerRestartCLIIsNonBlockingWhenBusy(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dxrc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	db := filepath.Join(dir, "dxh.db")

	owner := &drainOwner{work: "microset (working)"}
	sc := newServerControl(owner, nil, db, time.Minute, t.Logf)
	sc.poll = 10 * time.Millisecond
	t.Cleanup(func() { close(sc.quit) })

	srv := backend.NewServer(backend.ServerOptions{
		Open: func(backend.Hello) (backend.Backend, func(), error) {
			return nil, func() {}, nil
		},
		Control: sc.handle,
	})
	ln, err := backend.ListenUnix(serverSocketPath(db))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Shutdown(backend.ByeStopped) })

	var out strings.Builder
	if err := runServerControl(backend.ControlRestart, []string{"--db", db}, &out, &out); err != nil {
		t.Fatalf("runServerControl(restart): %v", err)
	}
	if !strings.Contains(out.String(), "Queued restart") || !strings.Contains(out.String(), "unblocked") {
		t.Fatalf("unexpected restart output: %q", out.String())
	}
	if owner.Draining() != "" {
		t.Fatalf("default dxh server restart must NOT drain or block prompts, draining=%q", owner.Draining())
	}

	// Once work finishes, the queued when-idle restart fires cleanly.
	owner.setWork("")
	select {
	case k := <-sc.leave:
		if k != leaveRestart {
			t.Fatalf("left as %v, want leaveRestart", k)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued when-idle restart never fired after work finished")
	}
}
