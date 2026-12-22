package tui

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func waitForTaskSnapshot(t *testing.T, mgr *manager.Manager, taskID string, desc string, pred func(manager.TaskSnapshot) bool) manager.TaskSnapshot {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if s, ok := mgr.Snapshot(taskID); ok && pred(s) {
			return s
		}
		if time.Now().After(deadline) {
			s, _ := mgr.Snapshot(taskID)
			t.Fatalf("timed out waiting for %s (state=%s activity=%q pending=%v)", desc, s.Task.State, s.LastActivity, s.PendingInput != nil)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestChildTasksForParentTraversalAndCycles(t *testing.T) {
	now := time.Now()
	mk := func(id, parent, name string, state core.TaskState, ago time.Duration, archived bool) manager.TaskSnapshot {
		return manager.TaskSnapshot{
			Task: core.Task{
				ID:           id,
				ParentTaskID: parent,
				Name:         name,
				State:        state,
				Archived:     archived,
				UpdatedAt:    now.Add(-ago),
			},
		}
	}

	snaps := []manager.TaskSnapshot{
		mk("root", "", "lead", core.StateIdle, 0, false),
		mk("c-run-old", "root", "worker-old", core.StateRunning, 5*time.Minute, false),
		mk("c-run-new", "root", "worker-new", core.StateRunning, 1*time.Minute, false),
		mk("c-idle", "root", "done-worker", core.StateIdle, 30*time.Second, false),
		mk("gc-wait", "c-run-old", "nested-blocked", core.StateNeedsInput, 10*time.Minute, false),
		mk("c-arch", "root", "archived-child", core.StateRunning, 10*time.Second, true),
		mk("gc-behind-arch", "c-arch", "under-archived", core.StateRunning, 5*time.Second, false),
		mk("other-root", "", "unrelated", core.StateRunning, 0, false),
		mk("other-child", "other-root", "unrelated-child", core.StateRunning, 0, false),
		// Cycles that must never loop infinitely or duplicate:
		mk("self", "self", "self-loop", core.StateRunning, 0, false),
		mk("cyc-a", "root", "cyc-a", core.StateError, 2*time.Minute, false),
		mk("cyc-b", "cyc-a", "cyc-b", core.StateIdle, 3*time.Minute, false),
	}
	// Introduce back-edge cycle root -> cyc-a -> cyc-b -> root (and cyc-a -> cyc-b -> cyc-a via another node).
	snaps = append(snaps, manager.TaskSnapshot{
		Task: core.Task{ID: "root-back", ParentTaskID: "cyc-b", Name: "back-edge", State: core.StateIdle, UpdatedAt: now.Add(-4 * time.Minute)},
	})
	snaps = append(snaps, manager.TaskSnapshot{
		Task: core.Task{ID: "cyc-a", ParentTaskID: "root-back", Name: "dup-cycle", State: core.StateRunning, UpdatedAt: now},
	})

	got := childTasksForParent(snaps, "root")
	var ids []string
	for _, s := range got {
		ids = append(ids, s.Task.ID)
	}
	want := []string{"gc-wait", "c-run-new", "c-run-old", "cyc-a", "c-idle", "cyc-b", "root-back"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("childTasksForParent order mismatch:\ngot:  %v\nwant: %v", ids, want)
	}
	for _, s := range got {
		if s.Task.ID == "c-arch" || s.Task.ID == "gc-behind-arch" || s.Task.ID == "other-child" || s.Task.ID == "self" {
			t.Fatalf("unexpected task %q included in descendants: %v", s.Task.ID, ids)
		}
	}

	// Verify childTaskActivity formatting across running, needs_input, error, and idle.
	errSnap := manager.TaskSnapshot{Task: core.Task{State: core.StateError, AttentionNote: "exit status 1"}}
	if act := childTaskActivity(errSnap); act != "error: exit status 1" {
		t.Fatalf("childTaskActivity(error) = %q, want %q", act, "error: exit status 1")
	}
	waitSnap := manager.TaskSnapshot{
		Task:         core.Task{State: core.StateNeedsInput},
		PendingInput: &core.InputRequest{Kind: core.InputKindPermission, Title: "Run git push?"},
	}
	if act := childTaskActivity(waitSnap); act != "waiting: Run git push?" {
		t.Fatalf("childTaskActivity(needs_input) = %q, want %q", act, "waiting: Run git push?")
	}
}

func TestChatChildTaskDockLifecycleAndLayout(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	adapters := make(map[core.Harness]*stubAdapter)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		ad := &stubAdapter{
			h:      h,
			events: make(chan core.Event, 16),
			onSend: func(s *stubAdapter, text string) {
				s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
				s.events <- core.Event{
					Type:      core.EventToolActivity,
					ToolID:    "t1",
					ToolName:  "execute",
					ToolInfo:  "go test ./internal/auth",
					ToolState: core.ToolRunning,
				}
			},
		}
		mu.Lock()
		adapters[h] = ad
		mu.Unlock()
		return ad, nil
	})

	cwd := t.TempDir()
	parent, err := mgr.CreateTask("lead-session", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatalf("CreateTask parent: %v", err)
	}
	child, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: parent.ID,
		Name:         "review-auth",
		Harness:      core.HarnessCodex,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession child: %v", err)
	}
	if err := mgr.SendPrompt(child.ID, "Run auth tests and report failures"); err != nil {
		t.Fatalf("SendPrompt child: %v", err)
	}

	waitForTaskSnapshot(t, mgr, child.ID, "child running with tool activity", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateRunning && strings.Contains(s.LastActivity, "go test ./internal/auth")
	})

	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(parent.ID)

	// 1. Running child renders below composer and above footer even when parent's snap.Subagents is empty.
	parentSnap, ok := mgr.Snapshot(parent.ID)
	if !ok {
		t.Fatalf("missing parent snapshot")
	}
	if len(parentSnap.Subagents) != 0 {
		t.Fatalf("expected empty native snap.Subagents, got %+v", parentSnap.Subagents)
	}

	for _, dims := range [][2]int{{140, 32}, {100, 26}, {80, 24}, {70, 24}, {64, 22}, {50, 20}} {
		m.Update(tea.WindowSizeMsg{Width: dims[0], Height: dims[1]})
		view := m.View()
		label := fmt.Sprintf("child-dock-collapsed-%dx%d", dims[0], dims[1])
		assertLayoutFits(t, label, view, dims[0], dims[1])

		plain := stripANSI(view)
		idxComposer := strings.Index(plain, " > ")
		if idxComposer < 0 {
			t.Fatalf("[%s] missing composer in view:\n%s", label, plain)
		}
		below := plain[idxComposer:]
		idxSubHead := strings.Index(below, "1 subagent active")
		idxChild := strings.Index(below, "review-auth")
		idxFooter := strings.LastIndex(below, "lead-session")
		if idxSubHead < 0 || idxChild < 0 || idxFooter < 0 {
			t.Fatalf("[%s] missing expected regions below composer (subHead=%d child=%d footer=%d):\n%s",
				label, idxSubHead, idxChild, idxFooter, below)
		}
		if !(idxSubHead < idxChild && idxChild < idxFooter) {
			t.Fatalf("[%s] expected order subagent header < child row < footer below composer, got (%d, %d, %d):\n%s",
				label, idxSubHead, idxChild, idxFooter, below)
		}
		dockRegion := below[idxSubHead:idxFooter]
		if !strings.Contains(dockRegion, "codex") {
			t.Fatalf("[%s] expected harness badge 'codex' on child dock row:\n%s", label, dockRegion)
		}
		if dims[0] >= 80 && !strings.Contains(dockRegion, "go test ./internal/auth") {
			t.Fatalf("[%s] expected child activity in dock row:\n%s", label, dockRegion)
		}
	}

	// 2. Slash dropdown, modal, and /btw card cleanly hide the child dock without overflow.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 26})
	m.inputRunes = []rune("/")
	m.inputPos = 1
	slashView := m.View()
	assertLayoutFits(t, "child-dock-slash-open-100x26", slashView, 100, 26)
	if plain := stripANSI(slashView); strings.Contains(plain, "1 subagent active") || !strings.Contains(plain, "/model") {
		t.Fatalf("expected slash dropdown to hide child dock:\n%s", plain)
	}
	m.inputRunes = nil
	m.inputPos = 0

	m.mode = modeHelp
	helpView := m.View()
	assertLayoutFits(t, "child-dock-modal-open-100x26", helpView, 100, 26)
	if plain := stripANSI(helpView); strings.Contains(plain, "1 subagent active") {
		t.Fatalf("expected help modal to hide child dock:\n%s", plain)
	}
	m.mode = modeChat

	m.btwByTask[parent.ID] = &btwState{Visible: true, Question: "quick check", Answer: "all good"}
	btwView := m.View()
	assertLayoutFits(t, "child-dock-btw-open-100x26", btwView, 100, 26)
	if plain := stripANSI(btwView); strings.Contains(plain, "1 subagent active") || !strings.Contains(plain, "all good") {
		t.Fatalf("expected /btw card to hide child dock:\n%s", plain)
	}
	delete(m.btwByTask, parent.ID)

	// 3. Once the child finishes (StateIdle), the entire dock disappears cleanly.
	mu.Lock()
	codexAd := adapters[core.HarnessCodex]
	mu.Unlock()
	codexAd.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	waitForTaskSnapshot(t, mgr, child.ID, "child idle", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle
	})

	doneView := m.View()
	assertLayoutFits(t, "child-dock-all-done-100x26", doneView, 100, 26)
	plainDone := stripANSI(doneView)
	idxComposerDone := strings.Index(plainDone, " > ")
	if idxComposerDone < 0 {
		t.Fatalf("missing composer in done view:\n%s", plainDone)
	}
	belowDone := plainDone[idxComposerDone:]
	if strings.Contains(belowDone, "subagent active") || strings.Contains(belowDone, "review-auth") {
		t.Fatalf("expected child dock completely hidden below composer once all child tasks are idle:\n%s", belowDone)
	}
}

