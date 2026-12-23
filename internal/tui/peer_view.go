package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
)

type peerStreamConnectedMsg struct {
	seq      int
	peerName string
	viewID   string
	err      error
}

type peerStreamFrameMsg struct {
	seq    int
	frame  peer.StreamEnvelope
	closed bool
	err    error
}

type peerStreamActionErrMsg struct {
	actionID string
	err      error
}

func (m *Model) enterPeerView(peerName, taskID string) tea.Cmd {
	return m.enterPeerViewTarget(backend.PeerRef{Name: peerName}, taskID, "")
}

func (m *Model) enterCatalogPeerView(entry catalogEntry) tea.Cmd {
	return m.enterPeerViewTarget(entry.Host, entry.RemoteTaskID, entry.SessionKey)
}

func (m *Model) enterPeerViewTarget(target backend.PeerRef, taskID, catalogKey string) tea.Cmd {
	// Save original local view state (only if we aren't already in peer view).
	if m.mode != modePeerView {
		if m.mode == modeChat || m.mode == modeCatalog {
			m.peerViewReturnMode = m.mode
		} else {
			m.peerViewReturnMode = modeCatalog
		}
		m.peerViewReturnTaskID = m.activeTaskID
		m.peerViewSavedInput = append([]rune(nil), m.inputRunes...)
		m.peerViewSavedPos = m.inputPos
		m.peerViewSavedAtts = m.attachments // this computer's images stay here
	}
	m.attachments = nil
	m.closePeerStream()
	m.peerStreamSeq++
	seq := m.peerStreamSeq

	m.peerViewPeer = target.Name
	m.peerViewTaskID = taskID
	m.peerViewSessions = nil
	m.peerViewTask = nil
	m.peerViewConnecting = true
	m.resetPeerComposerState()
	m.inputRunes = nil
	m.inputPos = 0
	m.peerViewCatalogKey = catalogKey
	m.peerViewInitialTask = ""
	if catalogKey != "" {
		m.peerViewInitialTask = taskID
		m.inputRunes = append([]rune(nil), m.peerViewDrafts[catalogKey]...)
		m.inputPos = len(m.inputRunes)
		m.attachments = append([]core.Attachment(nil), m.peerViewDraftAtts[catalogKey]...)
	}
	m.scrollFromBottom = 0
	m.clearChatSelection()
	m.mode = modePeerView

	mgr := m.mgr
	return func() tea.Msg {
		var id string
		var err error
		if catalogKey == "" {
			id, err = mgr.PeerViewOpen(target.Name, taskID)
		} else {
			id, err = mgr.PeerViewOpenRef(target, taskID)
		}
		return peerStreamConnectedMsg{seq: seq, peerName: target.Name, viewID: id, err: err}
	}
}

func (m *Model) waitPeerStreamFrameCmd(seq int, viewID string) tea.Cmd {
	mgr := m.mgr
	return func() tea.Msg {
		frame, closed, err := mgr.PeerViewNext(context.Background(), viewID)
		if closed || err != nil {
			return peerStreamFrameMsg{seq: seq, closed: true, err: err}
		}
		return peerStreamFrameMsg{seq: seq, frame: frame}
	}
}

func (m *Model) readPeerArtifactCmd(taskID, ref string) tea.Cmd {
	return m.sendPeerActionCmd(peer.StreamAction{Type: "read_artifact", TaskID: taskID, Text: ref})
}

func (m *Model) sendPeerActionCmd(act peer.StreamAction) tea.Cmd {
	id := m.peerViewID
	if id == "" {
		return nil
	}
	mgr := m.mgr
	return func() tea.Msg {
		if err := mgr.PeerViewSend(id, act); err != nil {
			return peerStreamActionErrMsg{actionID: act.ID, err: err}
		}
		return nil
	}
}

func (m *Model) closePeerStream() {
	if m.peerViewID != "" {
		m.mgr.PeerViewClose(m.peerViewID)
		m.peerViewID = ""
	}
}

