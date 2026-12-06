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

// relaunchRig: each adapter's first prompt starts a turn that ends only when finish() is called.
type relaunchRig struct {
	mgr    *Manager
	taskID string
	mu     sync.Mutex
	made   []*fakeAdapter
}

func newRelaunchRig(t *testing.T) *relaunchRig {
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
	r := &relaunchRig{mgr: mgr}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}, nil)
		r.mu.Lock()
		r.made = append(r.made, f)
		r.mu.Unlock()
		return f, nil
	})
	task, _ := mgr.CreateTaskWithOptions("r", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	r.taskID = task.ID
	_ = mgr.SendPrompt(task.ID, "first")
	waitUntil(t, 2*time.Second, func() bool { a := r.adapters(); return len(a) == 1 && promptsOf(a[0]) == 1 })
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Live && s.Task.State == core.StateRunning })
	return r
}

func (r *relaunchRig) adapters() []*fakeAdapter {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*fakeAdapter(nil), r.made...)
}

func (r *relaunchRig) finishTurn(i int) {
	r.adapters()[i].events <- core.Event{Type: core.EventTurnDone}
}

func lastPrompt(f *fakeAdapter) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.prompts) == 0 {
		return ""
	}
	return f.prompts[len(f.prompts)-1]
}

func TestQueuedPromptUsesNewModelAfterMidTurnChange(t *testing.T) {
	r := newRelaunchRig(t)
	if err := r.mgr.SetTaskModelEffort(r.taskID, "claude-sonnet-5-5", "medium"); err != nil {
		t.Fatalf("SetTaskModelEffort: %v", err)
	}
	_ = r.mgr.SendPrompt(r.taskID, "follow-up") // queued behind the running turn
	r.finishTurn(0)
	waitUntil(t, 2*time.Second, func() bool { a := r.adapters(); return len(a) == 2 && promptsOf(a[1]) == 1 })
	if promptsOf(r.adapters()[0]) != 1 || !closedOf(r.adapters()[0]) {
		t.Fatalf("the follow-up must not run on the old-model process")
	}
}

func TestPermissionChangeReachesABusySession(t *testing.T) {
	r := newRelaunchRig(t)
	perms := r.mgr.ProviderPermissions(core.HarnessClaude)
	perms.NativeMode = "plan" // tighten while a turn is running
	if _, err := r.mgr.SetProviderPermissions(perms); err != nil {
		t.Fatalf("SetProviderPermissions: %v", err)
	}
	if closedOf(r.adapters()[0]) {
		t.Fatalf("a running turn must not be killed by a permission change")
	}
	r.finishTurn(0)
	waitUntil(t, 2*time.Second, func() bool { s, _ := r.mgr.Snapshot(r.taskID); return s.Task.State == core.StateIdle })
	_ = r.mgr.SendPrompt(r.taskID, "next")
	waitUntil(t, 2*time.Second, func() bool { a := r.adapters(); return len(a) == 2 && promptsOf(a[1]) == 1 })
}

func TestQueuedPromptCarriesPendingHandoff(t *testing.T) {
	r := newRelaunchRig(t)
	_ = r.mgr.SendPrompt(r.taskID, "follow-up")
	r.mgr.mu.Lock()
	r.mgr.tasks[r.taskID].pendingHandoff = "HANDOFF-CONTEXT"
	r.mgr.mu.Unlock()
	r.finishTurn(0)
	waitUntil(t, 2*time.Second, func() bool { return promptsOf(r.adapters()[0]) == 2 })
	if got := lastPrompt(r.adapters()[0]); !strings.HasPrefix(got, "HANDOFF-CONTEXT") || !strings.Contains(got, "follow-up") {
		t.Fatalf("queued prompt should carry the pending handoff, got %q", got)
	}
}