func TestChatChildTaskDockCoexistenceWithNativeSubagents(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{
			h:      h,
			events: make(chan core.Event, 8),
			onSend: func(s *stubAdapter, text string) {
				s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
				s.events <- core.Event{Type: core.EventToolActivity, ToolID: "t1", ToolName: "read_file", ToolInfo: "/repo/server.go", ToolState: core.ToolRunning}
			},
		}, nil
	})

	cwd := t.TempDir()
	parent, err := mgr.CreateTask("coordinator", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatalf("CreateTask parent: %v", err)
	}
	runningChild, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: parent.ID,
		Name:         "backend-codex",
		Harness:      core.HarnessCodex,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession runningChild: %v", err)
	}
	if err := mgr.SendPrompt(runningChild.ID, "Check server.go"); err != nil {
		t.Fatalf("SendPrompt runningChild: %v", err)
	}
	// Spawn an idle (done) child task — no prompt so it stays StateIdle.
	if _, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: parent.ID,
		Name:         "finished-claude",
		Harness:      core.HarnessClaude,
		Cwd:          cwd,
	}); err != nil {
		t.Fatalf("SpawnSession finishedChild: %v", err)
	}

	waitForTaskSnapshot(t, mgr, runningChild.ID, "runningChild active", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateRunning
	})

	now := time.Now()
	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            parent.ID,
			Name:          "coordinator",
			Cwd:           cwd,
			ActiveHarness: core.HarnessAgy,
			State:         core.StateRunning,
		},
		Subagents: []core.SubagentInfo{
			{ID: "n1", Role: "Frontend Researcher", Status: "running", Activity: "read_file app.tsx", UpdatedAt: now},
			{ID: "n2", Role: "Done Native 1", Status: "done", UpdatedAt: now.Add(-time.Minute)},
			{ID: "n3", Role: "Done Native 2", Status: "done", UpdatedAt: now.Add(-2 * time.Minute)},
		},
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = parent.ID

	for _, dims := range [][2]int{{140, 32}, {100, 26}, {70, 24}} {
		m.width = dims[0]
		m.height = dims[1]
		lines := m.renderChatMainPane(snap, dims[0], "⠋")
		view := strings.Join(lines, "\n")
		label := fmt.Sprintf("child-native-coexist-%dx%d", dims[0], dims[1])
		assertLayoutFits(t, label, view, dims[0], dims[1])

		plain := stripANSI(view)
		// 1 running native + 1 running child = 2 active; 2 done native + 1 idle child = 3 done.
		if !strings.Contains(plain, "2 subagents active (3 done)") {
			t.Fatalf("[%s] expected combined active+done summary '2 subagents active (3 done)':\n%s", label, plain)
		}
		if !strings.Contains(plain, "Frontend Researcher") || !strings.Contains(plain, "backend-codex") || !strings.Contains(plain, "codex") {
			t.Fatalf("[%s] expected both native and child active rows:\n%s", label, plain)
		}
		if strings.Contains(plain, "Done Native 1") || strings.Contains(plain, "finished-claude") {
			t.Fatalf("[%s] expected completed native and child rows folded into done count:\n%s", label, plain)
		}
	}
}

