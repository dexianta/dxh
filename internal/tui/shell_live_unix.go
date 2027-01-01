//go:build unix

package tui

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// liveShell is a !cmd running on its own pseudo-terminal, so prompts (sudo's password,
// y/n questions, `read`) work: you type into the card and the program gets real terminal
// input. Output streams into a shellTerm the card draws.
type liveShell struct {
	term    *shellTerm
	ptmx    *os.File
	fd      int
	cmd     *exec.Cmd
	started time.Time

	notify chan struct{} // output arrived (coalesced)
	done   chan struct{} // closed once the process exited and its output drained
	input  chan []byte

	mu        sync.Mutex
	result    shellRunResult
	cancelled bool
	reaped    bool
	closed    bool

	// While /term has the screen, output also goes straight to the real terminal.
	teeMu sync.Mutex
	tee   io.Writer
}

// liveSpec says what to run on a new PTY.
type liveSpec struct {
	cwd        string
	args       []string
	env        []string
	cols, rows int
	preamble   string // drawn before the program's own output
}

func userShell() string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	return "/bin/sh"
}

// startLiveShell runs command with $SHELL -c in cwd on a new PTY of cols×rows.
func startLiveShell(cwd, command string, cols, rows int) (*liveShell, error) {
	return startLive(liveSpec{cwd: cwd, args: []string{userShell(), "-c", command}, env: liveShellEnv(os.Environ()), cols: cols, rows: rows})
}

// startSessionTerm starts the /term shell of a session: your login shell in its folder,
// with your environment as it is (pagers and all — it has the whole screen).
func startSessionTerm(cwd string, cols, rows int) (*liveShell, error) {
	env := os.Environ()
	if os.Getenv("TERM") == "" || os.Getenv("TERM") == "dumb" {
		env = append(env, "TERM=xterm-256color")
	}
	return startLive(liveSpec{
		cwd: cwd, args: []string{userShell(), "-l"}, env: env, cols: cols, rows: rows,
		preamble: "\x1b[2m── terminal for this session · Ctrl+] back to the chat ──\x1b[0m\r\n",
	})
}

func startLive(spec liveSpec) (*liveShell, error) {
	cmd := exec.Command(spec.args[0], spec.args[1:]...)
	cmd.Dir = spec.cwd
	cmd.Env = spec.env
	term := newShellTerm(spec.cols, spec.rows)
	if spec.preamble != "" {
		term.Write([]byte(spec.preamble))
	}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(term.cols), Rows: uint16(term.rows)})
	if err != nil {
		return nil, err
	}
	ls := &liveShell{
		term:    term,
		ptmx:    ptmx,
		fd:      int(ptmx.Fd()),
		cmd:     cmd,
		started: time.Now(),
		notify:  make(chan struct{}, 1),
		done:    make(chan struct{}),
		input:   make(chan []byte, 256),
	}
	readDone := make(chan struct{})
	go ls.readLoop(readDone)
	go ls.writeLoop()
	go ls.waitLoop(readDone)
	return ls, nil
}

// liveShellEnv is the window's environment with pagers turned off (the card scrolls on its
// own, and a pager would wait for keys at the card's height) and a usable TERM.
func liveShellEnv(env []string) []string {
	out := make([]string, 0, len(env)+3)
	hasTerm := false
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "PAGER", "GIT_PAGER":
			continue
		case "TERM":
			if v == "" || v == "dumb" {
				continue
			}
			hasTerm = true
		}
		out = append(out, kv)
	}
	if !hasTerm {
		out = append(out, "TERM=xterm-256color")
	}
	return append(out, "PAGER=cat", "GIT_PAGER=cat")
}

func (ls *liveShell) readLoop(readDone chan struct{}) {
	defer close(readDone)
	buf := make([]byte, 32*1024)
	for {
		n, err := ls.ptmx.Read(buf)
		if n > 0 {
			ls.teeMu.Lock()
			tee := ls.tee
			if tee != nil {
				ls.feedAttached(tee, buf[:n])
			} else {
				ls.term.Write(buf[:n])
			}
			replies := ls.term.TakeReplies()
			ls.teeMu.Unlock()
			// While attached, the real terminal answers the program's queries itself.
			if tee == nil && len(replies) > 0 {
				ls.send(replies)
			}
			select {
			case ls.notify <- struct{}{}:
			default:
			}
		}
		if err != nil {
			return
		}
	}
}

func (ls *liveShell) writeLoop() {
	for {
		select {
		case b := <-ls.input:
			if _, err := ls.ptmx.Write(b); err != nil {
				return
			}
		case <-ls.done:
			return
		}
	}
}

func (ls *liveShell) waitLoop(readDone chan struct{}) {
	err := ls.cmd.Wait()
	ls.mu.Lock()
	ls.reaped = true
	ls.mu.Unlock()
	// Let the reader drain what the program printed last. A background child still
	// holding the terminal would keep it open forever, so don't wait long for it.
	select {
	case <-readDone:
	case <-time.After(400 * time.Millisecond):
	}
	ls.mu.Lock()
	res := shellRunResult{Duration: time.Since(ls.started)}
	switch {
	case ls.cancelled:
		res.ExitCode = 130
		res.Err = errors.New("cancelled")
	case err == nil:
	default:
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.ExitCode = ee.ExitCode()
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				res.ExitCode = 128 + int(ws.Signal())
			}
		} else {
			res.ExitCode = -1
			res.Err = err
		}
	}
	res.Output = ls.term.Text()
	res.Truncated = ls.term.Truncated()
	ls.result = res
	ls.closed = true
	ls.mu.Unlock()
	close(ls.done)
	_ = ls.ptmx.Close()
}

