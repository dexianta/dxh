package manager

import (
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// gcFixture is a manager on an in-memory store whose claude sessions run on fake adapters
// that answer each prompt with one finished turn.
type gcFixture struct {
	t     *testing.T
	st    *store.Store
	mgr   *Manager
	mu    sync.Mutex
	fakes []*fakeAdapter
}

func newGCFixture(t *testing.T) *gcFixture {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	t.Cleanup(mgr.Close)
	f := &gcFixture{t: t, st: st, mgr: mgr}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fa := newFakeAdapter(h, func(fa *fakeAdapter, text string) {
			fa.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			fa.events <- core.Event{Type: core.EventTurnDone}
		}, nil)
		f.mu.Lock()
		f.fakes = append(f.fakes, fa)
		f.mu.Unlock()
		return fa, nil
	})
	return f
}

// task creates a session; a non-empty parent makes it a sub-agent of that task.
func (f *gcFixture) task(parent, name string) string {
	f.t.Helper()
	task, err := f.mgr.createTaskInternal(parent, name, core.HarnessClaude, f.t.TempDir(), "", "", "")
	if err != nil {
		f.t.Fatalf("create %s: %v", name, err)
	}
	return task.ID
}

// setActivity pins a task's clocks: its row's UpdatedAt and (when set) one message at msgAt.
func (f *gcFixture) setActivity(id string, updatedAt, msgAt time.Time) {
	f.mgr.mu.Lock()
	defer f.mgr.mu.Unlock()
	mt := f.mgr.tasks[id]
	mt.task.UpdatedAt = updatedAt
	mt.lastLocalTurnAt, mt.lastAdapterEventAt, mt.lastFileMod = time.Time{}, time.Time{}, time.Time{}
	mt.timeline = nil
	if !msgAt.IsZero() {
		mt.timeline = []TimelineItem{{Kind: "assistant", Text: "done", Timestamp: msgAt}}
	}
}

func (f *gcFixture) idleSince(id string, at time.Time) { f.setActivity(id, at, at) }

func (f *gcFixture) with(id string, fn func(mt *managedTask)) {
	f.mgr.mu.Lock()
	defer f.mgr.mu.Unlock()
	fn(f.mgr.tasks[id])
}

func (f *gcFixture) present(id string) bool {
	_, ok := f.mgr.Snapshot(id)
	return ok
}

var gcNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// TestSubagentGCArchivesIdleSubagent: a sub-agent idle for more than 24h is killed & archived
// like the Catalog's x: its idle harness process stops, it leaves the session list and its
// native session stays out of discovery, and the TUI gets one notice. Its parent, a regular
// session just as old, is never touched.
func TestSubagentGCArchivesIdleSubagent(t *testing.T) {
	f := newGCFixture(t)
	parent := f.task("", "lead")
	child := f.task(parent, "helper")
	if err := f.mgr.SendPrompt(child, "check the build"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := f.mgr.Snapshot(child)
		return s.Live && s.NativeID != "" && s.Task.State == core.StateIdle
	})
	snap, _ := f.mgr.Snapshot(child)
	old := gcNow.Add(-25 * time.Hour)
	f.idleSince(parent, old)
	f.idleSince(child, old)

	if n := f.mgr.SweepIdleSubagents(gcNow); n != 1 {
		t.Fatalf("expected 1 sub-agent archived, got %d", n)
	}
	if f.present(child) {
		t.Fatalf("archived sub-agent still listed")
	}
	for _, s := range f.mgr.SortedSnapshots() {
		if s.Task.ID == child {
			t.Fatalf("archived sub-agent still in the Catalog's snapshots")
		}
	}
	if !f.present(parent) {
		t.Fatalf("a regular session must never be swept")
	}
	row, err := f.st.GetTask(child)
	if err != nil || row == nil || !row.Archived {
		t.Fatalf("expected the sub-agent archived in the store, got %+v (%v)", row, err)
	}
	if !f.mgr.IsKilledNative(core.HarnessClaude, snap.NativeID, old) {
		t.Fatalf("expected the archived sub-agent's native session hidden from discovery")
	}
	waitUntil(t, 2*time.Second, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		fa := f.fakes[len(f.fakes)-1]
		fa.mu.Lock()
		defer fa.mu.Unlock()
		return fa.closed
	})
	if n, h := f.mgr.TakeSubagentGCNotice(); n != 1 || h != 24 {
		t.Fatalf("expected a notice for 1 sub-agent at 24h, got %d at %dh", n, h)
	}
	if n, _ := f.mgr.TakeSubagentGCNotice(); n != 0 {
		t.Fatalf("the notice should be shown once, got %d again", n)
	}
	if n := f.mgr.SweepIdleSubagents(gcNow); n != 0 {
		t.Fatalf("a second sweep found %d more", n)
	}
}

