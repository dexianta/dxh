package tui

import (
	"slices"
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
	m := newTestModel(mgr)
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

func newSearchTestModel(t *testing.T) *Model {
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
	m := newTestModel(mgr)
	m.mode = modeCatalog
	return m
}

func manySessions(n int) []discover.Session {
	out := make([]discover.Session, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, discover.Session{Harness: core.HarnessCodex, SessionID: "c" + string(rune('A'+i%26)) + string(rune('a'+i/26)),
			Title: "t", Cwd: "/w", Status: "idle", UpdatedAt: time.Now().Add(-time.Duration(i) * time.Hour)})
	}
	return out
}

// A deep search scan that finishes after the user left search must not refill the inbox
// with every session.
func TestLateDeepScanAfterSearchEndsIsDropped(t *testing.T) {
	m := newSearchTestModel(t)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(providerDiscoverMsg{harness: core.HarnessCodex, sessions: manySessions(10)})
	m.Update(providerDiscoverMsg{harness: core.HarnessCodex, sessions: manySessions(500), deep: true})
	if n := len(m.provSessions[core.HarnessCodex]); n != 10 {
		t.Fatalf("late deep reply replaced the inbox list: %d sessions", n)
	}
}

// Leaving search with Enter and then clearing the query must not keep every later rescan at
// search size.
func TestSearchScopeEndsWithoutEsc(t *testing.T) {
	m := newSearchTestModel(t)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.catalogQuery = nil // e.g. the filter was cleared / the catalog reopened
	m.startCatalogScanCmd()
	if opts := m.catalogScanOptions(); opts.LimitPerProv > 40 {
		t.Fatalf("rescans stayed at search scope after search ended: %+v", opts)
	}
}

func TestFolderSearchFindsOldProjectsAndOpensTheirSessions(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 110, 30
	now := time.Now()
	recent := discover.Session{Harness: core.HarnessCodex, SessionID: "recent", Title: "Current work", Cwd: "/work/current", UpdatedAt: now}
	old := discover.Session{Harness: core.HarnessClaude, SessionID: "old", Title: "Older Markfile work", Cwd: "/work/markfile", UpdatedAt: now.Add(-14 * 24 * time.Hour)}
	other := discover.Session{Harness: core.HarnessClaude, SessionID: "different", Title: "Other old work", Cwd: "/work/other-old", UpdatedAt: old.UpdatedAt}
	m.discoverRes.Sessions = []discover.Session{recent}
	typeKeys(m, "t")
	typeKeys(m, "markfile")
	if !m.catalogFolderHistory.loading {
		t.Fatal("folder lookup should look beyond the recent inbox")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeCatalog || !m.catalogFolderFocus {
		t.Fatal("Enter while checking older folders must not create a duplicate")
	}
	m.Update(catalogFolderHistoryMsg{sessions: []discover.Session{old, other, recent}})
	if m.catalogFolder != old.Cwd {
		t.Fatalf("the old matching folder should be selected, got %q", m.catalogFolder)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	tabs, _, flat := m.buildCatalog()
	if len(m.catalogFolderQuery) != 0 || !slices.ContainsFunc(tabs, func(tab folderTab) bool { return tab.Cwd == old.Cwd }) {
		t.Fatalf("the opened folder should stay in the bar after clearing the search: %+v", tabs)
	}
	if len(flat) != 1 || flat[0].Title != old.Title {
		t.Fatalf("opening the folder should show its older sessions: %+v", flat)
	}
	typeKeys(m, "0")
	tabs, _, flat = m.buildCatalog()
	if len(flat) != 1 || flat[0].Title != recent.Title || slices.ContainsFunc(tabs, func(tab folderTab) bool { return tab.Cwd == old.Cwd }) {
		t.Fatalf("returning to All should show the recent inbox again: tabs=%+v sessions=%+v", tabs, flat)
	}
}

func TestFolderSearchActiveProjectStillCollapsesOlderThanThreeDays(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 110, 30
	now := time.Now()
	recent := discover.Session{Harness: core.HarnessClaude, SessionID: "rec-1", Title: "Fresh microset work", Cwd: "/work/microset", UpdatedAt: now.Add(-2 * time.Hour)}
	old1 := discover.Session{Harness: core.HarnessClaude, SessionID: "old-1", Title: "5 day old pipeline", Cwd: "/work/microset", UpdatedAt: now.Add(-5 * 24 * time.Hour)}
	old2 := discover.Session{Harness: core.HarnessCodex, SessionID: "old-2", Title: "30 day old migration", Cwd: "/work/microset", UpdatedAt: now.Add(-30 * 24 * time.Hour)}
	m.discoverRes.Sessions = []discover.Session{recent}

	// Jump to an active project via folder search (t/Tab + typing "micro").
	typeKeys(m, "t")
	typeKeys(m, "micro")
	m.Update(catalogFolderHistoryMsg{sessions: []discover.Session{recent, old1, old2}})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if m.catalogFolder != "/work/microset" {
		t.Fatalf("expected /work/microset selected, got %q", m.catalogFolder)
	}
	_, groups, flat := m.buildCatalog()
	for _, e := range flat {
		if e.Title == old1.Title || e.Title == old2.Title {
			t.Fatalf("sessions >3d in an active folder must stay collapsed after folder search, got flat=%+v", flat)
		}
	}
	var sawRecent, sawLoadMore bool
	for _, g := range groups {
		if g.Kind == "recent" && len(g.Entries) == 1 && g.Entries[0].Title == recent.Title {
			sawRecent = true
		}
		if g.Kind == "load_more" && len(g.Entries) == 1 && g.Entries[0].LoadMoreOlder == 2 {
			sawLoadMore = true
		}
	}
	if !sawRecent || !sawLoadMore {
		t.Fatalf("expected 1 recent session and Load 2 older (>3d) row, got groups=%+v", groups)
	}
}
