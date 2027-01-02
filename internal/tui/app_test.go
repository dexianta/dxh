package tui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/workspace"
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func stripANSI(s string) string {
	return ansiRE.ReplaceAllString(s, "")
}

type stubAdapter struct {
	h        core.Harness
	events   chan core.Event
	onSend   func(*stubAdapter, string)
	onResp   func(*stubAdapter, core.InputDecision)
	onCancel func(*stubAdapter)
}

func (s *stubAdapter) Harness() core.Harness     { return s.h }
func (s *stubAdapter) Events() <-chan core.Event { return s.events }
func (s *stubAdapter) Start(context.Context, adapter.StartOptions) (string, error) {
	return "sess-" + string(s.h), nil
}
func (s *stubAdapter) Resume(context.Context, string, adapter.StartOptions) error { return nil }
func (s *stubAdapter) Cancel(context.Context) error {
	if s.onCancel != nil {
		go s.onCancel(s)
	}
	return nil
}
func (s *stubAdapter) Respond(_ context.Context, d core.InputDecision) error {
	if s.onResp != nil {
		go s.onResp(s, d)
	}
	return nil
}
func (s *stubAdapter) Close() error { return nil }
func (s *stubAdapter) Prompt(_ context.Context, text string) error {
	if s.onSend != nil {
		go s.onSend(s, text)
	}
	return nil
}

func assertLayoutFits(t *testing.T, label, view string, width, height int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		t.Errorf("[%s] rendered %d lines, exceeds terminal height %d", label, len(lines), height)
	}
	for i, ln := range lines {
		w := lipgloss.Width(ln)
		if w > width {
			t.Errorf("[%s] line %d width %d exceeds %d: %q", label, i+1, w, width, stripANSI(ln))
		}
	}
	if os.Getenv("DXH_DUMP_FRAMES") == "1" {
		fmt.Printf("\n========== %s (%dx%d) ==========\n%s\n", label, width, height, stripANSI(view))
	}
}

func TestTUIStartupCatalogAndShortcuts(t *testing.T) {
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

	if _, err := mgr.CreateTask("alpha", core.HarnessAgy, t.TempDir()); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Startup opens straight into Catalog and triggers background scan.
	m := newTestModel(mgr)
	if m.mode != modeCatalog || !m.catalogLoading {
		t.Fatalf("expected startup modeCatalog+loading, got mode=%v loading=%v", m.mode, m.catalogLoading)
	}

	// Feed discovered sessions and enter the local task.
	m.Update(discoverDoneMsg{res: discover.Result{
		Sessions: []discover.Session{
			{Harness: core.HarnessClaude, SessionID: "cl-1", Title: "chart picker", Cwd: "/repo/myservice", Status: "idle", UpdatedAt: time.Now().Add(-5 * time.Minute)},
		},
	}})
	if m.catalogLoading {
		t.Fatalf("expected catalogLoading=false after discoverDoneMsg")
	}

	// Press Enter on first item ("alpha") -> opens chat.
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat {
		t.Fatalf("expected modeChat on Enter, got %v", m.mode)
	}

	// 1. Right arrow on empty composer focuses the top-right floating sessions panel;
	//    Left arrow unfocuses back to Chat; Left arrow in Chat opens full Catalog directly.
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if m.mode != modeChat || !m.hqSideFocused {
		t.Fatalf("expected → to focus top-right floating sessions panel, got mode=%v hqSideFocused=%v", m.mode, m.hqSideFocused)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.mode != modeChat || m.hqSideFocused {
		t.Fatalf("expected ← to unfocus floating panel back to Chat, got mode=%v hqSideFocused=%v", m.mode, m.hqSideFocused)
	}
	// Left arrow from Chat opens full Catalog directly.
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.mode != modeCatalog {
		t.Fatalf("expected ← in Chat to open modeCatalog, got %v", m.mode)
	}

	// Return to chat.
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || m.hqSideFocused {
		t.Fatalf("expected modeChat on Enter, got %v", m.mode)
	}

	// 2. Submitting literal "<-" opens Catalog and clears the buffer.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'<'}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'-'}})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeCatalog {
		t.Fatalf("expected modeCatalog after typing <-, got mode=%v hqSideFocused=%v", m.mode, m.hqSideFocused)
	}
	if len(m.inputRunes) != 0 {
		t.Fatalf("expected input cleared after <- trigger, got %q", string(m.inputRunes))
	}

	// 3. Bracketed paste containing "<-" does NOT trigger catalog navigation.
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("<-"), Paste: true})
	if m.mode != modeChat || m.hqSideFocused {
		t.Fatalf("pasted <- should stay in Chat input, got mode=%v hqSideFocused=%v", m.mode, m.hqSideFocused)
	}

	// 4. Normal Go code "ch <- 1" does NOT trigger catalog.
	m.inputRunes = nil
	m.inputPos = 0
	for _, r := range "ch <- 1" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if m.mode != modeChat || string(m.inputRunes) != "ch <- 1" {
		t.Fatalf("unexpected state mode=%v buf=%q", m.mode, string(m.inputRunes))
	}

	// 5. Focus loss stops cursor blinking; refocus restores it.
	if !m.cursorVisible() {
		t.Fatalf("expected cursor visible when focused")
	}
	m.Update(tea.BlurMsg{})
	if m.cursorVisible() {
		t.Fatalf("expected cursor hidden / not blinking when blurred")
	}
	m.Update(tickMsg(time.Now()))
	if m.cursorVisible() {
		t.Fatalf("expected cursor to stay off across ticks while blurred")
	}
	m.Update(tea.FocusMsg{})
	if !m.cursorVisible() {
		t.Fatalf("expected cursor visible again on focus")
	}

	// 6. Slash command dropdown: typing "/s" shows filtered matches, Tab completes, Enter runs /sidebar.
	m.inputRunes = nil
	m.inputPos = 0
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 28})
	dropView := m.View()
	assertLayoutFits(t, "chat-slash-dropdown-120x28", dropView, 120, 28)
	if !strings.Contains(stripANSI(dropView), "/sessions") || !strings.Contains(stripANSI(dropView), "/send") {
		t.Fatalf("expected /sessions and /send in slash dropdown:\n%s", stripANSI(dropView))
	}

	// Type "/sidebar" + Enter toggles sidebar off.
	m.inputRunes = []rune("/sidebar")
	m.inputPos = len(m.inputRunes)
	m.slashCursor = 0
	wasOpen := m.showSidebar
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.showSidebar == wasOpen {
		t.Fatalf("expected /sidebar command to toggle showSidebar")
	}
	if len(m.inputRunes) != 0 {
		t.Fatalf("expected composer cleared after /sidebar, got %q", string(m.inputRunes))
	}

	// 7. Up/Down arrow prompt history is strictly scoped per session and preserves draft.
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{
			h:      h,
			events: make(chan core.Event, 8),
			onSend: func(s *stubAdapter, _ string) {
				s.events <- core.Event{Harness: s.h, Type: core.EventTurnDone, Timestamp: time.Now()}
			},
		}, nil
	})
	snaps := mgr.SortedSnapshots()
	taskA := snaps[0].Task.ID
	taskB, _ := mgr.CreateTask("beta", core.HarnessCodex, t.TempDir())

	_ = mgr.SendPrompt(taskA, "first prompt A")
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if s, ok := mgr.Snapshot(taskA); ok && s.Task.State == core.StateIdle {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = mgr.SendPrompt(taskA, "second prompt A")
	_ = mgr.SendPrompt(taskB.ID, "only prompt B")

	m.activeTaskID = taskA
	m.inputRunes = []rune("draft A")
	m.inputPos = len(m.inputRunes)

	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if string(m.inputRunes) != "second prompt A" {
		t.Fatalf("expected newest A prompt, got %q", string(m.inputRunes))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if string(m.inputRunes) != "first prompt A" {
		t.Fatalf("expected older A prompt, got %q", string(m.inputRunes))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if string(m.inputRunes) != "second prompt A" {
		t.Fatalf("expected back to second A prompt, got %q", string(m.inputRunes))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if string(m.inputRunes) != "draft A" {
		t.Fatalf("expected original draft restored, got %q", string(m.inputRunes))
	}

	// Switch to task B -> Up must ONLY return task B's prompt, never task A's!
	m.activeTaskID = taskB.ID
	m.inputRunes = nil
	m.inputPos = 0
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if string(m.inputRunes) != "only prompt B" {
		t.Fatalf("expected session-B-scoped prompt, got %q", string(m.inputRunes))
	}

	// 8. Multi-question drawer steps cleanly from Question 1/2 -> Question 2/2 -> submits full map.
	multiReq := &core.InputRequest{
		ID:   "mq-1",
		Kind: core.InputKindQuestion,
		Questions: []core.InputQuestion{
			{
				ID:       "q1",
				Header:   "Stack",
				Question: "Which language?",
				Options: []core.InputOption{
					{ID: "Go", Label: "Go", Description: "Single binary"},
					{ID: "Rust", Label: "Rust", Description: "Max speed"},
				},
			},
			{
				ID:       "q2",
				Header:   "Storage",
				Question: "Which DB?",
				Options: []core.InputOption{
					{ID: "SQLite", Label: "SQLite"},
					{ID: "Postgres", Label: "Postgres"},
				},
			},
		},
	}
	box1 := stripANSI(m.renderPendingInputBox(multiReq, 90))
	if !strings.Contains(box1, "Question 1/2 · Stack") || !strings.Contains(box1, "[1] Go — Single binary") {
		t.Fatalf("unexpected Question 1/2 box:\n%s", box1)
	}
	m.submitQuestionAnswer(multiReq, multiReq.Questions[0], "Go", "Go")
	if m.qStepIdx != 1 || m.qAnswers["q1"] != "Go" {
		t.Fatalf("expected advance to step 1 with q1=Go, got step=%d answers=%+v", m.qStepIdx, m.qAnswers)
	}
	box2 := stripANSI(m.renderPendingInputBox(multiReq, 90))
	if !strings.Contains(box2, "Question 2/2 · Storage") {
		t.Fatalf("unexpected Question 2/2 box:\n%s", box2)
	}
}

func TestTUILayoutInvariantsAndVisualFrames(t *testing.T) {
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
			events: make(chan core.Event, 32),
			onSend: func(s *stubAdapter, text string) {
				s.events <- core.Event{Type: core.EventThinkDelta, Text: "Checking token refresh locking in auth.go"}
				s.events <- core.Event{Type: core.EventToolActivity, ToolID: "t1", ToolName: "read_file", ToolInfo: "/Users/demo/code/repo/internal/auth/refresh.go", ToolState: core.ToolCompleted}
				s.events <- core.Event{Type: core.EventToolActivity, ToolID: "t2", ToolName: "read_file", ToolInfo: "/Users/demo/code/repo/internal/auth/token.go", ToolState: core.ToolCompleted}
				s.events <- core.Event{Type: core.EventToolActivity, ToolID: "t3", ToolName: "edit_file", ToolInfo: "/Users/demo/code/repo/internal/auth/refresh.go", ToolState: core.ToolCompleted}
				s.events <- core.Event{Type: core.EventToolActivity, ToolID: "t4", ToolName: "edit_file", ToolInfo: "/Users/demo/code/repo/internal/auth/refresh_test.go", ToolState: core.ToolCompleted}
				s.events <- core.Event{Type: core.EventToolActivity, ToolID: "t5", ToolName: "edit_file", ToolInfo: "/Users/demo/code/repo/internal/auth/store.go", ToolState: core.ToolCompleted}
				s.events <- core.Event{Type: core.EventToolActivity, ToolID: "t6", ToolName: "edit_file", ToolInfo: "/Users/demo/code/repo/internal/auth/cache.go", ToolState: core.ToolCompleted}
				s.events <- core.Event{
					Type: core.EventPlanUpdate,
					Steps: []core.StepItem{
						{Title: "Inspect refresh locking", Status: "done"},
						{Title: "Wrap refresh in singleflight", Status: "done"},
						{Title: "Run race tests", Status: "in_progress"},
						{Title: "Verify build", Status: "pending"},
					},
				}
				s.events <- core.Event{Type: core.EventTextDelta, Text: "## Root Cause\n\nThe `refreshToken()` helper has **no in-flight lock**."}
				s.events <- core.Event{
					Type: core.EventInputRequest,
					InputReq: &core.InputRequest{
						ID:      "perm-1",
						Kind:    core.InputKindPermission,
						Title:   "Approve command",
						Details: "go test -race ./internal/auth/...",
					},
				}
			},
		}, nil
	})

	dir := t.TempDir()
	t1, _ := mgr.CreateTask("auth-refactor", core.HarnessAgy, dir)
	_ = mgr.SetPermissionMode(t1.ID, core.PermAsk)
	_, _ = mgr.SpawnParallelInDir(t1.ID, "api-review", core.HarnessCodex, "", "", "")

	_ = mgr.SendPrompt(t1.ID, "Check why token refresh races when two requests hit at once.")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s, ok := mgr.Snapshot(t1.ID); ok && s.PendingInput != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	m := newTestModel(mgr)
	m.activeTaskID = t1.ID

	// Verify progressive scan banner renders cleanly while agy/codex are still loading after claude finishes.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	m.Update(providerDiscoverMsg{
		harness: core.HarnessClaude,
		sessions: []discover.Session{
			{Harness: core.HarnessClaude, SessionID: "cl-700", Title: "chart picker", Cwd: "/Users/demo/code/myservice", Status: "idle", UpdatedAt: time.Now().Add(-8 * time.Minute)},
		},
	})
	if !m.catalogLoading {
		t.Fatalf("expected catalogLoading=true while agy/codex still scanning")
	}
	assertLayoutFits(t, "catalog-scanning-100x28", m.View(), 100, 28)

	m.Update(discoverDoneMsg{res: discover.Result{
		Sessions: []discover.Session{
			{Harness: core.HarnessClaude, SessionID: "cl-700", Title: "chart picker", Cwd: "/Users/demo/code/myservice", Status: "idle", UpdatedAt: time.Now().Add(-8 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "ag-2ce", Title: "agent loop improve", Cwd: "/Users/demo/code/myservice", Status: "idle", UpdatedAt: time.Now().Add(-3 * time.Minute)},
			{Harness: core.HarnessCodex, SessionID: "cx-1de", Title: "中文宽度测试", Cwd: "/Users/demo/code/myservice", Status: "idle", UpdatedAt: time.Now().Add(-12 * time.Hour)},
		},
	}})

	// Verify CJK titles align to exact same visual column width as ASCII titles.
	if w1, w2 := lipgloss.Width(padRightDisplay("中文宽度测试", 30)), lipgloss.Width(padRightDisplay("Review attached image", 30)); w1 != 30 || w2 != 30 {
		t.Fatalf("expected CJK and ASCII titles to both pad to 30 cells, got %d and %d", w1, w2)
	}

	// Catalog grouped by provider (100x28) & by folder (100x28) & narrow (80x24)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	assertLayoutFits(t, "catalog-provider-100x28", m.View(), 100, 28)

	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}}) // -> folder
	assertLayoutFits(t, "catalog-folder-100x28", m.View(), 100, 28)

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	assertLayoutFits(t, "catalog-80x24", m.View(), 80, 24)

	// Switch to Chat with an expanded Topics & Agents panel.
	m.mode = modeChat
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 28})
	m.hqSideFocused = true
	wideChat := m.View()
	assertLayoutFits(t, "chat-with-sidebar-120x28", wideChat, 120, 28)
	if !strings.Contains(stripANSI(wideChat), "◈ Topics & Agents") || strings.Contains(stripANSI(wideChat), "token-tests") {
		t.Fatalf("expected the thread’s floating box in 120x28 view:\n%s", stripANSI(wideChat))
	}
	if !strings.Contains(stripANSI(wideChat), "⣠⣄ 1 waiting") {
		t.Fatalf("expected attention badge in header")
	}

	// Alt+Down switches active session directly from chat; Ctrl+B toggles sidebar.
	m.hqSideFocused = false
	m.Update(tea.KeyMsg{Type: tea.KeyDown, Alt: true})
	if m.activeTaskID == t1.ID {
		t.Fatalf("expected Alt+Down to switch to sibling session")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp, Alt: true})
	if m.activeTaskID != t1.ID {
		t.Fatalf("expected Alt+Up to switch back to t1")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	if m.showSidebar {
		t.Fatalf("expected Ctrl+\\ to hide sidebar")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	if !m.showSidebar {
		t.Fatalf("expected second Ctrl+\\ to restore sidebar")
	}

	// Option+← (macOS sends ESC b -> alt+b) and Option+→ (alt+f) move cursor word-by-word
	// without toggling the floating sidebar!
	m.inputRunes = []rune("hello world_foo bar")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}, Alt: true})
	if !m.showSidebar || m.inputPos != 16 {
		t.Fatalf("expected alt+b (Option+←) to move word left to pos 16 without hiding sidebar, got show=%v pos=%d", m.showSidebar, m.inputPos)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyLeft, Alt: true})
	if m.inputPos != 6 {
		t.Fatalf("expected alt+left to move word left to pos 6, got %d", m.inputPos)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}, Alt: true})
	if m.inputPos != 15 {
		t.Fatalf("expected alt+f (Option+→) to move word right to pos 15, got %d", m.inputPos)
	}
	m.inputRunes = nil
	m.inputPos = 0

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	narrowView := m.View()
	assertLayoutFits(t, "chat-narrow-80x24", narrowView, 80, 24)
	if !strings.Contains(stripANSI(narrowView), "⣠⣄ 1 waiting") {
		t.Fatalf("expected attention badge preserved in narrow 80x24 header:\n%s", stripANSI(narrowView))
	}

	// New session modal
	m.openNewTaskModal(false, "", "")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	assertLayoutFits(t, "new-task-100x28", m.View(), 100, 28)
}

func TestCatalogUsesManagedSessionActivity(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	model := newTestModel(mgr)
	cwd := t.TempDir()
	completed := discover.Session{Harness: core.HarnessClaude, SessionID: "completed", Title: "Finished session", Cwd: cwd, UpdatedAt: time.Now()}
	task, err := mgr.ImportSession(context.Background(), completed, "")
	if err != nil {
		t.Fatal(err)
	}
	completed.Status = "running"
	model.discoverRes.Sessions = []discover.Session{completed, {
		Harness: core.HarnessClaude, SessionID: "outside", Title: "External session", Cwd: cwd, Status: "running", UpdatedAt: time.Now(),
	}}
	model.peekCache["claude:completed"] = discover.PeekData{
		Subagents: []core.SubagentInfo{{ID: "child", Status: "running"}}, RunningSubagents: 1,
	}

	_, _, entries := model.buildCatalog()
	if len(entries) != 2 {
		t.Fatalf("expected managed and external sessions, got %+v", entries)
	}
	for _, entry := range entries {
		if entry.TaskID == task.ID && (entry.Working || entry.Status != core.StateIdle) {
			t.Fatalf("finished managed session should be idle, got status %s and %d running subagents", entry.Status, entry.RunningSubagents)
		}
		if entry.NativeID == "outside" && !entry.Working {
			t.Fatal("external session should still use discovery activity")
		}
	}
}

