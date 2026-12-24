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
	if !strings.Contains(view, "$ echo hi") || !strings.Contains(view, "line-1") || !strings.Contains(view, "✓ 0") {
		t.Fatalf("expected shell output card in View(), got:\n%s", view)
	}
	if m.shellBoxTopY <= m.chatComposerTopY {
		t.Fatalf("expected the shell card below the composer: card %d composer %d", m.shellBoxTopY, m.chatComposerTopY)
	}
	if strings.Contains(view, "╭") {
		t.Fatalf("expected the shell card without a frame, got:\n%s", view)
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

// waitLive waits for a live command to finish.
func waitLive(t *testing.T, ls *liveShell) shellRunResult {
	t.Helper()
	select {
	case <-ls.done:
		res, _ := ls.finished()
		return res
	case <-time.After(8 * time.Second):
		ls.stop()
		t.Fatalf("live command did not finish; output so far:\n%s", ls.term.Text())
		return shellRunResult{}
	}
}

// waitText waits until the live command's output contains want.
func waitText(t *testing.T, ls *liveShell, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if strings.Contains(ls.term.Text(), want) {
			return
		}
	}
	ls.stop()
	t.Fatalf("output never showed %q; got:\n%s", want, ls.term.Text())
}

func TestLiveShellRunsOnATerminal(t *testing.T) {
	dir := t.TempDir()
	ls, err := startLiveShell(dir, "printf 'hello\\033[31m world\\033[0m\\n'; test -t 0 && test -t 1 && echo on-a-tty", 80, 10)
	if err != nil {
		t.Fatal(err)
	}
	res := waitLive(t, ls)
	if res.ExitCode != 0 || res.Err != nil {
		t.Fatalf("expected exit 0, got code=%d err=%v", res.ExitCode, res.Err)
	}
	if res.Output != "hello world\non-a-tty" {
		t.Fatalf("expected plain output with the colour codes interpreted, got %q", res.Output)
	}
	// The colour survives into what the card draws.
	sb := 0
	if v := ls.term.View(80, 10, &sb, false); !strings.Contains(v.Rows[0], "\x1b[0;38;5;1m world") {
		t.Fatalf("expected the red span kept in the card, got %q", v.Rows[0])
	}

	ls7, err := startLiveShell(dir, "exit 7", 80, 10)
	if err != nil {
		t.Fatal(err)
	}
	if res := waitLive(t, ls7); res.ExitCode != 7 {
		t.Fatalf("expected exit code 7, got %d", res.ExitCode)
	}
}

func TestLiveShellHiddenPromptGetsTypedInput(t *testing.T) {
	// The prompt shows once echo is off, as sudo's does.
	ls, err := startLiveShell(t.TempDir(), "stty -echo; printf 'pw: '; read x; stty echo; echo; echo got:$x", 80, 10)
	if err != nil {
		t.Fatal(err)
	}
	waitText(t, ls, "pw:")
	ls.send([]byte("s3cret\r"))
	res := waitLive(t, ls)
	if !strings.Contains(res.Output, "got:s3cret") {
		t.Fatalf("expected the program to read the typed line, got %q", res.Output)
	}
	if strings.Count(res.Output, "s3cret") != 1 {
		t.Fatalf("expected the hidden input not echoed, got %q", res.Output)
	}
}

func TestLiveShellStopKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	ls, err := startLiveShell(dir, "sleep 30 & echo $! > "+pidFile+"; wait", 80, 10)
	if err != nil {
		t.Fatal(err)
	}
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
		ls.stop()
		t.Fatal("child process did not write pid file")
	}
	ls.stop()
	res := waitLive(t, ls)
	if res.ExitCode != 130 || res.Err == nil {
		t.Fatalf("expected a stopped result (130), got code=%d err=%v", res.ExitCode, res.Err)
	}
	alive := true
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if err := syscall.Kill(childPID, 0); err != nil {
			alive = false
			break
		}
	}
	if alive {
		_ = syscall.Kill(childPID, syscall.SIGKILL)
		t.Fatalf("orphan child process %d survived stop", childPID)
	}
}

// pumpShell runs the !cmd's tea.Cmds through the model until it finishes.
func pumpShell(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for cmd != nil {
		if time.Now().After(deadline) {
			t.Fatal("!cmd did not finish")
		}
		ch := make(chan tea.Msg, 1)
		go func(c tea.Cmd) { ch <- c() }(cmd)
		var msg tea.Msg
		select {
		case msg = <-ch:
		case <-time.After(8 * time.Second):
			t.Fatal("!cmd event never came")
		}
		_, cmd = m.Update(msg)
		m.View()
		if _, done := msg.(shellResultMsg); done {
			return
		}
	}
}

