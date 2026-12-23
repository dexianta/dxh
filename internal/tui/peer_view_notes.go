package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
)

// peerNoteSave is the note action awaiting the host's answer: a new note (noteID ""), an
// edit of noteID, or its deletion (del).
type peerNoteSave struct {
	id     string
	draft  string
	noteID string
	del    bool
	title  string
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
		if m.peerNoteEdit != "" {
			m.peerNoteEdit = ""
			m.setToast("Stopped editing the note")
			return nil
		}
		m.showSidebar = true
		m.sidebarFocused = true
		return nil
	}
	if m.peerNoteSave != nil {
		m.setToast("Waiting for the host to save the note")
		return nil
	}
	id := fmt.Sprintf("note-%d", time.Now().UnixNano())
	m.peerNoteSave = &peerNoteSave{id: id, draft: draft, noteID: m.peerNoteEdit}
	if m.peerNoteEdit != "" {
		return m.sendPeerNoteEditCmd(id, "update_note", m.peerNoteEdit, text)
	}
	return m.sendPeerNoteCmd(id, text)
}

func (m *Model) settlePeerNoteSave(id, errText string) bool {
	saving := m.peerNoteSave
	if saving == nil || saving.id != id {
		return false
	}
	m.peerNoteSave = nil
	switch {
	case errText != "" && saving.del:
		m.setErrorToast("Delete: " + errText)
	case errText != "":
		m.setErrorToast("Save note: " + errText)
	case saving.del:
		if m.peerNoteEdit == saving.noteID {
			m.peerNoteEdit = ""
		}
		m.setToast("Removed " + truncateDisplay(saving.title, 36) + " on @" + m.peerViewPeer)
	default:
		if saving.draft == string(m.inputRunes) {
			m.inputRunes, m.inputPos = nil, 0
			m.resetPromptHistory()
		}
		if saving.noteID != "" {
			if m.peerNoteEdit == saving.noteID {
				m.peerNoteEdit = ""
			}
			m.setToast("✎ Updated note on @" + m.peerViewPeer)
		} else {
			m.setToast("✎ Saved note on @" + m.peerViewPeer)
		}
	}
	return true
}

// editPeerNote puts a note into the composer; Ctrl+S then saves it back over the original.
func (m *Model) editPeerNote(item core.ParkedItem) {
	text := item.Note
	if text == "" {
		text = item.Content
	}
	m.inputRunes = []rune(strings.TrimSpace(text))
	m.inputPos = len(m.inputRunes)
	m.resetPromptHistory()
	m.slashHidden = true
	m.sidebarFocused = false
	m.peerNoteEdit = item.ID
	m.setToast("✎ Editing note · Ctrl+S save · Ctrl+S on an empty composer cancels")
}

// confirmPeerParkedDelete asks the host to delete the item the confirm prompt is for.
func (m *Model) confirmPeerParkedDelete() tea.Cmd {
	id, title := m.noteDelConfirmID, m.noteDelConfirmTitle
	m.cancelNoteFloatDelete()
	if id == "" {
		return nil
	}
	if m.peerNoteSave != nil {
		m.setToast("Waiting for the host to finish the last note change")
		return nil
	}
	reqID := fmt.Sprintf("note-%d", time.Now().UnixNano())
	m.peerNoteSave = &peerNoteSave{id: reqID, noteID: id, del: true, title: title}
	return m.sendPeerNoteEditCmd(reqID, "delete_parked", id, "")
}

func (m *Model) updatePeerNotesFocus(key string) (tea.Model, tea.Cmd) {
	items := m.peerParked
	if len(items) > 0 {
		m.notesFloatCursor = min(m.notesFloatCursor, len(items)-1)
	}
	if m.noteDelConfirmID != "" {
		switch strings.ToLower(key) {
		case "y", "enter":
			return m, m.confirmPeerParkedDelete()
		case "n", "esc", "left", "h":
			m.cancelNoteFloatDelete()
		}
		return m, nil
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
	case "e", "x":
		if len(items) == 0 {
			break
		}
		if !m.peerHasNoteEdit {
			m.setErrorToast(m.peerOlderHostNote("edit or delete notes"))
			break
		}
		item := items[m.notesFloatCursor]
		if key == "x" {
			m.startNoteFloatDeleteConfirm(item)
		} else if item.Kind == "note" {
			m.editPeerNote(item)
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
