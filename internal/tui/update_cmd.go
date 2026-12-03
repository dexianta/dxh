package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	// EnvReloadTaskID carries the active chat session ID across an in-place syscall.Exec reload.
	EnvReloadTaskID = "DXH_RELOAD_TASK_ID"
	// EnvReloadNote carries a post-reload toast banner across an in-place syscall.Exec reload.
	EnvReloadNote = "DXH_RELOAD_NOTE"
)

// UpdateOptions controls an in-TUI self-update invocation (/update).
type UpdateOptions struct {
	CheckOnly     bool
	Force         bool
	TargetVersion string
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

// SetUpdateRunner injects the self-update implementation used by /update.
func (m *Model) SetUpdateRunner(fn UpdateRunner) {
	m.updateRunner = fn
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
	if note != "" {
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

	m.updating = true
	switch {
	case opts.CheckOnly:
		m.setToastFor("Checking GitHub Releases for dxh updates…", 10*time.Second)
	case opts.TargetVersion != "":
		m.setToastFor(fmt.Sprintf("Downloading dxh %s…", opts.TargetVersion), 30*time.Second)
	default:
		m.setToastFor("Checking & downloading latest dxh release…", 30*time.Second)
	}

	runner := m.updateRunner
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		res, err := runner(ctx, opts)
		return selfUpdateDoneMsg{opts: opts, res: res, err: err}
	}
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

	if m.mgr != nil {
		_, running, _ := m.mgr.Counts()
		if running > 0 && !force {
			m.setToastFor(fmt.Sprintf("%d session(s) running — run /reload force to restart anyway", running), 5*time.Second)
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
		m.setToastFor("Update failed: "+msg.err.Error(), 6*time.Second)
		return m, nil
	}

	curVer := strings.TrimPrefix(strings.TrimSpace(msg.res.CurrentVersion), "v")
	latestVer := strings.TrimPrefix(strings.TrimSpace(msg.res.LatestVersion), "v")

	if msg.opts.CheckOnly {
		if msg.res.UpToDate {
			m.setToastFor(fmt.Sprintf("dxh v%s is up to date", curVer), 4*time.Second)
		} else {
			m.setToastFor(fmt.Sprintf("Update available: v%s → v%s · run /update to install & reload", curVer, latestVer), 6*time.Second)
		}
		return m, nil
	}

	if !msg.res.Updated {
		m.setToastFor(fmt.Sprintf("dxh v%s is already up to date", curVer), 4*time.Second)
		return m, nil
	}

	if m.mgr != nil {
		_, running, _ := m.mgr.Counts()
		if running > 0 && !msg.opts.Force {
			m.pendingReloadPath = msg.res.ExecutablePath
			m.pendingReloadVer = latestVer
			m.setToastFor(fmt.Sprintf("✓ Installed v%s — %d session(s) running · run /reload when idle (or /reload force)", latestVer, running), 7*time.Second)
			return m, nil
		}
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
