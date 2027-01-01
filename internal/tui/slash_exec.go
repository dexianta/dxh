package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

func (m *Model) executeSlashCommand(snap manager.TaskSnapshot, name, args string) (tea.Model, tea.Cmd) {
	if run := windowCommands[name]; run != nil {
		run(m, args)
		return m, nil
	}
	if snap.TimelineOmitted && m.mgr != nil {
		if fullSnap, ok := m.mgr.Snapshot(snap.Task.ID); ok {
			snap = fullSnap
		}
	}

	switch name {
	case "voice", "mic":
		arg := strings.ToLower(strings.TrimSpace(args))
		autoSend := arg == "send" || arg == "--send"
		return m, m.startVoice(autoSend)

	case "local", "back":
		if m.cancelPendingHostSwitch(true) {
			return m, nil
		}
		if !m.onRemoteHost() {
			m.setToast("Already on this computer")
			return m, nil
		}
		return m, m.detachRemoteHost("⑂ Returned to local view", false)

	case "pull":
		if !m.onRemoteHost() {
			m.setToast("Use /fork pull @<peer> <task_id> from local view")
			return m, nil
		}
		localCwd := ""
		if m.hostReturnTaskID != "" {
			if lsnap, ok := m.local().Snapshot(m.hostReturnTaskID); ok {
				localCwd = lsnap.Task.Cwd
			}
		}
		if localCwd == "" {
			// Try an unambiguous local repo match by project basename.
			wantBase := filepath.Base(snap.Task.Cwd)
			if snap.ProjectRoot != "" {
				wantBase = filepath.Base(snap.ProjectRoot)
			}
			var match string
			ambiguous := false
			for _, lsn := range m.local().SortedSnapshots() {
				root := lsn.ProjectRoot
				if root == "" {
					root = lsn.Task.Cwd
				}
				if root != "" && filepath.Base(root) == wantBase {
					if match != "" && match != root {
						ambiguous = true
						break
					}
					match = root
				}
			}
			if !ambiguous && match != "" {
				localCwd = match
			}
		}
		if localCwd == "" {
			m.setToast(fmt.Sprintf("Switch to the destination local repo first and run /fork pull @%s %s", m.activeHost.Name, m.activeTaskID))
			return m, nil
		}
		m.setToast(fmt.Sprintf("⑂ Pulling %s from @%s…", m.activeTaskID, m.activeHost.Name))
		return m, m.remotePullCmd(m.activeHost.Name, m.activeTaskID, localCwd)
	case "hq", "topics":
		return m, m.topicsCommand(snap, args)
	case "cron", "schedule":
		return m.execCronCommand(snap, name, args)
	case "agents":
		if strings.TrimSpace(args) != "" {
			m.setToast("Usage · /agents")
			return m, nil
		}
		if m.inChildWorker() {
			return m, m.returnToMain()
		}
		m.selectHQTab(hqTabTopics)
		return m, nil
	case "sessions", "catalog":
		return m, m.returnToCatalog()

	case "new":
		fields := strings.Fields(args)
		if len(fields) > 0 {
			if h, ok := core.ParseHarness(fields[0]); ok {
				taskName := ""
				if len(fields) > 1 {
					taskName = strings.Join(fields[1:], " ")
				}
				t, err := m.mgr.CreateTask(taskName, h, snap.Task.Cwd)
				if err != nil {
					m.setErrorToast("Create error: " + err.Error())
					return m, nil
				}
				m.setActiveTask(t.ID)
				m.setToast(fmt.Sprintf("Created %s [%s]", t.Name, t.ActiveHarness))
				return m, nil
			}
		}
		m.openNewTaskModal(false, "", snap.Task.Cwd)
		return m, nil

	case "peer":
		return m.handlePeerCommand(args)

	case "fork":
		parsed := parseForkArgs(args)
		if parsed.Err != "" {
			m.setErrorToast("Fork error: " + parsed.Err)
			return m, nil
		}
		if !parsed.HasAnyInput {
			return m, m.openForkModal(m.activeTaskID, nil, snap.Task.Cwd)
		}
		if parsed.IsGC {
			m.setToast("⑂ Cleaning orphaned fork worktrees…")
			return m, m.forkGCCmd(snap.Task.Cwd, parsed.ForceGC)
		}
		if parsed.IsPull {
			if m.onRemoteHost() {
				m.setToast("Use /pull here (or /local first to run /fork pull)")
				return m, nil
			}
			m.setToast(fmt.Sprintf("⑂ Pulling delta from @%s (%s)…", parsed.Peer, parsed.PullTaskID))
			return m, m.remotePullCmd(parsed.Peer, parsed.PullTaskID, snap.Task.Cwd)
		}
		if parsed.Peer != "" {
			if m.onRemoteHost() {
				m.setToast("Use /local first before /fork @<peer> — /fork here forks directly on @" + m.activeHost.Name)
				return m, nil
			}
			m.setToast(fmt.Sprintf("⑂ Forking session to @%s…", parsed.Peer))
			return m, m.remoteForkCmd(backend.PeerRef{Name: parsed.Peer},
				m.activeTaskID,
				nil,
				snap.Task.Cwd,
				parsed.Name,
				parsed.Harness,
				"",
				"",
				parsed.PermMode,
				!parsed.NoContext,
				parsed.Prompt,
				parsed.DestMode,
				parsed.DestPath,
			)
		}
		isOtherHarness := parsed.Harness != "" && parsed.Harness != snap.Task.ActiveHarness
		if parsed.Harness != "" && !m.harnessInstalled(parsed.Harness) {
			m.setErrorToast(harnessNotInstalledHint(parsed.Harness, "pick another harness"))
			return m, nil
		}
		sourceEmpty := snap.IsEmpty()
		// Unused 0-turn session switching harnesses without explicit -w/--shared or custom --name:
		// switch in-place instead of creating a second session or prompting for a worktree.
		if sourceEmpty && isOtherHarness && parsed.WorktreeMode == "" && parsed.Name == "" {
			req := manager.ForkRequest{
				SourceTaskID:   m.activeTaskID,
				Cwd:            snap.Task.Cwd,
				Harness:        parsed.Harness,
				PermissionMode: parsed.PermMode,
				Worktree:       false,
				CarryContext:   false,
				ReuseIfEmpty:   true,
				Prompt:         parsed.Prompt,
			}
			m.newForkSubmitting = true
			m.setToast("Switching empty session to " + string(req.Harness) + "…")
			return m, m.forkToHarnessCmd(req)
		}
		req := manager.ForkRequest{
			SourceTaskID:   m.activeTaskID,
			Cwd:            snap.Task.Cwd,
			Name:           parsed.Name,
			Harness:        parsed.Harness,
			PermissionMode: parsed.PermMode,
			Worktree:       parsed.WorktreeMode == "worktree",
			CarryContext:   !parsed.NoContext && !sourceEmpty,
			Prompt:         parsed.Prompt,
		}
		// Explicit -w/--worktree or --shared/--no-worktree: execute immediately without confirmation.
		if parsed.WorktreeMode != "" {
			m.newForkSubmitting = true
			if isOtherHarness {
				m.setToast("⑂ Forking to " + string(req.Harness) + "…")
				return m, m.forkToHarnessCmd(req)
			}
			m.setToast("⑂ Forking session…")
			return m, m.forkTaskCmd(req)
		}
		// Smart default: inspect repo cleanliness first, then ask user to confirm whether a worktree will be created.
		m.confirmForkSeq++
		plan := forkConfirmPlan{
			Req:            req,
			SourceHarness:  snap.Task.ActiveHarness,
			SourceName:     snap.Task.Name,
			SourceNativeID: snap.NativeID,
			SourceEmpty:    sourceEmpty,
			OtherHarness:   isOtherHarness,
		}
		m.setToast("⑂ Checking repository state…")
		return m, m.forkConfirmPreflightCmd(m.confirmForkSeq, plan)

	case "parallel":
		fields := strings.Fields(args)
		if len(fields) > 0 {
			if h, ok := core.ParseHarness(fields[0]); ok {
				taskName := ""
				if len(fields) > 1 {
					taskName = strings.Join(fields[1:], " ")
				}
				t, err := m.mgr.SpawnParallelInDir(m.activeTaskID, taskName, h, "", "", "")
				if err != nil {
					m.setErrorToast("Spawn error: " + err.Error())
					return m, nil
				}
				m.setActiveTask(t.ID)
				m.setToast(fmt.Sprintf("Spawned %s [%s]", t.Name, t.ActiveHarness))
				return m, nil
			}
		}
		return m, m.openForkModal(m.activeTaskID, nil, snap.Task.Cwd)

	case "draft":
		switch strings.ToLower(strings.TrimSpace(args)) {
		case "", "edit", "review", "load", "send", "clear", "discard", "delete", "mode":
			args = ""
		}
		return m.executeSlashCommand(snap, "note", args)

	case "note", "notes":
		if strings.TrimSpace(args) == "" {
			m.openNoteDrawer(snap.Task.Cwd)
			return m, nil
		}
		item, err := m.mgr.SaveNote(m.activeTaskID, args)
		if err != nil {
			m.setErrorToast("Note error: " + err.Error())
			return m, nil
		}
		m.setToast(fmt.Sprintf("✎ Saved note %q — /note to view", truncateDisplay(item.Title, 36)))
		return m, nil

	case "park":
		if strings.TrimSpace(args) == "" {
			m.openParkedDrawer(snap.Task.Cwd)
			return m, nil
		}
		if snap.Task.State == core.StateRunning || (snap.TimelineLen == 0 && len(snap.Timeline) == 0) {
			item, err := m.mgr.QuickPark(m.activeTaskID, args)
			if err != nil {
				m.setErrorToast("Park error: " + err.Error())
				return m, nil
			}
			m.setToast(fmt.Sprintf("❖ Parked %q — /park or Alt+P to pick up", truncateDisplay(item.Title, 32)))
			return m, nil
		}
		if err := m.mgr.ParkTask(m.activeTaskID, args); err != nil {
			m.setErrorToast("Park error: " + err.Error())
			return m, nil
		}
		m.scrollFromBottom = 0
		m.setToast(fmt.Sprintf("❖ Asking %s to summarize & park this discussion…", snap.Task.ActiveHarness))
		return m, nil

	case "btw":
		q := strings.TrimSpace(args)
		if strings.EqualFold(q, "connection") {
			m.openConnectionPicker(btwConnectionSetting)
			return m, nil
		}
		if q == "" {
			if st := m.activeBtw(); st != nil {
				st.Visible = !st.Visible
				if st.Visible {
					m.hidePeerCard()
					m.btwOpened()
				}
				return m, nil
			}
			m.setToast("Usage: /btw <side question>")
			return m, nil
		}
		if strings.EqualFold(q, "close") || strings.EqualFold(q, "clear") {
			if st := m.activeBtw(); st != nil {
				st.Visible = false
			}
			return m, nil
		}
		if strings.EqualFold(q, "copy") {
			st := m.activeBtw()
			if st == nil || strings.TrimSpace(st.Answer) == "" {
				m.setToast("No /btw answer to copy")
				return m, nil
			}
			if err := clipboardWriter(st.Answer); err != nil {
				m.setErrorToast("Clipboard error: " + err.Error())
			} else {
				m.setToast("Copied /btw answer to clipboard")
			}
			return m, nil
		}
		return m, m.startBtwCmd(snap, q)

	case "brief":
		q := strings.TrimSpace(args)
		if strings.EqualFold(q, "connection") {
			m.openConnectionPicker(catalogConnectionSetting)
			return m, nil
		}
		if strings.EqualFold(q, "close") || strings.EqualFold(q, "clear") {
			if st := m.activeBtw(); st != nil {
				st.Visible = false
			}
			return m, nil
		}
		if strings.EqualFold(q, "copy") {
			st := m.activeBtw()
			if st == nil || strings.TrimSpace(st.Answer) == "" {
				m.setToast("No /brief summary to copy")
				return m, nil
			}
			if err := clipboardWriter(st.Answer); err != nil {
				m.setErrorToast("Clipboard error: " + err.Error())
			} else {
				m.setToast("Copied /brief summary to clipboard")
			}
			return m, nil
		}
		return m, m.startSessionBriefCmd(snap, q)

	case "supervise":
		return m.handleSuperviseCommand(snap, args)

	case "review":
		parsed := m.parseReviewArgsForHost(args)
		if parsed.Err != "" {
			m.setErrorToast("Review error: " + parsed.Err)
			return m, nil
		}
		hs := make([]string, len(parsed.Harnesses))
		for i, h := range parsed.Harnesses {
			hs[i] = string(h)
		}
		m.setToast(fmt.Sprintf("⑂ Spawning %d reviewer(s): %s…", len(parsed.Harnesses), strings.Join(hs, ", ")))
		return m, m.startReviewCmd(snap, parsed.Harnesses, parsed.Focus)

	case "sub", "side":
		harness, prompt := manager.ParseSubagentArgs(args, snap.Task.ActiveHarness)
		atts := append([]core.Attachment(nil), m.attachments...)
		if prompt == "" && len(atts) == 0 {
			m.setToast("Usage: /sub [agy|codex|claude] <prompt> · or press Ctrl+G from the composer")
			return m, nil
		}
		if m.onRemoteHost() && len(atts) > 0 {
			return m, m.sendRemoteAttachmentsCmd(remoteSendSideSubagent, m.activeTaskID, prompt, atts, harness)
		}
		return m, m.spawnLocalSideSubagent(snap, harness, prompt, atts)

	case "copy":
		m.executeCopyCommand(snap, args)
		return m, nil

	case "grep", "find":
		m.openFindDrawer(args)
		return m, nil

	case "usage", "limits", "quota":
		return m, m.openUsagePanel()

	case "remote":
		return m, m.executeRemoteCommand(args)

	case "parked":
		if q := strings.TrimSpace(args); q != "" {
			if item, ok := m.mgr.GetParked(q); ok {
				return m.pickupParkedIntoActiveChat(item)
			}
			m.openParkedDrawer(snap.Task.Cwd)
			m.setToast("No parked item matching " + q)
			return m, nil
		}
		m.openParkedDrawer(snap.Task.Cwd)
		return m, nil

	case "rename":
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

	case "model":
		return m.runLocalModelCommand(snap, args)

	case "switch": // active sessions keep their harness; empty sessions can switch in-place
		h := core.HarnessCodex
		hasArg := false
		if f := strings.Fields(args); len(f) > 0 {
			if p, ok := core.ParseHarness(f[0]); ok {
				h = p
				hasArg = true
			}
		}
		if hasArg && snap.IsEmpty() {
			if h == snap.Task.ActiveHarness {
				m.setToast("Already on " + string(h))
				return m, nil
			}
			if !m.harnessInstalled(h) {
				m.setErrorToast(harnessNotInstalledHint(h, "pick another harness"))
				return m, nil
			}
			req := manager.ForkRequest{
				SourceTaskID: m.activeTaskID,
				Cwd:          snap.Task.Cwd,
				Harness:      h,
				ReuseIfEmpty: true,
			}
			m.newForkSubmitting = true
			m.setToast("Switching empty session to " + string(h) + "…")
			return m, m.forkToHarnessCmd(req)
		}
		m.setToast("/switch is now /fork — /fork " + string(h) + " --shared continues on " + string(h) + " in this folder")
		return m, nil

	case "permission", "permissions", "perms":
		arg := strings.ToLower(strings.TrimSpace(args))
		switch arg {
		case "auto":
			m.applyPermissionMode(snap, core.PermAuto)
			return m, nil
		case "ask":
			m.applyPermissionMode(snap, core.PermAsk)
			return m, nil
		default:
			if m.onRemoteHost() {
				m.setToast("Provider permission settings can only be changed on @" + m.activeHost.Name + " directly — use /permission auto or /permission ask for this session")
				return m, nil
			}
			targetH := snap.Task.ActiveHarness
			if h, ok := core.ParseHarness(arg); ok {
				targetH = h
			}
			m.openPermissionsPanel(targetH)
			return m, nil
		}

	case "diff":
		return m, m.openDiffPanel(snap.Task.Cwd)

	case "skills", "skill":
		return m, m.openSkillsPanel(snap.Task.Cwd, args)

	case "theme", "themes":
		m.openThemePanel(args)
		return m, nil

	case "update", "self-update":
		if m.onRemoteHost() {
			return m.remoteHostUpdateCommand(args)
		}
		return m.executeUpdateCommand(args)

	case "reload":
		if m.onRemoteHost() {
			m.setToast("Use /local before /reload (or /update to update & reload @" + m.activeHost.Name + ")")
			return m, nil
		}
		return m.executeReloadCommand(args)

	case "clear", "restore":
		return m, m.threadViewCommand(snap, name, strings.TrimSpace(args))

	case "compact":
		if err := m.mgr.CompactTask(m.activeTaskID, args); err != nil {
			m.setErrorToast("Compact error: " + err.Error())
		} else {
			m.scrollFromBottom = 0
			m.setToast("Compacted context — fresh thread ready for your next prompt")
		}
		return m, nil

	case "notify":
		arg := strings.ToLower(strings.TrimSpace(args))
		switch arg {
		case "on", "true", "1":
			m.notifyEnabled = true
		case "off", "false", "0":
			m.notifyEnabled = false
		default:
			m.notifyEnabled = !m.notifyEnabled
		}
		if m.notifyEnabled {
			m.setToast("Unfocused alerts: on (notifies on finish & input prompts)")
		} else {
			m.setToast("Unfocused alerts: off")
		}
		return m, nil

	case "auto":
		m.applyPermissionMode(snap, core.PermAuto)
		return m, nil

	case "ask":
		m.applyPermissionMode(snap, core.PermAsk)
		return m, nil

	case "send":
		parts := strings.SplitN(strings.TrimSpace(args), " ", 2)
		if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
			m.setToast("Usage: /send <session-name> <message>")
			return m, nil
		}
		target, ok := m.mgr.FindTaskByNameOrID(parts[0])
		if !ok {
			m.setToast("Session not found: " + parts[0])
			return m, nil
		}
		fromName := snap.Task.Name
		msgBody := strings.TrimSpace(parts[1])
		m.setToast(fmt.Sprintf("→ Sending to %s [%s]…", target.Name, target.ActiveHarness))
		return m, m.sendAgentMessageCmd(fromName, target, msgBody, "/send "+args)

	case "tips":
		m.setTipsCommand(args)
		return m, nil

	case "log":
		m.openLog(m.mode)
		return m, nil

	case "background":
		on := !m.mgr.BackgroundFirst()
		switch strings.ToLower(strings.TrimSpace(args)) {
		case "on":
			on = true
		case "off":
			on = false
		}
		if err := m.mgr.SetBackgroundFirst(on); err != nil {
			m.setErrorToast("Save failed: " + err.Error())
			return m, nil
		}
		if on {
			m.setToast("Background-first ON · claude sessions started or resumed from now on (/reload restarts them)")
		} else {
			m.setToast("Background-first OFF · from the next claude session start or resume (/reload restarts them)")
		}
		return m, nil

	case "subagents":
		m.setSubagentsCommand(args)
		return m, nil

	case "history":
		m.setToast("Reloading native history…")
		return m, m.syncHistoryCmd(m.activeTaskID, true, true)

	case "native":
		if m.onRemoteHost() {
			m.setToast("/native works on this computer's sessions, not on @" + m.activeHost.Name)
			return m, nil
		}
		return m, m.launchNativeCLI(m.activeTaskID)

	case "term":
		return m, m.openSessionTerm(snap)

	case "cancel":
		_ = m.mgr.CancelTurn(m.activeTaskID)
		m.setToast("Cancelling turn…")
		return m, nil

	case "kill":
		m.prevMode = modeChat
		m.killParkedID = ""
		m.killTaskID = m.activeTaskID
		m.killTaskName = snap.Task.Name
		m.mode = modeConfirmKill
		return m, nil

	case "quit", "exit":
		return m, tea.Quit
	}
	return m, nil
}

