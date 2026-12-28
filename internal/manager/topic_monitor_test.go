package manager

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestTopicMonitorAutoSummarizesDebouncesAndDeduplicates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dbPath := filepath.Join(t.TempDir(), "dxh.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "Handled: " + core.StripTopicsPromptPrefix(text)}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})

	proj := t.TempDir()
	var (
		mu      sync.Mutex
		calls   int
		prompts []string
		taskID  string
	)
	mgr.SetTopicMonitorTimings(40*time.Millisecond, 40*time.Millisecond, time.Hour)
	mgr.SetTopicMonitorRunner(func(_ context.Context, _ core.Harness, prompt string) (string, string, error) {
		mu.Lock()
		calls++
		prompts = append(prompts, prompt)
		tid := taskID
		mu.Unlock()
		payload := map[string]any{
			"topics": []map[string]any{
				{
					"slug":      "backend-agent-loop",
					"title":     "Go Backend & Agent Loop",
					"status":    "active",
					"summary":   "SQLite FTS5 store and native agent loop built and verified.",
					"next_step": "Wire streaming frontend UI",
					"task_ids":  []string{tid, "t_hallucinated_foreign"},
					"decisions": []string{"Use SQLite FTS5 for local full-text search"},
					"log": map[string]any{
						"kind":    "milestone",
						"summary": "Core Go backend and agent loop race tests passing",
					},
				},
			},
		}
		b, _ := json.Marshal(payload)
		return "```json\n" + string(b) + "\n```", "FakeLLM", nil
	})
	mgr.StartTopicMonitor()

	// Create a task and send only 1 small Q&A turn — should NOT trigger summarization yet.
	task, err := mgr.CreateTask("lern-app", core.HarnessAgy, proj)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	taskID = task.ID
	mu.Unlock()

	if err := mgr.SendPrompt(task.ID, "what is FTS5?"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle && strings.Contains(s.LastAssistant, "what is FTS5")
	})
	time.Sleep(120 * time.Millisecond)
	mu.Lock()
	afterTurn1 := calls
	mu.Unlock()
	if afterTurn1 != 0 {
		t.Fatalf("1-turn trivial Q&A should not trigger background topic monitor, got %d calls", afterTurn1)
	}

	// Second turn pushes session past substantial threshold -> background monitor runs automatically!
	if err := mgr.SendPrompt(task.ID, "build the Go backend, FTS5 store, and agent loop"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		topic, entries, ok := mgr.GetHQTopic(HQProjectRoot(proj), "backend-agent-loop")
		return ok && topic.Slug == "backend-agent-loop" && len(entries) == 1
	})

	topic, entries, ok := mgr.GetHQTopic(HQProjectRoot(proj), "backend-agent-loop")
	if !ok {
		t.Fatal("expected backend-agent-loop topic")
	}
	if topic.Title != "Go Backend & Agent Loop" || topic.NextStep != "Wire streaming frontend UI" {
		t.Fatalf("unexpected topic fields: %+v", topic)
	}
	if len(topic.TaskIDs) != 1 || topic.TaskIDs[0] != task.ID {
		t.Fatalf("foreign/hallucinated task IDs must be filtered out, got %v", topic.TaskIDs)
	}
	if len(entries) != 1 || entries[0].Actor != "topic-monitor" {
		t.Fatalf("expected 1 monitor entry, got %+v", entries)
	}

	// Re-running RefreshHQTopics with identical LLM output must NOT duplicate log entries.
	if n, err := mgr.RefreshHQTopics(proj); err != nil || n != 1 {
		t.Fatalf("RefreshHQTopics = (%d, %v), want (1, nil)", n, err)
	}
	_, entries2, _ := mgr.GetHQTopic(HQProjectRoot(proj), "backend-agent-loop")
	if len(entries2) != 1 {
		t.Fatalf("duplicate log entry created on repeat refresh: %+v", entries2)
	}

	// Fingerprint persistence across server restart: a new Manager on the same DB with no new turns makes 0 LLM calls.
	mgr.Close()
	mgr2, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr2.Close()
	var restartCalls atomic.Int32
	mgr2.SetTopicMonitorTimings(20*time.Millisecond, 20*time.Millisecond, 30*time.Millisecond)
	mgr2.SetTopicMonitorRunner(func(_ context.Context, _ core.Harness, _ string) (string, string, error) {
		restartCalls.Add(1)
		return `{"topics":[]}`, "FakeLLM", nil
	})
	mgr2.StartTopicMonitor()
	time.Sleep(150 * time.Millisecond)
	if n := restartCalls.Load(); n != 0 {
		t.Fatalf("unchanged project should not re-call LLM after restart, got %d calls", n)
	}
}

