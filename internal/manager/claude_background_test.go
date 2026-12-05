package manager

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestClaudeBackgroundWorkIsProtected(t *testing.T) {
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
	var adapters []*fakeAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "ok: " + text}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		mu.Lock()
		adapters = append(adapters, f)
		mu.Unlock()
		return f, nil
	})
	var task core.Task
	isClosed := func(f *fakeAdapter) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.closed
	}
	stillLive := func(f *fakeAdapter) bool {
		mgr.mu.RLock()
		defer mgr.mu.RUnlock()
		return mgr.tasks[task.ID].liveAdapter == adapter.Adapter(f) && !isClosed(f)
	}
	adapterN := func(i int) *fakeAdapter {
		mu.Lock()
		defer mu.Unlock()
		if i >= len(adapters) {
			return nil
		}
		return adapters[i]
	}

	task, err = mgr.CreateTaskWithOptions("bg", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "start background work"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.Task.State == core.StateIdle && len(s.Timeline) >= 2
	})
	first := adapterN(0)

	// Claude reports a background shell + subagent after the turn ended.
	first.events <- core.Event{Type: core.EventBackground,
		BgTasks:   []core.BgTaskInfo{{ID: "bash1", Command: "sleep 60"}},
		Subagents: []core.SubagentInfo{{ID: "agent1", Role: "Review API", Status: "running"}}}
	waitUntil(t, 2*time.Second, func() bool {
		bg, subs := mgr.BackgroundWork(task.ID)
		return bg == 1 && subs == 1
	})
	if _, running, _ := mgr.Counts(); running != 1 {
		t.Fatalf("expected idle session with background work to count as running, got %d", running)
	}
	if blocked := mgr.ReloadBlockingSessions(); blocked != 1 {
		t.Fatalf("expected locally managed background work to block reload, got %d", blocked)
	}

	// 1. Transcript watcher: an idle-looking transcript change must not kill our adapter
	//    while background work runs (Claude writes the transcript itself when it wakes up).
	tr := filepath.Join(t.TempDir(), "claude.jsonl")
	if err := os.WriteFile(tr, []byte(`{"type":"user","message":{"role":"user","content":"hi"}}`+"\n"), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	old := time.Now().Add(-time.Minute)
	setQuiet := func() {
		mgr.mu.Lock()
		mt := mgr.tasks[task.ID]
		mt.transcriptPath = tr
		mt.lastFileMod = old
		mt.lastFileSize = 1
		mt.lastLocalTurnAt = old
		mt.lastAdapterEventAt = old
		mgr.mu.Unlock()
	}
	setQuiet()
	mgr.pollExternalOnce()
	if !stillLive(first) {
		t.Fatalf("watcher must not detach a Claude adapter with background work running")
	}

	// 2. Model change while background work runs is deferred, not applied by killing it.
	if err := mgr.SetTaskModelEffort(task.ID, "claude-sonnet-5-5", "medium"); err != nil {
		t.Fatalf("SetTaskModelEffort: %v", err)
	}
	if !stillLive(first) {
		t.Fatalf("model change must not kill background work")
	}
	if err := mgr.SendPrompt(task.ID, "check in while agents work"); err != nil {
		t.Fatalf("SendPrompt while subagent runs: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.Task.State == core.StateIdle && s.LastAssistant == "ok: check in while agents work" && len(s.QueuedPrompts) == 0
	})
	if _, subs := mgr.BackgroundWork(task.ID); subs != 1 || !stillLive(first) {
		t.Fatal("follow-up should complete on the original adapter while the subagent is still running")
	}

	// 3. Background work finishes; Claude's own transcript write right after its events is
	//    not mistaken for an external process.
	first.events <- core.Event{Type: core.EventBackground}
	waitUntil(t, 2*time.Second, func() bool {
		bg, subs := mgr.BackgroundWork(task.ID)
		return bg == 0 && subs == 0
	})
	mgr.mu.Lock()
	mt := mgr.tasks[task.ID]
	mt.transcriptPath = tr
	mt.lastFileMod = old
	mt.lastLocalTurnAt = old
	mgr.mu.Unlock()
	if err := os.WriteFile(tr, []byte(`{"type":"user","message":{"role":"user","content":"hi again"}}`+"\n"), 0o644); err != nil {
		t.Fatalf("rewrite transcript: %v", err)
	}
	mgr.pollExternalOnce()
	if !stillLive(first) {
		t.Fatalf("watcher must not treat our adapter's own fresh write as external")
	}

	// 4. Next prompt applies the deferred model change by relaunching once quiet.
	if err := mgr.SendPrompt(task.ID, "continue"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool { return adapterN(1) != nil && isClosed(first) })

	// 5. A genuinely external write (our adapter silent, no background work) still detaches.
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.Task.State == core.StateIdle
	})
	second := adapterN(1)
	setQuiet()
	if err := os.WriteFile(tr, []byte(`{"type":"user","message":{"role":"user","content":"from another terminal"}}`+"\n"), 0o644); err != nil {
		t.Fatalf("external write: %v", err)
	}
	mgr.pollExternalOnce()
	waitUntil(t, 2*time.Second, func() bool { return isClosed(second) })
}

func TestClaudeBackgroundStateClearedWhenAdapterExits(t *testing.T) {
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

	var fa *fakeAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fa = newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventBackground, BgTasks: []core.BgTaskInfo{{ID: "b1", Command: "watch"}}}
			f.events <- core.Event{Type: core.EventTurnDone}
		}, nil)
		return fa, nil
	})
	task, err := mgr.CreateTaskWithOptions("bg2", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "go"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool { bg, _ := mgr.BackgroundWork(task.ID); return bg == 1 })

	// Subprocess exits: its background state must not linger as a phantom.
	_ = fa.Close()
	waitUntil(t, 2*time.Second, func() bool { bg, _ := mgr.BackgroundWork(task.ID); return bg == 0 })
}
