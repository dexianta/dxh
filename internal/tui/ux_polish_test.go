package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestFolderTabKeepsAttentionSectionsWhenHostFiltered(t *testing.T) {
	m := newSearchTestModel(t)
	now := time.Now()
	entries := []catalogEntry{
		{SessionKey: "a", Title: "Needs you task", Harness: core.HarnessClaude, Cwd: "/work/dxh", YourTurn: true, UpdatedAt: now.Add(-1 * time.Minute)},
		{SessionKey: "b", Title: "Working task", Harness: core.HarnessClaude, Cwd: "/work/dxh", Working: true, UpdatedAt: now.Add(-2 * time.Minute)},
		{SessionKey: "c", Title: "Recent task", Harness: core.HarnessAgy, Cwd: "/work/dxh", UpdatedAt: now.Add(-5 * time.Minute)},
	}

	// On a host's All tab, folder grouping flattens sessions into their folder header.
	m.catalogHostFilter = localCatalogHost
	m.catalogGroupIdx = slices.Index(catalogGroupOrder, "folder")
	m.catalogFolder = ""
	m.catalogFolderChosen = true
	_, allGroups, _ := m.buildCatalogFrom(entries)
	if len(allGroups) != 1 || allGroups[0].Kind != "folder" {
		t.Fatalf("All tab on host should group by folder, got %+v", allGroups)
	}

	// Inside a specific project folder tab, grouping by folder is redundant: restore NEEDS YOU / WORKING / RECENT.
	m.catalogFolder = "/work/dxh"
	_, folderGroups, _ := m.buildCatalogFrom(entries)
	gotKinds := make([]string, len(folderGroups))
	for i, g := range folderGroups {
		gotKinds[i] = g.Kind
	}
	want := []string{"your_turn", "working", "recent"}
	if !slices.Equal(gotKinds, want) {
		t.Fatalf("folder tab should keep inbox attention sections %v, got %v", want, gotKinds)
	}
}

func TestSelectedFolderHasAccentUnderline(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 120, 28
	m.mode = modeCatalog
	m.catalogFolder = "/work/dxh"
	m.catalogFolderChosen = true
	tabs := []folderTab{
		{Cwd: "", Label: "All", Count: 5},
		{Cwd: "/work/microset", Label: "microset", Count: 2, Pinned: true},
		{Cwd: "/work/dxh", Label: "dxh", Count: 3},
	}
	_ = m.renderFolderBar(tabs, m.width, "✦")
	if m.folderActiveStart < 0 || m.folderActiveEnd <= m.folderActiveStart {
		t.Fatalf("expected valid active folder span, got [%d, %d]", m.folderActiveStart, m.folderActiveEnd)
	}
	div := stripANSI(m.renderFolderBarDivider(m.width, 72))
	runes := []rune(div)
	if len(runes) != m.width {
		t.Fatalf("divider width = %d, want %d", len(runes), m.width)
	}
	for i := m.folderActiveStart; i <= m.folderActiveEnd; i++ {
		if runes[i] != '━' && runes[i] != '┯' {
			t.Fatalf("expected heavy underline under active tab at col %d, got %q in %q", i, runes[i], div)
		}
	}
	if runes[0] != '─' {
		t.Fatalf("expected regular divider before active tab, got %q", runes[0])
	}
}

func TestSlashDropdownDeclutterAndPrefixRanking(t *testing.T) {
	open, prefix, matches := slashDropdownState("/")
	if !open || prefix != "" {
		t.Fatalf("expected open dropdown with empty prefix on bare '/', got open=%v prefix=%q", open, prefix)
	}
	for _, cmd := range matches {
		if cmd.Name == "auto" || cmd.Name == "ask" || cmd.Name == "exit" {
			t.Fatalf("pure alias /%s should be hidden on bare '/' menu", cmd.Name)
		}
		if cmd.Name == "sidebar" && strings.Contains(strings.ToLower(cmd.Desc), "sessions") {
			t.Fatalf("stale /sidebar description still mentions sessions: %q", cmd.Desc)
		}
	}

	// Typing an alias explicitly still matches it.
	for _, alias := range []string{"auto", "ask", "exit"} {
		open, _, aliasMatches := slashDropdownState("/" + alias[:2])
		if !open {
			t.Fatalf("expected open dropdown for /%s", alias[:2])
		}
		found := false
		for _, cmd := range aliasMatches {
			if cmd.Name == alias {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected hidden alias /%s to match when typed as /%s", alias, alias[:2])
		}
	}

	// Exact prefix matches must appear before substring matches.
	open, _, rMatches := slashDropdownState("/r")
	if !open || len(rMatches) < 2 {
		t.Fatalf("expected multiple matches for /r, got %d", len(rMatches))
	}
	seenSubstring := false
	for _, cmd := range rMatches {
		isPrefix := strings.HasPrefix(cmd.Name, "r")
		if !isPrefix {
			seenSubstring = true
		} else if seenSubstring {
			t.Fatalf("prefix match /%s appeared after a substring match in /r results", cmd.Name)
		}
	}
}
