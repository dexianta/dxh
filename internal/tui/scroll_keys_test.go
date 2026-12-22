package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func scrolledChatModel(t *testing.T) *Model {
	t.Helper()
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
	task, _ := mgr.CreateTask("chat", core.HarnessClaude, t.TempDir())
	if _, err := mgr.CreateTask("other", core.HarnessCodex, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 30})
	return m
}

// Scrolled up with an empty composer, ← → Esc first jump back to the live end; the next
// press does its usual thing (← / Esc: Catalog, →: sessions box).
func TestArrowsAndEscJumpToEndWhenScrolledUp(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  tea.KeyMsg
	}{
		{"left", tea.KeyMsg{Type: tea.KeyLeft}},
		{"right", tea.KeyMsg{Type: tea.KeyRight}},
		{"esc", tea.KeyMsg{Type: tea.KeyEsc}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := scrolledChatModel(t)
			m.scrollFromBottom = 40
			m.Update(tc.key)
			if m.scrollFromBottom != 0 || m.mode != modeChat || m.sidebarFocused {
				t.Fatalf("first %s while scrolled up must only jump to the end: scroll=%d mode=%v sidebar=%v",
					tc.name, m.scrollFromBottom, m.mode, m.sidebarFocused)
			}
			m.Update(tc.key)
			switch tc.name {
			case "right":
				if !m.sidebarFocused {
					t.Fatalf("second → should focus the sessions box")
				}
			default:
				if m.mode != modeCatalog {
					t.Fatalf("second %s should open the Catalog, mode=%v", tc.name, m.mode)
				}
			}
		})
	}
}

// With text in the composer, ← → keep moving the cursor even when scrolled up.
func TestArrowsMoveCursorWhenComposing(t *testing.T) {
	m := scrolledChatModel(t)
	m.scrollFromBottom = 40
	m.inputRunes = []rune("hello")
	m.inputPos = 5
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.inputPos != 4 || m.scrollFromBottom != 40 {
		t.Fatalf("← with text must move the cursor only: pos=%d scroll=%d", m.inputPos, m.scrollFromBottom)
	}
}
