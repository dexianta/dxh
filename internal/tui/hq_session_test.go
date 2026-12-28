package tui

import (
	"context"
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

func openTestThread(t *testing.T, m *Model, cwd, name string) core.Task {
	t.Helper()
	task, err := m.mgr.CreateTask(name, core.HarnessClaude, cwd)
	if err != nil {
		t.Fatal(err)
	}
	m.jumpToTask(task.ID)
	return task
}

func TestThreadLineageAcrossWindows(t *testing.T) {
	m := newSearchTestModel(t)
	root := openTestThread(t, m, t.TempDir(), "Release")
	child, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: root.ID, Harness: core.HarnessCodex, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	nested, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: child.ID, Harness: core.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	other := windowOn(testLocal(m))
	if other.mode != modeCatalog || other.threadRootID(nested.ID) != root.ID {
		t.Fatal("the second window should recognize the thread lineage")
	}
	other.jumpToTask(nested.ID)
	pressKey(other, "esc")
	if other.activeTaskID != root.ID || other.inChildWorker() {
		t.Fatal("Esc should go directly to Main from a nested worker")
	}
}

func TestChatFirstPromptUsesBackendTopicsNudge(t *testing.T) {
	m := newSearchTestModel(t)
	task := openTestThread(t, m, t.TempDir(), "Release")
	addHQTestTopic(t, m, task.Cwd, "deployment", "Deployment", core.HQTopicActive, task.ID)
	prompts := make(chan string, 3)
	m.testManager().SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(st *stubAdapter, text string) {
			prompts <- text
			st.events <- core.Event{Type: core.EventTextDelta, Text: "Done"}
			st.events <- core.Event{Type: core.EventTurnDone}
		}}, nil
	})
	send := func(id, text string) string {
		t.Helper()
		m.jumpToTask(id)
		snap, _ := m.mgr.SnapshotMeta(id)
		m.sendPromptText(snap, text, nil)
		select {
		case wire := <-prompts:
			waitForTaskSnapshot(t, m.testManager(), id, "turn complete", func(s manager.TaskSnapshot) bool {
				return s.Task.State == core.StateIdle && s.LastUser == text && s.LastAssistant == "Done"
			})
			return wire
		case <-time.After(3 * time.Second):
			t.Fatal("prompt was not delivered")
			return ""
		}
	}
	if p := send(task.ID, "Plan the release"); strings.Count(p, "<PROJECT_TOPICS>") != 1 ||
		!strings.Contains(p, "dxh topics search") || !strings.Contains(p, "Deployment") || core.StripTopicsPromptPrefix(p) != "Plan the release" {
		t.Fatalf("unexpected first prompt: %q", p)
	}
	if p := send(task.ID, "Continue"); p != "Continue" {
		t.Fatalf("repeated Topics metadata: %q", p)
	}
	worker, err := m.mgr.SpawnSession(manager.SpawnRequest{ParentTaskID: task.ID, Harness: core.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	if p := send(worker.ID, "Check"); p != "Check" {
		t.Fatalf("unexpected worker prompt: %q", p)
	}
}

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
	pressKey(m, "enter")
	root := m.activeTaskID
	s, ok := m.mgr.SnapshotMeta(root)
	if !ok || m.mode != modeChat || s.Task.Cwd != cwd || m.threadRootID(root) != root {
		t.Fatal("Enter did not open the selected chat")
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
	pressKey(m, "enter")
	if m.mode != modeChat || m.activeTaskID != root {
		t.Fatal("Enter should reopen the same chat")
	}
}

func TestHQWorkerSelectionSurvivesReorder(t *testing.T) {
	m := newSearchTestModel(t)
	m.width, m.height = 128, 28
	m.catalogLoading = false
	m.catalogHostChosen = true
	root := openTestThread(t, m, t.TempDir(), "Main").ID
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
	if frame := stripANSI(m.View()); !strings.Contains(frame, "⣠⣄") {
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
		rootVisible = rootVisible || e.TaskID == root
		blockerVisible = blockerVisible || e.TaskID == blocked && e.YourTurn
	}
	if !rootVisible || !blockerVisible {
		t.Fatal("Catalog should show the HQ rollup alongside the actionable agent")
	}
}

func TestLegacyThreadHistoryStillSearchable(t *testing.T) {
	m := newSearchTestModel(t)
	task := openTestThread(t, m, t.TempDir(), "Older thread")
	if err := m.mgr.SaveSetting("desk.history."+task.ID+".1", `[{"Name":"Release","Request":"prior work"}]`); err != nil {
		t.Fatal(err)
	}
	snap, _ := m.mgr.SnapshotMeta(task.ID)
	m.executeSlashCommand(snap, "hq", "history prior")
	if len(m.hqSearch.hits) != 1 || m.hqSearch.hits[0].legacy == nil {
		t.Fatal("/hq alias did not find saved history")
	}
}

func TestWorktreeTopicsUseProjectRoot(t *testing.T) {
	m := newSearchTestModel(t)
	repo := filepath.Join(t.TempDir(), "dxh")
	worktree := filepath.Join(repo, ".dxh", "worktrees", "release")
	if err := os.MkdirAll(worktree, 0755); err != nil {
		t.Fatal(err)
	}
	task := openTestThread(t, m, worktree, "Release")
	snap, _ := m.mgr.SnapshotMeta(task.ID)
	m.executeSlashCommand(snap, "topics", "add release Release plan")
	if topic, _, ok := m.mgr.GetHQTopic(repo, "release"); !ok || topic.ProjectRoot != repo {
		t.Fatalf("worktree topic was not saved to the project root: %+v (%q)", topic, m.toast)
	}
}

func TestClearFreshRollsOverAndPrefixesFirstTurn(t *testing.T) {
	f := newHQTestFixture(t)
	m := NewModel(socketBackendForTest(f.m.mgr))
	addHQTestTopic(t, m, f.cwd, "release", "Release rollout", core.HQTopicActive, f.runningID, f.idleID)
	if err := m.mgr.SaveSetting("desk.history."+f.rootID+".1", `[{"Name":"HQ","Request":"prior legacy rollout"}]`); err != nil {
		t.Fatal(err)
	}

	m.jumpToThreadTask(f.runningID)
	worker, _ := m.mgr.Snapshot(f.runningID)
	m.executeSlashCommand(worker, "clear", "--fresh")
	if m.activeTaskID != f.runningID || m.toast != "Use /clear or /clear --fresh from Main" {
		t.Fatalf("fresh clear allowed in a worker: %q", m.toast)
	}
	m.jumpToThreadTask(f.rootID)
	m.hqCleared = map[string]time.Time{f.rootID: time.Time{}, f.regularID: time.Now()}
	m.hqSideScroll = 3
	m.inputRunes = []rune("/clear --fresh")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	fresh := m.activeTaskID
	if fresh == f.rootID || fresh == "" || m.mode != modeChat || m.threadRootID(fresh) != fresh {
		t.Fatalf("expected the new thread to open and replace the old root: %s, %q", fresh, m.toast)
	}
	if len(m.hqCleared) != 1 || m.hqCleared[f.regularID].IsZero() || m.hqSideScroll != 0 || m.hqSelectionKey != "main:"+fresh {
		t.Fatalf("unexpected view state %v, scroll %d, selection %s", m.hqCleared, m.hqSideScroll, m.hqSelectionKey)
	}
	if m.toast != "Fresh thread ready · /topics history to search" {
		t.Fatalf("unexpected toast %q", m.toast)
	}
	if work, ok := m.mgr.Snapshot(f.runningID); !ok || work.Task.State != core.StateRunning || work.Task.ParentTaskID != fresh || m.threadRootID(f.runningID) != fresh {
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

	m.sendPromptText(newRoot, "Check the rollout", nil)
	select {
	case prompt := <-prompts:
		if strings.Count(prompt, "<PROJECT_TOPICS>") != 1 ||
			!strings.Contains(prompt, "Release rollout") ||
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
	m.executeSlashCommand(snap, "topics", "clear --fresh")
	if m.activeTaskID != f.rootID || !strings.Contains(m.toast, "finish the current turn") {
		t.Fatalf("unexpected active task or error: %s %q", m.activeTaskID, m.toast)
	}
}

func TestChatWorkingShowsCtrlCCancelHint(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.activeTaskID = f.rootID
	m.mode = modeChat

	// Idle: should not show the cancel-run hint on the composer divider.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if idleView := stripANSI(m.View()); strings.Contains(idleView, "Ctrl+C cancel") {
		t.Fatalf("idle chat should not show Ctrl+C cancel hint:\n%s", idleView)
	}

	// Start a running turn.
	if err := f.mgr.SendPrompt(f.rootID, "RUN_ME"); err != nil {
		t.Fatal(err)
	}
	waitForTaskSnapshot(t, f.mgr, f.rootID, "running", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateRunning
	})

	// Empty composer while running: Ctrl+C cancel must be visible at narrow and wide widths.
	for _, sz := range [][2]int{{76, 24}, {100, 32}, {140, 36}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		view := m.View()
		assertLayoutFits(t, "working chat cancel hint", view, sz[0], sz[1])
		if plain := stripANSI(view); !strings.Contains(plain, "Ctrl+C cancel") {
			t.Fatalf("%dx%d: expected Ctrl+C cancel hint while running:\n%s", sz[0], sz[1], plain)
		}
	}

	// Typing a follow-up while running: shows queue hint + Ctrl+C cancel together.
	m.inputRunes = []rune("follow up idea")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 32})
	if plain := stripANSI(m.View()); !strings.Contains(plain, "Enter queue") || !strings.Contains(plain, "Ctrl+C cancel") {
		t.Fatalf("expected queue + Ctrl+C cancel hint while typing mid-turn:\n%s", plain)
	}
}