func (m *Model) applyPermissionMode(snap manager.TaskSnapshot, mode core.PermissionMode) {
	if err := m.mgr.SetPermissionMode(m.activeTaskID, mode); err != nil {
		m.setErrorToast(err.Error())
		return
	}
	effective := mode
	if latest, ok := m.mgr.SnapshotMeta(m.activeTaskID); ok && latest.Task.PermissionMode != "" {
		effective = latest.Task.PermissionMode
	}
	if effective == core.PermAuto {
		if m.taskPermissions(snap.Task).SideEffectGuard {
			m.setToast("Permissions: auto-approve (side-effect guard active)")
		} else {
			m.setToast("Permissions: auto-approve (safety guard off)")
		}
	} else {
		m.setToast("Permissions: ask before every tool")
	}
}

func (m *Model) runLocalModelCommand(snap manager.TaskSnapshot, args string) (tea.Model, tea.Cmd) {
	if args != "" {
		parts := strings.Fields(args)
		modelArg := parts[0]
		effortArg := ""
		if len(parts) > 1 {
			effortArg = parts[1]
		} else {
			// Allow bare effort shortcuts like "/model xhigh" or "/model low" for this session.
			switch strings.ToLower(modelArg) {
			case "low", "medium", "high", "xhigh", "max":
				effortArg = strings.ToLower(modelArg)
				modelArg = snap.Task.Model
			}
		}
		prof := discover.ProfileFor(snap.Task.ActiveHarness)
		normModel, normEffort := prof.NormalizeModelEffort(modelArg, effortArg)
		if normModel == "" {
			// "/model default", or a bare effort on a session with no model yet:
			// pin the harness's preselected model explicitly instead of inheriting.
			if opts := m.modelOptionsForHarness(snap.Task.ActiveHarness); len(opts) > 0 {
				eff := normEffort
				if eff == "" {
					eff = opts[0].DefaultEffort
				}
				normModel, normEffort = prof.ResolveOption(opts[0], eff)
			}
		}
		if err := m.mgr.SetTaskModelEffort(m.activeTaskID, normModel, normEffort); err != nil {
			m.setErrorToast("Model error: " + err.Error())
		} else {
			m.setToast("Session model: " + sessionModelLabel(prof, normModel, normEffort) + m.deferredApplyNote(m.activeTaskID, snap.Task.ActiveHarness))
		}
		return m, nil
	}
	m.prevMode = modeChat
	m.openModelModal(snap.Task)
	return m, nil
}

