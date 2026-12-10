package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// TestFolderBarUpGoesToTheLeftmostTab: ↑ from the top of a folder's list reaches the folder
// bar, and ↑ again goes all the way out to the leftmost tab, All.
func TestFolderBarUpGoesToTheLeftmostTab(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 120, 30
	now := time.Now()
	m.Update(discoverDoneMsg{res: discover.Result{Sessions: []discover.Session{
		{Harness: core.HarnessAgy, SessionID: "a", Title: "one", Cwd: "/work/alpha", Status: "idle", UpdatedAt: now},
		{Harness: core.HarnessAgy, SessionID: "b", Title: "two", Cwd: "/work/beta", Status: "idle", UpdatedAt: now.Add(-time.Minute)},
		{Harness: core.HarnessAgy, SessionID: "g", Title: "three", Cwd: "/work/gamma", Status: "idle", UpdatedAt: now.Add(-2 * time.Minute)},
	}}})
	m.catalogFolder = "/work/gamma"
	m.View()
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !m.catalogFolderFocus || m.catalogFolder != "/work/gamma" {
		t.Fatalf("↑ at the top of the list should focus the bar on gamma, got focus=%v folder=%q", m.catalogFolderFocus, m.catalogFolder)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !m.catalogFolderFocus || m.catalogFolder != "" {
		t.Fatalf("↑ in the bar should go to the leftmost tab (All), got focus=%v folder=%q", m.catalogFolderFocus, m.catalogFolder)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.catalogFolderFocus || m.catalogFolder != "" || m.catalogCursor != 0 {
		t.Fatalf("↓ should go back to All's sessions, got focus=%v folder=%q cursor=%d", m.catalogFolderFocus, m.catalogFolder, m.catalogCursor)
	}
}
