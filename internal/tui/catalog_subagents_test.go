package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/adapter"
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
// UNREAD, WORKING and the rest for one SUB-AGENTS section, sorted by name. One that needs you
// stays in NEEDS YOU; a search shows them where they match.
func TestSubagentsGroupApart(t *testing.T) {
	m := newSearchTestModel(t)
	now := time.Now()
	for idx, mode := range catalogGroupOrder {
		m.catalogGroupIdx = idx
		_, groups, _ := m.buildCatalogFrom(subagentEntries(now))
		got := groupKinds(groups)
		if strings.Join(got["subagents"], ",") != "review-ui-claude,review-ui-codex" {
			t.Fatalf("%s: SUB-AGENTS should hold the two children, sorted by name, got %v", mode, got)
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
	got := manager.SubagentParents([]manager.TaskSnapshot{
		snap("root", "", "agentic system", "/work/microset"),
		snap("child", "root", "review", "/work/wt"),
		snap("grandchild", "child", "nested", "/work/wt2"),
		snap("orphan", "killed-task", "leftover", "/work/old"),
	})
	if _, ok := got["orphan"]; ok {
		t.Fatal("a session whose parent is gone should not be a sub-agent")
	}
	if p := got["grandchild"]; p.Name != "review" || p.RootCwd != "/work/microset" {
		t.Fatalf("a nested sub-agent names its parent and belongs to the top-level folder, got %+v", p)
	}
	if _, ok := got["root"]; ok || len(got) != 2 {
		t.Fatalf("only the two children are sub-agents, got %v", got)
	}
}

// manySubagents: the parent, then n idle sub-agents a minute apart (sub-0 newest), plus the
// sub-agents named in working, which are an hour old and working.
func manySubagents(now time.Time, n int, working ...string) []catalogEntry {
	out := []catalogEntry{{SessionKey: "p", TaskID: "p", Title: "agentic system", Cwd: "/work/microset", Harness: core.HarnessAgy, UpdatedAt: now}}
	child := func(title string, at time.Time, working bool) catalogEntry {
		return catalogEntry{SessionKey: title, TaskID: title, Title: title, Cwd: "/work/microset-ui", Harness: core.HarnessClaude, Working: working, UpdatedAt: at,
			ParentTaskID: "p", ParentName: "agentic system", ParentRootCwd: "/work/microset"}
	}
	for i := 0; i < n; i++ {
		out = append(out, child(fmt.Sprintf("sub-%d", i), now.Add(-time.Duration(i+1)*time.Minute), false))
	}
	for i, title := range working {
		out = append(out, child(title, now.Add(-time.Hour-time.Duration(i)*time.Minute), true))
	}
	return out
}

func subagentsGroup(t *testing.T, groups []catalogGroup) catalogGroup {
	t.Helper()
	for _, g := range groups {
		if g.Kind == "subagents" {
			return g
		}
	}
	t.Fatalf("no SUB-AGENTS group in %v", groupKinds(groups))
	return catalogGroup{}
}

func entryTitles(entries []catalogEntry) string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Title)
	}
	return strings.Join(out, ",")
}

