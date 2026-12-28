package tui

import "github.com/dexianta/dxh/internal/core"

type composerBuf struct {
	runes       []rune
	pos         int
	attachments []core.Attachment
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
// in-progress composer buffer and chat scroll position.
func (m *Model) setActiveTask(nextID string) {
	if m.activeTaskID == nextID {
		return
	}
	m.closeVoice()
	if m.sessionComposers == nil {
		m.sessionComposers = make(map[string]composerBuf)
	}
	if m.sessionScrolls == nil {
		m.sessionScrolls = make(map[string]scrollState)
	}
	if m.activeTaskID != "" {
		if len(m.inputRunes) > 0 || len(m.attachments) > 0 {
			m.sessionComposers[m.activeTaskID] = composerBuf{
				runes:       append([]rune(nil), m.inputRunes...),
				pos:         m.inputPos,
				attachments: append([]core.Attachment(nil), m.attachments...),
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
			if m.mgr != nil {
				if m.onRemoteHost() {
					mgr, prevID := m.mgr, m.activeTaskID
					m.enqueueRemoteAsync(func() { mgr.TrimTimelineWindow(prevID) })
				} else {
					m.mgr.TrimTimelineWindow(m.activeTaskID)
				}
			}
		}
	}

	m.activeTaskID = nextID
	m.hqShowTabs, m.hqOtherTopicsExpanded = false, false
	m.blurHQSide()
	m.hqSideTab = hqTabTopics
	m.hqSideCursor, m.hqSideScroll = 0, 0
	m.hqNotesCursor, m.hqNotesScroll = 0, 0
	m.cronCursor, m.cronScroll, m.cronSelectionKey, m.cronOthersOpen = 0, 0, "", false
	m.hqSelectionKey = hqSessionKey(m.threadRootID(nextID), nextID)
	if buf, ok := m.sessionComposers[nextID]; ok {
		m.inputRunes = append([]rune(nil), buf.runes...)
		m.inputPos = min(buf.pos, len(m.inputRunes))
		m.attachments = append([]core.Attachment(nil), buf.attachments...)
	} else {
		m.inputRunes = nil
		m.inputPos = 0
		m.attachments = nil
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
