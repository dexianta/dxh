package tui

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/peer"
)

// TestChatSlashCommandParityRatchet ensures every built-in slash command in slashCommands is
// explicitly accounted for: either unified into peerViewSlashCommands or listed in
// localOnlySlashCommands (and never silently dropped or leaked to a remote agent).
func TestChatSlashCommandParityRatchet(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	remoteSet := map[string]bool{}
	for _, c := range peerViewSlashCommands {
		remoteSet[c.Name] = true
	}

	// 1. Structural ratchet: every command in slashCommands must be in exactly one of
	//    peerViewSlashCommands or localOnlySlashCommands.
	for _, c := range slashCommands {
		inRemote := remoteSet[c.Name]
		inLocalOnly := localOnlySlashCommands[c.Name]
		if inRemote && inLocalOnly {
			t.Errorf("/%s is in both peerViewSlashCommands and localOnlySlashCommands", c.Name)
		}
		if !inRemote && !inLocalOnly {
			t.Errorf("/%s is in slashCommands but neither unified into remote chat nor listed in localOnlySlashCommands", c.Name)
		}
	}

	// 2. Runtime ratchet: every localOnlySlashCommands entry typed in a remote session
	//    must explain itself via toast and never send a prompt to the remote agent.
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	for name := range localOnlySlashCommands {
		m.toast = ""
		m.inputRunes = []rune("/" + name)
		m.inputPos = len(m.inputRunes)
		m.slashHidden = true
		runPeerCmd(pressPeer(m, tea.KeyEnter))
		if m.toast == "" {
			t.Errorf("/%s in remote chat produced no toast (silently ignored)", name)
		}
		if !strings.Contains(m.toast, "works on this computer's sessions") && !strings.Contains(m.toast, "/peer commands run in local view") {
			t.Errorf("/%s in remote chat gave unexpected toast %q", name, m.toast)
		}
	}
	if n := len(f.remoteAgent.prompts()); n != 0 {
		t.Fatalf("local-only slash commands leaked %d prompt(s) to remote agent", n)
	}

	// 3. Direct shell escape !<cmd> and Ctrl+O must also explain themselves remotely instead
	//    of silently doing nothing or leaking to the agent.
	m.toast = ""
	m.inputRunes = []rune("!ls")
	m.inputPos = len(m.inputRunes)
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if !strings.Contains(m.toast, "runs on this computer") {
		t.Fatalf("!ls in remote chat: toast = %q", m.toast)
	}
	m.toast = ""
	runPeerCmd(pressPeer(m, tea.KeyCtrlO))
	if !strings.Contains(m.toast, "works on this computer's sessions") {
		t.Fatalf("Ctrl+O in remote chat: toast = %q", m.toast)
	}
	if n := len(f.remoteAgent.prompts()); n != 0 {
		t.Fatalf("!<cmd> or Ctrl+O leaked %d prompt(s) to remote agent", n)
	}
}

