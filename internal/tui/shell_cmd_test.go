package tui

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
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

	m := newTestModel(mgr)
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

func TestDefaultShellRunnerKillsProcessGroupOnCancel(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan shellRunResult, 1)
	go func() {
		done <- defaultShellRunner(ctx, dir, "sleep 30 & echo $! > "+pidFile+"; wait")
	}()

	var childPID int
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(pidFile); err == nil {
			if p, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && p > 0 {
				childPID = p
				break
			}
		}
	}
	if childPID == 0 {
		cancel()
		t.Fatal("child process did not write pid file")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("defaultShellRunner did not return after cancel")
	}
	// Verify child process in the group was also terminated (ESRCH).
	alive := true
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if err := syscall.Kill(childPID, 0); err != nil {
			alive = false
			break
		}
	}
	if alive {
		_ = syscall.Kill(childPID, syscall.SIGKILL)
		t.Fatalf("orphan child process %d survived shell cancel", childPID)
	}
}

func TestOptionCharsInsertNormallyMidTypingAndStaleRefreshIgnored(t *testing.T) {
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
	task, err := mgr.CreateTask("typing-test", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.inputRunes = []rune("Stra")
	m.inputPos = len(m.inputRunes)

	// Typing ß, π, √ mid-sentence must insert the characters instead of triggering shortcuts.
	for _, r := range []rune{'ß', 'π', '√'} {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if got := string(m.inputRunes); got != "Straßπ√" {
		t.Fatalf("expected Option chars inserted mid-typing, got %q (mode=%v)", got, m.mode)
	}
	if m.mode != modeChat {
		t.Fatalf("expected to stay in modeChat, got %v", m.mode)
	}

	// Stale catalogDiskRefreshMsg with older generation must not overwrite newer sessions.
	m.discoverRes.Sessions = []discover.Session{{Harness: core.HarnessAgy, SessionID: "fresh"}}
	m.catalogScanGen = 5
	m.Update(catalogDiskRefreshMsg{
		gen:      4,
		changed:  true,
		sessions: []discover.Session{{Harness: core.HarnessAgy, SessionID: "stale"}},
	})
	if len(m.discoverRes.Sessions) != 1 || m.discoverRes.Sessions[0].SessionID != "fresh" {
		t.Fatalf("stale catalogDiskRefreshMsg overwrote fresher sessions: %+v", m.discoverRes.Sessions)
	}
}
