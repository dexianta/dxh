package manager

import (
	"testing"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestKilledTaskStaysKilledDespiteLateStaleWrite(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	task, _ := mgr.CreateTask("doomed", core.HarnessClaude, t.TempDir())
	snap, _ := mgr.Snapshot(task.ID)
	stale := snap.Task // a full-row snapshot taken before the kill (Archived=false)

	if err := mgr.KillTask(task.ID); err != nil {
		t.Fatalf("KillTask: %v", err)
	}
	// A write queued before the kill lands after it.
	stale.Name = "renamed-by-stale-write"
	if err := st.UpdateTask(stale); err != nil {
		t.Fatalf("stale UpdateTask: %v", err)
	}
	mgr.Close()

	mgr2, err := New(st, "")
	if err != nil {
		t.Fatalf("New 2: %v", err)
	}
	defer mgr2.Close()
	if _, ok := mgr2.Snapshot(task.ID); ok {
		t.Fatalf("killed task came back after restart")
	}
	got, err := st.GetTask(task.ID)
	if err != nil || got == nil || !got.Archived || got.Name != "doomed" {
		t.Fatalf("archived row must be untouched by the stale write, got %+v err=%v", got, err)
	}
}
