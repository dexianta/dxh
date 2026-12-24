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
		t.Fatal("expected a separate coordinator chat")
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
		t.Fatal("opening HQ should reuse the renamed coordinator without switching other windows")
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
		if !strings.Contains(p, "dxh spawn") || discover.CleanUserPrompt(p) != "plan the release" {
			t.Fatalf("bad coordinator prompt: %q", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no coordinator prompt")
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
			t.Fatalf("worker got coordinator instructions: %q", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no worker prompt")
	}
	m.openCatalog()
	m.openHQ(s.Task.Cwd)
	if m.activeTaskID != s.Task.ID {
		t.Fatal("wrong coordinator")
	}
	if got, _ := m.mgr.SnapshotMeta(worker.ID); got.Task.State != core.StateRunning {
		t.Fatalf("worker state %s after mode switch", got.Task.State)
	}
	if got, _ := m.mgr.SnapshotMeta(s.Task.ID); m.hqPrompt(got, "continue") != "continue" {
		t.Fatal("repeated coordinator instructions")
	}
}

func TestHQMissingHarness(t *testing.T) {
	onlyInstalled(t)
	m := newSearchTestModel(t)
	cwd := t.TempDir()
	m.openHQ(cwd)
	if len(m.mgr.SortedSnapshots()) != 0 {
		t.Fatal("missing harness must not create a coordinator")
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
		t.Fatal("killed coordinator was reused")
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
	if m.mode != modeChat || !m.hqFoldersFocused {
		t.Fatal("Esc in HQ coordinator should focus HQ folders rather than leaving HQ mode")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.mode != modeCatalog {
		t.Fatal("Ctrl+P should switch to Catalog")
	}
	assertLayoutFits(t, "HQ in Catalog", m.View(), m.width, m.height)
	pressKey(m, "D")
	if m.mode != modeChat || m.activeTaskID != root {
		t.Fatal("D should reopen the same HQ")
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
	pressKey(m, "down")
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
		t.Fatal("Esc from worker should open the coordinator")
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
	for _, e := range all {
		if e.TaskID == blocked || e.TaskID == root {
			t.Fatalf("Catalog rows should hide HQ session %s", e.TaskID)
		}
	}
	if hqBlocked, _, _, _ := m.hqFleetCounts(); hqBlocked != 1 {
		t.Fatalf("expected 1 blocked HQ session in fleet counts, got %d", hqBlocked)
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "◈ HQ") || !strings.Contains(view, "▲1") {
		t.Fatalf("Catalog header should surface blocked HQ count via ◈ HQ ▲1:\n%s", view)
	}
}

func TestHQReopensDeskPreview(t *testing.T) {
	m := newSearchTestModel(t)
	cwd := t.TempDir()
	old, err := m.mgr.CreateTask("Desk · "+filepath.Base(cwd), core.HarnessClaude, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.mgr.SaveSetting("desk.root."+old.ID, "1"); err != nil {
		t.Fatal(err)
	}
	if err := m.mgr.SaveSetting("desk.history."+old.ID+".1", `[{"Name":"Release","Request":"prior work"}]`); err != nil {
		t.Fatal(err)
	}
	m.openHQ(cwd)
	if m.activeTaskID != old.ID || m.coordinatorTitle(old) != "HQ · "+filepath.Base(cwd) {
		t.Fatal("expected to reuse the preview coordinator")
	}
	snap, _ := m.mgr.Snapshot(old.ID)
	for _, cmd := range []string{"hq", "desk"} {
		if !isBuiltinSlashCommand(cmd) {
			t.Fatalf("/%s not recognized", cmd)
		}
		m.executeSlashCommand(snap, cmd, "history prior")
		if len(m.hqSearch.matches()) != 1 {
			t.Fatalf("/%s did not find saved history", cmd)
		}
		pressKey(m, "esc")
	}
}

func TestHQWorktreesShareProjectRootHQ(t *testing.T) {
	m := newSearchTestModel(t)
	repoDir := filepath.Join(t.TempDir(), "dxh")
	wtDir := filepath.Join(repoDir, ".dxh", "worktrees", "roadmap-2")
	if err := os.MkdirAll(wtDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Opening HQ from a worktree creates one coordinator anchored at the project root.
	m.openHQ(wtDir)
	first := m.activeTaskID
	snap, ok := m.mgr.SnapshotMeta(first)
	if !ok || snap.Task.Cwd != repoDir || snap.Task.Name != "HQ · dxh" {
		t.Fatalf("expected HQ anchored at project root %s, got %+v", repoDir, snap.Task)
	}
	// Opening HQ from the main checkout reuses the exact same coordinator.
	m.openHQ(repoDir)
	if m.activeTaskID != first {
		t.Fatalf("expected repo checkout to reuse worktree HQ %s, got %s", first, m.activeTaskID)
	}
	// Left HQ folders rail shows the project once, not duplicated per worktree.
	folders := m.hqFolderItems(first)
	if len(folders) != 1 || folders[0].cwd != repoDir {
		t.Fatalf("expected 1 folder entry at %s, got %+v", repoDir, folders)
	}
}
