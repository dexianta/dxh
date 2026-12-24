package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
)

const (
	// EnvReloadTaskID carries the active chat session ID across an in-place syscall.Exec reload.
	EnvReloadTaskID = "DXH_RELOAD_TASK_ID"
	// EnvReloadNote carries a post-reload toast banner across an in-place syscall.Exec reload.
	EnvReloadNote = "DXH_RELOAD_NOTE"
	// EnvReloadAltScreen tells the re-exec'd dxh that the terminal stayed in alt-screen across
	// syscall.Exec so it repaints in-place without flashing the underlying shell.
	EnvReloadAltScreen = "DXH_RELOAD_ALT_SCREEN"

	autoUpdateInterval = time.Hour

	updateUsage = "Usage: /update [check|vX.Y.Z|force|reload] · /update codex|claude for a harness"
)

// UpdateOptions controls an in-TUI self-update invocation (/update).
type UpdateOptions struct {
	CheckOnly     bool
	Force         bool
	TargetVersion string
	Automatic     bool
	// NoticeOnly: a check that only refreshes the update notice and never leads to an automatic
	// install (the check soon after start).
	NoticeOnly bool
}

// UpdateResult reports the outcome of an in-TUI self-update check or install.
type UpdateResult struct {
	CurrentVersion string
	LatestVersion  string
	Updated        bool
	UpToDate       bool
	ExecutablePath string
	ReleaseURL     string
}

// UpdateRunner performs a release check/download/install in the background.
type UpdateRunner func(ctx context.Context, opts UpdateOptions) (UpdateResult, error)

// ReloadRequest asks the top-level CLI launcher to syscall.Exec the updated (or current) binary
// after Bubble Tea exits and all stores/sockets have been closed cleanly.
type ReloadRequest struct {
	ExecutablePath        string
	TaskID                string
	Note                  string
	RestartServerNow      bool
	RestartServerWhenIdle bool
}

// ServerStatusSnapshot is the minimal server status needed by /update and /reload prompts.
type ServerStatusSnapshot struct {
	Version string // server's running version
	Work    string // non-empty when the server has work in flight
	Leaving string // non-empty when a restart/upgrade is already queued
}

// ServerController lets the TUI inspect and request restarts of its attached dxh server.
type ServerController struct {
	Status  func(ctx context.Context) (ServerStatusSnapshot, error)
	Restart func(ctx context.Context, now bool) error
}

type selfUpdateDoneMsg struct {
	opts UpdateOptions
	res  UpdateResult
	err  error
}

// SetUpdateRunner configures manual and scheduled updates.
func (m *Model) SetUpdateRunner(fn UpdateRunner) {
	m.updateRunner = fn
	m.nextAutoUpdate = m.currentNow().Add(autoUpdateInterval)
	m.updateNoticeAt = m.currentNow().Add(updateNoticeDelay)
}

// ReloadRequest returns the pending in-place reload request after tea.Program exits, if any.
func (m *Model) ReloadRequest() *ReloadRequest {
	return m.reloadReq
}

// SetReloadHooks wires lifecycle callbacks used during in-place /reload and /update:
// cleanup runs inside the live alt-screen TUI (stopping adapters/bridge/pumps before tea.Quit)
// and beforeQuit runs right before tea.Quit so the launcher can keep alt-screen intact across exec.
func (m *Model) SetReloadHooks(cleanup func(), beforeQuit func()) {
	m.reloadCleanup = cleanup
	m.onBeforeReloadQuit = beforeQuit
}

// SetServerController configures callbacks to inspect and restart the attached dxh server.
func (m *Model) SetServerController(ctrl *ServerController) {
	m.serverCtrl = ctrl
}

type reloadCleanupDoneMsg struct{}

func (m *Model) startReload(req *ReloadRequest) (tea.Model, tea.Cmd) {
	if m.reloading {
		return m, nil
	}
	m.reloadConfirmPending = false
	m.reloadConfirmItems = nil
	m.reloadWhenIdle = false
	m.prepareReload()
	m.reloadReq = req
	if m.reloadCleanup != nil {
		m.reloading = true
		m.setToastFor("↻ Reloading dxh…", 10*time.Second)
		fn := m.reloadCleanup
		return m, func() tea.Msg {
			fn()
			return reloadCleanupDoneMsg{}
		}
	}
	if m.onBeforeReloadQuit != nil {
		m.onBeforeReloadQuit()
	}
	return m, tea.Quit
}

