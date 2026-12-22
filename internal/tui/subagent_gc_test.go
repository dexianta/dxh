package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// TestSubagentGCLeavesCatalogWithToast: once the sweep archives an idle sub-agent it is gone
// from the Catalog entries, a quiet toast says so, and the session open in the TUI (reported
// on every update) is never swept.
func TestSubagentGCLeavesCatalogWithToast(t *testing.T) {
	m := newSearchTestModel(t)
	parent, err := m.mgr.CreateTask("lead", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spawn := func(name string) string {
		task, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: parent.ID, Name: name, Harness: core.HarnessCodex})
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	idle, open := spawn("idle-helper"), spawn("open-helper")

	m.activeTaskID = open
	m.Update(managerUpdateMsg{Kind: "tasks"}) // reports the open session

	later := time.Now().Add(48 * time.Hour)
	if n := m.localManager().SweepIdleSubagents(later); n != 1 {
		t.Fatalf("expected only the idle sub-agent archived, got %d", n)
	}
	titles := map[string]bool{}
	for _, e := range m.catalogEntries() {
		titles[e.TaskID] = true
	}
	if titles[idle] {
		t.Fatalf("archived sub-agent still in the Catalog entries")
	}
	if !titles[open] || !titles[parent.ID] {
		t.Fatalf("the open sub-agent and the parent should stay listed, got %v", titles)
	}

	m.Update(managerUpdateMsg{Kind: "subagent_gc"})
	if m.toast != "Archived 1 idle sub-agent (24h)" || m.toastErr {
		t.Fatalf("toast = %q (err %v)", m.toast, m.toastErr)
	}
	m.toast = ""
	m.Update(managerUpdateMsg{Kind: "tasks"})
	if m.toast != "" {
		t.Fatalf("the notice should show once, got %q again", m.toast)
	}
}

// TestSubagentsGCCommand: /subagents gc <hours>|off saves the window, and the command's help
// shows the current value.
func TestSubagentsGCCommand(t *testing.T) {
	m := newSearchTestModel(t)
	help := func() string {
		active, cmd, _, _ := m.slashArgDropdown("/subagents ")
		if !active {
			t.Fatalf("/subagents should show its help")
		}
		return cmd.Details
	}
	if !strings.HasPrefix(help(), "Now: after 24h idle.") {
		t.Fatalf("help should show the default, got %q", help())
	}
	m.executeSlashCommand(manager.TaskSnapshot{}, "subagents", "gc off")
	if m.mgr.SubagentGCHours() != 0 || !strings.Contains(help(), "Now: off.") {
		t.Fatalf("gc off: hours %d, help %q", m.mgr.SubagentGCHours(), help())
	}
	m.executeSlashCommand(manager.TaskSnapshot{}, "subagents", "gc 12h")
	if m.mgr.SubagentGCHours() != 12 || !strings.Contains(help(), "Now: after 12h idle.") {
		t.Fatalf("gc 12h: hours %d, help %q", m.mgr.SubagentGCHours(), help())
	}
	m.executeSlashCommand(manager.TaskSnapshot{}, "subagents", "gc soon")
	if m.mgr.SubagentGCHours() != 12 || !m.toastErr {
		t.Fatalf("a bad value must not change the window (hours %d, toast %q)", m.mgr.SubagentGCHours(), m.toast)
	}
	m.executeSlashCommand(manager.TaskSnapshot{}, "subagents", "gc 3000000")
	if m.mgr.SubagentGCHours() != 12 || !m.toastErr {
		t.Fatalf("a window past the cap must be refused (hours %d, toast %q)", m.mgr.SubagentGCHours(), m.toast)
	}
	m.executeSlashCommand(manager.TaskSnapshot{}, "subagents", "")
	if !strings.Contains(m.toast, "after 12h idle") {
		t.Fatalf("bare /subagents should show the setting, got %q", m.toast)
	}
}

// TestSubagentsHelpRendersCurrentValue: Tab after /subagents shows the current window in the
// dropdown as drawn, not just in the command's data.
func TestSubagentsHelpRendersCurrentValue(t *testing.T) {
	m := newSearchTestModel(t)
	task, err := m.mgr.CreateTask("cmd-test", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.mode = modeChat
	m.activeTaskID = task.ID
	if err := m.mgr.SetSubagentGCHours(36); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	for _, r := range "/subagents" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := string(m.inputRunes); got != "/subagents " {
		t.Fatalf("Tab after /subagents gave %q", got)
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "Now: after 36h idle") {
		t.Fatalf("the /subagents help should show the current window:\n%s", view)
	}
}