// TestSubagentsSectionIsCapped: SUB-AGENTS shows every working sub-agent, then the newest
// others up to the cap, newest first, and folds the rest into one "N more" row; the header
// keeps the total; expanded, it lists them all and closes with "Show fewer".
func TestSubagentsSectionIsCapped(t *testing.T) {
	m := newSearchTestModel(t)
	now := time.Now()

	_, groups, flat := m.buildCatalogFrom(manySubagents(now, 9, "old-but-working"))
	g := subagentsGroup(t, groups)
	if got := entryTitles(g.Entries); got != "sub-0,sub-1,sub-2,sub-3,old-but-working,5 more sub-agents" {
		t.Fatalf("collapsed SUB-AGENTS: want the 4 newest, the working one past them, and a 5 more row, got %s", got)
	}
	if last := g.Entries[len(g.Entries)-1]; last.SubagentsMore != 5 || flat[len(flat)-1].SubagentsMore != 5 {
		t.Fatalf("the section should close with a row hiding 5, got %+v", last)
	}
	if g.Total != 10 {
		t.Fatalf("the header should count all 10 sub-agents, got %d", g.Total)
	}

	// More working than the cap: all of them, nothing idle.
	_, groups, _ = m.buildCatalogFrom(manySubagents(now, 2, "w0", "w1", "w2", "w3", "w4", "w5"))
	if got := entryTitles(subagentsGroup(t, groups).Entries); got != "w0,w1,w2,w3,w4,w5,2 more sub-agents" {
		t.Fatalf("every working sub-agent stays shown, got %s", got)
	}

	// At the cap: no row.
	_, groups, _ = m.buildCatalogFrom(manySubagents(now, 5))
	if got := entryTitles(subagentsGroup(t, groups).Entries); got != "sub-0,sub-1,sub-2,sub-3,sub-4" {
		t.Fatalf("five sub-agents need no more row, got %s", got)
	}
	_, groups, _ = m.buildCatalogFrom(manySubagents(now, 6))
	if got := entryTitles(subagentsGroup(t, groups).Entries); got != "sub-0,sub-1,sub-2,sub-3,sub-4,1 more sub-agent" {
		t.Fatalf("one past the cap, got %s", got)
	}

	m.catalogSubagentsAll = true
	_, groups, _ = m.buildCatalogFrom(manySubagents(now, 9, "old-but-working"))
	g = subagentsGroup(t, groups)
	want := "sub-0,sub-1,sub-2,sub-3,sub-4,sub-5,sub-6,sub-7,sub-8,old-but-working,Show fewer"
	if got := entryTitles(g.Entries); got != want || g.Entries[len(g.Entries)-1].SubagentsMore != -1 || g.Total != 10 {
		t.Fatalf("expanded SUB-AGENTS: want %s, got %s (total %d)", want, got, g.Total)
	}
	m.catalogSubagentsAll = false

	// A search stays complete and mixed: every match, no toggle row, collapsed or not.
	m.catalogQuery = []rune("sub-")
	_, _, flat = m.buildCatalogFrom(manySubagents(now, 9, "sub-working"))
	if len(flat) != 10 {
		t.Fatalf("a search should list all 10 matching sub-agents, got %s", entryTitles(flat))
	}
	for _, e := range flat {
		if e.isToggleRow() || e.ParentTaskID == "" {
			t.Fatalf("a search lists sessions only, got %s", entryTitles(flat))
		}
	}
}

// TestSubagentsMoreRowToggles: Enter on the "N more" row lists every sub-agent, Enter on
// "Show fewer" folds them again and leaves the cursor on the "N more" row; the header keeps
// the total and the frame fits the window either way.
func TestSubagentsMoreRowToggles(t *testing.T) {
	m := newSearchTestModel(t)
	base := t.TempDir()
	microset, worktree := filepath.Join(base, "microset"), filepath.Join(base, "microset-wt")
	for _, d := range []string{microset, worktree} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := m.mgr.CreateTask("agentic system", core.HarnessAgy, microset)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if _, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: parent.ID, Name: fmt.Sprintf("helper-%d", i), Harness: core.HarnessClaude, Cwd: worktree}); err != nil {
			t.Fatal(err)
		}
	}
	toggleAt := func() int {
		_, _, flat := m.buildCatalog()
		for i, e := range flat {
			if e.SubagentsMore != 0 {
				return i
			}
		}
		t.Fatalf("no toggle row in %s", entryTitles(flat))
		return -1
	}
	fits := func(state string) string {
		t.Helper()
		var view string
		for _, size := range [][2]int{{140, 40}, {120, 40}, {80, 24}} {
			m.width, m.height = size[0], size[1]
			lines := strings.Split(m.View(), "\n")
			if len(lines) != m.height {
				t.Fatalf("%s %dx%d: frame has %d lines", state, m.width, m.height, len(lines))
			}
			for i, ln := range lines {
				if w := lipgloss.Width(ln); w > m.width {
					t.Fatalf("%s %dx%d: line %d is %d wide:\n%s", state, m.width, m.height, i, w, stripANSI(ln))
				}
			}
			if size[1] == 40 {
				view = stripANSI(m.View())
			}
		}
		m.width, m.height = 140, 40
		return view
	}

	for _, folder := range []string{"", microset} {
		m.catalogFolder = folder
		m.catalogSubagentsAll = false
		view := fits("collapsed")
		if !strings.Contains(view, "SUB-AGENTS (8)") || !strings.Contains(view, "▸ 3 more sub-agents (Enter)") || strings.Count(view, "for agentic system") != 5 {
			t.Fatalf("tab %q: want 5 of 8 sub-agents and a 3 more row:\n%s", folder, view)
		}

		more := toggleAt()
		m.catalogCursor = more
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if !m.catalogSubagentsAll || m.mode != modeCatalog {
			t.Fatalf("tab %q: Enter on the more row should expand the section in place", folder)
		}
		view = fits("expanded")
		if !strings.Contains(view, "SUB-AGENTS (8)") || !strings.Contains(view, "▾ Show fewer (Enter)") || strings.Count(view, "for agentic system") != 8 {
			t.Fatalf("tab %q: want all 8 sub-agents and a Show fewer row:\n%s", folder, view)
		}

		fewer := toggleAt()
		if fewer != more+3 {
			t.Fatalf("tab %q: Show fewer should sit 3 rows below where the more row was, got %d vs %d", folder, fewer, more)
		}
		m.catalogCursor = fewer
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		_, _, flat := m.buildCatalog()
		if m.catalogSubagentsAll || m.catalogCursor >= len(flat) || flat[m.catalogCursor].SubagentsMore != 3 {
			t.Fatalf("tab %q: collapsing should leave the cursor on the 3 more row, cursor %d of %s", folder, m.catalogCursor, entryTitles(flat))
		}
	}
}