// applyReloadEnv restores the active session and post-reload banner left by a preceding
// /update or /reload syscall.Exec, and immediately unsets the env vars so spawned harnesses
// never inherit them.
func (m *Model) applyReloadEnv() {
	taskID := strings.TrimSpace(os.Getenv(EnvReloadTaskID))
	note := strings.TrimSpace(os.Getenv(EnvReloadNote))
	if taskID != "" {
		_ = os.Unsetenv(EnvReloadTaskID)
	}
	if note != "" {
		_ = os.Unsetenv(EnvReloadNote)
	}
	if taskID != "" && m.mgr != nil {
		if _, ok := m.mgr.Snapshot(taskID); ok {
			m.activeTaskID = taskID
			m.mode = modeChat
			m.scrollFromBottom = 0
		}
	}
	stopped, resuming := 0, 0
	if m.mgr != nil {
		stopped = m.mgr.InterruptedSessions()
		if m.mgr.OwnsJournal() { // a second TUI or a CLI sharing the database never wakes sessions
			resuming = m.mgr.PendingAutoResume()
		}
	}
	// Work a /reload paused is picked back up automatically on the first tick.
	m.autoResumePending = resuming > 0
	var parts []string
	if note != "" {
		parts = append(parts, note)
	}
	if resuming > 0 {
		parts = append(parts, "picking work back up in "+pluralize(resuming, "session", "sessions"))
	}
	if stopped > 0 {
		parts = append(parts, fmt.Sprintf("⏸ Restart stopped work in %s · /reload to pick it back up", pluralize(stopped, "session", "sessions")))
	}
	switch {
	case stopped > 0:
		m.setToastFor(strings.Join(parts, " · "), 8*time.Second)
	case len(parts) > 0:
		m.setToastFor(strings.Join(parts, " · "), 5*time.Second)
	}
}

// reloadResumeDoneMsg reports the automatic pickup of work a /reload (or crash) paused.
type reloadResumeDoneMsg struct {
	resumed int
	waiting int // transcript still being written: retried shortly
	err     error
}

// reloadResumeRetryMsg retries sessions whose pickup had to wait.
type reloadResumeRetryMsg struct{}

const (
	// reloadResumeRetryEvery paces retries while a session's transcript still looks written by
	// another process (after a crash, an orphaned harness may still be finishing up).
	reloadResumeRetryEvery = 2 * time.Second
	reloadResumeMaxRetries = 60 // ~2 minutes; after that the next start retries
)

// resumeAfterReloadCmd resumes, in the background, every session a /reload paused.
func (m *Model) resumeAfterReloadCmd() tea.Cmd {
	mgr := m.mgr
	return func() tea.Msg {
		n, waiting, err := mgr.ResumeAfterReload()
		return reloadResumeDoneMsg{resumed: n, waiting: waiting, err: err}
	}
}

func (m *Model) handleReloadResumeDone(msg reloadResumeDoneMsg) (tea.Model, tea.Cmd) {
	var retry tea.Cmd
	if msg.waiting > 0 && m.reloadResumeRetries < reloadResumeMaxRetries {
		m.reloadResumeRetries++
		retry = tea.Tick(reloadResumeRetryEvery, func(time.Time) tea.Msg { return reloadResumeRetryMsg{} })
	} else if msg.waiting > 0 && msg.err == nil {
		msg.err = fmt.Errorf("%s still look active in another process", pluralize(msg.waiting, "session", "sessions"))
	}
	m.applyReloadResumeToast(msg)
	return m, retry
}

