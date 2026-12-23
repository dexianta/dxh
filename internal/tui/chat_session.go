package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// chatSession is the single boundary between the unified chat UI (keys, mouse,
// questions, permissions, queue, notes, slash commands, history) and whichever
// host owns the displayed session: localChatSession (m.mgr) or peerChatSession
// (the open peer stream).
type chatSession interface {
	isRemote() bool
	hostLabel() string // "" locally, "@host" remotely
	taskID() string
	snapshot() (manager.TaskSnapshot, bool)
	snapshotMeta() (manager.TaskSnapshot, bool)

	// Lifecycle & navigation
	onCtrlCIdle() (tea.Model, tea.Cmd)
	onEsc() (tea.Model, tea.Cmd)
	cycleSession(delta int) tea.Cmd
	selectSessionIndex(idx int) tea.Cmd
	jumpToNeedsInput() (bool, tea.Cmd)

	// Turns, input & permissions
	sendPrompt(snap manager.TaskSnapshot, txt string, atts []core.Attachment) (tea.Model, tea.Cmd)
	sendPromptNow(snap manager.TaskSnapshot, txt string, atts []core.Attachment) tea.Cmd
	cancelTurn() tea.Cmd
	respondInput(dec core.InputDecision) tea.Cmd
	togglePermissionMode(snap manager.TaskSnapshot) tea.Cmd
	setPermissionMode(snap manager.TaskSnapshot, mode core.PermissionMode) tea.Cmd

	// Queue & sub-agents
	sendQueuedNow(snap manager.TaskSnapshot) tea.Cmd
	removeQueued(snap manager.TaskSnapshot, edit bool) tea.Cmd
	canSubagent() bool
	moveQueuedToSubagent(snap manager.TaskSnapshot) tea.Cmd
	spawnSideSubagent(snap manager.TaskSnapshot, harness core.Harness, prompt string, atts []core.Attachment) tea.Cmd

	// Timeline & history
	promptHistorySnapshot(snap manager.TaskSnapshot) manager.TaskSnapshot
	loadOlderHistory(taskID string) tea.Cmd
	trimTimelineWindow()
	hasOlderHistory(taskID string) bool
	syncHistory(force, manual bool) tea.Cmd

	// Composer menus, attachments & artifacts
	slashMenu(snap manager.TaskSnapshot) slashMenu
	maybeAskModels() tea.Cmd
	runModelCommand(snap manager.TaskSnapshot, args string) (tea.Model, tea.Cmd)
	ensureFiles(cwd string) tea.Cmd
	mentionDropdown(snap manager.TaskSnapshot) (active bool, start int, query string, matches []mentionCandidate, loading bool, note string)
	addAttachments(atts []core.Attachment)
	readArtifact(taskID, ref string) tea.Cmd

	// Notes & parked
	notesAvailable() bool
	notesEditable() bool
	parkedItems() []core.ParkedItem
	saveComposerNote(cwd string) tea.Cmd
	saveNoteCommand(cwd, text string) (tea.Model, tea.Cmd)
	editNote(item core.ParkedItem)
	confirmDeleteParked() tea.Cmd
	pickupParked(item core.ParkedItem) (tea.Model, tea.Cmd)

	// Session operations
	renameTask(snap manager.TaskSnapshot, args string) (tea.Model, tea.Cmd)
	confirmRename(taskID, newName string) tea.Cmd
	compactTask(snap manager.TaskSnapshot, focus string) tea.Cmd
	killTask(snap manager.TaskSnapshot) (tea.Model, tea.Cmd)
	confirmKillTask(taskID, taskName string) tea.Cmd
	updateCommand(args string) (tea.Model, tea.Cmd)
}

// chatIsRemote reports whether the active chat (or the chat behind an open inline panel)
// belongs to a remote peer.
func (m *Model) chatIsRemote() bool {
	if m.mode == modePeerView {
		return true
	}
	if m.mode != modeChat && m.mode != modeCatalog && m.prevMode == modePeerView && m.peerViewPeer != "" {
		return true
	}
	return false
}

