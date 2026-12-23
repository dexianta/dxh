package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
)

// composerKey handles the same composer gestures for sessions on either server.
// The session owner only matters when an action leaves the window.
func (m *Model) composerKey(msg tea.KeyMsg, cwd string) (bool, tea.Cmd) {
	if msg.Paste {
		m.insertChatPaste(string(msg.Runes))
		return true, nil
	}
	switch msg.String() {
	case "enter":
		if len(m.attachments) == 0 && strings.TrimSpace(string(m.inputRunes)) == "<-" {
			m.inputRunes, m.inputPos = nil, 0
			if m.mode == modePeerView {
				m.exitPeerView("")
				if m.mode == modeCatalog {
					return true, m.refreshCatalogHosts(false)
				}
			}
			return true, m.openCatalog()
		}
	case "ctrl+s":
		if m.mode == modePeerView {
			return true, m.savePeerNote()
		}
		m.saveComposerAsNote(cwd)
		return true, nil
	case "ctrl+t":
		m.showThinking = !m.showThinking
		if m.showThinking {
			m.setToast("Showing full thinking prose")
		} else {
			m.setToast("Compact thinking mode")
		}
		return true, nil
	case "ctrl+e":
		if len(m.inputRunes) == 0 {
			m.expandTools = !m.expandTools
			if m.expandTools {
				m.setToast("Expanded tool calls and long session messages")
			} else {
				m.setToast("Grouped tool summaries · long session messages folded")
			}
			return true, nil
		}
	case "ctrl+\\":
		m.showSidebar = !m.showSidebar
		return true, nil
	case "ctrl+v", "alt+v", "√":
		if msg.String() == "√" && len(m.inputRunes) > 0 {
			m.resetPromptHistory()
			m.insertInputRune('√')
			return true, nil
		}
		tid, seq := m.chatTaskID(), 0
		if m.mode == modePeerView {
			seq = m.peerStreamSeq
		}
		return true, func() tea.Msg {
			att, text, err := readClipboardImageOrText()
			return clipboardPasteMsg{taskID: tid, peerSeq: seq, att: att, text: text, err: err}
		}
	}
	return false, nil
}

func (m *Model) chatTaskID() string {
	if m.mode == modePeerView {
		return m.peerViewTaskID
	}
	return m.activeTaskID
}

func (m *Model) inSessionChat() bool {
	return m.mode == modeChat || m.mode == modePeerView
}

func (m *Model) scrollChatTimeline(delta int) tea.Cmd {
	wasUp := m.scrollFromBottom > 0
	m.scrollFromBottom = max(0, m.scrollFromBottom+delta)
	if m.mode == modePeerView {
		return nil
	}
	if delta > 0 {
		return m.maybeLoadOlderOnScrollUp()
	}
	if wasUp && m.scrollFromBottom == 0 {
		m.maybeTrimTimelineWindow()
	}
	return nil
}

func (m *Model) addChatAttachments(atts []core.Attachment) {
	if m.mode == modePeerView {
		m.addPeerAttachments(atts)
	} else {
		m.attachments = append(m.attachments, atts...)
	}
}

func (m *Model) insertChatPaste(text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if atts, ok := extractPastedImageAttachments(text); ok {
		m.addChatAttachments(atts)
		return
	}
	m.resetPromptHistory()
	for _, r := range text {
		m.insertInputRune(r)
	}
}

func (m *Model) applyClipboardPaste(msg clipboardPasteMsg) {
	switch {
	case m.mode == modePeerView:
		if msg.peerSeq != m.peerStreamSeq || (msg.taskID != "" && msg.taskID != m.peerViewTaskID) {
			return
		}
	case m.mode == modeChat:
		if msg.peerSeq != 0 || (msg.taskID != "" && msg.taskID != m.activeTaskID) {
			return
		}
	default:
		return
	}
	if msg.err != nil {
		m.setErrorToast("Clipboard: " + msg.err.Error())
	} else if msg.att != nil {
		m.addChatAttachments([]core.Attachment{*msg.att})
	} else if msg.text != "" {
		m.insertChatPaste(msg.text)
	}
}
