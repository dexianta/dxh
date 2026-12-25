package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

func TestHQSessionsAcrossWindows(t *testing.T) {
	m := newSearchTestModel(t)
	cwd := t.TempDir()
	regular, err := m.mgr.CreateTask("HQ · ordinary", core.HarnessCodex, cwd)
	if err != nil {
		t.Fatal(err)
	}
	m.setActiveTask(regular.ID)
	m.inputRunes = []rune("unfinished")
	m.openHQ(cwd)
	root := m.activeTaskID
	if root == regular.ID || root == "" || m.mode != modeChat || m.hqRootID(root) != root || len(m.inputRunes) != 0 {
		t.Fatal("expected a separate HQ chat")
	}
	if err := m.mgr.RenameTask(root, "Release"); err != nil {
		t.Fatal(err)
	}
	worker, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: root, Name: "test worker", Harness: core.HarnessClaude, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	nested, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: worker.ID, Harness: core.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	other := windowOn(testLocal(m))
	if other.mode != modeCatalog || other.hqRootID(nested.ID) != root || other.hqRootID(regular.ID) != "" {
		t.Fatal("second window should recognize the HQ tree without entering it")
	}
	m.jumpToTask(regular.ID)
	if string(m.inputRunes) != "unfinished" {
		t.Fatal("lost draft")
	}
	other.openHQ(cwd)
	if other.activeTaskID != root || m.activeTaskID != regular.ID || len(other.mgr.SortedSnapshots()) != 4 {
		t.Fatal("opening HQ should reuse the renamed HQ without switching other windows")
	}
	other.jumpToTask(worker.ID)
	snap, _ := other.mgr.Snapshot(worker.ID)
	other.executeSlashCommand(snap, "hq", "")
	if other.activeTaskID != root {
		t.Fatal("worker should return to owning HQ across directories")
	}
	other.openHQ(t.TempDir())
	if other.activeTaskID == root {
		t.Fatal("project must have independent HQ")
	}
}