func TestParentMarkedWorkingWhenChildSubagentRunning(t *testing.T) {
	m := newSearchTestModel(t)
	stubReady := make(chan *stubAdapter, 4)
	m.testManager().SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 16), onSend: func(st *stubAdapter, text string) {
			st.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			stubReady <- st
		}}, nil
	})

	microset := filepath.Join(t.TempDir(), "microset")
	if err := os.MkdirAll(microset, 0o755); err != nil {
		t.Fatal(err)
	}
	parent, err := m.mgr.CreateTask("agent", core.HarnessAgy, microset)
	if err != nil {
		t.Fatal(err)
	}
	child, err := m.mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: parent.ID,
		Name:         "release-review-claude",
		Harness:      core.HarnessClaude,
		Cwd:          microset,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Start the child running while the parent stays idle.
	if err := m.mgr.SendPrompt(child.ID, "review release"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if snap, ok := m.mgr.Snapshot(parent.ID); ok && snap.RunningSubagents == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	snap, ok := m.mgr.Snapshot(parent.ID)
	if !ok || snap.RunningSubagents != 1 {
		t.Fatalf("expected parent RunningSubagents=1 while child runs, got ok=%v snap=%+v", ok, snap)
	}
	if !strings.Contains(snap.Summary, "release-review-claude") {
		t.Fatalf("expected parent Summary to name running sub-agent, got %q", snap.Summary)
	}
	if snap.RunningSince.IsZero() {
		t.Fatalf("expected parent RunningSince to inherit child's start time")
	}

	tabs, groups, _ := m.buildCatalog()
	got := groupKinds(groups)
	if strings.Join(got["working"], ",") != "agent" {
		t.Fatalf("expected idle parent with running child in WORKING, got groups=%v", got)
	}
	if strings.Join(got["subagents"], ",") != "release-review-claude" {
		t.Fatalf("expected running child in SUB-AGENTS, got groups=%v", got)
	}
	for _, tab := range tabs {
		if tab.Cwd == microset && tab.Working != 1 {
			t.Fatalf("expected microset tab Working=1 (parent only, no double-count), got %+v", tab)
		}
	}

	// Once the child finishes, parent's RunningSubagents drops to 0 (and if auto-handoff
	// wakes the parent, finishing the parent's turn leaves WORKING cleanly).
	var childStub *stubAdapter
	select {
	case childStub = <-stubReady:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for child adapter to start")
	}
	childStub.events <- core.Event{Type: core.EventTurnDone}
	childStub.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case pStub := <-stubReady:
			pStub.events <- core.Event{Type: core.EventTurnDone}
			pStub.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		default:
		}
		if snap, ok := m.mgr.Snapshot(parent.ID); ok && snap.RunningSubagents == 0 && snap.Task.State == core.StateIdle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if snap, _ := m.mgr.Snapshot(parent.ID); snap.RunningSubagents != 0 {
		t.Fatalf("expected parent RunningSubagents=0 after child finishes, got %+v", snap)
	}
	_, groupsAfter, _ := m.buildCatalog()
	if gotAfter := groupKinds(groupsAfter); len(gotAfter["working"]) != 0 {
		t.Fatalf("expected parent to leave WORKING after child finishes, got %v", gotAfter)
	}
}
