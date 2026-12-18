package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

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

	parentSends := 0
	childSends := 0
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 16), onSend: func(s *stubAdapter, text string) {
			if strings.Contains(text, "main task") {
				parentSends++
			} else {
				childSends++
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

	m := NewModel(mgr)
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