func TestHQFirstPrompt(t *testing.T) {
	m := newSearchTestModel(t)
	m.openHQ(t.TempDir())
	s, ok := m.mgr.SnapshotMeta(m.activeTaskID)
	if !ok || !s.IsEmpty() {
		t.Fatal("opening HQ should not send anything")
	}
	addHQTestTopic(t, m, s.Task.Cwd, "deployment", "Deployment", core.HQTopicActive)
	if prompt := m.hqPrompt(s, "plan the release"); !strings.Contains(prompt, "<HQ_TOPIC_INDEX>\nHQ Topic Index") || !strings.Contains(prompt, "deployment") {
		t.Fatalf("TUI prefix missing Topic Index: %q", prompt)
	}
	prompts := make(chan string, 2)
	m.testManager().SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(st *stubAdapter, text string) {
			prompts <- text
			st.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}}, nil
	})
	m.sendPromptText(s, "plan the release", nil)
	select {
	case p := <-prompts:
		if !strings.Contains(p, "dxh spawn") || !strings.Contains(p, "<HQ_TOPIC_INDEX>") || discover.CleanUserPrompt(p) != "plan the release" {
			t.Fatalf("bad HQ prompt: %q", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no HQ prompt")
	}
	worker, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: s.Task.ID, Name: "test worker", Harness: core.HarnessClaude})
	if err != nil {
		t.Fatal(err)
	}
	m.catalogEntries()
	m.jumpToTask(worker.ID)
	w, _ := m.mgr.SnapshotMeta(worker.ID)
	m.sendPromptText(w, "check", nil)
	select {
	case p := <-prompts:
		if p != "check" {
			t.Fatalf("worker got HQ instructions: %q", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no worker prompt")
	}
	m.openCatalog()
	m.openHQ(s.Task.Cwd)
	if m.activeTaskID != s.Task.ID {
		t.Fatal("wrong HQ")
	}
	if got, _ := m.mgr.SnapshotMeta(worker.ID); got.Task.State != core.StateRunning {
		t.Fatalf("worker state %s after mode switch", got.Task.State)
	}
	if got, _ := m.mgr.SnapshotMeta(s.Task.ID); m.hqPrompt(got, "continue") != "continue" {
		t.Fatal("repeated HQ instructions")
	}
}

func TestHQMissingHarness(t *testing.T) {
	onlyInstalled(t)
	m := newSearchTestModel(t)
	cwd := t.TempDir()
	m.openHQ(cwd)
	if len(m.mgr.SortedSnapshots()) != 0 {
		t.Fatal("missing harness must not create a HQ")
	}
}

func TestHQLocalScopeAndHarness(t *testing.T) {
	onlyInstalled(t, core.HarnessClaude)
	m := newSearchTestModel(t)
	cwd := t.TempDir()
	m.SetScopeDir(cwd)
	m.openHQ(t.TempDir())
	m.activeHost.Name = "peer"
	m.openHQ(cwd)
	m.activeHost.Name = ""
	if len(m.mgr.SortedSnapshots()) != 0 {
		t.Fatal("remote and out-of-scope requests must not create local tasks")
	}
	m.openHQ("")
	s, ok := m.mgr.SnapshotMeta(m.activeTaskID)
	if !ok || s.Task.Cwd != cwd || s.Task.ActiveHarness != core.HarnessClaude {
		t.Fatalf("expected a Claude HQ in this window's folder, got %+v", s.Task)
	}
	if err := m.mgr.KillTask(s.Task.ID); err != nil {
		t.Fatal(err)
	}
	m.openHQ(cwd)
	if m.activeTaskID == s.Task.ID || m.hqRootID(s.Task.ID) != "" {
		t.Fatal("killed HQ was reused")
	}
}

// Exercise entry through the real key handling with another folder in the
// Catalog. Opening the selected session's HQ must not change its working dir.
func TestHQCatalogRoundTrip(t *testing.T) {
	m := newSearchTestModel(t)
	m.catalogLoading = false
	m.catalogHostChosen = true
	m.width, m.height = 128, 28
	cwd := t.TempDir()
	for _, dir := range []string{cwd, t.TempDir()} {
		if _, err := m.mgr.CreateTask("ordinary", core.HarnessClaude, dir); err != nil {
			t.Fatal(err)
		}
	}
	_, _, flat := m.buildCatalog()
	for i, e := range flat {
		if e.Cwd == cwd {
			m.catalogCursor = i
			break
		}
	}
	pressKey(m, "Q")
	root := m.activeTaskID
	s, ok := m.mgr.SnapshotMeta(root)
	if !ok || m.mode != modeChat || s.Task.Cwd != cwd || m.hqRootID(root) != root {
		t.Fatal("Q did not open the selected folder's HQ")
	}
	assertLayoutFits(t, "Empty HQ", m.View(), m.width, m.height)
	for _, name := range []string{"Review migrations", "Build frontend", "Run tests"} {
		if _, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: root, Name: name, Harness: core.HarnessCodex}); err != nil {
			t.Fatal(err)
		}
	}
	m.Update(managerUpdateMsg{Kind: "tasks"})
	for _, w := range []int{128, 80, 48} {
		m.width = w
		assertLayoutFits(t, "HQ with workers", m.View(), w, m.height)
	}
	m.width = 128
	pressKey(m, "esc")
	if m.mode != modeCatalog {
		t.Fatal("Esc in HQ should return to Catalog")
	}
	assertLayoutFits(t, "HQ in Catalog", m.View(), m.width, m.height)
	pressKey(m, "Q")
	if m.mode != modeChat || m.activeTaskID != root {
		t.Fatal("Q should reopen the same HQ")
	}
}