// chatReturnMode returns the mode an inline panel (help, find, theme, rename, kill, model)
// should return to when closed.
func (m *Model) chatReturnMode() viewMode {
	if m.prevMode == modePeerView && m.peerViewPeer != "" {
		return modePeerView
	}
	if m.prevMode == modeChat && m.activeTaskID != "" {
		return modeChat
	}
	return modeCatalog
}

// inChatPrevMode reports whether an inline panel was opened from a live chat (local or remote).
func (m *Model) inChatPrevMode() bool {
	ret := m.chatReturnMode()
	return ret == modeChat || ret == modePeerView
}

// chatSession returns the active chatSession for the current view (local or remote).
func (m *Model) chatSession() chatSession {
	if m.chatIsRemote() {
		return peerChatSession{m: m}
	}
	return localChatSession{m: m}
}

// --- localChatSession ---

type localChatSession struct{ m *Model }

func (s localChatSession) isRemote() bool    { return false }
func (s localChatSession) hostLabel() string { return "" }
func (s localChatSession) taskID() string    { return s.m.activeTaskID }

func (s localChatSession) snapshot() (manager.TaskSnapshot, bool) {
	if s.m.mgr == nil || s.m.activeTaskID == "" {
		return manager.TaskSnapshot{}, false
	}
	return s.m.mgr.Snapshot(s.m.activeTaskID)
}

func (s localChatSession) snapshotMeta() (manager.TaskSnapshot, bool) {
	if s.m.mgr == nil || s.m.activeTaskID == "" {
		return manager.TaskSnapshot{}, false
	}
	return s.m.mgr.SnapshotMeta(s.m.activeTaskID)
}

func (s localChatSession) onCtrlCIdle() (tea.Model, tea.Cmd) {
	m := s.m
	if len(m.inputRunes) > 0 {
		// Like a shell: Ctrl+C on a typed line clears it instead of quitting.
		m.inputRunes, m.inputPos = nil, 0
		m.setToast("Cleared input · Ctrl+C again (twice) to quit")
		return m, nil
	}
	return m.requestQuit("Ctrl+C")
}

func (s localChatSession) onEsc() (tea.Model, tea.Cmd) {
	m := s.m
	if m.peerCard != nil && m.peerCard.Visible {
		m.peerCard.Visible = false
		m.peerCardSeq++
		return m, nil
	}
	if st := m.activeShell(); st != nil && st.Visible {
		if st.Running && st.cancel != nil {
			st.cancel()
			m.setToast("Cancelled shell command")
		}
		st.Visible = false
		return m, nil
	}
	if st := m.activeBtw(); st != nil && st.Visible {
		st.Visible = false
		return m, nil
	}
	return m, m.openCatalog()
}

func (s localChatSession) cycleSession(delta int) tea.Cmd {
	s.m.cycleActiveSession(delta)
	return nil
}

func (s localChatSession) selectSessionIndex(idx int) tea.Cmd {
	m := s.m
	ordered := m.orderedSidebarSnapshots()
	if idx >= 0 && idx < len(ordered) {
		m.setActiveTask(ordered[idx].snap.Task.ID)
		return m.syncHistoryCmd(m.activeTaskID, false, false)
	}
	return nil
}

func (s localChatSession) jumpToNeedsInput() (bool, tea.Cmd) {
	return s.m.jumpToNeedsInput(), nil
}

