package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// The brief pane sits under the Catalog's session list, like a tmux split. B opens it and
// gives it the keys; Esc hands the keys back to the list and leaves the pane open; B in the
// pane closes it. It briefs the folder tab you're on (every folder from All) and follows you
// when you switch tabs. It asks the model only then: on opening, on a new folder, and on r.

// briefPaneMinBody is the fewest body rows that leave room for the list and the pane.
const briefPaneMinBody = 14

// briefFolderFor is the folder the brief covers on tab, "" for every folder. ok is false on
// Notes, Archived and Topics, where the pane keeps the folder it was showing.
func briefFolderFor(tab string) (folder string, ok bool) {
	switch {
	case tab == "":
		return "", true
	case isVirtualFolderTab(tab):
		return "", false
	}
	return projectRootForTab(tab), true
}

// briefPaneHeight is how many body rows the pane takes under the list (plus one for the
// divider above it), or 0 when it isn't drawn.
func (m *Model) briefPaneHeight(bodyBudget int) int {
	if !m.briefOpen || bodyBudget < briefPaneMinBody || m.catalogTopicsActive() || (m.mode == modeCatalogAssistant && m.catalogAsking) {
		return 0
	}
	return bodyBudget / 2
}

// openBriefPane opens the pane with the keys, briefing the current folder tab.
func (m *Model) openBriefPane() tea.Cmd {
	m.mode, m.catalogAsking = modeCatalog, false
	m.briefOpen, m.briefFocus = true, true
	s := &m.catalogAssistant
	if folder, ok := briefFolderFor(m.catalogFolder); ok {
		s.folder = folder
	}
	return m.runCatalogAssistant(s, false, "")
}

func (m *Model) closeBriefPane() {
	m.catalogAssistant.cancelRequest()
	m.briefOpen, m.briefFocus = false, false
}

// toggleBriefPane is B in the session list: open the pane, or give it the keys if it's open.
func (m *Model) toggleBriefPane() tea.Cmd {
	switch {
	case !m.briefOpen:
		return m.openBriefPane()
	case m.briefDrawn:
		m.briefFocus = true
	default:
		m.closeBriefPane() // open but too short a window to draw
	}
	return nil
}

// updateBriefPane takes the keys the pane uses while it has them; the rest go to the list.
func (m *Model) updateBriefPane(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "esc":
		m.briefFocus = false
		return nil, true
	case "b", "B", "F":
		m.closeBriefPane()
		return nil, true
	case "enter":
		m.briefFocus = false // back on the list when you return from the session
		fallthrough
	case "up", "k", "down", "j", "pgup", "pgdown", "r", "R", "ctrl+c":
		_, cmd := m.updateCatalogAssistant(msg)
		return cmd, true
	}
	return nil, false
}

// rescopeBrief follows the folder tab: a new folder gets its own brief.
func (m *Model) rescopeBrief() tea.Cmd {
	if !m.briefOpen || m.mode != modeCatalog {
		return nil
	}
	s := &m.catalogAssistant
	folder, ok := briefFolderFor(m.catalogFolder)
	if !ok || folder == s.folder {
		return nil
	}
	s.folder = folder
	return m.runCatalogAssistant(s, false, "")
}

// renderBriefPane draws the pane's height lines at width, the key hint on the last.
func (m *Model) renderBriefPane(width, height int) []string {
	s := &m.catalogAssistant
	// The counts and sessions come from the Catalog as it is now, not as it was when the brief
	// was asked for, so they agree with the list above.
	s.brief = catalogBriefEntries(m.catalogEntries(), s.folder, m.currentNow())
	lines := strings.Split(m.renderCatalogAssistant(width, height, true), "\n")
	if len(lines) > height {
		lines = lines[len(lines)-height:]
	}
	if gap := height - len(lines); gap > 0 {
		hint := lines[len(lines)-1]
		lines = append(lines[:len(lines)-1], make([]string, gap)...)
		lines = append(lines, hint)
	}
	return lines
}

// briefPaneMouse handles the mouse over the pane: the wheel scrolls it and a click gives it
// the keys (and picks the session under the pointer). A click anywhere else gives the keys
// back to the list.
func (m *Model) briefPaneMouse(msg tea.MouseMsg) bool {
	if !m.briefDrawn {
		return false
	}
	inside := msg.Y >= m.briefTop-1 && msg.Y <= m.briefEnd && msg.X <= m.briefRight
	press := msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft
	switch {
	case !inside:
		if press {
			m.briefFocus = false
		}
		return false
	case msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown:
		m.scrollCatalogAssistant(msg)
	case press:
		m.briefFocus = true
		if i, ok := m.briefSrcRows[msg.Y-m.briefTop]; ok {
			m.catalogAssistant.cursor = i
		}
	}
	return true
}