func TestHQWorkerSelectionSurvivesReorder(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 128, 28
	m.catalogLoading = false
	m.catalogHostChosen = true
	m.openHQ(t.TempDir())
	root := m.activeTaskID
	for _, name := range []string{"build", "review"} {
		if _, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: root, Name: name, Harness: core.HarnessClaude}); err != nil {
			t.Fatal(err)
		}
	}
	m.Update(managerUpdateMsg{Kind: "tasks"})
	m.View()
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	items := m.hqItems(root)
	if len(items) != 3 || !m.hqSideFocused {
		t.Fatal("expected to focus worker list")
	}
	selected, blocked := items[1].snap.Task.ID, items[2].snap.Task.ID
	m.testManager().SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(st *stubAdapter, text string) {
			st.events <- core.Event{Type: core.EventInputRequest, InputReq: &core.InputRequest{ID: "check", Kind: core.InputKindPermission, Title: "Approve tests"}}
		}}, nil
	})
	if err := m.mgr.SetPermissionMode(blocked, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	if err := m.mgr.SendPrompt(blocked, "test"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "worker to move to top", func() bool { return m.hqItems(root)[1].blocked() })
	assertLayoutFits(t, "Inspect worker", m.View(), m.width, m.height)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeTaskID != selected {
		t.Fatal("state change moved keyboard selection to the wrong worker")
	}
	pressKey(m, "esc")
	if m.activeTaskID != root || m.mode != modeChat {
		t.Fatal("Esc from worker should open the HQ")
	}
	m.width = 40
	if frame := stripANSI(m.View()); !strings.Contains(frame, "▲") {
		t.Fatalf("missing blocker on narrow screen:\n%s", frame)
	}
	m.width = 128
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.mode != modeCatalog {
		t.Fatal("Ctrl+P should switch to Catalog")
	}
	_, _, all := m.buildCatalog()
	var rootVisible, blockerVisible bool
	for _, e := range all {
		rootVisible = rootVisible || e.TaskID == root && e.IsHQRoot && e.HQBlocked == 1
		blockerVisible = blockerVisible || e.TaskID == blocked && e.YourTurn
	}
	if !rootVisible || !blockerVisible {
		t.Fatal("Catalog should show the HQ rollup alongside the actionable agent")
	}
}