func TestCatalogShowsPromptsInUnselectedRows(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	m := newTestModel(mgr)
	cwd := t.TempDir()
	m.catalogFolder = cwd
	m.catalogFolderChosen = true
	when := time.Now().Add(-3 * time.Hour)
	transcript := filepath.Join(cwd, "managed.jsonl")
	if err := os.WriteFile(transcript, []byte(`{"type":"user","message":{"content":"Did the load\ntest pass?"}}`+"\n"+
		`{"type":"assistant","message":{"content":[{"type":"text","text":"It passed."}]}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	managed := discover.Session{Harness: core.HarnessClaude, SessionID: "managed", Title: "Load testing", Cwd: cwd, Transcript: transcript, UpdatedAt: when}
	if _, err := mgr.ImportSession(context.Background(), managed, ""); err != nil {
		t.Fatal(err)
	}
	managed.PromptPreview = "Stale prompt from discovery"
	m.discoverRes.Sessions = []discover.Session{
		managed,
		{Harness: core.HarnessCodex, SessionID: "native", Title: "Dashboard", Cwd: cwd, PromptPreview: "Should the chart use UTC?", UpdatedAt: when},
		{Harness: core.HarnessAgy, SessionID: "summary", Title: "Background checks", Cwd: cwd, Summary: "All checks passed", UpdatedAt: when},
	}
	m.width, m.height = 160, 24
	view := m.View()
	assertLayoutFits(t, "catalog with prompt previews", view, m.width, m.height)
	plain := stripANSI(view)
	for title, prompt := range map[string]string{
		"Load testing":      "Did the load test pass?",
		"Dashboard":         "Should the chart use UTC?",
		"Background checks": "All checks passed",
	} {
		found := false
		for _, line := range strings.Split(plain, "\n") {
			if strings.Contains(line, title) && strings.Contains(line, prompt) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected %q and %q on the same row:\n%s", title, prompt, plain)
		}
	}
	if strings.Contains(plain, "Stale prompt from discovery") {
		t.Fatalf("discovery preview overrode live history:\n%s", plain)
	}
	_, _, entries := m.buildCatalog()
	for _, entry := range entries {
		row := strings.Join(m.renderCatalogRowLines(entry, false, "✦", "recent", 52), "\n")
		assertLayoutFits(t, "narrow catalog row with prompt preview", row, 52, 1)
	}
}

func TestCatalogFolderTabsInboxAndPeekPane(t *testing.T) {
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

	m := newTestModel(mgr)
	m.width = 160
	m.height = 34

	now := time.Now()
	m.Update(discoverDoneMsg{res: discover.Result{
		Sessions: []discover.Session{
			{
				Harness: core.HarnessAgy, SessionID: "agy-q", Title: "UI fixes", Cwd: "/Users/demo/code/myservice",
				Status: "idle", Model: "gemini-4-neon-high", NeedsReply: true,
				Summary: "Toggle in Page settings or per Supertable?", UpdatedAt: now.Add(-2 * time.Minute),
			},
			{
				Harness: core.HarnessAgy, SessionID: "agy-sub", Title: "refactor", Cwd: "/Users/demo/code/docs-site",
				Status: "running", Model: "gemini-4-neon-high", RunningSubagents: 2,
				Summary: "2 subagents · Sheet (edit_file), Doc (run_command)",
				Subagents: []core.SubagentInfo{
					{ID: "s1", Role: "Sheet Engineer", Status: "running", Activity: "edit_file sheet.ts", UpdatedAt: now},
					{ID: "s2", Role: "Doc Engineer", Status: "running", Activity: "run_command npm test", UpdatedAt: now},
				},
				UpdatedAt: now.Add(-10 * time.Second),
			},
			{
				Harness: core.HarnessCodex, SessionID: "cdx-old", Title: "staging deploy", Cwd: "/Users/demo/code/myservice",
				Status: "idle", UpdatedAt: now.Add(-24 * time.Hour),
			},
		},
	}})

	// Startup lands on the global "All" inbox ("") so YOUR TURN & WORKING across every project are immediately visible!
	if m.catalogFolder != "" {
		t.Fatalf("expected startup on global All inbox (''), got %q", m.catalogFolder)
	}

	// Tab steps from All -> docs-site -> myservice!
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if m.catalogFolder != "/Users/demo/code/docs-site" {
		t.Fatalf("expected first Tab from All to switch to '/Users/demo/code/docs-site', got %q", m.catalogFolder)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if m.catalogFolder != "/Users/demo/code/myservice" {
		t.Fatalf("expected second Tab to switch to '/Users/demo/code/myservice', got %q", m.catalogFolder)
	}

	// Seed Peek cache for myservice's top session so the right-hand Peek pane renders full exchange.
	m.Update(peekLoadedMsg{
		key: "agy:agy-q",
		data: discover.PeekData{
			Model:         "gemini-4-neon-high",
			LastUser:      "ok, basically a new mode for the supertable?",
			LastAssistant: "Yes — opt-in manual save mode. Want me to toggle it in Page settings or per Supertable?",
			NeedsReply:    true,
			Steps: []core.StepItem{
				{Title: "Add save_mode schema", Status: "done"},
				{Title: "Build frontend save bar", Status: "in_progress"},
			},
			UpdatedAt: now,
		},
	})

	view := m.View()
	assertLayoutFits(t, "cockpit-project-myservice-160x34", view, 160, 34)
	plain := stripANSI(view)
	for _, want := range []string{"docs-site", "myservice", "All (3)", "NEEDS YOU", "RECENT", "UI fixes", "Toggle in Page settings", "LAST EXCHANGE", "STEPS (1/2)"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in myservice-focused cockpit view:\n%s", want, plain)
		}
	}
	// Crucially: docs-site's "refactor" session must NOT leak into myservice's list!
	if strings.Contains(plain, "2 subagents · Sheet") {
		t.Fatalf("expected myservice view NOT to mix docs-site sessions:\n%s", plain)
	}

	// Space marks top YOUR TURN session seen -> removes it from YOUR TURN into RECENT!
	m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	_, groupsAfterSeen, _ := m.buildCatalog()
	for _, g := range groupsAfterSeen {
		if g.Kind == "your_turn" {
			t.Fatalf("expected YOUR TURN empty after marking seen, got %+v", g.Entries)
		}
	}

	// * pins the selected session: it stays out of YOUR TURN (a pin is a marker, not a
	// blocker) and ranks first in RECENT.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'*'}})
	_, groupsAfterPin, _ := m.buildCatalog()
	foundPinned := false
	for _, g := range groupsAfterPin {
		if g.Kind == "your_turn" {
			t.Fatalf("a pin must not put a session in YOUR TURN, got %+v", g.Entries)
		}
		if g.Kind == "recent" && len(g.Entries) > 0 && g.Entries[0].Pinned {
			foundPinned = true
		}
	}
	if !foundPinned {
		t.Fatalf("expected pinned session first in RECENT, got %+v", groupsAfterPin)
	}

	// 0 switches to All projects view when explicitly requested.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'0'}})
	if m.catalogFolder != "" {
		t.Fatalf("expected 0 to switch to All, got %q", m.catalogFolder)
	}

	// Verify exact Peek breakpoint width (116x28) and narrow non-Peek width (80x24) both fit cleanly.
	m.width = 116
	m.height = 28
	assertLayoutFits(t, "cockpit-breakpoint-116x28", m.View(), 116, 28)
	m.width = 80
	m.height = 24
	assertLayoutFits(t, "cockpit-narrow-80x24", m.View(), 80, 24)

	// Verify worktree + Codex scratch folder rollup and global / search across projects.
	if got := projectRootForTab("/Users/demo/code/docs-site/.claude/worktrees/dev"); got != "/Users/demo/code/docs-site" {
		t.Fatalf("expected worktree rolled up to docs-site, got %q", got)
	}
	if got := projectRootForTab("/Users/demo/Documents/Codex/2026-12-01/is-t"); got != "/Users/demo/Documents/Codex" {
		t.Fatalf("expected Codex date dir rolled up to Codex, got %q", got)
	}
	// Search under one folder is scoped to just that folder; All searches across every project.
	m.catalogFolder = "/Users/demo/code/myservice"
	m.catalogQuery = []rune("refactor")
	_, _, scopedFlat := m.buildCatalog()
	if len(scopedFlat) != 0 {
		t.Fatalf("expected / search under myservice to exclude 'refactor' from other folders, got %+v", scopedFlat)
	}
	m.catalogFolder = ""
	_, _, searchFlat := m.buildCatalog()
	if len(searchFlat) != 1 || searchFlat[0].Title != "refactor" {
		t.Fatalf("expected / search on All to find 'refactor' across projects, got %+v", searchFlat)
	}

	// Verify borderless inline slash commands & inline /model panel below composer (pushing input up, no popup).
	task, err := mgr.CreateTask("inline-cfg", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	m.width = 120
	m.height = 28
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.inputRunes = []rune("/")
	m.inputPos = 1
	slashView := m.View()
	assertLayoutFits(t, "chat-inline-slash-120x28", slashView, 120, 28)
	plainSlash := stripANSI(slashView)
	if strings.Index(plainSlash, "> /") > strings.LastIndex(plainSlash, "/model") {
		t.Fatalf("expected composer '> /' pushed ABOVE slash list, got:\n%s", plainSlash)
	}

	m.inputRunes = nil
	m.inputPos = 0
	m.prevMode = modeChat
	m.openModelModal(task)
	modelView := m.View()
	assertLayoutFits(t, "chat-inline-model-120x28", modelView, 120, 28)
	plainModel := stripANSI(modelView)
	if !strings.Contains(plainModel, "Model & Effort") || strings.Index(plainModel, "> ") > strings.Index(plainModel, "Model & Effort") {
		t.Fatalf("expected inline Model & Effort panel BELOW composer (no popup), got:\n%s", plainModel)
	}

	// Verify inline New Session from Chat (below composer, no popup border, Esc returns to Chat).
	m.mode = modeChat
	m.openNewTaskModal(false, "", task.Cwd)
	chatNewView := m.View()
	assertLayoutFits(t, "chat-inline-new-120x28", chatNewView, 120, 28)
	plainChatNew := stripANSI(chatNewView)
	idxChatComp := strings.Index(plainChatNew, "> ")
	if idxChatComp < 0 || strings.Contains(plainChatNew[idxChatComp:], "╭") {
		t.Fatalf("expected zero popup border in inline New Session:\n%s", plainChatNew)
	}
	if !strings.Contains(plainChatNew, "New Session") || idxChatComp > strings.Index(plainChatNew, "New Session") {
		t.Fatalf("expected inline New Session BELOW composer in Chat, got:\n%s", plainChatNew)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc from Chat-opened New Session to return to modeChat, got %v", m.mode)
	}

	// Verify inline New Session from Catalog (below divider, folder bar stays visible, zero popup).
	m.mode = modeCatalog
	m.catalogFolder = "/Users/demo/code/myservice"
	m.catalogQuery = nil
	m.width = 120
	m.height = 28
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	catNewView := m.View()
	assertLayoutFits(t, "catalog-inline-new-120x28", catNewView, 120, 28)
	plainCatNew := stripANSI(catNewView)
	if strings.Contains(plainCatNew, "╭") {
		t.Fatalf("expected zero popup border in Catalog inline New Session:\n%s", plainCatNew)
	}
	if !strings.Contains(plainCatNew, "myservice") || !strings.Contains(plainCatNew, "New Session") || strings.Index(plainCatNew, "myservice") > strings.Index(plainCatNew, "New Session") {
		t.Fatalf("expected Catalog folder bar above inline New Session panel, got:\n%s", plainCatNew)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeCatalog {
		t.Fatalf("expected Esc from Catalog-opened New Session to return to modeCatalog, got %v", m.mode)
	}

	// Verify inline Help (?) and ConfirmKill (no popup borders).
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	helpView := m.View()
	assertLayoutFits(t, "catalog-inline-help-120x28", helpView, 120, 28)
	if strings.Contains(stripANSI(helpView), "╭") {
		t.Fatalf("expected zero popup border in inline Help:\n%s", stripANSI(helpView))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	m.mode = modeChat
	m.prevMode = modeChat
	m.killTaskID = task.ID
	m.killTaskName = task.Name
	m.mode = modeConfirmKill
	killView := m.View()
	assertLayoutFits(t, "chat-inline-kill-120x28", killView, 120, 28)
	plainKill := stripANSI(killView)
	idxKillComp := strings.Index(plainKill, "> ")
	if idxKillComp < 0 || strings.Contains(plainKill[idxKillComp:], "╭") || !strings.Contains(plainKill, "Kill & archive session?") {
		t.Fatalf("expected borderless inline Kill panel:\n%s", plainKill)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc from Chat-opened Kill confirm to return to modeChat, got %v", m.mode)
	}

	// Verify Ctrl+U / Ctrl+D edit composer text instead of scrolling page up/down.
	m.scrollFromBottom = 0
	m.inputRunes = []rune("hello world")
	m.inputPos = 6 // right before "world"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if got := string(m.inputRunes); got != "world" || m.inputPos != 0 || m.scrollFromBottom != 0 {
		t.Fatalf("expected Ctrl+U to delete to start of line without scrolling, got text=%q pos=%d scroll=%d", got, m.inputPos, m.scrollFromBottom)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	if got := string(m.inputRunes); got != "orld" || m.scrollFromBottom != 0 {
		t.Fatalf("expected Ctrl+D to forward-delete without scrolling, got text=%q scroll=%d", got, m.scrollFromBottom)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	if got := string(m.inputRunes); got != "" {
		t.Fatalf("expected Ctrl+K to clear to end of line, got text=%q", got)
	}
}

func TestCatalogParkedShelfPeekAndInlineDelegate(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	proj := t.TempDir()
	now := time.Now()
	if err := st.SaveParkedItem(core.ParkedItem{
		ID:            "pk-demo",
		Title:         "Parquet Compaction Strategy",
		Note:          "revisit after deploy",
		Cwd:           proj,
		Branch:        "feat/parquet",
		SourceHarness: core.HarnessAgy,
		Content:       "# Parquet Compaction Strategy\n\n- **Keep StateDB** as source of truth\n- Implement `parquet_store.go`",
		CreatedAt:     now,
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("SaveParkedItem: %v", err)
	}

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	m := newTestModel(mgr)
	m.width = 140
	m.height = 30
	m.catalogFolder = catalogTabNotes

	catView := m.View()
	assertLayoutFits(t, "catalog-parked-peek-140x30", catView, 140, 30)
	plain := stripANSI(catView)
	for _, want := range []string{"PARKED", "Parquet Compaction Strategy", "revisit after deploy", "Keep StateDB", "parquet_store.go"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in Catalog parked shelf & Peek pane:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "**") {
		t.Fatalf("expected rendered Markdown in parked Peek pane without raw **:\n%s", plain)
	}

	// Press Enter on parked brief -> opens borderless inline Delegate panel (zero popup).
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	delView := m.View()
	assertLayoutFits(t, "catalog-parked-delegate-140x30", delView, 140, 30)
	plainDel := stripANSI(delView)
	if strings.Contains(plainDel, "╭") || !strings.Contains(plainDel, "Delegate Parked Discussion") {
		t.Fatalf("expected borderless inline Delegate Parked Discussion panel:\n%s", plainDel)
	}

	// Choose harness 2 (codex) and press Enter -> spawns delegated codex session in Chat!
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat {
		t.Fatalf("expected modeChat after delegating parked brief, got %v", m.mode)
	}
	snap, ok := mgr.Snapshot(m.activeTaskID)
	if !ok || snap.Task.ActiveHarness != core.HarnessCodex || !snap.PendingHandoff {
		t.Fatalf("expected delegated codex task with pendingHandoff, got ok=%v snap=%+v", ok, snap.Task)
	}
}

func TestChatSubagentsBelowComposer(t *testing.T) {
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

	task, err := mgr.CreateTask("pilltech-forecast", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	now := time.Now()
	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:             task.ID,
			Name:           "pilltech-forecast",
			Cwd:            task.Cwd,
			ActiveHarness:  core.HarnessAgy,
			Model:          "gemini-4-neon-xhigh",
			Effort:         "high",
			PermissionMode: core.PermAuto,
			State:          core.StateRunning,
		},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "Re-verify PillTech All SKUs forecast live"},
			{Kind: "assistant", Harness: core.HarnessAgy, Text: "Coordinating subagents to verify forecast performance and template algorithms."},
		},
		Steps: []core.StepItem{
			{Title: "Re-verify PillTech All SKUs forecast live", Status: "done"},
		},
		Subagents: []core.SubagentInfo{
			{ID: "s1", Role: "Meta-Forecast Performance Engineer", Status: "running", Activity: "read_file test_procurement.py", UpdatedAt: now},
			{ID: "s2", Role: "ML Frontend UX Researcher", Status: "done", Activity: "Survey complete; findings and prioritized report sent", UpdatedAt: now.Add(-1 * time.Minute)},
			{ID: "s3", Role: "ML Backend & Runtime Researcher", Status: "done", Activity: "Survey complete and sent to the parent agent.", UpdatedAt: now.Add(-2 * time.Minute)},
			{ID: "s4", Role: "Handbook Model Job Author", Status: "done", Activity: "Reported completion, branch/commit details, edit summary", UpdatedAt: now.Add(-3 * time.Minute)},
			{ID: "s5", Role: "Model Job Input Parameters Engineer", Status: "done", Activity: "Done — implemented, verified, committed on feat/model", UpdatedAt: now.Add(-4 * time.Minute)},
			{ID: "s6", Role: "ML Template Algorithms Engineer", Status: "done", Activity: "Implemented regression/ridge and meta_forecast/pro", UpdatedAt: now.Add(-5 * time.Minute)},
			{ID: "s7", Role: "Job Limits Override & ML Fixes Engineer", Status: "done", Activity: "Done — all changes are committed on feat/job-limits", UpdatedAt: now.Add(-6 * time.Minute)},
		},
	}

	// Ensure renderTimeline itself no longer includes the subagent tree.
	timelinePlain := stripANSI(strings.Join(renderTimeline(snap, 120, false, false, "⠋"), "\n"))
	if strings.Contains(timelinePlain, "subagent active") || strings.Contains(timelinePlain, "Meta-Forecast Performance") {
		t.Fatalf("expected subagents NOT rendered inside scrollable timeline:\n%s", timelinePlain)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID

	// Wide chat shows the rows in the floating panel. Narrow chat keeps a compact dock.
	for _, dims := range [][2]int{{140, 32}, {100, 26}, {80, 24}, {100, 18}} {
		m.width, m.height = dims[0], dims[1]
		lines := m.renderChatMainPane(snap, dims[0], "⠋")
		view := strings.Join(lines, "\n")
		label := fmt.Sprintf("chat-subagents-%dx%d", dims[0], dims[1])
		assertLayoutFits(t, label, view, dims[0], dims[1])
		if len(lines) != dims[1] {
			t.Fatalf("[%s] expected exact height %d, got %d", label, dims[1], len(lines))
		}
		below := stripANSI(strings.Join(lines[m.chatComposerTopY:], "\n"))
		if strings.Contains(below, "Meta-Forecast Performance") || !strings.Contains(below, "pilltech-forecast") {
			t.Fatalf("[%s] unexpected duplicate agent row or missing session footer:\n%s", label, below)
		}
		if dims[0] >= hqBoxMinExpandedWidth {
			if !strings.Contains(stripANSI(view), "SUB-AGENTS (7)") || strings.Contains(below, "subagent active") {
				t.Fatalf("[%s] expected the floating list only:\n%s", label, stripANSI(view))
			}
		} else if !strings.Contains(below, "1 subagent active (6 done)") {
			t.Fatalf("[%s] expected the compact dock below the composer:\n%s", label, below)
		}
	}

	// The compact dock stays pinned below the composer when narrow and scrolled.
	m.width = 100
	m.height = 28
	m.scrollFromBottom = 5
	scrolledView := strings.Join(m.renderChatMainPane(snap, 100, "⠋"), "\n")
	assertLayoutFits(t, "chat-subagents-scrolled-100x28", scrolledView, 100, 28)
	plainScrolled := stripANSI(scrolledView)
	if strings.Index(plainScrolled, " > ") > strings.Index(plainScrolled, "1 subagent active (6 done)") {
		t.Fatalf("expected subagents pinned below composer while scrolled:\n%s", plainScrolled)
	}

	// Typing while running shows the queue/side hint once below the composer, never duplicated under the dock.
	m.scrollFromBottom = 0
	m.inputRunes = []rune("s")
	m.inputPos = 1
	typingView := strings.Join(m.renderChatMainPane(snap, 100, "⠋"), "\n")
	assertLayoutFits(t, "chat-subagents-typing-running-100x28", typingView, 100, 28)
	plainTyping := stripANSI(typingView)
	const queueHint = "Enter queue · Ctrl+G side /sub"
	if got := strings.Count(plainTyping, queueHint); got != 1 {
		t.Fatalf("expected queue/side hint once (above dock, not duplicated below dock), got %d:\n%s", got, plainTyping)
	}
	if strings.Index(plainTyping, queueHint) > strings.Index(plainTyping, "1 subagent active (6 done)") {
		t.Fatalf("expected queue/side hint above subagent dock:\n%s", plainTyping)
	}

	// Opening slash dropdown temporarily takes over the below-composer slot cleanly without overflowing.
	m.scrollFromBottom = 0
	m.inputRunes = []rune("/")
	m.inputPos = 1
	slashLines := m.renderChatMainPane(snap, 120, "✦")
	slashView := strings.Join(slashLines, "\n")
	assertLayoutFits(t, "chat-subagents-slash-open-120x28", slashView, 120, 28)
	plainSlash := stripANSI(slashView)
	if !strings.Contains(plainSlash, "/model") || strings.Contains(plainSlash, "1 subagent active") {
		t.Fatalf("expected slash dropdown to occupy below-composer slot while open:\n%s", plainSlash)
	}

	// Completed native agents remain visible in the wide panel.
	m.inputRunes = nil
	m.inputPos = 0
	m.width = 120
	snap.Subagents[0].Status = "done"
	allDoneView := stripANSI(strings.Join(m.renderChatMainPane(snap, 120, "✦"), "\n"))
	if !strings.Contains(allDoneView, "SUB-AGENTS (7)") || !strings.Contains(allDoneView, "ML Frontend UX Research") ||
		strings.Contains(allDoneView, "subagent active") {
		t.Fatalf("completed agents should be available in the floating list:\n%s", allDoneView)
	}

	// Active background shell task renders spinning header + docked "1 background task running" + command below composer.
	snap.Task.State = core.StateIdle
	snap.BgTasks = []core.BgTaskInfo{
		{ID: "conv/task-9", Command: "make ci-check-frontend", UpdatedAt: now},
	}
	bgView := strings.Join(m.renderChatMainPane(snap, 120, "✦"), "\n")
	assertLayoutFits(t, "chat-bg-task-120x28", bgView, 120, 28)
	plainBg := stripANSI(bgView)
	for _, want := range []string{"pilltech-forecast  antigravity", "1 background task running", "◷ make ci-check-frontend"} {
		if !strings.Contains(plainBg, want) {
			t.Fatalf("expected %q in chat view while background task runs:\n%s", want, plainBg)
		}
	}
	m.inputRunes = []rune("/mod")
	bgWithMenu := strings.Join(m.renderChatMainPane(snap, 120, "✦"), "\n")
	assertLayoutFits(t, "chat-bg-task-slash-open-120x28", bgWithMenu, 120, 28)
	if view := stripANSI(bgWithMenu); !strings.Contains(view, "Background work running") || !strings.Contains(view, "/model") {
		t.Fatalf("expected background status while the command menu covers the dock:\n%s", view)
	}
	m.inputRunes = nil
	snap.BgTasks = nil

	// Verify breathing-star spinner frames are strictly 1-cell wide and semantic activity icons format cleanly.
	for _, f := range spinnerFrames {
		if w := lipgloss.Width(f); w != 1 {
			t.Fatalf("expected spinner frame %q to have width 1, got %d", f, w)
		}
	}
	for _, tc := range [][2]string{
		{"Running · execute: DXH_TASK_ID=1 go test", "⌘ DXH_TASK_ID=1 go test"},
		{"Running · edit_file /repo/app.go", "✎ app.go"},
		{"Running · read_file /repo/store.go", "◎ store.go"},
		{"Bg · go test -race ./...", "◷ go test -race ./..."},
		{"Thinking...", "✦ thinking…"},
		{"External · thinking…", "✦ thinking…"},
		{"2 subagents · Sheet", "◈ 2 subagents · Sheet"},
	} {
		if got := formatCompactActivity(tc[0]); got != tc[1] {
			t.Fatalf("formatCompactActivity(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}

func TestChatParkedShelfDrawerAndPickup(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projA := t.TempDir()
	projB := t.TempDir()
	now := time.Now()
	if err := st.SaveParkedItem(core.ParkedItem{
		ID:            "pk-parquet",
		Title:         "Parquet Compaction Strategy",
		Note:          "revisit after deploy",
		Cwd:           projA,
		Branch:        "feat/parquet",
		SourceHarness: core.HarnessAgy,
		Content:       "# Parquet Compaction Strategy\n\n## Goal & Context\nMove `app_records.*` to Parquet while keeping StateDB.\n\n## Next Steps\n- Benchmark slice 1",
		CreatedAt:     now.Add(-10 * time.Minute),
		UpdatedAt:     now.Add(-10 * time.Minute),
	}); err != nil {
		t.Fatalf("SaveParkedItem 1: %v", err)
	}
	if err := st.SaveParkedItem(core.ParkedItem{
		ID:            "pk-auth",
		Title:         "Auth Token Refresh Race",
		Note:          "check middleware timeout",
		Cwd:           projA,
		Branch:        "main",
		SourceHarness: core.HarnessCodex,
		Content:       "# Auth Token Refresh Race\n\nFix concurrent 401 refresh loop in API middleware.",
		CreatedAt:     now.Add(-2 * time.Hour),
		UpdatedAt:     now.Add(-2 * time.Hour),
	}); err != nil {
		t.Fatalf("SaveParkedItem 2: %v", err)
	}
	if err := st.SaveParkedItem(core.ParkedItem{
		ID:            "pk-other",
		Title:         "Other Repo Idea",
		Cwd:           projB,
		SourceHarness: core.HarnessClaude,
		Content:       "# Other Repo Idea\n\nExplore streaming SQL.",
		CreatedAt:     now.Add(-1 * time.Minute),
		UpdatedAt:     now.Add(-1 * time.Minute),
	}); err != nil {
		t.Fatalf("SaveParkedItem 3: %v", err)
	}

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()
	mgr.SetParkedDir(t.TempDir())

	task, err := mgr.CreateTask("storage-chat", core.HarnessAgy, projA)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.width = 140
	m.height = 30

	// On a wide screen the Notes box shows only the current project's parked items.
	wideView := m.View()
	assertLayoutFits(t, "chat-parked-float-140x30", wideView, 140, 30)
	plainWide := stripANSI(wideView)
	if !strings.Contains(plainWide, "╭─ ✎ Notes (2)") || !strings.Contains(plainWide, "Parquet") || strings.Contains(plainWide, "Other Repo") {
		t.Fatalf("expected the project’s Notes and Parked items:\n%s", plainWide)
	}
	if strings.Contains(plainWide, "storage-chat     agy") {
		t.Fatalf("expected Sessions list removed from upper-right floating window:\n%s", plainWide)
	}
	if strings.Contains(plainWide, "/park or Alt+P to pick up") {
		t.Fatalf("expected no duplicate bottom passive parked dock when floating window is active:\n%s", plainWide)
	}

	// 1b. Direct focus navigation: → enters Parked & Notes directly, ↓/↑ navigates items,
	//     Left/Tab returns cleanly to Chat.
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if !m.hqSideFocused || m.hqSideTab != hqTabNotes {
		t.Fatalf("expected → to focus floating Notes/Parked directly, got focused=%v sec=%d", m.hqSideFocused, m.hqSideTab)
	}
	focusedNotesView := m.View()
	assertLayoutFits(t, "chat-parked-float-focused-140x30", focusedNotesView, 140, 30)
	plainFocusedNotes := stripANSI(focusedNotesView)
	if !strings.Contains(plainFocusedNotes, "x del") || !strings.Contains(plainFocusedNotes, "Strategy") {
		t.Fatalf("expected focused Notes/Parked float with x del hint and expanded selected title:\n%s", plainFocusedNotes)
	}
	// Up at cursor 0 stays in Notes/Parked (no sessions section above).
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !m.hqSideFocused || m.hqSideTab != hqTabNotes || m.hqNotesCursor != 0 {
		t.Fatalf("expected Up at cursor 0 to stay focused in Notes/Parked, got focused=%v sec=%d cur=%d", m.hqSideFocused, m.hqSideTab, m.hqNotesCursor)
	}
	// Down moves to item 1.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.hqNotesCursor != 1 {
		t.Fatalf("expected Down to advance cursor to 1, got %d", m.hqNotesCursor)
	}
	// Left returns focus to Chat.
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.hqSideFocused {
		t.Fatalf("expected Left to unfocus back to Chat")
	}

	// Hide floating window (Ctrl+\ / Alt+B): closes Parked/Notes cleanly,
	// with zero floating box and zero bottom-dock clutter!
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	if m.showSidebar {
		t.Fatalf("expected Ctrl+\\ to hide floating window")
	}
	hiddenView := m.View()
	assertLayoutFits(t, "chat-parked-float-hidden-140x30", hiddenView, 140, 30)
	plainHidden := stripANSI(hiddenView)
	if strings.Contains(plainHidden, "╭─ ❖ Parked") || strings.Contains(plainHidden, "3 parked") {
		t.Fatalf("expected clean chat with no floating Parked window or bottom dock after Ctrl+\\:\n%s", plainHidden)
	}
	// Restore with Ctrl+\!
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	if !m.showSidebar {
		t.Fatalf("expected second Ctrl+\\ to restore unified floating window")
	}

	// On a narrow screen, the same items collapse to a top-divider badge.
	m.width, m.height = 70, 24
	narrowView := m.View()
	assertLayoutFits(t, "chat-parked-badge-70x24", narrowView, 70, 24)
	if divider := strings.Split(stripANSI(narrowView), "\n")[1]; !strings.Contains(divider, "✎ Notes (2)") {
		t.Fatalf("expected project notes badge: %q", divider)
	}
	m.width = 140
	m.height = 30

	// 1d. Project folder tabs stay 100% pure sessions (no notes/parked at the top),
	//     while the dedicated Notes & Parked tab holds all cross-project items ranked current-project first.
	m.catalogFolder = projA
	catTabs, projGroups, _ := m.buildCatalog()
	for _, g := range projGroups {
		if g.Kind == "parked" || g.Kind == "notes" {
			t.Fatalf("expected project folder tab to contain ONLY sessions, got %q group", g.Kind)
		}
	}
	hasNotesTab := false
	for _, tab := range catTabs {
		if tab.Cwd == catalogTabNotes {
			hasNotesTab = true
		}
	}
	if !hasNotesTab {
		t.Fatalf("expected dedicated Notes & Parked tab in Catalog top bar, got %+v", catTabs)
	}
	m.catalogFolder = catalogTabNotes
	_, catGroups, _ := m.buildCatalog()
	var catParked []catalogEntry
	for _, g := range catGroups {
		if g.Kind == "parked" {
			catParked = g.Entries
		}
	}
	if len(catParked) != 3 || catParked[0].Parked.ID != "pk-parquet" || catParked[1].Parked.ID != "pk-auth" || catParked[2].Parked.ID != "pk-other" {
		t.Fatalf("expected dedicated Notes & Parked tab to keep all 3 cross-project items ranked projA first, got %+v", catParked)
	}
	m.catalogFolder = ""

	// 2. Typing "/park" + Enter opens the interactive Parked Discussions drawer below the composer.
	m.inputRunes = []rune("/park")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeParked {
		t.Fatalf("expected bare /park to open modeParked, got %v", m.mode)
	}
	drawerView := m.View()
	assertLayoutFits(t, "chat-parked-drawer-140x30", drawerView, 140, 30)
	plainDrawer := stripANSI(drawerView)
	if !strings.Contains(plainDrawer, "Parked Discussions") || strings.Index(plainDrawer, " > ") > strings.Index(plainDrawer, "Parked Discussions") {
		t.Fatalf("expected Parked Discussions drawer BELOW composer:\n%s", plainDrawer)
	}

	// 3. Pressing 'v' shows inline Markdown preview; Esc returns to list.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	previewView := m.View()
	assertLayoutFits(t, "chat-parked-preview-140x30", previewView, 140, 30)
	if !strings.Contains(stripANSI(previewView), "Benchmark slice 1") {
		t.Fatalf("expected brief preview content:\n%s", stripANSI(previewView))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeParked || m.parkSubMode != parkSubList {
		t.Fatalf("expected Esc from preview to return to parked list, got mode=%v sub=%d", m.mode, m.parkSubMode)
	}

	// 4. Pressing 'a' quick-adds a new parked topic directly into the list.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	for _, r := range "Investigate DuckDB spill" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeParked || m.parkSubMode != parkSubList {
		t.Fatalf("expected quick-add Enter to return to parked list, got mode=%v sub=%d", m.mode, m.parkSubMode)
	}
	if !strings.Contains(stripANSI(m.View()), "Investigate DuckDB spill") {
		t.Fatalf("expected newly quick-parked topic in drawer:\n%s", stripANSI(m.View()))
	}

	// 5. Pressing Enter picks up the selected parked topic directly into the current chat!
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat {
		t.Fatalf("expected Enter in parked drawer to pick up into modeChat, got %v", m.mode)
	}
	snap, ok := mgr.Snapshot(task.ID)
	if !ok || !snap.PendingHandoff {
		t.Fatalf("expected PendingHandoff armed on active chat after pickup, got ok=%v snap=%+v", ok, snap)
	}
	if !strings.Contains(stripANSI(m.View()), "Picked up parked discussion") {
		t.Fatalf("expected pickup system notice in chat timeline:\n%s", stripANSI(m.View()))
	}

	// 6. Alt+P reopens drawer; 'x' then 'y' removes selected item and returns to modeParked.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}, Alt: true})
	if m.mode != modeParked {
		t.Fatalf("expected Alt+P to open modeParked, got %v", m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if m.mode != modeConfirmKill {
		t.Fatalf("expected x to open modeConfirmKill, got %v", m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if m.mode != modeParked {
		t.Fatalf("expected confirming parked delete from drawer to return to modeParked, got %v", m.mode)
	}

	// 7. The narrow layout offers agents in the badge and compact dock.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc to close drawer back to modeChat, got %v", m.mode)
	}
	snap.Subagents = []core.SubagentInfo{
		{ID: "s1", Role: "Forecast Engineer", Status: "running", Activity: "pytest tests/", UpdatedAt: now},
	}

	m.width = 70
	m.height = 24
	narrowBoth := strings.Join(m.renderChatMainPane(snap, 70, "⠋"), "\n")
	assertLayoutFits(t, "chat-subagents-and-parked-narrow-70x24", narrowBoth, 70, 24)
	plainNarrowBoth := stripANSI(narrowBoth)
	if !strings.Contains(plainNarrowBoth, "1 subagent active") || !strings.Contains(plainNarrowBoth, "◈ 1 sub-agent") {
		t.Fatalf("expected compact sub-agent dock and clickable badge on a narrow screen:\n%s", plainNarrowBoth)
	}
	m.width = 140
	m.height = 30

	// 8. Verify /note saves a folder-associated quick note (Kind="note") and slashCommandTokenLen
	//    strictly matches only valid /commands at index 0 (never mid-sentence or file paths).
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"/note try DuckDB spill", 5},
		{"/n", 2},
		{"/", 1},
		{"hello /note mid sentence", 0},
		{" /note leading space", 0},
		{"/Users/demo/code/dxh", 0},
	} {
		if got := slashCommandTokenLen([]rune(tc.in)); got != tc.want {
			t.Fatalf("slashCommandTokenLen(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	m.inputRunes = []rune("/note explore zero-copy Arrow streaming")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	var foundNote *core.ParkedItem
	for _, p := range mgr.ListParked() {
		if p.Title == "explore zero-copy Arrow streaming" {
			pCopy := p
			foundNote = &pCopy
			break
		}
	}
	if foundNote == nil || foundNote.Kind != "note" || foundNote.Cwd != projA || foundNote.SourceTaskID != task.ID {
		t.Fatalf("expected /note saved with Kind=note and folder/session context, got %+v", foundNote)
	}
	// Verify /note items stay strictly separate from /park drawer and appear in /note drawer!
	parkItems, _, _ := m.parkedForCwd(projA)
	for _, p := range parkItems {
		if p.ID == foundNote.ID {
			t.Fatalf("expected /note NOT mixed into /park list, got %+v", p)
		}
	}
	noteItems, _, _ := m.notesForCwd(projA)
	if len(noteItems) != 1 || noteItems[0].ID != foundNote.ID {
		t.Fatalf("expected 1 note in notesForCwd, got %+v", noteItems)
	}
	// Verify both Parked (❖) and Notes (✎) appear together in the unified floating window!
	bothFloatView := m.View()
	assertLayoutFits(t, "chat-parked-and-notes-float-140x30", bothFloatView, 140, 30)
	plainBothFloat := stripANSI(bothFloatView)
	if !strings.Contains(plainBothFloat, "╭─ ✎ Notes (3)") || !strings.Contains(plainBothFloat, "✎ explore zero-") {
		t.Fatalf("expected both parked ideas and saved /note inside unified floating window:\n%s", plainBothFloat)
	}
}

func TestCatalogFolderPickerLeftRightMode(t *testing.T) {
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

	m := newTestModel(mgr)
	m.width = 120
	m.height = 28

	now := time.Now()
	m.Update(discoverDoneMsg{res: discover.Result{
		Sessions: []discover.Session{
			{Harness: core.HarnessAgy, SessionID: "s1", Title: "one", Cwd: "/Users/demo/code/alpha", Status: "idle", UpdatedAt: now.Add(-1 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "s2", Title: "two", Cwd: "/Users/demo/code/beta", Status: "idle", UpdatedAt: now.Add(-2 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "s3", Title: "three", Cwd: "/Users/demo/code/gamma", Status: "idle", UpdatedAt: now.Add(-3 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "s4", Title: "four", Cwd: "/Users/demo/code/delta", Status: "idle", UpdatedAt: now.Add(-4 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "s5", Title: "five", Cwd: "/Users/demo/code/epsilon", Status: "idle", UpdatedAt: now.Add(-5 * time.Minute)},
		},
	}})

	if m.catalogFolder != "" {
		t.Fatalf("expected initial startup folder to be All (''), got %q", m.catalogFolder)
	}

	// Pressing Up at cursor 0 enters Folder Bar focus mode!
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if !m.catalogFolderFocus {
		t.Fatalf("expected Up at cursor 0 to enter catalogFolderFocus")
	}
	focusView := m.View()
	assertLayoutFits(t, "catalog-folder-focus-120x28", focusView, 120, 28)
	plainFocus := stripANSI(focusView)
	if !strings.Contains(plainFocus, "‹ All (5) ›") || !strings.Contains(plainFocus, "←/→ pick folder") {
		t.Fatalf("expected focused All pill and ←/→ hint:\n%s", plainFocus)
	}

	// Right arrow steps forward from All -> alpha -> beta -> gamma; Left arrow steps right back to beta!
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if m.catalogFolder != "/Users/demo/code/alpha" {
		t.Fatalf("expected Right from All to move to alpha, got %q", m.catalogFolder)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if m.catalogFolder != "/Users/demo/code/beta" {
		t.Fatalf("expected second Right to move to beta, got %q", m.catalogFolder)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if m.catalogFolder != "/Users/demo/code/gamma" {
		t.Fatalf("expected third Right to move to gamma, got %q", m.catalogFolder)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.catalogFolder != "/Users/demo/code/beta" {
		t.Fatalf("expected Left to step back to beta, got %q", m.catalogFolder)
	}

	// Narrow width with sliding window around active folder still fits strictly.
	m.width = 72
	m.height = 24
	assertLayoutFits(t, "catalog-folder-focus-narrow-72x24", m.View(), 72, 24)

	// Down / Enter drops focus cleanly back to the session list while staying on beta.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.catalogFolderFocus {
		t.Fatalf("expected Down to exit catalogFolderFocus")
	}
	if m.catalogFolder != "/Users/demo/code/beta" {
		t.Fatalf("expected folder beta preserved, got %q", m.catalogFolder)
	}

	// ← (Left arrow) from Catalog session list moves focus to the top folder bar (even with an active chat task).
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if !m.catalogFolderFocus || m.mode != modeCatalog {
		t.Fatalf("expected ← in Catalog to focus top folder bar, got focus=%v mode=%v", m.catalogFolderFocus, m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.catalogFolderFocus {
		t.Fatalf("expected Down to return focus to session list")
	}

	// Esc from Chat goes to Catalog, and another Esc from Catalog toggles straight back to that active Chat.
	taskForEsc, err := mgr.CreateTask("prev-chat", core.HarnessAgy, "/Users/demo/code/alpha")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	m.activeTaskID = taskForEsc.ID
	m.mode = modeChat
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeCatalog || m.catalogFolderFocus {
		t.Fatalf("expected Esc in Chat to return to Catalog list, got mode=%v focus=%v", m.mode, m.catalogFolderFocus)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || m.activeTaskID != taskForEsc.ID {
		t.Fatalf("expected second Esc in Catalog to toggle back to active Chat, got mode=%v task=%q", m.mode, m.activeTaskID)
	}
	// Return to Catalog to continue testing folder focus shortcuts.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeCatalog {
		t.Fatalf("expected Esc back to Catalog, got mode=%v", m.mode)
	}

	// 't' toggles folder focus mode from anywhere in the list.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if !m.catalogFolderFocus {
		t.Fatalf("expected 't' to enter catalogFolderFocus")
	}
	// Left from beta -> alpha; Left from alpha wraps to All ("").
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.catalogFolder != "" {
		t.Fatalf("expected Left wrap from first tab to All (''), got %q", m.catalogFolder)
	}
	// Pressing Esc when already in folder focus (with no query) exits folder focus back to the session list.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.catalogFolderFocus || m.mode != modeCatalog {
		t.Fatalf("expected Esc in catalogFolderFocus (empty query) to exit folder focus into Catalog list, got focus=%v mode=%v", m.catalogFolderFocus, m.mode)
	}
	// Re-enter via 't', then Enter returns focus to the session list.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.catalogFolderFocus {
		t.Fatalf("expected Enter to exit catalogFolderFocus into sessions")
	}
}

func TestBelowComposerDrawersUpExitsBackUp(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	dir := t.TempDir()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()
	mgr.SetParkedDir(t.TempDir())

	task, err := mgr.CreateTask("chat-main", core.HarnessAgy, dir)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := mgr.QuickPark(task.ID, "First parked topic"); err != nil {
		t.Fatalf("QuickPark 1: %v", err)
	}
	if _, err := mgr.QuickPark(task.ID, "Second parked topic"); err != nil {
		t.Fatalf("QuickPark 2: %v", err)
	}

	m := newTestModel(mgr)
	// agy confirmed its model list for this account (otherwise the first choice is "chosen by
	// agy", which has no effort row to move to).
	agyModels := discover.DefaultProviderModels(core.HarnessAgy)
	agyModels.Live = true
	m.providerModels[core.HarnessAgy] = agyModels
	m.mode = modeChat
	m.prevMode = modeChat
	m.activeTaskID = task.ID
	m.width = 120
	m.height = 30

	// 1. Parked drawer: Down moves cursor to row 1, Up moves back to row 0, Up at row 0 returns to Chat.
	m.openParkedDrawer(dir)
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.parkCursor != 1 || m.mode != modeParked {
		t.Fatalf("expected Down to select row 1 in parked drawer, got cursor=%d mode=%v", m.parkCursor, m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.parkCursor != 0 || m.mode != modeParked {
		t.Fatalf("expected Up from row 1 to return to row 0, got cursor=%d mode=%v", m.parkCursor, m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.mode != modeChat {
		t.Fatalf("expected Up at top of parked drawer to exit back to Chat, got %v", m.mode)
	}

	// 2. Preview sub-mode: Up at scroll 0 returns to list; Esc still closes drawer from list.
	m.openParkedDrawer(dir)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	if m.parkSubMode != parkSubPreview {
		t.Fatalf("expected preview submode")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.mode != modeParked || m.parkSubMode != parkSubList {
		t.Fatalf("expected Up at scroll 0 of preview to return to parked list, got mode=%v sub=%d", m.mode, m.parkSubMode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc to also close parked drawer, got %v", m.mode)
	}

	// 3. New Session drawer: Down moves to field 1, Up back to field 0, Up at field 0 exits back to Chat.
	m.openNewTaskModal(false, "", dir)
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.newField != 1 {
		t.Fatalf("expected newField=1, got %d", m.newField)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.newField != 0 || m.mode != modeNewTask {
		t.Fatalf("expected Up to return to field 0, got field=%d mode=%v", m.newField, m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.mode != modeChat {
		t.Fatalf("expected Up at top of New Session drawer to return to Chat, got %v", m.mode)
	}

	// 4. Model drawer: Down -> Effort (1), Up -> Model (0), Up -> Chat.
	m.openModelModal(task)
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.modelField != 1 {
		t.Fatalf("expected modelField=1, got %d", m.modelField)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.modelField != 0 || m.mode != modeSelectModel {
		t.Fatalf("expected Up to return to modelField=0, got field=%d mode=%v", m.modelField, m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.mode != modeChat {
		t.Fatalf("expected Up at top of Model drawer to return to Chat, got %v", m.mode)
	}

	// 5. Single-row drawers (Rename, Confirm Kill, Help): Up immediately goes back up to Chat.
	for _, tc := range []struct {
		name  string
		setup func()
	}{
		{"rename", func() { m.prevMode = modeChat; m.mode = modeRename; m.renameTaskID = task.ID }},
		{"confirmKill", func() { m.prevMode = modeChat; m.mode = modeConfirmKill; m.killTaskID = task.ID }},
		{"help", func() { m.prevMode = modeChat; m.mode = modeHelp }},
	} {
		tc.setup()
		m.Update(tea.KeyMsg{Type: tea.KeyUp})
		if m.mode != modeChat {
			t.Fatalf("%s drawer: expected Up to return to Chat, got %v", tc.name, m.mode)
		}
	}
}

func TestGitStatusUnreadFloatCopyAndFind(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	dir := t.TempDir()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	t1, err := mgr.CreateTask("active-chat", core.HarnessAgy, dir)
	if err != nil {
		t.Fatalf("CreateTask t1: %v", err)
	}
	t2, err := mgr.CreateTask("parallel-finished", core.HarnessCodex, dir)
	if err != nil {
		t.Fatalf("CreateTask t2: %v", err)
	}
	_ = t2
	now := time.Now()

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = t1.ID
	m.width = 140
	m.height = 30

	// Inject cached git status (main*) and verify footer below composer displays "(main*)".
	m.Update(gitStatusMsg{Cwd: filepath.Clean(dir), Branch: "main", Dirty: true})
	chatView := m.View()
	assertLayoutFits(t, "chat-git-branch-unread-140x30", chatView, 140, 30)
	plainChat := stripANSI(chatView)
	if !strings.Contains(plainChat, "(main*)") {
		t.Fatalf("expected git branch + dirty indicator '(main*)' in bottom footer:\n%s", plainChat)
	}
	// Unread detection still flags the finished parallel session (surfaced in Catalog & status).
	if s2, ok := mgr.Snapshot(t2.ID); !ok {
		t.Fatalf("expected finished parallel session snapshot")
	} else if u, _ := m.sessionUnreadOrQuestion(s2); !u {
		t.Fatalf("expected finished parallel session to be marked unread")
	}
	// When short commit hash is present, footer renders "(main@e065de3*)" cleanly.
	m.Update(gitStatusMsg{Cwd: filepath.Clean(dir), Branch: "main", Hash: "e065de3", Dirty: true})
	hashView := m.View()
	assertLayoutFits(t, "chat-git-branch-hash-140x30", hashView, 140, 30)
	plainHash := stripANSI(hashView)
	if !strings.Contains(plainHash, "(main@e065de3*)") {
		t.Fatalf("expected git branch + short hash '(main@e065de3*)' in bottom footer:\n%s", plainHash)
	}
	hashLines := strings.Split(plainHash, "\n")
	footerRow := hashLines[len(hashLines)-2]
	if strings.Index(footerRow, "antigravity") > strings.Index(footerRow, "(main@e065de3*)") {
		t.Fatalf("expected git branch to appear to the right of harness in footer, got %q", footerRow)
	}
	if br, h, d := workspace.ParseGitPorcelainV2("# branch.oid e065de3f30a06d8dc4\n# branch.head feat/ui\n1 .M N... 100644 100644 100644 abc def a.go\n"); br != "feat/ui" || h != "e065de3" || !d {
		t.Fatalf("unexpected parseGitPorcelainV2 result: branch=%q hash=%q dirty=%v", br, h, d)
	}
	if br, h, d := workspace.ParseGitPorcelainV2("# branch.oid (initial)\n# branch.head main\n"); br != "main" || h != "" || d {
		t.Fatalf("unexpected unborn repo parseGitPorcelainV2 result: branch=%q hash=%q dirty=%v", br, h, d)
	}
	if br, h, d := workspace.ParseGitPorcelainV2("# branch.oid 1234567890abcdef\n# branch.head (detached)\n"); br != "detached" || h != "1234567" || d {
		t.Fatalf("unexpected detached parseGitPorcelainV2 result: branch=%q hash=%q dirty=%v", br, h, d)
	}

	// 2. Test /copy (last assistant reply + code blocks) with mocked clipboardWriter.
	origClip := clipboardWriter
	var copied []string
	clipboardWriter = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	defer func() { clipboardWriter = origClip }()

	replySnap := manager.TaskSnapshot{
		Task: t1,
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "show commands", Timestamp: now.Add(-2 * time.Minute)},
			{Kind: "assistant", Text: "First block:\n```bash\necho first\n```\nSecond block:\n```go\nfmt.Println(\"second\")\n```\nNeedle alpha line.", Timestamp: now.Add(-1 * time.Minute)},
		},
	}
	m.executeCopyCommand(replySnap, "")
	if len(copied) != 1 || !strings.Contains(copied[0], "Needle alpha line.") {
		t.Fatalf("expected /copy to copy full last assistant reply, got %+v", copied)
	}
	m.executeCopyCommand(replySnap, "code")
	if len(copied) != 2 || copied[1] != "fmt.Println(\"second\")" {
		t.Fatalf("expected /copy code to copy newest code block, got %+v", copied)
	}
	m.executeCopyCommand(replySnap, "2")
	if len(copied) != 3 || copied[2] != "echo first" {
		t.Fatalf("expected /copy 2 to copy 2nd-newest code block, got %+v", copied)
	}

	// 3. Test inline /find drawer + match marking + Esc close.
	_, _ = st.AppendEvent(core.Event{TaskID: t1.ID, Type: core.EventTextDelta, Text: "Alpha line one\nBeta line two\nAlpha line three", Timestamp: now})
	// Re-open manager to hydrate the timeline cleanly for /find testing.
	mgr2, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	defer mgr2.Close()
	m.mgr = host.Wrap(mgr2, host.WrapOptions{}).Connect()
	m.openFindDrawer("alpha")
	if m.mode != modeFind || m.findTotalMatches != 2 {
		t.Fatalf("expected modeFind with 2 matches for 'alpha', got mode=%v matches=%d", m.mode, m.findTotalMatches)
	}
	findView := m.View()
	assertLayoutFits(t, "chat-find-drawer-140x30", findView, 140, 30)
	plainFind := stripANSI(findView)
	if !strings.Contains(plainFind, "/grep") || !strings.Contains(plainFind, "1/2") {
		t.Fatalf("expected inline /grep bar with 1/2 match counter:\n%s", plainFind)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.findMatchIdx != 1 {
		t.Fatalf("expected Enter in /find to advance to match 2 (idx=1), got %d", m.findMatchIdx)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc to close /find back to modeChat, got %v", m.mode)
	}
}

func TestBrandHeaderAndInteractiveQuestionDrawer(t *testing.T) {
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

	var gotDecision core.InputDecision
	var gotDecisionCh = make(chan core.InputDecision, 2)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{
			h:      h,
			events: make(chan core.Event, 16),
			onSend: func(s *stubAdapter, text string) {
				s.events <- core.Event{
					Type: core.EventInputRequest,
					InputReq: &core.InputRequest{
						ID:   "q-ux-1",
						Kind: core.InputKindQuestion,
						Questions: []core.InputQuestion{
							{
								ID:       "q1",
								Header:   "Header style",
								Question: "Which app header style do you prefer?",
								Options: []core.InputOption{
									{ID: "opt1", Label: "(Recommended) ◈ DXH — purple hub icon + bold uppercase wordmark with a very long description that wraps cleanly"},
									{ID: "opt2", Label: "[◈ DXH] — solid purple badge chip"},
								},
								AllowText: true,
							},
							{
								ID:          "q2",
								Header:      "Targets",
								Question:    "Which surfaces should be updated?",
								MultiSelect: true,
								Options: []core.InputOption{
									{ID: "Catalog", Label: "Catalog"},
									{ID: "Chat", Label: "Chat"},
									{ID: "Shortcuts", Label: "Shortcuts"},
								},
								AllowText: true,
							},
						},
						AllowTxt: true,
					},
				}
			},
			onResp: func(s *stubAdapter, d core.InputDecision) {
				gotDecisionCh <- d
				s.events <- core.Event{Type: core.EventTextDelta, Text: "Applied."}
				s.events <- core.Event{Type: core.EventTurnDone}
			},
		}, nil
	})

	task, err := mgr.CreateTask("dxh-polish", core.HarnessAgy, "/Users/demo/code/dxh")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	// 1. Catalog header renders distinct "❯ DXH v<version>" brand mark.
	catView := m.View()
	assertLayoutFits(t, "catalog-brand-100x30", catView, 100, 30)
	wantBrand := "❯ DXH v" + strings.TrimPrefix(core.Version, "v")
	if !strings.Contains(stripANSI(catView), wantBrand) {
		t.Fatalf("expected catalog header to show %q brand, got:\n%s", wantBrand, stripANSI(catView))
	}

	// Open chat and trigger the multi-step question drawer.
	m.mode = modeChat
	m.activeTaskID = task.ID
	if err := mgr.SendPrompt(task.ID, "style header"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s, ok := mgr.Snapshot(task.ID); ok && s.PendingInput != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 2. Chat header renders "❯ DXH" and bottom question drawer fits cleanly with wrapped option text.
	chatView := m.View()
	assertLayoutFits(t, "chat-question-drawer-100x30", chatView, 100, 30)
	plainChat := stripANSI(chatView)
	if !strings.Contains(plainChat, "❯ DXH") {
		t.Fatalf("expected chat header to show ❯ DXH brand, got:\n%s", plainChat)
	}
	if !strings.Contains(plainChat, "Question 1/2 · Header style") || !strings.Contains(plainChat, "Or type a custom answer…") {
		t.Fatalf("expected interactive question drawer and composer hint, got:\n%s", plainChat)
	}
	if len(m.qOptHits) != 2 {
		t.Fatalf("expected 2 clickable option hitboxes, got %d", len(m.qOptHits))
	}

	// 3. Guard against sending image attachments while answering a text-only question.
	m.attachments = []core.Attachment{{Name: "shot.png", Path: "/tmp/shot.png", MimeType: "image/png"}}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.toast, "Clear image attachment") {
		t.Fatalf("expected toast blocking image attachment on question answer, got %q", m.toast)
	}
	m.attachments = nil

	// 4. Down arrow selects option 2, Enter advances to step 2.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.qOptionIdx != 1 {
		t.Fatalf("expected qOptionIdx=1 after Down, got %d", m.qOptionIdx)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.qStepIdx != 1 {
		t.Fatalf("expected advance to step 1, got %d", m.qStepIdx)
	}

	// 5. Left arrow steps back to step 1 and restores previously selected cursor (1).
	m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if m.qStepIdx != 0 || m.qOptionIdx != 1 {
		t.Fatalf("expected step back to (0,1), got (%d,%d)", m.qStepIdx, m.qOptionIdx)
	}

	// 6. Mouse click on first option submits step 1 and advances to step 2.
	_ = m.View()
	m.Update(tea.MouseMsg{X: 10, Y: m.qOptHits[0].yStart, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.qStepIdx != 1 {
		t.Fatalf("expected mouse click on option 0 to advance to step 1, got %d", m.qStepIdx)
	}

	// 7. Multi-select step 2: Space toggles option 0, Down + Space toggles option 1, Enter submits both.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	step2View := stripANSI(m.View())
	if !strings.Contains(step2View, "[✓]") || !strings.Contains(step2View, "submit (2)") {
		t.Fatalf("expected multi-select checkboxes and submit (2) hint, got:\n%s", step2View)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	select {
	case gotDecision = <-gotDecisionCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for question decision")
	}
	if gotDecision.Answers["q2"] != "Catalog, Chat" {
		t.Fatalf("expected multi-select answer 'Catalog, Chat', got %+v", gotDecision.Answers)
	}
	if !strings.HasPrefix(gotDecision.Answers["q1"], "(Recommended) ◈ DXH") {
		t.Fatalf("expected q1 answer from clicked option 0, got %+v", gotDecision.Answers)
	}
}

func TestLinkHoverPointerAndNativeMouseRestore(t *testing.T) {
	// 1. Verify OSC 22 formatting both direct and wrapped in tmux DCS passthrough.
	if got := formatPointerShapeSeq("pointer", false); got != "\x1b]22;pointer\x1b\\" {
		t.Fatalf("direct OSC 22 mismatch: %q", got)
	}
	if got := formatPointerShapeSeq("pointer", true); got != "\x1bPtmux;\x1b\x1b]22;pointer\x1b\x1b\\\x1b\\" {
		t.Fatalf("tmux DCS passthrough OSC 22 mismatch: %q", got)
	}

	var ptrBuf bytes.Buffer
	pointerShapeMu.Lock()
	origWriter := pointerShapeWriter
	pointerShapeWriter = &ptrBuf
	pointerShapeMu.Unlock()
	defer func() {
		pointerShapeMu.Lock()
		pointerShapeWriter = origWriter
		pointerShapeMu.Unlock()
	}()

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

	task, err := mgr.CreateTask("link-hover", core.HarnessAgy, "/Users/demo/code/dxh")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	now := time.Now()
	_, _ = st.AppendEvent(core.Event{
		TaskID:    task.ID,
		Harness:   core.HarnessAgy,
		Type:      core.EventTextDelta,
		Text:      "Open [app.go](file:///Users/demo/code/dxh/internal/tui/app.go) to inspect.",
		Timestamp: now,
	})
	mgr2, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	defer mgr2.Close()

	m := newTestModel(mgr2)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	_ = m.View()

	// Locate the rendered link cell coordinates.
	linkY, linkX := -1, -1
	for y, ln := range m.lastFrameLines {
		plain := stripANSI(ln)
		if idx := strings.Index(plain, "app.go"); idx >= 0 {
			linkY = y
			linkX = idx + 2
			break
		}
	}
	if linkY < 0 {
		t.Fatalf("could not find rendered link in frame:\n%s", stripANSI(strings.Join(m.lastFrameLines, "\n")))
	}

	// 2. Hovering onto link sets pointer cursor once and highlights the link without changing width.
	m.Update(tea.MouseMsg{X: linkX, Y: linkY, Action: tea.MouseActionMotion, Button: tea.MouseButtonNone})
	if !m.hoverPointer || m.hoverLinkURL != "file:///Users/demo/code/dxh/internal/tui/app.go" {
		t.Fatalf("expected hoverPointer=true and hoverLinkURL set, got ptr=%v url=%q", m.hoverPointer, m.hoverLinkURL)
	}
	firstLen := ptrBuf.Len()
	if !strings.Contains(ptrBuf.String(), "]22;pointer") {
		t.Fatalf("expected OSC 22 pointer sequence written, got %q", ptrBuf.String())
	}
	// Moving within the same link must not spam additional pointer sequences.
	m.Update(tea.MouseMsg{X: linkX + 1, Y: linkY, Action: tea.MouseActionMotion, Button: tea.MouseButtonNone})
	if ptrBuf.Len() != firstLen {
		t.Fatalf("expected no duplicate pointer sequence while staying on link")
	}
	hoveredView := m.View()
	assertLayoutFits(t, "chat-link-hover-100x24", hoveredView, 100, 24)

	// Moving away from the link resets the pointer cursor.
	m.Update(tea.MouseMsg{X: 0, Y: linkY, Action: tea.MouseActionMotion, Button: tea.MouseButtonNone})
	if m.hoverPointer || m.hoverLinkURL != "" {
		t.Fatalf("expected hover cleared off-link, got ptr=%v url=%q", m.hoverPointer, m.hoverLinkURL)
	}
	if !strings.Contains(ptrBuf.String()[firstLen:], "]22;\x1b\\") && !strings.Contains(ptrBuf.String()[firstLen:], "]22;\x1b\x1b\\") {
		t.Fatalf("expected OSC 22 reset sequence written, got %q", ptrBuf.String()[firstLen:])
	}

	// 3. Returning from native CLI must restore mouse tracking (tea.EnableMouseAllMotion).
	_, cmd := m.Update(nativeExitMsg{})
	if cmd == nil {
		t.Fatalf("expected nativeExitMsg to return a restore command")
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("expected BatchMsg from nativeExitMsg in chat mode, got %T", msg)
	}
	wantMouse := tea.EnableMouseAllMotion()
	foundMouseRestore := false
	for _, sub := range batch {
		if sub != nil && sub() == wantMouse {
			foundMouseRestore = true
			break
		}
	}
	if !foundMouseRestore {
		t.Fatalf("expected nativeExitMsg batch to include tea.EnableMouseAllMotion")
	}
}

func TestTimelineEmptyAssistantSuppressionAndRelativeTimestamps(t *testing.T) {
	now := time.Date(2026, 12, 3, 11, 20, 0, 0, time.UTC)

	// 1. Verify human-readable relative time formatting.
	cases := []struct {
		delta time.Duration
		want  string
	}{
		{10 * time.Second, "just now"},
		{25 * time.Second, "25s ago"},
		{60 * time.Second, "1 minute ago"},
		{95 * time.Second, "2 minutes ago"},
		{10 * time.Minute, "10 minutes ago"},
		{65 * time.Minute, "1 hour ago"},
		{3 * time.Hour, "3 hours ago"},
		{30 * time.Hour, "yesterday"},
		{5 * 24 * time.Hour, "5 days ago"},
		{65 * 24 * time.Hour, "2 months ago"},
		{400 * 24 * time.Hour, "1 year ago"},
	}
	for _, tc := range cases {
		if got := formatRelativeTime(now.Add(-tc.delta), now); got != tc.want {
			t.Fatalf("formatRelativeTime(-%v) = %q, want %q", tc.delta, got, tc.want)
		}
	}
	if got := formatRelativeTime(time.Time{}, now); got != "" {
		t.Fatalf("zero timestamp should format empty, got %q", got)
	}

	// 2. Leading "\n\n" is trimmed (no blank lines under agy header), whitespace-only
	// assistant items are skipped, and relative timestamps render on user & assistant headers.
	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-rel",
			Name:          "UI improve",
			ActiveHarness: core.HarnessAgy,
			State:         core.StateIdle,
		},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Harness: core.HarnessAgy, Text: "first question", Timestamp: now.Add(-10 * time.Minute)},
			{Kind: "assistant", Harness: core.HarnessAgy, Text: "\n\n   \n", Timestamp: now.Add(-9 * time.Minute)},
			{Kind: "assistant", Harness: core.HarnessAgy, Text: "\n\nActual answer here.\n\n", Timestamp: now.Add(-2 * time.Minute)},
		},
	}

	lines := renderTimelineAt(snap, 100, false, false, "⠋", now)
	plain := make([]string, len(lines))
	for i, ln := range lines {
		plain[i] = stripANSI(ln)
	}
	joined := strings.Join(plain, "\n")
	if !strings.Contains(joined, "You · 10 minutes ago") {
		t.Fatalf("expected relative timestamp on user header, got:\n%s", joined)
	}
	if !strings.Contains(joined, "agy · 2 minutes ago") {
		t.Fatalf("expected relative timestamp on assistant header, got:\n%s", joined)
	}
	if strings.Contains(joined, "9 minutes ago") {
		t.Fatalf("expected whitespace-only assistant block to be skipped, got:\n%s", joined)
	}
	// Verify live progression in Model.View() across tickMsg ticks without user input.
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
		return &stubAdapter{h: h, events: make(chan core.Event, 8)}, nil
	})
	liveTask, err := mgr.CreateTask("live-ts", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(liveTask.ID, "ping"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	liveSnap, _ := mgr.Snapshot(liveTask.ID)
	msgTS := liveSnap.Timeline[0].Timestamp

	lm := newTestModel(mgr)
	lm.mode = modeChat
	lm.setActiveTask(liveTask.ID)
	lm.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	lm.Update(tickMsg(msgTS.Add(5 * time.Second)))
	if v := stripANSI(lm.View()); !strings.Contains(v, "You · just now") {
		t.Fatalf("expected 'just now' at +5s, got:\n%s", v)
	}
	lm.Update(tickMsg(msgTS.Add(30 * time.Second)))
	if v := stripANSI(lm.View()); !strings.Contains(v, "You · 30s ago") {
		t.Fatalf("expected live '30s ago' at +30s, got:\n%s", v)
	}
	lm.Update(tickMsg(msgTS.Add(65 * time.Second)))
	if v := stripANSI(lm.View()); !strings.Contains(v, "You · 1 minute ago") {
		t.Fatalf("expected live '1 minute ago' at +65s, got:\n%s", v)
	}
	lm.Update(tickMsg(msgTS.Add(2 * time.Minute)))
	if v := stripANSI(lm.View()); !strings.Contains(v, "You · 2 minutes ago") {
		t.Fatalf("expected live '2 minutes ago' at +2m, got:\n%s", v)
	}
	// Verify zero blank lines between "agy · 2 minutes ago" and "Actual answer here."
	for i, ln := range plain {
		if strings.Contains(ln, "agy · 2 minutes ago") {
			if i+1 >= len(plain) || !strings.Contains(plain[i+1], "Actual answer here.") {
				t.Fatalf("expected assistant body immediately after header without blank gap, got:\n%s", joined)
			}
			break
		}
	}

	// 3. While streaming with only a whitespace chunk so far, keep the working spinner visible.
	streamSnap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-stream",
			Name:          "UI improve",
			ActiveHarness: core.HarnessAgy,
			State:         core.StateRunning,
		},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Harness: core.HarnessAgy, Text: "go", Timestamp: now.Add(-5 * time.Second)},
			{Kind: "assistant", Harness: core.HarnessAgy, Text: "\n\n", Timestamp: now},
		},
	}
	streamOut := stripANSI(strings.Join(renderTimelineAt(streamSnap, 80, false, false, "⠋", now), "\n"))
	if !strings.Contains(streamOut, "agy is working…") {
		t.Fatalf("expected working spinner when only whitespace streamed so far, got:\n%s", streamOut)
	}
	streamSnap.Timeline[1].Text = "Checking the output."
	streamOut = stripANSI(strings.Join(renderTimelineAt(streamSnap, 80, false, false, "✦", now), "\n"))
	if !strings.Contains(streamOut, "Checking the output.") || !strings.Contains(streamOut, "✦ agy is working…") {
		t.Fatalf("expected active status after visible assistant output:\n%s", streamOut)
	}
	streamSnap.Timeline = nil
	streamOut = stripANSI(strings.Join(renderTimelineAt(streamSnap, 80, false, false, "✦", now), "\n"))
	if strings.Contains(streamOut, "Ready for your prompt") || !strings.Contains(streamOut, "✦ agy is working…") {
		t.Fatalf("expected active status before any output:\n%s", streamOut)
	}

	// 4. Narrow viewport must never overflow width because of timestamps.
	narrowLines := renderTimelineAt(snap, 20, false, false, "⠋", now)
	for i, ln := range narrowLines {
		if w := lipgloss.Width(ln); w > 20 {
			t.Fatalf("narrow timeline line %d width %d exceeds 20: %q", i, w, stripANSI(ln))
		}
	}
}

