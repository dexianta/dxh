package tui

import (
	"fmt"
	"os"
	"path/filepath"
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

	for _, dims := range [][2]int{{140, 32}, {100, 26}, {80, 24}, {70, 24}, {64, 22}, {50, 20}} {
		m.Update(tea.WindowSizeMsg{Width: dims[0], Height: dims[1]})
		view := m.View()
		label := fmt.Sprintf("child-dock-%dx%d", dims[0], dims[1])
		assertLayoutFits(t, label, view, dims[0], dims[1])
		lines := strings.Split(stripANSI(view), "\n")
		below := strings.Join(lines[m.chatComposerTopY:], "\n")
		if strings.Contains(below, "review-auth") || !strings.Contains(below, "lead-session") {
			t.Fatalf("[%s] unexpected duplicate agent row or missing footer:\n%s", label, below)
		}
		if dims[0] >= hqBoxMinExpandedWidth {
			if !strings.Contains(stripANSI(view), "review-auth") || strings.Contains(below, "1 subagent active") {
				t.Fatalf("[%s] expected the agent in the top panel only:\n%s", label, stripANSI(view))
			}
		} else if !strings.Contains(lines[1], "◈ 1 sub-agent") || !strings.Contains(below, "1 subagent active") {
			t.Fatalf("[%s] expected a badge and compact dock:\n%s", label, stripANSI(view))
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

	// 3. Once the child finishes, only its compact count remains below the composer.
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
	if strings.Contains(belowDone, "subagent active") || strings.Contains(belowDone, "review-auth") || !strings.Contains(belowDone, "1 subagent · ↓ inspect") {
		t.Fatalf("expected only the compact count once the worker is idle:\n%s", belowDone)
	}
}

func TestChatChildTaskDockCoexistenceWithNativeSubagents(t *testing.T) {
	m := newSearchTestModel(t)
	mgr := m.testManager()
	parent := openTestThread(t, m, t.TempDir(), "Review")
	child, err := mgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: parent.ID, Name: "backend-codex", Harness: core.HarnessCodex, Cwd: parent.Cwd,
	})
	if err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(t.TempDir(), "native.jsonl")
	if err := os.WriteFile(transcript, []byte(`{"type":"assistant","message":{"content":"Recorded the frontend review findings."}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventBackground,
				BgTasks: []core.BgTaskInfo{{ID: "tests", Command: "run-verification"}},
				Subagents: []core.SubagentInfo{
					{ID: "n1", Role: "Frontend Researcher", Status: "running", Activity: "Read the frontend source"},
					{ID: "n2", Role: "Native Reviewer", Status: "done", Activity: "Reviewed the frontend changes", Transcript: transcript},
				},
			}
		}}, nil
	})
	if err := mgr.SendPrompt(parent.ID, "Review the release"); err != nil {
		t.Fatal(err)
	}
	waitForTaskSnapshot(t, mgr, parent.ID, "native agents and shell task", func(s manager.TaskSnapshot) bool {
		return len(s.Subagents) == 2 && len(s.BgTasks) == 1
	})
	for _, dims := range [][2]int{{76, 24}, {100, 32}, {140, 36}, {180, 42}} {
		m.Update(tea.WindowSizeMsg{Width: dims[0], Height: dims[1]})
		m.selectHQTab(hqTabTopics)
		view := m.View()
		assertLayoutFits(t, "Both agent types", view, dims[0], dims[1])
		plain := stripANSI(view)
		for _, want := range []string{"SUB-AGENTS (3)", "[1]", "backend-codex", "Frontend Researcher", "Native Reviewer", "native"} {
			if !strings.Contains(plain, want) {
				t.Fatalf("%v: missing %q in the Topics & Agents panel:\n%s", dims, want, plain)
			}
		}
		below := strings.Join(strings.Split(plain, "\n")[m.chatComposerTopY:], "\n")
		if !strings.Contains(below, "run-verification") || strings.Contains(below, "subagent active") || strings.Contains(below, "backend-codex") || strings.Contains(below, "Frontend Researcher") {
			t.Fatalf("%v: expected the shell task, without duplicate agent rows:\n%s", dims, below)
		}
	}

	var y int
	for _, hit := range m.hqSideRows {
		if hit.key == "sub:n2" {
			y = hit.yStart
			break
		}
	}
	if y == 0 {
		t.Fatal("missing hitbox for completed native agent")
	}
	x := m.hqSideX + 4
	m.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionMotion})
	view := stripANSI(m.View())
	if !strings.Contains(view, "NATIVE SUB-AGENT") || !strings.Contains(view, "Reviewed the frontend changes") {
		t.Fatalf("native hover details missing:\n%s", view)
	}
	checkInspector := func(cmd tea.Cmd) {
		t.Helper()
		if m.mode != modeDockInspect || m.activeTaskID != parent.ID || cmd == nil {
			t.Fatal("native agent should open its inspector in the current chat")
		}
		m.Update(cmd())
		if view := stripANSI(m.View()); !strings.Contains(view, "Recorded the frontend review findings") {
			t.Fatalf("native transcript did not load:\n%s", view)
		}
		pressKey(m, "esc")
	}
	_, cmd := m.Update(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	checkInspector(cmd)
	m.selectHQTab(hqTabTopics)
	m.hqSelectionKey = "sub:n2"
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	checkInspector(cmd)

	m.selectHQTab(hqTabTopics)
	m.hqSelectionKey = "agent:" + child.ID
	pressKey(m, "enter")
	if m.activeTaskID != child.ID || !m.inChildWorker() {
		t.Fatal("Enter should open the DXH worker chat")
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
		want := []string{"1 subagent needs input"}
		if dims[0] >= hqBoxMinExpandedWidth {
			want = []string{"deploy-check", "claude", "Approve git push?"}
		}
		for _, text := range want {
			if !strings.Contains(plain, text) {
				t.Fatalf("[%s] expected %q for the blocked worker:\n%s", label, text, plain)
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
	if m.dockEndY < m.dockTopY || len(m.dockRowHits) != 1 {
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

	// The compact header stays clickable on narrow screens.
	m.setActiveTask(parent.ID)
	_ = m.View()
	click(m, 8, m.dockTopY)
	if m.mode != modeDockInspect || m.activeTaskID != parent.ID {
		t.Fatal("clicking the compact header should open the inspector")
	}
	pressKey(m, "esc")
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 36})
	m.View()
	for _, hit := range m.hqSideRows {
		if hit.key == "agent:"+child.ID {
			click(m, m.hqSideX+4, hit.yStart)
			break
		}
	}
	if m.mode != modeChat || m.activeTaskID != child.ID {
		t.Fatal("clicking the floating agent row should open its chat")
	}
}
