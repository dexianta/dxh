package manager

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

// flushPersist waits until every write queued so far has reached the store.
func flushPersist(m *Manager) {
	done := make(chan struct{})
	m.enqueuePersist(func() { close(done) })
	<-done
}

// The watcher re-hydrates a dormant task whenever its transcript changes. Changes that don't
// alter the hydrated history (tool output, bookkeeping rows) must not rebuild the timeline or
// rewrite the task's stored events; real new messages must still land.
func TestWatcherSkipsRewriteWhenHydratedHistoryUnchanged(t *testing.T) {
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

	tr := filepath.Join(t.TempDir(), "sess-w.jsonl")
	old := time.Now().Add(-time.Hour)
	write := func(body string, mod time.Time) {
		t.Helper()
		if err := os.WriteFile(tr, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(tr, mod, mod)
	}
	body := `{"type":"user","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"hello"}}` + "\n" +
		`{"type":"assistant","timestamp":"2026-12-01T10:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"hi there"}]}}` + "\n"
	write(body, old)

	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness: core.HarnessClaude, SessionID: "sess-w", Cwd: t.TempDir(), Transcript: tr,
	}, "")
	if err != nil {
		t.Fatalf("ImportSession: %v", err)
	}
	flushPersist(mgr)
	before, _ := st.ListEvents(task.ID, 0)
	if len(before) != 2 {
		t.Fatalf("imported events = %d, want 2", len(before))
	}

	// Tool output and a task notification: transcript changes, hydrated history doesn't.
	body += `{"type":"user","timestamp":"2026-12-01T10:00:06Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"x","content":"ok"}]}}` + "\n" +
		`{"type":"user","timestamp":"2026-12-01T10:00:07Z","message":{"role":"user","content":"<task-notification><task-id>b</task-id></task-notification>"}}` + "\n"
	write(body, old.Add(time.Minute))
	mgr.pollExternalOnce()
	flushPersist(mgr)
	after, _ := st.ListEvents(task.ID, 0)
	if len(after) != len(before) || after[0].Seq != before[0].Seq || after[len(after)-1].Seq != before[len(before)-1].Seq {
		t.Fatalf("unchanged history rewrote stored events: seqs %d..%d -> %d..%d (n=%d)",
			before[0].Seq, before[len(before)-1].Seq, after[0].Seq, after[len(after)-1].Seq, len(after))
	}

	// A real new message is still picked up, in memory and in the store.
	body += `{"type":"assistant","timestamp":"2026-12-01T10:01:00Z","message":{"role":"assistant","content":[{"type":"text","text":"second answer"}]}}` + "\n"
	write(body, old.Add(2*time.Minute))
	mgr.pollExternalOnce()
	flushPersist(mgr)
	snap, _ := mgr.Snapshot(task.ID)
	if last := snap.Timeline[len(snap.Timeline)-1]; last.Text != "second answer" {
		t.Fatalf("timeline last = %+v", last)
	}
	final, _ := st.ListEvents(task.ID, 0)
	if len(final) != 3 || final[2].Text != "second answer" {
		t.Fatalf("stored events after new message = %d (%+v)", len(final), final)
	}
}

func buildClaudeTranscript(turns int) string {
	var b strings.Builder
	for i := 0; i < turns; i++ {
		ts := fmt.Sprintf("2026-12-01T%02d:%02d:00Z", 10+(i/60), i%60)
		fmt.Fprintf(&b, `{"type":"user","timestamp":%q,"message":{"role":"user","content":"prompt %d"}}`+"\n", ts, i)
		fmt.Fprintf(&b, `{"type":"assistant","timestamp":%q,"message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{"command":"echo %d"}},{"type":"text","text":"reply %d"}]}}`+"\n", ts, i, i)
	}
	return b.String()
}

