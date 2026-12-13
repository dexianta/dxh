package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/peer"
)

type peerStreamConnectedMsg struct {
	seq      int
	peerName string
	stream   *peer.StreamClient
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
	}
	m.closePeerStream()
	m.peerStreamSeq++
	seq := m.peerStreamSeq

	m.peerViewPeer = peerName
	m.peerViewTaskID = taskID
	m.peerViewSessions = nil
	m.peerViewTask = nil
	m.peerViewConnecting = true
	m.inputRunes = nil
	m.inputPos = 0
	m.scrollFromBottom = 0
	m.mode = modePeerView

	st := m.mgr.Store()
	return func() tea.Msg {
		p, err := st.GetPeerByName(peerName)
		if err != nil {
			return peerStreamConnectedMsg{seq: seq, peerName: peerName, err: fmt.Errorf("peer %q not found", peerName)}
		}
		if p.URL == "" {
			return peerStreamConnectedMsg{seq: seq, peerName: peerName, err: fmt.Errorf("peer %q has no outbound URL", peerName)}
		}
		sc, err := peer.NewClient().DialStream(context.Background(), *p, taskID)
		return peerStreamConnectedMsg{seq: seq, peerName: peerName, stream: sc, err: err}
	}
}

func waitPeerStreamFrameCmd(seq int, sc *peer.StreamClient) tea.Cmd {
	return func() tea.Msg {
		frame, ok := <-sc.Frames()
		if !ok {
			return peerStreamFrameMsg{seq: seq, closed: true, err: sc.Err()}
		}
		return peerStreamFrameMsg{seq: seq, frame: frame}
	}
}

func (m *Model) sendPeerActionCmd(act peer.StreamAction) tea.Cmd {
	sc := m.peerStream
	if sc == nil {
		return nil
	}
	return func() tea.Msg {
		if err := sc.Send(act); err != nil {
			return peerStreamActionErrMsg{err: err}
		}
		return nil
	}
}

func (m *Model) closePeerStream() {
	if m.peerStream != nil {
		_ = m.peerStream.Close()
		m.peerStream = nil
	}
}

func (m *Model) exitPeerView(toast string) {
	m.closePeerStream()
	m.peerStreamSeq++ // invalidate any in-flight messages
	m.peerViewConnecting = false
	m.peerViewTask = nil
	m.peerViewSessions = nil
	m.peerViewPeer = ""
	m.peerViewTaskID = ""

	m.inputRunes = append([]rune(nil), m.peerViewSavedInput...)
	m.inputPos = min(m.peerViewSavedPos, len(m.inputRunes))
	m.peerViewSavedInput = nil
	m.peerViewSavedPos = 0
	m.scrollFromBottom = 0

	if m.peerViewReturnMode == modeChat && m.peerViewReturnTaskID != "" {
		m.activeTaskID = m.peerViewReturnTaskID
		m.mode = modeChat
	} else {
		m.mode = modeCatalog
	}
	if toast != "" {
		m.setToast(toast)
	}
}

func (m *Model) handlePeerStreamConnected(msg peerStreamConnectedMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.peerStreamSeq || m.mode != modePeerView {
		if msg.stream != nil {
			_ = msg.stream.Close()
		}
		return m, nil
	}
	m.peerViewConnecting = false
	if msg.err != nil {
		m.exitPeerView("")
		m.setErrorToast(fmt.Sprintf("Peer view (@%s) error: %v", msg.peerName, msg.err))
		return m, nil
	}
	m.peerStream = msg.stream
	return m, waitPeerStreamFrameCmd(msg.seq, msg.stream)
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
		m.peerViewSessions = msg.frame.Sessions
		m.peerViewTaskID = msg.frame.SelectedTaskID
		if msg.frame.Task != nil {
			cp := *msg.frame.Task
			m.peerViewTask = &cp
		} else {
			m.peerViewTask = nil
		}
	case "action_result":
		if !msg.frame.OK && msg.frame.Error != "" {
			m.setErrorToast(fmt.Sprintf("@%s: %s", m.peerViewPeer, msg.frame.Error))
		} else if msg.frame.Message != "" {
			m.setToast(fmt.Sprintf("⑂ @%s: %s", m.peerViewPeer, msg.frame.Message))
		}
	}
	if m.peerStream != nil {
		return m, waitPeerStreamFrameCmd(msg.seq, m.peerStream)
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
	if len(m.peerViewSessions) > 1 {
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

	// Composer keys
	switch key {
	case "esc":
		if len(m.inputRunes) > 0 {
			m.inputRunes = nil
			m.inputPos = 0
			return m, nil
		}
		m.exitPeerView("⑂ Returned to local view")
		return m, nil
	case "enter":
		txt := strings.TrimSpace(string(m.inputRunes))
		if txt == "" {
			return m, nil
		}
		m.inputRunes = nil
		m.inputPos = 0
		m.scrollFromBottom = 0
		return m.handlePeerViewSubmit(txt)
	case "alt+enter", "ctrl+j":
		m.insertInputRune('\n')
		return m, nil
	case "backspace":
		if m.inputPos > 0 {
			m.inputRunes = append(m.inputRunes[:m.inputPos-1], m.inputRunes[m.inputPos:]...)
			m.inputPos--
		}
		return m, nil
	case "delete":
		if m.inputPos < len(m.inputRunes) {
			m.inputRunes = append(m.inputRunes[:m.inputPos], m.inputRunes[m.inputPos+1:]...)
		}
		return m, nil
	case "left":
		if m.inputPos > 0 {
			m.inputPos--
		}
		return m, nil
	case "right":
		if m.inputPos < len(m.inputRunes) {
			m.inputPos++
		}
		return m, nil
	case "home", "ctrl+a":
		m.inputPos = 0
		return m, nil
	case "ctrl+e":
		m.inputPos = len(m.inputRunes)
		return m, nil
	case "ctrl+u":
		m.inputRunes = m.inputRunes[m.inputPos:]
		m.inputPos = 0
		return m, nil
	case "ctrl+w":
		m.deleteWordBackward()
		return m, nil
	}

	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		for _, r := range msg.Runes {
			if r == '\r' {
				continue
			}
			m.insertInputRune(r)
		}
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
	if len(m.peerViewSessions) > 0 {
		leftHead += " " + styleMuted.Render(fmt.Sprintf("(%d/%d sessions)", curPos, len(m.peerViewSessions)))
	}
	rightHead := styleWarnBadge.Render("Ctrl+C back to local")
	if len(m.peerViewSessions) > 1 {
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
	if len(m.peerViewSessions) > 1 && len(mainLines) > 2 {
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
