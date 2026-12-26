package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
)

func (m *Model) hqNotesFocused() bool {
	return m.hqSideFocused && m.hqSideTab == hqTabNotes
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

func (m *Model) renderHQNotesBody(items []core.ParkedItem, width, budget, x, y int) []string {
	if budget < 1 {
		return nil
	}
	if len(items) == 0 {
		m.hqNotesCursor, m.hqNotesScroll = 0, 0
		return []string{" " + styleDim.Render("No notes or parked items")}
	}
	m.hqNotesCursor = min(m.hqNotesCursor, len(items)-1)
	rows, hits, _ := renderFloatingNotesRows("", items, width, budget, y, x, m.hqSideFocused, m.hqNotesCursor, &m.hqNotesScroll)
	m.notesFloatRows = hits
	return rows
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
	case "d":
		if item.Kind != "note" {
			m.openDelegateParked(item)
		} else {
			m.startNoteFloatDeleteConfirm(item)
		}
	case "x", "delete", "backspace":
		m.startNoteFloatDeleteConfirm(item)
	case "p":
		m.openParkedDrawer(m.activeTaskCwd())
		m.parkSubMode = parkSubParkChat
	default:
		if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
			m.hqNotesCursor = min(int(key[0]-'1'), len(items)-1)
		}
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
	return hqTabTopics, false
}

func (m *Model) onHQBadge(x, y int) bool {
	return m.hqBadgeY >= 0 && y == m.hqBadgeY && x >= m.hqBadgeX && x <= m.hqBadgeEndX
}

func (m *Model) onChatBackLink(x, y int) bool {
	return y == 0 && x >= m.chatBackLinkX && x <= m.chatBackLinkEndX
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
	return m.onHQBadge(x, y) || m.onChatBackLink(x, y)
}

func (m *Model) handleHQMouse(msg tea.MouseMsg) (bool, tea.Cmd) {
	if m.mode != modeChat {
		return false, nil
	}
	inSide := m.inHQSideRect(msg.X, msg.Y)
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
		m.cronDeleteID = ""
		if m.hqSideTab == hqTabCron {
			rows := m.activeCronRows()
			m.syncCronCursor(rows)
			m.selectCronRow(rows, m.cronCursor+delta)
		} else if m.hqSideTab == hqTabNotes {
			items := m.hqProjectNotes(m.activeTaskCwd())
			m.hqNotesCursor = min(max(0, m.hqNotesCursor+delta), max(0, len(items)-1))
		} else {
			nodes := m.hqSideNodes(m.activeThreadRootID())
			m.syncHQCursor(nodes)
			m.selectHQNode(nodes, m.hqSideCursor+delta)
		}
		return true, nil
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return false, nil
	}
	if m.onChatBackLink(msg.X, msg.Y) {
		return true, m.stepBackFromChat()
	}
	if m.noteDelConfirmID != "" {
		switch {
		case msg.Y == m.noteDelYesY && msg.X >= m.noteDelYesXStart && msg.X <= m.noteDelYesXEnd:
			m.confirmNoteFloatDelete()
		case msg.Y == m.noteDelNoY && msg.X >= m.noteDelNoXStart && msg.X <= m.noteDelNoXEnd:
			m.cancelNoteFloatDelete()
		case !inSide && !(msg.X >= m.noteDelPopX && msg.X <= m.noteDelPopEndX &&
			msg.Y >= m.noteDelPopTopY && msg.Y <= m.noteDelPopEndY):
			m.cancelNoteFloatDelete()
		}
		return true, nil
	}
	if m.onHQBadge(msg.X, msg.Y) {
		m.focusHQSide()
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

	m.clearHover()
	m.cronDeleteID = ""
	if m.inChildWorker() && msg.Y == m.hqSideTopY+1 {
		return true, m.returnToMain()
	}
	if m.hqSideTab == hqTabCron {
		return true, m.clickCronRow(msg.Y)
	}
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
		root := m.activeThreadRootID()
		nodes := m.hqSideNodes(root)
		for i, node := range nodes {
			if node.key != hit.key {
				continue
			}
			open := node.kind != hqNodeTopic || (m.hqSideFocused && m.hqSelectionKey == node.key)
			m.focusHQSide()
			m.selectHQNode(nodes, i)
			if open {
				return true, m.openHQSideNode(root, node)
			}
			return true, nil
		}
	}
	m.focusHQSide()
	return true, nil
}

func hqNoteDetail(item core.ParkedItem) hqDetail {
	title, text, hint := "❖ Parked", item.Content, "↵ use · v view · x del"
	if item.Kind == "note" {
		title, text, hint = "✎ Note", item.Note, "↵ use · v view · e edit · x del"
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
