package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

type composerBuf struct {
	runes       []rune
	pos         int
	attachments []core.Attachment
	draftMode   bool
}

type scrollState struct {
	fromBottom    int
	anchorWidth   int
	anchorTotal   int
	anchorHash    uint64
	unreadLines   int
	hasNewContent bool
}

// setActiveTask switches the active session while preserving each session's
// in-progress composer buffer, draft-mode state, and chat scroll position.
func (m *Model) setActiveTask(nextID string) {
	if m.activeTaskID == nextID {
		return
	}
	if m.sessionComposers == nil {
		m.sessionComposers = make(map[string]composerBuf)
	}
	if m.sessionScrolls == nil {
		m.sessionScrolls = make(map[string]scrollState)
	}
	if m.activeTaskID != "" {
		if len(m.inputRunes) > 0 || len(m.attachments) > 0 || m.draftMode {
			m.sessionComposers[m.activeTaskID] = composerBuf{
				runes:       append([]rune(nil), m.inputRunes...),
				pos:         m.inputPos,
				attachments: append([]core.Attachment(nil), m.attachments...),
				draftMode:   m.draftMode,
			}
		} else {
			delete(m.sessionComposers, m.activeTaskID)
		}
		if m.scrollFromBottom > 0 {
			m.sessionScrolls[m.activeTaskID] = scrollState{
				fromBottom:    m.scrollFromBottom,
				anchorWidth:   m.scrollAnchorWidth,
				anchorTotal:   m.scrollAnchorTotal,
				anchorHash:    m.scrollAnchorHash,
				unreadLines:   m.scrollUnreadLines,
				hasNewContent: m.scrollHasNewContent,
			}
		} else {
			delete(m.sessionScrolls, m.activeTaskID)
		}
	}

	m.activeTaskID = nextID
	if buf, ok := m.sessionComposers[nextID]; ok {
		m.inputRunes = append([]rune(nil), buf.runes...)
		m.inputPos = min(buf.pos, len(m.inputRunes))
		m.attachments = append([]core.Attachment(nil), buf.attachments...)
		m.draftMode = buf.draftMode
	} else {
		m.inputRunes = nil
		m.inputPos = 0
		m.attachments = nil
		m.draftMode = false
	}
	if sc, ok := m.sessionScrolls[nextID]; ok {
		m.scrollFromBottom = sc.fromBottom
		m.scrollAnchorTaskID = nextID
		m.scrollAnchorWidth = sc.anchorWidth
		m.scrollAnchorTotal = sc.anchorTotal
		m.scrollAnchorHash = sc.anchorHash
		m.scrollUnreadLines = sc.unreadLines
		m.scrollHasNewContent = sc.hasNewContent
	} else {
		m.scrollFromBottom = 0
		m.scrollAnchorTaskID = ""
		m.scrollAnchorWidth = 0
		m.scrollAnchorTotal = 0
		m.scrollAnchorHash = 0
		m.scrollUnreadLines = 0
		m.scrollHasNewContent = false
	}
	m.resetPromptHistory()
	m.slashCursor = 0
	m.slashHidden = false
	m.confirmForceID = ""
	m.confirmForceTxt = ""
	m.confirmForceAtts = nil
}

// saveComposerAsDraft stashes the current composer text into this session's persistent
// SQLite draft (never sending or queuing it) and clears the composer.
func (m *Model) saveComposerAsDraft(taskID string, appendIfExisting bool) bool {
	txt := strings.TrimSpace(string(m.inputRunes))
	if txt == "" || taskID == "" {
		return false
	}
	if appendIfExisting {
		m.mgr.AppendDraft(taskID, txt)
	} else {
		m.mgr.SaveDraft(taskID, txt)
	}
	m.inputRunes = nil
	m.inputPos = 0
	m.draftMode = false
	m.slashCursor = 0
	m.slashHidden = false
	m.resetPromptHistory()
	m.setToast("✎ Draft saved — /draft, Ctrl+S, or click to review")
	return true
}

