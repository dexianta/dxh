package manager

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func TestSideSubagentContextInAndQuietCompletionOut(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "side.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var parentAd *fakeAdapter
	var childAd *fakeAdapter
	parentPromptCh := make(chan string, 8)
	childPromptCh := make(chan string, 8)
	parentCancelCount := 0

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		if h == core.HarnessClaude {
			fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
				parentPromptCh <- text // after "running": the test ends the turn as soon as it has the prompt
			}, nil)
			fa.onCancel = func(*fakeAdapter) {
				mu.Lock()
				parentCancelCount++
				mu.Unlock()
			}
			mu.Lock()
			parentAd = fa
			mu.Unlock()
			return fa, nil
		}
		fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			childPromptCh <- text // after "running": the test ends the turn as soon as it has the prompt
		}, nil)
		mu.Lock()
		childAd = fa
		mu.Unlock()
		return fa, nil
	})

	parent, err := mgr.CreateTask("main auth feature", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Turn 1 on parent: completes so parent has recent context.
	if err := mgr.SendPrompt(parent.ID, "fix auth middleware"); err != nil {
		t.Fatal(err)
	}
	<-parentPromptCh
	mu.Lock()
	pAd := parentAd
	mu.Unlock()
	pAd.events <- core.Event{Type: core.EventTextDelta, Text: "Updated auth.go token check."}
	pAd.events <- core.Event{Type: core.EventTurnDone}
	waitForCondition(t, 10*time.Second, "parent turn 1 idle", func() bool {
		s, ok := mgr.Snapshot(parent.ID)
		return ok && s.Task.State == core.StateIdle && strings.Contains(s.LastAssistant, "Updated auth.go")
	})

	// Turn 2 on parent: starts streaming and stays busy.
	if err := mgr.SendPrompt(parent.ID, "refactor billing flow"); err != nil {
		t.Fatal(err)
	}
	<-parentPromptCh
	pAd.events <- core.Event{Type: core.EventTextDelta, Text: "Starting billing refactor..."}
	waitForCondition(t, 10*time.Second, "parent turn 2 streaming", func() bool {
		s, ok := mgr.Snapshot(parent.ID)
		return ok && s.Task.State == core.StateRunning && strings.Contains(s.LastAssistant, "Starting billing refactor...")
	})

	// Spin off a related side sub-agent while parent is actively streaming.
	child, err := mgr.SpawnSideSubagent(parent.ID, core.HarnessCodex, "check if mobile handles that too", nil)
	if err != nil {
		t.Fatalf("SpawnSideSubagent failed: %v", err)
	}

	// 1. Child wire prompt must carry parent's recent context; displayed prompt stays clean.
	var childWire string
	select {
	case childWire = <-childPromptCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for child prompt dispatch")
	}
	for _, want := range []string{
		`main auth feature`,
		`fix auth middleware`,
		`Updated auth.go token check.`,
		`check if mobile handles that too`,
	} {
		if !strings.Contains(childWire, want) {
			t.Fatalf("expected child wire prompt to contain %q, got:\n%s", want, childWire)
		}
	}
	childSnap, ok := mgr.Snapshot(child.ID)
	if !ok {
		t.Fatal("child snapshot missing")
	}
	foundCleanUser := false
	for _, it := range childSnap.Timeline {
		if it.Kind == "user" {
			if it.Text != "check if mobile handles that too" {
				t.Fatalf("child displayed user prompt leaked context: %q", it.Text)
			}
			foundCleanUser = true
		}
	}
	if !foundCleanUser {
		t.Fatalf("expected clean user prompt in child timeline, got %+v", childSnap.Timeline)
	}

	// 2. Parent must remain running, uncancelled, with a running inline side block.
	parentSnap, ok := mgr.Snapshot(parent.ID)
	if !ok || parentSnap.Task.State != core.StateRunning {
		t.Fatalf("expected parent to remain running, got ok=%v state=%s", ok, parentSnap.Task.State)
	}
	mu.Lock()
	cancels := parentCancelCount
	cAd := childAd
	mu.Unlock()
	if cancels != 0 {
		t.Fatalf("parent must never be cancelled by side sub-agent, got %d cancels", cancels)
	}
	sideItems := 0
	for _, it := range parentSnap.Timeline {
		if it.Kind == "side" && it.Side != nil && it.Side.ChildTaskID == child.ID {
			sideItems++
			if it.Side.Status != "running" {
				t.Fatalf("expected inline side status=running, got %q", it.Side.Status)
			}
		}
	}
	if sideItems != 1 {
		t.Fatalf("expected 1 running side item on parent timeline, got %d", sideItems)
	}

	// 3. Parent's active stream continues seamlessly without tearing.
	pAd.events <- core.Event{Type: core.EventTextDelta, Text: " Done step 1."}
	waitForCondition(t, 10*time.Second, "parent stream appended seamlessly", func() bool {
		s, ok := mgr.Snapshot(parent.ID)
		return ok && strings.Contains(s.LastAssistant, "Starting billing refactor... Done step 1.")
	})

	// 4. Child finishes: parent inline block updates in-place AND pendingHandoff is armed quietly.
	cAd.events <- core.Event{Type: core.EventTextDelta, Text: "Mobile already checks tokens in internal/remote/agent.go."}
	cAd.events <- core.Event{Type: core.EventTurnDone}
	waitForCondition(t, 10*time.Second, "parent side block done + pending handoff", func() bool {
		s, ok := mgr.Snapshot(parent.ID)
		if !ok || !s.PendingHandoff {
			return false
		}
		for _, it := range s.Timeline {
			if it.Kind == "side" && it.Side != nil && it.Side.ChildTaskID == child.ID {
				return it.Side.Status == "done" && strings.Contains(it.Side.Result, "Mobile already checks tokens")
			}
		}
		return false
	})

	// Parent was NOT sent any extra prompt when child finished.
	select {
	case unexpected := <-parentPromptCh:
		t.Fatalf("parent must not be woken up when side sub-agent completes, got prompt: %q", unexpected)
	default:
	}

	// Verify only 1 side item exists (updated in-place, not duplicated).
	parentSnap, _ = mgr.Snapshot(parent.ID)
	sideItems = 0
	for _, it := range parentSnap.Timeline {
		if it.Kind == "side" && it.Side != nil && it.Side.ChildTaskID == child.ID {
			sideItems++
		}
	}
	if sideItems != 1 {
		t.Fatalf("expected side item to update in-place (count=1), got %d", sideItems)
	}

	// Finish parent turn 2 so we can test persistence reload + next-turn handoff delivery.
	pAd.events <- core.Event{Type: core.EventTurnDone}
	waitForCondition(t, 10*time.Second, "parent turn 2 idle", func() bool {
		s, ok := mgr.Snapshot(parent.ID)
		return ok && s.Task.State == core.StateIdle
	})

	// 5. Close and reload Manager from SQLite: verify EventSideSubagent and PendingHandoff survive restart.
	mgr.Close()
	mgr2, err := New(st, "")
	if err != nil {
		t.Fatalf("reload Manager failed: %v", err)
	}
	defer mgr2.Close()

	reloadedParent, ok := mgr2.Snapshot(parent.ID)
	if !ok {
		t.Fatal("reloaded parent missing")
	}
	if !reloadedParent.PendingHandoff {
		t.Fatal("expected parent PendingHandoff to survive reload")
	}
	reloadedSideCount := 0
	for _, it := range reloadedParent.Timeline {
		if it.Kind == "side" && it.Side != nil && it.Side.ChildTaskID == child.ID {
			reloadedSideCount++
			if it.Side.Status != "done" || !strings.Contains(it.Side.Result, "Mobile already checks tokens") {
				t.Fatalf("unexpected reloaded side item: %+v", it.Side)
			}
		}
	}
	if reloadedSideCount != 1 {
		t.Fatalf("expected 1 replayed side item after reload, got %d", reloadedSideCount)
	}

	// 6. Send next user prompt to parent: verify the quiet side summary arrives on the wire.
	nextParentPromptCh := make(chan string, 4)
	mgr2.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			nextParentPromptCh <- text // after "running": the test ends the turn as soon as it has the prompt
		}, nil), nil
	})
	if err := mgr2.SendPrompt(parent.ID, "great, now ship the billing PR"); err != nil {
		t.Fatal(err)
	}
	var turn3Wire string
	select {
	case turn3Wire = <-nextParentPromptCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for parent turn 3 prompt")
	}
	if !strings.Contains(turn3Wire, "Mobile already checks tokens in internal/remote/agent.go.") {
		t.Fatalf("expected parent next prompt to quietly receive side sub-agent outcome, got:\n%s", turn3Wire)
	}
	if !strings.Contains(turn3Wire, "great, now ship the billing PR") {
		t.Fatalf("expected parent next prompt to contain user text, got:\n%s", turn3Wire)
	}
}