func TestTopicMonitorPreservesManualDoneAndRespectsOffSetting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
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

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, _ string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "Done."}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})

	proj := t.TempDir()
	root := HQProjectRoot(proj)
	task, err := mgr.CreateTask("auth-work", core.HarnessClaude, proj)
	if err != nil {
		t.Fatal(err)
	}
	// Run 2 turns so task is substantial.
	for _, p := range []string{"plan auth", "implement auth"} {
		if err := mgr.SendPrompt(task.ID, p); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 2*time.Second, func() bool {
			s, ok := mgr.Snapshot(task.ID)
			return ok && s.Task.State == core.StateIdle
		})
	}

	// User manually marks the topic done AFTER the task's latest turn.
	time.Sleep(15 * time.Millisecond)
	doneStatus := core.HQTopicDone
	if _, err := mgr.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot: root,
		Slug:        "auth-work",
		Status:      &doneStatus,
		LinkTaskIDs: []string{task.ID},
	}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	mgr.SetTopicMonitorTimings(20*time.Millisecond, 20*time.Millisecond, 20*time.Millisecond)
	mgr.SetTopicMonitorRunner(func(_ context.Context, _ core.Harness, _ string) (string, string, error) {
		calls.Add(1)
		return `{"topics":[{"slug":"auth-work","title":"Auth Work","status":"active","summary":"Still active?","task_ids":["` + task.ID + `"]}]}`, "FakeLLM", nil
	})

	// Explicit refresh should NOT reopen manually-done topic without newer task activity.
	if _, err := mgr.RefreshHQTopics(proj); err != nil {
		t.Fatal(err)
	}
	got, _, ok := mgr.GetHQTopic(root, "auth-work")
	if !ok || got.Status != core.HQTopicDone {
		t.Fatalf("manually done topic should stay done without newer activity, got %+v", got)
	}

	// Turning auto monitor off prevents automatic background runs.
	if err := mgr.SaveSetting(TopicsAutoMonitorSetting, "off"); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	mgr.StartTopicMonitor()
	if err := mgr.SendPrompt(task.ID, "extra turn while off"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle
	})
	time.Sleep(120 * time.Millisecond)
	if calls.Load() != before {
		t.Fatalf("auto monitor ran while disabled: before=%d after=%d", before, calls.Load())
	}
}

func TestTopicMonitorCancelsInFlightCallOnClose(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, _ string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "ok"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})

	proj := t.TempDir()
	task, err := mgr.CreateTask("cancel-me", core.HarnessCodex, proj)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"step 1", "step 2"} {
		if err := mgr.SendPrompt(task.ID, p); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 2*time.Second, func() bool {
			s, ok := mgr.Snapshot(task.ID)
			return ok && s.Task.State == core.StateIdle
		})
	}

	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	mgr.SetTopicMonitorTimings(15*time.Millisecond, 15*time.Millisecond, 15*time.Millisecond)
	mgr.SetTopicMonitorRunner(func(ctx context.Context, _ core.Harness, _ string) (string, string, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		select {
		case cancelled <- struct{}{}:
		default:
		}
		return "", "FakeLLM", ctx.Err()
	})
	mgr.StartTopicMonitor()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("topic monitor did not start")
	}

	closeDone := make(chan struct{})
	go func() {
		mgr.Close()
		close(closeDone)
	}()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("Manager.Close did not cancel in-flight topic monitor call")
	}
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Manager.Close hung waiting for topic monitor")
	}
}

func TestTopicMonitorOrganizesCrossCheckoutSubagentsUnderTopics(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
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

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "Built: " + core.StripTopicsPromptPrefix(text)}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})

	parentProj := t.TempDir()
	siblingCheckout := t.TempDir()
	parent, err := mgr.CreateTask("work", core.HarnessAgy, parentProj)
	if err != nil {
		t.Fatal(err)
	}
	child1, err := mgr.createTaskInternal(parent.ID, "preview-core", core.HarnessCodex, siblingCheckout, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	child2, err := mgr.createTaskInternal(parent.ID, "preview-pwa", core.HarnessCodex, siblingCheckout, "", "", "")
	if err != nil {
		t.Fatal(err)
	}

	var gotPrompt atomic.Value
	mgr.SetTopicMonitorTimings(25*time.Millisecond, 25*time.Millisecond, time.Hour)
	mgr.SetTopicMonitorRunner(func(_ context.Context, _ core.Harness, prompt string) (string, string, error) {
		gotPrompt.Store(prompt)
		payload := map[string]any{
			"topics": []map[string]any{
				{
					"slug":     "preview-tunnel",
					"title":    "Localhost Preview Tunnel",
					"status":   "active",
					"summary":  "Core proxy and PWA preview sheet implemented.",
					"task_ids": []string{parent.ID, child1.ID, child2.ID},
				},
			},
		}
		b, _ := json.Marshal(payload)
		return string(b), "FakeLLM", nil
	})
	mgr.StartTopicMonitor()

	// Completing a turn in the sibling checkout must dirty the parent's project too.
	if err := mgr.SendPrompt(child1.ID, "implement localhost preview proxy"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		topic, _, ok := mgr.GetHQTopic(HQProjectRoot(parentProj), "preview-tunnel")
		return ok && len(topic.TaskIDs) == 3
	})

	topic, _, ok := mgr.GetHQTopic(HQProjectRoot(parentProj), "preview-tunnel")
	if !ok {
		t.Fatal("expected preview-tunnel topic in parent project")
	}
	have := map[string]bool{}
	for _, id := range topic.TaskIDs {
		have[id] = true
	}
	for _, want := range []string{parent.ID, child1.ID, child2.ID} {
		if !have[want] {
			t.Fatalf("topic missing linked task %s: got %v", want, topic.TaskIDs)
		}
	}
	prompt, _ := gotPrompt.Load().(string)
	if !strings.Contains(prompt, child1.ID) || !strings.Contains(prompt, child2.ID) || !strings.Contains(prompt, "Organize sub-agents under topics") || !strings.Contains(prompt, "users do not toggle it manually") {
		t.Fatalf("prompt missing sub-agent IDs or lifecycle guidance:\n%s", prompt)
	}
}