// TestSubagentGCWindowEdges: "more than 24h" on either side, and last activity is the newest
// of the last message and the task's own update, whichever is newer.
func TestSubagentGCWindowEdges(t *testing.T) {
	f := newGCFixture(t)
	parent := f.task("", "lead")
	young := f.task(parent, "young")
	old := f.task(parent, "old")
	freshMsg := f.task(parent, "fresh-message")
	freshRow := f.task(parent, "fresh-row")
	f.idleSince(young, gcNow.Add(-24*time.Hour+time.Minute))
	f.idleSince(old, gcNow.Add(-24*time.Hour-time.Minute))
	f.setActivity(freshMsg, gcNow.Add(-72*time.Hour), gcNow.Add(-time.Hour))
	f.setActivity(freshRow, gcNow.Add(-time.Hour), gcNow.Add(-72*time.Hour))

	if n := f.mgr.SweepIdleSubagents(gcNow); n != 1 {
		t.Fatalf("expected only the old sub-agent archived, got %d", n)
	}
	if f.present(old) {
		t.Fatalf("sub-agent idle for 24h01m should be archived")
	}
	for name, id := range map[string]string{"young": young, "fresh-message": freshMsg, "fresh-row": freshRow} {
		if !f.present(id) {
			t.Fatalf("%s sub-agent was archived inside the window", name)
		}
	}
}

// TestSubagentGCKeepsBusyPinnedAndOpen: however old, a sub-agent that is working, waits on
// the user, has background work or stopped work to pick up, is pinned, or is open in the TUI
// stays.
func TestSubagentGCKeepsBusyPinnedAndOpen(t *testing.T) {
	f := newGCFixture(t)
	parent := f.task("", "lead")
	old := gcNow.Add(-48 * time.Hour)
	cases := map[string]func(id string){
		"working": func(id string) { f.with(id, func(mt *managedTask) { mt.task.State = core.StateRunning }) },
		"needs input": func(id string) {
			f.with(id, func(mt *managedTask) { mt.task.State = core.StateNeedsInput })
		},
		"pending approval": func(id string) {
			f.with(id, func(mt *managedTask) {
				mt.pendingInput = &core.InputRequest{ID: "q1", Kind: core.InputKindQuestion, Title: "Which one?"}
			})
		},
		"background task": func(id string) {
			f.with(id, func(mt *managedTask) { mt.bgTasks = []core.BgTaskInfo{{ID: "b1", Command: "go test ./..."}} })
		},
		"queued prompt": func(id string) {
			f.with(id, func(mt *managedTask) { mt.queuedPrompts = []queuedPrompt{{text: "next"}} })
		},
		"running elsewhere": func(id string) { f.with(id, func(mt *managedTask) { mt.externalActive = true }) },
		"running subagent": func(id string) {
			f.with(id, func(mt *managedTask) {
				mt.subagents = []core.SubagentInfo{{ID: "s1", Role: "explore", Status: "running"}}
			})
		},
		"queued approval": func(id string) {
			f.with(id, func(mt *managedTask) {
				mt.pendingQueue = []*core.InputRequest{{ID: "q2", Kind: core.InputKindPermission, Title: "Run tests?"}}
			})
		},
		"background conflict": func(id string) {
			f.with(id, func(mt *managedTask) {
				mt.pendingBgConflict = &claudeBgConflict{reqID: "r", bgID: "b", prompt: "go on"}
			})
		},
		"launching":    func(id string) { f.with(id, func(mt *managedTask) { mt.launching = true }) },
		"dispatching":  func(id string) { f.with(id, func(mt *managedTask) { mt.dispatchingQueued = true }) },
		"interrupting": func(id string) { f.with(id, func(mt *managedTask) { mt.interruptingForQueue = true }) },
		"stopped by restart": func(id string) {
			f.mgr.mu.Lock()
			defer f.mgr.mu.Unlock()
			if f.mgr.interrupted == nil {
				f.mgr.interrupted = make(map[string]InterruptedWork)
			}
			f.mgr.interrupted[id] = InterruptedWork{At: old, Harness: core.HarnessClaude, Turn: true}
		},
		"pinned": func(id string) { f.mgr.ToggleSessionPin("task:" + id) },
		"pinned native": func(id string) {
			f.with(id, func(mt *managedTask) { mt.nativeID = "native-pinned" })
			f.mgr.ToggleSessionPin(string(core.HarnessClaude) + ":native-pinned")
		},
		"open": func(id string) { f.mgr.SetOpenTask(id) },
	}
	ids := make(map[string]string, len(cases))
	for name, arm := range cases {
		id := f.task(parent, name)
		f.idleSince(id, old)
		arm(id)
		ids[name] = id
	}
	f.idleSince(parent, old)
	if n := f.mgr.SweepIdleSubagents(gcNow); n != 0 {
		var gone []string
		for name, id := range ids {
			if !f.present(id) {
				gone = append(gone, name)
			}
		}
		t.Fatalf("expected every guarded sub-agent kept, %d archived: %v", n, gone)
	}
}

