package manager

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func journalOf(t *testing.T, st *store.Store) map[string]InterruptedWork {
	t.Helper()
	raw, _ := st.GetSetting(inflightWorkSettingKey)
	recs := map[string]InterruptedWork{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &recs); err != nil {
			t.Fatalf("journal is not JSON: %q", raw)
		}
	}
	return recs
}

// The journal follows live work: a turn dxh runs is in it while running and gone once done;
// a session waiting on the user never is; a clean shutdown clears it.
func TestInflightJournalFollowsOwnedTurns(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	mgr.RecoverInFlightWork()
	var mu sync.Mutex
	made := map[core.Harness]*fakeAdapter{}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}, nil)
		mu.Lock()
		made[h] = f
		mu.Unlock()
		return f, nil
	})
	dir := t.TempDir()
	busy, _ := mgr.CreateTaskWithOptions("busy", core.HarnessClaude, dir, "", "")
	asking, _ := mgr.CreateTaskWithOptions("asking", core.HarnessAgy, dir, "", "")
	_ = mgr.SendPrompt(busy.ID, "long job")
	_ = mgr.SendPrompt(asking.ID, "ask first")
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return made[core.HarnessClaude] != nil && made[core.HarnessAgy] != nil
	})
	made[core.HarnessAgy].events <- core.Event{Type: core.EventInputRequest,
		InputReq: &core.InputRequest{ID: "q1", Kind: core.InputKindQuestion, Title: "Proceed?"}}

	waitUntil(t, 2*time.Second, func() bool {
		j := journalOf(t, st)
		w, ok := j[busy.ID]
		_, asked := j[asking.ID]
		s, _ := mgr.Snapshot(asking.ID)
		return ok && w.Turn && !asked && s.Task.State == core.StateNeedsInput
	})

	made[core.HarnessClaude].events <- core.Event{Type: core.EventTurnDone}
	made[core.HarnessClaude].events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	waitUntil(t, 2*time.Second, func() bool { _, ok := journalOf(t, st)[busy.ID]; return !ok })

	_ = mgr.SendPrompt(busy.ID, "another long job")
	waitUntil(t, 2*time.Second, func() bool { _, ok := journalOf(t, st)[busy.ID]; return ok })
	mgr.Close()
	if j := journalOf(t, st); len(j) != 0 {
		t.Fatalf("a clean shutdown should clear the journal, got %+v", j)
	}
}

// Work left in the journal (dxh died without shutting down) is recovered on the next TUI
// start as crash records that resume by themselves; CLI managers never touch the journal.
func TestCrashLeftoversAreRecoveredOnStart(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	dir := t.TempDir()
	turnTask, _ := mgr.CreateTaskWithOptions("turn", core.HarnessClaude, dir, "", "")
	bgTask, _ := mgr.CreateTaskWithOptions("bg", core.HarnessClaude, dir, "", "")
	mgr.Close()

	at := time.Now().Add(-time.Minute)
	j := map[string]InterruptedWork{
		turnTask.ID: {At: at, Harness: core.HarnessClaude, Reason: reasonCrash, Turn: true, AutoResume: true},
		bgTask.ID: {At: at, Harness: core.HarnessClaude, Reason: reasonCrash, AutoResume: true,
			Subagents: []core.SubagentInfo{{ID: "agent1", Role: "Reviewer", Status: "running"}}},
		"t_gone": {At: at, Harness: core.HarnessClaude, Reason: reasonCrash, Turn: true, AutoResume: true},
	}
	b, _ := json.Marshal(j)
	_ = st.SetSetting(inflightWorkSettingKey, string(b))

	// A CLI command sharing the database (no claim) leaves the journal alone.
	cli, _ := New(st, "")
	cli.Close()
	if got := journalOf(t, st); len(got) != 3 {
		t.Fatalf("a CLI manager must not touch the journal, got %+v", got)
	}

	tui, _ := New(st, "")
	defer tui.Close()
	if n := tui.RecoverInFlightWork(); n != 2 {
		t.Fatalf("expected 2 sessions recovered, got %d", n)
	}
	w, ok := tui.InterruptedWork(turnTask.ID)
	if !ok || !w.Turn || !w.AutoResume || w.Reason != reasonCrash {
		t.Fatalf("expected the crashed turn recorded for pickup, got ok=%v %+v", ok, w)
	}
	if !strings.Contains(resumePrompt(w), "previous turn was interrupted") {
		t.Fatalf("resume prompt should mention the turn: %s", resumePrompt(w))
	}
	if w, ok := tui.InterruptedWork(bgTask.ID); !ok || len(w.Subagents) != 1 {
		t.Fatalf("expected the crashed background agent recorded, got ok=%v %+v", ok, w)
	}
	if got := tui.PendingAutoResume(); got != 2 {
		t.Fatalf("expected both picked back up automatically, got %d", got)
	}
	waitUntil(t, 2*time.Second, func() bool { return len(journalOf(t, st)) == 0 }) // cleared after the records land
}

