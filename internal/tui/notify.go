package tui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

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
func (m *Model) checkTaskAlerts() {
	if m.mgr == nil {
		return
	}
	if m.notifyTasks == nil {
		m.notifyTasks = make(map[string]taskNotifyTrack)
	}
	minRun := m.notifyMinRun
	if minRun <= 0 {
		minRun = defaultNotifyMinRun
	}
	now := time.Now()
	snaps := m.mgr.SortedSnapshots()
	for _, s := range snaps {
		id := s.Task.ID
		curState := s.Task.State
		tr, seen := m.notifyTasks[id]

		if !seen {
			tr = taskNotifyTrack{State: curState}
			if curState == core.StateRunning {
				tr.StartedAt = now
			}
			m.notifyTasks[id] = tr
			continue
		}

		prevState := tr.State
		if curState == prevState {
			continue
		}

		if curState == core.StateRunning {
			tr.StartedAt = now
			tr.State = curState
			m.notifyTasks[id] = tr
			continue
		}

		var title, body string
		if !m.focused && m.notifyEnabled && now.Sub(tr.LastAlertAt) >= notifyCooldownPerTask {
			switch {
			case curState == core.StateNeedsInput:
				title = fmt.Sprintf("DXH · %s needs input", s.Task.Name)
				body = strings.TrimSpace(s.Task.AttentionNote)
				if body == "" {
					body = fmt.Sprintf("Waiting for approval or reply (%s)", s.Task.ActiveHarness)
				}
			case prevState == core.StateRunning && (curState == core.StateIdle || curState == core.StateError):
				if !tr.StartedAt.IsZero() && now.Sub(tr.StartedAt) >= minRun {
					if curState == core.StateError {
						title = fmt.Sprintf("DXH · %s hit an error", s.Task.Name)
						body = strings.TrimSpace(s.LastActivity)
					} else {
						title = fmt.Sprintf("DXH · %s finished", s.Task.Name)
						body = strings.TrimSpace(s.Summary)
						if body == "" {
							body = fmt.Sprintf("Ready in %s", s.Task.ActiveHarness)
						}
					}
				}
			}
		}

		tr.State = curState
		if title != "" && !m.mgr.AlertsHere() {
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
		m.notifyTasks[id] = tr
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
