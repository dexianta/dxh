package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
)

func (m *Model) hqNotesFocused() bool {
	return m.hqSideFocused && m.hqSideTab == hqTabNotes && m.inHQChat()
}

func (m *Model) hqProjectNotes(cwd string) []core.ParkedItem {
	if cwd == "" {
		return nil
	}
	project := hq.ProjectRoot(cwd)
	var notes []core.ParkedItem
	for _, item := range m.chatParkedItems() {
		if item.Cwd != "" && hq.ProjectRoot(item.Cwd) == project {
			notes = append(notes, item)
		}
	}
	return notes
}

func (m *Model) renderHQNotesBody(items []core.ParkedItem, width, budget, x, y int, floating bool) []string {
	if budget < 1 {
		return nil
	}
	if len(items) == 0 {
		m.hqNotesCursor, m.hqNotesScroll = 0, 0
		return []string{" " + styleDim.Render("No notes or parked items")}
	}
	m.hqNotesCursor = min(m.hqNotesCursor, len(items)-1)
	var inspect []string
	if !floating && m.hqSideFocused && budget >= 6 {
		inspect = renderHQInlineDetail(hqNoteDetail(items[m.hqNotesCursor]), width, min(10, budget/2))
	}
	listBudget := budget - len(inspect)
	rows, hits, _ := renderFloatingNotesRows("", items, width, listBudget, y, x, m.hqSideFocused, m.hqNotesCursor, &m.hqNotesScroll)
	m.notesFloatRows = hits
	if len(inspect) > 0 {
		for len(rows) < listBudget {
			rows = append(rows, "")
		}
	}
	return append(rows, inspect...)
}

func (m *Model) updateHQNotesFocus(msg tea.KeyMsg, items []core.ParkedItem) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "n" || key == "a" {
		m.openNoteEditor(core.ParkedItem{})
		return m, nil
	}
	if len(items) == 0 {
		return m, nil
	}
	m.hqNotesCursor = min(m.hqNotesCursor, len(items)-1)
	item := items[m.hqNotesCursor]
	switch key {
	case "up", "k":
		m.hqNotesCursor = max(0, m.hqNotesCursor-1)
	case "down", "j":
		m.hqNotesCursor = min(len(items)-1, m.hqNotesCursor+1)
	case "enter":
		m.blurHQSide()
		return m.insertParkedTextIntoComposer(item)
	case "v", " ":
		m.viewParkedItem(m.activeTaskCwd(), item)
	case "e":
		if item.Kind == "note" {
			m.openNoteEditor(item)
		}
	case "d", "x", "delete", "backspace":
		m.startNoteFloatDeleteConfirm(item)
	}
	return m, nil
}

func (m *Model) hqTabAt(x, y int) (hqSideTab, bool) {
	if y == m.hqTabY {
		for i, start := range m.hqTabStart {
			if x >= start && x <= m.hqTabEnd[i] {
				return hqSideTab(i), true
			}
		}
	}
	return hqTabHQ, false
}

func (m *Model) onHQBadge(x, y int) bool {
	return m.hqBadgeY >= 0 && y == m.hqBadgeY && x >= m.hqBadgeX && x <= m.hqBadgeEndX
}

func (m *Model) onHQCatalogLink(x, y int) bool {
	return y == 0 && x >= m.hqCatalogPillX && x <= m.hqCatalogPillEndX
}

func (m *Model) updateHQMouseHover(x, y int) bool {
	if m.inHQSideRect(x, y) {
		if _, ok := m.hqTabAt(x, y); ok {
			return true
		}
		for _, hit := range m.hqSideRows {
			if y >= hit.yStart && y <= hit.yEnd {
				m.hqHoverKey = hit.key
				return true
			}
		}
		for _, hit := range m.notesFloatRows {
			if y >= hit.yStart && y <= hit.yEnd {
				m.hqHoverKey = "note:" + hit.parkedID
				return true
			}
		}
	}
	return m.onHQBadge(x, y) || m.onHQCatalogLink(x, y)
}

