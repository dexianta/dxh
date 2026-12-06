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

	autoUpdateInterval = time.Hour
)

// UpdateOptions controls an in-TUI self-update invocation (/update).
type UpdateOptions struct {
	CheckOnly     bool
	Force         bool
	TargetVersion string
	Automatic     bool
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
	ExecutablePath string
	TaskID         string
	Note           string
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
}

// ReloadRequest returns the pending in-place reload request after tea.Program exits, if any.
func (m *Model) ReloadRequest() *ReloadRequest {
	return m.reloadReq
}

func (m *Model) setToastFor(msg string, d time.Duration) {
	m.toast = msg
	m.toastUntil = time.Now().Add(d)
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
	stopped := 0
	if m.mgr != nil {
		stopped = m.mgr.InterruptedSessions()
	}
	if stopped > 0 {
		hint := fmt.Sprintf("⏸ Restart stopped work in %s · open it and run /resume-bg", pluralize(stopped, "session", "sessions"))
		if note != "" {
			hint = note + " · " + hint
		}
		m.setToastFor(hint, 8*time.Second)
	} else if note != "" {
		m.setToastFor(note, 5*time.Second)
	}
}

func (m *Model) executeUpdateCommand(args string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(args)
	if len(fields) > 0 && strings.EqualFold(fields[0], "reload") {
		rest := strings.Join(fields[1:], " ")
		return m.executeReloadCommand(rest)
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
				m.setToastFor("Usage: /update [check|vX.Y.Z|force|reload]", 4*time.Second)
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

func (m *Model) maybeAutoUpdate(now time.Time) tea.Cmd {
	if m.updateRunner == nil || m.updating || m.selfExeChecking || m.reloadReq != nil {
		return nil
	}
	if m.autoReloadPending {
		if m.autoUpdateIdle() {
			_, cmd := m.executeReloadCommand("")
			return cmd
		}
		return nil
	}
	if m.pendingReloadPath != "" {
		return nil
	}
	due := !now.Before(m.nextAutoUpdate)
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
		m.catalogImporting || m.catalogSearchMode || len(m.catalogFolderQuery) > 0 ||
		len(m.inputRunes) > 0 || len(m.attachments) > 0 || m.remoteAgent != nil {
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
	for _, question := range m.btwByTask {
		if question.Loading {
			return false
		}
	}
	return m.mgr == nil || m.mgr.ReloadBlockingSessions() == 0
}

func (m *Model) executeReloadCommand(args string) (tea.Model, tea.Cmd) {
	force := false
	for _, f := range strings.Fields(args) {
		switch strings.ToLower(strings.TrimSpace(f)) {
		case "force", "--force", "-f":
			force = true
		default:
			m.setToastFor("Usage: /reload [force]", 4*time.Second)
			return m, nil
		}
	}

	if m.mgr != nil && !force {
		if blocked := m.mgr.ReloadBlockingSessions(); blocked > 0 {
			m.setToastFor(fmt.Sprintf("Reload would interrupt %d dxh-managed session(s) · /reload force to proceed", blocked), 6*time.Second)
			return m, nil
		}
	}

	taskID := ""
	if m.mode == modeChat {
		taskID = m.activeTaskID
	}
	note := "↻ Reloaded dxh"
	if m.pendingReloadVer != "" {
		note = fmt.Sprintf("✓ Updated to dxh v%s", strings.TrimPrefix(m.pendingReloadVer, "v"))
	}

	m.reloadReq = &ReloadRequest{
		ExecutablePath: m.pendingReloadPath,
		TaskID:         taskID,
		Note:           note,
	}
	return m, tea.Quit
}

func (m *Model) handleSelfUpdateDone(msg selfUpdateDoneMsg) (tea.Model, tea.Cmd) {
	m.updating = false
	if msg.err != nil {
		if !msg.opts.Automatic {
			m.setToastFor("Update failed: "+msg.err.Error(), 6*time.Second)
		}
		return m, nil
	}

	curVer := strings.TrimPrefix(strings.TrimSpace(msg.res.CurrentVersion), "v")
	latestVer := strings.TrimPrefix(strings.TrimSpace(msg.res.LatestVersion), "v")

	if msg.opts.CheckOnly {
		if msg.opts.Automatic {
			m.autoUpdateReady = !msg.res.UpToDate && latestVer != ""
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
			m.setToastFor(fmt.Sprintf("dxh v%s is already up to date", curVer), 4*time.Second)
		}
		return m, nil
	}

	var deferReason string
	if msg.opts.Automatic {
		if !m.autoUpdateIdle() {
			deferReason = "Reloads when idle"
		}
	} else if m.mgr != nil && !msg.opts.Force {
		if blocked := m.mgr.ReloadBlockingSessions(); blocked > 0 {
			deferReason = fmt.Sprintf("Reload would interrupt %d dxh-managed session(s)", blocked)
		}
	}
	m.autoUpdateReady = false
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
	m.reloadReq = &ReloadRequest{
		ExecutablePath: msg.res.ExecutablePath,
		TaskID:         taskID,
		Note:           note,
	}
	return m, tea.Quit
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

// brandTitle renders "◈ DXH v0.1.9", plus "→ v0.1.10 · /reload" while a newer binary is
// installed on disk but this process still runs the old one.
func (m *Model) brandTitle() string {
	base := renderBrandTitle()
	if m.pendingReloadVer == "" {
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

// SetStartupNotice shows msg as a toast when the TUI opens (e.g. bridge fallback warnings).
func (m *Model) SetStartupNotice(msg string) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	m.toast = msg
	m.toastUntil = time.Now().Add(10 * time.Second)
}