// altScreenSeqs switch screens on a real terminal; /term keeps its own screen instead.
var altScreenSeqs = [][]byte{
	[]byte("\x1b[?1049h"), []byte("\x1b[?1049l"), []byte("\x1b[?1047h"), []byte("\x1b[?1047l"), []byte("\x1b[?47h"), []byte("\x1b[?47l"),
}

// nextAltSeq finds the first screen-switch sequence in p: its index and length, or -1.
func nextAltSeq(p []byte) (int, int) {
	at, n := -1, 0
	for _, seq := range altScreenSeqs {
		if i := bytes.Index(p, seq); i >= 0 && (at < 0 || i < at) {
			at, n = i, len(seq)
		}
	}
	return at, n
}

// feedAttached feeds output to the emulator and copies it to the real terminal as it is,
// except screen switches: there /term keeps its one screen and paints what the program
// switched to, as the emulator has it right then. The bytes around a switch pass as usual.
func (ls *liveShell) feedAttached(w io.Writer, p []byte) {
	for len(p) > 0 {
		i, n := nextAltSeq(p)
		if i < 0 {
			before := ls.term.AltSwitches()
			ls.term.Write(p)
			if ls.term.AltSwitches() != before {
				// The switch was split across reads: repaint everything.
				_, _ = w.Write(ls.term.Paint())
			} else {
				_, _ = w.Write(p)
			}
			return
		}
		ls.term.Write(p[:i])
		_, _ = w.Write(p[:i])
		before := ls.term.AltSwitches()
		ls.term.Write(p[i : i+n])
		if ls.term.AltSwitches() != before {
			_, _ = w.Write(ls.term.Paint())
		}
		p = p[i+n:]
	}
}

// attach shows the terminal on w — first its current screen, then live output.
func (ls *liveShell) attach(w io.Writer) {
	ls.teeMu.Lock()
	defer ls.teeMu.Unlock()
	_, _ = w.Write(ls.term.Paint())
	ls.tee = w
}

// detach stops writing to the real terminal; nothing is in flight once it returns.
func (ls *liveShell) detach() {
	ls.teeMu.Lock()
	ls.tee = nil
	ls.teeMu.Unlock()
}

// send queues input for the program. It never blocks the UI: if the program stopped
// reading and the queue is full, the keys are dropped.
func (ls *liveShell) send(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	select {
	case <-ls.done:
		return false
	default:
	}
	select {
	case ls.input <- append([]byte(nil), b...):
		return true
	default:
		return false
	}
}

// stop kills the command and everything it started (its session's process group).
func (ls *liveShell) stop() {
	ls.mu.Lock()
	if ls.closed || ls.reaped {
		ls.mu.Unlock()
		return
	}
	ls.cancelled = true
	p := ls.cmd.Process
	ls.mu.Unlock()
	if p != nil {
		_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
		_ = p.Kill()
	}
}

// hangup ends an interactive shell the way closing a terminal window does: SIGHUP, which
// it passes on to its jobs (each in its own process group), then SIGKILL if it lingers.
func (ls *liveShell) hangup() {
	ls.mu.Lock()
	if ls.closed || ls.reaped {
		ls.mu.Unlock()
		return
	}
	ls.cancelled = true
	p := ls.cmd.Process
	ls.mu.Unlock()
	if p == nil {
		return
	}
	_ = p.Signal(syscall.SIGHUP)
	go func() {
		select {
		case <-ls.done:
		case <-time.After(2 * time.Second):
			ls.mu.Lock()
			reaped := ls.reaped
			ls.mu.Unlock()
			if reaped {
				return
			}
			_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
			_ = p.Kill()
		}
	}()
}

// resize changes the terminal size; the kernel tells the program (SIGWINCH).
func (ls *liveShell) resize(cols, rows int) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if ls.closed {
		return
	}
	ls.term.Resize(cols, rows)
	_ = pty.Setsize(ls.ptmx, &pty.Winsize{Cols: uint16(max(10, cols)), Rows: uint16(max(2, rows))})
}

// lineBuffered reports whether the program reads whole lines (the terminal's canonical
// mode, as for a password or `read`): keys typed since the last Enter then sit unread in
// the terminal's line buffer. Full-screen programs and menus read key by key.
func (ls *liveShell) lineBuffered() bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if ls.closed {
		return false
	}
	t, err := unix.IoctlGetTermios(ls.fd, ioctlGetTermios)
	if err != nil {
		return true
	}
	return t.Lflag&unix.ICANON != 0
}

func (ls *liveShell) finished() (shellRunResult, bool) {
	select {
	case <-ls.done:
		ls.mu.Lock()
		defer ls.mu.Unlock()
		return ls.result, true
	default:
		return shellRunResult{}, false
	}
}