func (m *Model) handleHQMouse(msg tea.MouseMsg) (bool, tea.Cmd) {
	if m.mode != modeChat || !m.inHQChat() {
		return false, nil
	}
	inSide := m.inHQSideRect(msg.X, msg.Y)
	root := m.activeHQRootID()
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		m.clearHover()
		if !inSide {
			return false, nil
		}
		delta := 1
		if msg.Button == tea.MouseButtonWheelUp {
			delta = -1
		}
		if m.noteDelConfirmID != "" {
			return true, nil
		}
		if m.hqSideTab == hqTabNotes {
			items := m.hqProjectNotes(m.activeTaskCwd())
			m.hqNotesCursor = min(max(0, m.hqNotesCursor+delta), max(0, len(items)-1))
		} else {
			nodes := m.hqSideNodes(root)
			m.syncHQCursor(nodes)
			m.selectHQNode(nodes, m.hqSideCursor+delta)
		}
		return true, nil
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return false, nil
	}
	if m.onHQCatalogLink(msg.X, msg.Y) {
		return true, m.returnToCatalog()
	}
	if m.onHQBadge(msg.X, msg.Y) {
		if m.hqDrawerOpen {
			m.blurHQSide()
		} else {
			m.focusHQSide()
		}
		return true, nil
	}
	if !inSide {
		if m.hqSideFocused || m.hqHoverKey != "" {
			m.blurHQSide()
		}
		return false, nil
	}
	if tab, ok := m.hqTabAt(msg.X, msg.Y); ok {
		m.selectHQTab(tab)
		return true, nil
	}
	if m.noteDelConfirmID != "" {
		switch {
		case msg.Y == m.noteDelYesY && msg.X >= m.noteDelYesXStart && msg.X <= m.noteDelYesXEnd:
			m.confirmNoteFloatDelete()
		case msg.Y == m.noteDelNoY && msg.X >= m.noteDelNoXStart && msg.X <= m.noteDelNoXEnd:
			m.cancelNoteFloatDelete()
		}
		return true, nil
	}

	m.clearHover()
	if m.hqSideTab == hqTabNotes {
		m.focusHQSide()
		for _, hit := range m.notesFloatRows {
			if msg.Y >= hit.yStart && msg.Y <= hit.yEnd {
				m.hqNotesCursor = hit.idx
				if msg.Y == hit.delY && msg.X >= hit.delXStart && msg.X <= hit.delXEnd {
					if item, ok := m.mgr.GetParked(hit.parkedID); ok {
						m.startNoteFloatDeleteConfirm(item)
					}
				}
				break
			}
		}
		return true, nil
	}
	for _, hit := range m.hqSideRows {
		if msg.Y < hit.yStart || msg.Y > hit.yEnd {
			continue
		}
		nodes := m.hqSideNodes(root)
		for i, node := range nodes {
			if node.key != hit.key {
				continue
			}
			if node.kind != hqNodeTopic || (m.hqSideFocused && m.hqSelectionKey == node.key) {
				return true, m.openHQSideNode(root, node)
			}
			m.focusHQSide()
			m.selectHQNode(nodes, i)
			return true, nil
		}
	}
	m.focusHQSide()
	return true, nil
}

func hqNoteDetail(item core.ParkedItem) hqDetail {
	title, text, hint := "❖ Parked", item.Content, "↵ use · v view · d delete"
	if item.Kind == "note" {
		title, text, hint = "✎ Note", item.Note, "↵ use · v view · e edit · d delete"
	} else {
		heading, rest, ok := strings.Cut(text, "\n")
		if ok && strings.TrimPrefix(heading, "# ") == item.Title {
			text = strings.TrimSpace(rest)
		}
	}
	detail := hqDetail{title: title, hint: hint}
	if strings.TrimSpace(text) == "" {
		text = item.Title
	}
	if item.Title != text && item.Kind != "note" {
		detail.add(item.Title, styleBold)
	}
	detail.add(text, styleText)
	return detail
}
