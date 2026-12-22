package tui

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

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// Two windows on one session owner, as with `dxh server`: what one window does, the other must
// hear about (its update command fires), and neither may undo the other's view.

func twoWindowManager(t *testing.T) *manager.Manager {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	return mgr
}

// twoWindows opens windows A and B on one host over mgr, each with its own connection.
func twoWindows(t *testing.T, mgr *manager.Manager, taskID string) (a, b *Model) {
	t.Helper()
	l := host.Wrap(mgr, host.WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	a, b = windowOn(l), windowOn(l)
	for _, w := range []*Model{a, b} {
		w.mode = modeChat
		w.setActiveTask(taskID)
		w.Update(tea.WindowSizeMsg{Width: 110, Height: 32})
	}
	return a, b
}

// updateWaiter keeps one window's update command running, the way Bubble Tea does, and hands
// over what it delivers.
type updateWaiter struct {
	m  *Model
	ch chan managerUpdateMsg
}

func watchUpdates(m *Model) *updateWaiter {
	w := &updateWaiter{m: m, ch: make(chan managerUpdateMsg, 1024)}
	updates := m.mgr.Updates()
	go func() {
		for {
			msg := waitForManagerUpdate(updates)()
			u, ok := msg.(managerUpdateMsg)
			if !ok {
				return
			}
			w.ch <- u
		}
	}()
	return w
}

// drain throws away what has been delivered so far, once the window has been quiet for a while.
func (w *updateWaiter) drain() {
	for {
		select {
		case <-w.ch:
		case <-time.After(150 * time.Millisecond):
			return
		}
	}
}

// await waits for an update about taskID and lets the window handle it. It reports whether one
// came.
func (w *updateWaiter) await(taskID string) bool {
	deadline := time.After(3 * time.Second)
	for {
		select {
		case u := <-w.ch:
			w.m.Update(u)
			if u.TaskID == taskID {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

// awaitBoth waits on both windows at once: each must hear about taskID.
func awaitBoth(t *testing.T, taskID string, ws ...*updateWaiter) {
	t.Helper()
	var wg sync.WaitGroup
	got := make([]bool, len(ws))
	for i, w := range ws {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = w.await(taskID)
		}()
	}
	wg.Wait()
	for i, ok := range got {
		if !ok {
			t.Fatalf("window %c never heard about the change", 'A'+i)
		}
	}
}

func TestTwoWindows_ModelPickInAShowsInB(t *testing.T) {
	mgr := twoWindowManager(t)
	task, err := mgr.CreateTaskWithOptions("pick", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatal(err)
	}
	a, b := twoWindows(t, mgr, task.ID)
	wa, wb := watchUpdates(a), watchUpdates(b)
	wa.drain()
	wb.drain()

	if err := a.mgr.SetTaskModelEffort(task.ID, "claude-fable-5-2", "high"); err != nil {
		t.Fatal(err)
	}
	awaitBoth(t, task.ID, wa, wb)
	if s, _ := b.mgr.Snapshot(task.ID); s.Task.Model != "claude-fable-5-2" {
		t.Fatalf("window B sees model %q", s.Task.Model)
	}
}

func TestTwoWindows_PromptInACancelledFromB(t *testing.T) {
	mgr := twoWindowManager(t)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8),
			onSend: func(s *stubAdapter, text string) {
				s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			},
			onCancel: func(s *stubAdapter) { // as a harness does once it stops the turn
				s.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
			}}, nil
	})
	task, err := mgr.CreateTaskWithOptions("cancel", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatal(err)
	}
	a, b := twoWindows(t, mgr, task.ID)
	wa, wb := watchUpdates(a), watchUpdates(b)

	if err := a.mgr.SendPrompt(task.ID, "long job"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := mgr.Snapshot(task.ID); s.Task.State == core.StateRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the turn never started")
		}
	}
	wa.drain()
	wb.drain()

	if err := b.mgr.CancelTurn(task.ID); err != nil {
		t.Fatal(err)
	}
	awaitBoth(t, task.ID, wa, wb)
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := a.mgr.Snapshot(task.ID); s.Task.State != core.StateRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("window A still sees the turn running after B cancelled it")
		}
	}
}