// TestSubagentGCKeepsParentOfActiveSubagent: a sub-agent with its own sub-agent still active
// in the window stays; once the whole chain is idle, all of it goes in one sweep.
func TestSubagentGCKeepsParentOfActiveSubagent(t *testing.T) {
	f := newGCFixture(t)
	root := f.task("", "lead")
	mid := f.task(root, "mid")
	leaf := f.task(mid, "leaf")
	busyMid := f.task(root, "busy-mid")
	busyLeaf := f.task(busyMid, "busy-leaf")
	old := gcNow.Add(-48 * time.Hour)
	for _, id := range []string{root, mid, busyMid} {
		f.idleSince(id, old)
	}
	f.idleSince(leaf, gcNow.Add(-time.Hour))
	f.idleSince(busyLeaf, old)
	f.with(busyLeaf, func(mt *managedTask) { mt.task.State = core.StateRunning })

	if n := f.mgr.SweepIdleSubagents(gcNow); n != 0 {
		t.Fatalf("parents of active sub-agents must stay, %d archived", n)
	}
	f.idleSince(leaf, old)
	if n := f.mgr.SweepIdleSubagents(gcNow); n != 2 || f.present(mid) || f.present(leaf) {
		t.Fatalf("expected the idle chain (mid and leaf) archived, got %d (mid %v, leaf %v)", n, f.present(mid), f.present(leaf))
	}
	if !f.present(busyMid) || !f.present(busyLeaf) || !f.present(root) {
		t.Fatalf("the busy chain and the top-level session must stay")
	}
}

// TestSubagentGCLeavesOtherSessions: only sessions whose parent is a live task are swept; a
// regular session or one whose parent is gone is the user's own.
func TestSubagentGCLeavesOtherSessions(t *testing.T) {
	f := newGCFixture(t)
	regular := f.task("", "mine")
	orphan := f.task("", "orphan")
	f.with(orphan, func(mt *managedTask) { mt.task.ParentTaskID = "long-gone" })
	old := gcNow.Add(-30 * 24 * time.Hour)
	f.idleSince(regular, old)
	f.idleSince(orphan, old)
	if n := f.mgr.SweepIdleSubagents(gcNow); n != 0 || !f.present(regular) || !f.present(orphan) {
		t.Fatalf("non-sub-agents must never be swept, %d archived", n)
	}
}

