package manager

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

type pendingRig struct {
	mgr    *Manager
	taskID string
	ad     func() *fakeAdapter
	got    func() []core.InputDecision
}

func newPendingRig(t *testing.T, mode core.PermissionMode) *pendingRig {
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
	var answered []core.InputDecision
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}, func(f *fakeAdapter, d core.InputDecision) {
			mu.Lock()
			answered = append(answered, d)
			mu.Unlock()
		})
		mu.Lock()
		fa = f
		mu.Unlock()
		return f, nil
	})
	task, _ := mgr.CreateTaskWithOptions("q", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	_ = mgr.SetPermissionMode(task.ID, mode)
	_ = mgr.SendPrompt(task.ID, "start")
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		f := fa
		mu.Unlock()
		if f == nil {
			return false
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.prompts) == 1
	})
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Task.State == core.StateRunning })
	return &pendingRig{mgr: mgr, taskID: task.ID,
		ad: func() *fakeAdapter { mu.Lock(); defer mu.Unlock(); return fa },
		got: func() []core.InputDecision {
			time.Sleep(60 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			return append([]core.InputDecision(nil), answered...)
		}}
}

func (r *pendingRig) emit(t *testing.T, ev core.Event, until func(TaskSnapshot) bool) TaskSnapshot {
	t.Helper()
	r.ad().events <- ev
	var snap TaskSnapshot
	waitUntil(t, 2*time.Second, func() bool { snap, _ = r.mgr.Snapshot(r.taskID); return until(snap) })
	return snap
}

func perm(id, title string) *core.InputRequest {
	return &core.InputRequest{ID: id, Kind: core.InputKindPermission, Title: title}
}

func TestSecondRequestQueuesInsteadOfReplacingFirst(t *testing.T) {
	r := newPendingRig(t, core.PermAsk)
	r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: perm("A", "Allow Bash")}, func(s TaskSnapshot) bool { return s.PendingInput != nil })
	snap := r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: perm("B", "Allow Edit")}, func(s TaskSnapshot) bool { return s.PendingCount == 2 })
	if snap.PendingInput.ID != "A" {
		t.Fatalf("first request must stay shown, got %q", snap.PendingInput.ID)
	}

	// Harness says Running while A/B are unanswered: still blocked on you.
	snap = r.emit(t, core.Event{Type: core.EventStateChanged, State: core.StateRunning}, func(s TaskSnapshot) bool { return true })
	time.Sleep(50 * time.Millisecond)
	snap, _ = r.mgr.Snapshot(r.taskID)
	if snap.PendingInput == nil || snap.Task.State != core.StateNeedsInput {
		t.Fatalf("Running must not hide unanswered requests, state=%s pending=%v", snap.Task.State, snap.PendingInput)
	}

	// A stale answer is rejected and consumes nothing.
	if err := r.mgr.RespondInput(r.taskID, core.InputDecision{RequestID: "stale", Action: "allow_once"}); err == nil {
		t.Fatalf("stale request id must be rejected")
	}
	// Answer B by ID while A is shown: A stays.
	if err := r.mgr.RespondInput(r.taskID, core.InputDecision{RequestID: "B", Action: "deny"}); err != nil {
		t.Fatalf("RespondInput B: %v", err)
	}
	snap, _ = r.mgr.Snapshot(r.taskID)
	if snap.PendingInput == nil || snap.PendingInput.ID != "A" || snap.PendingCount != 1 || snap.Task.State != core.StateNeedsInput {
		t.Fatalf("expected A still pending alone, got %+v count=%d state=%s", snap.PendingInput, snap.PendingCount, snap.Task.State)
	}
	// Answer A (default = shown one): nothing left, Running.
	if err := r.mgr.RespondInput(r.taskID, core.InputDecision{Action: "allow_once"}); err != nil {
		t.Fatalf("RespondInput A: %v", err)
	}
	snap, _ = r.mgr.Snapshot(r.taskID)
	if snap.PendingInput != nil || snap.Task.State != core.StateRunning {
		t.Fatalf("expected no pending and Running, got %+v %s", snap.PendingInput, snap.Task.State)
	}
	// The fake adapter records answers from goroutines, so compare without order.
	got := r.got()
	byID := map[string]string{}
	for _, d := range got {
		byID[d.RequestID] = d.Action
	}
	if len(got) != 2 || byID["B"] != "deny" || byID["A"] != "allow_once" {
		t.Fatalf("adapter decisions = %+v", got)
	}
}

func TestPromptWhileQuestionPendingIsQueued(t *testing.T) {
	r := newPendingRig(t, core.PermAsk)
	q := &core.InputRequest{ID: "Q", Kind: core.InputKindQuestion, Title: "Which env?"}
	r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: q}, func(s TaskSnapshot) bool { return s.PendingInput != nil })
	if err := r.mgr.SendPrompt(r.taskID, "also update the docs"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	snap, _ := r.mgr.Snapshot(r.taskID)
	if snap.PendingInput == nil || snap.PendingInput.ID != "Q" || len(snap.QueuedPrompts) != 1 {
		t.Fatalf("prompt must queue behind the question, pending=%+v queued=%d", snap.PendingInput, len(snap.QueuedPrompts))
	}
	r.ad().mu.Lock()
	sent := len(r.ad().prompts)
	r.ad().mu.Unlock()
	if sent != 1 {
		t.Fatalf("queued prompt must not reach the harness yet, prompts=%d", sent)
	}
}

