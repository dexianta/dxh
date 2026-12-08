package remote

import (
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// A session whose turn ended but whose background shells/agents still run must reach the
// phone as working, even though its state is idle.
func TestSessionListMarksBackgroundWorkAsWorking(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	var mu sync.Mutex
	var ad *mockAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		defer mu.Unlock()
		ad = newMockAdapter(h)
		return ad, nil
	})
	task, err := mgr.CreateTask("work", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendPrompt(task.ID, "start the dev server in the background"); err != nil {
		t.Fatal(err)
	}
	waitIdle := func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.Task.State == core.StateIdle && s.Live
	}
	for deadline := time.Now().Add(3 * time.Second); !waitIdle(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("turn never finished")
		}
	}
	mu.Lock()
	ad.events <- core.Event{Type: core.EventBackground, BgTasks: []core.BgTaskInfo{{ID: "b1", Command: "npm run dev"}}}
	mu.Unlock()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := mgr.Snapshot(task.ID); len(s.BgTasks) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background task never registered")
		}
	}

	a := &Agent{mgr: mgr}
	list, _ := a.buildSessionList()
	for _, s := range list {
		if s.TaskID == task.ID {
			if s.State != core.StateIdle || !s.Working {
				t.Fatalf("idle turn with a background shell must be sent as working: state=%q working=%v", s.State, s.Working)
			}
			return
		}
	}
	t.Fatalf("task missing from the session list")
}
