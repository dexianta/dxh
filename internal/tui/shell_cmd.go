package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/manager"
)

type shellRunResult struct {
	Output    string
	ExitCode  int
	Duration  time.Duration
	Truncated bool
	Err       error
}

// shellRunnerFunc runs a !cmd to completion without a terminal. Tests inject one; the app
// runs commands live on a PTY instead (startLiveShell).
type shellRunnerFunc func(ctx context.Context, cwd, command string) shellRunResult

// shellState is the !cmd card of one session.
type shellState struct {
	TaskID    string
	Command   string
	Cwd       string
	Output    string // plain output once it finished (/copy !)
	ExitCode  int
	Duration  time.Duration
	Truncated bool
	Err       string
	Running   bool
	Visible   bool
	// Focused: your keys go to the program, as in a terminal. A new command starts focused.
	Focused bool
	// ScrollBack is how many lines the card is scrolled up from the newest output.
	ScrollBack int
	Seq        int
	// midLine: you typed into the program since your last Enter. If it exits then, the
	// card keeps your keys (until Esc/Enter) so half a password can't spill into the composer.
	midLine bool
	term    *shellTerm
	live    *liveShell
	cancel  func()
}

type shellResultMsg struct {
	taskID string
	seq    int
	res    shellRunResult
}

// shellOutputMsg: a live command printed something; redraw and keep listening.
type shellOutputMsg struct {
	taskID string
	seq    int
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

// shellBodyRows is the card's output height, which is also the program's terminal height.
func (m *Model) shellBodyRows() int {
	return min(14, max(3, m.height/3))
}

func (m *Model) shellTermSize() (cols, rows int) {
	return max(20, m.chatPaneWidth()-4), m.shellBodyRows()
}

// resizeShells follows the window size, so programs wrap and redraw for the card.
func (m *Model) resizeShells() {
	cols, rows := m.shellTermSize()
	for _, st := range m.shellByTask {
		if st != nil && st.live != nil && st.Running {
			st.live.resize(cols, rows)
		}
	}
}

func (m *Model) startShellCmd(snap manager.TaskSnapshot, rawCmd string) tea.Cmd {
	command := strings.TrimSpace(rawCmd)
	if m.shellByTask == nil {
		m.shellByTask = make(map[string]*shellState)
	}
	prev := m.shellByTask[snap.Task.ID]
	if command == "" {
		// A bare `!` goes back to the running command (or shows the last one again).
		if prev != nil && (prev.Running || prev.Output != "" || prev.Err != "") {
			prev.Visible = true
			prev.Focused = prev.Running
			m.lastBelowCard = "shell"
			return nil
		}
		m.setToast("Type !<command> to run a shell command in this folder (e.g. !git status)")
		return nil
	}
	if prev != nil && prev.cancel != nil {
		prev.cancel()
	}

	m.shellSeq++
	seq := m.shellSeq
	taskID, cwd := snap.Task.ID, snap.Task.Cwd
	cols, rows := m.shellTermSize()
	st := &shellState{
		TaskID:  taskID,
		Command: command,
		Cwd:     cwd,
		Running: true,
		Visible: true,
		Focused: true,
		Seq:     seq,
	}
	m.shellByTask[taskID] = st
	m.lastBelowCard = "shell"

	if runner := m.shellRunner; runner != nil {
		ctx, cancel := context.WithCancel(context.Background())
		st.cancel = cancel
		st.term = newShellTerm(cols, rows)
		return func() tea.Msg {
			defer cancel()
			return shellResultMsg{taskID: taskID, seq: seq, res: runner(ctx, cwd, command)}
		}
	}

	ls, err := startLiveShell(cwd, command, cols, rows)
	if err != nil {
		st.Running, st.Focused = false, false
		st.ExitCode = -1
		st.Err = err.Error()
		st.term = newShellTerm(cols, rows)
		return nil
	}
	st.live, st.term, st.cancel = ls, ls.term, ls.stop
	return waitShellEvent(taskID, seq, ls)
}

// waitShellEvent waits for the live command to print or exit. Output is coalesced to
// about 30 redraws a second however fast the program writes.
func waitShellEvent(taskID string, seq int, ls *liveShell) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-ls.done:
			res, _ := ls.finished()
			return shellResultMsg{taskID: taskID, seq: seq, res: res}
		case <-ls.notify:
			select {
			case <-ls.done:
			case <-time.After(30 * time.Millisecond):
			}
			return shellOutputMsg{taskID: taskID, seq: seq}
		}
	}
}