func (m *Model) exitPeerView(toast string) {
	key := m.peerViewCatalogKey
	if key != "" {
		if len(m.inputRunes) == 0 {
			delete(m.peerViewDrafts, key)
		} else {
			if m.peerViewDrafts == nil {
				m.peerViewDrafts = make(map[string][]rune)
			}
			m.peerViewDrafts[key] = append([]rune(nil), m.inputRunes...)
		}
		if len(m.attachments) == 0 {
			delete(m.peerViewDraftAtts, key)
		} else {
			if m.peerViewDraftAtts == nil {
				m.peerViewDraftAtts = make(map[string][]core.Attachment)
			}
			m.peerViewDraftAtts[key] = m.attachments
		}
	}
	m.artifacts = nil
	m.resetPeerComposerState()
	m.peerViewCatalogKey = ""
	m.peerViewInitialTask = ""
	m.closePeerStream()
	m.peerStreamSeq++ // invalidate any in-flight messages
	m.peerViewConnecting = false
	m.peerViewTask = nil
	m.peerViewSessions = nil
	m.peerViewPeer = ""
	m.peerViewTaskID = ""

	m.inputRunes = append([]rune(nil), m.peerViewSavedInput...)
	m.inputPos = min(m.peerViewSavedPos, len(m.inputRunes))
	m.attachments = m.peerViewSavedAtts
	m.peerViewSavedInput = nil
	m.peerViewSavedPos = 0
	m.peerViewSavedAtts = nil
	m.scrollFromBottom = 0
	m.clearChatSelection()

	if m.peerViewReturnMode == modeChat && m.peerViewReturnTaskID != "" {
		m.activeTaskID = m.peerViewReturnTaskID
		m.mode = modeChat
	} else {
		m.mode = modeCatalog
		m.restoreCatalogKey(key)
	}
	if toast != "" {
		m.setToast(toast)
	}
}

func (m *Model) handlePeerStreamConnected(msg peerStreamConnectedMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.peerStreamSeq || m.peerViewPeer == "" {
		if msg.viewID != "" {
			m.mgr.PeerViewClose(msg.viewID)
		}
		return m, nil
	}
	m.peerViewConnecting = false
	if msg.err != nil {
		m.exitPeerView("")
		m.setErrorToast(fmt.Sprintf("Peer view (@%s) error: %v", msg.peerName, msg.err))
		return m, nil
	}
	m.peerViewID = msg.viewID
	return m, m.waitPeerStreamFrameCmd(msg.seq, msg.viewID)
}