func TestTwoWindows_PermissionAnsweredInBClosesInA(t *testing.T) {
	mgr := twoWindowManager(t)
	answered := make(chan core.InputDecision, 1)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8),
			onSend: func(s *stubAdapter, text string) {
				s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
				s.events <- core.Event{Type: core.EventInputRequest, InputReq: &core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow Bash", Details: "make deploy"}}
			},
			onResp: func(s *stubAdapter, d core.InputDecision) { answered <- d }}, nil
	})
	task, err := mgr.CreateTaskWithOptions("perm", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetPermissionMode(task.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	a, b := twoWindows(t, mgr, task.ID)
	wa, wb := watchUpdates(a), watchUpdates(b)
	if err := a.mgr.SendPrompt(task.ID, "deploy"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := mgr.Snapshot(task.ID); s.PendingInput != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("permission request never became pending")
		}
	}
	wa.drain()
	wb.drain()
	if !strings.Contains(stripANSI(a.View()), "make deploy") {
		t.Fatal("precondition: window A shows the permission request")
	}

	if err := b.mgr.RespondInput(task.ID, core.InputDecision{RequestID: "r1", Action: "allow_once"}); err != nil {
		t.Fatal(err)
	}
	awaitBoth(t, task.ID, wa, wb)
	select {
	case <-answered:
	case <-time.After(2 * time.Second):
		t.Fatal("the harness never got B's answer")
	}
	if s, _ := a.mgr.Snapshot(task.ID); s.PendingInput != nil {
		t.Fatal("window A still has the request pending")
	}
	if strings.Contains(stripANSI(a.View()), "make deploy") {
		t.Fatal("window A still shows the request B answered")
	}
}

func TestTwoWindows_OlderHistoryInASurvivesATrimInB(t *testing.T) {
	mgr := twoWindowManager(t)
	var sb strings.Builder
	for i := 0; i < 150; i++ {
		ts := fmt.Sprintf("2026-12-01T%02d:%02d:00Z", 10+(i/60), i%60)
		fmt.Fprintf(&sb, `{"type":"user","timestamp":%q,"message":{"role":"user","content":"question %d"}}`+"\n", ts, i)
		fmt.Fprintf(&sb, `{"type":"assistant","timestamp":%q,"message":{"role":"assistant","content":[{"type":"text","text":"answer %d"}]}}`+"\n", ts, i)
	}
	tr := filepath.Join(t.TempDir(), "long.jsonl")
	if err := os.WriteFile(tr, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness: core.HarnessClaude, SessionID: "two-windows-older", Cwd: t.TempDir(), Transcript: tr,
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	a, b := twoWindows(t, mgr, task.ID)

	// A scrolls back and loads older turns.
	added, _, err := a.mgr.LoadOlderHistory(context.Background(), task.ID)
	if err != nil || added == 0 {
		t.Fatalf("LoadOlderHistory: added=%d err=%v", added, err)
	}
	snapA, _ := a.mgr.Snapshot(task.ID)
	before := len(snapA.Timeline)

	// B goes back to the bottom of the same session, which trims what it doesn't need.
	b.mgr.TrimTimelineWindow(task.ID)
	if snap, _ := a.mgr.Snapshot(task.ID); len(snap.Timeline) != before {
		t.Fatalf("B's trim took A's older turns away: %d items, was %d", len(snap.Timeline), before)
	}

	// Once A is back at the bottom too, the trim goes ahead.
	a.mgr.TrimTimelineWindow(task.ID)
	if snap, _ := a.mgr.Snapshot(task.ID); len(snap.Timeline) >= before {
		t.Fatalf("with no window holding older turns the timeline should trim, still %d items", len(snap.Timeline))
	}
}

// TestTwoWindows_SweepSparesBothAndToastsBoth: the sub-agent sweep spares the session each
// window has open, and both windows show its notice, once each.
func TestTwoWindows_SweepSparesBothAndToastsBoth(t *testing.T) {
	mgr := twoWindowManager(t)
	parent, err := mgr.CreateTask("lead", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spawn := func(name string) string {
		task, err := mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: parent.ID, Name: name, Harness: core.HarnessCodex})
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	idle, openA, openB := spawn("idle-helper"), spawn("open-in-a"), spawn("open-in-b")
	a, b := twoWindows(t, mgr, openA)
	b.setActiveTask(openB)
	a.Update(managerUpdateMsg{Kind: "tasks"}) // each window reports its open session
	b.Update(managerUpdateMsg{Kind: "tasks"})

	if n := mgr.SweepIdleSubagents(time.Now().Add(48 * time.Hour)); n != 1 {
		t.Fatalf("expected only the idle sub-agent archived, got %d", n)
	}
	for _, id := range []string{openA, openB} {
		if _, ok := mgr.Snapshot(id); !ok {
			t.Fatalf("the sweep archived a session a window has open")
		}
	}
	if _, ok := mgr.Snapshot(idle); ok {
		t.Fatal("the idle sub-agent should be archived")
	}
	for i, w := range []*Model{a, b} {
		w.toast = ""
		w.Update(managerUpdateMsg{Kind: "subagent_gc"})
		if w.toast != "Archived 1 idle sub-agent (24h)" {
			t.Fatalf("window %c toast = %q", 'A'+i, w.toast)
		}
		w.toast = ""
		w.Update(managerUpdateMsg{Kind: "tasks"})
		if w.toast != "" {
			t.Fatalf("window %c showed the notice twice", 'A'+i)
		}
	}
}

// TestRemoteWindowReloadLeavesTurnsRunning: a window attached to a dxh server restarts on its
// own. Its /reload must not warn about pausing a turn it doesn't touch, must leave the turn
// running, and must not flag the server's next shutdown as a reload. An in-process window's
// /reload does all three, which shows the test can tell them apart.
func TestRemoteWindowReloadLeavesTurnsRunning(t *testing.T) {
	for _, remote := range []bool{false, true} {
		t.Run(map[bool]string{false: "in-process", true: "remote"}[remote], func(t *testing.T) {
			st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { st.Close() })
			mgr, err := manager.New(st, "")
			if err != nil {
				t.Fatal(err)
			}
			var closeOnce sync.Once
			closeMgr := func() { closeOnce.Do(mgr.Close) }
			t.Cleanup(closeMgr)
			mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
				return &stubAdapter{h: h, events: make(chan core.Event, 8),
					onSend: func(s *stubAdapter, text string) {
						s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					}}, nil
			})
			task, err := mgr.CreateTaskWithOptions("long", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
			if err != nil {
				t.Fatal(err)
			}
			mgr.RecoverInFlightWork() // the owner claims the journal, as the server does
			l := host.Wrap(mgr, host.WrapOptions{OwnsLock: true})
			t.Cleanup(l.StopNetwork)
			conn := l.Connect()
			if remote {
				conn = l.ConnectRemote(nil)
			}
			w := NewModel(conn)
			testHosts.Store(w, l)
			w.mode = modeChat
			w.setActiveTask(task.ID)
			w.Update(tea.WindowSizeMsg{Width: 110, Height: 32})

			if err := w.mgr.SendPrompt(task.ID, "long job"); err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if s, _ := mgr.Snapshot(task.ID); s.Task.State == core.StateRunning {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the turn never started")
				}
			}

			w.executeReloadCommand("")
			if w.reloadConfirmPending == remote {
				t.Fatalf("confirm prompt = %v; want it only in process", w.reloadConfirmPending)
			}
			if w.reloadConfirmPending {
				w.handleReloadConfirmKey("y")
			}
			if w.ReloadRequest() == nil {
				t.Fatal("/reload didn't restart the window")
			}
			if s, _ := mgr.Snapshot(task.ID); s.Task.State != core.StateRunning {
				t.Fatalf("the turn stopped: %s", s.Task.State)
			}

			// The owner shuts down with the turn still running; the next owner sees whether
			// that shutdown was flagged as a reload.
			closeMgr()
			next, err := manager.New(st, "")
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			want := 1
			if remote {
				want = 0
			}
			if got := next.PendingAutoResume(); got != want {
				t.Fatalf("work marked for pickup after the owner stopped = %d, want %d", got, want)
			}
		})
	}
}