func (m *Model) handleShellOutput(msg shellOutputMsg) tea.Cmd {
	st := m.shellByTask[msg.taskID]
	if st == nil || st.Seq != msg.seq || st.live == nil || !st.Running {
		return nil
	}
	return waitShellEvent(msg.taskID, msg.seq, st.live)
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
	if st.live == nil {
		// One-shot runner: show its plain output the same way.
		cols, rows := m.shellTermSize()
		st.term = newShellTerm(cols, rows)
		st.term.Write([]byte(strings.ReplaceAll(msg.res.Output, "\n", "\r\n")))
	}
	if !st.midLine {
		st.Focused = false
	}
	st.ScrollBack = 0
}

// shellHasKeys reports whether keys go to the !cmd card: it has focus and is the card
// drawn below the composer.
func (m *Model) shellHasKeys() bool {
	st := m.activeShell()
	return m.mode == modeChat && st != nil && st.Visible && st.Focused && m.belowCardShown == "shell"
}

// shellKey handles a key while the !cmd card has focus: everything goes to the program
// except Esc (back to the chat), Ctrl+↑/↓ (scroll) and Ctrl+Z (would freeze it).
func (m *Model) shellKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	if !m.shellHasKeys() {
		return false, nil
	}
	st := m.activeShell()
	key := msg.String()
	switch key {
	case "ctrl+up":
		st.ScrollBack += 3
		return true, nil
	case "ctrl+down":
		st.ScrollBack = max(0, st.ScrollBack-3)
		return true, nil
	}
	if !st.Running {
		switch key {
		case "esc", "enter":
			st.Focused, st.midLine = false, false
		default:
			m.setToast("The command finished · Esc or Enter to go back to the chat")
		}
		return true, nil
	}
	switch key {
	case "esc":
		st.Focused = false
		return true, nil
	case "ctrl+z":
		m.setToast("Ctrl+Z would freeze it here (there's no job control) · Ctrl+C stops it")
		return true, nil
	}
	if st.live == nil {
		return true, nil
	}
	appCursor, paste := st.live.term.Modes()
	b := shellKeyBytes(msg, appCursor, paste)
	if len(b) == 0 {
		return true, nil
	}
	if !st.live.send(b) {
		m.setToast("The command isn't reading input right now")
		return true, nil
	}
	switch msg.Type {
	case tea.KeyEnter, tea.KeyCtrlC, tea.KeyCtrlD, tea.KeyCtrlU:
		st.midLine = false
	case tea.KeyRunes, tea.KeySpace, tea.KeyBackspace:
		// Only a program reading whole lines leaves typed keys waiting for Enter.
		st.midLine = st.live.lineBuffered()
	}
	st.ScrollBack = 0
	return true, nil
}

// shellKeyBytes is what a terminal would send the program for a key.
func shellKeyBytes(msg tea.KeyMsg, appCursor, bracketedPaste bool) []byte {
	var b []byte
	switch msg.Type {
	case tea.KeyRunes:
		s := string(msg.Runes)
		if msg.Paste {
			if bracketedPaste {
				s = "\x1b[200~" + s + "\x1b[201~"
			}
			return []byte(s)
		}
		b = []byte(s)
	case tea.KeySpace:
		b = []byte{' '}
	case tea.KeyUp, tea.KeyDown, tea.KeyRight, tea.KeyLeft:
		c := map[tea.KeyType]byte{tea.KeyUp: 'A', tea.KeyDown: 'B', tea.KeyRight: 'C', tea.KeyLeft: 'D'}[msg.Type]
		if appCursor {
			b = []byte{0x1b, 'O', c}
		} else {
			b = []byte{0x1b, '[', c}
		}
	case tea.KeyShiftTab:
		b = []byte("\x1b[Z")
	case tea.KeyHome:
		b = []byte("\x1b[H")
	case tea.KeyEnd:
		b = []byte("\x1b[F")
	case tea.KeyPgUp:
		b = []byte("\x1b[5~")
	case tea.KeyPgDown:
		b = []byte("\x1b[6~")
	case tea.KeyDelete:
		b = []byte("\x1b[3~")
	case tea.KeyInsert:
		b = []byte("\x1b[2~")
	case tea.KeyCtrlLeft:
		b = []byte("\x1b[1;5D")
	case tea.KeyCtrlRight:
		b = []byte("\x1b[1;5C")
	default:
		// Control keys are their ASCII codes: Enter \r, Tab \t, Backspace DEL, Ctrl+C ETX…
		if msg.Type >= 0 && (msg.Type < 0x20 || msg.Type == 0x7f) {
			b = []byte{byte(msg.Type)}
		}
	}
	if msg.Alt && len(b) > 0 {
		b = append([]byte{0x1b}, b...)
	}
	return b
}

// focusShellCard gives the running !cmd the keyboard (a click on its card).
func (m *Model) focusShellCard() bool {
	st := m.activeShell()
	if st == nil || !st.Visible || !st.Running {
		return false
	}
	st.Focused = true
	return true
}