func TestCatalogFolderPinningPreventsTabJumping(t *testing.T) {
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

	m := newTestModel(mgr)
	now := time.Now()
	m.Update(discoverDoneMsg{res: discover.Result{
		Sessions: []discover.Session{
			{Harness: core.HarnessAgy, SessionID: "s-alpha", Title: "alpha work", Cwd: "/repo/alpha", Status: "idle", UpdatedAt: now.Add(-30 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "s-beta", Title: "beta work", Cwd: "/repo/beta", Status: "idle", UpdatedAt: now.Add(-10 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "s-gamma", Title: "gamma work", Cwd: "/repo/gamma", Status: "idle", UpdatedAt: now.Add(-20 * time.Minute)},
		},
	}})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 28})

	// Before pinning, tabs are: All first, then sorted by most recent: beta, gamma, alpha.
	tabs, _, _ := m.buildCatalog()
	if len(tabs) < 4 || tabs[0].Cwd != "" || tabs[1].Cwd != "/repo/beta" || tabs[2].Cwd != "/repo/gamma" || tabs[3].Cwd != "/repo/alpha" {
		t.Fatalf("unexpected initial tab order: %+v", tabs)
	}

	// Select alpha and pin it via Shift+P in Catalog.
	m.catalogFolder = "/repo/alpha"
	m.catalogFolderChosen = true
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'P'}})

	// Now alpha must be pinned right after All (index 1), even though beta is newer.
	tabs, _, _ = m.buildCatalog()
	if tabs[0].Cwd != "" || tabs[1].Cwd != "/repo/alpha" || !tabs[1].Pinned {
		t.Fatalf("expected All at 0 and pinned /repo/alpha at index 1, got %+v", tabs)
	}

	// Render and verify 📌 badge appears and layout fits cleanly.
	view := m.View()
	assertLayoutFits(t, "catalog-pinned-folder-120x28", view, 120, 28)
	if !strings.Contains(stripANSI(view), "📌 alpha") {
		t.Fatalf("expected 📌 alpha in folder bar:\n%s", stripANSI(view))
	}

	// Pin gamma via folder-bar focus + '*'.
	time.Sleep(5 * time.Millisecond)
	m.catalogFolder = "/repo/gamma"
	m.catalogFolderFocus = true
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'*'}})
	m.catalogFolderFocus = false

	// Simulate newer background activity in beta AND gamma — pinned order (alpha, gamma) must NOT jump!
	m.discoverRes.Sessions[1].UpdatedAt = now.Add(5 * time.Minute) // beta becomes newest overall
	m.discoverRes.Sessions[2].UpdatedAt = now.Add(2 * time.Minute) // gamma becomes newer than alpha
	tabs, _, _ = m.buildCatalog()
	if tabs[0].Cwd != "" || tabs[1].Cwd != "/repo/alpha" || tabs[2].Cwd != "/repo/gamma" || tabs[3].Cwd != "/repo/beta" {
		t.Fatalf("pinned folders must stay fixed in pin order (All, alpha, gamma, beta), got %+v", tabs)
	}

	// Right-click on alpha tab unpins it cleanly.
	_ = m.View()
	alphaX := -1
	for _, hit := range m.folderTabHits {
		if hit.cwd == "/repo/alpha" {
			alphaX = hit.xStart + 1
			break
		}
	}
	if alphaX < 0 {
		t.Fatalf("alpha folderTabHit not found: %+v", m.folderTabHits)
	}
	m.Update(tea.MouseMsg{X: alphaX, Y: 1, Action: tea.MouseActionPress, Button: tea.MouseButtonRight})
	tabs, _, _ = m.buildCatalog()
	if tabs[0].Cwd != "" || tabs[1].Cwd != "/repo/gamma" || !tabs[1].Pinned || tabs[2].Cwd != "/repo/beta" {
		t.Fatalf("expected All at 0, gamma still pinned first, and beta ahead of unpinned alpha, got %+v", tabs)
	}
}

