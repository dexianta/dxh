package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// streamAdapter is a harness that emits whatever the test sends it.
type streamAdapter struct{ events chan core.Event }

func (s *streamAdapter) Harness() core.Harness { return core.HarnessClaude }
func (s *streamAdapter) Start(context.Context, adapter.StartOptions) (string, error) {
	return "native-1", nil
}
func (s *streamAdapter) Resume(context.Context, string, adapter.StartOptions) error { return nil }
func (s *streamAdapter) Prompt(context.Context, string) error                     { return nil }
func (s *streamAdapter) Cancel(context.Context) error                             { return nil }
func (s *streamAdapter) Respond(context.Context, core.InputDecision) error        { return nil }
func (s *streamAdapter) Events() <-chan core.Event                                { return s.events }
func (s *streamAdapter) Close() error                                             { return nil }

// attachWindow serves a remote window's connection to l on a fresh socket and dials it.
func attachWindow(t *testing.T, l *Local) *backend.Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "dxh") // short: t.TempDir paths overflow a socket path on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	ln, err := backend.ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	srv := backend.NewServer(backend.ServerOptions{DxhVersion: "test", Open: func(backend.Hello) (backend.Backend, func(), error) {
		c := l.ConnectRemote()
		return c, c.Close, nil
	}})
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	c, _, err := backend.Dial(context.Background(), path, backend.Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// TestSocketWindowFollowsAStreamingSession: a window attached over the socket reads a session
// that streams a long message, thinks, and runs a tool between its reads, and every read
// matches the server's, while what crosses the socket per delta stays about the size of the
// delta rather than of the message.
func TestSocketWindowFollowsAStreamingSession(t *testing.T) {
	mgr := newTestManager(t)
	ad := &streamAdapter{events: make(chan core.Event, 64)}
	mgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return ad, nil })
	dir := t.TempDir()
	task, err := mgr.CreateTask("streaming", core.HarnessClaude, dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if _, err := mgr.CreateTask(fmt.Sprintf("idle %d", i), core.HarnessClaude, dir); err != nil {
			t.Fatal(err)
		}
	}
	l := Wrap(mgr, WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	c := attachWindow(t, l)
	var staleMu sync.Mutex
	var stale []string
	c.VerifyCache(func(method, detail string) {
		staleMu.Lock()
		stale = append(stale, method+": "+detail)
		staleMu.Unlock()
	})
	updates := c.Updates()
	if err := c.SendPrompt(task.ID, "write a long answer"); err != nil {
		t.Fatal(err)
	}

	same := func(what string, a, b any) bool {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		return string(x) == string(y)
	}
	// check reads everything a window reads and compares it with the server, giving changes
	// still on their way a moment to land.
	check := func(step string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			snap, _ := c.Snapshot(task.ID)
			meta, _ := c.SnapshotMeta(task.ID)
			list := c.SortedSnapshots()
			wantSnap, _ := mgr.Snapshot(task.ID)
			wantMeta, _ := mgr.SnapshotMeta(task.ID)
			wantList := mgr.SortedSnapshots()
			if same("snapshot", snap, wantSnap) && same("meta", meta, wantMeta) && same("list", list, wantList) {
				return
			}
			if time.Now().After(deadline) {
				for _, d := range []struct {
					what string
					a, b any
				}{{"Snapshot", snap, wantSnap}, {"SnapshotMeta", meta, wantMeta}, {"SortedSnapshots", list, wantList}} {
					if !same(d.what, d.a, d.b) {
						x, _ := json.Marshal(d.a)
						y, _ := json.Marshal(d.b)
						i := 0
						for i < len(x) && i < len(y) && x[i] == y[i] {
							i++
						}
						t.Errorf("%s differs at byte %d:\n window …%s…\n server …%s…", d.what, i, x[max(0, i-100):min(len(x), i+100)], y[max(0, i-100):min(len(y), i+100)])
					}
				}
				t.Fatalf("%s: the window's reads differ from the server's", step)
			}
			select {
			case <-updates:
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	waitFor := func(step string, cond func(manager.TaskSnapshot) bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			if s, _ := mgr.Snapshot(task.ID); cond(s) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: the server never got there", step)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}

	check("before the turn streams")
	delta := strings.Repeat("streamed text ", 15) // 210 bytes
	before := c.Stats()["TimelineSince"]
	const deltas = 60
	for i := 0; i < deltas; i++ {
		switch {
		case i == 20:
			ad.events <- core.Event{Harness: core.HarnessClaude, Type: core.EventThinkDelta, Text: "considering the next part"}
		case i == 30:
			ad.events <- core.Event{Harness: core.HarnessClaude, Type: core.EventToolActivity, ToolID: "t1", ToolName: "read_file", ToolInfo: "main.go", ToolState: core.ToolRunning}
		case i == 35:
			ad.events <- core.Event{Harness: core.HarnessClaude, Type: core.EventToolActivity, ToolID: "t1", ToolName: "read_file", ToolInfo: "main.go", ToolState: core.ToolCompleted}
		}
		ad.events <- core.Event{Harness: core.HarnessClaude, Type: core.EventTextDelta, Text: fmt.Sprintf("%02d %s", i, delta)}
		want := fmt.Sprintf("%02d %s", i, delta)
		waitFor(fmt.Sprintf("delta %d", i), func(s manager.TaskSnapshot) bool {
			for _, it := range s.Timeline {
				if it.Kind == "assistant" && strings.HasSuffix(it.Text, want) {
					return true
				}
			}
			return false
		})
		check(fmt.Sprintf("after delta %d", i))
	}
	after := c.Stats()["TimelineSince"]

	full, _ := mgr.Snapshot(task.ID)
	fullBytes, _ := json.Marshal(full)
	fetches := after.Calls - after.Hits - (before.Calls - before.Hits)
	if fetches == 0 {
		t.Fatal("the window never patched the session")
	}
	perFetch := (after.Bytes - before.Bytes) / fetches
	if perFetch > 4*len(delta)+3000 || perFetch*4 > len(fullBytes) {
		t.Fatalf("%d bytes per patch over %d patches for %d-byte deltas; the whole session is %d bytes", perFetch, fetches, len(delta), len(fullBytes))
	}
	ad.events <- core.Event{Harness: core.HarnessClaude, Type: core.EventTurnDone, Timestamp: time.Now()}
	waitFor("turn done", func(s manager.TaskSnapshot) bool { return s.Task.State != core.StateRunning })
	check("after the turn")

	staleMu.Lock()
	defer staleMu.Unlock()
	for _, s := range stale {
		t.Error("stale read: " + s)
	}
	t.Logf("%d patches, %d bytes each on average; the whole session is %d bytes", fetches, perFetch, len(fullBytes))
}