func (m *Model) handlePeerStreamFrame(msg peerStreamFrameMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.peerStreamSeq || m.peerViewPeer == "" {
		return m, nil
	}
	if msg.closed {
		peerName := m.peerViewPeer
		note := fmt.Sprintf("⑂ Disconnected from @%s — returned to local view", peerName)
		if msg.err != nil {
			note = fmt.Sprintf("⑂ @%s stream closed (%v) — returned to local view", peerName, msg.err)
		}
		m.exitPeerView(note)
		return m, nil
	}
	switch msg.frame.Type {
	case "state":
		if m.peerViewInitialTask != "" && msg.frame.SelectedTaskID != m.peerViewInitialTask {
			m.exitPeerView("")
			m.setErrorToast("That session is no longer available on its host")
			return m, nil
		}
		if p := m.artifacts; p != nil && p.taskID != msg.frame.SelectedTaskID {
			m.artifacts = nil
		}
		if msg.frame.DXHVersion != "" {
			m.peerViewVersion = msg.frame.DXHVersion
		}
		m.peerHasModels = slices.Contains(msg.frame.Features, peer.PeerFeatureModels)
		m.peerHasFiles = slices.Contains(msg.frame.Features, peer.PeerFeatureFiles)
		m.peerHasImages = slices.Contains(msg.frame.Features, peer.PeerFeatureImages)
		m.peerHasNotes = slices.Contains(msg.frame.Features, peer.PeerFeatureNotes)
		m.peerHasNoteEdit = m.peerHasNotes && slices.Contains(msg.frame.Features, peer.PeerFeatureNoteEdit)
		m.peerHasQueue = slices.Contains(msg.frame.Features, peer.PeerFeatureQueue)
		m.peerHasSubagents = slices.Contains(msg.frame.Features, peer.PeerFeatureSubagents)
		m.peerHasHistory = slices.Contains(msg.frame.Features, peer.PeerFeatureHistory)
		m.peerHasSessionOps = slices.Contains(msg.frame.Features, peer.PeerFeatureSessionOps)
		if m.peerViewTaskID != msg.frame.SelectedTaskID {
			m.peerQueueRemoval = nil
			m.peerOlderHistReqID = ""
			m.olderHistoryLoading = false
			m.notesFloatCursor = 0
			m.peerNoteSave = nil
			m.peerNoteEdit = ""
			m.cancelNoteFloatDelete()
			m.peerParked = nil
			m.clearChatSelection()
		}
		if !m.peerHasNotes || msg.frame.Task == nil {
			m.peerParked = nil
		} else if msg.frame.Parked != nil {
			m.peerParked = *msg.frame.Parked
		}
		if m.peerModelOpen && msg.frame.SelectedTaskID != m.modelTaskID {
			m.peerModelOpen = false // the picker was for the session just switched away from
		}
		m.peerViewSessions = msg.frame.Sessions
		m.peerViewTaskID = msg.frame.SelectedTaskID
		if msg.frame.Task != nil {
			cp := *msg.frame.Task
			m.peerViewTask = &cp
		} else {
			m.peerViewTask = nil
		}
	case "artifact":
		if p := m.artifacts; p != nil && p.ref == msg.frame.ArtifactRef && p.taskID == msg.frame.SelectedTaskID {
			if msg.frame.Artifact == nil {
				p.status = "Image unavailable: " + msg.frame.Error
			} else {
				p.load(*msg.frame.Artifact, nil)
			}
		}
	case "models":
		m.handlePeerModelsFrame(msg.frame.Models)
	case "files":
		m.handlePeerFilesFrame(msg.frame)
	case "action_result":
		if m.peerOlderHistReqID != "" && msg.frame.ReplyTo == m.peerOlderHistReqID {
			m.peerOlderHistReqID = ""
			m.olderHistoryLoading = false
			if !msg.frame.OK && msg.frame.Error != "" {
				m.olderHistoryBlockedUntil = time.Now().Add(3 * time.Second)
				m.setErrorToast(fmt.Sprintf("@%s: %s", m.peerViewPeer, msg.frame.Error))
			}
			break
		}
		if m.settlePeerNoteSave(msg.frame.ReplyTo, msg.frame.Error) || m.settlePeerQueueRemoval(msg.frame.ReplyTo, msg.frame.Error) {
			break
		}
		if m.settlePeerImagePrompt(msg.frame) {
			break
		}
		if !msg.frame.OK && msg.frame.Error != "" {
			if p := m.artifacts; p != nil && p.art == nil && p.ref != "" {
				p.status = "Could not open image: " + msg.frame.Error
			}
			if note := m.peerActionErrorNote(msg.frame.Error); note != "" {
				m.setErrorToast(note)
			} else {
				m.setErrorToast(fmt.Sprintf("@%s: %s", m.peerViewPeer, msg.frame.Error))
			}
		} else if msg.frame.Message != "" {
			m.setToast(fmt.Sprintf("⑂ @%s: %s", m.peerViewPeer, msg.frame.Message))
		}
	}
	if m.peerViewID != "" {
		return m, m.waitPeerStreamFrameCmd(msg.seq, m.peerViewID)
	}
	return m, nil
}

// --- Peer wire action helpers used by peerChatSession ---

func (m *Model) selectPeerSessionCmd(tid string) tea.Cmd {
	m.scrollFromBottom = 0
	return m.sendPeerActionCmd(peer.StreamAction{Type: "select_task", TaskID: tid})
}