func TestChatChildTaskNeedsInputStaysVisible(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{
			h:      h,
			events: make(chan core.Event, 8),
			onSend: func(s *stubAdapter, text string) {
				s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
				s.events <- core.Event{
					Type: core.EventInputRequest,
					InputReq: &core.InputRequest{
						ID:    "req-1",
						Kind:  core.InputKindPermission,
						Title: "Approve git push?",
					},
				}
			},
		}, nil
	})

	cwd := t.TempDir()
	parent, err := mgr.CreateTask("release-lead", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatalf("CreateTask parent: %v", err)
	}
	child, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: parent.ID,
		Name:         "deploy-check",
		Harness:      core.HarnessClaude,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession child: %v", err)
	}
	if err := mgr.SetPermissionMode(child.ID, core.PermAsk); err != nil {
		t.Fatalf("SetPermissionMode: %v", err)
	}
	if err := mgr.SendPrompt(child.ID, "Push release tag"); err != nil {
		t.Fatalf("SendPrompt child: %v", err)
	}

	waitForTaskSnapshot(t, mgr, child.ID, "child needs_input", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateNeedsInput && s.PendingInput != nil
	})

	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(parent.ID)

	for _, dims := range [][2]int{{120, 28}, {70, 24}} {
		m.Update(tea.WindowSizeMsg{Width: dims[0], Height: dims[1]})
		view := m.View()
		label := fmt.Sprintf("child-needs-input-%dx%d", dims[0], dims[1])
		assertLayoutFits(t, label, view, dims[0], dims[1])

		plain := stripANSI(view)
		for _, want := range []string{"1 subagent needs input", "deploy-check", "claude", "waiting: Approve git push?"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("[%s] expected %q in needs_input child dock:\n%s", label, want, plain)
			}
		}
	}
}

