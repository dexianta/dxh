package tui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
)

type taskNotifyTrack struct {
	State       core.TaskState
	StartedAt   time.Time
	LastAlertAt time.Time
}

const (
	defaultNotifyMinRun   = 10 * time.Second
	notifyCooldownPerTask = 3 * time.Second
)

// checkTaskAlerts inspects managed task state transitions and fires a quiet desktop
// alert + terminal bell ONLY when dxh is unfocused and notifications are enabled. With several
// windows on one server, only the one last focused alerts (Backend.AlertsHere), so an event
// rings once.
// checkTaskAlerts inspects this computer's managed task state transitions (even while the
// window is viewing a remote host) and fires a quiet desktop alert + terminal bell when unfocused.
func (m *Model) checkTaskAlerts() {
	if m.local() == nil {
		return
	}
	if m.notifyTasks == nil {
		m.notifyTasks = make(map[string]taskNotifyTrack)
	}
	m.checkTaskAlertsOn(m.local(), m.notifyTasks, "")
}

// checkRemoteTaskAlerts inspects the active remote host's task transitions with its own tracker.
func (m *Model) checkRemoteTaskAlerts() {
	if !m.onRemoteHost() || m.mgr == nil {
		return
	}
	if m.remoteNotifyTasks == nil {
		m.remoteNotifyTasks = make(map[string]taskNotifyTrack)
	}
	m.checkTaskAlertsOn(m.mgr, m.remoteNotifyTasks, "@"+m.activeHost.Name+" ")
}

func (m *Model) checkTaskAlertsOn(b backend.Backend, tracks map[string]taskNotifyTrack, hostPrefix string) {
	minRun := m.notifyMinRun
	if minRun <= 0 {
		minRun = defaultNotifyMinRun
	}
	now := time.Now()
	snaps := b.SortedSnapshots()
	for _, s := range snaps {
		id := s.Task.ID
		if s.Supervises != "" {
			continue // the session it supervises speaks for it
		}
		curState := s.Task.State
		note := strings.TrimSpace(s.Task.AttentionNote)
		switch {
		case s.Supervision.NeedsYou() && curState == core.StateIdle:
			curState, note = core.StateNeedsInput, s.Supervision.Note
		case s.Supervision.Busy() && curState == core.StateIdle:
			curState = core.StateRunning // its turn is over, but not the work
		}
		tr, seen := tracks[id]

		if !seen {
			tr = taskNotifyTrack{State: curState}
			if curState == core.StateRunning {
				tr.StartedAt = now
			}
			tracks[id] = tr
			continue
		}

		prevState := tr.State
		if curState == prevState {
			continue
		}

		if curState == core.StateRunning {
			tr.StartedAt = now
			tr.State = curState
			tracks[id] = tr
			continue
		}

		var title, body string
		if !m.focused && m.notifyEnabled && now.Sub(tr.LastAlertAt) >= notifyCooldownPerTask {
			switch {
			case curState == core.StateNeedsInput:
				title = fmt.Sprintf("DXH · %s%s needs input", hostPrefix, s.Task.Name)
				body = note
				if body == "" {
					body = fmt.Sprintf("Waiting for approval or reply (%s)", s.Task.ActiveHarness)
				}
			case prevState == core.StateRunning && (curState == core.StateIdle || curState == core.StateError):
				if !tr.StartedAt.IsZero() && now.Sub(tr.StartedAt) >= minRun {
					if curState == core.StateError {
						title = fmt.Sprintf("DXH · %s%s hit an error", hostPrefix, s.Task.Name)
						body = strings.TrimSpace(s.LastActivity)
					} else {
						title = fmt.Sprintf("DXH · %s%s finished", hostPrefix, s.Task.Name)
						body = strings.TrimSpace(s.Summary)
						if body == "" {
							body = fmt.Sprintf("Ready in %s", s.Task.ActiveHarness)
						}
					}
				}
			}
		}

		tr.State = curState
		if title != "" && !m.local().AlertsHere() {
			title = "" // another window alerts for this one
		}
		if title != "" {
			tr.LastAlertAt = now
			hook := m.notifyHook
			if hook == nil {
				hook = sendDesktopNotification
			}
			hook(title, body)
		}
		tracks[id] = tr
	}
}

func sendDesktopNotification(title, body string) {
	// 1. Terminal bell (triggers tmux monitor-bell & terminal dock bounce when unfocused).
	if fi, err := os.Stdout.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
		_, _ = os.Stdout.WriteString("\a")
	}
	// 2. macOS native notification banner (async, best-effort, never blocks TUI).
	if runtime.GOOS == "darwin" {
		esc := func(s string) string {
			s = strings.ReplaceAll(s, `\`, `\\`)
			s = strings.ReplaceAll(s, `"`, `\"`)
			s = strings.ReplaceAll(s, "\n", " ")
			return s
		}
		script := fmt.Sprintf(`display notification "%s" with title "%s"`, esc(truncateDisplay(body, 140)), esc(truncateDisplay(title, 80)))
		go func() {
			_ = exec.Command("osascript", "-e", script).Run()
		}()
	}
}
