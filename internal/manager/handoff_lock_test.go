package manager

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestContinuingOnAnotherHarnessWithSlowGitNeitherHangsNorBlocksOtherSessions(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nsleep 10\n"), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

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
	task, _ := mgr.CreateTask("slow", core.HarnessClaude, t.TempDir())
	other, _ := mgr.CreateTask("other", core.HarnessCodex, t.TempDir())

	var res ForkResult
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		var err error
		res, err = mgr.ForkTask(context.Background(), ContinueOnRequest(task.ID, core.HarnessCodex))
		done <- err
	}()

	// While git is "running", the manager lock must stay free for everyone else.
	time.Sleep(200 * time.Millisecond)
	snapDone := make(chan struct{})
	go func() { mgr.Snapshot(other.ID); close(snapDone) }()
	select {
	case <-snapDone:
	case <-time.After(300 * time.Millisecond):
		t.Fatalf("Snapshot blocked while a switch was waiting on git (lock held across git)")
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ForkTask: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("continuing on codex hung on a slow git")
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("switch took %v; git should be bounded by handoffGitTimeout", d)
	}
	if res.Task.ActiveHarness != core.HarnessCodex || res.Task.ID == task.ID {
		t.Fatalf("expected a new codex session, got %+v", res.Task)
	}
	if s, _ := mgr.Snapshot(task.ID); s.Task.ActiveHarness != core.HarnessClaude {
		t.Fatalf("the original session changed harness: %s", s.Task.ActiveHarness)
	}
}
