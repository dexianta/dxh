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
// divider above it), or 0 when it isn't drawn. The frame has set briefRoom.
func (m *Model) briefPaneHeight(bodyBudget int) int {
	if !m.briefOpen || !m.briefRoom {
		return 0
	}
	return bodyBudget / 2
}

// openBriefPane opens the pane with the keys, briefing the current folder tab.
func (m *Model) openBriefPane() tea.Cmd {
	m.mode, m.catalogAsking, m.catalogFolderFocus = modeCatalog, false, false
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
	case !m.briefRoom && m.briefOpen:
		m.closeBriefPane() // the window got too short to draw it
	case !m.briefRoom && m.catalogTopicsActive():
		m.setToast("The brief pane opens beside the session list, not in Topics")
	case !m.briefRoom:
		m.setToast("Make the window taller for the brief pane")
	case !m.briefOpen:
		return m.openBriefPane()
	default:
		m.briefFocus, m.catalogFolderFocus = true, false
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
		// Open the session; a brief still on its way lands while you're there.
		s := &m.catalogAssistant
		if s.cursor >= len(s.sources) || m.catalogImporting {
			return nil, true
		}
		src := s.sources[s.cursor]
		src.entry = m.liveCatalogEntry(src.entry)
		m.briefFocus = false // the list has the keys when you come back
		m.catalogJump = catalogSourceJump{taskID: src.entry.TaskID, anchor: src.ask}
		cmd := m.openCatalogSession(src.entry)
		m.scrollFromBottom = 0
		return cmd, true
	case "f":
		return m.followUpDropped(), true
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
	for i, ln := range lines {
		lines[i] = clipANSIWidth(ln, width) // wide runes in the model's text can outgrow the wrap
	}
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
		m.briefFocus, m.catalogFolderFocus = true, false
		m.catalogFolderQuery = nil
		if i, ok := m.briefSrcRows[msg.Y-m.briefTop]; ok {
			m.catalogAssistant.cursor = i
		}
	}
	return true
}

// followUpDropped is f on a Dropped item: open its session at the message that asked, with a
// follow-up drafted in the composer asking the agent to check it on the side. Nothing is sent
// until you press Enter there.
func (m *Model) followUpDropped() tea.Cmd {
	s := &m.catalogAssistant
	if s.cursor >= len(s.sources) || s.sources[s.cursor].followUp == "" {
		m.setToast("f drafts a follow-up for a Dropped item")
		return nil
	}
	if m.catalogImporting {
		return nil
	}
	src := s.sources[s.cursor]
	src.entry = m.liveCatalogEntry(src.entry)
	m.briefFocus = false
	m.catalogJump = catalogSourceJump{taskID: src.entry.TaskID, anchor: src.ask}
	if src.entry.TaskID == "" {
		m.catalogDraft = src.followUp // the session isn't in dxh yet: drafted once it opens
		return m.openCatalogSession(src.entry)
	}
	m.addComposerDraft(src.entry.TaskID, src.followUp)
	cmd := m.openCatalogSession(src.entry)
	m.scrollFromBottom = 0
	m.setToast("Follow-up drafted below · Enter sends it")
	return cmd
}

// addComposerDraft puts text in a session's composer, after anything already typed there.
func (m *Model) addComposerDraft(taskID, text string) {
	add := func(r []rune) []rune {
		switch {
		case strings.TrimSpace(string(r)) == "":
			return []rune(text)
		case strings.Contains(string(r), text):
			return r // already drafted
		}
		return append(append(r, []rune("\n\n")...), []rune(text)...)
	}
	if taskID == m.activeTaskID {
		m.inputRunes = add(m.inputRunes)
		m.inputPos = len(m.inputRunes)
		return
	}
	if m.sessionComposers == nil {
		m.sessionComposers = make(map[string]composerBuf)
	}
	buf := m.sessionComposers[taskID]
	buf.runes = add(buf.runes)
	buf.pos = len(buf.runes)
	m.sessionComposers[taskID] = buf
}