func questionKey(q core.InputQuestion) string {
	if q.ID != "" {
		return q.ID
	}
	return q.Question
}

func (m *Model) syncQuestionState(req *core.InputRequest) {
	if req == nil {
		return
	}
	if m.qReqID != req.ID {
		m.qReqID = req.ID
		m.qStepIdx = 0
		m.qOptionIdx = 0
		m.qAnswers = make(map[string]string)
		m.qMultiSel = make(map[string]map[int]bool)
	}
	curQ := m.activeQuestion(req)
	nOpts := min(9, len(curQ.Options))
	if nOpts == 0 {
		m.qOptionIdx = 0
	} else if m.qOptionIdx < 0 || m.qOptionIdx >= nOpts {
		m.qOptionIdx = 0
	}
}

func (m *Model) restoreQuestionCursor(req *core.InputRequest) {
	curQ := m.activeQuestion(req)
	m.qOptionIdx = 0
	if prev := m.qAnswers[questionKey(curQ)]; prev != "" {
		for i, o := range curQ.Options {
			if i >= 9 {
				break
			}
			if o.Label == prev || o.ID == prev {
				m.qOptionIdx = i
				break
			}
		}
	}
}

func (m *Model) toggleQuestionOption(q core.InputQuestion, idx int) {
	if m.qMultiSel == nil {
		m.qMultiSel = make(map[string]map[int]bool)
	}
	k := questionKey(q)
	if m.qMultiSel[k] == nil {
		m.qMultiSel[k] = make(map[int]bool)
	}
	m.qMultiSel[k][idx] = !m.qMultiSel[k][idx]
}