func TestTopicsAutoSlashCommand(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.activeTaskID = f.rootID
	m.mode = modeChat

	snap, _ := m.mgr.SnapshotMeta(f.rootID)
	m.executeSlashCommand(snap, "topics", "auto off")
	if got := m.mgr.Setting(manager.TopicsAutoMonitorSetting); got != "off" {
		t.Fatalf("expected topics_auto_monitor=off, got %q", got)
	}
	m.executeSlashCommand(snap, "topics", "auto on")
	if got := m.mgr.Setting(manager.TopicsAutoMonitorSetting); got != "on" {
		t.Fatalf("expected topics_auto_monitor=on, got %q", got)
	}

	// Run two quick turns so the root session passes the substantial threshold, then trigger /topics auto now.
	f.mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(st *stubAdapter, _ string) {
			st.events <- core.Event{Type: core.EventTextDelta, Text: "Done"}
			st.events <- core.Event{Type: core.EventTurnDone}
		}}, nil
	})
	for _, p := range []string{"step 1", "step 2"} {
		if err := f.mgr.SendPrompt(f.rootID, p); err != nil {
			t.Fatal(err)
		}
		waitForTaskSnapshot(t, f.mgr, f.rootID, "turn idle", func(s manager.TaskSnapshot) bool {
			return s.Task.State == core.StateIdle
		})
	}
	f.mgr.SetTopicMonitorRunner(func(_ context.Context, _ core.Harness, _ string) (string, string, error) {
		return `{"topics":[{"slug":"auto-monitored","title":"Auto Monitored Work","status":"active","summary":"Summarized automatically in background.","next_step":"Review results","task_ids":["` + f.rootID + `"]}]}`, "FakeLLM", nil
	})

	snap, _ = m.mgr.SnapshotMeta(f.rootID)
	_, cmd := m.executeSlashCommand(snap, "topics", "auto now")
	if cmd == nil {
		t.Fatal("expected async refresh cmd from /topics auto now")
	}
	m.Update(cmd())
	if !strings.Contains(m.toast, "Updated 1 project topic") {
		t.Fatalf("unexpected toast after /topics auto now: %q", m.toast)
	}
	if _, _, ok := m.mgr.GetHQTopic(f.cwd, "auto-monitored"); !ok {
		t.Fatal("expected auto-monitored topic created by /topics auto now")
	}
}
