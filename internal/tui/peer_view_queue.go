package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// peerQueueRemoval is a queued prompt the host was asked to drop: cancelled with Ctrl+X, or
// (edit) pulled back into the composer with Backspace.
type peerQueueRemoval struct {
	id      string // the action's ID
	queueID string
	text    string
	edit    bool
}

// queuedSendToast says what sending the next queued prompt now does to snap's session.
func queuedSendToast(snap manager.TaskSnapshot) string {
	switch h := snap.Task.ActiveHarness; {
	case !snap.Live || snap.Task.State != core.StateRunning:
		return "Sending queued message…"
	case snap.InterruptingQueue:
		return "Force-restarting agent to send queued message…"
	case h == core.HarnessAgy || h == core.HarnessCodex || h == core.HarnessClaude:
		return "Steering the current turn…"
	}
	return "Interrupting turn to send queued message…"
}

func (m *Model) peerHasQueued() bool {
	return m.peerViewTask != nil && m.peerViewTaskID != "" && len(m.peerViewTask.QueuedPrompts) > 0
}

// peerQueueSupported tells the user to update a host that can't manage its queue from here.
func (m *Model) peerQueueSupported() bool {
	if !m.peerHasQueue {
		m.setErrorToast(m.peerOlderHostNote("send or cancel queued messages"))
	}
	return m.peerHasQueue
}

// sendPeerQueued sends the host session's next queued prompt now.
func (m *Model) sendPeerQueued() tea.Cmd {
	if !m.peerHasQueued() || !m.peerQueueSupported() {
		return nil
	}
	if m.peerViewTask.PendingInput != nil {
		m.setToast("Answer the request above first; the queued message goes after it")
		return nil
	}
	m.setToast(queuedSendToast(*m.peerViewTask))
	return m.sendPeerQueueCmd("send_queued", "", "", "")
}

// sendPeerPromptNow sends the composer's text ahead of the queue (Alt+S).
func (m *Model) sendPeerPromptNow(txt string) tea.Cmd {
	m.inputRunes, m.inputPos = nil, 0
	m.slashCursor, m.slashHidden = 0, false
	m.scrollFromBottom = 0
	m.peerNoteEdit = ""
	if m.peerViewTask.Live && m.peerViewTask.Task.State == core.StateRunning {
		m.setToast(queuedSendToast(*m.peerViewTask))
	}
	m.triggerPixelSendEvent()
	return m.sendPeerQueueCmd("send_prompt_now", "", "", txt)
}

// removePeerQueued drops the host session's last queued prompt; edit puts its text in the
// composer first, so it's never lost if the host's answer doesn't arrive.
func (m *Model) removePeerQueued(edit bool) tea.Cmd {
	if !m.peerHasQueued() || !m.peerQueueSupported() || m.peerQueueRemoval != nil {
		return nil
	}
	snap := *m.peerViewTask
	queueID := lastQueuedID(snap)
	text := snap.QueuedPrompts[len(snap.QueuedPrompts)-1]
	if edit {
		if strings.HasPrefix(text, "▸ 📎 ") {
			m.setToast("This queued message has images on @" + m.peerViewPeer + ", so it can't be edited here · Ctrl+X cancels it")
			return nil
		}
		m.inputRunes = []rune(text)
		m.inputPos = len(m.inputRunes)
	}
	id := fmt.Sprintf("queue-%d", time.Now().UnixNano())
	m.peerQueueRemoval = &peerQueueRemoval{id: id, queueID: queueID, text: text, edit: edit}
	return m.sendPeerQueueCmd("remove_queued", id, queueID, "")
}

// settlePeerQueueRemoval handles the host's answer to removePeerQueued.
func (m *Model) settlePeerQueueRemoval(id, errText string) bool {
	r := m.peerQueueRemoval
	if r == nil || r.id != id {
		return false
	}
	m.peerQueueRemoval = nil
	if errText != "" {
		if errText == manager.ErrQueueChanged.Error() {
			// It went out (or was removed on the host) first: a copy here would be sent twice.
			if r.edit && string(m.inputRunes) == r.text {
				m.inputRunes, m.inputPos = nil, 0
			}
			errText = "that queued message was already sent or changed"
		}
		m.setErrorToast("@" + m.peerViewPeer + ": " + errText)
		return true
	}
	// The host's next frame drops it too; until then another key mustn't pick it again.
	if t := m.peerViewTask; t != nil && lastQueuedID(*t) == r.queueID {
		cp := *t
		n := len(cp.QueuedPrompts) - 1
		cp.QueuedPrompts, cp.QueuedPromptIDs = slices.Clone(cp.QueuedPrompts[:n]), slices.Clone(cp.QueuedPromptIDs[:n])
		m.peerViewTask = &cp
	}
	if r.edit {
		m.setToast("Pulled queued message back into composer")
	} else {
		m.setToast(fmt.Sprintf("Cancelled queued (%s)", formatQueuedCancelPreview(r.text, nil)))
	}
	return true
}
