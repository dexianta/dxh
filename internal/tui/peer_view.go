package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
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
	err error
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
			return peerStreamActionErrMsg{err: err}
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
	if msg.seq != m.peerStreamSeq || m.mode != modePeerView {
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
	if msg.seq != m.peerStreamSeq || m.mode != modePeerView {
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

func (m *Model) updatePeerView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Ctrl+C immediately returns to the user's original local view (never quits local dxh).
	if key == "ctrl+c" {
		m.exitPeerView("⑂ Returned to local view")
		return m, nil
	}
	if key == "ctrl+q" {
		m.closePeerStream()
		return m.requestQuit("Ctrl+Q")
	}
	// The /model picker for this session takes the keys while it's open (mode stays here,
	// so the host's updates keep arriving underneath).
	if m.peerModelOpen {
		return m.updateSelectModel(msg)
	}
	// Slash and @ menus first, so Esc hides an open menu instead of leaving the session.
	if handled, mm, cmd := m.slashMenuKey(key, m.peerViewSlashMenu()); handled {
		if ask := m.maybeAskPeerModels(); ask != nil {
			return mm, tea.Batch(cmd, ask)
		}
		return mm, cmd
	}
	if active, start, _, matches, _, _ := m.peerMentionDropdownState(); active && m.mentionMenuKey(key, start, matches) {
		return m, nil
	}
	if key == "esc" && m.peerViewCatalogKey != "" {
		m.exitPeerView("")
		return m, m.refreshCatalogHosts(false)
	}

	// Scrolling
	switch key {
	case "pgup":
		m.scrollFromBottom += max(5, m.height/3)
		return m, nil
	case "pgdown":
		m.scrollFromBottom = max(0, m.scrollFromBottom-max(5, m.height/3))
		return m, nil
	case "end":
		if len(m.inputRunes) == 0 {
			m.scrollFromBottom = 0
			return m, nil
		}
	}

	// Switch sessions on the remote peer via Alt+Up / Alt+Down or Alt+1..9.
	if m.peerViewCatalogKey == "" && len(m.peerViewSessions) > 1 {
		switch key {
		case "alt+up":
			return m, m.cyclePeerViewSession(-1)
		case "alt+down":
			return m, m.cyclePeerViewSession(1)
		}
		if len(key) == 5 && strings.HasPrefix(key, "alt+") && key[4] >= '1' && key[4] <= '9' {
			idx := int(key[4] - '1')
			if idx < len(m.peerViewSessions) {
				tid := m.peerViewSessions[idx].TaskID
				m.scrollFromBottom = 0
				return m, m.sendPeerActionCmd(peer.StreamAction{Type: "select_task", TaskID: tid})
			}
		}
	}

	// Quick permission / question answering when composer is empty.
	if m.peerViewTask != nil && m.peerViewTask.PendingInput != nil && len(m.inputRunes) == 0 {
		pi := m.peerViewTask.PendingInput
		if pi.Kind == core.InputKindPermission {
			reqID := pi.ID
			if key != "a" {
				m.permAlwaysArmedID = ""
			}
			switch key {
			case "y":
				return m, m.sendPeerActionCmd(peer.StreamAction{
					Type:     "answer_input",
					TaskID:   m.peerViewTaskID,
					Decision: &core.InputDecision{RequestID: reqID, Action: "allow_once"},
				})
			case "a":
				if m.permAlwaysArmedID == reqID && time.Since(m.permAlwaysArmedAt) <= permAlwaysWindow {
					m.permAlwaysArmedID = ""
					return m, m.sendPeerActionCmd(peer.StreamAction{
						Type:     "answer_input",
						TaskID:   m.peerViewTaskID,
						Decision: &core.InputDecision{RequestID: reqID, Action: "allow_always"},
					})
				}
				m.permAlwaysArmedID = reqID
				m.permAlwaysArmedAt = time.Now()
				m.setToastFor("Press a again to always allow on @"+m.peerViewPeer, permAlwaysWindow)
				return m, nil
			case "n":
				return m, m.sendPeerActionCmd(peer.StreamAction{
					Type:     "answer_input",
					TaskID:   m.peerViewTaskID,
					Decision: &core.InputDecision{RequestID: reqID, Action: "deny"},
				})
			}
		} else if pi.Kind == core.InputKindQuestion {
			m.syncQuestionState(pi)
			curQ := m.activeQuestion(pi)
			nOpts := min(9, len(curQ.Options))
			switch key {
			case "up", "ctrl+p":
				if nOpts > 0 {
					m.qOptionIdx = (m.qOptionIdx - 1 + nOpts) % nOpts
					return m, nil
				}
			case "down", "ctrl+n":
				if nOpts > 0 {
					m.qOptionIdx = (m.qOptionIdx + 1) % nOpts
					return m, nil
				}
			case "enter":
				if nOpts > 0 {
					choice := curQ.Options[m.qOptionIdx]
					return m, m.sendPeerActionCmd(peer.StreamAction{
						Type:   "answer_input",
						TaskID: m.peerViewTaskID,
						Decision: &core.InputDecision{
							RequestID: pi.ID,
							Action:    "answer",
							OptionID:  choice.ID,
							Text:      choice.Label,
						},
					})
				}
			}
			if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
				idx := int(key[0] - '1')
				if idx < nOpts {
					choice := curQ.Options[idx]
					return m, m.sendPeerActionCmd(peer.StreamAction{
						Type:   "answer_input",
						TaskID: m.peerViewTaskID,
						Decision: &core.InputDecision{
							RequestID: pi.ID,
							Action:    "answer",
							OptionID:  choice.ID,
							Text:      choice.Label,
						},
					})
				}
			}
		}
	}

	// Composer keys: the same editing as the local chat.
	switch key {
	case "up":
		// Prompt history (the session's own prompts on the host), as in the local chat.
		if m.histIdx >= 0 || !strings.ContainsRune(string(m.inputRunes), '\n') {
			m.navigatePeerPromptHistory(-1)
		}
		return m, nil
	case "down":
		if m.histIdx >= 0 {
			m.navigatePeerPromptHistory(1)
		}
		return m, nil
	case "esc":
		if len(m.inputRunes) > 0 {
			m.resetPromptHistory()
			m.inputRunes = nil
			m.inputPos = 0
			return m, nil
		}
		if len(m.attachments) > 0 {
			m.attachments = nil
			m.setToast("Cleared attached images")
			return m, nil
		}
		m.exitPeerView("⑂ Returned to local view")
		return m, nil
	case "enter":
		m.resetPromptHistory()
		txt := strings.TrimSpace(string(m.inputRunes))
		if len(m.attachments) > 0 {
			return m.sendPeerImagePrompt(txt)
		}
		if txt == "" {
			return m, nil
		}
		m.inputRunes = nil
		m.inputPos = 0
		m.slashCursor = 0
		m.slashHidden = false
		m.scrollFromBottom = 0
		return m.handlePeerViewSubmit(txt)
	case "backspace":
		if m.inputPos > 0 {
			m.resetPromptHistory()
			m.inputRunes = append(m.inputRunes[:m.inputPos-1], m.inputRunes[m.inputPos:]...)
			m.inputPos--
			m.slashCursor = 0
			m.slashHidden = false
			m.mentionCursor = 0
			m.mentionHidden = false
		} else if len(m.inputRunes) == 0 && len(m.attachments) > 0 {
			m.attachments = m.attachments[:len(m.attachments)-1]
		}
		return m, nil
	case "ctrl+x":
		if len(m.attachments) > 0 {
			m.attachments = nil
			m.setToast("Cleared attached images")
		}
		return m, nil
	case "ctrl+v", "alt+v", "√":
		if key == "√" && len(m.inputRunes) > 0 {
			m.resetPromptHistory()
			m.insertInputRune('√')
			return m, nil
		}
		seq := m.peerStreamSeq
		return m, func() tea.Msg {
			att, clipTxt, err := readClipboardImageOrText()
			return clipboardPasteMsg{peerSeq: seq, att: att, text: clipTxt, err: err}
		}
	case "home", "ctrl+a":
		m.inputPos = 0
		return m, nil
	}
	if m.editComposerKey(key) {
		return m, nil
	}

	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		// Leaked SGR mouse fragments (e.g. "[<65;29;39M") are scrolling, not text.
		if matched, delta := parseSGRMouseFragments(string(msg.Runes)); matched {
			m.scrollFromBottom = max(0, m.scrollFromBottom+delta)
			return m, nil
		}
		// Pasted or dragged image path(s) become images for the host, as locally.
		if msg.Paste || len(msg.Runes) > 1 {
			if atts, ok := extractPastedImageAttachments(string(msg.Runes)); ok {
				m.addPeerAttachments(atts)
				return m, nil
			}
		}
		m.resetPromptHistory()
		for _, r := range msg.Runes {
			if r == '\r' {
				continue
			}
			m.insertInputRune(r)
		}
		if !msg.Paste {
			if cleaned, newPos, stripped, delta := stripTrailingSGRMouseFragment(m.inputRunes, m.inputPos); stripped {
				m.inputRunes, m.inputPos = cleaned, newPos
				m.scrollFromBottom = max(0, m.scrollFromBottom+delta)
				return m, nil
			}
		}
		// Terminals that type a pasted image path one rune at a time.
		if rem, att, ok := extractTrailingImagePath(m.inputRunes); ok {
			m.inputRunes = rem
			m.inputPos = len(m.inputRunes)
			m.addPeerAttachments([]core.Attachment{att})
			return m, nil
		}
		m.slashCursor = 0
		m.slashHidden = false
		m.mentionCursor = 0
		m.mentionHidden = false
		if active, _, _ := mentionTokenAtCursor(m.inputRunes, m.inputPos); active {
			return m, m.askPeerFiles()
		}
		return m, m.maybeAskPeerModels()
	}
	return m, nil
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
	m.scrollFromBottom = 0
	return m.sendPeerActionCmd(peer.StreamAction{
		Type:   "select_task",
		TaskID: m.peerViewSessions[nextIdx].TaskID,
	})
}