// A panic / kill exit (MarkUncleanExit) records a running turn like a reload does.
func TestUncleanExitRecordsRunningTurn(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	var mu sync.Mutex
	var made []*fakeAdapter
	mgr.SetAdapterFactory(bgFactory(false, &made, &mu)) // turn never finishes
	task, _ := mgr.CreateTaskWithOptions("plain", core.HarnessClaude, t.TempDir(), "", "")
	_ = mgr.SendPrompt(task.ID, "long job")
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Task.State == core.StateRunning })
	mgr.MarkUncleanExit()
	mgr.Close()

	mgr2, _ := New(st, "")
	defer mgr2.Close()
	w, ok := mgr2.InterruptedWork(task.ID)
	if !ok || !w.Turn || !w.AutoResume || w.Reason != reasonCrash {
		t.Fatalf("expected the running turn recorded as a crash for pickup, got ok=%v %+v", ok, w)
	}
}

// Stale records are dropped deterministically: a turn-only record the user has since sent a
// new prompt past, or a legacy one from a quit; background work outlives a newer prompt but
// loses the stale "turn was interrupted" part. Drops are purged from the store.
func TestLoadDropsSupersededAndLegacyTurnRecords(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	var mu sync.Mutex
	var made []*fakeAdapter
	mgr.SetAdapterFactory(bgFactory(true, &made, &mu))
	dir := t.TempDir()
	fresh, _ := mgr.CreateTaskWithOptions("fresh", core.HarnessClaude, dir, "", "")
	moved, _ := mgr.CreateTaskWithOptions("moved-on", core.HarnessClaude, dir, "", "")
	legacy, _ := mgr.CreateTaskWithOptions("legacy", core.HarnessAgy, dir, "", "")
	withBg, _ := mgr.CreateTaskWithOptions("bg", core.HarnessClaude, dir, "", "")
	for _, id := range []string{moved.ID, withBg.ID} {
		_ = mgr.SendPrompt(id, "a newer prompt")
	}
	waitUntil(t, 2*time.Second, func() bool {
		a, _ := mgr.Snapshot(moved.ID)
		b, _ := mgr.Snapshot(withBg.ID)
		return a.Task.State == core.StateIdle && b.Task.State == core.StateIdle && len(made) == 2
	})
	mgr.Close()

	before := time.Now().Add(-time.Hour) // the interruption predates the newer prompts
	recs := map[string]InterruptedWork{
		fresh.ID:  {At: before, Harness: core.HarnessClaude, Reason: reasonReload, Turn: true, AutoResume: true},
		moved.ID:  {At: before, Harness: core.HarnessClaude, Reason: reasonReload, Turn: true, AutoResume: true},
		legacy.ID: {At: before, Harness: core.HarnessAgy, Reason: reasonRestart, Turn: true, AutoResume: true},
		withBg.ID: {At: before, Harness: core.HarnessClaude, Reason: reasonRestart, Turn: true,
			Subagents: []core.SubagentInfo{{ID: "agent1", Status: "running"}}},
	}
	b, _ := json.Marshal(recs)
	_ = st.SetSetting(interruptedWorkSettingKey, string(b))

	// A CLI command sharing the database drops stale records in memory but never rewrites them.
	cli, _ := New(st, "")
	cli.Close()
	if raw, _ := st.GetSetting(interruptedWorkSettingKey); !strings.Contains(raw, legacy.ID) {
		t.Fatalf("a manager that didn't claim the journal must not rewrite the records, got %s", raw)
	}

	mgr2, _ := New(st, "")
	mgr2.RecoverInFlightWork() // the TUI persists the purge when it claims the journal
	for id, want := range map[string]bool{fresh.ID: true, moved.ID: false, legacy.ID: false, withBg.ID: true} {
		if _, ok := mgr2.InterruptedWork(id); ok != want {
			t.Fatalf("record for %s kept=%v, want %v", id, ok, want)
		}
	}
	if w, _ := mgr2.InterruptedWork(withBg.ID); w.Turn || len(w.Subagents) != 1 {
		t.Fatalf("background record should keep its agent but drop the superseded turn: %+v", w)
	}
	mgr2.Close() // flush the purge

	raw, _ := st.GetSetting(interruptedWorkSettingKey)
	if strings.Contains(raw, moved.ID) || strings.Contains(raw, legacy.ID) {
		t.Fatalf("dropped records should be purged from the store, got %s", raw)
	}
}

