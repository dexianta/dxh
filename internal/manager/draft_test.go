package manager

import (
	"testing"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestManagerDraftPersistenceAndLifecycle(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}

	task, err := mgr.CreateTask("draft-session", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Save + append persists in SQLite without queuing or modifying timeline.
	mgr.SaveDraft(task.ID, "first thought")
	mgr.AppendDraft(task.ID, "second thought")

	snap, ok := mgr.Snapshot(task.ID)
	if !ok || snap.Draft != "first thought\nsecond thought" {
		t.Fatalf("unexpected snapshot draft: %q", snap.Draft)
	}
	if len(snap.QueuedPrompts) != 0 || len(snap.Timeline) != 0 {
		t.Fatalf("saving draft must never queue or append to timeline: queued=%v timeline=%d", snap.QueuedPrompts, len(snap.Timeline))
	}
	mgr.Close()

	// Reload from the same store to prove SQLite persistence across restarts.
	mgr2, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	defer mgr2.Close()

	if got := mgr2.Draft(task.ID); got != "first thought\nsecond thought" {
		t.Fatalf("expected persisted draft after restart, got %q", got)
	}

	popped, ok := mgr2.PopDraft(task.ID)
	if !ok || popped != "first thought\nsecond thought" {
		t.Fatalf("PopDraft failed: ok=%v got=%q", ok, popped)
	}
	if got := mgr2.Draft(task.ID); got != "" {
		t.Fatalf("expected empty draft after pop, got %q", got)
	}
}
