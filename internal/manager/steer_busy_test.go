package manager

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestBusyRefusalRequeuesInsteadOfReconnecting(t *testing.T) {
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
	var mu sync.Mutex
	var made []*fakeAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}, nil)
		mu.Lock()
		made = append(made, f)
		mu.Unlock()
		return f, nil
	})
	task, _ := mgr.CreateTask("cx", core.HarnessCodex, t.TempDir())
	_ = mgr.SendPrompt(task.ID, "first")
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Live && s.Task.State == core.StateRunning })
	fa := made[0]

	// The harness refuses the follow-up for now (Codex couldn't steer the running turn).
	fa.mu.Lock()
	fa.promptErr = fmt.Errorf("codex turn/steer: %w: active_turn_not_steerable", adapter.ErrTurnBusy)
	fa.mu.Unlock()
	_ = mgr.SendPrompt(task.ID, "follow-up")
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return len(s.QueuedPrompts) == 1 })
	mu.Lock()
	n := len(made)
	mu.Unlock()
	if n != 1 || closedOf(fa) {
		t.Fatalf("a busy refusal must not reconnect/kill the running process (adapters=%d closed=%v)", n, closedOf(fa))
	}

	// When the turn ends, the follow-up is sent — and shown only once.
	fa.mu.Lock()
	fa.promptErr = nil
	fa.mu.Unlock()
	fa.events <- core.Event{Type: core.EventTurnDone}
	waitUntil(t, 2*time.Second, func() bool { return promptsOf(fa) == 2 })
	s, _ := mgr.Snapshot(task.ID)
	count := 0
	for _, it := range s.Timeline {
		if it.Kind == "user" && strings.Contains(it.Text, "follow-up") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("follow-up should appear once in the timeline, got %d", count)
	}
}
