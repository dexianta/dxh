package tui

import (
	"os"
	"path/filepath"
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
	m := newTestModel(mgr)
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

// Down/Up/Ctrl+N/Ctrl+P/PgDn/PgUp navigate search matches without exiting search mode,
// and Enter opens the selected match (not just the first one).
func TestSearchArrowKeysNavigateMatchesAndOpenSelected(t *testing.T) {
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

	for _, name := range []string{"ui first", "ui second", "ui third"} {
		if _, err := mgr.CreateTask(name, core.HarnessClaude, t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	m := newTestModel(mgr)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.Update(discoverDoneMsg{})
	m.mode = modeCatalog
	m.catalogFolder = ""

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	typeKeys(m, "ui")
	_, _, flat := m.buildCatalog()
	if len(flat) != 3 {
		t.Fatalf("expected 3 matches for 'ui', got %d", len(flat))
	}
	if m.catalogCursor != 0 || !m.catalogSearchMode {
		t.Fatalf("expected cursor=0 in search mode, got cursor=%d search=%v", m.catalogCursor, m.catalogSearchMode)
	}

	// Down arrow moves to match 1 while keeping search mode active.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.catalogCursor != 1 || !m.catalogSearchMode {
		t.Fatalf("Down should advance cursor to 1 in search mode, got cursor=%d search=%v", m.catalogCursor, m.catalogSearchMode)
	}

	// Ctrl+N moves to match 2; Down at the end clamps cleanly.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlN})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.catalogCursor != 2 {
		t.Fatalf("expected cursor clamped at 2, got %d", m.catalogCursor)
	}

	// Unrelated non-edit key (Left) must not reset cursor back to 0.
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.catalogCursor != 2 {
		t.Fatalf("non-editing key must preserve search cursor, got %d", m.catalogCursor)
	}

	// Up arrow moves back to match 1; Enter opens match 1.
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.catalogCursor != 1 {
		t.Fatalf("Up should move cursor back to 1, got %d", m.catalogCursor)
	}
	wantTaskID := flat[1].TaskID
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || m.activeTaskID != wantTaskID {
		t.Fatalf("Enter should open selected match %q, got mode=%v active=%q", wantTaskID, m.mode, m.activeTaskID)
	}

	// Typing a new character after moving down resets cursor back to 0.
	m.openCatalog()
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	typeKeys(m, "ui")
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.catalogCursor != 1 {
		t.Fatalf("expected cursor=1 before editing query, got %d", m.catalogCursor)
	}
	typeKeys(m, " ")
	if m.catalogCursor != 0 {
		t.Fatalf("editing query should reset cursor to 0, got %d", m.catalogCursor)
	}
}

func TestSearchUnderFolderShowsOnlyThatFolder(t *testing.T) {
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

	microsetDir := filepath.Join(t.TempDir(), "microset")
	dxhDir := filepath.Join(t.TempDir(), "dxh")
	if err := os.MkdirAll(microsetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dxhDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tMicro, err := mgr.CreateTask("UI improve", core.HarnessAgy, microsetDir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = mgr.CreateTask("UI", core.HarnessAgy, dxhDir)
	if err != nil {
		t.Fatal(err)
	}

	m := newTestModel(mgr)
	defer m.Close()
	m.mode = modeCatalog
	m.catalogFolder = microsetDir
	m.catalogFolderChosen = true

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	typeKeys(m, "UI")

	tabs, _, flat := m.buildCatalog()
	if len(flat) != 1 || flat[0].TaskID != tMicro.ID {
		t.Fatalf("expected search under microset to return only microset match, got %+v", flat)
	}
	// Searching for something absent in microset must return 0 matches (not leak dxh) while keeping the folder tab visible.
	m.catalogQuery = []rune("dxh")
	tabs, _, flat = m.buildCatalog()
	if len(flat) != 0 {
		t.Fatalf("expected 0 matches for 'dxh' under microset, got %+v", flat)
	}
	foundMicroTab := false
	for _, tab := range tabs {
		if tab.Cwd == microsetDir {
			foundMicroTab = true
			break
		}
	}
	if !foundMicroTab {
		t.Fatalf("expected microset tab to remain visible in tab bar while searching, got %+v", tabs)
	}

	// Switching to All searches across every folder.
	m.catalogFolder = ""
	m.catalogQuery = []rune("UI")
	_, _, allFlat := m.buildCatalog()
	if len(allFlat) != 2 {
		t.Fatalf("expected search on All to return both folders' UI matches, got %d", len(allFlat))
	}

	// Tab inside search mode cycles folder tabs (skipping Topics) without dropping the query.
	m.catalogFolder = microsetDir
	m.catalogSearchMode = true
	m.catalogQuery = []rune("UI")
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if !m.catalogSearchMode || string(m.catalogQuery) != "UI" {
		t.Fatalf("Tab in search should keep search mode and query, got mode=%v query=%q", m.catalogSearchMode, string(m.catalogQuery))
	}
	if m.catalogFolder == catalogTabTopics {
		t.Fatalf("Tab in search should skip Topics tab")
	}
	// Selecting Topics clears search mode so keyboard input isn't trapped.
	m.selectCatalogFolder(catalogTabTopics)
	if m.catalogSearchMode || len(m.catalogQuery) != 0 {
		t.Fatalf("selecting Topics should clear search mode and query, got mode=%v query=%q", m.catalogSearchMode, string(m.catalogQuery))
	}
}
