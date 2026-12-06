package manager

import (
	"context"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

type liveTurnAdapter struct {
	*fakeAdapter
}

func (l *liveTurnAdapter) HasActiveTurn() bool { return true }

func (l *liveTurnAdapter) Resume(ctx context.Context, sid string, opts adapter.StartOptions) error {
	if err := l.fakeAdapter.Resume(ctx, sid, opts); err != nil {
		return err
	}
	l.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
	return nil
}

// When a restart "stopped" a Codex turn but the shared app-server kept it running and the
// resumed adapter re-attached to it, /resume-bg must not tell Codex its turn was interrupted;
// stopped background work stays listed.
func TestAdoptedTurnClearsInterruptedTurn(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer mgr.Close()
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &liveTurnAdapter{fakeAdapter: newFakeAdapter(h, nil, nil)}, nil
	})
	task, err := mgr.CreateTask("codex", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task.ID].nativeID = "thr-1"
	mgr.interrupted = map[string]InterruptedWork{task.ID: {
		At: time.Now(), Harness: core.HarnessCodex, Reason: "dxh restart", Turn: true,
		BgTasks: []core.BgTaskInfo{{ID: "t1", Command: "npm run dev"}},
	}}
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task.ID, "status?"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		w, ok := mgr.InterruptedWork(task.ID)
		return ok && !w.Turn
	})
	w, _ := mgr.InterruptedWork(task.ID)
	if len(w.BgTasks) != 1 {
		t.Fatalf("stopped background work must stay listed, got %+v", w)
	}
}
