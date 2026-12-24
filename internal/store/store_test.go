package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestStoreTaskRunAndEvents(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	defer s.Close()

	task := core.Task{
		ID:            "t1",
		Name:          "auth-refactor",
		Cwd:           "/tmp/repo",
		ActiveHarness: core.HarnessAgy,
		ActiveRunID:   "r1",
		State:         core.StateIdle,
	}
	if err := s.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	run := core.Run{
		ID:              "r1",
		TaskID:          "t1",
		Harness:         core.HarnessAgy,
		NativeSessionID: "sess-123",
		Cwd:             "/tmp/repo",
	}
	if err := s.CreateRun(run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	if _, err := s.AppendEvent(core.Event{
		TaskID:    "t1",
		RunID:     "r1",
		Harness:   core.HarnessAgy,
		Type:      core.EventUserMessage,
		Text:      "check auth.go",
		Timestamp: time.Now(),
	}); err != nil {
		t.Fatalf("AppendEvent 1: %v", err)
	}
	if _, err := s.AppendEvent(core.Event{
		TaskID:    "t1",
		RunID:     "r1",
		Harness:   core.HarnessAgy,
		Type:      core.EventTextDelta,
		Text:      "Looking into auth.go now.",
		Timestamp: time.Now(),
	}); err != nil {
		t.Fatalf("AppendEvent 2: %v", err)
	}

	task.State = core.StateNeedsInput
	task.AttentionNote = "Approve go test"
	if err := s.UpdateTask(task); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	got, err := s.GetTask("t1")
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.State != core.StateNeedsInput || got.AttentionNote != "Approve go test" {
		t.Fatalf("unexpected task state: %+v", got)
	}

	runs, err := s.ListRunsForTask("t1")
	if err != nil || len(runs) != 1 || runs[0].NativeSessionID != "sess-123" {
		t.Fatalf("unexpected runs: %+v err=%v", runs, err)
	}

	evs, err := s.ListEvents("t1", 10)
	if err != nil || len(evs) != 2 {
		t.Fatalf("unexpected events: len=%d err=%v", len(evs), err)
	}
	if evs[0].Type != core.EventUserMessage || evs[1].Text != "Looking into auth.go now." {
		t.Fatalf("unexpected event order/content: %+v", evs)
	}
}

func TestMigrateSavedDraftToNote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dxh.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	task := core.Task{ID: "source", Name: "Original session", Cwd: "/repo", ActiveHarness: core.HarnessCodex}
	if err := s.CreateTask(task); err != nil {
		t.Fatal(err)
	}
	const text = "First line\nSecond line"
	updated := time.Now()
	if _, err := s.db.Exec("INSERT INTO session_drafts (task_id, text, updated_at) VALUES (?, ?, ?)", task.ID, text, updated.UnixNano()); err != nil {
		t.Fatal(err)
	}
	s.Close()

	for range 2 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		items, err := s.ListParkedItems()
		if err != nil || len(items) != 1 {
			t.Fatalf("expected one migrated note, got %+v, %v", items, err)
		}
		note := items[0]
		if note.Kind != "note" || note.Title != "First line" || note.Note != text ||
			note.Cwd != task.Cwd || note.SourceTaskID != task.ID || !note.UpdatedAt.Equal(updated) {
			t.Fatalf("migration lost note content or source: %+v", note)
		}
		s.Close()
	}
}

func TestCreateTaskAndRunRollsBackOnRunError(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	task := core.Task{ID: "fresh", ActiveRunID: "first-run", ActiveHarness: core.HarnessCodex}
	run := core.Run{ID: "first-run", TaskID: "missing-parent", Harness: core.HarnessCodex}
	if err := s.CreateTaskAndRun(task, run); err == nil {
		t.Fatal("expected a foreign-key error for the run")
	}
	if _, err := s.GetTask(task.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("failed run creation should roll back the task, got %v", err)
	}
}