func TestLoadOlderHistoryFromTranscriptAndNeverShrinksOnPoll(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	tr := filepath.Join(t.TempDir(), "long.jsonl")
	body := buildClaudeTranscript(120)
	baseMod := time.Now().Add(-time.Hour)
	if err := os.WriteFile(tr, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(tr, baseMod, baseMod)

	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness: core.HarnessClaude, SessionID: "sess-long", Cwd: t.TempDir(), Transcript: tr,
	}, "")
	if err != nil {
		t.Fatalf("ImportSession: %v", err)
	}
	flushPersist(mgr)

	snap, ok := mgr.Snapshot(task.ID)
	if !ok {
		t.Fatal("missing task snapshot")
	}
	if !snap.HasOlderHistory {
		t.Fatalf("expected HasOlderHistory=true for 120-turn transcript")
	}
	if turns := countTimelineUserTurns(snap.Timeline); turns != discover.DefaultHydrateTurns {
		t.Fatalf("initial turns = %d, want %d", turns, discover.DefaultHydrateTurns)
	}

	// Load next older chunk (+50 turns -> 100 turns total).
	added, hasMore, err := mgr.LoadOlderHistory(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("LoadOlderHistory #1: %v", err)
	}
	if added == 0 || !hasMore {
		t.Fatalf("LoadOlderHistory #1: added=%d hasMore=%v, want >0 and true", added, hasMore)
	}
	snap, _ = mgr.Snapshot(task.ID)
	if turns := countTimelineUserTurns(snap.Timeline); turns != 100 {
		t.Fatalf("after first LoadOlderHistory: turns=%d, want 100", turns)
	}

	// External update appends turn 120; background watcher must NOT shrink 100 turns back to 50.
	body += `{"type":"user","timestamp":"2026-12-01T13:00:00Z","message":{"role":"user","content":"prompt 120"}}` + "\n" +
		`{"type":"assistant","timestamp":"2026-12-01T13:00:05Z","message":{"role":"assistant","content":[{"type":"text","text":"reply 120"}]}}` + "\n"
	if err := os.WriteFile(tr, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(tr, baseMod.Add(time.Minute), baseMod.Add(time.Minute))
	mgr.pollExternalOnce()
	flushPersist(mgr)

	snap, _ = mgr.Snapshot(task.ID)
	if turns := countTimelineUserTurns(snap.Timeline); turns < 100 {
		t.Fatalf("pollExternalOnce shrank loaded history to %d turns (want >=100)", turns)
	}

	// Load final older chunk -> reaches turn 0 and clears HasOlderHistory.
	added2, hasMore2, err := mgr.LoadOlderHistory(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("LoadOlderHistory #2: %v", err)
	}
	if added2 == 0 || hasMore2 {
		t.Fatalf("LoadOlderHistory #2: added=%d hasMore=%v, want >0 and false", added2, hasMore2)
	}
	snap, _ = mgr.Snapshot(task.ID)
	if snap.HasOlderHistory {
		t.Fatalf("expected HasOlderHistory=false after loading all turns")
	}
	if turns := countTimelineUserTurns(snap.Timeline); turns != 121 {
		t.Fatalf("expected all 121 turns, got %d", turns)
	}
}