func TestChatChildTaskInspectAndJump(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{
			h:      h,
			events: make(chan core.Event, 16),
			onSend: func(s *stubAdapter, text string) {
				s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
				s.events <- core.Event{Type: core.EventTextDelta, Text: "Investigating SQLite lock contention"}
				s.events <- core.Event{Type: core.EventToolActivity, ToolID: "t1", ToolName: "execute", ToolInfo: "go test ./internal/store", ToolState: core.ToolRunning}
			},
		}, nil
	})

	cwd := t.TempDir()
	parent, err := mgr.CreateTask("main-agent", core.HarnessClaude, cwd)
	if err != nil {
		t.Fatalf("CreateTask parent: %v", err)
	}
	child, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: parent.ID,
		Name:         "db-debugger",
		Harness:      core.HarnessCodex,
		Cwd:          cwd,
	})
	if err != nil {
		t.Fatalf("SpawnSession child: %v", err)
	}
	if err := mgr.SendPrompt(child.ID, "Diagnose store lock contention"); err != nil {
		t.Fatalf("SendPrompt child: %v", err)
	}

	waitForTaskSnapshot(t, mgr, child.ID, "child running with timeline", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateRunning && len(s.Timeline) > 0 && strings.Contains(s.LastActivity, "go test ./internal/store")
	})

	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(parent.ID)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})

	collapsed := m.View()
	assertLayoutFits(t, "child-jump-collapsed-100x28", collapsed, 100, 28)
	if m.dockEndY < m.dockTopY || len(m.dockRowHits) < 2 {
		t.Fatalf("expected collapsed dock hits recorded (top=%d end=%d hits=%+v)", m.dockTopY, m.dockEndY, m.dockRowHits)
	}

	// 1. Pressing ↓ on an empty composer opens modeDockInspect with child details and Enter jump hint.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.mode != modeDockInspect || !m.dockExpanded {
		t.Fatalf("expected ↓ on empty composer to open modeDockInspect, got mode=%v expanded=%v", m.mode, m.dockExpanded)
	}
	expanded := m.View()
	assertLayoutFits(t, "child-jump-expanded-100x28", expanded, 100, 28)
	plainExpanded := stripANSI(expanded)
	for _, want := range []string{"db-debugger", "codex", "Enter jump", "Investigating SQLite lock contention"} {
		if !strings.Contains(plainExpanded, want) {
			t.Fatalf("expected %q in expanded child dock inspector:\n%s", want, plainExpanded)
		}
	}

	// Narrow screen safety while expanded on a child session.
	m.Update(tea.WindowSizeMsg{Width: 64, Height: 22})
	assertLayoutFits(t, "child-jump-expanded-narrow-64x22", m.View(), 64, 22)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	_ = m.View()

	// 2. Pressing Enter on the selected child session jumps directly into it!
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || m.activeTaskID != child.ID {
		t.Fatalf("expected Enter in dock inspector to switch activeTaskID to %q in modeChat, got mode=%v activeTaskID=%q",
			child.ID, m.mode, m.activeTaskID)
	}

	// 3. Switch back to parent: clicking the dock header opens inspector; clicking the child row jumps directly!
	m.setActiveTask(parent.ID)
	_ = m.View()
	m.Update(tea.MouseMsg{X: 8, Y: m.dockTopY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.mode != modeDockInspect || m.activeTaskID != parent.ID {
		t.Fatalf("expected clicking dock header to open modeDockInspect on parent, got mode=%v activeTaskID=%q", m.mode, m.activeTaskID)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc to close dock inspector, got %v", m.mode)
	}

	_ = m.View()
	childRowY := -1
	for _, h := range m.dockRowHits {
		if h.kind == dockItemChildTask && h.childTaskID == child.ID {
			childRowY = h.y
			break
		}
	}
	if childRowY < 0 {
		t.Fatalf("expected dockRowHit for child %q, got %+v", child.ID, m.dockRowHits)
	}
	m.Update(tea.MouseMsg{X: 10, Y: childRowY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.mode != modeChat || m.activeTaskID != child.ID {
		t.Fatalf("expected clicking child dock row (Y=%d) to jump directly to %q, got mode=%v activeTaskID=%q",
			childRowY, child.ID, m.mode, m.activeTaskID)
	}
}
