package manager

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// ErrSessionNotFound is definitive (e.g. Claude's transcript check): fall back to a fresh
// thread at once instead of sleeping and asking for the same missing session again.
func TestDefinitiveMissingSessionSkipsResumeRetry(t *testing.T) {
	origBackoff := retryBackoff
	retryBackoff = 5 * time.Second // a retry would blow the deadline below
	defer func() { retryBackoff = origBackoff }()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var resumes atomic.Int32
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "fresh ok"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		fa.resumeErr = fmt.Errorf("%w: no claude conversation gone", adapter.ErrSessionNotFound)
		return &resumeCountingAdapter{fakeAdapter: fa, n: &resumes}, nil
	})

	task, err := mgr.CreateTask("missing", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task.ID].nativeID = "gone"
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task.ID, "hello"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.LastAssistant == "fresh ok"
	})
	if n := resumes.Load(); n != 1 {
		t.Fatalf("a definitive missing session must be tried once, got %d resumes", n)
	}
}

type resumeCountingAdapter struct {
	*fakeAdapter
	n *atomic.Int32
}

func (r *resumeCountingAdapter) Resume(ctx context.Context, sid string, opts adapter.StartOptions) error {
	r.n.Add(1)
	return r.fakeAdapter.Resume(ctx, sid, opts)
}

// ErrSessionLocked (e.g. thread held by Codex Desktop) must skip the manager's second retry,
// preserve nativeID (never starting a fresh thread), and surface the clean error directly.
func TestLockedSessionSkipsResumeRetryAndPreservesNativeID(t *testing.T) {
	origBackoff := retryBackoff
	retryBackoff = 5 * time.Second // a retry would blow the deadline below
	defer func() { retryBackoff = origBackoff }()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var resumes atomic.Int32
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fa := newFakeAdapter(h, nil, nil)
		fa.resumeErr = fmt.Errorf("codex session 01a27f90: %w (such as Codex Desktop)", adapter.ErrSessionLocked)
		return &resumeCountingAdapter{fakeAdapter: fa, n: &resumes}, nil
	})

	task, err := mgr.CreateTask("locked", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task.ID].nativeID = "01a27f90-d8ca-73e1-9307-8ad781c32ed2"
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task.ID, "hello"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return lastTimelineText(mgr, task.ID, "error") != ""
	})
	if n := resumes.Load(); n != 1 {
		t.Fatalf("a locked session must be tried once by manager, got %d resumes", n)
	}
	s, _ := mgr.Snapshot(task.ID)
	if s.NativeID != "01a27f90-d8ca-73e1-9307-8ad781c32ed2" {
		t.Fatalf("locked session must preserve nativeID, got %q", s.NativeID)
	}
	if msg := lastTimelineText(mgr, task.ID, "error"); msg != "codex session 01a27f90: session is currently open in another process (such as Codex Desktop)" {
		t.Fatalf("expected clean direct error without extra wrapper, got %q", msg)
	}
}