func TestLoadOlderHistoryFromSQLiteBeyondStartupLimit(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	task := core.Task{
		ID:            "t_big_store",
		Name:          "big store",
		Cwd:           t.TempDir(),
		ActiveHarness: core.HarnessAgy,
		ActiveRunID:   "r_big_store",
		State:         core.StateIdle,
		CreatedAt:     time.Now().Add(-time.Hour),
		UpdatedAt:     time.Now(),
	}
	run := core.Run{ID: "r_big_store", TaskID: task.ID, Harness: core.HarnessAgy, Cwd: task.Cwd}
	if err := st.CreateTaskAndRun(task, run); err != nil {
		t.Fatal(err)
	}
	total := startupEventLimit + 120
	evs := make([]core.Event, 0, total)
	for i := 0; i < total; i++ {
		evs = append(evs, core.Event{
			TaskID:    task.ID,
			RunID:     run.ID,
			Harness:   core.HarnessAgy,
			Type:      core.EventUserMessage,
			Text:      fmt.Sprintf("turn-%d", i),
			Timestamp: time.Now().Add(-time.Duration(total-i) * time.Second),
		})
	}
	if err := st.AppendEvents(evs); err != nil {
		t.Fatal(err)
	}

	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	snap, ok := mgr.Snapshot(task.ID)
	if !ok {
		t.Fatal("missing snapshot")
	}
	if !snap.HasOlderHistory {
		t.Fatalf("expected HasOlderHistory=true when SQLite has >startupEventLimit events")
	}
	if len(snap.Timeline) != startupEventLimit {
		t.Fatalf("startup loaded %d items, want %d", len(snap.Timeline), startupEventLimit)
	}

	added, hasMore, err := mgr.LoadOlderHistory(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("LoadOlderHistory: %v", err)
	}
	if added != 120 || hasMore {
		t.Fatalf("LoadOlderHistory from SQLite: added=%d hasMore=%v, want 120 and false", added, hasMore)
	}
	snap, _ = mgr.Snapshot(task.ID)
	if len(snap.Timeline) != total || snap.Timeline[0].Text != "turn-0" {
		t.Fatalf("expected all %d items starting at turn-0, got len=%d first=%q", total, len(snap.Timeline), snap.Timeline[0].Text)
	}
}

func TestSyncHistoryHealsLegacy120Cap(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	tr := filepath.Join(t.TempDir(), "legacy.jsonl")
	if err := os.WriteFile(tr, []byte(buildClaudeTranscript(20)), 0o644); err != nil {
		t.Fatal(err)
	}
	// Make transcript mtime older than task.UpdatedAt so !transcriptNewer is true.
	old := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(tr, old, old)

	task := core.Task{
		ID:            "t_legacy",
		Name:          "legacy-120",
		Cwd:           t.TempDir(),
		ActiveHarness: core.HarnessClaude,
		ActiveRunID:   "r_legacy",
		State:         core.StateIdle,
		CreatedAt:     old,
		UpdatedAt:     time.Now(),
	}
	run := core.Run{ID: "r_legacy", TaskID: task.ID, Harness: core.HarnessClaude, NativeSessionID: "legacy-sess", Cwd: task.Cwd}
	if err := st.CreateTaskAndRun(task, run); err != nil {
		t.Fatal(err)
	}
	// Persist 120 items with 0 user turns (matching what the old 120-item cap produced).
	evs := make([]core.Event, 0, 120)
	for i := 0; i < 110; i++ {
		evs = append(evs, core.Event{TaskID: task.ID, RunID: run.ID, Harness: core.HarnessClaude, Type: core.EventToolActivity, ToolID: fmt.Sprintf("hist-%d", i), ToolName: "Bash", ToolState: core.ToolCompleted})
	}
	for i := 0; i < 10; i++ {
		evs = append(evs, core.Event{TaskID: task.ID, RunID: run.ID, Harness: core.HarnessClaude, Type: core.EventTextDelta, Text: fmt.Sprintf("snippet %d", i)})
	}
	if err := st.AppendEvents(evs); err != nil {
		t.Fatal(err)
	}

	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.mu.Lock()
	mgr.tasks[task.ID].transcriptPath = tr
	mgr.mu.Unlock()

	if _, err := mgr.SyncHistory(context.Background(), task.ID, false); err != nil {
		t.Fatalf("SyncHistory: %v", err)
	}
	flushPersist(mgr)

	snap, _ := mgr.Snapshot(task.ID)
	if turns := countTimelineUserTurns(snap.Timeline); turns != 20 {
		t.Fatalf("expected SyncHistory to heal legacy 120-cap session to 20 turns, got %d", turns)
	}
}
