package manager

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// termChattyAdapter mimics a harness that, on SIGTERM mid-turn, still prints a final result
// (an error TurnDone) before exiting — something a SIGKILLed harness never did.
type termChattyAdapter struct {
	*fakeAdapter
}

func (a *termChattyAdapter) Close() error {
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if !closed {
		a.events <- core.Event{Type: core.EventError, Error: "interrupted by SIGTERM"}
		a.events <- core.Event{Type: core.EventTurnDone, Error: "interrupted by SIGTERM"}
		a.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		time.Sleep(20 * time.Millisecond)
	}
	return a.fakeAdapter.Close()
}

func setupMidTurn(t *testing.T) (*Manager, *store.Store, string) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var mu sync.Mutex
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		defer mu.Unlock()
		return &termChattyAdapter{fakeAdapter: newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{
				Type:      core.EventBackground,
				Subagents: []core.SubagentInfo{{ID: "sub-term", Role: "Worker", Status: "running"}},
			}
		}, nil)}, nil
	})
	task, err := mgr.CreateTask("mid", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "long job"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		_, subs := mgr.BackgroundWork(task.ID)
		return ok && s.Task.State == core.StateRunning && subs == 1
	})
	if err := mgr.SendPrompt(task.ID, "queued follow-up"); err != nil {
		t.Fatalf("queue: %v", err)
	}
	waitUntil(t, time.Second, func() bool {
		mgr.mu.RLock()
		defer mgr.mu.RUnlock()
		return len(mgr.tasks[task.ID].queuedPrompts) == 1
	})
	return mgr, st, task.ID
}

func assertNoTermFallout(t *testing.T, st *store.Store, taskID string) {
	t.Helper()
	evs, _ := st.ListEvents(taskID, 0)
	for _, ev := range evs {
		if strings.Contains(ev.Error, "SIGTERM") || strings.Contains(ev.Text, "SIGTERM") {
			t.Fatalf("output from a harness being shut down reached history: %+v", ev)
		}
		if ev.Type == core.EventUserMessage && ev.Text == "queued follow-up" {
			t.Fatalf("shutdown output popped and sent the queued prompt")
		}
	}
}

// Quit: the stopped turn stays recorded for /resume-bg and the queue is untouched.
func TestTermOutputIgnoredOnQuit(t *testing.T) {
	mgr, st, id := setupMidTurn(t)
	mgr.Close()
	if w, ok := mgr.InterruptedWork(id); !ok || !w.Turn {
		t.Fatalf("stopped turn must stay recorded, got %+v %v", w, ok)
	}
	mgr.mu.RLock()
	q := len(mgr.tasks[id].queuedPrompts)
	mgr.mu.RUnlock()
	if q != 1 {
		t.Fatalf("queued prompt must survive quit, queue len %d", q)
	}
	assertNoTermFallout(t, st, id)
}

func TestTermOutputIgnoredOnKill(t *testing.T) {
	mgr, st, id := setupMidTurn(t)
	if err := mgr.KillTask(id); err != nil {
		t.Fatalf("KillTask: %v", err)
	}
	time.Sleep(100 * time.Millisecond) // the old harness closes in the background
	mgr.Close()
	assertNoTermFallout(t, st, id)
}

func TestTermOutputIgnoredOnSwitch(t *testing.T) {
	mgr, st, id := setupMidTurn(t)
	if err := mgr.SwitchHarness(id, core.HarnessCodex); err != nil {
		t.Fatalf("SwitchHarness: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	s, _ := mgr.Snapshot(id)
	for _, it := range s.Timeline {
		if strings.Contains(it.Text, "SIGTERM") {
			t.Fatalf("old harness's shutdown output reached the timeline: %+v", it)
		}
	}
	mgr.Close()
	assertNoTermFallout(t, st, id)
}