func (m *Model) handlePeerViewSubmit(txt string) (tea.Model, tea.Cmd) {
	low := strings.ToLower(txt)
	switch {
	case low == "/local" || low == "/back" || low == "/peer local":
		m.exitPeerView("⑂ Returned to local view")
		return m, nil
	case strings.HasPrefix(low, "/peer ") || low == "/peer":
		m.setToast("⑂ /peer commands run in local view — use /local or Ctrl+C first")
		return m, nil
	case low == "/cancel":
		m.setToast("⑂ Cancelling remote turn on @" + m.peerViewPeer + "…")
		return m, m.sendPeerActionCmd(peer.StreamAction{Type: "cancel", TaskID: m.peerViewTaskID})
	case low == "/auto":
		return m, m.sendPeerActionCmd(peer.StreamAction{Type: "set_permission", TaskID: m.peerViewTaskID, Mode: core.PermAuto})
	case low == "/ask":
		return m, m.sendPeerActionCmd(peer.StreamAction{Type: "set_permission", TaskID: m.peerViewTaskID, Mode: core.PermAsk})
	case low == "/update" || strings.HasPrefix(low, "/update "):
		return m.peerUpdateCommand(strings.TrimSpace(txt[len("/update"):]))
	case low == "/model" || strings.HasPrefix(low, "/model "):
		return m.peerModelCommand(strings.TrimSpace(txt[len("/model"):]))
	case low == "/pull":
		if m.peerViewTaskID == "" {
			return m, nil
		}
		localCwd := m.activeTaskCwd()
		if localCwd == "" && m.peerViewReturnTaskID != "" {
			if snap, ok := m.mgr.Snapshot(m.peerViewReturnTaskID); ok {
				localCwd = snap.Task.Cwd
			}
		}
		m.setToast(fmt.Sprintf("⑂ Pulling %s from @%s…", m.peerViewTaskID, m.peerViewPeer))
		return m, m.remotePullCmd(m.peerViewPeer, m.peerViewTaskID, localCwd)
	}

	// Other dxh commands act on this computer's sessions: say so rather than sending them
	// to the remote agent as a message. Unknown /words still go to the harness, as locally.
	if strings.HasPrefix(low, "/") {
		name := strings.Fields(low[1:])
		if len(name) > 0 && isBuiltinSlashCommand(name[0]) && !isPeerViewSlashCommand(name[0]) {
			m.setToast(fmt.Sprintf("/%s works on this computer's sessions, not on @%s", name[0], m.peerViewPeer))
			return m, nil
		}
	}

	// If a question prompt is awaiting free-text input, submit it as an answer.
	if m.peerViewTask != nil && m.peerViewTask.PendingInput != nil && m.peerViewTask.PendingInput.Kind == core.InputKindQuestion {
		return m, m.sendPeerActionCmd(peer.StreamAction{
			Type:   "answer_input",
			TaskID: m.peerViewTaskID,
			Decision: &core.InputDecision{
				RequestID: m.peerViewTask.PendingInput.ID,
				Action:    "answer",
				Text:      txt,
			},
		})
	}
	if m.peerViewTaskID == "" {
		m.setErrorToast("No active session selected on @" + m.peerViewPeer)
		return m, nil
	}
	return m, m.sendPeerActionCmd(peer.StreamAction{
		Type:   "send_prompt",
		TaskID: m.peerViewTaskID,
		Text:   txt,
	})
}

