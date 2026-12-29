package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// briefPaneModel is a Catalog with sessions in two folders, its brief answered by a stub
// that reports which folder it was asked about.
func briefPaneModel(t *testing.T) *Model {
	t.Helper()
	m, _ := briefPaneModelAsked(t)
	return m
}

// briefPaneModelAsked also returns the folders the model was asked to brief.
func briefPaneModelAsked(t *testing.T) (*Model, *[]string) {
	t.Helper()
	asked := new([]string)
	m := newSearchTestModel(t)
	t.Setenv("DXH_CATALOG_CONNECTIONS", writeCatalogFixture(t, "connections.json", "[]"))
	if err := m.mgr.SaveSetting(catalogConnectionSetting+"_choice", `{"harness":"codex"}`); err != nil {
		t.Fatal(err)
	}
	original := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool { return h == core.HarnessCodex })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(original) })
	m.btwRunner = func(ctx context.Context, _ adapter.BtwOptions, prompt string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		folder := "alpha"
		if strings.Contains(prompt, "Beta work") {
			folder = "beta"
		}
		*asked = append(*asked, folder)
		// Wide runes with no space to wrap at, to keep the pane honest about cells.
		return `{"items":[{"kind":"done","text":"Brief for ` + folder + `. ` + strings.Repeat("界", 70) + `","sources":[1,2]}]}`, nil
	}
	now := time.Now()
	sessions := []discover.Session{
		{Harness: core.HarnessAgy, SessionID: "a", Cwd: "/work/alpha", Title: "Alpha work", Status: "idle", UpdatedAt: now,
			Transcript: writeCatalogFixture(t, "a.jsonl", "{\"type\":\"USER_INPUT\",\"content\":\"Add it and test it\"}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":\"Added it.\"}\n{\"type\":\"USER_INPUT\",\"content\":\"Now ship it\"}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":\"Shipped.\"}\n")},
		{Harness: core.HarnessAgy, SessionID: "a2", Cwd: "/work/alpha", Title: "Alpha docs", Status: "idle", UpdatedAt: now.Add(-30 * time.Second),
			Transcript: writeCatalogFixture(t, "a2.jsonl", "{\"type\":\"USER_INPUT\",\"content\":\"Document it\"}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":\"Documented it.\"}\n")},
		{Harness: core.HarnessAgy, SessionID: "b", Cwd: "/work/beta", Title: "Beta work", Status: "idle", UpdatedAt: now.Add(-time.Minute),
			Transcript: writeCatalogFixture(t, "b.jsonl", "{\"type\":\"USER_INPUT\",\"content\":\"Fix it\"}\n{\"type\":\"PLANNER_RESPONSE\",\"content\":\"Fixed it.\"}\n")},
	}
	for i := range 30 {
		sessions = append(sessions, discover.Session{Harness: core.HarnessCodex, SessionID: "old" + string(rune('A'+i)), Cwd: "/work/alpha",
			Title: "Earlier " + string(rune('A'+i)), Status: "idle", UpdatedAt: now.Add(-time.Duration(2+i) * time.Hour)})
	}
	m.discoverRes.Sessions = sessions
	m.catalogLoading = false
	return m, asked
}

func pressKey(m *Model, key string) tea.Cmd {
	msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	switch key {
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		msg = tea.KeyMsg{Type: tea.KeyTab}
	case "up":
		msg = tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		msg = tea.KeyMsg{Type: tea.KeyDown}
	}
	_, cmd := m.Update(msg)
	return cmd
}

// TestBriefPaneSplitsTheListColumn: B splits the list's column like a tmux pane, every frame
// still fills the window exactly, and the selected session stays in view above the pane.
func TestBriefPaneSplitsTheListColumn(t *testing.T) {
	for _, size := range []struct{ w, h int }{{100, 40}, {150, 40}, {150, 24}} {
		m := briefPaneModel(t)
		m.width, m.height = size.w, size.h
		m.catalogFolder = "/work/alpha"
		m.View()
		runTopicsCmd(m, pressKey(m, "B"))
		_, _, flat := m.buildCatalog()
		m.catalogCursor = len(flat) - 1
		frame := m.View()
		lines := strings.Split(frame, "\n")
		if len(lines) != m.height {
			t.Fatalf("%dx%d: frame has %d lines", m.width, m.height, len(lines))
		}
		for i, ln := range lines {
			if w := lipgloss.Width(ln); w > m.width {
				t.Fatalf("%dx%d: line %d is %d wide:\n%s", m.width, m.height, i, w, stripANSI(ln))
			}
		}
		plain := stripANSI(frame)
		if !m.briefDrawn || !strings.Contains(plain, "Folder Brief · alpha") || !strings.Contains(plain, "• Brief for alpha.") {
			t.Fatalf("%dx%d: expected alpha's brief in the pane:\n%s", m.width, m.height, plain)
		}
		selected := -1
		for i, ln := range strings.Split(plain, "\n") {
			if strings.Contains(ln, "▌") && strings.Contains(ln, flat[len(flat)-1].Title) {
				selected = i
			}
		}
		if selected < 3 || selected >= m.briefTop-1 {
			t.Fatalf("%dx%d: the selected session (row %d) should show above the pane (row %d):\n%s", m.width, m.height, selected, m.briefTop-1, plain)
		}
		if m.width >= 116 && !strings.Contains(plain, "┤") {
			t.Fatalf("%dx%d: the pane's divider should meet the Peek pane's border:\n%s", m.width, m.height, plain)
		}
	}
}

