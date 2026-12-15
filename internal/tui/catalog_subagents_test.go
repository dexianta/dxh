package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// groupKinds lists each group's kind and its entries' titles, for assertions.
func groupKinds(groups []catalogGroup) map[string][]string {
	out := make(map[string][]string)
	for _, g := range groups {
		for _, e := range g.Entries {
			out[g.Kind] = append(out[g.Kind], e.Title)
		}
	}
	return out
}

func subagentEntries(now time.Time) []catalogEntry {
	return []catalogEntry{
		{SessionKey: "p", TaskID: "p", Title: "agentic system", Cwd: "/work/microset", Harness: core.HarnessAgy, Unread: true, UpdatedAt: now},
		{SessionKey: "u", TaskID: "u", Title: "my work", Cwd: "/work/dxh", Harness: core.HarnessClaude, UpdatedAt: now.Add(-time.Hour)},
		{SessionKey: "c1", TaskID: "c1", Title: "review-ui-claude", Cwd: "/work/microset-ui", Harness: core.HarnessClaude, Unread: true, UpdatedAt: now.Add(-time.Minute),
			ParentTaskID: "p", ParentName: "agentic system", ParentRootCwd: "/work/microset"},
		{SessionKey: "c2", TaskID: "c2", Title: "review-ui-codex", Cwd: "/work/microset-ui", Harness: core.HarnessCodex, Working: true, UpdatedAt: now.Add(-2 * time.Minute),
			ParentTaskID: "p", ParentName: "agentic system", ParentRootCwd: "/work/microset"},
		{SessionKey: "c3", TaskID: "c3", Title: "deploy-check", Cwd: "/work/dxh", Harness: core.HarnessCodex, YourTurn: true, Status: core.StateNeedsInput, UpdatedAt: now.Add(-3 * time.Minute),
			ParentTaskID: "p", ParentName: "agentic system", ParentRootCwd: "/work/microset"},
	}
}

// TestSubagentsGroupApart: in every grouping mode, sessions another session started leave
// UNREAD, WORKING and the rest for one SUB-AGENTS section, newest first; one that needs you
// stays in NEEDS YOU; a search shows them where they match.
func TestSubagentsGroupApart(t *testing.T) {
	m := newSearchTestModel(t)
	now := time.Now()
	for idx, mode := range catalogGroupOrder {
		m.catalogGroupIdx = idx
		_, groups, _ := m.buildCatalogFrom(subagentEntries(now))
		got := groupKinds(groups)
		if strings.Join(got["subagents"], ",") != "review-ui-claude,review-ui-codex" {
			t.Fatalf("%s: SUB-AGENTS should hold the two children, newest first, got %v", mode, got)
		}
		if strings.Join(got["your_turn"], ",") != "deploy-check" {
			t.Fatalf("%s: a sub-agent that needs you stays in NEEDS YOU, got %v", mode, got)
		}
		if strings.Join(got["unread"], ",") != "agentic system" || len(got["working"]) != 0 {
			t.Fatalf("%s: UNREAD and WORKING hold only the user's own sessions, got %v", mode, got)
		}
		for kind, titles := range got {
			if kind == "subagents" || kind == "your_turn" {
				continue
			}
			for _, title := range titles {
				if strings.HasPrefix(title, "review-") {
					t.Fatalf("%s: a sub-agent leaked into %s: %v", mode, kind, got)
				}
			}
		}
		if groups[len(groups)-1].Kind != "subagents" {
			t.Fatalf("%s: SUB-AGENTS should come last (before any Load older row), got %s", mode, groups[len(groups)-1].Kind)
		}
	}
	m.catalogGroupIdx = 0
	m.catalogQuery = []rune("review")
	_, groups, _ := m.buildCatalogFrom(subagentEntries(now))
	got := groupKinds(groups)
	if len(got["subagents"]) != 0 || strings.Join(got["unread"], ",") != "review-ui-claude" || strings.Join(got["working"], ",") != "review-ui-codex" {
		t.Fatalf("a search shows sub-agents where they match, got %v", got)
	}
}

// TestSubagentsRollIntoTheirParentsTab: a sub-agent's own folder gets no tab, a folder that
// also holds the user's own sessions keeps its tab, sub-agents count toward their parent's
// tab and All, and their unread and working don't light up badges while needing you does.
func TestSubagentsRollIntoTheirParentsTab(t *testing.T) {
	tabs := buildFolderTabs(subagentEntries(time.Now()), nil, nil)
	byCwd := make(map[string]folderTab)
	for _, tab := range tabs {
		byCwd[tab.Cwd] = tab
	}
	if _, ok := byCwd["/work/microset-ui"]; ok {
		t.Fatalf("a folder of only sub-agents should get no tab: %+v", tabs)
	}
	all, parent, own := byCwd[""], byCwd["/work/microset"], byCwd["/work/dxh"]
	if all.Count != 5 || parent.Count != 4 || own.Count != 1 {
		t.Fatalf("want All 5, the parent's tab 4 (itself + 3 sub-agents), dxh 1; got %d %d %d", all.Count, parent.Count, own.Count)
	}
	if all.Unread != 1 || all.Working != 0 || all.YourTurn != 1 {
		t.Fatalf("All badges: want ●1 (the parent), no working, ▲1 (the blocked sub-agent); got unread %d working %d needs %d", all.Unread, all.Working, all.YourTurn)
	}
	if parent.Unread != 1 || parent.Working != 0 || parent.YourTurn != 1 {
		t.Fatalf("parent tab badges: got unread %d working %d needs %d", parent.Unread, parent.Working, parent.YourTurn)
	}
}

