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
	topic := addHQTestTopic(t, m, f.cwd, "deployment", "Deployment", core.HQTopicActive, f.rootID, f.idleID)
	m.executeSlashCommand(snap, "clear", "")
	if entries := m.mgr.ListHQEntries(f.cwd, topic.Slug, 10); len(entries) != 0 {
		t.Fatalf("view clear published to shared Topics: %+v", entries)
	}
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
	m.executeSlashCommand(snap, "topics", "history CHECKLIST")
	if m.mode != modeHQHistory || len(m.hqSearch.hits) != 1 {
		t.Fatal("expected one matching HQ turn")
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "Completed worker pass.") {
		t.Fatalf("missing summary: %s", view)
	}
	pressKey(m, "esc")
	m.executeSlashCommand(snap, "restore", "")
	if view := stripANSI(m.View()); !strings.Contains(view, "deployment checklist") || !strings.Contains(view, "docs-polish") {
		t.Fatalf("restore did not restore chat and sidebar: %s", view)
	}
	// The saved summary remains searchable even after an agent is gone.
	if err := m.mgr.KillTask(f.idleID); err != nil {
		t.Fatal(err)
	}
	other := windowOn(testLocal(m))
	other.jumpToTask(f.rootID)
	other.executeSlashCommand(snap, "hq", "history docs-polish")
	if hits := other.hqSearch.hits; len(hits) != 1 || hits[0].legacy == nil || hits[0].legacy.ID != f.idleID {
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

	m.jumpToThreadTask(f.rootID)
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

func TestTopicsAutoHideAddAndExpandOtherTopics(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.jumpToTask(f.regularID)
	m.tipsOff = true
	snap, _ := m.mgr.SnapshotMeta(f.regularID)
	for _, dims := range [][2]int{{76, 24}, {100, 32}, {140, 36}, {180, 42}} {
		m.Update(tea.WindowSizeMsg{Width: dims[0], Height: dims[1]})
		view := m.View()
		assertLayoutFits(t, "Fresh quick chat", view, dims[0], dims[1])
		if m.hqSideEndY >= m.hqSideTopY || m.hqBadgeY >= 0 {
			t.Fatalf("an empty chat showed a panel or badge:\n%s", stripANSI(view))
		}
	}
	addHQTestTopic(t, m, f.cwd, "unrelated-release", "Unrelated release", core.HQTopicActive, f.idleID)
	view := m.View()
	if m.hqSideEndY >= m.hqSideTopY || m.hqBadgeY >= 0 || strings.Contains(stripANSI(view), "Other topics") {
		t.Fatalf("an unrelated topic made the panel visible:\n%s", stripANSI(view))
	}

	// Notes alone use the compact Notes styling; Shift+Tab reveals the project topics.
	note, err := m.mgr.SaveNote(f.regularID, "Read before deploying")
	if err != nil {
		t.Fatal(err)
	}
	view = m.View()
	if plain := stripANSI(view); !strings.Contains(plain, "✎ Notes (1)") || strings.Contains(plain, "Topics & Agents") {
		t.Fatalf("Notes-only chat should use the Notes box:\n%s", plain)
	}
	pressKey(m, "right")
	pressKey(m, "shift+tab")
	if plain := stripANSI(m.View()); !strings.Contains(plain, "Topics & Agents") || !strings.Contains(plain, "▸ Other topics (1)") {
		t.Fatalf("Shift+Tab from Notes should reveal Topics & Agents:\n%s", plain)
	}
	pressKey(m, "left")
	if err := m.mgr.DeleteParked(note.ID); err != nil {
		t.Fatal(err)
	}

	submit := func(input string) {
		t.Helper()
		m.inputRunes, m.inputPos = []rune(input), len(input)
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	}
	submit("/topics add my-slug My Topic")
	topic, _, ok := m.mgr.GetHQTopic(f.cwd, "my-slug")
	if !ok || topic.Title != "My Topic" || topic.Status != core.HQTopicActive || len(topic.TaskIDs) != 1 || topic.TaskIDs[0] != f.regularID {
		t.Fatalf("/topics add did not link the current task: %+v (toast %q)", topic, m.toast)
	}
	view = m.View()
	plain := stripANSI(view)
	if !m.hqSideFocused || !strings.Contains(plain, "My Topic") || !strings.Contains(plain, "▸ Other topics (1)") || strings.Contains(plain, "Unrelated release") {
		t.Fatalf("expected linked topic and collapsed Other topics:\n%s", plain)
	}
	pressKey(m, "down")
	pressKey(m, "enter")
	if view := stripANSI(m.View()); !strings.Contains(view, "▾ Other topics (1)") || !strings.Contains(view, "Unrelated release") {
		t.Fatalf("Enter should expand Other topics:\n%s", view)
	}
	pressKey(m, "down")
	pressKey(m, "d")
	if updated, _, _ := m.mgr.GetHQTopic(f.cwd, "unrelated-release"); updated.Status != core.HQTopicDone {
		t.Fatalf("d did not mark the expanded topic done: %+v", updated)
	}
	pressKey(m, "u")
	if updated, _, _ := m.mgr.GetHQTopic(f.cwd, "unrelated-release"); updated.Status != core.HQTopicActive {
		t.Fatalf("u did not restore the topic: %+v", updated)
	}
	pressKey(m, "/")
	if m.mode != modeHQHistory || string(m.hqSearch.query) != "unrelated-release" || len(m.hqSearch.hits) == 0 {
		t.Fatalf("/ did not run topic history search: %+v", m.hqSearch)
	}
	pressKey(m, "ctrl+d")
	if updated, _, _ := m.mgr.GetHQTopic(f.cwd, "unrelated-release"); updated.Status != core.HQTopicDone {
		t.Fatalf("Ctrl+D in history did not mark topic done: %+v", updated)
	}
	pressKey(m, "ctrl+d")
	if updated, _, _ := m.mgr.GetHQTopic(f.cwd, "unrelated-release"); updated.Status != core.HQTopicActive {
		t.Fatalf("second Ctrl+D in history did not reopen topic: %+v", updated)
	}
	pressKey(m, "esc")
	for _, command := range []string{"/hq", "/agents"} {
		submit(command)
		if !m.hqSideFocused || m.hqSideTab != hqTabTopics || m.activeTaskID != f.regularID {
			t.Fatalf("%s should focus Topics & Agents in the current thread", command)
		}
		pressKey(m, "left")
	}
	m.executeSlashCommand(snap, "topics", "history My Topic")
	if m.mode != modeHQHistory {
		t.Fatal("/topics history did not open the search")
	}
	m.jumpToTask(f.runningID)
	worker, _ := m.mgr.SnapshotMeta(f.runningID)
	m.executeSlashCommand(worker, "agents", "")
	if m.activeTaskID != f.rootID {
		t.Fatal("/agents should return from a DXH worker to Main")
	}
}
