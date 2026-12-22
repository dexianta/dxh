package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// With every session in one folder the bar has a single tab, but ← (and ↑ from the top row)
// still reach it: it holds "+" for a new folder, and type-to-filter. (It used to need two
// tabs, so a user with one folder couldn't get there from the keyboard at all.)
func TestCatalogFolderBarReachableWithOneFolder(t *testing.T) {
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
	m := newTestModel(mgr)
	m.width, m.height = 120, 28
	now := time.Now()
	m.Update(discoverDoneMsg{res: discover.Result{Sessions: []discover.Session{
		{Harness: core.HarnessCodex, SessionID: "s1", Title: "hello", Cwd: "/Users/demo", Status: "idle", UpdatedAt: now.Add(-time.Minute)},
		{Harness: core.HarnessCodex, SessionID: "s2", Title: "exit", Cwd: "/Users/demo", Status: "idle", UpdatedAt: now.Add(-4 * time.Hour)},
	}}})

	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if !m.catalogFolderFocus {
		t.Fatalf("expected ← to focus the folder bar with a single folder")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	if m.catalogFolderFocus || m.mode != modeNewTask {
		t.Fatalf("expected + on the folder bar to open the new-folder session form (mode %v)", m.mode)
	}

	m.mode = modeCatalog
	m.catalogCursor = 0
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !m.catalogFolderFocus {
		t.Fatalf("expected ↑ from the top row to focus the folder bar with a single folder")
	}
}