func TestLiveShellCardTakesKeysThenHandsThemBack(t *testing.T) {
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
	task, err := mgr.CreateTask("live-shell", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	defer m.Close()
	m.width, m.height = 110, 36
	m.mode = modeChat
	m.activeTaskID = task.ID

	m.inputRunes = []rune("!printf 'name? '; read n; echo hi $n")
	m.inputPos = len(m.inputRunes)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected the live command to start")
	}
	m.View()
	sh := m.activeShell()
	if sh == nil || !sh.Focused || m.belowCardShown != "shell" {
		t.Fatalf("expected a focused !cmd card below the composer, got %+v shown=%q", sh, m.belowCardShown)
	}
	if m.shellBoxTopY <= m.chatComposerTopY {
		t.Fatalf("expected the card below the composer: card %d composer %d", m.shellBoxTopY, m.chatComposerTopY)
	}
	waitText(t, sh.live, "name?")
	for _, r := range "bob" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if len(m.inputRunes) != 0 {
		t.Fatalf("typed keys leaked into the composer: %q", string(m.inputRunes))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	pumpShell(t, m, cmd)

	if sh.Running || sh.ExitCode != 0 || !strings.Contains(sh.Output, "hi bob") {
		t.Fatalf("expected the program to get the typed name, got running=%v code=%d out=%q", sh.Running, sh.ExitCode, sh.Output)
	}
	if sh.Focused {
		t.Fatal("expected the keyboard back in the chat once the command finished after Enter")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if string(m.inputRunes) != "x" {
		t.Fatalf("expected typing to reach the composer again, got %q", string(m.inputRunes))
	}
}

func TestShellCardKeepsKeysWhenItEndsMidLine(t *testing.T) {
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
	task, err := mgr.CreateTask("mid-line", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	defer m.Close()
	m.width, m.height = 110, 36
	m.mode = modeChat
	m.activeTaskID = task.ID

	// The prompt gives up while you're half-way through typing (sudo timing out, say).
	m.inputRunes = []rune("!printf 'pw: '; sleep 0.4")
	m.inputPos = len(m.inputRunes)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.View()
	for _, r := range "hunt" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	pumpShell(t, m, cmd)
	sh := m.activeShell()
	if sh.Running || !sh.Focused {
		t.Fatalf("expected the finished card to keep the keyboard, running=%v focused=%v", sh.Running, sh.Focused)
	}
	for _, r := range "er2" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.inputRunes) != 0 {
		t.Fatalf("the rest of the password reached the composer: %q", string(m.inputRunes))
	}
	if sh.Focused {
		t.Fatal("expected Enter to hand the keyboard back")
	}
	if m.mode != modeChat {
		t.Fatalf("expected to stay in the chat, got %v", m.mode)
	}
}

func TestEscOnUnfocusedRunningCardStopsIt(t *testing.T) {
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
	task, err := mgr.CreateTask("esc-stop", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	defer m.Close()
	m.width, m.height = 110, 36
	m.mode = modeChat
	m.activeTaskID = task.ID

	m.inputRunes = []rune("!sleep 30")
	m.inputPos = len(m.inputRunes)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.View()
	sh := m.activeShell()
	m.Update(tea.KeyMsg{Type: tea.KeyEsc}) // first Esc: back to the chat, still running
	if sh.Focused || !sh.Running || !sh.Visible || m.mode != modeChat {
		t.Fatalf("expected Esc to hand back the keyboard only: focused=%v running=%v visible=%v", sh.Focused, sh.Running, sh.Visible)
	}
	m.View()
	if view := stripANSI(m.View()); !strings.Contains(view, "! ⏎ to type") {
		t.Fatalf("expected the unfocused card to say how to type into it again, got:\n%s", view)
	}
	// A bare ! gives it the keyboard back.
	m.inputRunes = []rune("!")
	m.inputPos = 1
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !sh.Focused {
		t.Fatal("expected a bare ! to refocus the running command")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.View()
	m.Update(tea.KeyMsg{Type: tea.KeyEsc}) // second Esc: stop it
	pumpShell(t, m, cmd)
	if sh.Running || sh.Visible || sh.ExitCode != 130 {
		t.Fatalf("expected the second Esc to stop and hide it, running=%v visible=%v code=%d", sh.Running, sh.Visible, sh.ExitCode)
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

func TestQueueHintShowsOnceAboveTheDock(t *testing.T) {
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
	task, err := mgr.CreateTask("dock-rule", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snap := manager.TaskSnapshot{
		Task:    core.Task{ID: task.ID, Name: "dock-rule", Cwd: task.Cwd, ActiveHarness: core.HarnessAgy, State: core.StateRunning},
		BgTasks: []core.BgTaskInfo{{ID: "conv/task-1", Command: "python3 serve.py", UpdatedAt: time.Now()}},
	}
	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.width, m.height = 100, 28
	m.inputRunes = []rune("ok, i'm")
	m.inputPos = len(m.inputRunes)
	plain := stripANSI(strings.Join(m.renderChatMainPane(snap, 100, "✦"), "\n"))
	if !strings.Contains(plain, "1 background task running") {
		t.Fatalf("expected the dock below the composer:\n%s", plain)
	}
	if n := strings.Count(plain, "Enter queue"); n != 1 {
		t.Fatalf("expected the queue hint once (on the composer's rule), got %d:\n%s", n, plain)
	}
}

func TestKeyByKeyProgramHandsBackKeysWhenItQuits(t *testing.T) {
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
	task, err := mgr.CreateTask("raw-mode", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	defer m.Close()
	m.width, m.height = 110, 36
	m.mode = modeChat
	m.activeTaskID = task.ID

	// Like top or a menu: reads one key without waiting for Enter, then quits.
	m.inputRunes = []rune("!stty -icanon -echo; printf 'press q '; head -c 1 >/dev/null; stty sane; echo bye")
	m.inputPos = len(m.inputRunes)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.View()
	sh := m.activeShell()
	waitText(t, sh.live, "press q")
	time.Sleep(100 * time.Millisecond)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	pumpShell(t, m, cmd)
	if sh.Running || sh.Focused || !strings.Contains(sh.Output, "bye") {
		t.Fatalf("expected the finished program to hand keys back, running=%v focused=%v out=%q", sh.Running, sh.Focused, sh.Output)
	}
}
