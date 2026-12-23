package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type peerNoteSave struct {
	id    string
	draft string
}

func (m *Model) savePeerNote() tea.Cmd {
	if m.peerViewID == "" || m.peerViewTaskID == "" {
		m.setErrorToast("Open a session on the host first")
		return nil
	}
	if !m.peerHasNotes {
		m.setErrorToast(m.peerOlderHostNote("show or save notes"))
		return nil
	}
	draft := string(m.inputRunes)
	text := strings.TrimSpace(draft)
	if text == "" {
		m.showSidebar = true
		m.sidebarFocused = true
		return nil
	}
	if m.peerNoteSave != nil {
		m.setToast("Waiting for the host to save the note")
		return nil
	}
	id := fmt.Sprintf("note-%d", time.Now().UnixNano())
	m.peerNoteSave = &peerNoteSave{id: id, draft: draft}
	return m.sendPeerNoteCmd(id, text)
}

func (m *Model) settlePeerNoteSave(id, errText string) bool {
	saving := m.peerNoteSave
	if saving == nil || saving.id != id {
		return false
	}
	m.peerNoteSave = nil
	if errText != "" {
		m.setErrorToast("Save note: " + errText)
		return true
	}
	if saving.draft == string(m.inputRunes) {
		m.inputRunes, m.inputPos = nil, 0
		m.resetPromptHistory()
	}
	m.setToast("✎ Saved note on @" + m.peerViewPeer)
	return true
}

func (m *Model) updatePeerNotesFocus(key string) (tea.Model, tea.Cmd) {
	items := m.peerParked
	if len(items) > 0 {
		m.notesFloatCursor = min(m.notesFloatCursor, len(items)-1)
	}
	switch key {
	case "esc", "left", "q":
		m.sidebarFocused = false
	case "ctrl+\\":
		m.sidebarFocused = false
		m.showSidebar = false
	case "up", "k":
		m.notesFloatCursor = max(0, m.notesFloatCursor-1)
	case "down", "j":
		if len(items) > 0 {
			m.notesFloatCursor = min(len(items)-1, m.notesFloatCursor+1)
		}
	case "enter":
		if len(items) > 0 {
			item := items[m.notesFloatCursor]
			text := item.Content
			if item.Kind == "note" && item.Note != "" {
				text = item.Note
			}
			if draft := string(m.inputRunes); draft != "" {
				text = strings.TrimSpace(text) + "\n" + draft
			}
			m.inputRunes = []rune(strings.TrimSpace(text))
			m.inputPos = len(m.inputRunes)
			m.resetPromptHistory()
			m.slashHidden = true
			m.sidebarFocused = false
		}
	}
	return m, nil
}
