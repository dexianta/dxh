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

	// a quit or crash.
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
	for _, want := range []string{"dxh restart stopped", "Backend: Power BI workspace access", "Start frontend dev server", "/reload to pick it back up"} {
		if !strings.Contains(note, want) {
			t.Fatalf("timeline note %q missing %q", note, want)
		}
	}

	// Resuming (what the next /reload does) sends a prompt naming the agent ID (SendMessage
	// resumes it) and the command.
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
		t.Fatalf("record must be cleared once resumed")
	}
	if _, err := mgr2.ResumeInterrupted(task.ID); err == nil {
		t.Fatalf("a second resume should report nothing to resume")
	}
}

// A /reload pauses work: background work and a turn actively running are recorded and picked
// back up, but a session idle or merely waiting on the user (NeedsInput) is never woken.
func TestReloadSkipsIdleAndNeedsInputButPausesRunningTurn(t *testing.T) {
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
	madeByH := make(map[core.Harness]*fakeAdapter)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}, nil)
		mu.Lock()
		madeByH[h] = f
		mu.Unlock()
		return f, nil
	})

	dir := t.TempDir()
	idleTask, _ := mgr.CreateTaskWithOptions("idle-sess", core.HarnessClaude, dir, "", "")
	askTask, _ := mgr.CreateTaskWithOptions("waiting-user", core.HarnessAgy, dir, "", "")
	turnOnlyTask, _ := mgr.CreateTaskWithOptions("plain-turn", core.HarnessCodex, dir, "", "")
	bgTask, _ := mgr.CreateTaskWithOptions("with-bg", core.HarnessClaude, dir, "", "")

	// Launch askTask, turnOnlyTask, and bgTask so all have live adapters.
	_ = mgr.SendPrompt(askTask.ID, "ask me first")
	_ = mgr.SendPrompt(turnOnlyTask.ID, "long job without bg")
	_ = mgr.SendPrompt(bgTask.ID, "spawn helper")
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return madeByH[core.HarnessAgy] != nil && madeByH[core.HarnessCodex] != nil && madeByH[core.HarnessClaude] != nil
	})
	// Put askTask into StateNeedsInput (waiting for user go-ahead, no bg work).
	madeByH[core.HarnessAgy].events <- core.Event{
		Type:     core.EventInputRequest,
		InputReq: &core.InputRequest{ID: "req-1", Kind: core.InputKindQuestion, Title: "Proceed?"},
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(askTask.ID)
		return s.Task.State == core.StateNeedsInput
	})
	// Give bgTask a running subagent while its turn is also running.
	madeByH[core.HarnessClaude].events <- core.Event{
		Type:      core.EventBackground,
		Subagents: []core.SubagentInfo{{ID: "sub-1", Role: "Helper", Status: "running"}},
	}
	waitUntil(t, 2*time.Second, func() bool {
		_, subs := mgr.BackgroundWork(bgTask.ID)
		return subs == 1
	})

	mgr.SetResumeAfterRestart(true)
	mgr.Close()

	mgr2, err := New(st, "")
	if err != nil {
		t.Fatalf("New 2: %v", err)
	}
	defer mgr2.Close()

	for _, id := range []string{idleTask.ID, askTask.ID} {
		if w, ok := mgr2.InterruptedWork(id); ok {
			t.Fatalf("idle / waiting-on-user task %s must NOT be recorded for reload resume: %+v", id, w)
		}
	}
	if w, ok := mgr2.InterruptedWork(turnOnlyTask.ID); !ok || !w.Turn || !w.AutoResume || !w.empty() {
		t.Fatalf("expected the running turn the reload cut off to be recorded for pickup, got ok=%v %+v", ok, w)
	}
	w, ok := mgr2.InterruptedWork(bgTask.ID)
	if !ok || !w.AutoResume || len(w.Subagents) != 1 || !w.Turn {
		t.Fatalf("expected bgTask with running subagent + running turn to be recorded with AutoResume=true and Turn=true, got ok=%v %+v", ok, w)
	}
	if got := mgr2.PendingAutoResume(); got != 2 {
		t.Fatalf("expected the running turn and the bg session pending auto-resume, got %d", got)
	}
	if got := resumePrompt(w); !strings.Contains(got, "Helper") || !strings.Contains(got, "previous turn was interrupted") {
		t.Fatalf("expected bgTask resume prompt to include subagent and running-turn context:\n%s", got)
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

func TestInterruptedNoteForReloadSaysItWillPickBackUp(t *testing.T) {
	w := InterruptedWork{Reason: "dxh reload", Harness: core.HarnessClaude, Turn: true, AutoResume: true}
	note := interruptedNoteText(w, true)
	if !strings.Contains(note, "dxh reload paused the running turn") || !strings.Contains(note, "picking it back up") {
		t.Fatalf("unexpected reload note %q", note)
	}
	if strings.Contains(note, "/reload to pick") {
		t.Fatalf("a reload note must not ask for another /reload: %q", note)
	}
	w.AutoResume = false
	w.Reason = "dxh restart"
	if note := interruptedNoteText(w, true); !strings.Contains(note, "/reload to pick it back up") {
		t.Fatalf("a quit/crash note should offer /reload: %q", note)
	}
}

// A quit or crash only records background work: a plain running turn it cut off is not
// recorded (only a /reload promises to pick turns back up).
func TestQuitDoesNotRecordTurnWithoutBgWork(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	var mu sync.Mutex
	var made []*fakeAdapter
	mgr.SetAdapterFactory(bgFactory(false, &made, &mu)) // turn never finishes
	task, _ := mgr.CreateTaskWithOptions("plain", core.HarnessClaude, t.TempDir(), "", "")
	_ = mgr.SendPrompt(task.ID, "long job")
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Task.State == core.StateRunning })
	mgr.Close()

	mgr2, _ := New(st, "")
	defer mgr2.Close()
	if w, ok := mgr2.InterruptedWork(task.ID); ok {
		t.Fatalf("a quit must not record a turn-only interruption: %+v", w)
	}
}