func (m *Model) selectedMultiAnswer(q core.InputQuestion) (string, string) {
	k := questionKey(q)
	sel := m.qMultiSel[k]
	var ids, labels []string
	for i, o := range q.Options {
		if i >= 9 {
			break
		}
		if sel[i] {
			id := o.ID
			if id == "" {
				id = o.Label
			}
			ids = append(ids, id)
			labels = append(labels, o.Label)
		}
	}
	if len(labels) == 0 && m.qOptionIdx >= 0 && m.qOptionIdx < len(q.Options) {
		o := q.Options[m.qOptionIdx]
		return o.ID, o.Label
	}
	return strings.Join(ids, ", "), strings.Join(labels, ", ")
}

func (m *Model) activeQuestion(req *core.InputRequest) core.InputQuestion {
	if len(req.Questions) > 0 {
		idx := m.qStepIdx
		if idx < 0 || idx >= len(req.Questions) {
			idx = 0
		}
		return req.Questions[idx]
	}
	return core.InputQuestion{
		ID:        "0",
		Header:    req.Title,
		Question:  req.Details,
		Options:   req.Options,
		AllowText: req.AllowTxt,
	}
}

func (m *Model) submitQuestionAnswer(req *core.InputRequest, q core.InputQuestion, optID, answerText string) tea.Cmd {
	if m.qAnswers == nil {
		m.qAnswers = make(map[string]string)
	}
	m.qAnswers[questionKey(q)] = answerText

	total := len(req.Questions)
	if total > 1 && m.qStepIdx < total-1 {
		m.qStepIdx++
		m.restoreQuestionCursor(req)
		return nil
	}

	answersCopy := make(map[string]string, len(m.qAnswers))
	for k, v := range m.qAnswers {
		answersCopy[k] = v
	}
	m.qReqID = ""
	m.qStepIdx = 0
	m.qOptionIdx = 0
	m.qAnswers = nil
	m.qMultiSel = nil
	m.qOptHits = nil

	if err := m.mgr.RespondInput(m.activeTaskID, core.InputDecision{
		RequestID: req.ID,
		Action:    "answer",
		OptionID:  optID,
		Text:      answerText,
		Answers:   answersCopy,
	}); err != nil {
		m.setErrorToast(err.Error())
	}
	return nil
}