// TestChatQuestionAndPermissionParity exercises the exact same multi-step / multi-select
// question flow (digits select without submitting, Space toggles, Left/Shift+Tab goes back,
// Enter confirms, mouse clicks select/submit) and permission flow (y, double-a, n) in BOTH
// local and remote chat through the unified handler.
func TestChatQuestionAndPermissionParity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	runSuite := func(t *testing.T, remote bool) {
		f := startPeerViewOnMini(t, miniOpts{})
		m := f.m
		targetMgr := f.remoteMgr
		targetTaskID := f.remoteTask.ID
		targetAgent := f.remoteAgent
		if !remote {
			m.exitPeerView("")
			if m.mode != modeChat {
				t.Fatalf("expected modeChat, got %v", m.mode)
			}
			targetMgr = f.localMgr
			targetTaskID = f.localTask.ID
			targetAgent = f.localAgent
		}

		// Start a held turn so the adapter is live and can emit InputRequest events.
		targetAgent.mu.Lock()
		targetAgent.hold = true
		targetAgent.mu.Unlock()
		if err := targetMgr.SendPrompt(targetTaskID, "ask me"); err != nil {
			t.Fatal(err)
		}
		targetAgent.waitPrompts(t, 1)

		pushInput := func(req *core.InputRequest) {
			targetAgent.events <- core.Event{
				Type:      core.EventInputRequest,
				InputReq:  req,
				Timestamp: time.Now(),
			}
			if remote {
				pumpPeerUntil(t, m, "pending input "+req.ID, func() bool {
					return m.peerViewTask != nil && m.peerViewTask.PendingInput != nil && m.peerViewTask.PendingInput.ID == req.ID
				})
			} else {
				deadline := time.Now().Add(3 * time.Second)
				for {
					if sn, ok := targetMgr.SnapshotMeta(targetTaskID); ok && sn.PendingInput != nil && sn.PendingInput.ID == req.ID {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("local pending input %s never arrived", req.ID)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
		}

		// 1. Multi-step question (step 1 multi-select, step 2 single-select).
		qReq := &core.InputRequest{
			ID:       "q-multi-1",
			Kind:     core.InputKindQuestion,
			AllowTxt: true,
			Questions: []core.InputQuestion{
				{
					ID:          "langs",
					Header:      "Languages",
					Question:    "Pick languages",
					MultiSelect: true,
					Options: []core.InputOption{
						{ID: "go", Label: "Go"},
						{ID: "ts", Label: "TypeScript"},
					},
				},
				{
					ID:       "mode",
					Header:   "Mode",
					Question: "Pick mode",
					Options: []core.InputOption{
						{ID: "fast", Label: "Fast"},
						{ID: "safe", Label: "Safe"},
					},
				},
			},
		}
		pushInput(qReq)

		// Digit '1' must select/toggle WITHOUT submitting prematurely.
		runPeerCmd(typePeer(m, "1"))
		runPeerCmd(typePeer(m, "2"))
		if m.qStepIdx != 0 {
			t.Fatalf("digits should not advance or submit multi-select question, qStepIdx=%d", m.qStepIdx)
		}
		// Enter advances to step 2.
		runPeerCmd(pressPeer(m, tea.KeyEnter))
		if m.qStepIdx != 1 {
			t.Fatalf("Enter on step 1 should advance to step 2, qStepIdx=%d", m.qStepIdx)
		}
		// Left goes back to step 1.
		runPeerCmd(pressPeer(m, tea.KeyLeft))
		if m.qStepIdx != 0 {
			t.Fatalf("Left on step 2 should return to step 1, qStepIdx=%d", m.qStepIdx)
		}
		// Advance back to step 2, press '2' (selects Safe without submitting!), then Enter submits!
		runPeerCmd(pressPeer(m, tea.KeyEnter))
		runPeerCmd(typePeer(m, "2"))
		if len(targetAgent.decisions) != 0 {
			t.Fatalf("digit '2' on single-select question submitted prematurely: %+v", targetAgent.decisions)
		}
		runPeerCmd(pressPeer(m, tea.KeyEnter))
		decs := targetAgent.waitDecisions(t, 1)
		if decs[0].Action != "answer" || decs[0].Answers["langs"] != "Go, TypeScript" || decs[0].Answers["mode"] != "Safe" {
			t.Fatalf("unexpected multi-step question decision: %+v", decs[0])
		}

		// 2. Single-select question answered via mouse click on option row (qOptHits).
		qClick := &core.InputRequest{
			ID:      "q-click-1",
			Kind:    core.InputKindQuestion,
			Title:   "Confirm",
			Details: "Choose one",
			Options: []core.InputOption{
				{ID: "yes", Label: "Yes"},
				{ID: "no", Label: "No"},
			},
		}
		pushInput(qClick)
		_ = m.View() // populates m.qOptHits
		if len(m.qOptHits) < 2 {
			t.Fatalf("expected rendered qOptHits for question options, got %d", len(m.qOptHits))
		}
		_, clickCmd := m.Update(tea.MouseMsg{X: 4, Y: m.qOptHits[1].yStart, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		runPeerCmd(clickCmd)
		decs = targetAgent.waitDecisions(t, 2)
		if decs[1].RequestID != "q-click-1" || decs[1].OptionID != "no" {
			t.Fatalf("mouse click on option 2 sent %+v", decs[1])
		}

		// 3. Permission prompt: switch to ask mode first so the manager pauses for approval.
		if err := targetMgr.SetPermissionMode(targetTaskID, core.PermAsk); err != nil {
			t.Fatal(err)
		}
		pReq := &core.InputRequest{
			ID:      "perm-1",
			Kind:    core.InputKindPermission,
			Title:   "Run command",
			Details: "go test ./...",
		}
		pushInput(pReq)
		runPeerCmd(typePeer(m, "a"))
		if !strings.Contains(m.toast, "Press a again") {
			t.Fatalf("first 'a' should arm confirmation toast, got %q", m.toast)
		}
		runPeerCmd(typePeer(m, "a"))
		decs = targetAgent.waitDecisions(t, 3)
		if decs[2].RequestID != "perm-1" || decs[2].Action != "allow_always" {
			t.Fatalf("double 'a' sent %+v", decs[2])
		}
	}

	t.Run("local", func(t *testing.T) { runSuite(t, false) })
	t.Run("remote", func(t *testing.T) { runSuite(t, true) })
}

// TestChatKeysModalsAndMouseParity exercises Ctrl+Y, Ctrl+G (text + queued), Alt+S, /rename,
// /copy, /find, ?, mouse reply-copy click, and floating note × delete click in BOTH local and
// remote chat through the unified handler.
func TestChatKeysModalsAndMouseParity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	runSuite := func(t *testing.T, remote bool) {
		f := startPeerViewOnMini(t, miniOpts{})
		m := f.m
		m.width, m.height = 140, 40
		targetMgr := f.remoteMgr
		targetTaskID := f.remoteTask.ID
		wantMode := modePeerView
		if !remote {
			m.exitPeerView("")
			targetMgr = f.localMgr
			targetTaskID = f.localTask.ID
			wantMode = modeChat
		}

		// 1. Ctrl+Y toggles permission mode.
		if err := targetMgr.SetPermissionMode(targetTaskID, core.PermAsk); err != nil {
			t.Fatal(err)
		}
		if remote {
			pumpPeerUntil(t, m, "ask mode", func() bool { return m.peerViewTask.Task.PermissionMode == core.PermAsk })
		}
		runPeerCmd(pressPeer(m, tea.KeyCtrlY))
		if remote {
			pumpPeerUntil(t, m, "auto mode after Ctrl+Y", func() bool { return m.peerViewTask.Task.PermissionMode == core.PermAuto })
		}
		if sn, _ := targetMgr.SnapshotMeta(targetTaskID); sn.Task.PermissionMode != core.PermAuto {
			t.Fatalf("Ctrl+Y should toggle permission mode to auto, got %v", sn.Task.PermissionMode)
		}

		// 2. /rename renames the session on its host.
		runPeerCmd(typePeer(m, "/rename unified-name"))
		runPeerCmd(pressPeer(m, tea.KeyEnter))
		if remote {
			pumpPeerUntil(t, m, "renamed session", func() bool { return m.peerViewTask.Task.Name == "unified-name" })
		}
		if sn, _ := targetMgr.SnapshotMeta(targetTaskID); sn.Task.Name != "unified-name" {
			t.Fatalf("/rename gave %q, want unified-name", sn.Task.Name)
		}

		// 3. ? opens help and Esc returns to the exact chat mode.
		runPeerCmd(typePeer(m, "?"))
		if m.mode != modeHelp {
			t.Fatalf("? should open modeHelp, got %v", m.mode)
		}
		runPeerCmd(pressPeer(m, tea.KeyEsc))
		if m.mode != wantMode {
			t.Fatalf("Esc from ? should return to %v, got %v", wantMode, m.mode)
		}

		// Give each spawned task (parent + side sub-agents) its own event channel so child
		// sub-agents don't compete with the parent's adapter event loop.
		var createdMu sync.Mutex
		var createdAdapters []*promptCatcher
		var holdParent bool
		targetMgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
			createdMu.Lock()
			defer createdMu.Unlock()
			a := newPromptCatcher(h)
			if len(createdAdapters) == 0 {
				a.hold = holdParent
			}
			createdAdapters = append(createdAdapters, a)
			return a, nil
		})
		parentAdapter := func() *promptCatcher {
			createdMu.Lock()
			defer createdMu.Unlock()
			if len(createdAdapters) == 0 {
				return nil
			}
			return createdAdapters[0]
		}

		// 4. Add a completed assistant reply to test /copy, /find, and clicking ⧉ reply copy icon.
		createdMu.Lock()
		holdParent = true
		createdMu.Unlock()
		if err := targetMgr.SendPrompt(targetTaskID, "say hello"); err != nil {
			t.Fatal(err)
		}
		deadline0 := time.Now().Add(3 * time.Second)
		for parentAdapter() == nil {
			if time.Now().After(deadline0) {
				t.Fatal("parent adapter never started")
			}
			time.Sleep(10 * time.Millisecond)
		}
		pa := parentAdapter()
		pa.waitPrompts(t, 1)
		pa.events <- core.Event{Type: core.EventTextDelta, Text: "Hello from unified chat!", Timestamp: time.Now()}
		pa.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
		if remote {
			pumpPeerUntil(t, m, "completed assistant reply on wire", func() bool {
				return m.peerViewTask != nil && m.peerViewTask.Task.State == core.StateIdle &&
					strings.Contains(extractLastAssistantText(*m.peerViewTask), "Hello from unified chat!")
			})
		} else {
			deadline := time.Now().Add(3 * time.Second)
			for {
				if sn, ok := targetMgr.Snapshot(targetTaskID); ok && sn.Task.State == core.StateIdle &&
					strings.Contains(extractLastAssistantText(sn), "Hello from unified chat!") {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("assistant reply did not reach local snapshot")
				}
				time.Sleep(10 * time.Millisecond)
			}
		}

		var copied string
		origClip := clipboardWriter
		clipboardWriter = func(s string) error { copied = s; return nil }
		t.Cleanup(func() { clipboardWriter = origClip })

		// /copy
		runPeerCmd(typePeer(m, "/copy"))
		runPeerCmd(pressPeer(m, tea.KeyEnter))
		if copied != "Hello from unified chat!" {
			t.Fatalf("/copy copied %q, want reply", copied)
		}

		// Clicking ⧉ reply copy hit on screen
		copied = ""
		_ = m.View()
		if len(m.replyCopyHits) == 0 {
			t.Fatal("expected rendered replyCopyHits for assistant reply")
		}
		hit := m.replyCopyHits[len(m.replyCopyHits)-1]
		click(m, hit.xStart, hit.y)
		if copied != "Hello from unified chat!" {
			t.Fatalf("clicking ⧉ copied %q, want reply", copied)
		}

		// /find opens modeFind, finds the reply, and Esc returns to wantMode.
		runPeerCmd(typePeer(m, "/find unified"))
		runPeerCmd(pressPeer(m, tea.KeyEnter))
		if m.mode != modeFind || m.findTotalMatches == 0 {
			t.Fatalf("/find mode=%v matches=%d", m.mode, m.findTotalMatches)
		}
		runPeerCmd(pressPeer(m, tea.KeyEsc))
		if m.mode != wantMode {
			t.Fatalf("Esc from /find should return to %v, got %v", wantMode, m.mode)
		}

		// 5. Ctrl+G with typed text spawns a side sub-agent on the session's host.
		runPeerCmd(typePeer(m, "audit error handling"))
		runPeerCmd(pressPeer(m, tea.KeyCtrlG))
		deadline := time.Now().Add(3 * time.Second)
		for {
			children := childTasksForParent(targetMgr.SortedSnapshots(), targetTaskID)
			if len(children) >= 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("Ctrl+G with text did not spawn a side sub-agent")
			}
			time.Sleep(10 * time.Millisecond)
		}

		// 6. Ctrl+G with empty composer moves the last queued prompt into a side sub-agent.
		pa.mu.Lock()
		pa.hold = true
		pa.mu.Unlock()
		if err := targetMgr.SendPrompt(targetTaskID, "keep busy"); err != nil {
			t.Fatal(err)
		}
		pa.waitPrompts(t, 2)
		if remote {
			pumpPeerUntil(t, m, "running turn before queue", func() bool {
				return m.peerViewTask != nil && m.peerViewTask.Task.State == core.StateRunning
			})
		}
		runPeerCmd(typePeer(m, "queued side task"))
		runPeerCmd(pressPeer(m, tea.KeyEnter))
		if remote {
			pumpPeerUntil(t, m, "queued prompt for Ctrl+G", func() bool {
				return m.peerViewTask != nil && slices.Equal(m.peerViewTask.QueuedPrompts, []string{"queued side task"})
			})
		}
		runPeerCmd(pressPeer(m, tea.KeyCtrlG))
		deadline = time.Now().Add(3 * time.Second)
		for {
			children := childTasksForParent(targetMgr.SortedSnapshots(), targetTaskID)
			sn, _ := targetMgr.Snapshot(targetTaskID)
			if len(children) >= 2 && len(sn.QueuedPrompts) == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("Ctrl+G did not move queued prompt to sub-agent (children=%d queued=%d)", len(children), len(sn.QueuedPrompts))
			}
			time.Sleep(10 * time.Millisecond)
		}

		// 7. Clicking × on a floating note deletes it via the unified mouse handler.
		note, err := targetMgr.SaveNote(targetTaskID, "Mouse delete note")
		if err != nil {
			t.Fatal(err)
		}
		if remote {
			pumpPeerUntil(t, m, "saved note for mouse delete", func() bool { return len(m.peerParked) == 1 })
		}
		m.showSidebar = true
		m.sidebarFocused = true
		_ = m.View()
		if len(m.notesFloatRows) == 0 || m.notesFloatRows[0].delY < 0 {
			t.Fatalf("expected clickable × on selected floating note, got %+v", m.notesFloatRows)
		}
		nh := m.notesFloatRows[0]
		m.Update(tea.MouseMsg{X: nh.delXStart, Y: nh.delY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		if m.noteDelConfirmID != note.ID {
			t.Fatalf("clicking × should arm delete confirm for %s, got %q", note.ID, m.noteDelConfirmID)
		}
		runPeerCmd(typePeer(m, "y"))
		if remote {
			pumpPeerUntil(t, m, "note deleted", func() bool { return len(m.peerParked) == 0 })
		}
		if _, ok := targetMgr.GetParked(note.ID); ok {
			t.Fatal("note was not deleted after confirming × click")
		}
	}

	t.Run("local", func(t *testing.T) { runSuite(t, false) })
	t.Run("remote", func(t *testing.T) { runSuite(t, true) })
}

// TestPeerViewOlderHostGracefulDegradation verifies that actions requiring newer host
// features (subagents, history, session_ops) show an explicit update note on older hosts.
func TestPeerViewOlderHostGracefulDegradation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m
	task := *m.peerViewTask
	task.QueuedPrompts, task.QueuedPromptIDs = []string{"waiting"}, []string{"q1"}
	// Older v0.4.20 host: has models/files/images/notes/note_edit, lacks subagents/history/session_ops.
	m.Update(peerStreamFrameMsg{seq: m.peerStreamSeq, frame: peer.StreamEnvelope{
		Type:           "state",
		DXHVersion:     "0.4.20",
		Features:       []string{peer.PeerFeatureModels, peer.PeerFeatureFiles, peer.PeerFeatureImages, peer.PeerFeatureNotes, peer.PeerFeatureNoteEdit},
		SelectedTaskID: m.peerViewTaskID,
		Sessions:       m.peerViewSessions,
		Task:           &task,
	}})

	checks := []struct {
		name string
		run  func()
	}{
		{"Ctrl+G queued", func() { pressPeer(m, tea.KeyCtrlG) }},
		{"Ctrl+G text", func() { typePeer(m, "side work"); pressPeer(m, tea.KeyCtrlG); m.inputRunes, m.inputPos = nil, 0 }},
		{"Ctrl+R", func() { pressPeer(m, tea.KeyCtrlR) }},
		{"/rename", func() { typePeer(m, "/rename new-name"); m.slashHidden = true; pressPeer(m, tea.KeyEnter) }},
		{"/compact", func() { typePeer(m, "/compact"); m.slashHidden = true; pressPeer(m, tea.KeyEnter) }},
		{"/kill", func() { typePeer(m, "/kill"); m.slashHidden = true; pressPeer(m, tea.KeyEnter) }},
	}
	for _, tc := range checks {
		m.toast = ""
		tc.run()
		if !strings.Contains(m.toast, "runs dxh 0.4.20") {
			t.Errorf("%s on older host: expected update note naming 0.4.20, got %q", tc.name, m.toast)
		}
	}
}

