package manager

import (
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

func TestKilledTaskNativeSessionStaysHidden(t *testing.T) {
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
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTurnDone}
		}, nil), nil
	})

	task, err := mgr.CreateTaskWithOptions("doomed", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "hi"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.NativeID != "" && s.Task.State == core.StateIdle
	})
	snap, _ := mgr.Snapshot(task.ID)
	native := snap.NativeID

	if err := mgr.KillTask(task.ID); err != nil {
		t.Fatalf("KillTask: %v", err)
	}

	before := time.Now().Add(-10 * time.Second)
	sessions := []discover.Session{
		{Harness: core.HarnessClaude, SessionID: native, UpdatedAt: before},
		{Harness: core.HarnessClaude, SessionID: "someone-else", UpdatedAt: before},
		{Harness: core.HarnessCodex, SessionID: native, UpdatedAt: before}, // same ID, other harness
	}
	got := mgr.withoutKilled(sessions)
	if len(got) != 2 || got[0].SessionID != "someone-else" || got[1].Harness != core.HarnessCodex {
		t.Fatalf("expected killed claude session hidden, got %+v", got)
	}
	if !mgr.IsKilledNative(core.HarnessClaude, native, before) {
		t.Fatalf("expected IsKilledNative for the killed session")
	}
	// Resumed in the native CLI after the kill -> shows up again.
	if mgr.IsKilledNative(core.HarnessClaude, native, time.Now().Add(5*time.Minute)) {
		t.Fatalf("expected newer native activity to un-hide a killed session")
	}

	// Survives a dxh restart (loaded from archived tasks in the store).
	mgr2, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager 2: %v", err)
	}
	defer mgr2.Close()
	if !mgr2.IsKilledNative(core.HarnessClaude, native, before) {
		t.Fatalf("expected killed session to stay hidden after restart")
	}
}