func TestHQReopensLegacyRoot(t *testing.T) {
	m := newSearchTestModel(t)
	cwd := t.TempDir()
	old, err := m.mgr.CreateTask("Desk · "+filepath.Base(cwd), core.HarnessClaude, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.mgr.SaveSetting(core.LegacyHQRootPrefix+old.ID, "1"); err != nil {
		t.Fatal(err)
	}
	if err := m.mgr.SaveSetting("desk.history."+old.ID+".1", `[{"Name":"Release","Request":"prior work"}]`); err != nil {
		t.Fatal(err)
	}
	m.indexHQSessions(m.mgr.SortedSnapshots())
	if m.hqRootID(old.ID) != old.ID {
		t.Fatal("legacy root was not indexed")
	}
	retired, err := m.mgr.CreateTask("Previous HQ", core.HarnessClaude, cwd)
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{core.HQRootPrefix, core.LegacyHQRootPrefix, core.HQRetiredPrefix} {
		if err := m.mgr.SaveSetting(prefix+retired.ID, "1"); err != nil {
			t.Fatal(err)
		}
	}
	m.indexHQSessions(m.mgr.SortedSnapshots())
	if m.hqRootID(retired.ID) != "" {
		t.Fatal("retired root was indexed")
	}
	m.openHQ(cwd)
	if m.activeTaskID != old.ID || m.hqTitle(old) != "Main · "+filepath.Base(cwd) {
		t.Fatal("expected to reuse the preview HQ")
	}
	snap, _ := m.mgr.Snapshot(old.ID)
	if !isBuiltinSlashCommand("hq") || !isBuiltinSlashCommand("topics") || !isBuiltinSlashCommand("agents") || isBuiltinSlashCommand("desk") {
		t.Fatal("expected /hq, /topics and /agents as built-in commands")
	}
	m.executeSlashCommand(snap, "hq", "history prior")
	if len(m.hqSearch.hits) != 1 || m.hqSearch.hits[0].legacy == nil {
		t.Fatal("/hq did not find saved history")
	}
}

func TestHQWorktreesShareProjectRootHQ(t *testing.T) {
	m := newSearchTestModel(t)
	repoDir := filepath.Join(t.TempDir(), "dxh")
	wtDir := filepath.Join(repoDir, ".dxh", "worktrees", "roadmap-2")
	if err := os.MkdirAll(wtDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Opening HQ from a worktree creates one HQ anchored at the project root.
	m.openHQ(wtDir)
	first := m.activeTaskID
	snap, ok := m.mgr.SnapshotMeta(first)
	if !ok || snap.Task.Cwd != repoDir || snap.Task.Name != "HQ · dxh" {
		t.Fatalf("expected HQ anchored at project root %s, got %+v", repoDir, snap.Task)
	}
	// Opening HQ from the main checkout reuses the exact same HQ.
	m.openHQ(repoDir)
	if m.activeTaskID != first {
		t.Fatalf("expected repo checkout to reuse worktree HQ %s, got %s", first, m.activeTaskID)
	}
	_, _, flat := m.buildCatalog()
	count := 0
	for _, e := range flat {
		if e.IsHQRoot && e.Cwd == repoDir {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one HQ in the project folder, got %d", count)
	}
}

func TestHQClearFreshRollsOverAndPrefixesFirstTurn(t *testing.T) {
	f := newHQTestFixture(t)
	m := NewModel(socketBackendForTest(f.m.mgr))
	addHQTestTopic(t, m, f.cwd, "release", "Release rollout", core.HQTopicActive, f.runningID, f.idleID)
	if err := m.mgr.SaveSetting("desk.history."+f.rootID+".1", `[{"Name":"HQ","Request":"prior legacy rollout"}]`); err != nil {
		t.Fatal(err)
	}

	m.jumpToHQTask(f.runningID)
	worker, _ := m.mgr.Snapshot(f.runningID)
	m.executeSlashCommand(worker, "hq", "clear --fresh")
	if m.activeTaskID != f.runningID || m.toast != "Use /hq clear or /hq clear --fresh from Main" {
		t.Fatalf("fresh clear allowed in a worker: %q", m.toast)
	}
	m.jumpToHQTask(f.rootID)
	m.hqCleared = map[string]time.Time{f.rootID: time.Time{}, f.regularID: time.Now()}
	m.hqSideScroll = 3
	m.inputRunes = []rune("/hq clear --fresh")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	fresh := m.activeTaskID
	if fresh == f.rootID || fresh == "" || m.mode != modeChat || m.hqRootID(fresh) != fresh || m.hqRootID(f.rootID) != "" {
		t.Fatalf("expected the new HQ to open and replace the old root: %s, %v, %q", fresh, m.hqRoots, m.toast)
	}
	if len(m.hqCleared) != 1 || m.hqCleared[f.regularID].IsZero() || m.hqSideScroll != 0 || m.hqSelectionKey != "hq:"+fresh {
		t.Fatalf("unexpected view state %v, scroll %d, selection %s", m.hqCleared, m.hqSideScroll, m.hqSelectionKey)
	}
	if m.toast != "Fresh thread ready · Topic index loaded · /hq history to search" {
		t.Fatalf("unexpected toast %q", m.toast)
	}
	if work, ok := m.mgr.Snapshot(f.runningID); !ok || work.Task.State != core.StateRunning || work.Task.ParentTaskID != fresh || m.hqRootID(f.runningID) != fresh {
		t.Fatalf("running worker was not migrated: %+v", work.Task)
	}
	for _, id := range []string{f.idleID, f.rootID} {
		if archived, ok := f.mgr.ArchivedTaskSnapshot(id); !ok || !archived.Task.Archived {
			t.Fatalf("expected archived task %s", id)
		}
	}
	entries := m.mgr.ListHQEntries(f.cwd, "release", 10)
	if len(entries) != 1 || entries[0].TaskID != f.idleID || entries[0].Kind != "worker" {
		t.Fatalf("finished work missing from ledger: %+v", entries)
	}
	newRoot, ok := m.mgr.Snapshot(fresh)
	if !ok || newRoot.Live || newRoot.NativeID != "" || len(newRoot.Timeline) > 0 {
		t.Fatal("HQ should open with an empty transcript")
	}

	m.executeSlashCommand(newRoot, "hq", "history prior legacy")
	if m.mode != modeHQHistory || len(m.hqSearch.hits) != 1 || m.hqSearch.hits[0].legacy == nil {
		t.Fatal("history from the previous HQ was lost")
	}
	pressKey(m, "esc")
	prompts := make(chan string, 1)
	f.mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(st *stubAdapter, text string) {
			prompts <- text
			st.events <- core.Event{Type: core.EventTurnDone}
		}}, nil
	})
	if prompt := m.hqPrompt(newRoot, "Check the rollout"); !strings.Contains(prompt, "<HQ_TOPIC_INDEX>") {
		t.Fatalf("TUI prefix missing for fresh HQ with running workers: %q", prompt)
	}
	m.sendPromptText(newRoot, "Check the rollout", nil)
	select {
	case prompt := <-prompts:
		if strings.Count(prompt, "<HQ_TOPIC_INDEX>") != 1 || !strings.Contains(prompt, "HQ Topic Index") ||
			!strings.Contains(prompt, "Release rollout") || !strings.Contains(prompt, "test-runner (running)") ||
			discover.CleanUserPrompt(prompt) != "Check the rollout" {
			t.Fatalf("bad fresh HQ prompt: %q", prompt)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no fresh HQ prompt")
	}
}

func TestHQClearFreshReportsBackendError(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	if err := f.mgr.SendPrompt(f.rootID, "RUN_ME"); err != nil {
		t.Fatal(err)
	}
	snap := waitForTaskSnapshot(t, f.mgr, f.rootID, "HQ running", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateRunning
	})
	m.executeSlashCommand(snap, "hq", "clear --fresh")
	if m.activeTaskID != f.rootID || !strings.Contains(m.toast, "finish the current turn") {
		t.Fatalf("unexpected active task or error: %s %q", m.activeTaskID, m.toast)
	}
}

