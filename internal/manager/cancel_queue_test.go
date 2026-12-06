package manager

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

type cancelRig struct {
	mgr     *Manager
	taskID  string
	ad      func() *fakeAdapter
	cancels *int32
	prompts func() int
}

// newCancelRig starts a task whose first turn keeps running; the adapter's Cancel ends the
// turn with an "interrupted" error (like Claude) unless hang is set.
func newCancelRig(t *testing.T, hang bool) *cancelRig {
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
	t.Cleanup(mgr.Close)
	var mu sync.Mutex
	var fa *fakeAdapter
	var cancels int32
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}, nil)
		f.onCancel = func(f *fakeAdapter) {
			atomic.AddInt32(&cancels, 1)
			if !hang {
				f.events <- core.Event{Type: core.EventTurnDone, Error: "interrupted by user"}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
			}
		}
		mu.Lock()
		fa = f
		mu.Unlock()
		return f, nil
	})
	task, _ := mgr.CreateTaskWithOptions("c", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	r := &cancelRig{mgr: mgr, taskID: task.ID, cancels: &cancels,
		ad: func() *fakeAdapter { mu.Lock(); defer mu.Unlock(); return fa }}
	r.prompts = func() int {
		f := r.ad()
		if f == nil {
			return 0
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.prompts)
	}
	_ = mgr.SendPrompt(task.ID, "long job")
	waitUntil(t, 2*time.Second, func() bool { return r.prompts() == 1 })
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Task.State == core.StateRunning })
	return r
}

func TestUserCancelPausesQueueAndIsNotAFailure(t *testing.T) {
	r := newCancelRig(t, false)
	_ = r.mgr.SendPrompt(r.taskID, "follow-up")
	if s, _ := r.mgr.Snapshot(r.taskID); len(s.QueuedPrompts) != 1 {
		t.Fatalf("follow-up should be queued behind the running turn")
	}
	if err := r.mgr.CancelTurn(r.taskID); err != nil {
		t.Fatalf("CancelTurn: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool { s, _ := r.mgr.Snapshot(r.taskID); return s.Task.State == core.StateIdle })
	r.mgr.reconcileQueuesOnce() // the watchdog's idle-drain must not fire either
	time.Sleep(100 * time.Millisecond)
	s, _ := r.mgr.Snapshot(r.taskID)
	if r.prompts() != 1 || len(s.QueuedPrompts) != 1 {
		t.Fatalf("cancel must not start the queued prompt (prompts=%d queued=%d)", r.prompts(), len(s.QueuedPrompts))
	}
	for _, it := range s.Timeline {
		if it.Kind == "error" {
			t.Fatalf("a user cancel must not be shown as an error: %+v", it)
		}
	}
	if s.Task.State != core.StateIdle {
		t.Fatalf("expected Idle after cancel, got %s", s.Task.State)
	}
}

func TestForceStopPausesQueue(t *testing.T) {
	orig := forceEscalateAfter
	forceEscalateAfter = 20 * time.Millisecond
	defer func() { forceEscalateAfter = orig }()

	r := newCancelRig(t, true) // the harness ignores the interrupt
	_ = r.mgr.SendPrompt(r.taskID, "follow-up")
	_ = r.mgr.CancelTurn(r.taskID)
	time.Sleep(40 * time.Millisecond)
	_ = r.mgr.CancelTurn(r.taskID) // second press escalates to a force-stop
	waitUntil(t, 2*time.Second, func() bool { s, _ := r.mgr.Snapshot(r.taskID); return s.Task.State == core.StateIdle })
	r.mgr.reconcileQueuesOnce()
	time.Sleep(100 * time.Millisecond)
	if s, _ := r.mgr.Snapshot(r.taskID); len(s.QueuedPrompts) != 1 || !s.QueuePaused {
		t.Fatalf("force-stop must pause the queue, queued=%d paused=%v", len(s.QueuedPrompts), s.QueuePaused)
	}
}

func TestCancelOnIdleSessionIsANoOp(t *testing.T) {
	r := newCancelRig(t, false)
	_ = r.mgr.CancelTurn(r.taskID) // end the running turn
	waitUntil(t, 2*time.Second, func() bool { s, _ := r.mgr.Snapshot(r.taskID); return s.Task.State == core.StateIdle })
	before := atomic.LoadInt32(r.cancels)

	if err := r.mgr.CancelTurn(r.taskID); err != nil {
		t.Fatalf("CancelTurn on idle: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	r.mgr.mu.RLock()
	stamp := r.mgr.tasks[r.taskID].cancelRequestedAt
	r.mgr.mu.RUnlock()
	if !stamp.IsZero() || atomic.LoadInt32(r.cancels) != before {
		t.Fatalf("idle cancel must leave no stamp and not interrupt the harness (stamp=%v cancels=%d→%d)", stamp, before, atomic.LoadInt32(r.cancels))
	}
}