func (s localChatSession) sendPrompt(snap manager.TaskSnapshot, txt string, atts []core.Attachment) (tea.Model, tea.Cmd) {
	m := s.m
	if _, cut := m.cutOff(); cut {
		m.setErrorToast("Not connected to the dxh server: reconnecting. Your message is kept.")
		return m, nil
	}
	m.inputRunes = nil
	m.inputPos = 0
	m.attachments = nil
	m.slashCursor = 0
	m.slashHidden = false
	m.scrollFromBottom = 0
	// Support direct cross-session relay via "@session-name message"
	if len(atts) == 0 && strings.HasPrefix(txt, "@") {
		parts := strings.SplitN(txt[1:], " ", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			if target, ok := m.mgr.FindTaskByNameOrID(parts[0]); ok && target.ID != m.activeTaskID {
				fromName := snap.Task.Name
				msgBody := strings.TrimSpace(parts[1])
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					_, _, _ = m.mgr.SendAgentMessage(ctx, fromName, target.ID, msgBody, false)
				}()
				m.setToast(fmt.Sprintf("→ Sent to %s [%s]", target.Name, target.ActiveHarness))
				m.triggerPixelSendEvent()
				return m, nil
			}
		}
	}
	force := m.confirmForceID == m.activeTaskID && m.confirmForceTxt == txt && len(m.confirmForceAtts) == len(atts)
	m.confirmForceID = ""
	m.confirmForceTxt = ""
	m.confirmForceAtts = nil

	var sendErr error
	if force {
		sendErr = m.mgr.SendPromptForceWithAttachments(m.activeTaskID, txt, atts)
	} else {
		sendErr = m.mgr.SendPromptWithAttachments(m.activeTaskID, txt, atts)
	}
	if errors.Is(sendErr, manager.ErrExternalSessionActive) {
		m.inputRunes = []rune(txt)
		m.inputPos = len(m.inputRunes)
		m.attachments = atts
		m.confirmForceID = m.activeTaskID
		m.confirmForceTxt = txt
		m.confirmForceAtts = atts
		m.setToast(fmt.Sprintf("⚠ Active in another %s process — press Enter again to force send", snap.Task.ActiveHarness))
		return m, nil
	}
	if backend.IsConnectionError(sendErr) || errors.Is(sendErr, backend.ErrUnknownOutcome) {
		m.inputRunes = []rune(txt)
		m.inputPos = len(m.inputRunes)
		m.attachments = atts
		if errors.Is(sendErr, backend.ErrReconnecting) {
			m.setErrorToast("Not connected to the dxh server: reconnecting. Your message is kept.")
		} else {
			m.setErrorToast("Lost the dxh server while sending: the message may have been sent. It's kept here; check before sending again.")
		}
		return m, nil
	}
	if errors.Is(sendErr, backend.ErrOverloaded) {
		m.inputRunes = []rune(txt)
		m.inputPos = len(m.inputRunes)
		m.attachments = atts
		m.setErrorToast(sendErr.Error())
		return m, nil
	}
	if errors.Is(sendErr, manager.ErrDraining) {
		m.inputRunes = []rune(txt)
		m.inputPos = len(m.inputRunes)
		m.attachments = atts
		m.draining = m.mgr.Draining()
		m.setErrorToast(drainRefusal(m.draining))
		return m, nil
	}
	if sendErr != nil {
		m.setErrorToast("Error: " + sendErr.Error())
	} else {
		m.triggerPixelSendEvent()
	}
	return m, nil
}

func (s localChatSession) sendPromptNow(snap manager.TaskSnapshot, txt string, atts []core.Attachment) tea.Cmd {
	m := s.m
	if err := m.mgr.SendPromptNowWithAttachments(m.activeTaskID, txt, atts); err != nil {
		m.setErrorToast("Error: " + err.Error())
		return nil
	}
	m.inputRunes = nil
	m.inputPos = 0
	m.attachments = nil
	m.slashCursor = 0
	m.slashHidden = false
	m.scrollFromBottom = 0
	if snap.Live && snap.Task.State == core.StateRunning && (snap.Task.ActiveHarness == core.HarnessAgy || snap.Task.ActiveHarness == core.HarnessClaude) {
		m.setToast("Steering the current turn…")
	}
	return nil
}

