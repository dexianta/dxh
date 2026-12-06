package manager

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestWatcherDoesNotReparseUnchangedAgyTranscript(t *testing.T) {
	var parses int32
	orig := discoverAgySubagents
	discoverAgySubagents = func(p string) []core.SubagentInfo {
		atomic.AddInt32(&parses, 1)
		return orig(p)
	}
	defer func() { discoverAgySubagents = orig }()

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
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})
	task, _ := mgr.CreateTask("agy", core.HarnessAgy, t.TempDir())
	_ = mgr.SendPrompt(task.ID, "hi")
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Live && s.Task.State == core.StateIdle })

	tr := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(tr, []byte(`{"type":"USER_INPUT","content":"hi"}`+"\n"), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task.ID].transcriptPath = tr
	mgr.mu.Unlock()

	mgr.pollExternalOnce() // first sight of the file counts as a change
	base := atomic.LoadInt32(&parses)
	for i := 0; i < 5; i++ {
		mgr.pollExternalOnce()
	}
	if got := atomic.LoadInt32(&parses) - base; got != 0 {
		t.Fatalf("unchanged transcript re-parsed %d times in 5 polls", got)
	}

	// A real change is still picked up.
	later := time.Now().Add(time.Minute)
	if err := os.WriteFile(tr, []byte(`{"type":"USER_INPUT","content":"hi"}`+"\n"+`{"type":"PLANNER_RESPONSE","content":"ok"}`+"\n"), 0o644); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	_ = os.Chtimes(tr, later, later)
	mgr.pollExternalOnce()
	if got := atomic.LoadInt32(&parses) - base; got != 1 {
		t.Fatalf("a changed transcript should be parsed once, got %d", got)
	}
}
