package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
)

func keymapHas(sections []keySection, token string) bool {
	for _, s := range sections {
		for _, b := range s.Binds {
			for _, f := range strings.Fields(b.Keys) {
				if f == token {
					return true
				}
			}
		}
	}
	return false
}

func keyMsgFor(k string) tea.KeyMsg {
	switch k {
	case "ctrl+r":
		return tea.KeyMsg{Type: tea.KeyCtrlR}
	case "ctrl+t":
		return tea.KeyMsg{Type: tea.KeyCtrlT}
	case "ctrl+\\":
		return tea.KeyMsg{Type: tea.KeyCtrlBackslash}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

// TestCatalogKeymapMatchesHandlers presses a sample of documented Catalog keys and checks
// each does what the help says — and that the help lists it.
func TestCatalogKeymapMatchesHandlers(t *testing.T) {
	cases := []struct {
		key, token string
		check      func(m *Model) bool
	}{
		{"g", "g", func(m *Model) bool { return m.catalogGroupIdx == 1 }},
		{"v", "v", func(m *Model) bool { return !m.showPeek }},
		{"m", "m", func(m *Model) bool { return m.catalogShowOlder }},
		{"2", "2", func(m *Model) bool { return m.catalogFilterH == core.HarnessCodex }},
		{"u", "u", func(m *Model) bool { return m.mode == modeUsage }},
		{"T", "T", func(m *Model) bool { return m.mode == modeTheme }},
		{"y", "y", func(m *Model) bool { return m.mode == modePermissions }},
		{"n", "n", func(m *Model) bool { return m.mode == modeNewTask }},
		{"/", "/", func(m *Model) bool { return m.catalogSearchMode }},
		{"t", "t", func(m *Model) bool { return m.catalogFolderFocus }},
		{"tab", "Tab", func(m *Model) bool { return m.catalogFolder != "" }},
		{"L", "L", func(m *Model) bool { return m.mode == modeHelp && m.helpView == helpLog }},
		{"?", "?", func(m *Model) bool { return m.mode == modeHelp && m.helpView == helpKeys }},
		{"ctrl+r", "Ctrl+R", func(m *Model) bool { return m.catalogLoading }},
	}
	for _, c := range cases {
		m := uxCatalogModel(t, 120, 30)
		if !keymapHas(catalogKeymap(), c.token) {
			t.Errorf("help for Catalog does not list %q", c.token)
		}
		m.Update(keyMsgFor(c.key))
		if !c.check(m) {
			t.Errorf("Catalog key %q did not do what the help says", c.key)
		}
	}
	// The pin key and the Space/seen key act on the selected row.
	m := uxCatalogModel(t, 120, 30)
	_, _, flat := m.buildCatalog()
	sel := flat[m.catalogCursor]
	m.Update(keyMsgFor("*"))
	if m.mgr.SessionMeta(sel.SessionKey).Pinned == sel.Pinned {
		t.Errorf("* should toggle the pin on the selected session")
	}
}

func TestChatKeymapMatchesHandlers(t *testing.T) {
	m, _ := permHarness(t, &core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow", Details: "x"})
	for _, tok := range []string{"Esc", "Ctrl+T", "Ctrl+\\", "Ctrl+R", "Alt+A", "Ctrl+Y", "y", "a"} {
		if !keymapHas(chatKeymap(), tok) {
			t.Errorf("help for Chat does not list %q", tok)
		}
	}
	if keymapHas(chatKeymap(), "Ctrl+A") {
		t.Errorf("Ctrl+A is cursor-home in the composer, not jump-to-attention")
	}
	thinking := m.showThinking
	m.Update(keyMsgFor("ctrl+t"))
	if m.showThinking == thinking {
		t.Errorf("Ctrl+T should toggle thinking")
	}
	side := m.showSidebar
	m.Update(keyMsgFor("ctrl+\\"))
	if m.showSidebar == side {
		t.Errorf("Ctrl+\\ should toggle the sessions box")
	}
	m.Update(keyMsgFor("?"))
	if m.mode != modeHelp || !m.helpForChat() {
		t.Fatalf("? on empty input should open the Chat keys sheet")
	}
	m.Update(keyMsgFor("esc"))
	if m.mode != modeChat {
		t.Fatalf("Esc should close help back to Chat, got %v", m.mode)
	}
	m.Update(keyMsgFor("esc"))
	if m.mode != modeCatalog {
		t.Fatalf("Esc on empty input should return to Catalog, got %v", m.mode)
	}
}

func TestHelpIsPerScreenScrollableAndFits(t *testing.T) {
	m := uxCatalogModel(t, 80, 24)
	m.Update(keyMsgFor("?"))
	cat := stripANSI(m.View())
	if !strings.Contains(cat, "Keys · Catalog") || strings.Contains(cat, "Back to Catalog") {
		t.Fatalf("Catalog help must be Catalog-specific:\n%s", cat)
	}
	if !strings.Contains(cat, "more · PgDn") {
		t.Fatalf("a clipped help sheet must say there is more:\n%s", cat)
	}
	// ↓ scrolls instead of closing; Esc closes.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.mode != modeHelp || m.helpScroll != 2 {
		t.Fatalf("↓ should scroll help (mode=%v scroll=%d)", m.mode, m.helpScroll)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.mode != modeHelp || m.helpScroll != 1 {
		t.Fatalf("↑ should scroll help, not close it")
	}
	// Scrolling to the end reaches the last Catalog section.
	m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if v := stripANSI(m.View()); !strings.Contains(v, "Esc") || !strings.Contains(v, "Clear the filter") {
		t.Fatalf("End should reveal the folder-bar section:\n%s", v)
	}
	m.Update(keyMsgFor("esc"))
	if m.mode != modeCatalog {
		t.Fatalf("Esc should close help")
	}

	for _, sz := range [][2]int{{60, 20}, {80, 24}, {120, 30}, {200, 50}} {
		m := uxCatalogModel(t, sz[0], sz[1])
		assertLayoutFits(t, fmt.Sprintf("catalog %dx%d", sz[0], sz[1]), m.View(), sz[0], sz[1])
		m.Update(keyMsgFor("?"))
		assertLayoutFits(t, fmt.Sprintf("catalog help %dx%d", sz[0], sz[1]), m.View(), sz[0], sz[1])
		if head := stripANSI(strings.SplitN(m.View(), "\n", 2)[0]); !strings.Contains(head, "DXH") {
			t.Errorf("%dx%d: help pushed the header off-screen: %q", sz[0], sz[1], head)
		}
	}
	for _, sz := range [][2]int{{60, 20}, {80, 24}, {120, 30}} {
		m, _ := permHarness(t, &core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow", Details: "x"})
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.Update(keyMsgFor("?"))
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("chat help %dx%d", sz[0], sz[1]), view, sz[0], sz[1])
		plain := stripANSI(view)
		if !strings.Contains(strings.SplitN(plain, "\n", 2)[0], "DXH") || !strings.Contains(plain, "Keys · Chat") {
			t.Errorf("%dx%d: chat help must keep the header and be Chat-specific:\n%s", sz[0], sz[1], plain)
		}
	}
}

func TestCatalogFooterKeepsEssentialHintsWhenNarrow(t *testing.T) {
	for _, w := range []int{200, 80, 60, 40} {
		m := uxCatalogModel(t, w, 20)
		lines := strings.Split(m.View(), "\n")
		footer := stripANSI(lines[len(lines)-2])
		if !strings.Contains(footer, "? keys") || !strings.Contains(footer, "Enter open") {
			t.Errorf("width %d: footer lost essential hints: %q", w, footer)
		}
		if w >= 60 && !strings.Contains(footer, "n new") {
			t.Errorf("width %d: footer lost n new: %q", w, footer)
		}
		if w >= 200 {
			if !strings.Contains(footer, "x kill") || !strings.Contains(footer, "M hosts") {
				t.Errorf("width %d: footer should include x kill and M hosts: %q", w, footer)
			}
		}
		assertLayoutFits(t, fmt.Sprintf("catalog footer %d", w), m.View(), w, 20)
	}
	m := uxCatalogModel(t, 60, 20)
	m.Update(keyMsgFor("t"))
	lines := strings.Split(m.View(), "\n")
	if footer := stripANSI(lines[len(lines)-2]); !strings.Contains(footer, "pick folder") || !strings.Contains(footer, "? keys") {
		t.Errorf("folder-bar footer should come from the folder keymap: %q", footer)
	}
}

func TestLogShowsRecentToastsNewestFirst(t *testing.T) {
	m, _ := permHarness(t, &core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow", Details: "x"})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.setErrorToast("Open error: boom")
	m.setToast("Marked seen")
	snap, _ := m.mgr.Snapshot(m.activeTaskID)
	m.executeSlashCommand(snap, "log", "")
	if m.mode != modeHelp || m.helpView != helpLog {
		t.Fatalf("/log should open the message log")
	}
	view := stripANSI(m.View())
	iSeen, iErr := strings.Index(view, "Marked seen"), strings.Index(view, "✗ Open error: boom")
	if iSeen < 0 || iErr < 0 || iSeen > iErr {
		t.Fatalf("log should list toasts newest first with errors marked:\n%s", view)
	}
	if !isBuiltinSlashCommand("log") || !isBuiltinSlashCommand("tips") {
		t.Fatalf("/log and /tips must be built-in commands")
	}
}

func TestHQKeymapAndSlashOptions(t *testing.T) {
	var catalogLabel, chatSection bool
	for _, section := range catalogKeymap() {
		for _, binding := range section.Binds {
			catalogLabel = catalogLabel || (binding.Keys == "Q" && binding.Desc == "Enable/open Topics & sub-agents")
		}
	}
	for _, section := range chatKeymap() {
		chatSection = chatSection || section.Title == "TOPICS & SUB-AGENTS (floating box)"
	}
	if !catalogLabel || !chatSection {
		t.Fatal("keymap should label the Catalog shortcut and the floating box")
	}
	for _, token := range []string{"Tab", "←", "Esc", "Alt+0", "Ctrl+P", "/hq", "/topics", "/agents", "new", "clear", "--fresh", "history", "restore"} {
		if !keymapHas(chatKeymap(), token) {
			t.Errorf("Topics & sub-agents shortcuts should document %q", token)
		}
	}
	for _, name := range []string{"hq", "topics", "agents"} {
		active, command, _, options := slashArgDropdownState("/" + name + " ")
		if !active || !isBuiltinSlashCommand(name) || !strings.Contains(command.Desc, "Topics & sub-agents") {
			t.Fatalf("/%s should offer the Topics & sub-agents commands", name)
		}
		values := make(map[string]bool)
		for _, option := range options {
			values[option.Value] = true
		}
		for _, want := range []string{"new", "clear", "clear --fresh", "history", "restore"} {
			if !values[want] {
				t.Errorf("/%s options should include %q", name, want)
			}
		}
	}
}