func (s localChatSession) cancelTurn() tea.Cmd {
	_ = s.m.mgr.CancelTurn(s.m.activeTaskID)
	s.m.setToast("Cancelling turn…")
	return nil
}

func (s localChatSession) respondInput(dec core.InputDecision) tea.Cmd {
	_ = s.m.mgr.RespondInput(s.m.activeTaskID, dec)
	return nil
}

func (s localChatSession) togglePermissionMode(snap manager.TaskSnapshot) tea.Cmd {
	m := s.m
	if next, err := m.mgr.TogglePermissionMode(m.activeTaskID); err == nil {
		if next == core.PermAuto {
			m.setToast("Permissions: auto-approve enabled")
		} else {
			m.setToast("Permissions: ask before tools")
		}
	}
	return nil
}

func (s localChatSession) setPermissionMode(snap manager.TaskSnapshot, mode core.PermissionMode) tea.Cmd {
	m := s.m
	_ = m.mgr.SetPermissionMode(m.activeTaskID, mode)
	if mode == core.PermAuto {
		if m.taskPermissions(snap.Task).SideEffectGuard {
			m.setToast("Permissions: auto-approve (side-effect guard active)")
		} else {
			m.setToast("Permissions: auto-approve (safety guard off)")
		}
	} else {
		m.setToast("Permissions: ask before every tool")
	}
	return nil
}

func (s localChatSession) sendQueuedNow(snap manager.TaskSnapshot) tea.Cmd {
	m := s.m
	if err := m.mgr.SendQueuedNow(m.activeTaskID); err != nil {
		m.setErrorToast("Error: " + err.Error())
	} else {
		m.setToast(queuedSendToast(snap))
	}
	return nil
}

func (s localChatSession) removeQueued(snap manager.TaskSnapshot, edit bool) tea.Cmd {
	m := s.m
	if qTxt, qAtts, ok := m.takeLastQueued(snap, edit); ok {
		if edit {
			m.inputRunes = []rune(qTxt)
			m.inputPos = len(m.inputRunes)
			m.attachments = qAtts
			m.setToast("Pulled queued message back into composer")
		} else {
			preview := formatQueuedCancelPreview(qTxt, qAtts)
			remaining := max(0, len(snap.QueuedPrompts)-1)
			if remaining > 0 {
				m.setToast(fmt.Sprintf("Cancelled queued #%d (%s) · %d left", len(snap.QueuedPrompts), preview, remaining))
			} else {
				m.setToast(fmt.Sprintf("Cancelled queued (%s)", preview))
			}
		}
	}
	return nil
}

func (s localChatSession) canSubagent() bool { return true }

func (s localChatSession) moveQueuedToSubagent(snap manager.TaskSnapshot) tea.Cmd {
	m := s.m
	id := lastQueuedID(snap)
	if id == "" {
		m.setErrorToast("Moving a queued prompt requires an updated dxh server")
		return nil
	}
	child, err := m.mgr.MoveQueuedPromptToSubagent(backend.QueueSelection{TaskID: m.activeTaskID, PromptID: id})
	if err != nil {
		m.setErrorToast("Sub-agent error: " + err.Error())
		return nil
	}
	m.setToastFor(fmt.Sprintf("⑂ Moved queued prompt to side sub-agent %q (%s)", truncateDisplay(child.Name, 32), child.Harness), 5*time.Second)
	return nil
}

func (s localChatSession) spawnSideSubagent(snap manager.TaskSnapshot, harness core.Harness, prompt string, atts []core.Attachment) tea.Cmd {
	return s.m.spawnLocalSideSubagent(snap, harness, prompt, atts)
}

func (s localChatSession) promptHistorySnapshot(snap manager.TaskSnapshot) manager.TaskSnapshot {
	return snap
}

func (s localChatSession) loadOlderHistory(taskID string) tea.Cmd {
	return s.m.loadLocalOlderHistoryCmd(taskID)
}

