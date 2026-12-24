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

// claudeTranscript writes a claude transcript with n turns, "<label> question i" /
// "<label> answer i", last modified at mod.
func claudeTranscript(t *testing.T, path, label string, n int, mod time.Time) {
	t.Helper()
	var b strings.Builder
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		ts := base.Add(time.Duration(i) * time.Minute)
		fmt.Fprintf(&b, `{"type":"user","timestamp":%q,"message":{"role":"user","content":"%s question %d"}}`+"\n", ts.Format(time.RFC3339), label, i)
		fmt.Fprintf(&b, `{"type":"assistant","timestamp":%q,"message":{"role":"assistant","content":[{"type":"text","text":"%s answer %d"}]}}`+"\n", ts.Add(5*time.Second).Format(time.RFC3339), label, i)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func timelineHas(items []TimelineItem, text string) bool {
	for _, it := range items {
		if strings.Contains(it.Text, text) {
			return true
		}
	}
	return false
}

// attachThread gives a session's current run the native thread its harness would have started.
func attachThread(t *testing.T, m *Manager, taskID, nativeID, transcript string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	mt := m.tasks[taskID]
	mt.nativeID = nativeID
	mt.transcriptPath = transcript
	for i := range mt.runs {
		if mt.runs[i].ID == mt.task.ActiveRunID {
			mt.runs[i].NativeSessionID = nativeID
			if err := m.store.UpdateRunSessionID(mt.runs[i].ID, nativeID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A session whose thread didn't start with it (a fork carrying the source's conversation, or
// one that was compacted) shows what came before its thread, and rebuilding the thread from its
// transcript must leave that alone: on Ctrl+R, when the transcript changes, and after a restart.
func TestReloadingAThreadKeepsWhatCameBeforeIt(t *testing.T) {
	setup := map[string]func(t *testing.T, m *Manager, src core.Task) core.Task{
		"fork to another harness": func(t *testing.T, m *Manager, src core.Task) core.Task {
			res, err := m.ForkTask(context.Background(), ForkRequest{SourceTaskID: src.ID, Harness: core.HarnessClaude, CarryContext: true})
			if err != nil {
				t.Fatalf("ForkTask: %v", err)
			}
			return res.Task
		},
		"compact": func(t *testing.T, m *Manager, src core.Task) core.Task {
			if err := m.CompactTask(src.ID, ""); err != nil {
				t.Fatalf("CompactTask: %v", err)
			}
			return src
		},
	}
	reload := map[string]func(t *testing.T, m *Manager, id, tr string){
		"ctrl+r": func(t *testing.T, m *Manager, id, _ string) {
			if _, err := m.SyncHistory(context.Background(), id, true); err != nil {
				t.Fatalf("SyncHistory: %v", err)
			}
		},
		"load older": func(t *testing.T, m *Manager, id, _ string) {
			if _, _, err := m.LoadOlderHistory(context.Background(), id); err != nil {
				t.Fatalf("LoadOlderHistory: %v", err)
			}
		},
		"transcript changed": func(t *testing.T, m *Manager, _, tr string) {
			m.pollExternalOnce()
			claudeTranscript(t, tr, "new", 12, time.Now().Add(-time.Minute))
			m.pollExternalOnce()
		},
	}
	for from, start := range setup {
		for how, again := range reload {
			t.Run(from+"/"+how, func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				dir := t.TempDir()
				db := filepath.Join(dir, "dxh.db")
				st, err := store.Open(db)
				if err != nil {
					t.Fatalf("open store: %v", err)
				}
				m, err := New(st, "")
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				old := filepath.Join(dir, "old.jsonl")
				claudeTranscript(t, old, "old", 3, time.Now().Add(-2*time.Hour))
				src, err := m.ImportSession(context.Background(), discover.Session{
					Harness: core.HarnessClaude, SessionID: "sess-old", Cwd: t.TempDir(), Transcript: old,
				}, "work")
				if err != nil {
					t.Fatalf("ImportSession: %v", err)
				}
				task := start(t, m, src)
				tr := filepath.Join(dir, "new.jsonl")
				claudeTranscript(t, tr, "new", 8, time.Now().Add(-time.Hour))
				attachThread(t, m, task.ID, "sess-new", tr)

				check := func(when string, m *Manager) {
					t.Helper()
					snap, _ := m.Snapshot(task.ID)
					for _, want := range []string{"old question 2", "old answer 2", "new question 7", "new answer 7"} {
						if !timelineHas(snap.Timeline, want) {
							t.Fatalf("%s: %q is gone from the chat (%d items)", when, want, len(snap.Timeline))
						}
					}
					var texts []string
					seen := map[string]int{}
					for _, it := range snap.Timeline {
						if it.Kind == "user" {
							texts = append(texts, it.Text)
							seen[it.Text]++
						}
					}
					for txt, n := range seen {
						if n > 1 {
							t.Fatalf("%s: %q shows %d times: %q", when, txt, n, texts)
						}
					}
					if !strings.HasPrefix(texts[0], "old") || !strings.HasPrefix(texts[len(texts)-1], "new") {
						t.Fatalf("%s: earlier conversation must come first: %q", when, texts)
					}
				}
				again(t, m, task.ID, tr)
				check("after the first reload", m)
				again(t, m, task.ID, tr)
				check("after the second reload", m)

				flushPersist(m)
				m.Close()
				st.Close()
				st2, err := store.Open(db)
				if err != nil {
					t.Fatal(err)
				}
				defer st2.Close()
				m2, err := New(st2, "")
				if err != nil {
					t.Fatal(err)
				}
				defer m2.Close()
				check("after a restart", m2)
				attachThread(t, m2, task.ID, "sess-new", tr)
				if _, err := m2.SyncHistory(context.Background(), task.ID, true); err != nil {
					t.Fatal(err)
				}
				check("after a restart and ctrl+r", m2)
			})
		}
	}
}

// In older versions /switch moved a session between harnesses. Such a session stays on the harness
// it's on, and its threads on the others are listed as sessions of their own again. Who may
// open them still follows the session they came from.
func TestThreadsOnOtherHarnessesAreTheirOwnSessions(t *testing.T) {
	db := filepath.Join(t.TempDir(), "dxh.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	task := core.Task{ID: "t1", Name: "moved", Cwd: "/w", ActiveHarness: core.HarnessClaude, ActiveRunID: "r-claude", State: core.StateIdle, CreatedAt: now, UpdatedAt: now}
	run := func(id string, h core.Harness, native string) core.Run {
		return core.Run{ID: id, TaskID: "t1", Harness: h, NativeSessionID: native, Cwd: "/w", CreatedAt: now, UpdatedAt: now}
	}
	if err := st.CreateTaskAndRun(task, run("r-claude", core.HarnessClaude, "c-now")); err != nil {
		t.Fatal(err)
	}
	for _, r := range []core.Run{run("r-compacted", core.HarnessClaude, "c-before"), run("r-codex", core.HarnessCodex, "x-old")} {
		if err := st.CreateRun(r); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	defer m.Close()

	keys := m.AllLinkedNativeKeys()
	if !keys["claude:c-now"] || !keys["claude:c-before"] || keys["codex:x-old"] {
		t.Fatalf("threads hidden from the Catalog = %v", keys)
	}
	sessions := []discover.Session{{Harness: core.HarnessCodex, SessionID: "x-old"}, {Harness: core.HarnessClaude, SessionID: "c-now"}}
	m.annotateDiscovered(sessions)
	if sessions[0].DxhTaskID != "" || sessions[1].DxhTaskID != "t1" {
		t.Fatalf("discovered sessions = %+v", sessions)
	}
	if owner := m.AllLinkedNativeTasks()["codex:x-old"]; owner.ID != "t1" {
		t.Fatalf("codex thread's owner = %q", owner.ID)
	}
	opened, err := m.ImportSession(context.Background(), discover.Session{Harness: core.HarnessCodex, SessionID: "x-old", Cwd: t.TempDir()}, "")
	if err != nil || opened.ID == "t1" || opened.ActiveHarness != core.HarnessCodex {
		t.Fatalf("opening the codex thread gave %+v, %v", opened, err)
	}
	if owner := m.AllLinkedNativeTasks()["codex:x-old"]; owner.ID != opened.ID {
		t.Fatalf("once opened, the codex thread belongs to its own session, got %q", owner.ID)
	}
}

// /switch: a new session on the other harness that knows where the full conversation is.
func TestContinuingOnAnotherHarness(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := newTestMgr(t)
	tr := filepath.Join(t.TempDir(), "sess-src.jsonl")
	claudeTranscript(t, tr, "src", 4, time.Now().Add(-time.Hour))
	cwd := t.TempDir()
	src, err := m.ImportSession(context.Background(), discover.Session{Harness: core.HarnessClaude, SessionID: "sess-src", Cwd: cwd, Transcript: tr}, "work")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := m.Snapshot(src.ID)
	res, err := m.ForkTask(context.Background(), ContinueOnRequest(src.ID, core.HarnessCodex))
	if err != nil {
		t.Fatal(err)
	}
	if res.Task.ActiveHarness != core.HarnessCodex || res.Task.Cwd != src.Cwd || !res.UsedSharedFolder {
		t.Fatalf("new session = %+v", res)
	}
	for _, want := range []string{"src answer 3", tr} {
		if !strings.Contains(res.Task.PendingHandoff, want) {
			t.Fatalf("handoff lacks %q:\n%s", want, res.Task.PendingHandoff)
		}
	}
	after, _ := m.Snapshot(src.ID)
	if after.Task != before.Task || len(after.Timeline) != len(before.Timeline) {
		t.Fatalf("the original changed: %+v -> %+v", before.Task, after.Task)
	}

	// Mid-turn, two agents would work in the same folder at once.
	m.mu.Lock()
	m.tasks[src.ID].task.State = core.StateRunning
	m.mu.Unlock()
	if _, err := m.ForkTask(context.Background(), ContinueOnRequest(src.ID, core.HarnessCodex)); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("continuing a running session: %v", err)
	}
}

// A session an older /switch took claude → codex → claude shows the codex turns between its own.
// Rebuilding the claude thread keeps them, once, both on screen and in the store.
func TestReloadKeepsAnotherHarnessesTurnsInTheMiddle(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "dxh.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	task := core.Task{ID: "t1", Name: "moved", Cwd: dir, ActiveHarness: core.HarnessClaude, ActiveRunID: "r-claude", State: core.StateIdle, CreatedAt: now, UpdatedAt: now}
	if err := st.CreateTaskAndRun(task, core.Run{ID: "r-claude", TaskID: "t1", Harness: core.HarnessClaude, NativeSessionID: "c", Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateRun(core.Run{ID: "r-codex", TaskID: "t1", Harness: core.HarnessCodex, NativeSessionID: "x", Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	ev := func(run string, h core.Harness, text string) core.Event {
		return core.Event{TaskID: "t1", RunID: run, Harness: h, Type: core.EventUserMessage, Text: text, Timestamp: now}
	}
	if err := st.AppendEvents([]core.Event{
		ev("r-claude", core.HarnessClaude, "mine question 0"),
		ev("r-codex", core.HarnessCodex, "codex question"),
		ev("r-claude", core.HarnessClaude, "mine question 1"),
	}); err != nil {
		t.Fatal(err)
	}
	m, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	defer m.Close()
	tr := filepath.Join(dir, "c.jsonl")
	claudeTranscript(t, tr, "mine", 3, now.Add(-time.Hour))
	attachThread(t, m, "t1", "c", tr)
	for range 2 {
		if _, err := m.SyncHistory(context.Background(), "t1", true); err != nil {
			t.Fatal(err)
		}
	}
	flushPersist(m)
	var shown, stored []string
	snap, _ := m.Snapshot("t1")
	for _, it := range snap.Timeline {
		if it.Kind == "user" {
			shown = append(shown, it.Text)
		}
	}
	evs, _ := st.ListEvents("t1", 0)
	for _, e := range evs {
		if e.Type == core.EventUserMessage {
			stored = append(stored, e.Text)
		}
	}
	want := "codex question|mine question 0|mine question 1|mine question 2"
	if strings.Join(shown, "|") != want || strings.Join(stored, "|") != want {
		t.Fatalf("shown  %q\nstored %q\nwant   %s", shown, stored, want)
	}
}
