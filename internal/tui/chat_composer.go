package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// composerKey handles shared composer gestures in chat.
func (m *Model) composerKey(msg tea.KeyMsg, cwd string) (bool, tea.Cmd) {
	if msg.Paste {
		m.insertChatPaste(string(msg.Runes))
		return true, nil
	}
	switch msg.String() {
	case "enter":
		if len(m.attachments) == 0 && strings.TrimSpace(string(m.inputRunes)) == "<-" {
			m.inputRunes, m.inputPos = nil, 0
			return true, m.stepBackFromChat()
		}
	case "ctrl+s":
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
		m.toggleHQSide()
		return true, nil
	case "ctrl+v", "alt+v", "√":
		if msg.String() == "√" && len(m.inputRunes) > 0 {
			m.resetPromptHistory()
			m.insertInputRune('√')
			return true, nil
		}
		tid, seq := m.chatTaskID(), m.hostSwitchSeq
		return true, func() tea.Msg {
			att, text, err := readClipboardImageOrText()
			return clipboardPasteMsg{taskID: tid, peerSeq: seq, att: att, text: text, err: err}
		}
	case "alt+i", "ˆ":
		if msg.String() == "ˆ" && len(m.inputRunes) > 0 {
			return false, nil
		}
		if len(m.attachments) > 0 {
			m.clampAttachPreviewIdx()
			m.attachPreview.open = !m.attachPreview.open
			return true, nil
		}
	case "alt+o", "ø":
		if msg.String() == "ø" && len(m.inputRunes) > 0 {
			return false, nil
		}
		if len(m.attachments) > 0 {
			return true, m.openPreviewedAttachmentCmd()
		}
	case "alt+[":
		if len(m.attachments) > 1 {
			m.attachPreview.idx = (m.attachPreview.idx - 1 + len(m.attachments)) % len(m.attachments)
			m.attachPreview.open = true
			return true, nil
		}
	case "alt+]":
		if len(m.attachments) > 1 {
			m.attachPreview.idx = (m.attachPreview.idx + 1) % len(m.attachments)
			m.attachPreview.open = true
			return true, nil
		}
	}
	return false, nil
}

// returnToCatalog returns from chat to Catalog (staying attached to the remote host's Catalog
// unless this session was opened from All hosts or `/peer view` from local chat).
func (m *Model) returnToCatalog() tea.Cmd {
	if m.onRemoteHost() {
		if m.hostReturnAllHosts {
			return tea.Batch(m.detachRemoteHost("", true), m.refreshCatalogHosts(false))
		}
		if m.hostReturnMode == modeChat && m.hostReturnCatalogKey == "" {
			return m.detachRemoteHost("", false)
		}
	}
	return m.openCatalog()
}

func (m *Model) stepBackFromChat() tea.Cmd {
	if m.inChildWorker() {
		return m.returnToMain()
	}
	return m.returnToCatalog()
}

// An empty composer gives the arrows to navigation.
func (m *Model) chatNavigationKey(key string) (bool, tea.Cmd) {
	if len(m.inputRunes) != 0 {
		return false, nil
	}
	switch key {
	case "left":
		return true, m.stepBackFromChat()
	case "right":
		if snap, ok := m.chatMeta(); ok {
			m.prepareChatSide(snap)
			m.focusHQSide()
			return true, nil
		}
	}
	return false, nil
}

// typeChatRunes handles ordinary typing in chat. Bracketed paste goes
// through insertChatPaste so pasted text cannot trigger instant navigation.
func (m *Model) typeChatRunes(runes []rune, cwd string) tea.Cmd {
	if matched, delta := parseSGRMouseFragments(string(runes)); matched {
		return m.scrollChatTimeline(delta)
	}
	if len(runes) > 1 {
		if atts, ok := extractPastedImageAttachments(string(runes)); ok {
			m.addChatAttachments(atts)
			return nil
		}
	}
	m.resetPromptHistory()
	for _, r := range runes {
		if r != '\r' {
			m.insertInputRune(r)
		}
	}
	// Some terminals send mouse fragments or dragged paths one rune at a time.
	if cleaned, pos, stripped, delta := stripTrailingSGRMouseFragment(m.inputRunes, m.inputPos); stripped {
		m.inputRunes, m.inputPos = cleaned, pos
		return m.scrollChatTimeline(delta)
	}
	if rem, att, ok := extractTrailingImagePath(m.inputRunes); ok {
		m.inputRunes, m.inputPos = rem, len(rem)
		m.addChatAttachments([]core.Attachment{att})
		return nil
	}
	m.slashCursor, m.slashHidden = 0, false
	m.mentionCursor, m.mentionHidden = 0, false
	if active, _, _ := mentionTokenAtCursor(m.inputRunes, m.inputPos); active {
		return m.ensureRepoFilesCmd(cwd)
	}
	return nil
}

// chatMeta reads the displayed session without loading full history.
func (m *Model) chatMeta() (manager.TaskSnapshot, bool) {
	if m.mgr == nil || m.activeTaskID == "" || (!m.inSessionChat() && m.prevMode != modeChat) {
		return manager.TaskSnapshot{}, false
	}
	return m.mgr.SnapshotMeta(m.activeTaskID)
}

func (m *Model) chatTaskID() string {
	return m.activeTaskID
}

func (m *Model) inSessionChat() bool {
	return m.mode == modeChat
}

func (m *Model) scrollChatTimeline(delta int) tea.Cmd {
	if m.hqHoverKey != "" {
		m.clearHover()
	}
	wasUp := m.scrollFromBottom > 0
	m.scrollFromBottom = max(0, m.scrollFromBottom+delta)
	if delta > 0 {
		return m.maybeLoadOlderOnScrollUp()
	}
	if wasUp && m.scrollFromBottom == 0 {
		m.maybeTrimTimelineWindow()
	}
	return nil
}

func (m *Model) addChatAttachments(atts []core.Attachment) {
	prev := len(m.attachments)
	if m.onRemoteHost() {
		m.addRemoteAttachments(atts)
	} else {
		m.attachments = append(m.attachments, atts...)
	}
	m.onAttachmentsAdded(prev)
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
	if m.mode != modeChat {
		return
	}
	if msg.peerSeq != m.hostSwitchSeq || (msg.taskID != "" && msg.taskID != m.activeTaskID) {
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
