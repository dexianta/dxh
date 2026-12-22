package manager

import (
	"errors"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
)

func TestQueuedSelectionAndDelivery(t *testing.T) {
	m := newTestMgr(t)
	parent, err := m.CreateTask("parent", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan agentTurnResult, 1)
	m.mu.Lock()
	mt := m.tasks[parent.ID]
	mt.queuePaused = true
	mt.queuedPrompts = []queuedPrompt{{id: "first", text: "same"}, {id: "second", text: "same", delivery: &agentDelivery{doneCh: done}}}
	m.mu.Unlock()
	s, _ := m.Snapshot(parent.ID)
	if len(s.QueuedPromptIDs) != 2 || s.QueuedPromptIDs[1] != "second" {
		t.Fatalf("snapshot: %v", s.QueuedPromptIDs)
	}
	if _, _, err := m.TakeQueuedPrompt(parent.ID, "first"); !errors.Is(err, ErrQueueChanged) {
		t.Fatalf("stale edit: %v", err)
	}
	if _, err := m.MoveQueuedPromptToSubagent(parent.ID, "first"); !errors.Is(err, ErrQueueChanged) {
		t.Fatalf("stale move: %v", err)
	}
	if _, err := m.MoveQueuedPromptToSubagent(parent.ID, "second"); err == nil {
		t.Fatal("moved an agent delivery")
	}
	if text, _, err := m.QueuedDraft(parent.ID, "second"); err != nil || text != "same" {
		t.Fatalf("draft: %q, %v", text, err)
	}
	select {
	case <-done:
		t.Fatal("reading a draft completed delivery")
	default:
	}
	if _, _, ok := m.PopQueuedPrompt(parent.ID); !ok {
		t.Fatal("legacy removal failed")
	}
	select {
	case r := <-done:
		if r.err == nil {
			t.Fatal("sender was told its turn succeeded")
		}
	default:
		t.Fatal("sender still waiting")
	}
	if _, _, err := m.TakeQueuedPrompt(parent.ID, "second"); !errors.Is(err, ErrQueueChanged) {
		t.Fatalf("removed another prompt: %v", err)
	}
}

func TestMoveReservesPromptUntilAccepted(t *testing.T) {
	m := newTestMgr(t)
	parent, err := m.CreateTask("parent", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, _ string) { f.events <- core.Event{Type: core.EventTurnDone} }, nil), nil
	})
	m.mu.Lock()
	mt := m.tasks[parent.ID]
	mt.queuePaused = true
	mt.queuedPrompts = []queuedPrompt{{id: "q", text: "work"}}
	m.mu.Unlock()
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() { <-start; _, err := m.MoveQueuedPromptToSubagent(parent.ID, "q"); results <- err }()
	}
	close(start)
	var successes, stale int
	for range 2 {
		select {
		case err := <-results:
			if err == nil {
				successes++
			} else if errors.Is(err, ErrQueueChanged) {
				stale++
			} else {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("deadlock moving prompt")
		}
	}
	if successes != 1 || stale != 1 {
		t.Fatalf("accepted=%d stale=%d", successes, stale)
	}
	s, _ := m.Snapshot(parent.ID)
	if len(s.QueuedPrompts) != 0 {
		t.Fatal("accepted prompt still queued")
	}
}

func TestMoveReleasesPromptOnFailure(t *testing.T) {
	m := newTestMgr(t)
	parent, err := m.CreateTask("parent", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	mt := m.tasks[parent.ID]
	mt.queuePaused = true
	mt.queuedPrompts = []queuedPrompt{{id: "q", text: " "}}
	m.mu.Unlock()
	if _, err := m.MoveQueuedPromptToSubagent(parent.ID, "q"); err == nil {
		t.Fatal("empty prompt accepted")
	}
	if text, _, err := m.TakeQueuedPrompt(parent.ID, "q"); err != nil || text != " " {
		t.Fatalf("failed move lost prompt: %q, %v", text, err)
	}
}
