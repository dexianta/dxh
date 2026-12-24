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
	"github.com/dexianta/dxh/internal/store"
)

func TestDockReadsClaudeSubagentTranscript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-a9a9eb2b45fbf5cf3.jsonl")
	rows := strings.Join([]string{
		`{"type":"user","isSidechain":true,"message":{"role":"user","content":"Review the run lifecycle\nDetails follow"}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"thinking","thinking":"hmm"},{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/repo/run.go"}}]}}`,
		`{"type":"user","isSidechain":true,"message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"package run"}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"go test ./...\necho done"}}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"content":[{"type":"text","text":"Found two issues.\nFirst..."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(rows), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	lines, err := readSubagentTranscriptTail(path, 64*1024, 40)
	if err != nil {
		t.Fatalf("readSubagentTranscriptTail: %v", err)
	}
	want := []string{"┃ Review the run lifecycle", "● Read /repo/run.go", "● Bash go test ./...", "▸ Found two issues."}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("unexpected dock lines:\n got  %q\n want %q", lines, want)
	}
}

func TestSwitchAndModelRespectClaudeBackgroundWork(t *testing.T) {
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
		return &stubAdapter{h: h, events: make(chan core.Event, 16), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			s.events <- core.Event{Type: core.EventBackground,
				Subagents: []core.SubagentInfo{{ID: "a1", Role: "Review API", Status: "running"}}}
			s.events <- core.Event{Type: core.EventTurnDone}
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}}, nil
	})

	task, err := mgr.CreateTaskWithOptions("bg", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "launch reviewers"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		snap, _ := mgr.Snapshot(task.ID)
		if _, subs := mgr.BackgroundWork(task.ID); subs == 1 && snap.Task.State == core.StateIdle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background subagent never registered")
		}
		time.Sleep(10 * time.Millisecond)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	snap, _ := mgr.Snapshot(task.ID)

	// /model while a subagent runs: accepted, but the toast says it waits.
	m.executeSlashCommand(snap, "model", "claude-sonnet-5-5 medium")
	if !strings.Contains(m.toast, "applies after background work finishes") {
		t.Fatalf("expected deferred-apply note, got toast %q", m.toast)
	}

	// Continuing on codex opens a new session: the subagent keeps running in this one.
	onlyInstalled(t, core.HarnessCodex, core.HarnessClaude)
	snap, _ = mgr.Snapshot(task.ID)
	_, cmd := m.executeSlashCommand(snap, "fork", "codex --shared")
	if cmd == nil {
		t.Fatalf("/fork codex: nothing started, toast %q", m.toast)
	}
	m.Update(cmd())
	if m.activeTaskID == task.ID || m.mode != modeChat {
		t.Fatalf("expected the new session's chat, still on %s in mode %v (toast %q)", m.activeTaskID, m.mode, m.toast)
	}
	fork, _ := mgr.Snapshot(m.activeTaskID)
	if fork.Task.ActiveHarness != core.HarnessCodex || fork.Task.Cwd != task.Cwd {
		t.Fatalf("new session on %s in %s", fork.Task.ActiveHarness, fork.Task.Cwd)
	}
	if m.mgr.SessionMeta(sessionKeyFor(fork.Task.ActiveHarness, "", fork.Task.ID)).LastSeenAt.IsZero() {
		t.Fatal("the session it just opened counts as unread")
	}
	if snap, _ := mgr.Snapshot(task.ID); snap.Task.ActiveHarness != core.HarnessClaude || snap.RunningSubagents != 1 {
		t.Fatalf("the original changed: %s, %d subagents", snap.Task.ActiveHarness, snap.RunningSubagents)
	}

	// Enter on a bare "/fork " opens the dialog instead of forking onto the first harness listed.
	m.setActiveTask(task.ID)
	m.inputRunes = []rune("/fork ")
	m.inputPos = len(m.inputRunes)
	m.slashCursor, m.slashHidden = 0, false
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeNewTask || m.newField != 0 {
		t.Fatalf("/fork + Enter should open the dialog, mode %v (toast %q)", m.mode, m.toast)
	}
	m.mode = modeChat

	// /switch is gone: it starts nothing and names its replacement.
	m.setActiveTask(task.ID)
	if !isBuiltinSlashCommand("switch") {
		t.Fatal("/switch would be sent to the harness as a prompt")
	}
	if _, cmd := m.executeSlashCommand(snap, "switch", "agy"); cmd != nil || m.activeTaskID != task.ID || !strings.Contains(m.toast, "/fork agy --shared") {
		t.Fatalf("/switch: cmd=%v toast=%q", cmd != nil, m.toast)
	}
}

func TestKilledSessionLeavesCatalog(t *testing.T) {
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
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			s.events <- core.Event{Type: core.EventTurnDone}
		}}, nil
	})
	task, err := mgr.CreateTaskWithOptions("doomed", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "hi"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	var native string
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if s, _ := mgr.Snapshot(task.ID); s.NativeID != "" && s.Task.State == core.StateIdle {
			native = s.NativeID
			break
		}
	}
	if native == "" {
		t.Fatalf("task never got a native session id")
	}

	m := newTestModel(mgr)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	// Discovery already found the native transcript (as it would on disk).
	m.discoverRes.Sessions = []discover.Session{{
		Harness: core.HarnessClaude, SessionID: native, Title: "doomed transcript",
		Cwd: task.Cwd, UpdatedAt: time.Now().Add(-5 * time.Second),
	}}
	rowsFor := func() int {
		_, _, entries := m.buildCatalog()
		n := 0
		for _, e := range entries {
			if e.NativeID == native {
				n++
			}
		}
		return n
	}
	if n := rowsFor(); n != 1 {
		t.Fatalf("expected exactly one catalog row for the live task, got %d", n)
	}

	m.mode = modeConfirmKill
	m.killTaskID = task.ID
	m.killTaskName = "doomed"
	m.updateConfirmKill(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})

	if n := rowsFor(); n != 0 {
		t.Fatalf("killed session must leave the catalog (not reappear as a discovered session), got %d rows", n)
	}
}