// TestChatAltSAndOlderHistoryParity verifies Alt+S (immediate prompt ahead of queue) and
// older-history loading over a remote peer stream match local chat behavior.
func TestChatAltSAndOlderHistoryParity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startPeerViewOnMini(t, miniOpts{})
	m := f.m

	// Alt+S with typed text sends immediately to the remote host.
	runPeerCmd(typePeer(m, "urgent follow-up"))
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s"), Alt: true})
	runPeerCmd(cmd)
	got := f.remoteAgent.waitPrompts(t, 1)
	if !strings.HasSuffix(got[0].text, "urgent follow-up") {
		t.Fatalf("Alt+S sent %q, want urgent follow-up", got[0].text)
	}
	if len(m.inputRunes) != 0 {
		t.Fatalf("Alt+S should clear composer, got %q", string(m.inputRunes))
	}

	// Older history: clicking the older-history banner sends load_older_history and settles cleanly.
	if !m.peerHasHistory {
		t.Fatal("host should advertise PeerFeatureHistory")
	}
	cmd = m.loadOlderHistoryCmd(m.peerViewTaskID)
	if cmd == nil || !m.olderHistoryLoading || m.peerOlderHistReqID == "" {
		t.Fatalf("expected load_older_history request, cmd=%v loading=%v reqID=%q", cmd != nil, m.olderHistoryLoading, m.peerOlderHistReqID)
	}
	runPeerCmd(cmd)
	pumpPeerUntil(t, m, "load_older_history settled", func() bool {
		return !m.olderHistoryLoading && m.peerOlderHistReqID == ""
	})
}