func (m *Model) applyReloadResumeToast(msg reloadResumeDoneMsg) {
	switch {
	case msg.err != nil && msg.resumed == 0:
		m.setErrorToast("Couldn't pick paused work back up: " + msg.err.Error() + " · /reload to retry")
	case msg.err != nil:
		m.setToastFor(fmt.Sprintf("↻ Picked back up work in %s · some couldn't resume — /reload to retry", pluralize(msg.resumed, "session", "sessions")), 7*time.Second)
	case msg.resumed > 0:
		m.setToastFor(fmt.Sprintf("↻ Picked back up work in %s", pluralize(msg.resumed, "session", "sessions")), 5*time.Second)
	}
}

// prepareReload tells the manager the coming shutdown is a reload, so any work it
// interrupts — and anything an earlier quit or crash left stopped — is resumed automatically
// once dxh is back.
func (m *Model) prepareReload() {
	if m.local() != nil {
		m.local().SetResumeAfterRestart(true)
	}
}

func (m *Model) executeUpdateCommand(args string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(args)
	if len(fields) > 0 && strings.EqualFold(fields[0], "reload") {
		rest := strings.Join(fields[1:], " ")
		return m.executeReloadCommand(rest)
	}
	if len(fields) > 0 {
		switch h := core.Harness(strings.ToLower(fields[0])); h {
		case "dxh":
			fields = fields[1:]
		case core.HarnessCodex, core.HarnessClaude, core.HarnessAgy:
			if len(fields) > 1 {
				m.setToastFor(updateUsage, 4*time.Second)
				return m, nil
			}
			return m.prepareHarnessUpdate(h)
		}
	}

	var opts UpdateOptions
	for _, f := range fields {
		low := strings.ToLower(strings.TrimSpace(f))
		switch low {
		case "":
			continue
		case "check", "--check":
			opts.CheckOnly = true
		case "force", "--force", "-f":
			opts.Force = true
		default:
			if strings.HasPrefix(low, "-") || opts.TargetVersion != "" {
				m.setToastFor(updateUsage, 4*time.Second)
				return m, nil
			}
			opts.TargetVersion = strings.TrimSpace(f)
		}
	}

	if m.updating {
		m.setToast("Update already in progress…")
		return m, nil
	}
	if m.updateRunner == nil {
		m.setToast("Self-update is not configured in this build")
		return m, nil
	}

	switch {
	case opts.CheckOnly:
		m.setToastFor("Checking GitHub Releases for dxh updates…", 10*time.Second)
	case opts.TargetVersion != "":
		m.setToastFor(fmt.Sprintf("Downloading dxh %s…", opts.TargetVersion), 30*time.Second)
	default:
		m.setToastFor("Checking & downloading latest dxh release…", 30*time.Second)
	}

	return m, m.runUpdateCmd(opts)
}

func (m *Model) runUpdateCmd(opts UpdateOptions) tea.Cmd {
	m.updating = true
	runner := m.updateRunner
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		res, err := runner(ctx, opts)
		return selfUpdateDoneMsg{opts: opts, res: res, err: err}
	}
}

func autoUpdateDisabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("DXH_NO_AUTO_UPDATE")))
	return v != "" && v != "0" && v != "false" && v != "off" && v != "no"
}

func (m *Model) maybeAutoUpdate(now time.Time) tea.Cmd {
	if m.autoResumePending && m.mgr != nil && m.reloadReq == nil {
		m.autoResumePending = false
		return m.resumeAfterReloadCmd()
	}
	if m.reloadWhenIdle && m.reloadReq == nil {
		if len(m.busyReloadItems()) == 0 {
			_, cmd := m.performReload()
			return cmd
		}
		return nil
	}
	if m.updateRunner == nil || m.updating || m.selfExeChecking || m.reloadReq != nil || autoUpdateDisabled() {
		return nil
	}
	if m.autoReloadPending {
		if m.autoUpdateIdle() {
			_, cmd := m.performReload()
			return cmd
		}
		return nil
	}
	if m.pendingReloadPath != "" {
		return nil
	}
	due := !now.Before(m.nextAutoUpdate)
	if !m.updateNoticeDone && !now.Before(m.updateNoticeAt) {
		m.updateNoticeDone = true
		if !due && !m.autoUpdateReady {
			return m.runUpdateCmd(UpdateOptions{Automatic: true, CheckOnly: true, NoticeOnly: true})
		}
	}
	if !due && !m.autoUpdateReady {
		return nil
	}
	idle := m.autoUpdateIdle()
	if !due && !idle {
		return nil
	}
	m.nextAutoUpdate = now.Add(autoUpdateInterval)
	m.autoUpdateReady = false
	return m.runUpdateCmd(UpdateOptions{Automatic: true, CheckOnly: !idle})
}