func (m *Model) cyclePeerViewSession(delta int) tea.Cmd {
	if len(m.peerViewSessions) <= 1 {
		return nil
	}
	curIdx := 0
	for i, s := range m.peerViewSessions {
		if s.TaskID == m.peerViewTaskID {
			curIdx = i
			break
		}
	}
	nextIdx := (curIdx + delta + len(m.peerViewSessions)) % len(m.peerViewSessions)
	return m.selectPeerSessionCmd(m.peerViewSessions[nextIdx].TaskID)
}

func (m *Model) sendPeerTextPromptCmd(txt string) tea.Cmd {
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:   "send_prompt",
		TaskID: m.peerViewTaskID,
		Text:   txt,
	})
}

func (m *Model) sendPeerCancelCmd() tea.Cmd {
	return m.sendPeerActionCmd(peer.StreamAction{Type: "cancel", TaskID: m.peerViewTaskID})
}

func (m *Model) sendPeerAnswerInputCmd(dec core.InputDecision) tea.Cmd {
	cp := dec
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:     "answer_input",
		TaskID:   m.peerViewTaskID,
		Decision: &cp,
	})
}

func (m *Model) sendPeerPermissionCmd(mode core.PermissionMode) tea.Cmd {
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:   "set_permission",
		TaskID: m.peerViewTaskID,
		Mode:   mode,
	})
}

func (m *Model) sendPeerRenameCmd(name string) tea.Cmd {
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:   "rename_task",
		TaskID: m.peerViewTaskID,
		Text:   name,
	})
}

func (m *Model) sendPeerCompactCmd(focus string) tea.Cmd {
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:   "compact_task",
		TaskID: m.peerViewTaskID,
		Text:   focus,
	})
}

func (m *Model) sendPeerKillCmd(taskID string) tea.Cmd {
	if taskID == "" {
		taskID = m.peerViewTaskID
	}
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:   "kill_task",
		TaskID: taskID,
	})
}

func (m *Model) loadPeerOlderHistoryCmd(taskID string) tea.Cmd {
	if !m.peerHasHistory || m.peerViewID == "" || m.peerViewTaskID == "" {
		return nil
	}
	if taskID == "" {
		taskID = m.peerViewTaskID
	}
	if m.olderHistoryLoading || m.peerOlderHistReqID != "" {
		return nil
	}
	if !m.olderHistoryBlockedUntil.IsZero() && time.Now().Before(m.olderHistoryBlockedUntil) {
		return nil
	}
	reqID := fmt.Sprintf("hist-%d", time.Now().UnixNano())
	m.olderHistoryLoading = true
	m.olderHistoryTaskID = taskID
	m.peerOlderHistReqID = reqID
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:   "load_older_history",
		ID:     reqID,
		TaskID: taskID,
	})
}

func (m *Model) trimPeerTimelineWindow() {
	if !m.peerHasHistory || m.peerViewID == "" || m.peerViewTaskID == "" || m.scrollFromBottom > 0 {
		return
	}
	id, taskID, mgr := m.peerViewID, m.peerViewTaskID, m.mgr
	go func() {
		_ = mgr.PeerViewSend(id, peer.StreamAction{Type: "trim_timeline", TaskID: taskID})
	}()
}

func (m *Model) syncPeerHistoryCmd(force bool) tea.Cmd {
	if !m.peerHasHistory {
		m.setErrorToast(m.peerOlderHostNote("reload native history"))
		return nil
	}
	m.setToast("Reloading native history on @" + m.peerViewPeer + "…")
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:   "sync_history",
		TaskID: m.peerViewTaskID,
		Force:  force,
	})
}

func (m *Model) movePeerQueuedToSubagent(snap manager.TaskSnapshot) tea.Cmd {
	if !m.peerHasSubagents {
		m.setErrorToast(m.peerOlderHostNote("move queued prompts to a sub-agent"))
		return nil
	}
	id := lastQueuedID(snap)
	if id == "" {
		m.setErrorToast("Moving a queued prompt requires an updated host")
		return nil
	}
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:    "move_queued_subagent",
		TaskID:  m.peerViewTaskID,
		QueueID: id,
	})
}