func TestHQThreadsShareTopicsAndKeepTheirOwnAgents(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	second, err := m.mgr.CreateHQ(f.cwd, "Second HQ")
	if err != nil {
		t.Fatal(err)
	}
	agent, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: second, Name: "second-agent", Harness: core.HarnessCodex, Cwd: f.cwd})
	if err != nil {
		t.Fatal(err)
	}
	m.indexHQSessions(m.mgr.SortedSnapshots())
	addHQTestTopic(t, m, f.cwd, "first", "Release", core.HQTopicActive, f.blockedID)
	addHQTestTopic(t, m, f.cwd, "second", "Review", core.HQTopicActive, agent.ID)
	addHQTestTopic(t, m, f.cwd, "shared", "Docs", core.HQTopicActive)
	for _, tc := range []struct {
		root, ownTopic, ownAgent, otherTopic, otherAgent string
	}{
		{f.rootID, "first", f.blockedID, "second", agent.ID},
		{second, "second", agent.ID, "first", f.blockedID},
	} {
		nodes := m.hqSideNodes(tc.root)
		if nodes[1].key != "topic:"+tc.ownTopic || nodes[2].key != "agent:"+tc.ownAgent || nodes[2].number != 1 {
			t.Fatalf("owned topic and agent should come first under %s", tc.root)
		}
		foundShared, foundOther := false, false
		for _, node := range nodes[3:] {
			switch node.key {
			case "topic:shared":
				foundShared = true
			case "topic:" + tc.otherTopic:
				foundOther = node.topic.projectOnly && node.topic.linkLabel == "Other main thread" && node.topic.ownedCount == 0 && !node.blocked()
			case "agent:" + tc.otherAgent:
				t.Fatalf("another HQ's agent appeared under %s", tc.root)
			}
		}
		if !foundShared || !foundOther {
			t.Fatalf("expected shared and other HQ topics under %s", tc.root)
		}
	}
	m.jumpToHQTask(second)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 36})
	side := stripANSI(m.View())
	if strings.Contains(side, "▲2") || !strings.Contains(side, "PROJECT TOPICS") {
		t.Fatal("other HQ blockers should stay out of this HQ’s rollup")
	}
}
