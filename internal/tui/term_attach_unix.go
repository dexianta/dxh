//go:build unix

package tui

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	xterm "github.com/charmbracelet/x/term"
	"github.com/muesli/cancelreader"
)

// termDetachKey (Ctrl+]) leaves /term for the chat; the shell keeps running.
const termDetachKey = 0x1d

// detachKeys are Ctrl+] as terminals send it: plain, and with extended keys that full-screen
// programs switch on (xterm's modifyOtherKeys, kitty's keyboard protocol).
var detachKeys = [][]byte{{termDetachKey}, []byte("\x1b[27;5;93~"), []byte("\x1b[93;5u")}

// findDetach finds Ctrl+] in input: where it starts, or -1. Kitty may add an event type
// (\x1b[93;5:1u) when it reports key releases.
func findDetach(b []byte) int {
	at := -1
	for _, k := range detachKeys {
		if i := bytes.Index(b, k); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if i := bytes.Index(b, []byte("\x1b[93;5:")); i >= 0 && (at < 0 || i < at) {
		if j := bytes.IndexByte(b[i:], 'u'); j > 0 && j <= 12 {
			at = i
		}
	}
	return at
}

// termAttach hands the real terminal to a session's /term shell until Ctrl+] or the shell
// exits. It is a tea.ExecCommand: Bubble Tea lets go of the terminal while it runs.
type termAttach struct {
	ls  *liveShell
	in  io.Reader
	out io.Writer
}

func newTermAttach(ls *liveShell) tea.ExecCommand { return &termAttach{ls: ls} }

func (a *termAttach) SetStdin(r io.Reader)  { a.in = r }
func (a *termAttach) SetStdout(w io.Writer) { a.out = w }
func (a *termAttach) SetStderr(io.Writer)   {}

func fdOf(v any) (uintptr, bool) {
	f, ok := v.(interface{ Fd() uintptr })
	if !ok {
		return 0, false
	}
	return f.Fd(), xterm.IsTerminal(f.Fd())
}

// fitSize gives the shell the whole window.
func (a *termAttach) fitSize() {
	for _, v := range []any{a.out, a.in} {
		if fd, ok := fdOf(v); ok {
			if w, h, err := xterm.GetSize(fd); err == nil && w > 0 && h > 0 {
				a.ls.resize(w, h)
				return
			}
		}
	}
}

func (a *termAttach) Run() error {
	if a.in == nil || a.out == nil {
		return errors.New("no terminal to hand over")
	}
	if fd, ok := fdOf(a.in); ok {
		if st, err := xterm.MakeRaw(fd); err == nil {
			defer func() { _ = xterm.Restore(fd, st) }()
		}
	}
	a.fitSize()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)

	_, _ = io.WriteString(a.out, "\x1b[?1049h\x1b[?7h") // dxh draws without line wrapping; a shell needs it
	a.ls.attach(a.out)
	defer func() {
		a.ls.detach()
		_, _ = io.WriteString(a.out, termResetModes+"\x1b[2J\x1b[?1049l")
	}()

	cr, err := cancelreader.NewReader(a.in)
	if err != nil {
		return err
	}
	defer cr.Close()
	keys := make(chan []byte, 16)
	stop := make(chan struct{})
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 4096)
		for {
			n, err := cr.Read(buf)
			if n > 0 {
				select {
				case keys <- append([]byte(nil), buf[:n]...):
				case <-stop:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	var once sync.Once
	// Stop reading before handing the terminal back, or the next key would go missing.
	stopReading := func() {
		once.Do(func() {
			cr.Cancel()
			close(stop)
			<-readDone
		})
	}
	defer stopReading()

	for {
		select {
		case b := <-keys:
			if i := findDetach(b); i >= 0 {
				a.ls.send(b[:i])
				return nil
			}
			a.ls.send(b)
		case <-winch:
			a.fitSize()
		case <-a.ls.done:
			return nil
		case <-readDone:
			return nil
		}
	}
}
