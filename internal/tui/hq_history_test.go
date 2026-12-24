package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

func TestHQClearSearchAndRestore(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.width, m.height = 120, 28
	if err := m.mgr.SendPrompt(f.coordID, "Explain the deployment checklist"); err != nil {
		t.Fatal(err)
	}
	waitForTaskSnapshot(t, f.mgr, f.coordID, "reply", func(s manager.TaskSnapshot) bool { return s.Task.State == core.StateIdle && s.LastAssistant != "" })
	snap, _ := m.mgr.Snapshot(f.coordID)
	if view := stripANSI(m.View()); !strings.Contains(view, "deployment checklist") {
		t.Fatal("missing initial chat")
	}
	m.executeSlashCommand(snap, "clear", "")
	if m.activeTaskID != f.coordID || len(m.hqItems(f.coordID)) != 4 {
		t.Fatalf("expected same coordinator, two blockers and one active agent, got %d sessions (%s)", len(m.hqItems(f.coordID)), m.toast)
	}
	for _, item := range m.hqItems(f.coordID) {
		if item.snap.Task.ID == f.idleID {
			t.Fatal("completed agent remains visible")
		}
	}
	if view := stripANSI(m.View()); strings.Contains(view, "deployment checklist") || strings.Contains(view, "docs-polish") {
		t.Fatalf("clear left old work visible:\n%s", view)
	}
	if s, _ := m.mgr.Snapshot(f.coordID); len(s.Timeline) != len(snap.Timeline) {
		t.Fatal("clear changed transcript")
	}
	if s, _ := m.mgr.Snapshot(f.blockedID); s.PendingInput == nil {
		t.Fatal("lost approval")
	}
	m.executeSlashCommand(snap, "hq", "history CHECKLIST")
	if m.mode != modeHQHistory || len(m.hqSearch.matches()) != 1 {
		t.Fatal("expected one matching coordinator turn")
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "Completed worker pass.") {
		t.Fatalf("missing summary: %s", view)
	}
	pressKey(m, "esc")
	m.executeSlashCommand(snap, "hq", "restore")
	if view := stripANSI(m.View()); !strings.Contains(view, "deployment checklist") || !strings.Contains(view, "docs-polish") {
		t.Fatalf("restore did not restore chat and sidebar: %s", view)
	}
	// The saved summary remains searchable even after an agent is gone.
	if err := m.mgr.KillTask(f.idleID); err != nil {
		t.Fatal(err)
	}
	other := windowOn(testLocal(m))
	other.openHQ(f.cwd)
	other.executeSlashCommand(snap, "hq", "history docs-polish")
	if hits := other.hqSearch.matches(); len(hits) != 1 || hits[0].ID != f.idleID {
		t.Fatal("missing agent history in another window")
	}
	other.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if other.mode != modeHQHistory {
		t.Fatal("missing session should leave summary available")
	}
}

func TestHQClearedAgentReturnsOnNewMessage(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.clearHQ(f.coordID)
	if len(m.hqItems(f.coordID)) != 4 {
		t.Fatal(m.toast)
	}
	if err := m.mgr.SendPrompt(f.idleID, "Check another file"); err != nil {
		t.Fatal(err)
	}
	waitForTaskSnapshot(t, f.mgr, f.idleID, "fresh activity", func(s manager.TaskSnapshot) bool {
		return s.LastUser == "Check another file" && s.Task.State == core.StateIdle
	})
	waitFor(t, "new activity first", func() bool {
		items := m.hqItems(f.coordID)
		return len(items) == 5 && items[1].snap.Task.ID == f.idleID
	})
}