func (s localChatSession) trimTimelineWindow() {
	s.m.trimLocalTimelineWindow()
}

func (s localChatSession) hasOlderHistory(taskID string) bool {
	if s.m.mgr == nil || taskID == "" {
		return false
	}
	return s.m.mgr.HasOlderHistory(taskID)
}

func (s localChatSession) syncHistory(force, manual bool) tea.Cmd {
	s.m.setToast("Reloading native history…")
	return s.m.syncHistoryCmd(s.m.activeTaskID, force, manual)
}

func (s localChatSession) slashMenu(snap manager.TaskSnapshot) slashMenu {
	return slashMenu{
		cmds: slashCommands,
		args: s.m.slashArgDropdown,
		run:  func(name, args string) (tea.Model, tea.Cmd) { return s.m.executeChatSlashCommand(s, snap, name, args) },
	}
}

func (s localChatSession) maybeAskModels() tea.Cmd { return nil }

func (s localChatSession) runModelCommand(snap manager.TaskSnapshot, args string) (tea.Model, tea.Cmd) {
	return s.m.runLocalModelCommand(snap, args)
}

func (s localChatSession) ensureFiles(cwd string) tea.Cmd {
	return s.m.ensureRepoFilesCmd(cwd)
}

func (s localChatSession) mentionDropdown(snap manager.TaskSnapshot) (bool, int, string, []mentionCandidate, bool, string) {
	active, start, query, matches, loading := s.m.mentionDropdownState(snap)
	return active, start, query, matches, loading, ""
}

func (s localChatSession) addAttachments(atts []core.Attachment) {
	s.m.attachments = append(s.m.attachments, atts...)
}

func (s localChatSession) readArtifact(taskID, ref string) tea.Cmd {
	mgr := s.m.mgr
	p := s.m.artifacts
	return func() tea.Msg { a, err := mgr.ReadArtifact(taskID, ref); return artifactResult{p, a, err} }
}

func (s localChatSession) notesAvailable() bool { return true }
func (s localChatSession) notesEditable() bool  { return true }
func (s localChatSession) parkedItems() []core.ParkedItem {
	return s.m.mgr.ListParked()
}

func (s localChatSession) saveComposerNote(cwd string) tea.Cmd {
	s.m.saveComposerAsNote(cwd)
	return nil
}

func (s localChatSession) saveNoteCommand(cwd, text string) (tea.Model, tea.Cmd) {
	m := s.m
	if strings.TrimSpace(text) == "" {
		m.openNoteDrawer(cwd)
		return m, nil
	}
	item, err := m.mgr.SaveNote(m.activeTaskID, text)
	if err != nil {
		m.setErrorToast("Note error: " + err.Error())
		return m, nil
	}
	m.setToast(fmt.Sprintf("✎ Saved note %q — /note to view", truncateDisplay(item.Title, 36)))
	return m, nil
}

func (s localChatSession) editNote(item core.ParkedItem) {
	s.m.openNoteEditor(item)
}

func (s localChatSession) confirmDeleteParked() tea.Cmd {
	s.m.confirmNoteFloatDelete()
	return nil
}

func (s localChatSession) pickupParked(item core.ParkedItem) (tea.Model, tea.Cmd) {
	return s.m.pickupParkedIntoActiveChat(item)
}

func (s localChatSession) renameTask(snap manager.TaskSnapshot, args string) (tea.Model, tea.Cmd) {
	m := s.m
	if args != "" {
		if err := m.mgr.RenameTask(m.activeTaskID, args); err != nil {
			m.setErrorToast(err.Error())
		} else {
			m.setToast("Renamed to " + args)
		}
		return m, nil
	}
	m.prevMode = modeChat
	m.renameTaskID = m.activeTaskID
	m.renameBuf = []rune(snap.Task.Name)
	m.mode = modeRename
	return m, nil
}