func TestCatalogFolderBarTypeToFilter(t *testing.T) {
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

	m := newTestModel(mgr)
	now := time.Now()
	m.Update(discoverDoneMsg{res: discover.Result{
		Sessions: []discover.Session{
			{Harness: core.HarnessAgy, SessionID: "s1", Title: "work 1", Cwd: "/repo/myservice", Status: "idle", UpdatedAt: now.Add(-1 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "s2", Title: "work 2", Cwd: "/repo/dxh", Status: "idle", UpdatedAt: now.Add(-5 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "s3", Title: "work 3", Cwd: "/repo/codex-dxh", Status: "idle", UpdatedAt: now.Add(-2 * time.Minute)},
			{Harness: core.HarnessAgy, SessionID: "s4", Title: "work 4", Cwd: "/repo/notes-app", Status: "idle", UpdatedAt: now.Add(-3 * time.Minute)},
		},
	}})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	// Enter folder-bar focus mode and type "dxh" (contains 'h', which must type instead of moving left!).
	m.catalogFolderFocus = true
	for _, r := range []rune("dxh") {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if string(m.catalogFolderQuery) != "dxh" {
		t.Fatalf("expected catalogFolderQuery %q, got %q", "dxh", string(m.catalogFolderQuery))
	}
	// Prefix match "dxh" must rank ahead of substring match "codex-dxh".
	if m.catalogFolder != "/repo/dxh" {
		t.Fatalf("expected prefix match /repo/dxh selected, got %q", m.catalogFolder)
	}

	view := m.View()
	assertLayoutFits(t, "catalog-folder-filter-100x24", view, 100, 24)
	plain := stripANSI(view)
	if !strings.Contains(plain, "⌕ dxh") || !strings.Contains(plain, "codex-dxh") || strings.Contains(plain, "myservice") {
		t.Fatalf("expected filtered folder bar showing ⌕ dxh + dxh/codex-dxh without myservice:\n%s", plain)
	}

	// Right arrow cycles ONLY within the filtered matches (dxh -> codex-dxh).
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if m.catalogFolder != "/repo/codex-dxh" {
		t.Fatalf("expected Right to cycle to /repo/codex-dxh within filtered matches, got %q", m.catalogFolder)
	}

	// First Esc clears the filter query while staying in folder focus.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(m.catalogFolderQuery) != 0 || !m.catalogFolderFocus {
		t.Fatalf("expected first Esc to clear query and stay focused, got q=%q focus=%v", string(m.catalogFolderQuery), m.catalogFolderFocus)
	}

	// Fuzzy match "ms" finds "myservice" (even though 'm' and 's' are non-adjacent).
	for _, r := range []rune("ms") {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if m.catalogFolder != "/repo/myservice" {
		t.Fatalf("expected fuzzy match 'ms' -> /repo/myservice, got %q", m.catalogFolder)
	}

	// Unmatched query offers "+ Enter to create <path>" without exiting focus.
	for _, r := range []rune("zzz") {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(catalogFolderHistoryMsg{})
	emptyView := m.View()
	assertLayoutFits(t, "catalog-folder-filter-empty-100x24", emptyView, 100, 24)
	if !m.catalogFolderFocus || !strings.Contains(stripANSI(emptyView), "+ Enter to create") {
		t.Fatalf("expected unmatched folder query to offer '+ Enter to create' while staying focused:\n%s", stripANSI(emptyView))
	}

	// Backspace trims back to "ms" -> myservice, then Enter commits into sessions and clears query.
	for i := 0; i < 3; i++ {
		m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	}
	if string(m.catalogFolderQuery) != "ms" || m.catalogFolder != "/repo/myservice" {
		t.Fatalf("expected Backspace to restore 'ms' / myservice, got q=%q folder=%q", string(m.catalogFolderQuery), m.catalogFolder)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.catalogFolderFocus || len(m.catalogFolderQuery) != 0 || m.catalogFolder != "/repo/myservice" {
		t.Fatalf("expected Enter to exit focus with /repo/myservice selected, got focus=%v q=%q folder=%q", m.catalogFolderFocus, string(m.catalogFolderQuery), m.catalogFolder)
	}
}

func TestBtwSideQuestionNonBlockingEphemeralDrawer(t *testing.T) {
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

	// Keep the main task actively running to prove /btw works mid-turn without interrupting or polluting history.
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8)}, nil
	})
	task, err := mgr.CreateTask("active-work", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "refactor the database pool"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})

	var capturedPrompt string
	var capturedHarness core.Harness
	m.btwRunner = func(_ context.Context, opts adapter.BtwOptions, prompt string) (string, error) {
		capturedHarness = opts.Harness
		capturedPrompt = prompt
		return "Line 1: pool max is 25.\nLine 2: details\nLine 3: details\nLine 4: details\nLine 5: details\nLine 6: details\nLine 7: details\nLine 8: details\nLine 9: details\nLine 10: tail line", nil
	}

	// Invoke /btw via composer Enter while task is StateRunning.
	m.inputRunes = []rune("/btw what is the default max pool size?")
	m.inputPos = len(m.inputRunes)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("expected async tea.Cmd from /btw")
	}

	// Loading view renders cleanly and fits terminal dimensions.
	loadingView := m.View()
	assertLayoutFits(t, "chat-btw-loading-100x28", loadingView, 100, 28)
	if !strings.Contains(stripANSI(loadingView), "/btw · agy") || !strings.Contains(stripANSI(loadingView), "thinking…") {
		t.Fatalf("expected /btw loading drawer:\n%s", stripANSI(loadingView))
	}

	// Deliver async btwResultMsg.
	resMsg := cmd()
	m.Update(resMsg)
	if capturedHarness != core.HarnessAgy || !strings.Contains(capturedPrompt, "refactor the database pool") {
		t.Fatalf("expected session context passed to /btw runner, harness=%v prompt=%q", capturedHarness, capturedPrompt)
	}

	// Main timeline must NOT contain the /btw question or answer (zero history pollution!).
	snap, _ := mgr.Snapshot(task.ID)
	for _, it := range snap.Timeline {
		if strings.Contains(it.Text, "max pool size") || strings.Contains(it.Text, "pool max is 25") {
			t.Fatalf("/btw must not pollute main session timeline: %+v", it)
		}
	}

	// Answered view renders cleanly on wide and narrow screens.
	ansView := m.View()
	assertLayoutFits(t, "chat-btw-answer-100x28", ansView, 100, 28)
	if !strings.Contains(stripANSI(ansView), "pool max is 25") {
		t.Fatalf("expected /btw answer rendered in drawer:\n%s", stripANSI(ansView))
	}
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 22})
	narrowView := m.View()
	assertLayoutFits(t, "chat-btw-answer-72x22", narrowView, 72, 22)

	// Ctrl+Down and mouse wheel over the /btw box scroll tall answers.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlDown})
	if m.activeBtw().Scroll == 0 {
		t.Fatalf("expected Ctrl+Down to scroll tall /btw box")
	}
	m.Update(tea.MouseMsg{X: 10, Y: m.btwBoxTopY + 1, Button: tea.MouseButtonWheelUp})
	if m.activeBtw().Scroll != 0 {
		t.Fatalf("expected mouse wheel up over /btw box to scroll back to 0, got %d", m.activeBtw().Scroll)
	}

	// /btw copy copies the side answer cleanly via clipboardWriter.
	origClip := clipboardWriter
	var copied string
	clipboardWriter = func(s string) error { copied = s; return nil }
	defer func() { clipboardWriter = origClip }()
	m.inputRunes = []rune("/btw copy")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(copied, "pool max is 25") {
		t.Fatalf("expected /btw copy to write answer to clipboard, got %q", copied)
	}

	// Esc dismisses /btw without leaving Chat mode; bare /btw re-opens it.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || m.activeBtw().Visible {
		t.Fatalf("expected Esc to dismiss /btw while staying in modeChat, got mode=%v visible=%v", m.mode, m.activeBtw().Visible)
	}
	m.inputRunes = []rune("/btw")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.activeBtw().Visible {
		t.Fatalf("expected bare /btw to re-open last side answer")
	}
}