// TestBriefPaneKeys: the pane takes only its own keys; Esc hands them back, B closes it.
func TestBriefPaneKeys(t *testing.T) {
	m := briefPaneModel(t)
	m.width, m.height = 100, 40
	m.catalogFolder = "/work/alpha"
	m.catalogFolderFocus = true
	m.View()
	runTopicsCmd(m, pressKey(m, "B"))
	m.View()
	if !m.briefOpen || !m.briefFocus || m.catalogFolderFocus {
		t.Fatal("B should open the pane with the keys, even from the folder bar")
	}
	cursor := m.catalogCursor
	pressKey(m, "down")
	if m.catalogCursor != cursor {
		t.Fatal("arrows in the pane moved the session list")
	}
	pressKey(m, "/")
	if !m.catalogSearchMode {
		t.Fatal("keys the pane doesn't use should reach the list")
	}
	pressKey(m, "esc")
	pressKey(m, "esc")
	if !m.briefOpen || m.briefFocus {
		t.Fatal("Esc should leave the pane open and give the list the keys")
	}
	pressKey(m, "down")
	if m.catalogCursor == cursor {
		t.Fatal("arrows should move the list once it has the keys")
	}
	pressKey(m, "B")
	if !m.briefFocus {
		t.Fatal("B from the list should give an open pane the keys")
	}
	// Topics has the whole window, so the pane isn't drawn and doesn't take the keys.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}, Alt: true})
	m.View()
	pressKey(m, "esc")
	if m.briefDrawn || !m.briefFocus {
		t.Fatal("the pane took keys on the Topics tab, where it isn't drawn")
	}
	m.catalogFolder = "/work/alpha"
	m.View()
	pressKey(m, "B")
	m.View()
	if m.briefOpen || m.briefDrawn {
		t.Fatal("B in the pane should close it")
	}
	// Too short a window for the pane: B says so, asks no model, and leaves the list its keys.
	m.height = 16
	m.View()
	if cmd := pressKey(m, "B"); cmd != nil || m.briefOpen || m.toast == "" {
		t.Fatal("B in a short window should only explain why there's no pane")
	}
	m.View()
	if m.briefDrawn {
		t.Fatal("the pane should not squeeze into a short window")
	}
	cursor = m.catalogCursor
	pressKey(m, "down")
	if m.catalogCursor == cursor {
		t.Fatal("an undrawn pane took the list's keys")
	}
}

func TestBriefFocusDoesNotFollowFolderNavigation(t *testing.T) {
	m := briefPaneModel(t)
	m.width, m.height = 100, 40
	m.catalogFolder = "/work/alpha"
	m.View()
	runTopicsCmd(m, pressKey(m, "B"))
	m.View()
	pressKey(m, "t")
	if !m.catalogFolderFocus || m.briefFocus {
		t.Fatal("focusing the folder bar should release Brief focus")
	}
	pressKey(m, "down")
	pressKey(m, "down")
	if m.catalogFolderFocus || m.briefFocus || m.catalogCursor != 1 {
		t.Fatalf("both Down presses should leave focus on the session list, cursor=%d", m.catalogCursor)
	}
	pressKey(m, "B")
	pressKey(m, "tab")
	if m.catalogFolder != "/work/beta" || !m.briefOpen || m.briefFocus {
		t.Fatal("switching folders should keep Brief visible and give the session list focus")
	}
}

