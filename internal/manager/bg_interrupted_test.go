package manager

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// bgFactory returns fake adapters whose first prompt starts a turn; finishTurn controls
// whether the turn completes (TurnDone) or stays running.
func bgFactory(finishTurn bool, made *[]*fakeAdapter, mu *sync.Mutex) AdapterFactory {
	return func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if finishTurn {
				f.events <- core.Event{Type: core.EventTurnDone}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
			}
		}, nil)
		mu.Lock()
		*made = append(*made, f)
		mu.Unlock()
		return f, nil
	}
}

func TestRestartRecordsStoppedBackgroundWorkAndResumes(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var mu sync.Mutex
	var made []*fakeAdapter
	mgr.SetAdapterFactory(bgFactory(true, &made, &mu))

	task, err := mgr.CreateTaskWithOptions("pbi", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "launch helpers"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.Task.State == core.StateIdle && len(made) == 1
	})
	made[0].events <- core.Event{Type: core.EventBackground,
		Subagents: []core.SubagentInfo{{ID: "a9a9eb2b45fbf5cf3", Role: "Backend: Power BI workspace access", Status: "running"}},
		BgTasks:   []core.BgTaskInfo{{ID: "bash1", Command: "Start frontend dev server", FullCommand: "npm run dev"}}}
	waitUntil(t, 2*time.Second, func() bool { bg, subs := mgr.BackgroundWork(task.ID); return bg == 1 && subs == 1 })

	// /reload force or quit.
	mgr.Close()

	mgr2, err := New(st, "")
	if err != nil {
		t.Fatalf("New 2: %v", err)
	}
	defer mgr2.Close()
	var made2 []*fakeAdapter
	mgr2.SetAdapterFactory(bgFactory(true, &made2, &mu))

	w, ok := mgr2.InterruptedWork(task.ID)
	if !ok || w.Turn || len(w.Subagents) != 1 || len(w.BgTasks) != 1 || w.Harness != core.HarnessClaude {
		t.Fatalf("expected persisted stopped work, got ok=%v %+v", ok, w)
	}
	if mgr2.InterruptedSessions() != 1 {
		t.Fatalf("expected 1 interrupted session")
	}
	snap, _ := mgr2.Snapshot(task.ID)
	var note string
	for _, it := range snap.Timeline {
		if it.Kind == "system" && strings.HasPrefix(it.Text, "⏸ ") {
			note = it.Text
		}
	}
	for _, want := range []string{"dxh restart stopped", "Backend: Power BI workspace access", "Start frontend dev server", "/resume-bg"} {
		if !strings.Contains(note, want) {
			t.Fatalf("timeline note %q missing %q", note, want)
		}
	}

	// /resume-bg sends a prompt naming the agent ID (SendMessage resumes it) and the command.
	if _, err := mgr2.ResumeInterrupted(task.ID); err != nil {
		t.Fatalf("ResumeInterrupted: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		if len(made2) == 0 {
			return false
		}
		made2[0].mu.Lock()
		defer made2[0].mu.Unlock()
		return len(made2[0].prompts) == 1
	})
	made2[0].mu.Lock()
	prompt := made2[0].prompts[0]
	made2[0].mu.Unlock()
	for _, want := range []string{`SendMessage to "a9a9eb2b45fbf5cf3"`, "npm run dev", "dxh restart"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("resume prompt missing %q:\n%s", want, prompt)
		}
	}
	if _, ok := mgr2.InterruptedWork(task.ID); ok {
		t.Fatalf("record must be cleared after /resume-bg")
	}
	if _, err := mgr2.ResumeInterrupted(task.ID); err == nil {
		t.Fatalf("second /resume-bg should report nothing to resume")
	}
}

func TestRestartRecordsInterruptedTurn(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	var mu sync.Mutex
	var made []*fakeAdapter
	mgr.SetAdapterFactory(bgFactory(false, &made, &mu)) // turn never finishes
	task, _ := mgr.CreateTaskWithOptions("busy", core.HarnessCodex, t.TempDir(), "", "")
	_ = mgr.SendPrompt(task.ID, "long job")
	waitUntil(t, 2*time.Second, func() bool {
		mgr.mu.RLock()
		defer mgr.mu.RUnlock()
		mt := mgr.tasks[task.ID]
		return mt.liveAdapter != nil && mt.task.State == core.StateRunning
	})
	mgr.Close()

	mgr2, _ := New(st, "")
	defer mgr2.Close()
	w, ok := mgr2.InterruptedWork(task.ID)
	if !ok || !w.Turn {
		t.Fatalf("expected interrupted turn recorded, got ok=%v %+v", ok, w)
	}
	if got := resumePrompt(w); !strings.Contains(got, "previous turn was interrupted") {
		t.Fatalf("unexpected resume prompt: %s", got)
	}
}

func TestCrashWithBackgroundWorkIsRecordedAndClearedWhenWorkRestarts(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	defer mgr.Close()
	var mu sync.Mutex
	var made []*fakeAdapter
	mgr.SetAdapterFactory(bgFactory(true, &made, &mu))
	task, _ := mgr.CreateTaskWithOptions("crashy", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	_ = mgr.SendPrompt(task.ID, "go")
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Task.State == core.StateIdle && len(made) == 1 })
	made[0].events <- core.Event{Type: core.EventBackground, Subagents: []core.SubagentInfo{{ID: "agent1", Role: "Reviewer", Status: "running"}}}
	waitUntil(t, 2*time.Second, func() bool { _, subs := mgr.BackgroundWork(task.ID); return subs == 1 })

	_ = made[0].Close() // process died on its own
	waitUntil(t, 2*time.Second, func() bool { _, ok := mgr.InterruptedWork(task.ID); return ok })
	w, _ := mgr.InterruptedWork(task.ID)
	if w.Reason != "claude exited" || len(w.Subagents) != 1 {
		t.Fatalf("unexpected crash record %+v", w)
	}

	// Claude restarts the agent on its own → the record is no longer actionable.
	_ = mgr.SendPrompt(task.ID, "continue")
	waitUntil(t, 2*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(made) == 2 })
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Task.State == core.StateIdle })
	made[1].events <- core.Event{Type: core.EventBackground, Subagents: []core.SubagentInfo{{ID: "agent1", Role: "Reviewer", Status: "running"}}}
	waitUntil(t, 2*time.Second, func() bool { _, ok := mgr.InterruptedWork(task.ID); return !ok })

	// Killing a session drops any record.
	made[1].events <- core.Event{Type: core.EventBackground}
	if err := mgr.KillTask(task.ID); err != nil {
		t.Fatalf("KillTask: %v", err)
	}
	if mgr.InterruptedSessions() != 0 {
		t.Fatalf("expected no records after kill")
	}
}