func TestFolderBarCreateNewFolderAndStartSession(t *testing.T) {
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

	baseRoot := t.TempDir()
	projA := filepath.Join(baseRoot, "alpha")
	projB := filepath.Join(baseRoot, "beta")
	_ = os.MkdirAll(projA, 0o755)
	_ = os.MkdirAll(projB, 0o755)
	if _, err := mgr.CreateTask("a1", core.HarnessAgy, projA); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.CreateTask("b1", core.HarnessCodex, projB); err != nil {
		t.Fatal(err)
	}

	m := newTestModel(mgr)
	m.width = 120
	m.height = 28
	m.mode = modeCatalog
	m.catalogLoading = false
	m.catalogFolder = projA

	// 1. Focus folder bar and press '+' -> opens New Session focused on Dir with "<baseRoot>/".
	m.catalogFolderFocus = true
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	if m.mode != modeNewTask || m.newField != 4 {
		t.Fatalf("expected '+' on folder bar to open modeNewTask at Dir field (4), got mode=%v field=%d", m.mode, m.newField)
	}
	if got := core.ExpandHome(string(m.newCwd)); got != filepath.Clean(baseRoot) {
		t.Fatalf("expected Dir prefilled with parent base %q, got %q", baseRoot, string(m.newCwd))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeCatalog {
		t.Fatalf("expected Esc to return to Catalog, got %v", m.mode)
	}

	// 2. Focus folder bar, type a brand-new folder name "gamma", press Enter -> opens New Session with "(will create)".
	m.catalogFolderFocus = true
	for _, r := range []rune("gamma") {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(catalogFolderHistoryMsg{})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeNewTask {
		t.Fatalf("expected Enter on unmatched folder name to open modeNewTask, got %v", m.mode)
	}
	wantNewDir := filepath.Join(baseRoot, "gamma")
	if got := core.ExpandHome(string(m.newCwd)); got != wantNewDir {
		t.Fatalf("expected newCwd=%q, got %q (raw=%q)", wantNewDir, got, string(m.newCwd))
	}
	newView := m.View()
	assertLayoutFits(t, "new-folder-panel-120x28", newView, 120, 28)
	if !strings.Contains(stripANSI(newView), "(will create)") {
		t.Fatalf("expected '(will create)' indicator for non-existent folder:\n%s", stripANSI(newView))
	}

	// 3. Press Enter in New Session -> creates the directory on disk, starts a session there, and focuses it!
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat {
		t.Fatalf("expected modeChat after creating new folder session, got %v (toast=%q)", m.mode, m.toast)
	}
	fi, statErr := os.Stat(wantNewDir)
	if statErr != nil || !fi.IsDir() {
		t.Fatalf("expected new folder %q created on disk, err=%v", wantNewDir, statErr)
	}
	snap, ok := mgr.Snapshot(m.activeTaskID)
	if !ok || snap.Task.Cwd != wantNewDir {
		t.Fatalf("expected active session cwd=%q, got ok=%v cwd=%q", wantNewDir, ok, snap.Task.Cwd)
	}
	if m.catalogFolder != wantNewDir {
		t.Fatalf("expected catalogFolder updated to %q, got %q", wantNewDir, m.catalogFolder)
	}
}

func TestUsagePanelFooterPillAndPersistence(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	if err := st.SaveProviderUsage(core.ProviderUsage{
		Harness:      core.HarnessCodex,
		Plan:         "prolite",
		ResetCredits: 2,
		Windows: []core.UsageWindow{
			{Label: "5h", WindowMins: 300, UsedPercent: 12, HasPercent: true, ResetsAt: now.Add(3 * time.Hour)},
			{Label: "Weekly", WindowMins: 10080, UsedPercent: 24, HasPercent: true, ResetsAt: now.Add(6 * 24 * time.Hour)},
		},
		Local5h:   core.LocalUsageBucket{InputTokens: 42000, OutputTokens: 9000, Sessions: 1},
		Local7d:   core.LocalUsageBucket{InputTokens: 12_000_000, OutputTokens: 2_200_000, Sessions: 34},
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("SaveProviderUsage codex: %v", err)
	}
	if err := st.SaveProviderUsage(core.ProviderUsage{
		Harness: core.HarnessClaude,
		Windows: []core.UsageWindow{
			{Label: "Weekly", WindowMins: 10080, UsedPercent: 68, HasPercent: true, ResetsAt: now.Add(4 * 24 * time.Hour)},
		},
		Local7d:   core.LocalUsageBucket{InputTokens: 8_400_000, Sessions: 11, CostUSD: 18.48},
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("SaveProviderUsage claude: %v", err)
	}
	if err := st.SaveProviderUsage(core.ProviderUsage{
		Harness:   core.HarnessAgy,
		Local5h:   core.LocalUsageBucket{InputTokens: 412_000, Sessions: 4},
		Local7d:   core.LocalUsageBucket{InputTokens: 26_100_000, Sessions: 29},
		Note:      "Exact 5h/weekly % in native agy (Ctrl+O → /usage)",
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("SaveProviderUsage agy: %v", err)
	}

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("codex-work", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.width = 120
	m.height = 30
	m.lastUsageRefresh = now // avoid spawning live refresh in deterministic unit test
	m.mode = modeChat
	m.activeTaskID = task.ID

	// 1. Chat footer shows remaining-first usage pill for active harness (5h 88% · 7d 76% left).
	chatView := m.View()
	assertLayoutFits(t, "chat-footer-usage-pill-120x30", chatView, 120, 30)
	if !strings.Contains(stripANSI(chatView), "5h 88%") || !strings.Contains(stripANSI(chatView), "7d 76% left") {
		t.Fatalf("expected remaining-first usage pill in chat footer:\n%s", stripANSI(chatView))
	}

	// 2. Typing "/usage" + Enter opens the borderless Usage & Limits panel below composer.
	m.inputRunes = []rune("/usage")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeUsage {
		t.Fatalf("expected /usage to open modeUsage, got %v", m.mode)
	}
	usageView := m.View()
	assertLayoutFits(t, "chat-usage-panel-120x30", usageView, 120, 30)
	plainUsage := stripANSI(usageView)
	for _, want := range []string{"Usage & Limits", "codex", "prolite", "2 reset credits", "5h", "88% left", "Weekly", "76% left", "32% left", "$18.48", "agy"} {
		if !strings.Contains(plainUsage, want) {
			t.Fatalf("expected %q in /usage panel:\n%s", want, plainUsage)
		}
	}
	if strings.Index(plainUsage, " > ") > strings.Index(plainUsage, "Usage & Limits") {
		t.Fatalf("expected Usage panel BELOW composer:\n%s", plainUsage)
	}

	// Narrow width 80x24 fits strictly without overflow.
	m.width = 80
	m.height = 24
	assertLayoutFits(t, "chat-usage-panel-80x24", m.View(), 80, 24)

	// Esc returns cleanly to Chat.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc from Chat-opened /usage to return to modeChat, got %v", m.mode)
	}

	// 3. Pressing 'u' in Catalog opens the Usage panel inline below the Catalog divider.
	m.mode = modeCatalog
	m.width = 120
	m.height = 28
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'u'}})
	if m.mode != modeUsage {
		t.Fatalf("expected 'u' in Catalog to open modeUsage, got %v", m.mode)
	}
	catUsageView := m.View()
	assertLayoutFits(t, "catalog-usage-panel-120x28", catUsageView, 120, 28)
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeCatalog {
		t.Fatalf("expected Esc from Catalog-opened usage to return to modeCatalog, got %v", m.mode)
	}
}

func TestCatalogHidesSessionsOlderThan3DaysWithLoadMore(t *testing.T) {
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

	m := newTestModel(mgr)
	m.width = 130
	m.height = 28
	m.mode = modeCatalog
	m.catalogLoading = false

	now := time.Now()
	m.Update(discoverDoneMsg{res: discover.Result{
		Sessions: []discover.Session{
			{Harness: core.HarnessAgy, SessionID: "fresh-1", Title: "fresh work", Cwd: "/repo/dxh", Status: "idle", UpdatedAt: now.Add(-10 * time.Hour)},
			{Harness: core.HarnessCodex, SessionID: "stale-1", Title: "week old task", Cwd: "/repo/dxh", Status: "idle", UpdatedAt: now.Add(-5 * 24 * time.Hour)},
			{Harness: core.HarnessClaude, SessionID: "stale-2", Title: "old repo task", Cwd: "/repo/ancient", Status: "idle", UpdatedAt: now.Add(-10 * 24 * time.Hour)},
			{Harness: core.HarnessAgy, SessionID: "pinned-old", Title: "pinned old task", Cwd: "/repo/dxh", Status: "idle", UpdatedAt: now.Add(-12 * 24 * time.Hour)},
		},
	}})
	// Pin one old session -> pinned sessions must NEVER be hidden even if >3d old!
	mgr.ToggleSessionPin("agy:pinned-old")

	// 1. Default view hides stale-1 and stale-2 (>3d), keeps fresh-1 and pinned-old, and appends "Load 2 older sessions (>3d)".
	view := m.View()
	assertLayoutFits(t, "catalog-3day-default-130x28", view, 130, 28)
	plain := stripANSI(view)
	if !strings.Contains(plain, "fresh work") || !strings.Contains(plain, "pinned old task") || !strings.Contains(plain, "Load 2 older sessions (>3d)") {
		t.Fatalf("expected fresh + pinned + Load 2 older row:\n%s", plain)
	}
	if strings.Contains(plain, "week old task") || strings.Contains(plain, "old repo task") || strings.Contains(plain, "ancient") {
		t.Fatalf("expected >3d idle sessions AND >3d-only folder tab hidden by default:\n%s", plain)
	}

	// 2. Active search ('/') still finds >3d sessions immediately!
	m.catalogQuery = []rune("week old")
	_, _, searchFlat := m.buildCatalog()
	if len(searchFlat) != 1 || searchFlat[0].Title != "week old task" {
		t.Fatalf("expected search to find >3d session, got %+v", searchFlat)
	}
	m.catalogQuery = nil

	// 3. Selecting the "Load 2 older sessions (>3d)" row and pressing Enter loads them and switches row to "Hide 2 older sessions (>3d)".
	_, _, flat := m.buildCatalog()
	m.catalogCursor = len(flat) - 1
	if flat[m.catalogCursor].LoadMoreOlder != 2 {
		t.Fatalf("expected last row to be LoadMoreOlder=2, got %+v", flat[m.catalogCursor])
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.catalogShowOlder {
		t.Fatalf("expected Enter on Load more row to enable catalogShowOlder")
	}
	expandedView := stripANSI(m.View())
	if !strings.Contains(expandedView, "week old task") || !strings.Contains(expandedView, "old repo task") || !strings.Contains(expandedView, "Hide 2 older sessions (>3d)") {
		t.Fatalf("expected older sessions loaded + Hide older row:\n%s", expandedView)
	}

	// 4. Pressing 'm' collapses older sessions back cleanly.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if m.catalogShowOlder {
		t.Fatalf("expected 'm' to hide older sessions again")
	}
}

func TestComposerWordWrapNoMidWordSplit(t *testing.T) {
	// Word "because" would have been split into "b" / "ecause" by character wrapping at width 24;
	// word wrapping must move "because" cleanly onto the next line!
	runes := []rune("so i don't complete, because even")
	spans := wrapComposerLines(runes, 24)
	if len(spans) != 2 {
		t.Fatalf("expected 2 wrapped lines, got %d: %+v", len(spans), spans)
	}
	line1 := string(runes[spans[0].start:spans[0].end])
	line2 := string(runes[spans[1].start:spans[1].end])
	if line1 != "so i don't complete, " || line2 != "because even" {
		t.Fatalf("expected clean word wrap, got line1=%q line2=%q", line1, line2)
	}

	// Single unbroken long token (e.g. URL) still wraps safely within textWidth without overflowing.
	longURL := []rune("https://example.com/very/long/path/without/any/spaces/at/all")
	urlSpans := wrapComposerLines(longURL, 20)
	if len(urlSpans) < 3 {
		t.Fatalf("expected long unbroken token to wrap into >=3 lines, got %d", len(urlSpans))
	}
	for i, sp := range urlSpans {
		seg := string(longURL[sp.start:sp.end])
		if lipgloss.Width(seg) > 20 {
			t.Fatalf("line %d exceeded textWidth 20: %q (w=%d)", i, seg, lipgloss.Width(seg))
		}
	}
}

func TestFloatingTipCardBelowRightWindow(t *testing.T) {
	// 1. Every curated tip renders with exact boxW across standard floating widths.
	for _, boxW := range []int{30, 34} {
		for i, tip := range dxhTips {
			lines := renderFloatingTipBox(tip, boxW)
			if len(lines) < 3 || len(lines) > 5 {
				t.Fatalf("tip[%d] (%q) at width %d rendered unexpected height %d", i, tip.Trigger, boxW, len(lines))
			}
			for r, ln := range lines {
				if w := lipgloss.Width(ln); w != boxW {
					t.Fatalf("tip[%d] (%q) row %d visual width=%d, want %d: %q", i, tip.Trigger, r, w, boxW, stripANSI(ln))
				}
			}
		}
	}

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

	cwd := t.TempDir()
	task, err := mgr.CreateTask("tip-chat", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	if _, err := mgr.SaveNote(task.ID, "keep track of release"); err != nil {
		t.Fatalf("SaveNote: %v", err)
	}

	m := newTestModel(mgr)
	m.width = 140
	m.height = 30
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.tipIdx = 0 // "/btw"

	// 2. On a roomy terminal, the tip card renders below the top-right floating Notes box and above the composer.
	view := m.View()
	assertLayoutFits(t, "chat-floating-tip-140x30", view, 140, 30)
	if m.tipEndY < m.tipTopY {
		t.Fatalf("expected floating tip card visible on 140x30 (hqSideEndY=%d, composerTopY=%d)", m.hqSideEndY, m.chatComposerTopY)
	}
	if m.tipTopY != m.hqSideEndY+2 {
		t.Fatalf("expected tip card 1 blank row below sidebar (tipTopY=%d, hqSideEndY=%d)", m.tipTopY, m.hqSideEndY)
	}
	if m.tipX != m.hqSideX || m.tipEndX != m.hqSideEndX {
		t.Fatalf("expected tip card flush-aligned with sidebar X (%d..%d vs %d..%d)", m.tipX, m.tipEndX, m.hqSideX, m.hqSideEndX)
	}
	if m.tipEndY >= m.chatComposerTopY {
		t.Fatalf("expected tip card strictly above composer (tipEndY=%d, composerTopY=%d)", m.tipEndY, m.chatComposerTopY)
	}
	plain := stripANSI(view)
	if !strings.Contains(plain, "✦ Tip") || !strings.Contains(plain, "/btw") || !strings.Contains(plain, "click next") {
		t.Fatalf("expected tip card header, trigger, and click hint in view:\n%s", plain)
	}

	// 3. Clicking the tip card advances to a different tip cleanly.
	prevIdx := m.tipIdx
	m.Update(tea.MouseMsg{
		X:      m.tipX + 2,
		Y:      m.tipTopY + 1,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if m.tipIdx == prevIdx {
		t.Fatalf("expected clicking tip card to advance tipIdx from %d", prevIdx)
	}

	// 4. Tick rotation advances tip automatically after tipRotateTicks.
	prevIdx = m.tipIdx
	m.tipTicks = tipRotateTicks - 1
	m.Update(tickMsg(time.Now()))
	if m.tipIdx == prevIdx {
		t.Fatalf("expected automatic tick rotation to advance tipIdx from %d", prevIdx)
	}

	// 5. Hiding sidebar via Ctrl+\ also hides the tip card cleanly.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	hiddenView := m.View()
	assertLayoutFits(t, "chat-floating-tip-hidden-140x30", hiddenView, 140, 30)
	if m.tipEndY >= m.tipTopY {
		t.Fatalf("expected tip card hidden when floating sidebar is hidden")
	}
	if strings.Contains(stripANSI(hiddenView), "✦ Tip") {
		t.Fatalf("expected no tip card rendered when floating sidebar is hidden:\n%s", stripANSI(hiddenView))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlBackslash})

	// 6. Short terminal cleanly hides tip card instead of crowding composer.
	m.width = 110
	m.height = 13
	shortView := m.View()
	assertLayoutFits(t, "chat-floating-tip-short-110x13", shortView, 110, 13)
	if m.tipEndY >= m.tipTopY {
		t.Fatalf("expected tip card hidden on short 110x13 screen (tipTopY=%d, tipEndY=%d, composerTopY=%d)", m.tipTopY, m.tipEndY, m.chatComposerTopY)
	}
}

func TestInlinePermissionsPanelAndFooterBadge(t *testing.T) {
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

	cwd := t.TempDir()
	task, err := mgr.CreateTask("codex-dev", core.HarnessCodex, cwd)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.width = 120
	m.height = 28
	m.mode = modeChat
	m.activeTaskID = task.ID

	// 1. Typing /permission opens inline Permissions panel focused on active harness (codex).
	m.inputRunes = []rune("/permission")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modePermissions {
		t.Fatalf("expected /permission to enter modePermissions, got %v", m.mode)
	}
	if m.permActiveHarness() != core.HarnessCodex {
		t.Fatalf("expected Permissions panel defaulted to active codex harness, got %s", m.permActiveHarness())
	}

	cdxView := m.View()
	assertLayoutFits(t, "chat-permissions-codex-120x28", cdxView, 120, 28)
	plainCdx := stripANSI(cdxView)
	for _, want := range []string{"Permissions", "This chat:", "New chats:", "Safety guard:", "Approval:", "Sandbox:", "workspace-write"} {
		if !strings.Contains(plainCdx, want) {
			t.Fatalf("expected %q in Codex permissions panel:\n%s", want, plainCdx)
		}
	}

	// 2. Move down to Sandbox row (row 4: This chat=0, New chats=1, Safety guard=2, Approval=3, Sandbox=4) and pick read-only.
	for i := 0; i < 4; i++ {
		m.Update(tea.KeyMsg{Type: tea.KeyDown})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	if got := mgr.ProviderPermissions(core.HarnessCodex).Sandbox; got != "read-only" {
		t.Fatalf("expected Codex sandbox updated to read-only, got %q", got)
	}

	// 3. Tab switches to Claude — omits Sandbox row cleanly and shows Claude's native modes.
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if m.permActiveHarness() != core.HarnessClaude {
		t.Fatalf("expected Tab to switch to claude, got %s", m.permActiveHarness())
	}
	cldView := m.View()
	assertLayoutFits(t, "chat-permissions-claude-120x28", cldView, 120, 28)
	plainCld := stripANSI(cldView)
	if strings.Contains(plainCld, "Sandbox:") {
		t.Fatalf("expected Claude permissions panel NOT to show Sandbox row:\n%s", plainCld)
	}
	if !strings.Contains(plainCld, "acceptEdits") || !strings.Contains(plainCld, "plan") {
		t.Fatalf("expected Claude native permission modes in panel:\n%s", plainCld)
	}

	// 4. Esc closes back to Chat, and footer displays compact non-default badge ("auto·read-only").
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc to return to modeChat, got %v", m.mode)
	}
	chatView := m.View()
	assertLayoutFits(t, "chat-permissions-footer-badge-120x28", chatView, 120, 28)
	if !strings.Contains(stripANSI(chatView), "auto·read-only") {
		t.Fatalf("expected Chat footer to display non-default permission badge auto·read-only:\n%s", stripANSI(chatView))
	}

	// 5. Pressing 'y' in Catalog opens Permissions panel cleanly and Esc returns to Catalog.
	m.mode = modeCatalog
	m.catalogLoading = false
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if m.mode != modePermissions {
		t.Fatalf("expected 'y' in Catalog to open modePermissions, got %v", m.mode)
	}
	catPermView := m.View()
	assertLayoutFits(t, "catalog-permissions-120x28", catPermView, 120, 28)
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeCatalog {
		t.Fatalf("expected Esc from Catalog-opened permissions to return to modeCatalog, got %v", m.mode)
	}
}

func TestCoreDailyDriverFeatures(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Set up a real temporary git repo so @file, /diff, and /parallel worktree all exercise real git.
	repo := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@dxh.local")
	runGit("config", "user.name", "DXH Test")
	if err := os.MkdirAll(filepath.Join(repo, "internal", "tui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "internal", "tui", "app.go"), []byte("package tui\nfunc Hello() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "initial")

	// Modify one tracked file and add one untracked file for /diff.
	if err := os.WriteFile(filepath.Join(repo, "internal", "tui", "app.go"), []byte("package tui\nfunc Hello() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("line 1\nline 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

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

	task, err := mgr.CreateTask("main-dev", core.HarnessCodex, repo)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.width = 124
	m.height = 28
	m.mode = modeChat
	m.activeTaskID = task.ID

	// 1. @file fuzzy picker: ignores emails, triggers on @app anywhere (including start of prompt),
	//    ranks internal/tui/app.go, inserts on Tab; # triggers session picker anywhere without
	//    hijacking Markdown headings or non-matching issue numbers.
	if ok, _, _, _ := mentionTokenAtCursor([]rune("mail me@example.com"), 19); ok {
		t.Fatalf("expected email address NOT to trigger @file mention picker")
	}
	if ok, _, _, _ := mentionTokenAtCursor([]rune("## Heading"), 10); ok {
		t.Fatalf("expected Markdown ## heading NOT to trigger #session picker")
	}
	if ok, _, _, _ := mentionTokenAtCursor([]rune("C#"), 2); ok {
		t.Fatalf("expected non-boundary C# NOT to trigger #session picker")
	}
	if ok, kind, start, q := mentionTokenAtCursor([]rune("@notes#1"), 8); !ok || kind != "file" || start != 0 || q != "notes#1" {
		t.Fatalf("expected @notes#1 to stay a file mention, got ok=%v kind=%q start=%d q=%q", ok, kind, start, q)
	}

	sibSimple, err := mgr.CreateTask("reviewer", core.HarnessClaude, repo)
	if err != nil {
		t.Fatalf("CreateTask sibling: %v", err)
	}
	sibSpaced, err := mgr.CreateTask("Audit Runner", core.HarnessAgy, repo)
	if err != nil {
		t.Fatalf("CreateTask spaced sibling: %v", err)
	}
	_ = sibSimple
	_ = sibSpaced

	m.fileCache[repo] = fileCacheEntry{
		Files:    workspace.ListFiles(repo),
		LoadedAt: time.Now(),
	}
	// @ at index 0 must show only files (no sessions mixed in).
	m.inputRunes = []rune("@rev")
	m.inputPos = len(m.inputRunes)
	if active, kind, _, _, matches, _ := m.mentionDropdownState(func() manager.TaskSnapshot { s, _ := mgr.Snapshot(task.ID); return s }()); !active || kind != "file" || len(matches) != 0 {
		t.Fatalf("expected @rev at index 0 to stay file-only with no session match, got active=%v kind=%q matches=%+v", active, kind, matches)
	}

	// # mid-prompt picks sibling sessions (including ones with spaces) and ignores non-matching #123.
	m.inputRunes = []rune("check #123")
	m.inputPos = len(m.inputRunes)
	if active, _, _, _, _, _ := m.mentionDropdownState(func() manager.TaskSnapshot { s, _ := mgr.Snapshot(task.ID); return s }()); active {
		t.Fatalf("expected non-matching #123 NOT to open session dropdown")
	}
	m.inputRunes = []rune("ask #rev")
	m.inputPos = len(m.inputRunes)
	sessView := m.View()
	assertLayoutFits(t, "chat-session-mention-124x28", sessView, 124, 28)
	if !strings.Contains(stripANSI(sessView), "#reviewer") {
		t.Fatalf("expected #rev dropdown to list #reviewer:\n%s", stripANSI(sessView))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := string(m.inputRunes); got != "ask #reviewer " {
		t.Fatalf("expected Tab to insert #reviewer , got %q", got)
	}
	// Spaced session names are quoted cleanly.
	m.inputRunes = []rune("check #Audit")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := string(m.inputRunes); got != `check #"Audit Runner" ` {
		t.Fatalf("expected Tab to insert quoted session name, got %q", got)
	}

	m.inputRunes = []rune("check @app")
	m.inputPos = len(m.inputRunes)
	mentionView := m.View()
	assertLayoutFits(t, "chat-mention-picker-124x28", mentionView, 124, 28)
	plainMention := stripANSI(mentionView)
	if !strings.Contains(plainMention, "internal/tui/app.go") {
		t.Fatalf("expected @app fuzzy dropdown to list internal/tui/app.go:\n%s", plainMention)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := string(m.inputRunes); got != "check @internal/tui/app.go " {
		t.Fatalf("expected Tab to insert @internal/tui/app.go , got %q", got)
	}

	// 2. Inline /diff drawer: lists modified + untracked files, Enter shows hunk preview, Esc returns.
	m.inputRunes = []rune("/diff")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeDiff || cmd == nil {
		t.Fatalf("expected /diff to enter modeDiff with async load cmd, got mode=%v cmd=%v", m.mode, cmd)
	}
	m.Update(cmd())
	diffListView := m.View()
	assertLayoutFits(t, "chat-diff-list-124x28", diffListView, 124, 28)
	plainDiff := stripANSI(diffListView)
	if !strings.Contains(plainDiff, "Git Diff") || !strings.Contains(plainDiff, "internal/tui/app.go") || !strings.Contains(plainDiff, "notes.txt") {
		t.Fatalf("expected changed files in /diff drawer:\n%s", plainDiff)
	}
	_, prevCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if prevCmd != nil {
		m.Update(prevCmd())
	}
	diffPrevView := m.View()
	assertLayoutFits(t, "chat-diff-preview-124x28", diffPrevView, 124, 28)
	if !strings.Contains(stripANSI(diffPrevView), "println") {
		t.Fatalf("expected diff hunk preview lines:\n%s", stripANSI(diffPrevView))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc}) // preview -> list
	m.Update(tea.KeyMsg{Type: tea.KeyEsc}) // list -> chat
	if m.mode != modeChat {
		t.Fatalf("expected double Esc from diff preview to return to modeChat, got %v", m.mode)
	}

	// 3. /compact command resets thread cleanly on same harness and announces system note.
	m.inputRunes = []rune("/compact keep focus on ui")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	snapAfterCompact, _ := mgr.Snapshot(task.ID)
	if !snapAfterCompact.PendingHandoff {
		t.Fatalf("expected /compact to arm PendingHandoff")
	}

	// 4. Unfocused alerts fire ONLY when !m.focused and m.notifyEnabled.
	var alerts []string
	m.notifyHook = func(title, body string) { alerts = append(alerts, title+"|"+body) }
	m.notifyMinRun = 1 * time.Millisecond
	m.checkTaskAlerts() // seed initial idle state
	m.focused = false
	m.notifyTasks[task.ID] = taskNotifyTrack{State: core.StateRunning, StartedAt: time.Now().Add(-5 * time.Second)}
	m.checkTaskAlerts() // running -> idle after > minRun while unfocused => alert!
	if len(alerts) != 1 || !strings.Contains(alerts[0], "finished") {
		t.Fatalf("expected 1 unfocused finish alert, got %+v", alerts)
	}
	m.focused = true
	m.notifyTasks[task.ID] = taskNotifyTrack{State: core.StateRunning, StartedAt: time.Now().Add(-5 * time.Second)}
	m.checkTaskAlerts() // focused => silent!
	if len(alerts) != 1 {
		t.Fatalf("expected no alert when focused, got %+v", alerts)
	}

	// 5. /fork in a git repo shows Context & Worktree toggles and creates an isolated worktree fork.
	pfCmd := m.openForkModal(task.ID, nil, repo)
	if pfCmd == nil {
		t.Fatalf("expected async preflight cmd for fork modal")
	}
	m.Update(pfCmd())
	if !m.newCanWorktree || !m.newWorktree {
		t.Fatalf("expected newCanWorktree=true and newWorktree=true for fork in git repo")
	}
	m.newName = []rune("wt-agent")
	m.newField = 6
	m.Update(tea.KeyMsg{Type: tea.KeyRight}) // toggle Worktree: off
	if m.newWorktree {
		t.Fatalf("expected Right on field 6 to toggle newWorktree=false")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRight}) // toggle Worktree: back on
	if !m.newWorktree {
		t.Fatalf("expected Right on field 6 to toggle newWorktree=true")
	}
	wtModalView := m.View()
	assertLayoutFits(t, "chat-fork-worktree-124x28", wtModalView, 124, 28)
	if !strings.Contains(stripANSI(wtModalView), "Context:") || !strings.Contains(stripANSI(wtModalView), "Worktree:") {
		t.Fatalf("expected Context & Worktree toggle rows in /fork panel:\n%s", stripANSI(wtModalView))
	}
	_, forkCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if forkCmd == nil {
		t.Fatalf("expected async fork cmd on Enter")
	}
	m.Update(forkCmd())
	wtSnap, ok := mgr.Snapshot(m.activeTaskID)
	wantWTPrefix := filepath.Join(home, ".dxh", "worktrees") + string(filepath.Separator)
	if !ok || !strings.HasPrefix(wtSnap.Task.Cwd, wantWTPrefix) || filepath.Base(wtSnap.Task.Cwd) != "wt-agent" {
		t.Fatalf("expected forked task under %s*/wt-agent, got ok=%v cwd=%q", wantWTPrefix, ok, wtSnap.Task.Cwd)
	}
	if wtSnap.Task.ForkedFrom == nil || wtSnap.Task.ForkedFrom.SourceTaskID != task.ID {
		t.Fatalf("expected ForkedFrom lineage pointing to %s, got %+v", task.ID, wtSnap.Task.ForkedFrom)
	}
	if wtSnap.Task.ParentTaskID != "" {
		t.Fatalf("expected independent fork with empty ParentTaskID, got %q", wtSnap.Task.ParentTaskID)
	}
}

func TestRunningTaskElapsedTimeDisplay(t *testing.T) {
	now := time.Date(2026, 12, 3, 16, 0, 0, 0, time.UTC)
	if got := formatElapsed(now.Add(-8*time.Second), now); got != "8s" {
		t.Fatalf("expected 8s, got %q", got)
	}
	if got := formatElapsed(now.Add(-65*time.Second), now); got != "1m05s" {
		t.Fatalf("expected 1m05s, got %q", got)
	}
	if got := formatElapsed(now.Add(-3725*time.Second), now); got != "1h02m" {
		t.Fatalf("expected 1h02m, got %q", got)
	}

	// 1. In-chat working indicator & step checklist both show elapsed time.
	snapWork := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t1",
			Name:          "build-job",
			ActiveHarness: core.HarnessAgy,
			State:         core.StateRunning,
		},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Harness: core.HarnessAgy, Text: "build it", Timestamp: now.Add(-125 * time.Second)},
		},
		RunningSince: now.Add(-125 * time.Second),
	}
	lines := renderTimelineAt(snapWork, 96, false, false, "✦", now)
	plain := stripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "2m05s") {
		t.Fatalf("expected working indicator to show 2m05s, got:\n%s", plain)
	}

	snapSteps := snapWork
	snapSteps.Steps = []core.StepItem{{Title: "Compile", Status: "in_progress"}}
	stepLines := renderTimelineAt(snapSteps, 96, false, false, "✦", now)
	stepPlain := stripANSI(strings.Join(stepLines, "\n"))
	if !strings.Contains(stepPlain, "0/1 steps") || !strings.Contains(stepPlain, "2m05s") {
		t.Fatalf("expected step checklist header to show elapsed 2m05s, got:\n%s", stepPlain)
	}

	// 2. Chat footer shows elapsed time when running and omits it when idle.
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()
	m := newTestModel(mgr)
	m.width = 120
	m.height = 30

	liveSnap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t1",
			Name:          "build-job",
			Cwd:           "/Users/dexian/code/dxh",
			ActiveHarness: core.HarnessCodex,
			State:         core.StateRunning,
		},
		RunningSince: time.Now().Add(-75 * time.Second),
	}
	footerRun := stripANSI(m.renderChatFooter(liveSnap, 120, "✦"))
	if !strings.Contains(footerRun, "1m15s") && !strings.Contains(footerRun, "1m16s") {
		t.Fatalf("expected running chat footer to contain elapsed ~1m15s, got %q", footerRun)
	}
	idleSnap := liveSnap
	idleSnap.Task.State = core.StateIdle
	idleSnap.RunningSince = time.Time{}
	footerIdle := stripANSI(m.renderChatFooter(idleSnap, 120, "✦"))
	if strings.Contains(footerIdle, "1m15s") || strings.Contains(footerIdle, "1m16s") {
		t.Fatalf("expected idle chat footer not to show elapsed time, got %q", footerIdle)
	}

	// 3. Catalog working row displays live elapsed time.
	row := stripANSI(strings.Join(m.renderCatalogRowLines(catalogEntry{
		Title:        "build-job",
		Harness:      core.HarnessAgy,
		Status:       core.StateRunning,
		Working:      true,
		UpdatedAt:    time.Now(),
		RunningSince: time.Now().Add(-90 * time.Second),
	}, false, "✦", "working", 100), "\n"))
	if !strings.Contains(row, "1m30s") && !strings.Contains(row, "1m31s") {
		t.Fatalf("expected catalog working row to show elapsed ~1m30s, got %q", row)
	}
}

