package tui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
)

func (m *Model) saveComposerAsNote(cwd string) {
	text := strings.TrimSpace(string(m.inputRunes))
	if text == "" {
		m.openNoteDrawer(cwd)
		return
	}
	item, err := m.mgr.SaveNote(m.activeTaskID, text)
	if err != nil {
		m.setErrorToast("Save error: " + err.Error())
		return
	}
	m.inputRunes = nil
	m.inputPos = 0
	m.slashCursor = 0
	m.slashHidden = false
	m.resetPromptHistory()
	m.setToast("✎ Saved note: " + truncateDisplay(item.Title, 36))
}

func (m *Model) insertParkedTextIntoComposer(item core.ParkedItem) (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(item.Note)
	label := "✎ Note"
	if item.Kind != "note" {
		label = "Parked discussion"
		if content := strings.TrimSpace(item.Content); content != "" {
			text = content
		}
	} else if text == "" {
		text = strings.TrimSpace(item.Content)
	}
	if text == "" {
		text = item.Title
	}
	if existing := strings.TrimSpace(string(m.inputRunes)); existing != "" {
		text += "\n" + existing
	}
	m.inputRunes = []rune(text)
	m.inputPos = len(m.inputRunes)
	m.resetPromptHistory()
	m.slashCursor = 0
	m.slashHidden = true
	m.sidebarFocused = false
	m.parkSubMode = parkSubList
	m.mode = modeChat
	m.setToast(label + " inserted into composer")
	return m, nil
}

func (m *Model) openNoteEditor(item core.ParkedItem) {
	if m.mode != modeParked {
		m.openNoteDrawer(m.activeTaskCwd())
	}
	m.parkEditNoteID = item.ID
	text := item.Note
	if text == "" {
		text = item.Content
	}
	m.parkInput = []rune(text)
	m.parkInputPos = len(m.parkInput)
	m.parkSubMode = parkSubNoteEditor
}

func (m *Model) updateNoteEditor(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Paste {
		m.parkInput = slices.Insert(m.parkInput, m.parkInputPos, msg.Runes...)
		m.parkInputPos += len(msg.Runes)
		return m, nil
	}
	pos := m.parkInputPos
	switch msg.String() {
	case "esc":
		m.closeNoteEditor()
	case "enter", "ctrl+s":
		text := strings.TrimSpace(string(m.parkInput))
		if text == "" {
			m.setToast("Enter text for the note")
			return m, nil
		}
		var item core.ParkedItem
		var err error
		if m.parkEditNoteID == "" {
			item, err = m.mgr.SaveNote(m.activeTaskID, text)
		} else {
			item, err = m.mgr.UpdateNote(m.parkEditNoteID, text)
		}
		if err != nil && item.ID == "" {
			m.setErrorToast(err.Error())
			return m, nil
		}
		m.closeNoteEditor()
		m.parkCursor = 0
		if err != nil {
			m.setErrorToast(err.Error())
		} else {
			m.setToast("✎ Saved note: " + truncateDisplay(item.Title, 36))
		}
	case "left":
		m.parkInputPos = max(0, pos-1)
	case "right":
		m.parkInputPos = min(len(m.parkInput), pos+1)
	case "home", "ctrl+a":
		m.parkInputPos = 0
	case "end", "ctrl+e":
		m.parkInputPos = len(m.parkInput)
	case "backspace":
		if pos > 0 {
			m.parkInput = slices.Delete(m.parkInput, pos-1, pos)
			m.parkInputPos--
		}
	case "delete":
		if pos < len(m.parkInput) {
			m.parkInput = slices.Delete(m.parkInput, pos, pos+1)
		}
	case "ctrl+u":
		m.parkInput = slices.Delete(m.parkInput, 0, pos)
		m.parkInputPos = 0
	case "alt+enter", "ctrl+j":
		m.parkInput = slices.Insert(m.parkInput, pos, '\n')
		m.parkInputPos++
	default:
		if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
			m.parkInput = slices.Insert(m.parkInput, pos, msg.Runes...)
			m.parkInputPos += len(msg.Runes)
		}
	}
	return m, nil
}

func (m *Model) closeNoteEditor() {
	m.parkInput = nil
	m.parkSubMode = parkSubList
	if m.hqNotesFocused() {
		m.mode = modeChat
	}
}

func (m *Model) renderNoteEditor(width int) []string {
	label := "New note"
	if m.parkEditNoteID != "" {
		label = "Edit note"
	}
	spans := wrapComposerLines(m.parkInput, max(8, width-6))
	body := make([]string, 0, len(spans))
	cursorLine := len(spans) - 1
	for i, span := range spans {
		pos := m.parkInputPos
		line := styleText.Render(string(m.parkInput[span.start:span.end]))
		switch {
		case pos >= span.start && pos < span.end:
			cursorLine = i
			if m.cursorVisible() {
				line = styleText.Render(string(m.parkInput[span.start:pos])) +
					styleCursorBlock.Render(string(m.parkInput[pos])) +
					styleText.Render(string(m.parkInput[pos+1:span.end]))
			}
		case pos == span.end && (span.newline || i == len(spans)-1):
			cursorLine = i
			line += m.endCursor()
		}
		body = append(body, "  "+line)
	}
	maxRows := min(5, max(1, m.height/4))
	start := max(0, min(cursorLine, len(body)-maxRows))
	lines := append([]string{"  " + styleDrawerTitle.Render(label)}, body[start:min(len(body), start+maxRows)]...)
	hint := truncateDisplay("Enter save · Alt+Enter newline · Esc cancel", max(10, width-4))
	return append(lines, "  "+styleDim.Render(hint))
}
