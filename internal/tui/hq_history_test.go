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
	if err := m.mgr.SendPrompt(f.rootID, "Explain the deployment checklist"); err != nil {
		t.Fatal(err)
	}
	waitForTaskSnapshot(t, f.mgr, f.rootID, "reply", func(s manager.TaskSnapshot) bool { return s.Task.State == core.StateIdle && s.LastAssistant != "" })
	snap, _ := m.mgr.Snapshot(f.rootID)
	if view := stripANSI(m.View()); !strings.Contains(view, "deployment checklist") {
		t.Fatal("missing initial chat")
	}
	m.executeSlashCommand(snap, "clear", "")
	if m.activeTaskID != f.rootID || len(m.hqItems(f.rootID)) != 4 {
		t.Fatalf("expected same HQ, two blockers and one active agent, got %d sessions (%s)", len(m.hqItems(f.rootID)), m.toast)
	}
	for _, item := range m.hqItems(f.rootID) {
		if item.snap.Task.ID == f.idleID {
			t.Fatal("completed agent remains visible")
		}
	}
	if view := stripANSI(m.View()); strings.Contains(view, "deployment checklist") || strings.Contains(view, "docs-polish") {
		t.Fatalf("clear left old work visible:\n%s", view)
	}
	if s, _ := m.mgr.Snapshot(f.rootID); len(s.Timeline) != len(snap.Timeline) {
		t.Fatal("clear changed transcript")
	}
	if s, _ := m.mgr.Snapshot(f.blockedID); s.PendingInput == nil {
		t.Fatal("lost approval")
	}
	m.executeSlashCommand(snap, "hq", "history CHECKLIST")
	if m.mode != modeHQHistory || len(m.hqSearch.hits) != 1 {
		t.Fatal("expected one matching HQ turn")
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
	if hits := other.hqSearch.hits; len(hits) != 1 || hits[0].entry == nil || hits[0].entry.TaskID != f.idleID {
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
	m.clearHQ(f.rootID)
	if len(m.hqItems(f.rootID)) != 4 {
		t.Fatal(m.toast)
	}
	if err := m.mgr.SendPrompt(f.idleID, "Check another file"); err != nil {
		t.Fatal(err)
	}
	waitForTaskSnapshot(t, f.mgr, f.idleID, "fresh activity", func(s manager.TaskSnapshot) bool {
		return s.LastUser == "Check another file" && s.Task.State == core.StateIdle
	})
	waitFor(t, "new activity first", func() bool {
		items := m.hqItems(f.rootID)
		return len(items) == 5 && items[1].snap.Task.ID == f.idleID
	})
}

func TestHQHistoryFTSDetailsAndOpeningSessions(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	release := addHQTestTopic(t, m, f.cwd, "release", "Canary release", core.HQTopicActive, f.runningID, f.idleID)
	summary, next := "Canary at five percent", "Compare metrics"
	if _, err := m.mgr.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot: f.cwd, Slug: release.Slug, Summary: &summary, NextStep: &next,
		AddQuestions: []string{"Who signs off?"}, AddDecisions: []string{"Keep a rollback branch"},
		AddRefs: []string{"branch: release-canary", "ops/config.yml"},
	}); err != nil {
		t.Fatal(err)
	}
	addEntry := func(entry core.HQTopicEntry) {
		t.Helper()
		entry.ProjectRoot = f.cwd
		if _, err := m.mgr.AddHQEntry(entry); err != nil {
			t.Fatal(err)
		}
	}
	addEntry(core.HQTopicEntry{TopicSlug: release.Slug, Kind: "note", TaskID: f.runningID, Summary: "Canary telemetry rollout verified", Details: "Latency held steady"})
	addEntry(core.HQTopicEntry{TopicSlug: release.Slug, Kind: "note", TaskID: f.idleID, Summary: "Drained the dry run", Details: "Staging looked stable"})
	archived := addHQTestTopic(t, m, f.cwd, "closed", "Closed migration", core.HQTopicDone, "older-task-id")
	addEntry(core.HQTopicEntry{TopicSlug: archived.Slug, Kind: "note", TaskID: "older-task-id", Summary: "Liquibase checksum baseline"})
	addEntry(core.HQTopicEntry{Kind: "note", Summary: "General operator note"})

	m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	root, _ := m.mgr.Snapshot(f.rootID)
	m.executeSlashCommand(root, "hq", "history canar rollout")
	if len(m.hqSearch.hits) != 2 || m.hqSearch.hits[0].topic.Slug != release.Slug || m.hqSearch.hits[1].entry == nil {
		t.Fatalf("expected FTS prefix and term matching across the ledger: %+v", m.hqSearch.hits)
	}
	view := m.View()
	assertLayoutFits(t, "HQ history detail", view, m.width, m.height)
	plain := stripANSI(view)
	for _, want := range []string{"◈ TOPICS & HISTORY (2)", "Canary release / release", "Summary: Canary at five percent", "Next: Compare metrics", "Open question: Who signs off?", "Decision: Keep a rollback branch", "branch: release-canary", "ops/config.yml", "Canary telemetry rollout verified", "Latency held steady"} {
		if !strings.Contains(plain, want) {
			t.Errorf("history missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "Staging looked stable") {
		t.Fatal("entry that did not match appeared in search detail")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeTaskID != f.runningID || m.mode != modeChat {
		t.Fatal("Enter should open the live agent from the matching entry")
	}

	m.jumpToHQTask(f.rootID)
	m.executeSlashCommand(root, "hq", "history release")
	if len(m.hqSearch.hits) < 3 || len(m.hqSearch.hits[0].entries) != 2 {
		t.Fatal("an exact slug should include its ledger")
	}
	pressKey(m, "esc")
	m.executeSlashCommand(root, "hq", "history liqui")
	pressKey(m, "down")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeHQHistory || !strings.Contains(m.toast, "Session archived · older-task-id") {
		t.Fatalf("expected archived task with ID in toast: %q", m.toast)
	}
	pressKey(m, "esc")

	m.executeSlashCommand(root, "hq", "history")
	if view := stripANSI(m.View()); !strings.Contains(view, "General operator note") || !strings.Contains(view, "Closed migration") {
		t.Fatalf("blank history should browse topics and entries: %s", view)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("no such topic")})
	if len(m.hqSearch.hits) != 0 || m.hqSearch.cursor != 0 {
		t.Fatal("editing the query did not refresh search")
	}
}

func TestHQSlashPromotesAndCreatesSeparateLineage(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.jumpToTask(f.regularID)
	m.inputRunes, m.inputPos = []rune("/hq"), 3
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeTaskID != f.regularID || m.hqRootID(f.regularID) != f.regularID || !m.hqSideFocused || m.hqSideTab != hqTabHQ || m.toast != "Topics & sub-agents enabled" {
		t.Fatalf("/hq should promote in place and focus HQ, got %q", m.toast)
	}
	for _, alias := range []string{"/topics", "/agents"} {
		pressKey(m, "tab")
		pressKey(m, "esc")
		m.inputRunes, m.inputPos = []rune(alias), len(alias)
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if !m.hqSideFocused || m.hqSideTab != hqTabHQ || m.activeTaskID != f.regularID {
			t.Fatalf("%s should reveal Topics/Sub-agents on the same thread", alias)
		}
	}

	m.jumpToHQTask(f.runningID)
	worker, _ := m.mgr.SnapshotMeta(f.runningID)
	m.executeSlashCommand(worker, "hq", "")
	if m.activeTaskID != f.rootID {
		t.Fatal("/hq from an agent should open its owning HQ")
	}
	// A different window may have promoted a parent before this view refreshed.
	m.jumpToHQTask(f.runningID)
	delete(m.hqRoots, f.runningID)
	m.executeSlashCommand(worker, "hq", "")
	if m.activeTaskID != f.runningID || !m.toastErr || !strings.Contains(m.toast, "already a sub-agent") {
		t.Fatalf("promotion should report the existing parent HQ, got %q", m.toast)
	}

	m.indexHQSessions(m.mgr.SortedSnapshots())
	m.jumpToHQTask(f.rootID)
	if err := m.mgr.SendPrompt(f.rootID, "Lineage-specific finish"); err != nil {
		t.Fatal(err)
	}
	waitForTaskSnapshot(t, f.mgr, f.rootID, "HQ reply", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle && s.LastAssistant != ""
	})
	m.clearHQ(f.rootID)
	root, _ := m.mgr.SnapshotMeta(f.rootID)
	m.inputRunes = []rune("/topics new Follow-up HQ")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	next, ok := m.mgr.SnapshotMeta(m.activeTaskID)
	if !ok || next.Task.ID == f.rootID || next.Task.Name != "Follow-up HQ" || next.Task.Cwd != f.cwd || m.hqRootID(next.Task.ID) != next.Task.ID || m.hqRootID(f.rootID) != f.rootID {
		t.Fatalf("/hq new should create a separate HQ in the same folder, got %+v (%q)", next.Task, m.toast)
	}
	m.executeSlashCommand(next, "agents", "history Lineage-specific")
	if m.mode != modeHQHistory || len(m.hqSearch.hits) != 0 {
		t.Fatalf("another HQ's standalone history should stay in its lineage: %+v", m.hqSearch.hits)
	}
	pressKey(m, "esc")
	m.jumpToHQTask(f.rootID)
	m.executeSlashCommand(root, "hq", "history Lineage-specific")
	if len(m.hqSearch.hits) != 1 {
		t.Fatalf("expected the original HQ's saved work, got %+v", m.hqSearch.hits)
	}
}