// TestSubagentRowSaysWhoseItIs: a sub-agent's row names the session that started it, in the
// SUB-AGENTS section, in NEEDS YOU, and in search results.
func TestSubagentRowSaysWhoseItIs(t *testing.T) {
	m := newSearchTestModel(t)
	entries := subagentEntries(time.Now())
	for _, c := range []struct {
		e    catalogEntry
		kind string
	}{{entries[2], "subagents"}, {entries[4], "your_turn"}, {entries[2], "unread"}, {entries[3], "recent"}} {
		row := stripANSI(strings.Join(m.renderCatalogRowLines(c.e, false, "✦", c.kind, 110), "\n"))
		if !strings.Contains(row, "for agentic system") {
			t.Fatalf("%s row should say whose sub-agent it is:\n%s", c.kind, row)
		}
	}
	if row := stripANSI(strings.Join(m.renderCatalogRowLines(entries[1], false, "✦", "recent", 110), "\n")); strings.Contains(row, "for ") {
		t.Fatalf("the user's own session gets no parent label:\n%s", row)
	}
}

// TestSubagentsFromRealTasks: tasks spawned with a parent show up as sub-agents of it, in its
// folder tab, without a tab for their worktree, and the frame still fits the window.
func TestSubagentsFromRealTasks(t *testing.T) {
	m := newSearchTestModel(t)
	base := t.TempDir()
	microset, worktree, dxh := filepath.Join(base, "microset"), filepath.Join(base, "microset-agent-continue-ui"), filepath.Join(base, "dxh")
	for _, d := range []string{microset, worktree, dxh} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := m.mgr.CreateTask("agentic system", core.HarnessAgy, microset)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.mgr.CreateTask("my work", core.HarnessClaude, dxh); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, cwd string }{{"review-ui-claude", worktree}, {"review-ui-codex", worktree}, {"helper-in-dxh", dxh}} {
		if _, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: parent.ID, Name: c.name, Harness: core.HarnessClaude, Cwd: c.cwd}); err != nil {
			t.Fatal(err)
		}
	}
	grandchild := ""
	for _, e := range m.catalogEntries() {
		if e.Title == "review-ui-claude" {
			g, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: e.TaskID, Name: "nested-helper", Harness: core.HarnessClaude, Cwd: worktree})
			if err != nil {
				t.Fatal(err)
			}
			grandchild = g.ID
		}
	}
	entries := m.catalogEntries()
	for _, e := range entries {
		want := map[string]string{"review-ui-claude": "agentic system", "review-ui-codex": "agentic system", "helper-in-dxh": "agentic system", "nested-helper": "review-ui-claude"}[e.Title]
		if e.ParentName != want {
			t.Fatalf("%s: want parent %q, got %q", e.Title, want, e.ParentName)
		}
		if want != "" && projectRootForTab(e.ParentRootCwd) != microset {
			t.Fatalf("%s should belong to the top-level parent's folder, got %q", e.Title, e.ParentRootCwd)
		}
		if e.TaskID == grandchild && e.ParentTaskID == "" {
			t.Fatal("a nested sub-agent should be a sub-agent too")
		}
	}

	for _, size := range [][2]int{{140, 40}, {120, 40}} {
		m.width, m.height = size[0], size[1]
		view := stripANSI(m.View())
		if strings.Contains(view, "microset-agent") || !strings.Contains(view, "SUB-AGENTS (4)") || strings.Count(view, "for agentic system") != 3 || !strings.Contains(view, "for review-ui-claude") {
			t.Fatalf("%dx%d: expected the sub-agents in their own section, each saying whose it is, and no worktree tab:\n%s", m.width, m.height, view)
		}
		lines := strings.Split(m.View(), "\n")
		if len(lines) != m.height {
			t.Fatalf("frame has %d lines for a %d-line window", len(lines), m.height)
		}
		for i, ln := range lines {
			if w := lipgloss.Width(ln); w > m.width {
				t.Fatalf("line %d is %d wide:\n%s", i, w, stripANSI(ln))
			}
		}
	}
	m.catalogFolder = dxh
	if view := stripANSI(m.View()); strings.Contains(view, "helper-in-dxh") || !strings.Contains(view, "my work") {
		t.Fatalf("the dxh tab keeps the user's own session; its sub-agent moves to the parent's tab:\n%s", view)
	}
	m.catalogFolder = microset
	if view := stripANSI(m.View()); !strings.Contains(view, "SUB-AGENTS (4)") || !strings.Contains(view, "helper-in-dxh") {
		t.Fatalf("the parent's tab should list all its sub-agents:\n%s", view)
	}
}

// TestSubagentWhoseParentIsGoneIsOrdinary: a session whose parent no longer exists (killed or
// archived) is one of the user's own again; a nested one belongs to its top-level ancestor.
func TestSubagentWhoseParentIsGoneIsOrdinary(t *testing.T) {
	snap := func(id, parent, name, cwd string) manager.TaskSnapshot {
		return manager.TaskSnapshot{Task: core.Task{ID: id, ParentTaskID: parent, Name: name, Cwd: cwd}}
	}
	got := subagentParents([]manager.TaskSnapshot{
		snap("root", "", "agentic system", "/work/microset"),
		snap("child", "root", "review", "/work/wt"),
		snap("grandchild", "child", "nested", "/work/wt2"),
		snap("orphan", "killed-task", "leftover", "/work/old"),
	})
	if _, ok := got["orphan"]; ok {
		t.Fatal("a session whose parent is gone should not be a sub-agent")
	}
	if p := got["grandchild"]; p.name != "review" || p.rootCwd != "/work/microset" {
		t.Fatalf("a nested sub-agent names its parent and belongs to the top-level folder, got %+v", p)
	}
	if _, ok := got["root"]; ok || len(got) != 2 {
		t.Fatalf("only the two children are sub-agents, got %v", got)
	}
}
