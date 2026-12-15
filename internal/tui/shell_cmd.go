package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dexianta/dxh/internal/manager"
)

const (
	shellCmdTimeout      = 60 * time.Second
	shellCmdMaxOutputCap = 128 * 1024
)

type shellRunResult struct {
	Output    string
	ExitCode  int
	Duration  time.Duration
	Truncated bool
	Err       error
}

type shellRunnerFunc func(ctx context.Context, cwd, command string) shellRunResult

type shellState struct {
	TaskID    string
	Command   string
	Cwd       string
	Output    string
	ExitCode  int
	Duration  time.Duration
	Truncated bool
	Err       string
	Running   bool
	Visible   bool
	Scroll    int
	Seq       int
	cancel    context.CancelFunc
}

type shellResultMsg struct {
	taskID string
	seq    int
	res    shellRunResult
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	rem := l.limit - l.buf.Len()
	if rem <= 0 {
		l.truncated = true
		return origLen, nil
	}
	if len(p) > rem {
		p = p[:rem]
		l.truncated = true
	}
	_, _ = l.buf.Write(p)
	return origLen, nil
}

func defaultShellRunner(ctx context.Context, cwd, command string) shellRunResult {
	shellPath := strings.TrimSpace(os.Getenv("SHELL"))
	if shellPath == "" {
		shellPath = "/bin/sh"
	}
	cmd := exec.CommandContext(ctx, shellPath, "-c", command)
	configureShellCmdProcessGroup(cmd)
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.WaitDelay = 2 * time.Second

	var out limitedBuffer
	out.limit = shellCmdMaxOutputCap
	cmd.Stdout = &out
	cmd.Stderr = &out

	start := time.Now()
	err := cmd.Run()
	dur := time.Since(start)

	exitCode := 0
	var runErr error
	if err != nil {
		var exitErr *exec.ExitError
		switch {
		case errors.Is(ctx.Err(), context.Canceled):
			exitCode = 130
			runErr = errors.New("cancelled")
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			exitCode = 124
			runErr = fmt.Errorf("timed out after %s", dur.Round(time.Second))
		case errors.As(err, &exitErr):
			exitCode = exitErr.ExitCode()
		default:
			exitCode = 1
			runErr = err
		}
	}

	return shellRunResult{
		Output:    cleanShellOutput(out.buf.String()),
		ExitCode:  exitCode,
		Duration:  dur,
		Truncated: out.truncated,
		Err:       runErr,
	}
}

func cleanShellOutput(raw string) string {
	s := ansi.Strip(raw)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimRight(s, "\n")
}

func (m *Model) activeShell() *shellState {
	if m.activeTaskID == "" || m.shellByTask == nil {
		return nil
	}
	return m.shellByTask[m.activeTaskID]
}

func (m *Model) cancelAllShellCmds() {
	for _, st := range m.shellByTask {
		if st != nil && st.cancel != nil {
			st.cancel()
			st.cancel = nil
		}
	}
}