func TestPeekPaneDoesNotShowPreviousTurnAnswerBelowNewPrompt(t *testing.T) {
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

	m := newTestModel(mgr)
	now := time.Now()
	// Stale cache from turn N-1 must NOT bleed onto turn N's new in-memory prompt!
	m.peekCache["agy:s1"] = discover.PeekData{
		LastUser:      "check commit email",
		LastAssistant: "Confirmed — no company email anywhere.",
		UpdatedAt:     now.Add(-30 * time.Second),
	}
	entry := catalogEntry{
		SessionKey: "agy:s1",
		Harness:    core.HarnessAgy,
		Title:      "Troubleshooting",
		Cwd:        "/repo/dxh",
		Status:     core.StateRunning,
		Working:    true,
		UpdatedAt:  now,
		LastUser:   "is it possible to add a /update command?",
	}
	lines := m.renderPeekPane(&entry, 64, 24, "✦")
	plain := stripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "/update command") {
		t.Fatalf("expected latest user prompt in Peek pane:\n%s", plain)
	}
	if strings.Contains(plain, "Confirmed") || strings.Contains(plain, "company email") {
		t.Fatalf("expected previous turn's answer NOT shown below new prompt:\n%s", plain)
	}
	if !strings.Contains(plain, "Working on reply") {
		t.Fatalf("expected in-flight working indicator below new prompt:\n%s", plain)
	}
}