// A crash on top of work an earlier quit stopped: the journal's crashed turn is merged into
// the old record (not skipped), and the whole thing resumes by itself.
func TestRecoverMergesIntoEarlierQuitRecord(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	task, _ := mgr.CreateTaskWithOptions("x", core.HarnessClaude, t.TempDir(), "", "")
	mgr.Close()

	old := map[string]InterruptedWork{task.ID: {At: time.Now().Add(-time.Hour), Harness: core.HarnessClaude, Reason: reasonRestart,
		BgTasks: []core.BgTaskInfo{{ID: "shell1", Command: "npm run dev"}}}}
	b, _ := json.Marshal(old)
	_ = st.SetSetting(interruptedWorkSettingKey, string(b))
	crash := map[string]InterruptedWork{task.ID: {Harness: core.HarnessClaude, Reason: reasonCrash, Turn: true, AutoResume: true,
		Subagents: []core.SubagentInfo{{ID: "agent1", Status: "running"}}}}
	b, _ = json.Marshal(crash)
	_ = st.SetSetting(inflightWorkSettingKey, string(b))

	tui, _ := New(st, "")
	defer tui.Close()
	if n := tui.RecoverInFlightWork(); n != 1 {
		t.Fatalf("expected the crashed session recovered, got %d", n)
	}
	w, ok := tui.InterruptedWork(task.ID)
	if !ok || !w.Turn || !w.AutoResume || w.Reason != reasonCrash || len(w.Subagents) != 1 || len(w.BgTasks) != 1 {
		t.Fatalf("expected the crash merged with the earlier stopped shell, got ok=%v %+v", ok, w)
	}
}

// An unclean exit resumes what it stops, but leaves work an earlier quit stopped for /reload.
func TestUncleanExitLeavesEarlierQuitRecordsAlone(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	task, _ := mgr.CreateTaskWithOptions("x", core.HarnessClaude, t.TempDir(), "", "")
	mgr.Close()
	old := map[string]InterruptedWork{task.ID: {At: time.Now(), Harness: core.HarnessClaude, Reason: reasonRestart,
		BgTasks: []core.BgTaskInfo{{ID: "shell1", Command: "npm run dev"}}}}
	b, _ := json.Marshal(old)
	_ = st.SetSetting(interruptedWorkSettingKey, string(b))

	mgr2, _ := New(st, "")
	mgr2.MarkUncleanExit()
	mgr2.Close()
	mgr3, _ := New(st, "")
	defer mgr3.Close()
	if w, ok := mgr3.InterruptedWork(task.ID); !ok || w.AutoResume {
		t.Fatalf("work an earlier quit stopped should still wait for /reload, got ok=%v %+v", ok, w)
	}
}

// A turn dxh only observed (another process drove it) is never recorded, even on a reload.
func TestReloadSkipsObservedTurn(t *testing.T) {
	st, _ := store.Open(":memory:")
	defer st.Close()
	mgr, _ := New(st, "")
	var mu sync.Mutex
	var made []*fakeAdapter
	mgr.SetAdapterFactory(bgFactory(false, &made, &mu))
	task, _ := mgr.CreateTaskWithOptions("x", core.HarnessAgy, t.TempDir(), "", "")
	_ = mgr.SendPrompt(task.ID, "go")
	waitUntil(t, 2*time.Second, func() bool { s, _ := mgr.Snapshot(task.ID); return s.Task.State == core.StateRunning })
	mgr.mu.Lock()
	mgr.tasks[task.ID].externalActive = true // the poller saw another process driving it
	mgr.mu.Unlock()
	mgr.SetResumeAfterRestart(true)
	mgr.Close()

	mgr2, _ := New(st, "")
	defer mgr2.Close()
	if w, ok := mgr2.InterruptedWork(task.ID); ok {
		t.Fatalf("an observed turn must not be recorded for pickup: %+v", w)
	}
}

