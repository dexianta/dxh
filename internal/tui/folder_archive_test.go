package tui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestBuildFolderTabsArchivedBucket(t *testing.T) {
	now := time.Now()
	entries := []catalogEntry{
		{Cwd: "/code/api", UpdatedAt: now},
		{Cwd: "/code/api", UpdatedAt: now.Add(-time.Minute)},
		{Cwd: "/code/old", UpdatedAt: now},
		{Cwd: "/code/old/.claude/worktrees/x", UpdatedAt: now, Status: core.StateNeedsInput, YourTurn: true},
		{Cwd: "/code/web", UpdatedAt: now.Add(-time.Hour)},
		{Cwd: "/code/api", Parked: &core.ParkedItem{Kind: "note"}, UpdatedAt: now},
	}
	archived := map[string]time.Time{"/code/old": now}
	tabs := buildFolderTabs(entries, nil, archived)

	var labels []string
	for _, tb := range tabs {
		labels = append(labels, tb.Cwd)
		if tb.Cwd == "/code/old" {
			t.Fatalf("archived folder must not get its own tab: %+v", tabs)
		}
	}
	// All, api, web, Notes, then Archived last (behind Notes).
	want := []string{"", "/code/api", "/code/web", catalogTabNotes, catalogTabArchived}
	if len(labels) != len(want) {
		t.Fatalf("tabs = %q, want %q", labels, want)
	}
	for i := range want {
		if labels[i] != want[i] {
			t.Fatalf("tabs = %q, want %q", labels, want)
		}
	}
	arch := tabs[len(tabs)-1]
	if arch.Count != 2 || arch.YourTurn != 0 || arch.Working != 0 || arch.Label != "⊘ Archived" {
		t.Fatalf("unexpected archived tab %+v", arch)
	}
	// All = api(2) + web(1) + the archived session waiting on input (1).
	if tabs[0].Count != 4 || tabs[0].YourTurn != 1 {
		t.Fatalf("unexpected All tab %+v", tabs[0])
	}
}

func TestArchiveFolderFromCatalogAndRestore(t *testing.T) {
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

	root := t.TempDir()
	dirA, dirB := filepath.Join(root, "alpha"), filepath.Join(root, "bravo")
	for _, path := range []string{dirA, dirB} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mgr.CreateTask("a-task", core.HarnessClaude, dirA); err != nil {
		t.Fatalf("CreateTask A: %v", err)
	}
	taskB, err := mgr.CreateTask("b-task", core.HarnessCodex, dirB)
	if err != nil {
		t.Fatalf("CreateTask B: %v", err)
	}

	m := newTestModel(mgr)
	m.mode = modeCatalog
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	hasTab := func(cwd string) bool {
		tabs, _, _ := m.buildCatalog()
		for _, tb := range tabs {
			if tb.Cwd == cwd {
				return true
			}
		}
		return false
	}
	rowsWithTask := func(id string) int {
		_, _, flat := m.buildCatalog()
		n := 0
		for _, e := range flat {
			if e.TaskID == id {
				n++
			}
		}
		return n
	}
	if !hasTab(dirA) || !hasTab(dirB) || hasTab(catalogTabArchived) {
		t.Fatalf("expected both folder tabs and no Archived tab initially")
	}

	// Archive bravo from its own folder tab with H.
	m.catalogFolder = dirB
	m.catalogCursor = 0
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'H'}})
	if hasTab(dirB) || !hasTab(catalogTabArchived) || !hasTab(dirA) {
		t.Fatalf("expected bravo tab gone and ⊘ Archived tab present")
	}
	if m.catalogFolder != "" {
		t.Fatalf("expected view to fall back to All after archiving the active folder, got %q", m.catalogFolder)
	}
	if rowsWithTask(taskB.ID) != 0 {
		t.Fatalf("archived folder's idle session must leave All")
	}
	m.catalogFolder = catalogTabArchived
	if rowsWithTask(taskB.ID) != 1 {
		t.Fatalf("expected archived session listed in the Archived tab")
	}

	// Survives a restart.
	mgr2, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	if _, ok := mgr2.ArchivedFolders()[dirB]; !ok {
		t.Fatalf("expected archived folder persisted, got %v", mgr2.ArchivedFolders())
	}
	mgr2.Close()

	// Restore: H on the row inside the Archived tab.
	m.catalogCursor = 0
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'H'}})
	m.catalogFolder = ""
	if !hasTab(dirB) || hasTab(catalogTabArchived) || rowsWithTask(taskB.ID) != 1 {
		t.Fatalf("expected bravo restored to the folder bar and All")
	}

	// Folder bar: '-' archives the focused folder tab; typed '-' still filters once a query exists.
	m.catalogFolder = dirA
	m.catalogFolderFocus = true
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'-'}})
	if hasTab(dirA) || !hasTab(catalogTabArchived) {
		t.Fatalf("expected '-' on the folder bar to archive alpha")
	}
	m.catalogFolderFocus = true
	m.catalogFolderQuery = []rune("br")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'-'}})
	if string(m.catalogFolderQuery) != "br-" {
		t.Fatalf("expected '-' typed into an active folder filter, got %q", string(m.catalogFolderQuery))
	}

	// Layout still fits with the Archived tab present.
	m.catalogFolderFocus = false
	m.catalogFolderQuery = nil
	m.catalogFolder = catalogTabArchived
	assertLayoutFits(t, "catalog-archived-120x30", m.View(), 120, 30)
}
