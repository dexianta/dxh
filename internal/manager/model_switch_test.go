package manager

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// configurableFake is a fakeAdapter that supports live model switches and rejects "bogus-*"
// models the way agy does: error returned, SessionReady re-reporting the running model.
type configurableFake struct {
	*fakeAdapter
	mu      sync.Mutex
	running string
}

func (c *configurableFake) SetModelEffort(ctx context.Context, model, effort string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if strings.HasPrefix(model, "bogus") {
		c.events <- core.Event{Type: core.EventSessionReady, SessionID: "native-agy", Model: c.running}
		return errors.New("unknown model " + model)
	}
	c.running = model
	c.events <- core.Event{Type: core.EventSessionReady, SessionID: "native-agy", Model: model, Effort: effort}
	return nil
}

// A model switch the live adapter rejects must not be stored as the task's model; the
// failure is returned (callers toast it) and noted in the timeline.
func TestSetTaskModelEffortRejectedByAdapterKeepsActualModel(t *testing.T) {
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
	var fmu sync.Mutex
	var fa *configurableFake
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := &configurableFake{running: "gemini-3-flash", fakeAdapter: newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)}
		fmu.Lock()
		fa = f
		fmu.Unlock()
		return f, nil
	})
	task, err := mgr.CreateTaskWithOptions("m", core.HarnessAgy, t.TempDir(), "gemini-3-flash", "")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "hi"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		fmu.Lock()
		defer fmu.Unlock()
		s, _ := mgr.Snapshot(task.ID)
		return fa != nil && s.Live && s.Task.State == core.StateIdle
	})

	err = mgr.SetTaskModelEffort(task.ID, "bogus-model", "")
	if err == nil || !strings.Contains(err.Error(), "unknown model") {
		t.Fatalf("SetTaskModelEffort(bogus) err = %v, want the adapter's rejection", err)
	}
	time.Sleep(100 * time.Millisecond) // let the adapter's SessionReady be consumed
	snap, _ := mgr.Snapshot(task.ID)
	if snap.Task.Model != "gemini-3-flash" {
		t.Fatalf("task model = %q after rejected switch, want gemini-3-flash", snap.Task.Model)
	}
	if stored, _ := st.GetTask(task.ID); stored == nil || stored.Model != "gemini-3-flash" {
		t.Fatalf("stored task model = %+v, want gemini-3-flash", stored)
	}
	noted := false
	for _, it := range snap.Timeline {
		if it.Kind == "system" && strings.Contains(it.Text, "bogus-model") {
			noted = true
		}
	}
	if !noted {
		t.Fatal("rejected model switch left no note in the timeline")
	}

	if err := mgr.SetTaskModelEffort(task.ID, "gemini-3-pro", ""); err != nil {
		t.Fatalf("SetTaskModelEffort(valid): %v", err)
	}
	snap, _ = mgr.Snapshot(task.ID)
	if snap.Task.Model != "gemini-3-pro" {
		t.Fatalf("task model = %q after valid switch, want gemini-3-pro", snap.Task.Model)
	}
}