// dismissShellCard is Esc on an unfocused card: stop a running command, put it away.
func (m *Model) dismissShellCard() {
	st := m.activeShell()
	if st == nil {
		return
	}
	if st.Running && st.cancel != nil {
		st.cancel()
		m.setToast("Stopped !" + truncateDisplay(st.Command, 40))
	}
	st.Visible, st.Focused, st.midLine = false, false, false
}

// renderShellCard draws the !cmd card below the composer: a title row, then the output,
// with no frame around it.
func renderShellCard(st *shellState, width, maxBodyLines int, spin string) []string {
	if st == nil || !st.Visible {
		return nil
	}
	headW := max(10, width-2)
	bodyW := max(8, width-4)
	maxBodyLines = max(1, maxBodyLines)

	var body []string
	view := shellTermView{CursorRow: -1}
	if st.term != nil {
		view = st.term.View(bodyW, maxBodyLines, &st.ScrollBack, st.Focused && st.Running)
		body = view.Rows
	}
	empty := true
	for _, r := range body {
		if strings.TrimSpace(r) != "" {
			empty = false
			break
		}
	}
	switch {
	case empty && st.Running && view.CursorRow < 0:
		body = []string{styleDim.Render(spin + " running in " + shortShellDir(st.Cwd) + "…")}
	case empty && !st.Running && st.Err != "" && st.ExitCode != 130:
		body = nil
		for _, ln := range wrapPlain("✗ "+st.Err, bodyW) {
			body = append(body, styleError.Render(ln))
		}
	case empty && !st.Running:
		body = []string{styleDim.Render("(no output)")}
	}
	if !st.Running && st.Truncated && view.Hidden == 0 && len(body) < maxBodyLines {
		body = append(body, styleDim.Render(fmt.Sprintf("… only the last %d lines are kept", shellTermMaxLines)))
	}

	cmdW := max(8, headW/2)
	left := styleWarnBadge.Render("$") + " " + styleBold.Render(truncateDisplay(st.Command, cmdW))
	if dir := shortShellDir(st.Cwd); dir != "" && headW >= 54 {
		left += styleDim.Render(" · " + dir)
	}
	scroll := ""
	if view.Hidden > 0 {
		scroll = fmt.Sprintf("↓ %d newer · Ctrl+↓", view.Hidden)
	} else if view.Total > maxBodyLines {
		scroll = "Ctrl+↑ scroll"
	}
	var hints []string
	switch {
	case st.Running && st.Focused:
		hints = []string{
			joinHint(styleRunBadge.Render(spin)+styleDim.Render(" Ctrl+C stop · Esc back to chat"), scroll),
			styleRunBadge.Render(spin) + styleDim.Render(" Ctrl+C stop · Esc back to chat"),
			styleRunBadge.Render(spin) + styleDim.Render(" Esc chat"),
		}
	case st.Running:
		hints = []string{
			joinHint(styleRunBadge.Render(spin+" running")+styleDim.Render(" · ! ⏎ to type · Esc stop"), scroll),
			styleRunBadge.Render(spin+" running") + styleDim.Render(" · ! ⏎ to type · Esc stop"),
			styleRunBadge.Render(spin) + styleDim.Render(" Esc stop"),
		}
	default:
		var code string
		switch {
		case st.ExitCode == 130 && st.Err != "":
			code = styleErrBadge.Render("✗ stopped")
		case st.ExitCode == 0 && st.Err == "":
			code = styleToolOK.Render("✓ 0")
		default:
			code = styleErrBadge.Render(fmt.Sprintf("✗ %d", st.ExitCode))
		}
		dur := styleDim.Render(" · " + formatShellDuration(st.Duration))
		if st.Focused {
			hints = []string{code + dur + styleDim.Render(" · Esc back to chat"), code + styleDim.Render(" · Esc")}
		} else {
			hints = []string{
				joinHint(code+dur+styleDim.Render(" · Esc dismiss · /copy !"), scroll),
				code + dur + styleDim.Render(" · Esc dismiss · /copy !"),
				code + styleDim.Render(" · Esc"),
			}
		}
	}
	out := make([]string, 0, len(body)+1)
	out = append(out, " "+cardHeaderRow(left, hints, headW))
	for _, r := range body {
		out = append(out, "   "+r)
	}
	return out
}

func joinHint(hint, extra string) string {
	if extra == "" {
		return hint
	}
	return hint + styleDim.Render(" · "+extra)
}

// cardHeaderRow puts title on the left and the first hint that fits on the right.
func cardHeaderRow(title string, hints []string, width int) string {
	if lipgloss.Width(title) > width {
		return truncateDisplay(title, width)
	}
	for _, h := range hints {
		if gap := width - lipgloss.Width(title) - lipgloss.Width(h); gap >= 2 {
			return title + strings.Repeat(" ", gap) + h
		}
	}
	return title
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