// loadSavedDraftIntoComposer pulls a session's saved draft into the composer for review/editing.
func (m *Model) loadSavedDraftIntoComposer(taskID string, stayInDraftMode bool) bool {
	if taskID == "" {
		return false
	}
	draft, ok := m.mgr.PopDraft(taskID)
	if !ok {
		return false
	}
	if existing := strings.TrimSpace(string(m.inputRunes)); existing != "" {
		m.inputRunes = []rune(draft + "\n" + existing)
	} else {
		m.inputRunes = []rune(draft)
	}
	m.inputPos = len(m.inputRunes)
	m.draftMode = stayInDraftMode
	m.slashCursor = 0
	m.slashHidden = false
	m.resetPromptHistory()
	if stayInDraftMode {
		m.setToast("✎ Editing draft — Enter saves without sending · Esc exits")
	} else {
		m.setToast("✎ Draft loaded — review & press Enter to send, or Ctrl+S to re-save")
	}
	return true
}

func (m *Model) executeDraftCommand(snap manager.TaskSnapshot, args string) (tea.Model, tea.Cmd) {
	q := strings.TrimSpace(args)
	low := strings.ToLower(q)

	switch low {
	case "":
		if strings.TrimSpace(snap.Draft) != "" && !m.draftMode {
			m.loadSavedDraftIntoComposer(m.activeTaskID, false)
			return m, nil
		}
		m.draftMode = !m.draftMode
		if m.draftMode {
			m.setToast("✎ Draft mode ON — Enter saves draft without sending or queuing")
		} else {
			m.setToast("Draft mode OFF")
		}
		return m, nil

	case "mode":
		m.draftMode = !m.draftMode
		if m.draftMode {
			if len(m.inputRunes) == 0 && strings.TrimSpace(snap.Draft) != "" {
				m.loadSavedDraftIntoComposer(m.activeTaskID, true)
			} else {
				m.setToast("✎ Draft mode ON — Enter saves draft without sending or queuing")
			}
		} else {
			m.setToast("Draft mode OFF")
		}
		return m, nil

	case "edit", "review", "load":
		if !m.loadSavedDraftIntoComposer(m.activeTaskID, false) {
			m.setToast("No saved draft in this session")
		}
		return m, nil

	case "send":
		d, ok := m.mgr.PopDraft(m.activeTaskID)
		if !ok {
			m.setToast("No saved draft to send")
			return m, nil
		}
		m.draftMode = false
		m.scrollFromBottom = 0
		if err := m.mgr.SendPrompt(m.activeTaskID, d); err != nil {
			// Restore draft on send error so nothing is lost.
			m.mgr.SaveDraft(m.activeTaskID, d)
			m.setToast("Error: " + err.Error())
		} else {
			m.setToast("Draft submitted")
		}
		return m, nil

	case "clear", "discard", "delete":
		cleared := m.mgr.ClearDraft(m.activeTaskID)
		m.draftMode = false
		if cleared {
			m.setToast("Cleared saved draft")
		} else {
			m.setToast("No saved draft to clear")
		}
		return m, nil

	default:
		hadPrev := strings.TrimSpace(snap.Draft) != ""
		m.mgr.AppendDraft(m.activeTaskID, q)
		m.draftMode = false
		if hadPrev {
			m.setToast("✎ Appended to session draft — /draft or click to review")
		} else {
			m.setToast("✎ Draft saved — /draft or click to review")
		}
		return m, nil
	}
}

func renderDraftLine(draft string, width int) string {
	draft = strings.TrimSpace(draft)
	if draft == "" {
		return ""
	}
	prefix := "  " + styleWarnBadge.Render("✎ Draft:") + " "
	hintText := "  (click or /draft review · Alt+S send · Ctrl+X clear)"
	if width < 92 {
		hintText = "  (/draft review · Alt+S send · Ctrl+X clear)"
	}
	hint := styleDim.Render(hintText)
	oneLine := strings.Join(strings.Fields(draft), " ")
	avail := width - lipgloss.Width(prefix) - lipgloss.Width(hint) - 1
	if avail >= 12 {
		return prefix + styleText.Render(truncateDisplay(oneLine, avail)) + hint
	}
	availShort := max(10, width-lipgloss.Width(prefix)-1)
	return prefix + styleText.Render(truncateDisplay(oneLine, availShort))
}

func formatDraftToastPreview(draft string) string {
	return fmt.Sprintf("✎ Draft: %s", truncateDisplay(strings.Join(strings.Fields(draft), " "), 40))
}
