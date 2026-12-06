package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestStoppedBackgroundWorkSurfacesAfterRestart(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	factory := func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			s.events <- core.Event{Type: core.EventBackground,
				Subagents: []core.SubagentInfo{{ID: "a1b2c3d4e5f6", Role: "Frontend: Power BI semantics map", Status: "running"}}}
			s.events <- core.Event{Type: core.EventTurnDone}
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}}, nil
	}

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	mgr.SetAdapterFactory(factory)
	task, err := mgr.CreateTaskWithOptions("pbi", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "launch helpers"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		s, _ := mgr.Snapshot(task.ID)
		if _, subs := mgr.BackgroundWork(task.ID); subs == 1 && s.Task.State == core.StateIdle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background agent never registered")
		}
	}
	mgr.Close() // /reload force

	mgr2, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	defer mgr2.Close()
	mgr2.SetAdapterFactory(factory)

	m := NewModel(mgr2)
	m.mode = modeCatalog
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if !strings.Contains(m.toast, "Restart stopped work in 1 session") {
		t.Fatalf("expected startup toast about stopped work, got %q", m.toast)
	}
	_, _, flat := m.buildCatalog()
	var row *catalogEntry
	for i := range flat {
		if flat[i].TaskID == task.ID {
			row = &flat[i]
		}
	}
	if row == nil || !row.YourTurn || !strings.Contains(row.Summary, "/resume-bg") {
		t.Fatalf("expected the session under YOUR TURN with a /resume-bg hint, got %+v", row)
	}

	m.mode = modeChat
	m.setActiveTask(task.ID)
	snap, _ := mgr2.Snapshot(task.ID)
	m.executeSlashCommand(snap, "resume-bg", "")
	if !strings.Contains(m.toast, "Asked claude to restart 1 stopped background item") {
		t.Fatalf("unexpected /resume-bg toast %q", m.toast)
	}
	if _, ok := mgr2.InterruptedWork(task.ID); ok {
		t.Fatalf("record should be consumed by /resume-bg")
	}
	m.executeSlashCommand(snap, "resume-bg", "")
	if !strings.Contains(m.toast, "nothing was stopped") {
		t.Fatalf("expected 'nothing was stopped' on second /resume-bg, got %q", m.toast)
	}
}