// TestBriefPaneMouse: the wheel over the pane scrolls the brief, not the list; a click gives
// the pane the keys and a click on the list takes them back.
func TestBriefPaneMouse(t *testing.T) {
	m := briefPaneModel(t)
	m.width, m.height = 100, 30
	m.catalogFolder = "/work/alpha"
	m.View()
	runTopicsCmd(m, pressKey(m, "B"))
	pressKey(m, "esc")
	m.View()
	cursor := m.catalogCursor
	m.Update(tea.MouseMsg{X: 5, Y: m.briefTop + 1, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	if m.catalogCursor != cursor {
		t.Fatal("the wheel over the pane moved the session list")
	}
	m.Update(tea.MouseMsg{X: 5, Y: m.briefTop + 1, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if !m.briefFocus {
		t.Fatal("a click in the pane should give it the keys")
	}
	m.Update(tea.MouseMsg{X: 5, Y: 5, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.briefFocus {
		t.Fatal("a click on the list should give the keys back")
	}
	m.Update(tea.MouseMsg{X: 5, Y: 5, Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	if m.catalogCursor == cursor {
		t.Fatal("the wheel over the list should still move it")
	}
	// A click on a session the brief cites picks it.
	m.catalogAssistant.scroll = 0
	m.View()
	row := -1
	for i, ln := range m.lastFrameLines {
		if strings.Contains(stripANSI(ln), "↳ Alpha docs") {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("no second source in the pane:\n%s", stripANSI(strings.Join(m.lastFrameLines, "\n")))
	}
	m.Update(tea.MouseMsg{X: 8, Y: row, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if s := m.catalogAssistant; s.cursor < 0 || s.cursor >= len(s.sources) || s.sources[s.cursor].entry.Title != "Alpha docs" {
		t.Fatalf("the click should pick Alpha docs, got cursor %d", s.cursor)
	}
}

// TestBriefPaneOpeningASessionKeepsTheBrief: Enter on a waiting session before the summary
// lands opens it, and the summary still arrives for when you come back.
func TestBriefPaneOpeningASessionKeepsTheBrief(t *testing.T) {
	m := briefPaneModel(t)
	m.width, m.height = 100, 40
	m.catalogFolder = "/work/alpha"
	m.discoverRes.Sessions[0].Status = "needs_input"
	m.View()
	brief := pressKey(m, "B")
	m.View()
	if s := m.catalogAssistant; !s.loading || len(s.sources) == 0 || s.sources[0].entry.Title != "Alpha work" {
		t.Fatalf("expected the waiting session under the cursor while the brief loads, got %+v", s.sources)
	}
	pressKey(m, "enter")
	if m.briefFocus {
		t.Fatal("the list should have the keys when you come back")
	}
	m.Update(brief())
	m.mode, m.catalogImporting = modeCatalog, false
	if view := stripANSI(m.View()); m.catalogAssistant.loading || !strings.Contains(view, "Brief for alpha.") {
		t.Fatalf("the brief should have landed while the session was open:\n%s", view)
	}
}

// TestBriefPaneFollowsTheFolderTab: switching tabs briefs the new folder and cancels the
// brief still on its way for the old one, so only the last folder's lands.
func TestBriefPaneFollowsTheFolderTab(t *testing.T) {
	m, asked := briefPaneModelAsked(t)
	m.width, m.height = 100, 40
	m.catalogFolder = "/work/alpha"
	m.View()
	alpha := pressKey(m, "B")
	pressKey(m, "esc")
	m.View()
	beta := pressKey(m, "tab")
	if m.catalogFolder != "/work/beta" || m.catalogAssistant.folder != "/work/beta" || !m.catalogAssistant.loading {
		t.Fatalf("the pane should follow the tab to beta, got tab %q brief %q", m.catalogFolder, m.catalogAssistant.folder)
	}
	m.Update(alpha())
	runTopicsCmd(m, beta)
	if len(*asked) != 1 || (*asked)[0] != "beta" {
		t.Fatalf("alpha's brief should have been canceled before asking the model; asked %v", *asked)
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "Folder Brief · beta") || !strings.Contains(view, "Brief for beta.") || strings.Contains(view, "Brief for alpha.") {
		t.Fatalf("expected only beta's brief:\n%s", view)
	}
}

// TestBriefPaneCountsFollowTheCatalog: the pane stays open while sessions change, so its
// counts come from the Catalog as it is now, without asking the model again.
func TestBriefPaneCountsFollowTheCatalog(t *testing.T) {
	m, asked := briefPaneModelAsked(t)
	m.width, m.height = 100, 40
	m.catalogFolder = "/work/alpha"
	m.View()
	runTopicsCmd(m, pressKey(m, "B"))
	if view := stripANSI(m.View()); !strings.Contains(view, "Doing (0)") {
		t.Fatalf("expected nothing waiting yet:\n%s", view)
	}
	m.catalogAssistant.cursor = 99
	m.discoverRes.Sessions[0].Status = "needs_input"
	if view := stripANSI(m.View()); !strings.Contains(view, "Doing (1)") {
		t.Fatalf("the pane should count the session now waiting:\n%s", view)
	}
	if len(*asked) != 1 {
		t.Fatalf("updating the counts asked the model again: %v", *asked)
	}
	if s := m.catalogAssistant; s.cursor != len(s.sources)-1 {
		t.Fatalf("the cursor should stay on a source, got %d of %d", s.cursor, len(s.sources))
	}
}
