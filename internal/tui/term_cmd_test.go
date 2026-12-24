//go:build unix

package tui

import (
	"bytes"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestShellTermPaintRestoresScreen(t *testing.T) {
	term := termOf(20, 4, "one\r\n\x1b[31mtwo\x1b[0m\r\n$ ", "\x1b[?1006h\x1b[?2004h")
	p := string(term.Paint())
	for _, want := range []string{"\x1b[H\x1b[2J", "one\r\n\x1b[0;38;5;1mtwo\x1b[0m\r\n$", "\x1b[3;3H", "\x1b[?1006h", "\x1b[?2004h", "\x1b[?25h"} {
		if !strings.Contains(p, want) {
			t.Fatalf("paint lacks %q:\n%q", want, p)
		}
	}
	// A full-screen program's screen is what gets painted while it runs.
	term.Write([]byte("\x1b[?1049h\x1b[Hvim-ish"))
	if p := string(term.Paint()); !strings.Contains(p, "vim-ish") || strings.Contains(p, "two") {
		t.Fatalf("expected the alternate screen painted, got %q", p)
	}
	if term.AltSwitches() != 1 {
		t.Fatalf("expected one screen switch, got %d", term.AltSwitches())
	}
}

func TestTermPassThroughKeepsItsOwnScreen(t *testing.T) {
	ls := &liveShell{term: newShellTerm(20, 4)}
	var out bytes.Buffer
	ls.feedAttached(&out, []byte("plain"))
	if out.String() != "plain" {
		t.Fatalf("plain output should pass through as is, got %q", out.String())
	}

	// Entering a full screen: what came before passes, the switch becomes a repaint, and
	// what follows passes too.
	out.Reset()
	ls.feedAttached(&out, []byte("bye\x1b[?1049h\x1b[Hfull"))
	got := out.String()
	if strings.Contains(got, "\x1b[?1049h") || !strings.HasPrefix(got, "bye") || !strings.Contains(got, "\x1b[2J") || !strings.HasSuffix(got, "\x1b[Hfull") {
		t.Fatalf("a screen switch should repaint, not switch the real terminal, got %q", got)
	}

	// Leaving it: the mode resets programs send along with the switch still arrive.
	out.Reset()
	ls.feedAttached(&out, []byte("\x1b[?1049l\x1b[>4;0m\x1b[?1006l"))
	if got := out.String(); strings.Contains(got, "\x1b[?1049l") || !strings.HasSuffix(got, "\x1b[>4;0m\x1b[?1006l") || !strings.Contains(got, "plainbye") {
		t.Fatalf("expected the main screen repainted and the resets kept, got %q", got)
	}

	// A switch split across reads still repaints.
	out.Reset()
	ls.feedAttached(&out, []byte("\x1b[?10"))
	ls.feedAttached(&out, []byte("49hX"))
	if ls.term.AltSwitches() != 3 || !strings.Contains(out.String(), "\x1b[2J") {
		t.Fatalf("expected a repaint for a split switch, got %q", out.String())
	}
}

func TestTermDetachKeyInEveryEncoding(t *testing.T) {
	for _, in := range []string{"ab\x1d", "ab\x1b[27;5;93~", "ab\x1b[93;5u", "ab\x1b[93;5:1u"} {
		if i := findDetach([]byte(in)); i != 2 {
			t.Errorf("%q: expected Ctrl+] found at 2, got %d", in, i)
		}
	}
	for _, in := range []string{"ab", "\x1b[93u", "\x1b[27;5;91~"} {
		if i := findDetach([]byte(in)); i != -1 {
			t.Errorf("%q: expected no Ctrl+], got %d", in, i)
		}
	}
	// Extended keys a program switched on are switched off on leaving, and on again on return.
	term := termOf(20, 4, "\x1b[>4;2m\x1b[>1u")
	if p := string(term.Paint()); !strings.Contains(p, "\x1b[>4;2m") || !strings.Contains(p, "\x1b[>1u") {
		t.Fatalf("expected extended keys restored on return, got %q", p)
	}
	for _, want := range []string{"\x1b[>4;0m", "\x1b[=0;1u", "\x1b[?1006l", "\x1b>"} {
		if !strings.Contains(termResetModes, want) {
			t.Errorf("leaving /term should reset %q", want)
		}
	}
}

func TestTermAttachTypesDetachesAndComesBack(t *testing.T) {
	home := t.TempDir()
	ls, err := startLive(liveSpec{
		cwd:  t.TempDir(),
		args: []string{"/bin/sh"},
		env:  []string{"PS1=$ ", "TERM=xterm-256color", "PATH=/usr/bin:/bin", "HOME=" + home},
		cols: 80, rows: 24,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ls.stop()

	attach := func() (*os.File, *lockedBuf, chan error) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close(); w.Close() })
		out := &lockedBuf{}
		a := newTermAttach(ls)
		a.SetStdin(r)
		a.SetStdout(out)
		done := make(chan error, 1)
		go func() { done <- a.Run() }()
		return w, out, done
	}

	keys, out, done := attach()
	keys.WriteString("echo hi-$((40+2))\n")
	waitFor(t, "the shell's answer on the real terminal", func() bool { return strings.Contains(out.String(), "hi-42") })
	keys.Write([]byte{termDetachKey})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl+] did not detach")
	}
	if _, finished := ls.finished(); finished {
		t.Fatal("the shell should keep running after Ctrl+]")
	}
	if !strings.HasSuffix(out.String(), "\x1b[?1049l") {
		t.Fatalf("expected the screen handed back, got tail %q", out.String()[max(0, len(out.String())-40):])
	}

	// Coming back paints what was there, then the shell carries on.
	keys2, out2, done2 := attach()
	waitFor(t, "the repaint", func() bool { return strings.Contains(out2.String(), "hi-42") })
	keys2.WriteString("exit\n")
	select {
	case err := <-done2:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("exiting the shell did not end the hand-over")
	}
	waitFor(t, "the shell to finish", func() bool { _, f := ls.finished(); return f })
}

func TestTermShowsInTheDockAndGoesWhenItExits(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	task, err := mgr.CreateTask("term-dock", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	defer m.Close()
	m.width, m.height = 110, 36
	m.mode = modeChat
	m.activeTaskID = task.ID
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HOME", t.TempDir()) // a login shell reads the profile in $HOME

	snap, _ := mgr.Snapshot(task.ID)
	if cmd := m.openSessionTerm(snap); cmd == nil {
		t.Fatal("expected /term to hand over the screen")
	}
	ls := m.sessionTerm(task.ID)
	if ls == nil {
		t.Fatal("expected a terminal for the session")
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "▸ terminal") || !strings.Contains(view, "/term") {
		t.Fatalf("expected the terminal row below the composer, got:\n%s", view)
	}
	if !strings.Contains(strings.Join(m.ongoingReloadItems(), ","), "/term") {
		t.Fatal("a running terminal should hold up a silent /reload")
	}
	// A second /term reuses it.
	m.openSessionTerm(snap)
	if m.sessionTerm(task.ID) != ls {
		t.Fatal("expected /term to go back to the same shell")
	}

	ls.send([]byte("exit\r"))
	waitFor(t, "the shell to exit", func() bool { _, f := ls.finished(); return f })
	m.Update(termExitedMsg{taskID: task.ID, ls: ls})
	if m.sessionTerm(task.ID) != nil {
		t.Fatal("expected the terminal gone once it exits")
	}
	if view := stripANSI(m.View()); strings.Contains(view, "▸ terminal") {
		t.Fatalf("expected no terminal row after it exits, got:\n%s", view)
	}
}