func (m *Model) renderPeerView() string {
	spin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	w := max(40, m.width)

	// Build distinctive remote top banner so the user never confuses remote with local.
	curPos := 0
	for i, s := range m.peerViewSessions {
		if s.TaskID == m.peerViewTaskID {
			curPos = i + 1
			break
		}
	}
	leftHead := " " + stylePillActive.Foreground(colorAccent).Render("⑂ LIVE · @"+m.peerViewPeer)
	if m.peerViewCatalogKey != "" && m.peerViewTask != nil {
		leftHead += " " + styleText.Render(truncateDisplay(m.peerViewTask.Task.Name, max(10, w/3)))
	}
	if len(m.peerViewSessions) > 0 {
		leftHead += " " + styleMuted.Render(fmt.Sprintf("(%d/%d sessions)", curPos, len(m.peerViewSessions)))
	}
	rightHead := styleWarnBadge.Render("Ctrl+C back to local")
	if m.peerViewCatalogKey != "" {
		rightHead = styleDim.Render("Esc catalog")
	} else if len(m.peerViewSessions) > 1 {
		rightHead = styleDim.Render("Alt+↑↓ switch · ") + rightHead
	}
	rightHead += " "
	gap := max(1, w-lipgloss.Width(leftHead)-lipgloss.Width(rightHead))
	banner := leftHead + strings.Repeat(" ", gap) + rightHead

	if m.peerViewTask == nil {
		msg := fmt.Sprintf("  %s Connecting to @%s…", spin, m.peerViewPeer)
		if !m.peerViewConnecting {
			msg = fmt.Sprintf("  No active sessions on @%s yet. Fork one from local with /fork @%s.", m.peerViewPeer, m.peerViewPeer)
		}
		lines := []string{
			banner,
			styleDim.Render(strings.Repeat("─", w)),
			"",
			styleText.Render(msg),
			"",
			"  " + styleDim.Render("Press Ctrl+C or Esc to return to your local view."),
		}
		for len(lines) < m.height {
			lines = append(lines, "")
		}
		return strings.Join(lines[:min(len(lines), m.height)], "\n")
	}

	// Render using dxh's native chat pane so prose, tools, markdown, permissions, and drag-select match 1:1!
	mainLines := m.renderChatMainPane(*m.peerViewTask, w, spin)
	if len(mainLines) > 0 {
		mainLines[0] = banner
	}

	// When multiple sessions exist on the peer, show a compact 1-line switcher strip below the top rule.
	if m.peerViewCatalogKey == "" && len(m.peerViewSessions) > 1 && len(mainLines) > 2 {
		var pills []string
		for i, s := range m.peerViewSessions {
			if i >= 6 {
				pills = append(pills, styleDim.Render(fmt.Sprintf("+%d", len(m.peerViewSessions)-6)))
				break
			}
			glyph := "○"
			if s.NeedsInput {
				glyph = "▲"
			} else if s.State == core.StateRunning {
				glyph = spin
			}
			lbl := fmt.Sprintf("%d:%s %s", i+1, glyph, truncateDisplay(s.Name, 18))
			if s.TaskID == m.peerViewTaskID {
				pills = append(pills, stylePillActive.Foreground(colorGreen).Render(lbl))
			} else if s.NeedsInput {
				pills = append(pills, styleWarnBadge.Render(lbl))
			} else {
				pills = append(pills, styleDim.Render(lbl))
			}
		}
		strip := truncateANSIWidth("  "+strings.Join(pills, "  "), w)
		mainLines[1] = strip
	}

	return strings.Join(mainLines, "\n")
}
