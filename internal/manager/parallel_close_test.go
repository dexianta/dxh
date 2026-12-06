package manager

import (
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

type slowCloseAdapter struct {
	*fakeAdapter
	delay time.Duration
}

func (s *slowCloseAdapter) Close() error {
	time.Sleep(s.delay)
	return s.fakeAdapter.Close()
}

// Quitting closes every live session's harness at once: each may take a moment to shut down
// cleanly after SIGTERM, and that must not add up per session.
func TestCloseShutsDownSessionsInParallel(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	const perClose = 400 * time.Millisecond
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &slowCloseAdapter{fakeAdapter: newFakeAdapter(h, nil, nil), delay: perClose}, nil
	})
	const sessions = 4
	for i := 0; i < sessions; i++ {
		task, err := mgr.CreateTask("s", core.HarnessClaude, t.TempDir())
		if err != nil {
			t.Fatalf("CreateTask: %v", err)
		}
		if err := mgr.SendPrompt(task.ID, "hi"); err != nil {
			t.Fatalf("SendPrompt: %v", err)
		}
		id := task.ID
		waitUntil(t, 2*time.Second, func() bool {
			mgr.mu.RLock()
			defer mgr.mu.RUnlock()
			mt := mgr.tasks[id]
			return mt != nil && mt.liveAdapter != nil
		})
	}
	start := time.Now()
	mgr.Close()
	if d := time.Since(start); d >= 2*perClose {
		t.Fatalf("Close took %v for %d sessions; adapters must close in parallel", d, sessions)
	}
}