func (s localChatSession) confirmRename(taskID, newName string) tea.Cmd {
	if err := s.m.mgr.RenameTask(taskID, newName); err != nil {
		s.m.setErrorToast(err.Error())
	}
	return nil
}

func (s localChatSession) compactTask(_ manager.TaskSnapshot, focus string) tea.Cmd {
	m := s.m
	if err := m.mgr.CompactTask(m.activeTaskID, focus); err != nil {
		m.setErrorToast("Compact error: " + err.Error())
	} else {
		m.scrollFromBottom = 0
		m.setToast("Compacted context — fresh thread ready for your next prompt")
	}
	return nil
}

func (s localChatSession) killTask(snap manager.TaskSnapshot) (tea.Model, tea.Cmd) {
	m := s.m
	m.prevMode = modeChat
	m.killParkedID = ""
	m.killTaskID = m.activeTaskID
	m.killTaskName = snap.Task.Name
	m.mode = modeConfirmKill
	return m, nil
}

func (s localChatSession) confirmKillTask(taskID, taskName string) tea.Cmd {
	m := s.m
	_ = m.mgr.KillTask(taskID)
	if m.activeTaskID == taskID {
		if snaps := m.mgr.SortedSnapshots(); len(snaps) > 0 {
			m.activeTaskID = snaps[0].Task.ID
		} else {
			m.activeTaskID = ""
		}
	}
	m.setToast("Killed session " + taskName)
	m.mode = modeCatalog
	return nil
}

func (s localChatSession) updateCommand(args string) (tea.Model, tea.Cmd) {
	return s.m.executeUpdateCommand(args)
}

// --- peerChatSession ---

type peerChatSession struct{ m *Model }

func (s peerChatSession) isRemote() bool { return true }
func (s peerChatSession) hostLabel() string {
	if s.m.peerViewPeer == "" {
		return ""
	}
	return "@" + s.m.peerViewPeer
}
func (s peerChatSession) taskID() string { return s.m.peerViewTaskID }

func (s peerChatSession) snapshot() (manager.TaskSnapshot, bool) {
	if s.m.peerViewTask == nil {
		return manager.TaskSnapshot{}, false
	}
	return *s.m.peerViewTask, true
}

func (s peerChatSession) snapshotMeta() (manager.TaskSnapshot, bool) {
	return s.snapshot()
}

func (s peerChatSession) onCtrlCIdle() (tea.Model, tea.Cmd) {
	s.m.exitPeerView("⑂ Returned to local view")
	return s.m, nil
}

func (s peerChatSession) onEsc() (tea.Model, tea.Cmd) {
	m := s.m
	if m.peerViewCatalogKey != "" {
		return m, m.returnToCatalog()
	}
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
}

func (s peerChatSession) cycleSession(delta int) tea.Cmd {
	if s.m.peerViewCatalogKey != "" || len(s.m.peerViewSessions) <= 1 {
		return nil
	}
	return s.m.cyclePeerViewSession(delta)
}

func (s peerChatSession) selectSessionIndex(idx int) tea.Cmd {
	m := s.m
	if m.peerViewCatalogKey != "" || idx < 0 || idx >= len(m.peerViewSessions) {
		return nil
	}
	return m.selectPeerSessionCmd(m.peerViewSessions[idx].TaskID)
}

func (s peerChatSession) jumpToNeedsInput() (bool, tea.Cmd) {
	m := s.m
	if m.peerViewCatalogKey != "" || len(m.peerViewSessions) == 0 {
		return false, nil
	}
	for _, sess := range m.peerViewSessions {
		if sess.NeedsInput && sess.TaskID != m.peerViewTaskID {
			return true, m.selectPeerSessionCmd(sess.TaskID)
		}
	}
	return false, nil
}

