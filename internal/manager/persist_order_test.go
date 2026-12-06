package manager

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

func persistQueueLen(m *Manager) int {
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	return len(m.persistQueue)
}

// A task save queued by the event pump (a snapshot taken before the rename) must not undo a
// rename that happens while it is still waiting in the persist queue.
func TestQueuedTaskSaveDoesNotUndoRename(t *testing.T) {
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

	var mu sync.Mutex
	var fa *fakeAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		a := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		mu.Lock()
		fa = a
		mu.Unlock()
		return a, nil
	})
	task, err := mgr.CreateTask("old-name", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "hi"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle && len(s.Timeline) > 0
	})
	flushPersist(mgr)

	// Hold the persist worker, then let the pump queue a task save captured with the old name.
	release := make(chan struct{})
	mgr.enqueuePersist(func() { <-release })
	waitUntil(t, time.Second, func() bool { return persistQueueLen(mgr) == 0 })
	mu.Lock()
	live := fa
	mu.Unlock()
	live.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	waitUntil(t, 2*time.Second, func() bool { return persistQueueLen(mgr) >= 1 })

	if err := mgr.RenameTask(task.ID, "new-name"); err != nil {
		t.Fatalf("RenameTask: %v", err)
	}
	close(release)
	flushPersist(mgr)

	got, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.Name != "new-name" {
		t.Fatalf("a stale queued save overwrote the rename: stored name %q", got.Name)
	}
}

// The user's prompt is written to history after whatever the previous turn still has queued,
// so a reload shows it after the answer it follows rather than before.
func TestPromptPersistsAfterQueuedHistory(t *testing.T) {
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
		return newFakeAdapter(h, nil, nil), nil
	})
	task, err := mgr.CreateTask("order", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	flushPersist(mgr)

	release := make(chan struct{})
	mgr.enqueuePersist(func() { <-release })
	waitUntil(t, time.Second, func() bool { return persistQueueLen(mgr) == 0 })
	// An earlier note, queued (but not yet written) before the user sends.
	mgr.mu.Lock()
	runID := mgr.tasks[task.ID].task.ActiveRunID
	mgr.mu.Unlock()
	earlier := core.Event{TaskID: task.ID, RunID: runID, Harness: core.HarnessClaude, Type: core.EventSystemNote, Text: "earlier", Timestamp: time.Now()}
	mgr.enqueuePersist(func() { _, _ = st.AppendEvent(earlier) })

	if err := mgr.SendPrompt(task.ID, "later prompt"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	close(release)
	flushPersist(mgr)

	evs, err := st.ListEvents(task.ID, 50)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	iEarlier, iPrompt := -1, -1
	for i, ev := range evs {
		switch {
		case ev.Type == core.EventSystemNote && ev.Text == "earlier":
			iEarlier = i
		case ev.Type == core.EventUserMessage && ev.Text == "later prompt":
			iPrompt = i
		}
	}
	if iEarlier < 0 || iPrompt < 0 || iPrompt < iEarlier {
		t.Fatalf("prompt must be stored after earlier queued history: earlier=%d prompt=%d", iEarlier, iPrompt)
	}
}

// Re-hydrating a session rewrites its stored history through the ordered queue, so writes
// still queued from before (stale for the new history) can't land on top of the rewrite.
func TestSyncHistoryRewriteIsOrderedWithQueuedWrites(t *testing.T) {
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

	tr := filepath.Join(t.TempDir(), "sess-o.jsonl")
	body := `{"type":"user","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"hello"}}` + "\n" +
		`{"type":"assistant","timestamp":"2026-12-01T10:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"hi there"}]}}` + "\n"
	if err := os.WriteFile(tr, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness: core.HarnessClaude, SessionID: "sess-o", Cwd: t.TempDir(), Transcript: tr,
	}, "")
	if err != nil {
		t.Fatalf("ImportSession: %v", err)
	}
	flushPersist(mgr)

	release := make(chan struct{})
	mgr.enqueuePersist(func() { <-release })
	waitUntil(t, time.Second, func() bool { return persistQueueLen(mgr) == 0 })
	stale := core.Event{TaskID: task.ID, Harness: core.HarnessClaude, Type: core.EventSystemNote, Text: "stale", Timestamp: time.Now()}
	mgr.enqueuePersist(func() { _, _ = st.AppendEvent(stale) })

	if _, err := mgr.SyncHistory(context.Background(), task.ID, true); err != nil {
		t.Fatalf("SyncHistory: %v", err)
	}
	close(release)
	flushPersist(mgr)

	evs, _ := st.ListEvents(task.ID, 0)
	for _, ev := range evs {
		if ev.Text == "stale" {
			t.Fatalf("a write queued before the rewrite survived it: %+v", evs)
		}
	}
	if len(evs) != 2 {
		t.Fatalf("stored events = %d, want the 2 hydrated ones", len(evs))
	}
}