func (m *Model) autoUpdateIdle() bool {
	if (m.mode != modeChat && m.mode != modeCatalog) ||
		m.onRemoteHost() || m.hostConnecting != "" ||
		len(m.hostSavedInput) > 0 || len(m.hostSavedAtts) > 0 || len(m.hostSavedComposers) > 0 ||
		len(m.hostDrafts) > 0 || len(m.hostDraftAtts) > 0 ||
		m.catalogImporting || m.catalogSearchMode || len(m.catalogFolderQuery) > 0 ||
		len(m.inputRunes) > 0 || len(m.attachments) > 0 || m.remoteRunning {
		return false
	}
	for taskID, composer := range m.sessionComposers {
		if taskID != m.activeTaskID && (len(composer.runes) > 0 || len(composer.attachments) > 0) {
			return false
		}
	}
	for _, run := range m.shellByTask {
		if run.Running {
			return false
		}
	}
	if len(m.termByTask) > 0 {
		return false
	}
	for _, question := range m.btwByTask {
		if question.Loading {
			return false
		}
	}
	return m.mgr == nil || m.mgr.ReloadBlockingSessions() == 0
}

// ongoingReloadItems lists all managed sessions / inline shells / /btw queries that
// would be paused or interrupted by an immediate /reload.
func (m *Model) ongoingReloadItems() []string {
	var out []string
	if m.mgr != nil {
		out = append(out, m.mgr.ReloadBlockingSessionNames()...)
	}
	for _, run := range m.shellByTask {
		if run.Running {
			out = append(out, "inline shell")
			break
		}
	}
	if len(m.termByTask) > 0 {
		out = append(out, "/term terminal")
	}
	for _, q := range m.btwByTask {
		if q.Loading {
			out = append(out, "/btw query")
			break
		}
	}
	return out
}

// busyReloadItems returns the ongoing work that would be interrupted by an immediate
// server/window restart: local ongoing items plus live server work when attached to a server.
func (m *Model) busyReloadItems() []string {
	out := m.ongoingReloadItems()
	if m.serverCtrl != nil && m.serverCtrl.Status != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		st, err := m.serverCtrl.Status(ctx)
		cancel()
		if err == nil && strings.TrimSpace(st.Work) != "" {
			if len(out) == 0 {
				out = m.activeServerSessionNames()
			}
			if len(out) == 0 {
				out = []string{strings.TrimSpace(st.Work)}
			}
		}
	}
	return out
}

func (m *Model) activeServerSessionNames() []string {
	if m.local() == nil {
		return nil
	}
	var out []string
	for _, s := range m.local().SortedSnapshots() {
		if s.Task.State == core.StateRunning || s.PendingInput != nil || len(s.QueuedPrompts) > 0 ||
			len(s.BgTasks) > 0 || s.RunningSubagents > 0 {
			name := strings.TrimSpace(s.Task.Name)
			if name == "" {
				name = s.Task.ID
			}
			out = append(out, fmt.Sprintf("%s (%s)", name, s.Task.ActiveHarness))
		}
	}
	return out
}

func (m *Model) performReload() (tea.Model, tea.Cmd) {
	return m.performReloadWithServer(false)
}