func (m *Model) resetPromptHistory() {
	m.histIdx = -1
	m.histDraft = ""
	m.histTaskID = ""
}

// navigatePromptHistory cycles up (-1) and down (+1) through user prompts scoped to the active session.
func (m *Model) navigatePromptHistory(snap manager.TaskSnapshot, delta int) {
	// Reset if the user switched sessions since last history navigation.
	if m.histTaskID != "" && m.histTaskID != snap.Task.ID {
		m.resetPromptHistory()
	}
	if snap.TimelineOmitted && m.mgr != nil {
		if fullSnap, ok := m.mgr.Snapshot(snap.Task.ID); ok {
			snap = fullSnap
		}
	}

	var prompts []string
	for _, it := range snap.Timeline {
		if txt := timelineUserPrompt(it); txt != "" {
			prompts = append(prompts, txt)
		}
	}
	if len(prompts) == 0 {
		return
	}

	if delta < 0 { // Up: go older
		if m.histIdx < 0 {
			m.histDraft = string(m.inputRunes)
			m.histTaskID = snap.Task.ID
			m.histIdx = len(prompts) - 1
		} else if m.histIdx > 0 {
			m.histIdx--
		}
		m.inputRunes = []rune(prompts[m.histIdx])
		m.inputPos = len(m.inputRunes)
		m.slashHidden = true
		return
	}

	// Down: go newer, or restore draft past the newest entry
	if m.histIdx < 0 {
		return
	}
	if m.histIdx < len(prompts)-1 {
		m.histIdx++
		m.inputRunes = []rune(prompts[m.histIdx])
		m.inputPos = len(m.inputRunes)
		m.slashHidden = true
	} else {
		draft := m.histDraft
		m.resetPromptHistory()
		m.inputRunes = []rune(draft)
		m.inputPos = len(m.inputRunes)
		m.slashHidden = false
	}
}

