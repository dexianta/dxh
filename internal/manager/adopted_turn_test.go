package manager

import (
	"context"
	"strings"
	"sync"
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

// /resume-bg builds its prompt before the lazy resume finds the turn still running; the
// delivered prompt must not claim that turn was interrupted.
func TestResumeBgIntoAdoptedTurnDropsStoppedTurnLine(t *testing.T) {
	for _, tc := range []struct {
		name    string
		bg      []core.BgTaskInfo
		want    string
		wantNot string
	}{
		{"with background work", []core.BgTaskInfo{{ID: "t1", Command: "npm run dev"}}, "npm run dev", "previous turn was interrupted"},
		{"turn only", nil, "reconnected to your running turn", "previous turn was interrupted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			var made *liveTurnAdapter
			var mu sync.Mutex
			mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
				a := &liveTurnAdapter{fakeAdapter: newFakeAdapter(h, nil, nil)}
				mu.Lock()
				made = a
				mu.Unlock()
				return a, nil
			})
			task, err := mgr.CreateTask("codex", core.HarnessCodex, t.TempDir())
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}
			mgr.mu.Lock()
			mgr.tasks[task.ID].nativeID = "thr-1"
			mgr.interrupted = map[string]InterruptedWork{task.ID: {
				At: time.Now(), Harness: core.HarnessCodex, Reason: "dxh restart", Turn: true, BgTasks: tc.bg,
			}}
			mgr.mu.Unlock()

			if _, err := mgr.ResumeInterrupted(task.ID); err != nil {
				t.Fatalf("ResumeInterrupted: %v", err)
			}
			var got string
			waitUntil(t, 2*time.Second, func() bool {
				mu.Lock()
				a := made
				mu.Unlock()
				if a == nil {
					return false
				}
				a.mu.Lock()
				defer a.mu.Unlock()
				if len(a.prompts) == 0 {
					return false
				}
				got = a.prompts[0]
				return true
			})
			if !strings.Contains(got, tc.want) || strings.Contains(got, tc.wantNot) {
				t.Fatalf("delivered prompt %q: want %q, not %q", got, tc.want, tc.wantNot)
			}
		})
	}
}