func (s peerChatSession) sendPrompt(_ manager.TaskSnapshot, txt string, atts []core.Attachment) (tea.Model, tea.Cmd) {
	m := s.m
	if len(atts) > 0 {
		return m.sendPeerImagePrompt(txt)
	}
	if m.peerViewTaskID == "" {
		m.setErrorToast("No active session selected on @" + m.peerViewPeer)
		return m, nil
	}
	m.inputRunes = nil
	m.inputPos = 0
	m.slashCursor = 0
	m.slashHidden = false
	m.scrollFromBottom = 0
	m.triggerPixelSendEvent()
	m.peerNoteEdit = ""
	return m, m.sendPeerTextPromptCmd(txt)
}

func (s peerChatSession) sendPromptNow(snap manager.TaskSnapshot, txt string, atts []core.Attachment) tea.Cmd {
	m := s.m
	if snap.PendingInput != nil {
		return nil
	}
	if !m.peerQueueSupported() {
		return nil
	}
	if len(atts) > 0 {
		return m.sendPeerPromptNowImages(txt, atts)
	}
	return m.sendPeerPromptNow(txt)
}

func (s peerChatSession) cancelTurn() tea.Cmd {
	s.m.setToast("⑂ Cancelling remote turn on @" + s.m.peerViewPeer + "…")
	return s.m.sendPeerCancelCmd()
}

func (s peerChatSession) respondInput(dec core.InputDecision) tea.Cmd {
	return s.m.sendPeerAnswerInputCmd(dec)
}

func (s peerChatSession) togglePermissionMode(snap manager.TaskSnapshot) tea.Cmd {
	next := core.PermAuto
	if snap.Task.PermissionMode == core.PermAuto {
		next = core.PermAsk
	}
	return s.m.sendPeerPermissionCmd(next)
}

func (s peerChatSession) setPermissionMode(_ manager.TaskSnapshot, mode core.PermissionMode) tea.Cmd {
	return s.m.sendPeerPermissionCmd(mode)
}

func (s peerChatSession) sendQueuedNow(_ manager.TaskSnapshot) tea.Cmd {
	return s.m.sendPeerQueued()
}

func (s peerChatSession) removeQueued(_ manager.TaskSnapshot, edit bool) tea.Cmd {
	return s.m.removePeerQueued(edit)
}

func (s peerChatSession) canSubagent() bool {
	return s.m.peerHasSubagents
}

func (s peerChatSession) moveQueuedToSubagent(snap manager.TaskSnapshot) tea.Cmd {
	return s.m.movePeerQueuedToSubagent(snap)
}

func (s peerChatSession) spawnSideSubagent(_ manager.TaskSnapshot, harness core.Harness, prompt string, atts []core.Attachment) tea.Cmd {
	return s.m.spawnPeerSideSubagent(harness, prompt, atts)
}

func (s peerChatSession) promptHistorySnapshot(snap manager.TaskSnapshot) manager.TaskSnapshot {
	return s.m.peerPromptHistorySnapshot(snap)
}

func (s peerChatSession) loadOlderHistory(taskID string) tea.Cmd {
	return s.m.loadPeerOlderHistoryCmd(taskID)
}

func (s peerChatSession) trimTimelineWindow() {
	s.m.trimPeerTimelineWindow()
}

func (s peerChatSession) hasOlderHistory(_ string) bool {
	return s.m.peerHasHistory && s.m.peerViewTask != nil && s.m.peerViewTask.HasOlderHistory
}

func (s peerChatSession) syncHistory(force, _ bool) tea.Cmd {
	return s.m.syncPeerHistoryCmd(force)
}

func (s peerChatSession) slashMenu(snap manager.TaskSnapshot) slashMenu {
	return slashMenu{
		cmds: peerViewSlashCommands,
		args: s.m.peerSlashArgDropdown,
		run:  func(name, args string) (tea.Model, tea.Cmd) { return s.m.executeChatSlashCommand(s, snap, name, args) },
	}
}

