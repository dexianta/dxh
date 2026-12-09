package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func searchFlowModel(t *testing.T) (*Model, core.Task) {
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
	if _, err := mgr.CreateTask("alpha api", core.HarnessClaude, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	beta, err := mgr.CreateTask("beta web", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := NewModel(mgr)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.Update(discoverDoneMsg{})
	m.mode = modeCatalog
	m.catalogFolder = ""
	return m, beta
}

func typeKeys(m *Model, s string) {
	for _, r := range s {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

// "/" + query + Enter opens the highlighted match, and coming back to the Catalog starts
// from the full list again.
func TestSearchEnterOpensMatchAndReturnClearsSearch(t *testing.T) {
	m, beta := searchFlowModel(t)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	typeKeys(m, "beta")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || m.activeTaskID != beta.ID {
		t.Fatalf("Enter in search should open the match: mode=%v active=%q", m.mode, m.activeTaskID)
	}
	m.openCatalog()
	if len(m.catalogQuery) != 0 || m.catalogSearchMode {
		t.Fatalf("coming back to the Catalog must clear the search, query=%q", string(m.catalogQuery))
	}
	if _, _, flat := m.buildCatalog(); len(flat) < 2 {
		t.Fatalf("the full list should be back, got %d entries", len(flat))
	}
}

// Esc clears a search that is still filtering the list (typing finished); the next Esc
// goes back to the open session as before.
func TestEscClearsActiveSearchFilter(t *testing.T) {
	m, beta := searchFlowModel(t)
	m.setActiveTask(beta.ID)
	m.mode = modeCatalog
	m.catalogQuery = []rune("zzz-no-match")
	m.catalogSearchMode = false
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(m.catalogQuery) != 0 || m.mode != modeCatalog {
		t.Fatalf("Esc should clear the filter and stay in the Catalog: query=%q mode=%v", string(m.catalogQuery), m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("with no filter, Esc goes back to the session, mode=%v", m.mode)
	}
	// While typing, Esc clears too.
	m.mode = modeCatalog
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	typeKeys(m, "alp")
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(m.catalogQuery) != 0 || m.catalogSearchMode {
		t.Fatalf("Esc while typing should clear the search")
	}
}