func (m *Model) performReloadWithServer(restartServerNow bool) (tea.Model, tea.Cmd) {
	taskID := ""
	if m.onRemoteHost() {
		taskID = m.hostReturnTaskID
	} else if m.mode == modeChat {
		taskID = m.activeTaskID
	}
	note := strings.TrimSpace(m.pendingReloadNote)
	if note == "" {
		note = "↻ Reloaded dxh"
		if m.pendingReloadVer != "" {
			note = fmt.Sprintf("✓ Updated to dxh v%s", strings.TrimPrefix(m.pendingReloadVer, "v"))
		}
	}
	m.pendingReloadNote = ""

	return m.startReload(&ReloadRequest{
		ExecutablePath:        m.pendingReloadPath,
		TaskID:                taskID,
		Note:                  note,
		RestartServerNow:      restartServerNow,
		RestartServerWhenIdle: !restartServerNow && (m.pendingReloadPath != "" || m.pendingReloadVer != ""),
	})
}

func (m *Model) executeReloadCommand(args string) (tea.Model, tea.Cmd) {
	if strings.TrimSpace(args) != "" {
		m.setToastFor("Usage: /reload", 4*time.Second)
		return m, nil
	}
	ongoing := m.busyReloadItems()
	if len(ongoing) > 0 && !m.reloadConfirmPending {
		m.reloadConfirmPending = true
		m.reloadConfirmItems = ongoing
		m.setToastFor(fmt.Sprintf("⚠ %s ongoing — restart server now? [y/w/n]", pluralize(len(ongoing), "session", "sessions")), 8*time.Second)
		return m, nil
	}
	return m.performReloadWithServer(len(ongoing) > 0)
}

func (m *Model) handleReloadConfirmKey(key string) (tea.Model, tea.Cmd, bool) {
	switch key {
	case "y", "Y", "enter":
		mdl, cmd := m.performReloadWithServer(true)
		return mdl, cmd, true
	case "w", "W":
		m.reloadConfirmPending = false
		m.reloadConfirmItems = nil
		m.reloadWhenIdle = true
		m.setToastFor("⏳ Will restart server & reload once ongoing sessions finish", 6*time.Second)
		if m.serverCtrl != nil && m.serverCtrl.Restart != nil {
			fn := m.serverCtrl.Restart
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = fn(ctx, false)
				return nil
			}, true
		}
		return m, nil, true
	case "n", "N", "esc":
		m.reloadConfirmPending = false
		m.reloadConfirmItems = nil
		if m.pendingReloadVer != "" {
			m.setToastFor(fmt.Sprintf("Kept running — server will restart as v%s when idle (/reload anytime)", strings.TrimPrefix(m.pendingReloadVer, "v")), 6*time.Second)
		} else {
			m.setToast("Reload cancelled")
		}
		return m, nil, true
	default:
		// Any other key dismisses the prompt cleanly and falls through so the user isn't trapped.
		m.reloadConfirmPending = false
		m.reloadConfirmItems = nil
		return m, nil, false
	}
}

func (m *Model) renderReloadConfirmBox(width int) []string {
	ongoing := m.reloadConfirmItems
	if len(ongoing) == 0 {
		ongoing = m.ongoingReloadItems()
	}
	if len(ongoing) == 0 {
		return nil
	}
	innerW := max(24, min(width-4, 78))
	var b strings.Builder
	title := fmt.Sprintf("▲ %s ongoing — restart server now? (pauses & resumes)", pluralize(len(ongoing), "session", "sessions"))
	if m.pendingReloadVer != "" {
		title = fmt.Sprintf("▲ Installed v%s · %s ongoing — restart server now?", strings.TrimPrefix(m.pendingReloadVer, "v"), pluralize(len(ongoing), "session", "sessions"))
	}
	b.WriteString(styleWarnBadge.Render(truncateDisplay(title, innerW)))
	b.WriteByte('\n')

	shown := ongoing
	extra := 0
	if len(shown) > 3 {
		extra = len(shown) - 3
		shown = shown[:3]
	}
	list := strings.Join(shown, " · ")
	if extra > 0 {
		list += fmt.Sprintf(" +%d more", extra)
	}
	b.WriteString(styleMuted.Render("  " + truncateDisplay(list, max(8, innerW-2))))
	b.WriteByte('\n')

	actions := styleKeyHint.Render("[y / Enter]") + " " + styleText.Render("Restart server now") +
		"   " + styleKeyHint.Render("[w]") + " " + styleText.Render("Wait until idle") +
		"   " + styleKeyHint.Render("[n / Esc]") + " " + styleMuted.Render("Cancel")
	b.WriteString(truncateDisplay(actions, innerW))

	box := styleInputBox.Width(innerW).Render(b.String())
	lines := strings.Split(box, "\n")
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	return lines
}

