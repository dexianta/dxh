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

func TestArrowsAndEscNavigateFromScrolledChat(t *testing.T) {
	for _, key := range []tea.KeyType{tea.KeyLeft, tea.KeyRight, tea.KeyEsc} {
		m := scrolledChatModel(t)
		m.scrollFromBottom = 40
		m.Update(tea.KeyMsg{Type: key})
		if key == tea.KeyRight {
			if m.mode != modeChat || !m.hqSideFocused {
				t.Fatal("Right should focus the panel from anywhere in the timeline")
			}
		} else if m.mode != modeCatalog {
			t.Fatalf("%v should return directly to Catalog", key)
		}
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
