package manager

import (
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

type launchRig struct {
	mgr     *Manager
	taskID  string
	release chan struct{}
	mu      sync.Mutex
	made    []*fakeAdapter
}

// newLaunchRig makes the first adapter launch block until release is closed.
func newLaunchRig(t *testing.T) *launchRig {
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
	r := &launchRig{mgr: mgr, release: make(chan struct{})}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		r.mu.Lock()
		first := len(r.made) == 0
		r.mu.Unlock()
		if first {
			<-r.release // the subprocess is "still starting"
		}
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		r.mu.Lock()
		r.made = append(r.made, f)
		r.mu.Unlock()
		return f, nil
	})
	task, _ := mgr.CreateTaskWithOptions("l", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	r.taskID = task.ID
	return r
}

func (r *launchRig) adapters() []*fakeAdapter {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*fakeAdapter(nil), r.made...)
}

func promptsOf(f *fakeAdapter) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.prompts)
}

func closedOf(f *fakeAdapter) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func TestCancelDuringStartupCallsTheLaunchOff(t *testing.T) {
	r := newLaunchRig(t)
	_ = r.mgr.SendPrompt(r.taskID, "do it")
	if err := r.mgr.CancelTurn(r.taskID); err != nil {
		t.Fatalf("CancelTurn: %v", err)
	}
	if s, _ := r.mgr.Snapshot(r.taskID); s.Task.State != core.StateIdle {
		t.Fatalf("cancel during startup should go Idle, got %s", s.Task.State)
	}
	close(r.release)
	waitUntil(t, 2*time.Second, func() bool { a := r.adapters(); return len(a) == 1 && closedOf(a[0]) })
	if n := promptsOf(r.adapters()[0]); n != 0 {
		t.Fatalf("cancelled launch must not send the prompt, sent %d", n)
	}
	if s, _ := r.mgr.Snapshot(r.taskID); s.Live {
		t.Fatalf("cancelled launch must not attach")
	}
}

func TestDetachDuringStartupCallsTheLaunchOff(t *testing.T) {
	r := newLaunchRig(t)
	_ = r.mgr.SendPrompt(r.taskID, "do it")
	if _, _, _, err := r.mgr.DetachForNative(r.taskID); err != nil {
		t.Fatalf("DetachForNative: %v", err)
	}
	close(r.release)
	waitUntil(t, 2*time.Second, func() bool { a := r.adapters(); return len(a) == 1 && closedOf(a[0]) })
	if n := promptsOf(r.adapters()[0]); n != 0 {
		t.Fatalf("a launch finishing after Ctrl+O must not drive the session alongside the native CLI (sent %d)", n)
	}
}

func TestModelChangeDuringStartupRelaunchesBeforeNextPrompt(t *testing.T) {
	r := newLaunchRig(t)
	_ = r.mgr.SendPrompt(r.taskID, "first")
	if err := r.mgr.SetTaskModelEffort(r.taskID, "claude-sonnet-5-5", "medium"); err != nil {
		t.Fatalf("SetTaskModelEffort: %v", err)
	}
	close(r.release)
	waitUntil(t, 2*time.Second, func() bool {
		a := r.adapters()
		s, _ := r.mgr.Snapshot(r.taskID)
		return len(a) == 1 && promptsOf(a[0]) == 1 && s.Task.State == core.StateIdle
	})
	_ = r.mgr.SendPrompt(r.taskID, "second")
	waitUntil(t, 2*time.Second, func() bool { a := r.adapters(); return len(a) == 2 && promptsOf(a[1]) == 1 })
	if !closedOf(r.adapters()[0]) {
		t.Fatalf("the adapter launched with the old model should be replaced")
	}
}
