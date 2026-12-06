package manager

import (
	"context"
	"os"
	"path/filepath"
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