func (m *Model) spawnPeerSideSubagent(harness core.Harness, prompt string, atts []core.Attachment) tea.Cmd {
	if !m.peerHasSubagents {
		m.setErrorToast(m.peerOlderHostNote("spawn side sub-agents"))
		return nil
	}
	if len(atts) > 0 && !m.peerHasImages {
		m.setErrorToast(m.peerOlderHostNote("take images"))
		return nil
	}
	m.inputRunes = nil
	m.inputPos = 0
	m.attachments = nil
	m.slashCursor = 0
	m.slashHidden = false
	if len(atts) == 0 {
		return m.sendPeerActionCmd(peer.StreamAction{
			Type:    "spawn_subagent",
			TaskID:  m.peerViewTaskID,
			Harness: harness,
			Text:    prompt,
		})
	}
	id, taskID, peerName, mgr := m.peerViewID, m.peerViewTaskID, m.peerViewPeer, m.mgr
	return func() tea.Msg {
		imgs, err := readPeerStreamImages(atts)
		if err != nil {
			return peerStreamActionErrMsg{err: fmt.Errorf("@%s: %w", peerName, err)}
		}
		if err := mgr.PeerViewSend(id, peer.StreamAction{
			Type:    "spawn_subagent",
			TaskID:  taskID,
			Harness: harness,
			Text:    prompt,
			Images:  imgs,
		}); err != nil {
			return peerStreamActionErrMsg{err: err}
		}
		return nil
	}
}

func (m *Model) sendPeerPromptNowImages(txt string, atts []core.Attachment) tea.Cmd {
	if !m.peerHasImages {
		m.setErrorToast(m.peerOlderHostNote("take images"))
		return nil
	}
	m.inputRunes, m.inputPos = nil, 0
	m.attachments = nil
	m.slashCursor, m.slashHidden = 0, false
	m.scrollFromBottom = 0
	m.peerNoteEdit = ""
	if m.peerViewTask != nil && m.peerViewTask.Live && m.peerViewTask.Task.State == core.StateRunning {
		m.setToast(queuedSendToast(*m.peerViewTask))
	}
	m.triggerPixelSendEvent()
	id, taskID, peerName, mgr := m.peerViewID, m.peerViewTaskID, m.peerViewPeer, m.mgr
	return func() tea.Msg {
		imgs, err := readPeerStreamImages(atts)
		if err != nil {
			return peerStreamActionErrMsg{err: fmt.Errorf("@%s: %w", peerName, err)}
		}
		if err := mgr.PeerViewSend(id, peer.StreamAction{
			Type:   "send_prompt_now",
			TaskID: taskID,
			Text:   txt,
			Images: imgs,
		}); err != nil {
			return peerStreamActionErrMsg{err: err}
		}
		return nil
	}
}

func readPeerStreamImages(atts []core.Attachment) ([]peer.StreamImage, error) {
	imgs := make([]peer.StreamImage, 0, len(atts))
	total := 0
	for _, a := range atts {
		data, err := os.ReadFile(a.Path)
		if err != nil {
			return nil, err
		}
		if total += len(data); total > peer.MaxStreamImageBytes {
			return nil, fmt.Errorf("the images are over the %s a prompt can carry", formatByteSize(peer.MaxStreamImageBytes))
		}
		name := a.Name
		if name == "" {
			name = filepath.Base(a.Path)
		}
		imgs = append(imgs, peer.StreamImage{Name: name, Data: data})
	}
	return imgs, nil
}

func (m *Model) renderPeerConnection() string {
	spin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	w := max(40, m.width)
	msg := fmt.Sprintf("  %s Connecting to @%s…", spin, m.peerViewPeer)
	if !m.peerViewConnecting {
		msg = fmt.Sprintf("  No active sessions on @%s yet. Fork one from local with /fork @%s.", m.peerViewPeer, m.peerViewPeer)
	}
	lines := []string{
		m.renderHeader(w),
		styleDivider.Render(strings.Repeat("─", w)),
		"",
		styleText.Render(msg),
	}
	for len(lines) < m.height {
		lines = append(lines, "")
	}
	return strings.Join(lines[:min(len(lines), m.height)], "\n")
}