// TestRemoteWindowReloadPicksStoppedWorkUp: work an earlier quit stopped shows as "⏸ Work
// stopped by restart · /reload". In a window attached to a server, that /reload has the server
// pick the work back up at once, since the server itself never restarts.
func TestRemoteWindowReloadPicksStoppedWorkUp(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sent := make(chan string, 4)
	factory := func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8),
			onSend: func(s *stubAdapter, text string) {
				sent <- text
				s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			}}, nil
	}
	// A task whose background shell an earlier quit stopped: the record that quit leaves.
	first, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := first.CreateTaskWithOptions("long", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	rec, _ := json.Marshal(map[string]manager.InterruptedWork{task.ID: {
		At: time.Now(), Harness: core.HarnessClaude, Reason: "dxh restart",
		BgTasks: []core.BgTaskInfo{{ID: "bg1", Command: "npm run dev"}},
	}})
	if err := st.SetSetting("interrupted_work", string(rec)); err != nil {
		t.Fatal(err)
	}

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	mgr.SetAdapterFactory(factory)
	mgr.RecoverInFlightWork()
	if mgr.InterruptedSessions() != 1 || mgr.PendingAutoResume() != 0 {
		t.Fatalf("stopped = %d, marked = %d; want 1, 0", mgr.InterruptedSessions(), mgr.PendingAutoResume())
	}
	l := host.Wrap(mgr, host.WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	w := NewModel(l.ConnectRemote(nil))
	testHosts.Store(w, l)
	w.executeReloadCommand("")
	if w.ReloadRequest() == nil {
		t.Fatal("/reload didn't restart the window")
	}
	select {
	case text := <-sent:
		if !strings.Contains(text, "interrupted") {
			t.Fatalf("resumed with %q", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server never picked the stopped work back up")
	}
}
