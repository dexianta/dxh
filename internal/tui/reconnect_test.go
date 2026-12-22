package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/host"
)

// TestWindowKeepsItsViewAndDraftWhileCutOff: when the dxh server goes away, an attached window
// keeps showing the session it had open and keeps the message being typed, says it's
// reconnecting, and won't send. When a server is back it reconnects by itself and shows what
// changed meanwhile.
func TestWindowKeepsItsViewAndDraftWhileCutOff(t *testing.T) {
	mgr := twoWindowManager(t)
	task, err := mgr.CreateTask("cut off", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr.AddSystemNote(task.ID, "note from before the restart")
	l := host.Wrap(mgr, host.WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)

	dir, err := os.MkdirTemp("", "dxr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	serveOnce := func() *backend.Server {
		ln, err := backend.ListenUnix(path)
		if err != nil {
			t.Fatal(err)
		}
		srv := backend.NewServer(backend.ServerOptions{DxhVersion: "test", Open: func(backend.Hello) (backend.Backend, func(), error) {
			c := l.ConnectRemote(nil)
			return c, c.Close, nil
		}})
		go func() { _ = srv.Serve(ln) }()
		t.Cleanup(func() { _ = srv.Close() })
		return srv
	}
	srv := serveOnce()
	c, _, err := backend.Dial(context.Background(), path, backend.Hello{DxhVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })

	saved := wrapBackendForTest
	wrapBackendForTest = nil // already a window on a socket
	m := NewModel(c)
	wrapBackendForTest = saved
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	if v := stripANSI(m.View()); !strings.Contains(v, "note from before the restart") {
		t.Fatalf("the session isn't showing to begin with:\n%s", v)
	}
	m.inputRunes = []rune("a message I'm typing")
	m.inputPos = len(m.inputRunes)

	// The session changes and the window hears of it, but the server goes before the window
	// reads it again: it has to show what it last saw.
	mgr.AddSystemNote(task.ID, "note the window never got to read")
	for heard := false; !heard; {
		select {
		case u := <-c.Updates():
			heard = u.TaskID == task.ID
		case <-time.After(2 * time.Second):
			t.Fatal("the window never heard of the change")
		}
	}
	_ = srv.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, cut := m.cutOff(); cut {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the window never noticed the server went")
		}
		time.Sleep(10 * time.Millisecond)
	}
	v := stripANSI(m.View())
	if !strings.Contains(v, "Reconnecting to the dxh server") {
		t.Fatalf("cut off, the window doesn't say so:\n%s", v)
	}
	if !strings.Contains(v, "note from before the restart") {
		t.Fatalf("cut off, the window stopped showing its session:\n%s", v)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if string(m.inputRunes) != "a message I'm typing" {
		t.Fatalf("Enter while cut off lost the draft: %q", string(m.inputRunes))
	}
	if !strings.Contains(m.toast, "Not connected") {
		t.Fatalf("toast %q", m.toast)
	}

	// Meanwhile the session moves on, and a server is back.
	mgr.AddSystemNote(task.ID, "note from while the window was away")
	serveOnce()
	deadline = time.Now().Add(5 * time.Second)
	for {
		if _, cut := m.cutOff(); !cut {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the window never reconnected")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Deliver what the window heard, as Bubble Tea would.
	for {
		var u managerUpdateMsg
		select {
		case raw := <-c.Updates():
			u = managerUpdateMsg(raw)
		case <-time.After(2 * time.Second):
			t.Fatal("the window never heard it was back")
		}
		m.Update(u)
		if u.Kind == backend.UpdateConnection {
			if _, cut := m.cutOff(); !cut {
				break
			}
		}
	}
	v = stripANSI(m.View())
	if strings.Contains(v, "Reconnecting") {
		t.Fatalf("back, the window still says it's reconnecting:\n%s", v)
	}
	if !strings.Contains(v, "note from while the window was away") {
		t.Fatalf("back, the window doesn't show what changed meanwhile:\n%s", v)
	}
	if string(m.inputRunes) != "a message I'm typing" {
		t.Fatalf("the draft didn't survive: %q", string(m.inputRunes))
	}
}
