package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestShellBangCommandFlowAndDismiss(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	defer mgr.Close()

	cwd := t.TempDir()
	task, err := mgr.CreateTask("shell-ui", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	m := NewModel(mgr)
	defer m.Close()
	m.width = 110
	m.height = 36
	m.mode = modeChat
	m.activeTaskID = task.ID

	var ranCwd, ranCmd string
	m.shellRunner = func(ctx context.Context, dir, cmd string) shellRunResult {
		ranCwd = dir
		ranCmd = cmd
		return shellRunResult{
			Output:   "line-1\nline-2\nline-3",
			ExitCode: 0,
			Duration: 15 * time.Millisecond,
		}
	}

	// Typing `!echo hi` switches composer caret to `$ ` before Enter.
	m.inputRunes = []rune("!echo hi")
	m.inputPos = len(m.inputRunes)
	snap, _ := mgr.Snapshot(task.ID)
	comp := stripANSI(strings.Join(m.renderComposer(snap, 100), "\n"))
	if !strings.Contains(comp, "$ !echo hi") {
		t.Fatalf("expected shell caret '$ ' for !cmd input, got %q", comp)
	}

	// Pressing Enter runs shell command locally without polluting timeline.
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("expected async tea.Cmd for !echo hi")
	}
	if len(m.inputRunes) != 0 {
		t.Fatalf("expected composer cleared after !cmd submit")
	}
	msg := cmd()
	m.Update(msg)

	if ranCwd != cwd || ranCmd != "echo hi" {
		t.Fatalf("expected runner (%q, %q), got (%q, %q)", cwd, "echo hi", ranCwd, ranCmd)
	}
	snapAfter, _ := mgr.Snapshot(task.ID)
	if len(snapAfter.Timeline) != 0 {
		t.Fatalf("expected !cmd not to pollute chat timeline, got %d items", len(snapAfter.Timeline))
	}

	view := stripANSI(m.View())
	if !strings.Contains(view, "$ !echo hi") || !strings.Contains(view, "line-1") || !strings.Contains(view, "✓ 0") {
		t.Fatalf("expected shell output box in View(), got:\n%s", view)
	}

	// `/copy !` copies shell output to clipboard.
	var copied string
	origClip := clipboardWriter
	clipboardWriter = func(s string) error {
		copied = s
		return nil
	}
	defer func() { clipboardWriter = origClip }()
	m.executeCopyCommand(snapAfter, "!")
	if copied != "line-1\nline-2\nline-3" {
		t.Fatalf("expected copied shell output, got %q", copied)
	}

	// Esc dismisses the shell card without leaving Chat.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc to dismiss shell box and stay in modeChat, got %v", m.mode)
	}
	if s := m.activeShell(); s != nil && s.Visible {
		t.Fatalf("expected shell box hidden after Esc")
	}
}

func TestDefaultShellRunnerRealCommand(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	res := defaultShellRunner(ctx, dir, "printf 'hello\\033[31m world\\033[0m\\n'")
	if res.ExitCode != 0 || res.Err != nil {
		t.Fatalf("expected exit 0, got code=%d err=%v", res.ExitCode, res.Err)
	}
	if res.Output != "hello world" {
		t.Fatalf("expected ANSI-stripped 'hello world', got %q", res.Output)
	}

	failRes := defaultShellRunner(ctx, dir, "exit 7")
	if failRes.ExitCode != 7 {
		t.Fatalf("expected exit code 7, got %d", failRes.ExitCode)
	}
}
