package tui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestParseSubagentCommand(t *testing.T) {
	if _, _, ok := manager.ParseSubagentCommand("hello world", core.HarnessClaude); ok {
		t.Fatalf("ordinary text must not match /sub")
	}
	h, p, ok := manager.ParseSubagentCommand("/sub check why CI is slow", core.HarnessClaude)
	if !ok || h != core.HarnessClaude || p != "check why CI is slow" {
		t.Fatalf("default harness parse mismatch: h=%q p=%q ok=%v", h, p, ok)
	}
	h, p, ok = manager.ParseSubagentCommand("/side codex fix the navbar", core.HarnessClaude)
	if !ok || h != core.HarnessCodex || p != "fix the navbar" {
		t.Fatalf("explicit harness parse mismatch: h=%q p=%q ok=%v", h, p, ok)
	}
	// Bare harness word without prompt stays as prompt text under default harness.
	h, p, ok = manager.ParseSubagentCommand("/sub codex", core.HarnessClaude)
	if !ok || h != core.HarnessClaude || p != "codex" {
		t.Fatalf("single word parse mismatch: h=%q p=%q ok=%v", h, p, ok)
	}
}

func TestCtrlGSpinsOffComposerAndQueuedWithoutDistractingMainThread(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	// Prompts reach the adapter on their own goroutines, two at a time when the spun-off
	// child and its queued prompt go out together.
	var parentSends, childSends atomic.Int32
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 16), onSend: func(s *stubAdapter, text string) {
			if strings.Contains(text, "main task") {
				parentSends.Add(1)
			} else {
				childSends.Add(1)
			}
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}}, nil
	})

	parent, err := mgr.CreateTask("main feature", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendPrompt(parent.ID, "work on main task"); err != nil {
		t.Fatal(err)
	}

	m := newTestModel(mgr)
	defer m.Close()
	m.activeTaskID = parent.ID
	m.mode = modeChat
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// 1. Type an unrelated tangent and press Ctrl+G while main thread is busy.
	m.inputRunes = []rune("check why login test flaked")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})

	if len(m.inputRunes) != 0 {
		t.Fatalf("Ctrl+G should clear composer, got %q", string(m.inputRunes))
	}
	if m.activeTaskID != parent.ID || m.mode != modeChat {
		t.Fatalf("Ctrl+G should keep user in parent chat, got mode=%v active=%q", m.mode, m.activeTaskID)
	}
	children := m.childTasksOf(parent.ID)
	if len(children) != 1 {
		t.Fatalf("expected 1 child sub-agent, got %d", len(children))
	}
	fullChild, ok := mgr.Snapshot(children[0].Task.ID)
	if !ok || fullChild.Task.ParentTaskID != parent.ID {
		t.Fatalf("child missing ParentTaskID link: %+v", fullChild.Task)
	}
	if fullChild.Task.ActiveHarness != core.HarnessClaude {
		t.Fatalf("expected child to inherit parent harness claude, got %s", fullChild.Task.ActiveHarness)
	}

	// 2. Queue a prompt on the busy parent, then press Ctrl+G with empty composer to pop it into a sub-agent.
	if err := mgr.SendPrompt(parent.ID, "update changelog too"); err != nil {
		t.Fatal(err)
	}
	psnap, _ := mgr.Snapshot(parent.ID)
	if len(psnap.QueuedPrompts) != 1 {
		t.Fatalf("expected 1 queued prompt on busy parent, got %d", len(psnap.QueuedPrompts))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	psnap, _ = mgr.Snapshot(parent.ID)
	if len(psnap.QueuedPrompts) != 0 {
		t.Fatalf("Ctrl+G should have popped the queued prompt out of parent queue, got %d left", len(psnap.QueuedPrompts))
	}
	if got := len(m.childTasksOf(parent.ID)); got != 2 {
		t.Fatalf("expected 2 child sub-agents after popping queued prompt, got %d", got)
	}

	// 3. /sub with an explicit harness override spawns on that harness.
	_, _ = m.executeSlashCommand(psnap, "sub", "codex audit SQL queries")
	children = m.childTasksOf(parent.ID)
	if len(children) != 3 {
		t.Fatalf("expected 3 child sub-agents after /sub, got %d", len(children))
	}
	foundCodex := false
	for _, ch := range children {
		if ch.Task.ActiveHarness == core.HarnessCodex && strings.Contains(ch.Task.Name, "audit SQL queries") {
			foundCodex = true
		}
	}
	if !foundCodex {
		t.Fatalf("expected codex child sub-agent from `/sub codex audit SQL queries`")
	}
}