func (m *Model) handleSelfUpdateDone(msg selfUpdateDoneMsg) (tea.Model, tea.Cmd) {
	m.updating = false
	if m.catalogHostPicker {
		m.hostPicker.busyMsg = ""
	}
	if msg.err != nil {
		if !msg.opts.Automatic {
			if m.catalogHostPicker {
				m.hostPicker.errMsg = "Update failed: " + msg.err.Error()
			}
			m.setErrorToast("Update failed: " + msg.err.Error())
		}
		return m, nil
	}

	curVer := strings.TrimPrefix(strings.TrimSpace(msg.res.CurrentVersion), "v")
	latestVer := strings.TrimPrefix(strings.TrimSpace(msg.res.LatestVersion), "v")

	if msg.opts.CheckOnly {
		// Remember a newer release for the header badge, so it isn't only a passing toast
		// (automatic checks while you're busy — e.g. remote control on — were silent).
		if msg.res.UpToDate || latestVer == "" {
			m.updateAvailableVer = ""
		} else {
			m.updateAvailableVer = latestVer
		}
		if msg.opts.Automatic {
			if !msg.opts.NoticeOnly {
				m.autoUpdateReady = !msg.res.UpToDate && latestVer != ""
			}
			return m, nil
		}
		if msg.res.UpToDate {
			m.setToastFor(fmt.Sprintf("dxh v%s is up to date", curVer), 4*time.Second)
		} else {
			m.setToastFor(fmt.Sprintf("Update available: v%s → v%s · run /update to install & reload", curVer, latestVer), 6*time.Second)
		}
		return m, nil
	}

	if !msg.res.Updated {
		if !msg.opts.Automatic {
			note := fmt.Sprintf("dxh v%s is already up to date", curVer)
			if m.catalogHostPicker {
				m.hostPicker.notice = note
				m.hostPicker.errMsg = ""
			}
			m.setToastFor(note, 4*time.Second)
		}
		return m, nil
	}

	var deferReason string
	if msg.opts.Automatic {
		if !m.autoUpdateIdle() {
			deferReason = "Reloads when idle"
		}
	}
	m.autoUpdateReady = false
	m.updateAvailableVer = "" // installed: the header shows the pending reload instead
	m.autoReloadPending = msg.opts.Automatic && deferReason != ""
	if deferReason != "" {
		m.pendingReloadPath = msg.res.ExecutablePath
		m.pendingReloadVer = latestVer
		m.setToastFor(fmt.Sprintf("✓ Installed v%s · %s", latestVer, deferReason), 7*time.Second)
		return m, nil
	}

	taskID := ""
	if m.mode == modeChat {
		taskID = m.activeTaskID
	}
	note := fmt.Sprintf("✓ Updated dxh v%s → v%s", curVer, latestVer)
	if curVer == "" || curVer == latestVer {
		note = fmt.Sprintf("✓ Reinstalled dxh v%s", latestVer)
	}
	// When sessions are busy during a manual /update, ask whether to force-restart the
	// server now (pausing & auto-resuming ongoing turns) or wait until idle.
	if !msg.opts.Automatic {
		if ongoing := m.busyReloadItems(); len(ongoing) > 0 {
			m.pendingReloadPath = msg.res.ExecutablePath
			m.pendingReloadVer = latestVer
			m.pendingReloadNote = note
			m.reloadConfirmPending = true
			m.reloadConfirmItems = ongoing
			m.setToastFor(fmt.Sprintf("✓ Installed v%s · %s ongoing — restart server now? [y/w/n]", latestVer, pluralize(len(ongoing), "session", "sessions")), 8*time.Second)
			return m, nil
		}
	}
	return m.startReload(&ReloadRequest{
		ExecutablePath:        msg.res.ExecutablePath,
		TaskID:                taskID,
		Note:                  note,
		RestartServerWhenIdle: true,
	})
}