func TestAppendBoundedSideHandoffDeduplicatesAndCaps(t *testing.T) {
	base := "Prior switch handoff summary."
	n1 := formatSideHandoffNote(core.SideSubagentUpdate{
		ChildTaskID: "c1",
		Name:        "mobile check",
		Harness:     core.HarnessCodex,
		Prompt:      "check mobile",
		Status:      "done",
		Result:      "First result.",
	})
	h := appendBoundedSideHandoff(base, "c1", n1)
	if !strings.Contains(h, base) || !strings.Contains(h, "First result.") {
		t.Fatalf("expected base and first note, got:\n%s", h)
	}

	// Follow-up from same child replaces previous unconsumed entry instead of duplicating.
	n1Updated := formatSideHandoffNote(core.SideSubagentUpdate{
		ChildTaskID: "c1",
		Name:        "mobile check",
		Harness:     core.HarnessCodex,
		Prompt:      "check mobile",
		Status:      "done",
		Result:      "Updated follow-up result.",
	})
	h = appendBoundedSideHandoff(h, "c1", n1Updated)
	if strings.Contains(h, "First result.") {
		t.Fatalf("expected stale note for c1 to be replaced, got:\n%s", h)
	}
	if !strings.Contains(h, "Updated follow-up result.") || !strings.Contains(h, base) {
		t.Fatalf("expected base + updated note, got:\n%s", h)
	}

	// Adding many large side notes stays bounded and drops oldest side notes before the non-side base.
	for i := 0; i < 10; i++ {
		id := "c-" + string(rune('a'+i))
		note := formatSideHandoffNote(core.SideSubagentUpdate{
			ChildTaskID: id,
			Name:        "task-" + id,
			Harness:     core.HarnessClaude,
			Prompt:      "prompt " + id,
			Status:      "done",
			Result:      strings.Repeat("x", 800),
		})
		h = appendBoundedSideHandoff(h, id, note)
	}
	if len([]rune(h)) > sideHandoffMaxTotalRunes {
		t.Fatalf("handoff exceeded rune cap: %d > %d", len([]rune(h)), sideHandoffMaxTotalRunes)
	}
	if !strings.Contains(h, base) {
		t.Fatalf("expected non-side handoff prefix to be preserved:\n%s", h)
	}
	if !strings.Contains(h, "id:c-j)]") {
		t.Fatalf("expected newest side note to be preserved:\n%s", h)
	}
}