func (s peerChatSession) maybeAskModels() tea.Cmd {
	return s.m.maybeAskPeerModels()
}

func (s peerChatSession) runModelCommand(_ manager.TaskSnapshot, args string) (tea.Model, tea.Cmd) {
	return s.m.peerModelCommand(args)
}

func (s peerChatSession) ensureFiles(_ string) tea.Cmd {
	return s.m.askPeerFiles()
}

func (s peerChatSession) mentionDropdown(_ manager.TaskSnapshot) (bool, int, string, []mentionCandidate, bool, string) {
	return s.m.peerMentionDropdownState()
}

func (s peerChatSession) addAttachments(atts []core.Attachment) {
	s.m.addPeerAttachments(atts)
}

func (s peerChatSession) readArtifact(taskID, ref string) tea.Cmd {
	return s.m.readPeerArtifactCmd(taskID, ref)
}

func (s peerChatSession) notesAvailable() bool { return s.m.peerHasNotes }
func (s peerChatSession) notesEditable() bool  { return s.m.peerHasNoteEdit }
func (s peerChatSession) parkedItems() []core.ParkedItem {
	return s.m.peerParked
}

func (s peerChatSession) saveComposerNote(_ string) tea.Cmd {
	return s.m.savePeerNote()
}

func (s peerChatSession) saveNoteCommand(_, text string) (tea.Model, tea.Cmd) {
	m := s.m
	m.inputRunes = []rune(strings.TrimSpace(text))
	m.inputPos = len(m.inputRunes)
	return m, m.savePeerNote()
}

func (s peerChatSession) editNote(item core.ParkedItem) {
	s.m.editPeerNote(item)
}

func (s peerChatSession) confirmDeleteParked() tea.Cmd {
	return s.m.confirmPeerParkedDelete()
}

func (s peerChatSession) pickupParked(item core.ParkedItem) (tea.Model, tea.Cmd) {
	m := s.m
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
	return m, nil
}

func (s peerChatSession) renameTask(snap manager.TaskSnapshot, args string) (tea.Model, tea.Cmd) {
	m := s.m
	if !m.peerHasSessionOps {
		m.setErrorToast(m.peerOlderHostNote("rename sessions"))
		return m, nil
	}
	if strings.TrimSpace(args) != "" {
		return m, m.sendPeerRenameCmd(strings.TrimSpace(args))
	}
	m.prevMode = modePeerView
	m.renameTaskID = m.peerViewTaskID
	m.renameBuf = []rune(snap.Task.Name)
	m.mode = modeRename
	return m, nil
}

func (s peerChatSession) confirmRename(_, newName string) tea.Cmd {
	return s.m.sendPeerRenameCmd(strings.TrimSpace(newName))
}

func (s peerChatSession) compactTask(_ manager.TaskSnapshot, focus string) tea.Cmd {
	m := s.m
	if !m.peerHasSessionOps {
		m.setErrorToast(m.peerOlderHostNote("compact sessions"))
		return nil
	}
	m.scrollFromBottom = 0
	return m.sendPeerCompactCmd(strings.TrimSpace(focus))
}

func (s peerChatSession) killTask(snap manager.TaskSnapshot) (tea.Model, tea.Cmd) {
	m := s.m
	if !m.peerHasSessionOps {
		m.setErrorToast(m.peerOlderHostNote("kill sessions"))
		return m, nil
	}
	m.prevMode = modePeerView
	m.killParkedID = ""
	m.killTaskID = m.peerViewTaskID
	m.killTaskName = snap.Task.Name
	m.mode = modeConfirmKill
	return m, nil
}

func (s peerChatSession) confirmKillTask(taskID, _ string) tea.Cmd {
	return s.m.sendPeerKillCmd(taskID)
}

func (s peerChatSession) updateCommand(args string) (tea.Model, tea.Cmd) {
	return s.m.peerUpdateCommand(args)
}
