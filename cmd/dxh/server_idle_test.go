package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
)

// fakeOwner stands in for the host: busy until told otherwise, and counting drains.
type fakeOwner struct {
	mu      sync.Mutex
	busy    string
	drains  int
	lastMin string // what DrainIfIdle finds at the last moment, if anything
}

func (o *fakeOwner) BusyReason() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.busy
}

func (o *fakeOwner) DrainIfIdle() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.busy != "" {
		return o.busy
	}
	if o.lastMin != "" {
		why := o.lastMin
		o.lastMin = ""
		return why
	}
	o.drains++
	return ""
}

func (o *fakeOwner) set(f func(o *fakeOwner)) {
	o.mu.Lock()
	f(o)
	o.mu.Unlock()
}

func idleTestServer(t *testing.T) (*backend.Server, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "dxi")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	ln, err := backend.ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	srv := backend.NewServer(backend.ServerOptions{
		DxhVersion: "test",
		Open: func(backend.Hello) (backend.Backend, func(), error) {
			return idleBackend{}, func() {}, nil
		},
	})
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return srv, path
}

// idleBackend is a window's Backend that answers nothing and sends no updates; the test only
// connects.
type idleBackend struct{ backend.Backend }

func (idleBackend) Updates() <-chan manager.Update { return nil }

// TestServerLeavesWhenIdle: the server exits once it has had no window and nothing going on for
// the idle time, and not while either lasts; something turning up at the last moment starts
// the wait over; 0 never exits.
func TestServerLeavesWhenIdle(t *testing.T) {
	const idleAfter = 300 * time.Millisecond
	srv, path := idleTestServer(t)
	owner := &fakeOwner{busy: "a session (working)"}
	stop := make(chan struct{})
	defer close(stop)
	idle := idleExit(srv, owner, idleAfter, stop)
	gone := func(within time.Duration) bool {
		select {
		case <-idle:
			return true
		case <-time.After(within):
			return false
		}
	}

	if gone(3 * idleAfter) {
		t.Fatal("left with work going on")
	}
	owner.set(func(o *fakeOwner) { o.busy = "" })
	c, _, err := backend.Dial(context.Background(), path, backend.Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if gone(3 * idleAfter) {
		t.Fatal("left with a window attached")
	}
	_ = c.Close()
	owner.set(func(o *fakeOwner) { o.lastMin = "a dxh command in progress" })
	start := time.Now()
	if !gone(10 * idleAfter) {
		t.Fatal("never left when idle")
	}
	// Twice the idle time, not once: the wait starts at the last tick that saw the window, up to
	// a tick before start, so measure against one and a half.
	if waited := time.Since(start); waited < idleAfter*3/2 {
		t.Fatalf("left %v after the last window, without waiting again after the last-moment work", waited)
	}
	owner.mu.Lock()
	drains := owner.drains
	owner.mu.Unlock()
	if drains != 1 {
		t.Fatalf("drained %d times", drains)
	}
	if _, _, err := backend.Dial(context.Background(), path, backend.Hello{}); err == nil {
		t.Fatal("still takes windows after leaving")
	}

	srv2, _ := idleTestServer(t)
	if never := idleExit(srv2, &fakeOwner{}, 0, stop); func() bool {
		select {
		case <-never:
			return true
		case <-time.After(200 * time.Millisecond):
			return false
		}
	}() {
		t.Fatal("left with idle time 0")
	}
}

func TestServerIdleSetting(t *testing.T) {
	for in, want := range map[string]time.Duration{"": defaultServerIdle, "0": 0, "30m": 30 * time.Minute, " 1h ": time.Hour} {
		got, err := serverIdleFrom(in)
		if err != nil || got != want {
			t.Errorf("serverIdleFrom(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"soon", "-5m", "10"} {
		if _, err := serverIdleFrom(bad); err == nil {
			t.Errorf("serverIdleFrom(%q) accepted", bad)
		}
	}
}

// TestScheduledJobsKeepTheServerUp: a server with a scheduled job on doesn't leave when idle, as
// the job would never run; a stop, restart or upgrade doesn't wait for its next time; and with
// the job off the server leaves as ever.
func TestScheduledJobsKeepTheServerUp(t *testing.T) {
	const idleAfter = 100 * time.Millisecond
	dir, err := os.MkdirTemp("/tmp", "dxhc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	h, err := host.Open(host.Options{DBPath: filepath.Join(dir, "dxh.db"), Isolated: true, OwnsLock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	h.StartOwnerWork()
	schedule, harness, prompt := "@yearly", core.HarnessClaude, "happy new year"
	job, err := h.Mgr.CronCreate(core.CronJobInput{Schedule: &schedule, Harness: &harness, Prompt: &prompt, Cwd: &dir})
	if err != nil {
		t.Fatal(err)
	}

	srv, _ := idleTestServer(t)
	stop := make(chan struct{})
	defer close(stop)
	idle := idleExit(srv, h, idleAfter, stop)
	select {
	case <-idle:
		t.Fatal("left with a scheduled job on")
	case <-time.After(5 * idleAfter):
	}

	for _, cmd := range []string{backend.ControlStop, backend.ControlRestart} {
		sc := newServerControl(h, nil, h.DBPath, idleAfter, t.Logf)
		if st := sc.status(); st.Work != "" || !strings.Contains(st.StaysUp, "scheduled job") {
			t.Fatalf("status: %+v", st)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, then, err := sc.handle(ctx, backend.ControlRequest{Command: cmd}, func(ev backend.ControlEvent) {
			t.Errorf("%s waits for %q", cmd, ev.Waiting)
		})
		cancel()
		if err != nil || then == nil {
			t.Fatalf("%s hung on a scheduled job: %v", cmd, err)
		}
		h.Undrain()
	}
	if why := h.DrainIfNoWork(); why != "" {
		t.Fatalf("an upgrade waits for %q", why)
	}
	h.Undrain()

	if _, err := h.Mgr.CronSetEnabled(job.ID, false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-idle:
	case <-time.After(20 * idleAfter):
		t.Fatal("never left with the job off")
	}
}