// TestPeekPaneShowsTheSessionsCurrentModel: the model changed (in any window) after the Peek pane
// cached the session shows there at once, not the cached one, for a session dxh runs. A
// discovered session still takes the cached model.
func TestPeekPaneShowsTheSessionsCurrentModel(t *testing.T) {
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

	m := newTestModel(mgr)
	now := time.Now()
	m.peekCache["claude:s1"] = discover.PeekData{Model: "claude-opus-5-5", Effort: "high", UpdatedAt: now}
	entry := catalogEntry{
		SessionKey: "claude:s1",
		TaskID:     "t_1",
		Harness:    core.HarnessClaude,
		Title:      "tllm-claude",
		Cwd:        "/repo/tllm",
		Status:     core.StateRunning,
		Working:    true,
		UpdatedAt:  now,
		Model:      "claude-fable-5-2",
		Effort:     "max",
		LastUser:   "a long job",
	}
	plain := stripANSI(strings.Join(m.renderPeekPane(&entry, 72, 24, "✦"), "\n"))
	if !strings.Contains(plain, "claude-fable-5-2") || strings.Contains(plain, "claude-opus-5-5") {
		t.Fatalf("expected the session's current model, not the cached one:\n%s", plain)
	}
	if !strings.Contains(plain, "max") {
		t.Fatalf("expected the session's current effort:\n%s", plain)
	}

	entry.TaskID = ""
	entry.Model, entry.Effort = "", ""
	plain = stripANSI(strings.Join(m.renderPeekPane(&entry, 72, 24, "✦"), "\n"))
	if !strings.Contains(plain, "claude-opus-5-5") {
		t.Fatalf("expected a discovered session to show the cached model:\n%s", plain)
	}
}

