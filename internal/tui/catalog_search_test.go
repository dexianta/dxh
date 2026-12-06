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

// `/` search must reach sessions beyond the inbox's recent few, even when older sessions were
// already loaded with `m`, and a shallow scan finishing late must not replace the results.
func TestCatalogSearchScansAllSessions(t *testing.T) {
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
	m := NewModel(mgr)
	m.mode = modeCatalog

	if opts := m.catalogScanOptions(); opts.MaxAge == 0 || opts.LimitPerProv > 25 {
		t.Fatalf("default inbox scan must stay small and recent: %+v", opts)
	}
	m.catalogOlderLoaded = true // older sessions already loaded via `m`
	m.catalogUsedMaxAge = false

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if cmd == nil {
		t.Fatal("first search should start a wider provider scan")
	}
	opts := m.catalogScanOptions()
	if opts.LimitPerProv < 500 || opts.MaxAge != 0 || opts.DetailLimit == 0 {
		t.Fatalf("search scan options = %+v", opts)
	}

	old := time.Now().Add(-90 * 24 * time.Hour)
	deep := make([]discover.Session, 0, 60)
	for i := 0; i < 60; i++ {
		deep = append(deep, discover.Session{Harness: core.HarnessClaude, SessionID: "s" + string(rune('A'+i%26)) + string(rune('a'+i/26)),
			Title: "ordinary work", Cwd: "/w", Status: "idle", UpdatedAt: old.Add(time.Duration(i) * time.Hour)})
	}
	deep[0].Title = "ancient quokka migration"
	m.Update(providerDiscoverMsg{harness: core.HarnessClaude, sessions: deep, deep: true})
	// A shallow scan started before the search lands afterwards and must be ignored.
	m.Update(providerDiscoverMsg{harness: core.HarnessClaude, sessions: deep[40:]})

	m.catalogQuery = []rune("quokka")
	_, _, flat := m.buildCatalog()
	if len(flat) != 1 || flat[0].Title != "ancient quokka migration" {
		t.Fatalf("search did not find the old session: %+v", flat)
	}

	// Clearing the search returns rescans to the pre-search scope.
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd == nil {
		t.Fatal("leaving search should rescan at inbox scope")
	}
	if opts := m.catalogScanOptions(); opts.LimitPerProv != 40 || opts.DetailLimit != 0 {
		t.Fatalf("after search, scan options = %+v", opts)
	}
	if _, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}}); cmd == nil {
		t.Fatal("searching again should widen the scan again")
	}
}