// reloadWithTranscript runs a reload over a session mid-turn whose Claude transcript is
// written by `write` (before or after dxh stopped the harness), and returns the restarted
// manager with that session's native ID restored.
func reloadWithTranscript(t *testing.T, writeBeforeStop bool) (*Manager, string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	st, _ := store.Open(":memory:")
	t.Cleanup(func() { st.Close() })
	mgr, _ := New(st, "")
	var mu sync.Mutex
	var made []*fakeAdapter
	mgr.SetAdapterFactory(bgFactory(false, &made, &mu)) // turn never finishes
	task, _ := mgr.CreateTaskWithOptions("x", core.HarnessClaude, t.TempDir(), "", "")
	_ = mgr.SendPrompt(task.ID, "long job")
	// Running is set before the harness attaches; wait for the attached process, which is
	// what a reload stops and waits for (a session still launching isn't stamped).
	waitUntil(t, 2*time.Second, func() bool {
		mgr.mu.RLock()
		defer mgr.mu.RUnlock()
		mt := mgr.tasks[task.ID]
		return mt.liveAdapter != nil && mt.task.State == core.StateRunning
	})

	dir := filepath.Join(home, ".claude", "projects", "proj")
	_ = os.MkdirAll(dir, 0o755)
	transcript := filepath.Join(dir, "native-claude.jsonl") // the fake adapter's session ID
	if writeBeforeStop {
		_ = os.WriteFile(transcript, []byte("{}\n"), 0o644) // the harness's own last write
	}
	mgr.SetResumeAfterRestart(true)
	mgr.Close()
	if !writeBeforeStop {
		time.Sleep(10 * time.Millisecond)
		_ = os.WriteFile(transcript, []byte("{}\n"), 0o644) // someone else, after dxh stopped it
	}

	mgr2, _ := New(st, "")
	t.Cleanup(mgr2.Close)
	mgr2.SetAdapterFactory(bgFactory(false, &made, &mu))
	mgr2.mu.Lock()
	mgr2.tasks[task.ID].nativeID = "native-claude" // the Claude session the transcript belongs to
	mgr2.mu.Unlock()
	return mgr2, task.ID, transcript
}

// A reload stops the harness itself, so the transcript's last writes — moments ago — are
// that process's own: the pickup goes through at once instead of waiting them out.
func TestReloadPickupDoesNotWaitOnItsOwnLastWrites(t *testing.T) {
	mgr2, taskID, _ := reloadWithTranscript(t, true)
	if w, _ := mgr2.InterruptedWork(taskID); w.Settled.IsZero() {
		t.Fatalf("a reload should stamp when its harness had stopped: %+v", w)
	}
	if resumed, waiting, err := mgr2.ResumeAfterReload(); resumed != 1 || waiting != 0 || err != nil {
		t.Fatalf("expected an immediate pickup, got resumed=%d waiting=%d err=%v", resumed, waiting, err)
	}
}

// Written after dxh had stopped the harness means another process is driving the session:
// the pickup waits (keeping the record) instead of failing, and goes through once it settles.
func TestResumeWaitsWhileAnotherProcessWrites(t *testing.T) {
	mgr2, taskID, transcript := reloadWithTranscript(t, false)
	resumed, waiting, err := mgr2.ResumeAfterReload()
	if resumed != 0 || waiting != 1 || err != nil {
		t.Fatalf("expected the pickup to wait for the transcript, got resumed=%d waiting=%d err=%v", resumed, waiting, err)
	}
	if _, ok := mgr2.InterruptedWork(taskID); !ok {
		t.Fatalf("a waiting pickup must keep its record")
	}
	old := time.Now().Add(-time.Minute)
	_ = os.Chtimes(transcript, old, old)
	if resumed, waiting, err = mgr2.ResumeAfterReload(); resumed != 1 || waiting != 0 || err != nil {
		t.Fatalf("expected the pickup once the transcript settled, got resumed=%d waiting=%d err=%v", resumed, waiting, err)
	}
}

// After a crash nothing says the harness is gone (an orphan may still run), so a freshly
// written transcript still makes the pickup wait.
func TestCrashPickupStillWaitsForRecentTranscript(t *testing.T) {
	mgr2, taskID, transcript := reloadWithTranscript(t, true)
	mgr2.mu.Lock()
	w := mgr2.interrupted[taskID]
	w.Settled, w.Reason = time.Time{}, reasonCrash // as RecoverInFlightWork records it
	mgr2.interrupted[taskID] = w
	mgr2.mu.Unlock()
	now := time.Now()
	_ = os.Chtimes(transcript, now, now)
	if resumed, waiting, _ := mgr2.ResumeAfterReload(); resumed != 0 || waiting != 1 {
		t.Fatalf("expected a crash pickup to wait for a fresh transcript, got resumed=%d waiting=%d", resumed, waiting)
	}
}