func (m *Model) insertInputRune(r rune) {
	m.inputRunes = append(m.inputRunes[:m.inputPos], append([]rune{r}, m.inputRunes[m.inputPos:]...)...)
	m.inputPos++
	m.noteTypingActivity(0.14)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func (m *Model) moveWordLeft() {
	i := m.inputPos
	for i > 0 && !isWordRune(m.inputRunes[i-1]) {
		i--
	}
	for i > 0 && isWordRune(m.inputRunes[i-1]) {
		i--
	}
	m.inputPos = i
}

func (m *Model) moveWordRight() {
	n := len(m.inputRunes)
	i := m.inputPos
	for i < n && !isWordRune(m.inputRunes[i]) {
		i++
	}
	for i < n && isWordRune(m.inputRunes[i]) {
		i++
	}
	m.inputPos = i
}

func (m *Model) deleteWordForward() {
	n := len(m.inputRunes)
	if m.inputPos >= n {
		return
	}
	end := m.inputPos
	for end < n && !isWordRune(m.inputRunes[end]) {
		end++
	}
	for end < n && isWordRune(m.inputRunes[end]) {
		end++
	}
	m.inputRunes = append(m.inputRunes[:m.inputPos], m.inputRunes[end:]...)
}

func (m *Model) deleteWordBackward() {
	if m.inputPos == 0 {
		return
	}
	i := m.inputPos - 1
	for i > 0 && m.inputRunes[i] == ' ' {
		i--
	}
	for i > 0 && m.inputRunes[i-1] != ' ' {
		i--
	}
	m.inputRunes = append(m.inputRunes[:i], m.inputRunes[m.inputPos:]...)
	m.inputPos = i
}

func (m *Model) jumpToNeedsInput() bool {
	snaps := m.mgr.SortedSnapshots()
	for _, s := range snaps {
		if s.Task.State == core.StateNeedsInput && s.Task.ID != m.activeTaskID {
			m.setActiveTask(s.Task.ID)
			m.mode = modeChat
			return true
		}
	}
	for _, s := range snaps {
		if s.Task.State == core.StateNeedsInput {
			m.setActiveTask(s.Task.ID)
			m.mode = modeChat
			return true
		}
	}
	return false
}
