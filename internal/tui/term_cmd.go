package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/manager"
)

// /term gives a session a shell of its own: in its folder, kept running while you chat.
// It takes over the screen (as Ctrl+O does); Ctrl+] brings you back, /term returns to it.

type termDetachedMsg struct {
	taskID string
	err    error
}

type termExitedMsg struct {
	taskID string
	ls     *liveShell
}

func waitTermExit(taskID string, ls *liveShell) tea.Cmd {
	return func() tea.Msg {
		<-ls.done
		return termExitedMsg{taskID: taskID, ls: ls}
	}
}

func (m *Model) sessionTerm(taskID string) *liveShell {
	if m.termByTask == nil {
		return nil
	}
	return m.termByTask[taskID]
}

// openSessionTerm starts the session's terminal if needed and hands it the screen.
func (m *Model) openSessionTerm(snap manager.TaskSnapshot) tea.Cmd {
	if m.onRemoteHost() {
		m.setToast("/term opens a shell on this computer, not on @" + m.activeHost.Name + " — use /local or ← first")
		return nil
	}
	id := snap.Task.ID
	var cmds []tea.Cmd
	ls := m.sessionTerm(id)
	if ls == nil {
		var err error
		ls, err = startSessionTerm(snap.Task.Cwd, m.width, m.height)
		if err != nil {
			m.setErrorToast("Couldn't start a terminal: " + err.Error())
			return nil
		}
		if m.termByTask == nil {
			m.termByTask = map[string]*liveShell{}
		}
		m.termByTask[id] = ls
		cmds = append(cmds, waitTermExit(id, ls))
	}
	m.clearHover()
	cmds = append(cmds, tea.Exec(newTermAttach(ls), func(err error) tea.Msg {
		return termDetachedMsg{taskID: id, err: err}
	}))
	return tea.Batch(cmds...)
}

func (m *Model) handleTermDetached(msg termDetachedMsg) tea.Cmd {
	m.clearHover()
	switch ls := m.sessionTerm(msg.taskID); {
	case msg.err != nil:
		m.setErrorToast("Terminal: " + msg.err.Error())
	case ls == nil:
		m.setToast("Terminal closed")
	default:
		if _, done := ls.finished(); done {
			m.setToast("Terminal closed")
		} else {
			m.setToast("Terminal keeps running · /term to go back")
		}
	}
	// Bubble Tea restores the screen after a hand-over but not mouse tracking.
	return tea.EnableMouseAllMotion
}

func (m *Model) handleTermExited(msg termExitedMsg) {
	if m.sessionTerm(msg.taskID) != msg.ls {
		return
	}
	delete(m.termByTask, msg.taskID)
	if msg.taskID == m.activeTaskID && m.mode == modeChat {
		res, _ := msg.ls.finished()
		if res.ExitCode != 0 {
			m.setToast(fmt.Sprintf("Terminal closed (exit %d)", res.ExitCode))
		} else {
			m.setToast("Terminal closed")
		}
	}
}

// stopSessionTerm ends a session's terminal (the session was killed).
func (m *Model) stopSessionTerm(taskID string) {
	if ls := m.sessionTerm(taskID); ls != nil {
		ls.hangup()
		delete(m.termByTask, taskID)
	}
}

func (m *Model) stopAllSessionTerms() {
	for id, ls := range m.termByTask {
		ls.hangup()
		delete(m.termByTask, id)
	}
}

// renderTermDockRow is the terminal's line below the composer: that it runs, and the
// newest line it printed.
func renderTermDockRow(ls *liveShell, width int) string {
	head := "  " + styleRunBadge.Render("▸") + " " + styleText.Render("terminal")
	tail := styleDim.Render(" · /term")
	mid := ""
	if last := strings.TrimSpace(ls.term.LastLine()); last != "" {
		room := width - lipgloss.Width(head) - lipgloss.Width(tail) - 4
		if room >= 8 {
			mid = styleDim.Render(" · " + truncateDisplay(last, room))
		}
	}
	return head + mid + tail
}