// selfExeCheckTicks is how often (in 120ms ticks, ~15s) dxh re-stats its own executable.
const selfExeCheckTicks = 125

type selfExeCheckedMsg struct {
	mod     time.Time
	version string // "" if the binary didn't change or its version couldn't be read
	changed bool
}

// WatchExecutable makes the TUI notice when its own binary is replaced on disk (e.g. /update
// installed while sessions were running, `dxh update` in another terminal, or a local
// rebuild), so the header can show that a /reload is needed to actually switch versions.
func (m *Model) WatchExecutable(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	m.selfExePath = path
	m.selfExeMod = st.ModTime()
	if m.selfExeVersion == nil {
		m.selfExeVersion = readBinaryVersion
	}
}

// readBinaryVersion runs `<path> --version` ("dxh v0.1.10") and returns "0.1.10".
func readBinaryVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) == 0 {
		return ""
	}
	return strings.TrimPrefix(fields[len(fields)-1], "v")
}

// maybeCheckSelfExe returns a background stat (+ version probe on change) every ~15s.
func (m *Model) maybeCheckSelfExe() tea.Cmd {
	if m.selfExePath == "" || m.selfExeChecking || m.updating {
		return nil
	}
	m.selfExeTicks++
	if m.selfExeTicks < selfExeCheckTicks {
		return nil
	}
	m.selfExeTicks = 0
	m.selfExeChecking = true
	path, lastMod, versionFn := m.selfExePath, m.selfExeMod, m.selfExeVersion
	return func() tea.Msg {
		st, err := os.Stat(path)
		if err != nil || st.ModTime().Equal(lastMod) {
			return selfExeCheckedMsg{mod: lastMod}
		}
		ver := ""
		if versionFn != nil {
			ver = versionFn(path)
		}
		return selfExeCheckedMsg{mod: st.ModTime(), version: ver, changed: true}
	}
}

func (m *Model) handleSelfExeChecked(msg selfExeCheckedMsg) {
	m.selfExeChecking = false
	if !msg.changed || m.updating {
		return
	}
	m.selfExeMod = msg.mod
	running := strings.TrimPrefix(strings.TrimSpace(core.Version), "v")
	next := strings.TrimPrefix(strings.TrimSpace(msg.version), "v")
	if next == "" {
		next = running // unreadable version: still a new build on disk
	}
	already := m.pendingReloadVer == next
	if !already {
		m.autoReloadPending = false
	}
	m.pendingReloadVer = next
	m.pendingReloadPath = m.selfExePath
	if already {
		return
	}
	if next != running && next != "" {
		m.setToastFor(fmt.Sprintf("dxh v%s installed on disk · /reload to switch from v%s", next, running), 6*time.Second)
	} else {
		m.setToastFor("New dxh build on disk · /reload to switch", 5*time.Second)
	}
}

// brandTitle renders "❯ DXH v0.1.9", plus the scoped folder (in standalone directory mode)
// and "→ v0.1.10 · /reload" while a newer binary is installed on disk.
func (m *Model) brandTitle() string {
	base := renderBrandTitle()
	if m.scopeDir != "" {
		base += " " + styleMuted.Render("· "+shortenPath(m.scopeDir))
	}
	if server, ok := m.upgradeWaiting(); ok {
		return base + " " + styleWarnBadge.Render("update waiting · server v"+strings.TrimPrefix(server, "v")+" moves to this one once idle")
	}
	if m.pendingReloadVer == "" {
		if m.updateAvailableVer != "" {
			return base + " " + styleWarnBadge.Render("↑ v"+m.updateAvailableVer+" available · /update")
		}
		return base
	}
	running := strings.TrimPrefix(strings.TrimSpace(core.Version), "v")
	next := strings.TrimPrefix(m.pendingReloadVer, "v")
	label := "→ v" + next
	if next == running {
		label = "new build"
	}
	if m.autoReloadPending {
		return base + " " + styleWarnBadge.Render(label+" · reloads when idle")
	}
	return base + " " + styleWarnBadge.Render(label+" · /reload")
}
