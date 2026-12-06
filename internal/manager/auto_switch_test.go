package manager

import (
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestSwitchingToAutoOnlyApprovesWhatAutoWouldApprove(t *testing.T) {
	cases := []struct {
		name        string
		req         core.InputRequest
		wantApprove bool
	}{
		{"plain read", core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow Read", Details: "main.go"}, true},
		{"guarded side effect", core.InputRequest{ID: "r2", Kind: core.InputKindPermission, Title: "Allow Bash", Details: "git push --force origin main"}, false},
		{"plan approval", core.InputRequest{ID: "r3", Kind: core.InputKindPermission, Title: "Approve plan (ExitPlanMode)", Details: "1. refactor"}, false},
		{"question", core.InputRequest{ID: "r4", Kind: core.InputKindQuestion, Title: "Which env?"}, false},
	}
	for _, tc := range cases {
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
			var mu sync.Mutex
			var answered []core.InputDecision
			req := tc.req
			mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
				return newFakeAdapter(h, func(f *fakeAdapter, text string) {
					f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					f.events <- core.Event{Type: core.EventInputRequest, InputReq: &req}
				}, func(f *fakeAdapter, d core.InputDecision) {
					mu.Lock()
					answered = append(answered, d)
					mu.Unlock()
				}), nil
			})
			task, _ := mgr.CreateTaskWithOptions("t", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
			_ = mgr.SetPermissionMode(task.ID, core.PermAsk)
			_ = mgr.SendPrompt(task.ID, "go")
			waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.PendingInput != nil })

			if err := mgr.SetPermissionMode(task.ID, core.PermAuto); err != nil {
				t.Fatalf("SetPermissionMode: %v", err)
			}
			time.Sleep(100 * time.Millisecond)
			mu.Lock()
			n := len(answered)
			mu.Unlock()
			snap, _ := mgr.Snapshot(task.ID)
			if tc.wantApprove {
				if n != 1 || snap.PendingInput != nil {
					t.Fatalf("expected auto-approval, answered=%d pending=%v", n, snap.PendingInput)
				}
			} else if n != 0 || snap.PendingInput == nil || snap.PendingInput.ID != tc.req.ID {
				t.Fatalf("switching to auto must leave %q pending, answered=%d pending=%+v", tc.name, n, snap.PendingInput)
			}
		})
	}
}