func (m *Model) startShellCmd(snap manager.TaskSnapshot, rawCmd string) tea.Cmd {
	command := strings.TrimSpace(rawCmd)
	if command == "" {
		m.setToast("Type !<command> to run a shell command in this folder (e.g. !git status)")
		return nil
	}
	if m.shellByTask == nil {
		m.shellByTask = make(map[string]*shellState)
	}
	if prev := m.shellByTask[snap.Task.ID]; prev != nil && prev.cancel != nil {
		prev.cancel()
	}

	timeout := shellCmdTimeout
	if _, ok := m.harnessForUpdateRun(command); ok {
		timeout = harnessUpdateTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.shellSeq++
	seq := m.shellSeq
	st := &shellState{
		TaskID:  snap.Task.ID,
		Command: command,
		Cwd:     snap.Task.Cwd,
		Running: true,
		Visible: true,
		Seq:     seq,
		cancel:  cancel,
	}
	m.shellByTask[snap.Task.ID] = st

	runner := m.shellRunner
	if runner == nil {
		runner = defaultShellRunner
	}
	taskID := snap.Task.ID
	cwd := snap.Task.Cwd

	return func() tea.Msg {
		defer cancel()
		res := runner(ctx, cwd, command)
		return shellResultMsg{
			taskID: taskID,
			seq:    seq,
			res:    res,
		}
	}
}

func (m *Model) handleShellResult(msg shellResultMsg) {
	if m.shellByTask == nil {
		return
	}
	st := m.shellByTask[msg.taskID]
	if st == nil || st.Seq != msg.seq {
		return
	}
	st.Running = false
	st.cancel = nil
	st.Output = msg.res.Output
	st.ExitCode = msg.res.ExitCode
	st.Duration = msg.res.Duration
	st.Truncated = msg.res.Truncated
	if msg.res.Err != nil {
		st.Err = msg.res.Err.Error()
	} else {
		st.Err = ""
	}
	st.Scroll = 0
}

func renderShellBox(st *shellState, width, maxBodyLines int, spin string) []string {
	if st == nil || !st.Visible {
		return nil
	}
	boxW := max(14, width-2)
	innerW := max(10, boxW-2)
	if maxBodyLines < 2 {
		maxBodyLines = 2
	}

	var bodyLines []string
	var scrollable bool
	var scrollNote string

	switch {
	case st.Running:
		bodyLines = []string{styleMuted.Render(truncateDisplay(
			fmt.Sprintf("%s Running in %s…", spin, shortShellDir(st.Cwd)), innerW,
		))}
	case st.Err != "" && st.Output == "":
		for _, ln := range wrapPlain("✗ "+st.Err, innerW) {
			bodyLines = append(bodyLines, styleError.Render(ln))
		}
	default:
		out := st.Output
		if out == "" {
			bodyLines = []string{styleDim.Render("(no output)")}
		} else {
			rawLines := strings.Split(out, "\n")
			wrapped := make([]string, 0, len(rawLines))
			for _, rl := range rawLines {
				if rl == "" {
					wrapped = append(wrapped, "")
					continue
				}
				for _, wl := range wrapPlain(rl, innerW) {
					wrapped = append(wrapped, styleCodeText.Render(wl))
				}
			}
			if st.Truncated {
				wrapped = append(wrapped, styleWarnBadge.Render("… output truncated at 128 KiB"))
			}
			if st.Err != "" {
				wrapped = append(wrapped, styleError.Render("✗ "+st.Err))
			}
			total := len(wrapped)
			if total > maxBodyLines {
				scrollable = true
				maxScroll := total - maxBodyLines
				if st.Scroll < 0 {
					st.Scroll = 0
				}
				if st.Scroll > maxScroll {
					st.Scroll = maxScroll
				}
				end := min(total, st.Scroll+maxBodyLines)
				bodyLines = wrapped[st.Scroll:end]
				scrollNote = fmt.Sprintf("lines %d–%d/%d · Ctrl+↑/↓ or wheel", st.Scroll+1, end, total)
			} else {
				st.Scroll = 0
				bodyLines = wrapped
			}
		}
	}

	dirLabel := shortShellDir(st.Cwd)
	titleLeft := styleWarnBadge.Render("$ !") + styleBold.Render(truncateDisplay(st.Command, max(8, innerW/2)))
	if dirLabel != "" && innerW >= 54 {
		titleLeft += styleDim.Render(" · " + dirLabel)
	}

	var titleHint string
	if st.Running {
		titleHint = styleRunBadge.Render(spin+" running") + styleDim.Render(" · Esc cancel")
	} else {
		var codeBadge string
		if st.ExitCode == 0 && st.Err == "" {
			codeBadge = styleToolOK.Render("✓ 0")
		} else {
			codeBadge = styleErrBadge.Render(fmt.Sprintf("✗ %d", st.ExitCode))
		}
		durStr := formatShellDuration(st.Duration)
		if scrollable {
			titleHint = codeBadge + styleDim.Render(" · "+durStr+" · Esc · /copy !")
		} else {
			titleHint = codeBadge + styleDim.Render(" · "+durStr+" · Esc dismiss · /copy !")
		}
	}

	headerRow := titleLeft
	if gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleHint); gap >= 2 {
		headerRow = titleLeft + strings.Repeat(" ", gap) + titleHint
	} else if shortHint := styleDim.Render("Esc close"); innerW-lipgloss.Width(titleLeft)-lipgloss.Width(shortHint) >= 2 {
		gap2 := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(shortHint)
		headerRow = titleLeft + strings.Repeat(" ", gap2) + shortHint
	}

	rows := make([]string, 0, len(bodyLines)+3)
	rows = append(rows, headerRow)
	rows = append(rows, styleDivider.Render(strings.Repeat("─", innerW)))
	rows = append(rows, bodyLines...)
	if scrollNote != "" {
		rows = append(rows, styleDim.Render(truncateDisplay(scrollNote, innerW)))
	}

	box := styleInputBox.Width(boxW).Render(strings.Join(rows, "\n"))
	return strings.Split(box, "\n")
}

func shortShellDir(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	return filepath.Base(cwd)
}

func formatShellDuration(d time.Duration) string {
	if d < time.Millisecond {
		return "<1ms"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}