func TestAutoApprovalDoesNotHideGuardedRequest(t *testing.T) {
	r := newPendingRig(t, core.PermAuto)
	guarded := perm("G", "Allow Bash")
	guarded.Details = "git push --force origin main"
	r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: guarded}, func(s TaskSnapshot) bool { return s.PendingInput != nil })
	// A plain read arrives and is auto-approved; the guarded push must stay pending.
	r.ad().events <- core.Event{Type: core.EventInputRequest, InputReq: perm("R", "Allow Read")}
	got := r.got()
	if len(got) != 1 || got[0].RequestID != "R" {
		t.Fatalf("expected only R auto-approved, got %+v", got)
	}
	snap, _ := r.mgr.Snapshot(r.taskID)
	if snap.PendingInput == nil || snap.PendingInput.ID != "G" || snap.Task.State != core.StateNeedsInput {
		t.Fatalf("guarded request must stay shown, pending=%+v state=%s", snap.PendingInput, snap.Task.State)
	}
}

func TestMissingSessionErrorOnlyMatchesSentinel(t *testing.T) {
	if isMissingSessionError(errors.New("codex thread/resume x: rpc busy (stderr: plugin not found 404)")) {
		t.Fatalf("unrelated error with 'not found'/'404' in stderr must NOT count as missing session")
	}
	if !isMissingSessionError(fmt.Errorf("wrapped: %w", adapter.ErrSessionNotFound)) {
		t.Fatalf("ErrSessionNotFound must count as a missing session")
	}
}

func TestIdleAndBackgroundTurnDonePreservePendingRequests(t *testing.T) {
	r := newPendingRig(t, core.PermAsk)
	// Simulate a Claude background subagent running alongside two queued permissions.
	r.ad().events <- core.Event{Type: core.EventBackground, Subagents: []core.SubagentInfo{{ID: "sub1", Role: "Review", Status: "running"}}}
	r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: perm("A", "Allow Bash")}, func(s TaskSnapshot) bool { return s.PendingInput != nil })
	r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: perm("B", "Allow Edit")}, func(s TaskSnapshot) bool { return s.PendingCount == 2 })

	// Main turn finishes while bg subagent still has pending approvals.
	r.ad().events <- core.Event{Type: core.EventTurnDone}
	// Claude Respond also emits StateIdle when no main turn is active.
	r.ad().events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	time.Sleep(80 * time.Millisecond)

	snap, _ := r.mgr.Snapshot(r.taskID)
	if snap.PendingInput == nil || snap.PendingInput.ID != "A" || snap.PendingCount != 2 || snap.Task.State != core.StateNeedsInput {
		t.Fatalf("Idle/TurnDone with bg work must preserve pending queue, got state=%s pending=%+v count=%d", snap.Task.State, snap.PendingInput, snap.PendingCount)
	}
}

func TestRespondInputRestoresPendingOnError(t *testing.T) {
	r := newPendingRig(t, core.PermAsk)
	r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: perm("A", "Allow Bash")}, func(s TaskSnapshot) bool { return s.PendingInput != nil })
	r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: perm("B", "Allow Edit")}, func(s TaskSnapshot) bool { return s.PendingCount == 2 })

	r.ad().mu.Lock()
	r.ad().respondErr = errors.New("temporary write error")
	r.ad().mu.Unlock()

	if err := r.mgr.RespondInput(r.taskID, core.InputDecision{RequestID: "A", Action: "allow_once"}); err == nil {
		t.Fatalf("expected RespondInput error")
	}
	snap, _ := r.mgr.Snapshot(r.taskID)
	if snap.PendingInput == nil || snap.PendingInput.ID != "A" || snap.PendingCount != 2 || snap.Task.State != core.StateNeedsInput {
		t.Fatalf("failed RespondInput must restore A to front of pending queue, got state=%s pending=%+v count=%d", snap.Task.State, snap.PendingInput, snap.PendingCount)
	}
}

func TestNonTransportPromptErrorDoesNotKillAdapter(t *testing.T) {
	r := newPendingRig(t, core.PermAsk)
	r.emit(t, core.Event{Type: core.EventTurnDone}, func(s TaskSnapshot) bool { return s.Task.State == core.StateIdle })
	ad1 := r.ad()
	ad1.mu.Lock()
	ad1.promptErr = errors.New("rpc error -32602: invalid params")
	ad1.mu.Unlock()

	if err := r.mgr.SendPrompt(r.taskID, "bad prompt"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := r.mgr.Snapshot(r.taskID)
		return s.Task.State == core.StateError
	})
	ad1.mu.Lock()
	closed := ad1.closed
	ad1.mu.Unlock()
	if closed || r.ad() != ad1 {
		t.Fatalf("non-transport prompt error must not kill/reconnect a live adapter (closed=%v)", closed)
	}
}

func TestWithdrawnRequestLeavesTheUI(t *testing.T) {
	r := newPendingRig(t, core.PermAsk)
	r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: perm("A", "Allow Bash")}, func(s TaskSnapshot) bool { return s.PendingInput != nil })
	r.emit(t, core.Event{Type: core.EventInputRequest, InputReq: perm("B", "Allow Edit")}, func(s TaskSnapshot) bool { return s.PendingCount == 2 })
	snap := r.emit(t, core.Event{Type: core.EventInputCancelled, InputReq: &core.InputRequest{ID: "A"}}, func(s TaskSnapshot) bool { return s.PendingCount == 1 })
	if snap.PendingInput.ID != "B" || snap.Task.State != core.StateNeedsInput {
		t.Fatalf("after A is withdrawn, B should show: %+v %s", snap.PendingInput, snap.Task.State)
	}
	snap = r.emit(t, core.Event{Type: core.EventInputCancelled, InputReq: &core.InputRequest{ID: "B"}}, func(s TaskSnapshot) bool { return s.PendingInput == nil })
	if snap.Task.State != core.StateRunning {
		t.Fatalf("with nothing left to answer the session should be Running, got %s", snap.Task.State)
	}
}