func TestSideSubagentInlineRenderCacheAndClickToOpen(t *testing.T) {
	now := time.Now()
	baseSnap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "parent-1",
			Name:          "main work",
			ActiveHarness: core.HarnessClaude,
			State:         core.StateIdle,
		},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Harness: core.HarnessClaude, Text: "build feature X", Timestamp: now.Add(-2 * time.Minute)},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: "Working on X.", Timestamp: now.Add(-90 * time.Second)},
			{
				Kind:      "side",
				Harness:   core.HarnessCodex,
				Text:      "check if mobile handles this",
				Timestamp: now.Add(-30 * time.Second),
				Side: &core.SideSubagentUpdate{
					ChildTaskID: "child-99",
					Name:        "check if mobile handles this",
					Harness:     core.HarnessCodex,
					Prompt:      "check if mobile handles this",
					Status:      "running",
				},
			},
		},
	}

	if !timelineNeedsSpinner(baseSnap) {
		t.Fatal("expected timelineNeedsSpinner=true while an inline side block is running")
	}
	hRunning := hashTimelineItems(baseSnap.Timeline)
	lines, _, _, sideOpens, _ := renderTimelineFull(baseSnap, 100, false, false, "⠋", now, renderMarkdownCachedForTest, &timelineRenderCache{})
	joined := ansi.Strip(strings.Join(lines, "\n"))
	for _, want := range []string{"┆", "⑂ Side", "codex", "running…", "open ↗", "check if mobile handles this"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("running inline side render missing %q:\n%s", want, joined)
		}
	}
	if len(sideOpens) != 1 || sideOpens[0].taskID != "child-99" {
		t.Fatalf("expected 1 sideOpenTarget for child-99, got %+v", sideOpens)
	}

	// Update in-place to done with a multi-line reply (>10 lines to verify inline cap).
	var longReply []string
	for i := 1; i <= 14; i++ {
		longReply = append(longReply, fmt.Sprintf("- Finding line %d in agent.go", i))
	}
	doneSnap := baseSnap
	doneSnap.Timeline = append([]manager.TimelineItem(nil), baseSnap.Timeline...)
	doneSnap.Timeline[2].Side = &core.SideSubagentUpdate{
		ChildTaskID: "child-99",
		Name:        "check if mobile handles this",
		Harness:     core.HarnessCodex,
		Prompt:      "check if mobile handles this",
		Status:      "done",
		Result:      strings.Join(longReply, "\n"),
	}

	if timelineNeedsSpinner(doneSnap) {
		t.Fatal("expected timelineNeedsSpinner=false once inline side block finishes")
	}
	hDone := hashTimelineItems(doneSnap.Timeline)
	if hDone == hRunning {
		t.Fatal("expected hashTimelineItems to change when Side.Status/Result updates")
	}
	lines2, _, _, sideOpens2, _ := renderTimelineFull(doneSnap, 100, false, false, "", now, renderMarkdownCachedForTest, &timelineRenderCache{})
	joined2 := ansi.Strip(strings.Join(lines2, "\n"))
	for _, want := range []string{"✓ done", "Finding line 1 in agent.go", "Finding line 10 in agent.go", "more lines · open ↗"} {
		if !strings.Contains(joined2, want) {
			t.Fatalf("done inline side render missing %q:\n%s", want, joined2)
		}
	}
	if strings.Contains(joined2, "Finding line 14 in agent.go") {
		t.Fatalf("expected inline side result to cap at 10 lines, got:\n%s", joined2)
	}
	if len(sideOpens2) != 2 {
		t.Fatalf("expected 2 click targets (header + overflow line), got %+v", sideOpens2)
	}

	// Verify clicking the rendered side block header in the live TUI jumps to child task.
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, _ string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}}, nil
	})
	parent, err := mgr.CreateTask("parent", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.SpawnSideSubagent(parent.ID, core.HarnessCodex, "quick side check", nil)
	if err != nil {
		t.Fatal(err)
	}

	m := newTestModel(mgr)
	defer m.Close()
	m.activeTaskID = parent.ID
	m.mode = modeChat
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	_ = m.View()
	if len(m.sideOpenHits) == 0 {
		t.Fatal("expected rendered parent chat to register a sideOpenHit for the inline side block")
	}
	hit := m.sideOpenHits[0]
	if hit.taskID != child.ID {
		t.Fatalf("expected sideOpenHit taskID=%q, got %q", child.ID, hit.taskID)
	}
	m.Update(tea.MouseMsg{X: 10, Y: hit.y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m.Update(tea.MouseMsg{X: 10, Y: hit.y, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	if m.activeTaskID != child.ID {
		t.Fatalf("clicking inline side header should open child %q, got active=%q", child.ID, m.activeTaskID)
	}
}
