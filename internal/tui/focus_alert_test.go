package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/host"
)

// TestOnlyTheLastFocusedWindowAlerts: with two windows on one server, an event alerts once, from
// the window last focused (the newest until one reports focus), even while the user is away from
// both. (TestPhoneFollowsTheAlertingWindow, in host, covers the phone's default session.)
func TestOnlyTheLastFocusedWindowAlerts(t *testing.T) {
	mgr := twoWindowManager(t)
	taskA, err := mgr.CreateTask("in a", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := mgr.CreateTask("in b", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := host.Wrap(mgr, host.WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	a, b := windowOn(l), windowOn(l)
	alerts := map[*Model]int{}
	for _, w := range []*Model{a, b} {
		w.Update(tea.WindowSizeMsg{Width: 110, Height: 32})
		w.notifyEnabled = true
		w.notifyMinRun = time.Millisecond
		w.notifyHook = func(string, string) { alerts[w]++ }
		w.checkTaskAlerts() // seed
	}
	a.mode, b.mode = modeChat, modeChat
	a.setActiveTask(taskA.ID)
	b.setActiveTask(taskB.ID)

	// One task finishing, seen by both windows, with the user away from both.
	finish := func() {
		t.Helper()
		for _, w := range []*Model{a, b} {
			w.focused = false
			w.notifyTasks[taskA.ID] = taskNotifyTrack{State: core.StateRunning, StartedAt: time.Now().Add(-5 * time.Second)}
			w.checkTaskAlerts()
		}
	}
	finish()
	if alerts[a] != 0 || alerts[b] != 1 {
		t.Fatalf("before any focus: a alerted %d, b %d; want only the newest, b", alerts[a], alerts[b])
	}

	a.Update(tea.FocusMsg{})
	a.Update(tea.BlurMsg{})
	finish()
	if alerts[a] != 1 || alerts[b] != 1 {
		t.Fatalf("after a was focused: a alerted %d, b %d; want a once more", alerts[a], alerts[b])
	}

	b.Update(tea.FocusMsg{})
	b.Update(tea.BlurMsg{})
	finish()
	if alerts[a] != 1 || alerts[b] != 2 {
		t.Fatalf("after b was focused: a alerted %d, b %d; want b once more", alerts[a], alerts[b])
	}

	// The focused window doesn't alert, and no other window does for it.
	b.Update(tea.FocusMsg{})
	for _, w := range []*Model{a, b} {
		w.notifyTasks[taskA.ID] = taskNotifyTrack{State: core.StateRunning, StartedAt: time.Now().Add(-5 * time.Second)}
		w.checkTaskAlerts()
	}
	if alerts[a] != 1 || alerts[b] != 2 {
		t.Fatalf("with b focused: a alerted %d, b %d; want neither", alerts[a], alerts[b])
	}
}
