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

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestQuitNeedsSecondPressAndCtrlCClearsInputFirst(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}}, nil
	})
	task, _ := mgr.CreateTask("q", core.HarnessClaude, t.TempDir())
	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	ctrlC := tea.KeyMsg{Type: tea.KeyCtrlC}

	// Ctrl+C with text in the composer clears it, never quits.
	m.inputRunes, m.inputPos = []rune("half-typed"), 10
	if _, cmd := m.Update(ctrlC); isQuit(cmd) || len(m.inputRunes) != 0 {
		t.Fatalf("Ctrl+C with input must clear it, not quit (input=%q)", string(m.inputRunes))
	}
	m.quitArmedAt = time.Time{}

	// First press on an empty composer only arms.
	if _, cmd := m.Update(ctrlC); isQuit(cmd) {
		t.Fatalf("a single Ctrl+C must not quit")
	}
	if !strings.Contains(m.toast, "again to quit") {
		t.Fatalf("expected confirm toast, got %q", m.toast)
	}
	// Second press within the window quits.
	if _, cmd := m.Update(ctrlC); !isQuit(cmd) {
		t.Fatalf("second Ctrl+C must quit")
	}

	// An expired arm doesn't count.
	m.quitArmedAt = time.Now().Add(-3 * time.Second)
	if _, cmd := m.Update(ctrlC); isQuit(cmd) {
		t.Fatalf("a press after the window must re-arm, not quit")
	}

	// With a session running, Ctrl+C cancels the turn instead of arming quit.
	if err := mgr.SendPrompt(task.ID, "work"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		// Wait until the turn is really running on a live adapter (Ctrl+C during startup
		// now calls the launch off instead of being a no-op).
		if s, _ := mgr.Snapshot(task.ID); s.Live && s.Task.State == core.StateRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never running")
		}
	}
	m.quitArmedAt = time.Time{}
	if _, cmd := m.Update(ctrlC); isQuit(cmd) || !strings.Contains(m.toast, "Cancelling") {
		t.Fatalf("Ctrl+C while running must cancel, toast=%q", m.toast)
	}

	// Ctrl+Q elsewhere (Catalog) also needs a confirming second press and names running sessions.
	m.mode = modeCatalog
	m.quitArmedAt = time.Time{}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlQ}); isQuit(cmd) || !strings.Contains(m.toast, "running") {
		t.Fatalf("first Ctrl+Q must arm and mention running sessions, toast=%q", m.toast)
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlQ}); !isQuit(cmd) {
		t.Fatalf("second Ctrl+Q must quit")
	}
}