func TestReplaceAndAppendEventsInOneTransaction(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"a", "b"} {
		if err := st.CreateTaskAndRun(core.Task{ID: id, Name: id, Cwd: "/w", ActiveHarness: core.HarnessClaude, ActiveRunID: "r" + id, State: core.StateIdle},
			core.Run{ID: "r" + id, TaskID: id, Harness: core.HarnessClaude, Cwd: "/w"}); err != nil {
			t.Fatal(err)
		}
	}
	ev := func(task, text string) core.Event {
		return core.Event{TaskID: task, RunID: "r" + task, Harness: core.HarnessClaude, Type: core.EventTextDelta, Text: text}
	}
	if err := st.AppendEvents([]core.Event{ev("a", "a1"), ev("a", "a2"), ev("b", "b1")}); err != nil {
		t.Fatalf("AppendEvents: %v", err)
	}
	if err := st.ReplaceThreadEvents("a", "ra", []core.Event{ev("a", "new1"), ev("a", "new2"), ev("a", "new3")}); err != nil {
		t.Fatalf("ReplaceThreadEvents: %v", err)
	}
	a, _ := st.ListEvents("a", 0)
	b, _ := st.ListEvents("b", 0)
	if len(a) != 3 || a[0].Text != "new1" || a[2].Text != "new3" {
		t.Fatalf("task a events = %+v", a)
	}
	if len(b) != 1 || b[0].Text != "b1" {
		t.Fatalf("other task's events must be untouched: %+v", b)
	}
	if err := st.ReplaceThreadEvents("a", "ra", nil); err != nil {
		t.Fatal(err)
	}
	if a, _ := st.ListEvents("a", 0); len(a) != 0 {
		t.Fatalf("replace with nothing should clear: %d left", len(a))
	}

	// Another run's events aren't this thread's to replace, and stay ahead of it.
	earlier := ev("a", "earlier")
	earlier.RunID = "r-before"
	if err := st.AppendEvents([]core.Event{earlier, ev("a", "stale")}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceThreadEvents("a", "ra", []core.Event{ev("a", "fresh")}); err != nil {
		t.Fatal(err)
	}
	if a, _ := st.ListEvents("a", 0); len(a) != 2 || a[0].Text != "earlier" || a[1].Text != "fresh" {
		t.Fatalf("replacing a thread must keep what came before it: %+v", a)
	}
}

func TestListEventsZeroLimitReturnsAll(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreateTaskAndRun(
		core.Task{ID: "big", Name: "big", Cwd: "/w", ActiveHarness: core.HarnessClaude, ActiveRunID: "rbig", State: core.StateIdle},
		core.Run{ID: "rbig", TaskID: "big", Harness: core.HarnessClaude, Cwd: "/w"},
	); err != nil {
		t.Fatal(err)
	}
	const total = 650
	evs := make([]core.Event, 0, total)
	for i := 0; i < total; i++ {
		evs = append(evs, core.Event{
			TaskID:  "big",
			RunID:   "rbig",
			Harness: core.HarnessClaude,
			Type:    core.EventUserMessage,
			Text:    fmt.Sprintf("msg-%d", i),
		})
	}
	if err := st.AppendEvents(evs); err != nil {
		t.Fatal(err)
	}

	all, err := st.ListEvents("big", 0)
	if err != nil {
		t.Fatalf("ListEvents(0): %v", err)
	}
	if len(all) != total || all[0].Text != "msg-0" || all[total-1].Text != "msg-649" {
		t.Fatalf("ListEvents(0) got len=%d first=%q last=%q, want %d", len(all), all[0].Text, all[len(all)-1].Text, total)
	}

	tail, err := st.ListEvents("big", 25)
	if err != nil {
		t.Fatalf("ListEvents(25): %v", err)
	}
	if len(tail) != 25 || tail[0].Text != "msg-625" || tail[24].Text != "msg-649" {
		t.Fatalf("ListEvents(25) got len=%d first=%q last=%q", len(tail), tail[0].Text, tail[len(tail)-1].Text)
	}
}