func TestLongNoteLeftReviewCard(t *testing.T) {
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

	cwd := t.TempDir()
	task, err := mgr.CreateTask("agent-chat", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Save one long note (truncated in narrow sidebar) and one short note (fits in 1 line).
	if _, err := mgr.SaveNote(task.ID, "add compact tool for thread in agent, probably already supported in provider APIs so check Codex and Claude before building a custom summary pass"); err != nil {
		t.Fatalf("SaveNote long: %v", err)
	}
	if _, err := mgr.SaveNote(task.ID, "short idea"); err != nil {
		t.Fatalf("SaveNote short: %v", err)
	}

	m := newTestModel(mgr)
	m.width = 140
	m.height = 30
	m.mode = modeChat
	m.activeTaskID = task.ID

	// Unfocused: no left review card yet.
	unfocused := m.View()
	assertLayoutFits(t, "chat-notes-unfocused-140x30", unfocused, 140, 30)
	if strings.Contains(stripANSI(unfocused), "custom summary pass") {
		t.Fatalf("expected left review card hidden while Notes section is unfocused")
	}

	// Focus Notes on the short note and verify the shared detail and delete controls.
	m.hqSideFocused = true
	m.hqSideTab = hqTabNotes
	m.hqNotesCursor = 0 // newest = "short idea"
	shortView := m.View()
	assertLayoutFits(t, "chat-notes-short-focused-140x30", shortView, 140, 30)
	plainShort := stripANSI(shortView)
	if !strings.Contains(plainShort, "╭─ ✎ Note ") {
		t.Fatalf("expected a detail card for the focused short note:\n%s", plainShort)
	}
	if !strings.Contains(plainShort, "x del") || !strings.Contains(plainShort, "×") {
		t.Fatalf("expected short focused note to surface both x del hint and inline × delete affordance:\n%s", plainShort)
	}

	// Arrow down onto the long note -> left review card opens with full untruncated text!
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	longView := m.View()
	assertLayoutFits(t, "chat-notes-long-left-review-140x30", longView, 140, 30)
	plainLong := stripANSI(longView)
	if !strings.Contains(plainLong, "╭─ ✎ Note ") || !strings.Contains(plainLong, "custom summary pass") {
		t.Fatalf("expected left review card with full untruncated note text:\n%s", plainLong)
	}
	// Verify left review card actually sits to the LEFT of the right floating window on the same row!
	for _, ln := range strings.Split(plainLong, "\n") {
		idxPop := strings.Index(ln, "╭─ ✎ Note ")
		if idxPop >= 0 {
			if idxPop >= m.hqSideX {
				t.Fatalf("expected left review card strictly left of hqSideX=%d, got col=%d in line %q", m.hqSideX, idxPop, ln)
			}
			break
		}
	}

	// Arrow back up to the short note and click its inline × button -> opens floating delete
	// confirmation popover right beside the top-right Notes box (staying in modeChat, NOT bottom-left).
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	_ = m.View()
	if len(m.notesFloatRows) == 0 || m.notesFloatRows[0].delY < 0 {
		t.Fatalf("expected clickable × delete hit target on selected short note, got %+v", m.notesFloatRows)
	}
	delHit := m.notesFloatRows[0]
	m.Update(tea.MouseMsg{X: (delHit.delXStart + delHit.delXEnd) / 2, Y: delHit.delY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.mode != modeChat || m.noteDelConfirmID == "" {
		t.Fatalf("clicking × on short note should open floating delete popover in modeChat, got mode=%v id=%q", m.mode, m.noteDelConfirmID)
	}
	confirmView := m.View()
	assertLayoutFits(t, "chat-notes-delete-popover-140x30", confirmView, 140, 30)
	plainConfirm := stripANSI(confirmView)
	if !strings.Contains(plainConfirm, "✗ Delete note?") || !strings.Contains(plainConfirm, "Delete") || !strings.Contains(plainConfirm, "Cancel") {
		t.Fatalf("expected floating delete popover beside Notes box:\n%s", plainConfirm)
	}
	if m.noteDelPopEndX >= m.hqSideX || m.noteDelPopTopY > m.hqSideEndY {
		t.Fatalf("expected delete popover anchored immediately left of top-right Notes box (pop=%d..%d y=%d..%d, hqSideX=%d y=%d..%d)",
			m.noteDelPopX, m.noteDelPopEndX, m.noteDelPopTopY, m.noteDelPopEndY, m.hqSideX, m.hqSideTopY, m.hqSideEndY)
	}

	// Esc cancels cleanly and stays focused on the Notes box.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.noteDelConfirmID != "" || !m.hqSideFocused || len(mgr.ListParked()) != 2 {
		t.Fatalf("Esc should cancel delete popover and keep focus on Notes box, got id=%q focused=%v count=%d", m.noteDelConfirmID, m.hqSideFocused, len(mgr.ListParked()))
	}

	// Press 'x' to re-open the popover, then click [y / ↵] Delete directly on the popover!
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	_ = m.View()
	if m.noteDelConfirmID == "" || m.noteDelYesY < 0 {
		t.Fatalf("expected x to open delete popover with clickable Yes button, got id=%q yesY=%d", m.noteDelConfirmID, m.noteDelYesY)
	}
	m.Update(tea.MouseMsg{X: (m.noteDelYesXStart + m.noteDelYesXEnd) / 2, Y: m.noteDelYesY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.mode != modeChat || m.noteDelConfirmID != "" || !m.hqSideFocused || len(mgr.ListParked()) != 1 {
		t.Fatalf("clicking Delete on popover should remove short note and keep focus in Notes box, got mode=%v id=%q focused=%v remaining=%d", m.mode, m.noteDelConfirmID, m.hqSideFocused, len(mgr.ListParked()))
	}
}

func TestTimelineFullTurnBracketScope(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)

	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-bracket",
			Name:          "turn brackets",
			ActiveHarness: core.HarnessAgy,
			State:         core.StateRunning,
		},
		RunningSince:  now.Add(-12 * time.Second),
		LatestThought: "checking layout widths",
		Timeline: []manager.TimelineItem{
			{Kind: "system", Text: "Session started", Timestamp: now.Add(-15 * time.Minute)},
			{Kind: "user", Harness: core.HarnessAgy, Text: "Can we draw a bracket around each turn?", Timestamp: now.Add(-10 * time.Minute)},
			{Kind: "thinking", Text: "Inspecting internal/tui/prose.go", Timestamp: now.Add(-9 * time.Minute)},
			{Kind: "tool", Tool: &manager.ToolEntry{Name: "read_file", Info: "internal/tui/prose.go", Status: core.ToolCompleted}},
			{Kind: "assistant", Harness: core.HarnessAgy, Text: "Yes — wrapping the full turn in a left rail makes each exchange easy to scan.", Timestamp: now.Add(-8 * time.Minute)},
			{Kind: "user", Harness: core.HarnessAgy, Text: "let's do full turn", Timestamp: now.Add(-15 * time.Second)},
			{Kind: "tool", Tool: &manager.ToolEntry{Name: "edit_file", Info: "internal/tui/prose.go", Status: core.ToolCompleted}},
		},
	}

	raw := renderTimelineAt(snap, 96, false, false, "✦", now)
	plain := make([]string, len(raw))
	for i, ln := range raw {
		plain[i] = stripANSI(ln)
	}
	joined := strings.Join(plain, "\n")

	if os.Getenv("DXH_DUMP_FRAMES") != "" {
		t.Logf("\n=== FULL-TURN BRACKET (IN-FLIGHT) ===\n%s\n", joined)
	}

	// Pre-user system note must NOT have a turn rail.
	for _, ln := range plain {
		if strings.Contains(ln, "Session started") {
			if strings.HasPrefix(ln, " │") {
				t.Fatalf("expected pre-user system line without turn rail, got %q", ln)
			}
		}
	}

	// Turn 1: opens with ╭─ You, wraps prompt with uniform │ + dim background pill (no heavy ┃), wraps thought/tool/assistant with │, closes with ╰─.
	if strings.Contains(joined, "┃") {
		t.Fatalf("expected user prompt to use uniform │ rail + background tint instead of heavy ┃, got:\n%s", joined)
	}
	for _, want := range []string{
		" ╭─ You",
		" │  Can we draw a bracket around each turn? ",
		" │  ○ Thought",
		" │  ● Explored 1 file (prose.go)",
		" │  agy",
		" │  Yes — wrapping the full turn",
		" ╰─",
		" │  let's do full turn ",
		" │  ● Edited 1 file (prose.go)",
		" ╰· ✦ agy is working…",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in bracketed timeline, got:\n%s", want, joined)
		}
	}

	// Every user prompt row spans the full prose column width (3-col rail prefix + 1 pad + proseWidth + 1 pad).
	// At width=96, proseWidth=90 so total width is 95; on wide monitors (>100), it stays capped at 94+5=99.
	for i, pl := range plain {
		if strings.Contains(pl, "Can we draw a bracket around each turn?") || strings.Contains(pl, "let's do full turn") {
			if got := lipgloss.Width(raw[i]); got != 95 {
				t.Fatalf("expected prose-width (95) user prompt row at width 96, got width %d: %q", got, pl)
			}
		}
	}
	wantWidePromptW := 99 + timelineLeftGutter(180)
	for _, ln := range renderTimelineAt(snap, 180, false, false, "✦", now) {
		pl := stripANSI(ln)
		if strings.Contains(pl, "let's do full turn") {
			if got := lipgloss.Width(ln); got != wantWidePromptW {
				t.Fatalf("expected wide-viewport user prompt row capped to gutter+prose (%d), got width %d: %q", wantWidePromptW, got, pl)
			}
		}
	}

	// Verify Turn 1 closes with ╰─ BEFORE Turn 2 opens, and Turn 2 ends with ╰· (no duplicate ╰─).
	firstClose := strings.Index(joined, "\n ╰─\n")
	secondUser := strings.Index(joined, " │  let's do full turn ")
	if firstClose < 0 || secondUser < 0 || firstClose >= secondUser {
		t.Fatalf("expected Turn 1 ╰─ before Turn 2 user prompt, got:\n%s", joined)
	}
	afterSecondUser := joined[secondUser:]
	if strings.Contains(afterSecondUser, "\n ╰─") {
		t.Fatalf("expected in-flight Turn 2 to terminate with ╰· rather than ╰─, got:\n%s", afterSecondUser)
	}

	// Completed state: Turn 2 gets an answer and closes cleanly with ╰─.
	snap.Task.State = core.StateIdle
	snap.Timeline = append(snap.Timeline, manager.TimelineItem{
		Kind:      "assistant",
		Harness:   core.HarnessAgy,
		Text:      "Done — full-turn rail is live.",
		Timestamp: now,
	})
	doneRaw := renderTimelineAt(snap, 96, false, false, "✦", now)
	donePlain := make([]string, len(doneRaw))
	for i, ln := range doneRaw {
		donePlain[i] = stripANSI(ln)
	}
	doneJoined := strings.Join(donePlain, "\n")
	if os.Getenv("DXH_DUMP_FRAMES") != "" {
		t.Logf("\n=== FULL-TURN BRACKET (COMPLETED) ===\n%s\n", doneJoined)
	}
	if strings.Count(doneJoined, "\n ╰─\n") != 2 {
		t.Fatalf("expected exactly 2 closed turns (╰─), got:\n%s", doneJoined)
	}

	// Compact viewport width must never overflow.
	for i, ln := range renderTimelineAt(snap, 36, false, false, "✦", now) {
		if w := lipgloss.Width(ln); w > 36 {
			t.Fatalf("narrow bracketed line %d width %d > 36: %q", i, w, stripANSI(ln))
		}
	}

	// Full Chat View() at 120x30 and 70x20 must fit exact frame geometry.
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
		return &stubAdapter{h: h, events: make(chan core.Event, 8)}, nil
	})
	task, err := mgr.CreateTask("bracket-ui", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "Can we draw a bracket around each turn?"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	v120 := m.View()
	assertLayoutFits(t, "chat-full-turn-bracket-120x30", v120, 120, 30)
	if !strings.Contains(stripANSI(v120), "╭─ You") || !strings.Contains(stripANSI(v120), "╰·") {
		t.Fatalf("expected full-turn bracket in live chat view:\n%s", stripANSI(v120))
	}
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 20})
	assertLayoutFits(t, "chat-full-turn-bracket-70x20", m.View(), 70, 20)
}

func TestChatFooterMergedHarnessModelEffort(t *testing.T) {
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

	m := newTestModel(mgr)

	// 1. Claude session puts harness pill on the left next to session name & folder,
	// and keeps model (default effort) on the right without duplicating harness.
	claudeSnap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-claude",
			Name:          "powerbi integration",
			Cwd:           "/Users/demo/code/microset",
			ActiveHarness: core.HarnessClaude,
			Model:         "claude-opus-5-5",
			Effort:        "",
			State:         core.StateRunning,
		},
		RunningSince:  time.Now().Add(-302 * time.Second),
		ContextTokens: 170000,
		ContextWindow: 200000,
	}
	footer := stripANSI(m.renderChatFooter(claudeSnap, 130, "✦"))
	idxFolder := strings.Index(footer, "microset")
	idxName := strings.Index(footer, "powerbi integration")
	idxH := strings.Index(footer, "claude")
	idxModel := strings.Index(footer, "claude-opus-5-5 (high)")
	if idxFolder < 0 || idxName < 0 || idxH < 0 || idxModel < 0 {
		t.Fatalf("expected folder, name, harness, and model (effort) in footer, got %q", footer)
	}
	if !(idxFolder < idxName && idxName < idxH && idxH < idxModel) {
		t.Fatalf("expected left-to-right order folder < name < harness < model, got (%d, %d, %d, %d) in %q",
			idxFolder, idxName, idxH, idxModel, footer)
	}
	if strings.Contains(footer, "claude/claude-opus-5-5") {
		t.Fatalf("expected harness not duplicated on right side of footer, got %q", footer)
	}
	if lipgloss.Width(footer) > 130 {
		t.Fatalf("footer width %d exceeds 130: %q", lipgloss.Width(footer), footer)
	}

	// 2. Antigravity & Codex show folder -> session -> harness on the left and model (effort) on the right.
	agySnap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-agy",
			Name:          "ui polish",
			Cwd:           "/Users/demo/code/dxh",
			ActiveHarness: core.HarnessAgy,
			Model:         "gemini-4-neon-high",
			State:         core.StateIdle,
		},
	}
	agyFooter := stripANSI(m.renderChatFooter(agySnap, 120, "✦"))
	if !strings.Contains(agyFooter, "antigravity") || !strings.Contains(agyFooter, "gemini-4-neon (high)") {
		t.Fatalf("expected antigravity on left and gemini-4-neon (high) on right, got %q", agyFooter)
	}
	if !(strings.Index(agyFooter, "dxh") < strings.Index(agyFooter, "ui polish") && strings.Index(agyFooter, "ui polish") < strings.Index(agyFooter, "antigravity")) {
		t.Fatalf("expected folder < session < harness order, got %q", agyFooter)
	}

	codexSnap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-codex",
			Name:          "tests",
			Cwd:           "/Users/demo/code/dxh",
			ActiveHarness: core.HarnessCodex,
			Model:         "gpt-5.3-codex",
			Effort:        "xhigh",
			State:         core.StateIdle,
		},
	}
	codexFooter := stripANSI(m.renderChatFooter(codexSnap, 120, "✦"))
	if !strings.Contains(codexFooter, "codex") || !strings.Contains(codexFooter, "gpt-5.3-codex (xhigh)") {
		t.Fatalf("expected codex on left and gpt-5.3-codex (xhigh) on right, got %q", codexFooter)
	}
	if !(strings.Index(codexFooter, "dxh") < strings.Index(codexFooter, "tests") && strings.Index(codexFooter, "tests") < strings.Index(codexFooter, "codex")) {
		t.Fatalf("expected folder < session < harness order, got %q", codexFooter)
	}

	// 3. Narrow terminal (80 cols) sheds extras gracefully without overflowing.
	narrowFooter := stripANSI(m.renderChatFooter(claudeSnap, 80, "✦"))
	if lipgloss.Width(narrowFooter) > 80 {
		t.Fatalf("narrow footer width %d exceeds 80: %q", lipgloss.Width(narrowFooter), narrowFooter)
	}
	if !strings.Contains(narrowFooter, "claude") || !strings.Contains(narrowFooter, "claude-opus-5-5") {
		t.Fatalf("expected harness on left and model preserved at width 80, got %q", narrowFooter)
	}

	// 4. Bottom padding row lifts the footer 1 row above the terminal bottom edge.
	m.width = 120
	m.height = 24
	mainLines := m.renderChatMainPane(codexSnap, 120, "✦")
	if len(mainLines) != 24 {
		t.Fatalf("expected exact height 24, got %d", len(mainLines))
	}
	if strings.TrimSpace(stripANSI(mainLines[len(mainLines)-1])) != "" {
		t.Fatalf("expected blank bottom padding row below footer, got %q", stripANSI(mainLines[len(mainLines)-1]))
	}
	if !strings.Contains(stripANSI(mainLines[len(mainLines)-2]), "codex") {
		t.Fatalf("expected footer on second-to-last row, got %q", stripANSI(mainLines[len(mainLines)-2]))
	}
}

func TestChatScrollUpPinsViewportAndShowsNewContentHint(t *testing.T) {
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

	m := newTestModel(mgr)
	m.width = 100
	m.height = 22
	m.mode = modeChat
	m.showSidebar = false

	var body strings.Builder
	for i := 1; i <= 35; i++ {
		fmt.Fprintf(&body, "Line %02d of initial assistant output.\n", i)
	}
	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-scroll-pin",
			Name:          "scroll-pin",
			Cwd:           "/Users/demo/code/dxh",
			ActiveHarness: core.HarnessClaude,
			State:         core.StateRunning,
		},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Harness: core.HarnessClaude, Text: "Explain how caching works"},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: body.String()},
		},
	}

	// 1. Initial render at bottom, then scroll up 12 lines to read older output.
	_ = m.renderChatMainPane(snap, 100, "✦")
	m.scrollFromBottom = 12
	beforeLines := m.renderChatMainPane(snap, 100, "✦")
	visibleBefore := make([]string, 0, m.chatProseEndY-1)
	for y := 2; y <= m.chatProseEndY; y++ {
		visibleBefore = append(visibleBefore, stripANSI(beforeLines[y]))
	}

	// 2. Assistant streams 8 new lines while the user is scrolled up reading.
	for i := 36; i <= 43; i++ {
		fmt.Fprintf(&body, "Line %02d streamed while reading.\n", i)
	}
	snap.Timeline[1].Text = body.String()
	afterLines := m.renderChatMainPane(snap, 100, "✦")
	visibleAfter := make([]string, 0, m.chatProseEndY-1)
	for y := 2; y <= m.chatProseEndY; y++ {
		visibleAfter = append(visibleAfter, stripANSI(afterLines[y]))
	}

	// The exact visible lines must stay pinned without shifting!
	if strings.Join(visibleBefore, "\n") != strings.Join(visibleAfter, "\n") {
		t.Fatalf("expected viewport to stay pinned while scrolled up during streaming.\nBEFORE:\n%s\nAFTER:\n%s",
			strings.Join(visibleBefore, "\n"), strings.Join(visibleAfter, "\n"))
	}
	if !m.scrollHasNewContent || m.scrollUnreadLines < 8 {
		t.Fatalf("expected scrollHasNewContent=true and scrollUnreadLines>=8, got has=%v unread=%d",
			m.scrollHasNewContent, m.scrollUnreadLines)
	}
	divider := stripANSI(afterLines[m.chatComposerTopY])
	if !strings.Contains(divider, "↓ New content (+") {
		t.Fatalf("expected new-content hint on bottom divider, got %q", divider)
	}

	// 3. Clicking the scroll hint divider jumps straight back to live bottom and clears unread state.
	m.Update(tea.MouseMsg{X: 40, Y: m.chatComposerTopY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.scrollFromBottom != 0 || m.scrollHasNewContent || m.scrollUnreadLines != 0 {
		t.Fatalf("expected click on divider to jump to bottom and clear unread state, got scroll=%d has=%v unread=%d",
			m.scrollFromBottom, m.scrollHasNewContent, m.scrollUnreadLines)
	}
}

func TestChatScrollPositionPersistsAcrossSessionSwitches(t *testing.T) {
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

	dir := t.TempDir()
	taskA, err := mgr.CreateTask("session-a", core.HarnessClaude, dir)
	if err != nil {
		t.Fatalf("CreateTask A: %v", err)
	}
	taskB, err := mgr.CreateTask("session-b", core.HarnessAgy, dir)
	if err != nil {
		t.Fatalf("CreateTask B: %v", err)
	}

	m := newTestModel(mgr)
	m.width = 100
	m.height = 22
	m.mode = modeChat
	m.showSidebar = false

	var bodyA strings.Builder
	for i := 1; i <= 35; i++ {
		fmt.Fprintf(&bodyA, "Session A line %02d.\n", i)
	}
	snapA := manager.TaskSnapshot{
		Task: taskA,
		Timeline: []manager.TimelineItem{
			{Kind: "user", Harness: core.HarnessClaude, Text: "Question A"},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: bodyA.String()},
		},
	}

	// 1. Open Session A, scroll up 14 lines, and record the exact visible window.
	m.setActiveTask(taskA.ID)
	_ = m.renderChatMainPane(snapA, 100, "✦")
	m.scrollFromBottom = 14
	frameA1 := m.renderChatMainPane(snapA, 100, "✦")
	var visA1 []string
	for y := 2; y <= m.chatProseEndY; y++ {
		visA1 = append(visA1, stripANSI(frameA1[y]))
	}

	// 2. Switch to Session B -> Session B starts at bottom (0) without clobbering Session A's saved scroll.
	m.setActiveTask(taskB.ID)
	if m.scrollFromBottom != 0 {
		t.Fatalf("expected fresh Session B to start at bottom (0), got %d", m.scrollFromBottom)
	}

	// 3. While user is away in Session B, Session A receives 6 more lines!
	for i := 36; i <= 41; i++ {
		fmt.Fprintf(&bodyA, "Session A line %02d arrived while away.\n", i)
	}
	snapA.Timeline[1].Text = bodyA.String()

	// 4. Switch back to Session A -> exact reading window stays pinned and shows New content hint!
	m.setActiveTask(taskA.ID)
	if m.scrollFromBottom != 14 {
		t.Fatalf("expected Session A scroll position (14) restored before render, got %d", m.scrollFromBottom)
	}
	frameA2 := m.renderChatMainPane(snapA, 100, "✦")
	var visA2 []string
	for y := 2; y <= m.chatProseEndY; y++ {
		visA2 = append(visA2, stripANSI(frameA2[y]))
	}
	if strings.Join(visA1, "\n") != strings.Join(visA2, "\n") {
		t.Fatalf("expected exact Session A reading window preserved across switch.\nBEFORE:\n%s\nAFTER:\n%s",
			strings.Join(visA1, "\n"), strings.Join(visA2, "\n"))
	}
	if !m.scrollHasNewContent || m.scrollUnreadLines < 6 {
		t.Fatalf("expected unread new content hint on return to Session A, got has=%v unread=%d",
			m.scrollHasNewContent, m.scrollUnreadLines)
	}
	if div := stripANSI(frameA2[m.chatComposerTopY]); !strings.Contains(div, "↓ New content (+") {
		t.Fatalf("expected New content hint on divider after returning to Session A, got %q", div)
	}
}
