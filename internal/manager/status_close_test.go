package manager

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// TestCloseLeavesTheStatusLineEmpty: quitting with a backlog of writes (slow SQLite, another
// dxh holding the lock) must still leave the tmux/shell status line empty, not showing a
// count that was queued before Close.
func TestCloseLeavesTheStatusLineEmpty(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	statusPath := filepath.Join(t.TempDir(), "status.txt")
	mgr, err := New(st, statusPath)
	if err != nil {
		t.Fatal(err)
	}
	task, err := mgr.CreateTask("busy", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	gate := make(chan struct{})
	mgr.enqueuePersist(func() { <-gate }) // a slow write holds up the queue
	mgr.mu.Lock()
	mgr.tasks[task.ID].task.State = core.StateRunning
	mgr.writeStatusFileLocked() // queued behind it: "●1"
	mgr.mu.Unlock()

	go func() {
		time.Sleep(100 * time.Millisecond)
		close(gate)
	}()
	mgr.Close()
	mgr.mu.Lock()
	mgr.tasks[task.ID].task.State = core.StateNeedsInput
	mgr.writeStatusFileLocked() // a recompute after Close
	mgr.mu.Unlock()
	time.Sleep(50 * time.Millisecond)

	if b, _ := os.ReadFile(statusPath); len(b) != 0 {
		t.Fatalf("after Close the status line should be empty, got %q", b)
	}
}

// TestNoStatusRecomputeWhileClosing: once Close has begun, a status recompute (say an
// adapter error from a dispatch Close cut short) doesn't put a count back on the line.
func TestNoStatusRecomputeWhileClosing(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	statusPath := filepath.Join(t.TempDir(), "status.txt")
	mgr, err := New(st, statusPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	task, err := mgr.CreateTask("busy", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	mgr.shuttingDown = true // as Close sets it, before it drains the queue
	mgr.tasks[task.ID].task.State = core.StateRunning
	mgr.writeStatusFileLocked()
	mgr.mu.Unlock()
	flushPersist(mgr)
	if b, _ := os.ReadFile(statusPath); len(b) != 0 {
		t.Fatalf("no status count should be written while closing, got %q", b)
	}
}