// TestSubagentGCSetting: 24h by default, 0 turns the sweep off, and the choice survives a
// restart.
func TestSubagentGCSetting(t *testing.T) {
	f := newGCFixture(t)
	if h := f.mgr.SubagentGCHours(); h != 24 {
		t.Fatalf("default window = %dh, want 24", h)
	}
	parent := f.task("", "lead")
	child := f.task(parent, "helper")
	f.idleSince(child, gcNow.Add(-48*time.Hour))
	if err := f.mgr.SetSubagentGCHours(0); err != nil {
		t.Fatalf("SetSubagentGCHours: %v", err)
	}
	if n := f.mgr.SweepIdleSubagents(gcNow); n != 0 || !f.present(child) {
		t.Fatalf("gc off must archive nothing, got %d", n)
	}
	again, err := New(f.st, "")
	if err != nil {
		t.Fatalf("New manager 2: %v", err)
	}
	defer again.Close()
	if h := again.SubagentGCHours(); h != 0 {
		t.Fatalf("gc off should survive a restart, got %dh", h)
	}

	if err := f.mgr.SetSubagentGCHours(72); err != nil {
		t.Fatalf("SetSubagentGCHours: %v", err)
	}
	if n := f.mgr.SweepIdleSubagents(gcNow); n != 0 {
		t.Fatalf("48h idle is inside a 72h window, got %d archived", n)
	}
	if err := f.mgr.SetSubagentGCHours(1); err != nil {
		t.Fatalf("SetSubagentGCHours: %v", err)
	}
	if n := f.mgr.SweepIdleSubagents(gcNow); n != 1 {
		t.Fatalf("48h idle is past a 1h window, got %d archived", n)
	}
	if _, h := f.mgr.TakeSubagentGCNotice(); h != 1 {
		t.Fatalf("the notice should carry the window used (1h), got %dh", h)
	}

	// A huge window is capped, never overflowed into a negative one that sweeps everything.
	other := f.task(parent, "other")
	f.idleSince(other, gcNow.Add(-48*time.Hour))
	if err := f.mgr.SetSubagentGCHours(3000000); err != nil {
		t.Fatalf("SetSubagentGCHours: %v", err)
	}
	if h := f.mgr.SubagentGCHours(); h != MaxSubagentGCHours {
		t.Fatalf("window = %dh, want the cap %d", h, MaxSubagentGCHours)
	}
	if n := f.mgr.SweepIdleSubagents(gcNow); n != 0 {
		t.Fatalf("a huge window archived %d sub-agents", n)
	}

	for in, want := range map[string]int{"": 24, "off": 0, "0": 0, "12": 12, " 6 ": 6, "junk": 24, "-3": 0,
		"8760": 8760, "3000000": MaxSubagentGCHours, "9999999999999": MaxSubagentGCHours} {
		if got := parseSubagentGCHours(in); got != want {
			t.Fatalf("parseSubagentGCHours(%q) = %d, want %d", in, got, want)
		}
	}
}

// TestSubagentGCRechecksBeforeArchiving: a sub-agent that picks up work (or gets pinned or
// opened) between the sweep's plan and its archiving stays.
func TestSubagentGCRechecksBeforeArchiving(t *testing.T) {
	f := newGCFixture(t)
	parent := f.task("", "lead")
	woke := f.task(parent, "woke-up")
	pinned := f.task(parent, "pinned-late")
	gone := f.task(parent, "still-idle")
	old := gcNow.Add(-48 * time.Hour)
	for _, id := range []string{woke, pinned, gone} {
		f.idleSince(id, old)
	}
	f.mgr.afterSubagentGCPlan = func() {
		f.with(woke, func(mt *managedTask) { mt.task.State = core.StateRunning })
		f.mgr.ToggleSessionPin("task:" + pinned)
	}
	if n := f.mgr.SweepIdleSubagents(gcNow); n != 1 || f.present(gone) {
		t.Fatalf("expected only the still-idle sub-agent archived, got %d", n)
	}
	if !f.present(woke) || !f.present(pinned) {
		t.Fatalf("a sub-agent that woke up or got pinned mid-sweep must stay (woke %v, pinned %v)", f.present(woke), f.present(pinned))
	}
}

// TestSubagentGCLoop: StartSubagentGC sweeps at startup and again when the window changes;
// a manager that never started it (a CLI command's) sweeps nothing.
func TestSubagentGCLoop(t *testing.T) {
	oldDelay, oldInterval := subagentGCStartDelay, subagentGCInterval
	subagentGCStartDelay, subagentGCInterval = 10*time.Millisecond, time.Hour
	t.Cleanup(func() { subagentGCStartDelay, subagentGCInterval = oldDelay, oldInterval })

	cli := newGCFixture(t)
	cliChild := cli.task(cli.task("", "lead"), "helper")
	cli.idleSince(cliChild, time.Now().Add(-48*time.Hour))

	f := newGCFixture(t)
	parent := f.task("", "lead")
	stale := f.task(parent, "stale")
	middling := f.task(parent, "middling")
	f.idleSince(stale, time.Now().Add(-100*time.Hour))
	f.idleSince(middling, time.Now().Add(-48*time.Hour))
	if err := f.mgr.SetSubagentGCHours(72); err != nil {
		t.Fatal(err)
	}
	<-f.mgr.subagentGCKick // only the startup sweep may archive "stale"
	f.mgr.StartSubagentGC()
	waitUntil(t, 2*time.Second, func() bool { return !f.present(stale) })
	if !f.present(middling) {
		t.Fatalf("the startup sweep used the wrong window")
	}
	if err := f.mgr.SetSubagentGCHours(24); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool { return !f.present(middling) })
	if !cli.present(cliChild) {
		t.Fatalf("a manager that never started the sweep archived a sub-agent")
	}
}
