package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
)

// TestWindowKeepsItsDraftWhileTheServerDrains: while the server finishes its work before
// stopping, a window says so and keeps a message it can't send; once the stop is called off,
// the banner goes. In the codec and socket modes the refusal crosses the wire as itself.
func TestWindowKeepsItsDraftWhileTheServerDrains(t *testing.T) {
	mgr := twoWindowManager(t)
	task, err := mgr.CreateTask("drain", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := host.Wrap(mgr, host.WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	m := windowOn(l)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	w := watchUpdates(m)

	hear := func(kind string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case u := <-w.ch:
				m.Update(u)
				if u.Kind == kind {
					return
				}
			case <-deadline:
				t.Fatalf("never heard %q", kind)
			}
		}
	}

	mgr.Drain(manager.DrainStopping)
	hear(manager.UpdateDraining)
	if v := stripANSI(m.View()); !strings.Contains(v, "The dxh server stops once the work in flight is done") {
		t.Fatalf("draining, the window doesn't say so:\n%s", v)
	}
	m.inputRunes = []rune("a message for later")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if string(m.inputRunes) != "a message for later" {
		t.Fatalf("Enter while draining lost the draft: %q", string(m.inputRunes))
	}
	if !strings.Contains(m.toast, "your message is kept") {
		t.Fatalf("toast %q", m.toast)
	}
	if snap, _ := mgr.Snapshot(task.ID); snap.Task.State == core.StateRunning {
		t.Fatal("a draining server started a turn")
	}

	mgr.Undrain()
	hear(manager.UpdateDraining)
	if v := stripANSI(m.View()); strings.Contains(v, "once the work in flight is done") {
		t.Fatalf("the stop was called off, but the window still says it's coming:\n%s", v)
	}
}
