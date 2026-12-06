package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// On a wide but short terminal with a pending prompt there's no room for the floating
// sessions box; the badge must take its place rather than nothing being drawn.
func TestSessionsBadgeShownWhenBoxHasNoRoom(t *testing.T) {
	m, _ := permHarness(t, &core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow Bash", Details: "git push"})
	for i := 0; i < 3; i++ {
		if _, err := m.mgr.CreateTask(fmt.Sprintf("other %d", i), core.HarnessCodex, t.TempDir()); err != nil {
			t.Fatalf("CreateTask: %v", err)
		}
	}
	for _, h := range []int{12, 14} {
		m.Update(tea.WindowSizeMsg{Width: 160, Height: h})
		view := stripANSI(m.View())
		lines := strings.Split(view, "\n")
		box := strings.Contains(view, "╭─ ") && strings.Contains(view, "(4)")
		if !box && !strings.Contains(lines[1], "≡") {
			t.Fatalf("160x%d: neither the sessions box nor its badge is shown:\n%s", h, view)
		}
	}
}

// The collapsed badge is the only signal below 140 cols: it must show a failed session (✗)
// like the expanded box does.
func TestSessionsBadgeCountsFailedSessions(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			s.events <- core.Event{Type: core.EventError, Text: "boom"}
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
		}}, nil
	})
	dir := t.TempDir()
	broken, _ := mgr.CreateTask("broken", core.HarnessClaude, dir)
	other, _ := mgr.CreateTask("other", core.HarnessClaude, dir)
	if err := mgr.SendPrompt(broken.ID, "go"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := mgr.Snapshot(broken.ID); s.Task.State == core.StateError {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task never errored")
		}
	}
	m := NewModel(mgr)
	m.mode = modeChat
	m.setActiveTask(other.ID)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	line := strings.Split(stripANSI(m.View()), "\n")[1]
	if !strings.Contains(line, "≡") || !strings.Contains(line, "✗1") {
		t.Fatalf("badge must count the failed session: %q", line)
	}
}
