package store

import (
	"database/sql"
	"errors"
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
