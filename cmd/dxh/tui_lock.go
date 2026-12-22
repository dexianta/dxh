package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// tuiLockOwner records who currently holds dbPath+".lock" so a second `dxh`
// invocation can switch/attach to the running tmux session or report the owner cleanly.
type tuiLockOwner struct {
	PID         int    `json:"pid"`
	TmuxSocket  string `json:"tmux_socket,omitempty"`
	TmuxSession string `json:"tmux_session,omitempty"`
	TmuxPane    string `json:"tmux_pane,omitempty"`
	StartedAt   int64  `json:"started_at"`
	// Server is set when the owner is a dxh server (`dxh _server`), which windows attach to.
	Server bool `json:"server,omitempty"`
}

// acquireTUILock takes a non-blocking exclusive flock on dbPath+".lock". It reports
// held=false when another dxh TUI already holds it. Release is always safe to call.
func acquireTUILock(dbPath string) (release func(), held bool) {
	rel, sole, _, _ := acquireExclusiveTUILock(dbPath)
	return rel, sole
}

// acquireExclusiveTUILock distinguishes sole-instance ownership (sole) from
// confirmed kernel LOCK_EX ownership (confirmed). When sole=false, owner contains
// best-effort metadata read from the lock file.
func acquireExclusiveTUILock(dbPath string) (release func(), sole bool, confirmed bool, owner tuiLockOwner) {
	return acquireOwnerLock(dbPath, currentTUILockOwner)
}

// acquireServerLock is acquireExclusiveTUILock for a dxh server, which records itself as one.
func acquireServerLock(dbPath string) (release func(), sole bool, confirmed bool, owner tuiLockOwner) {
	return acquireOwnerLock(dbPath, func() tuiLockOwner {
		o := currentTUILockOwner()
		o.Server = true
		return o
	})
}

func acquireOwnerLock(dbPath string, self func() tuiLockOwner) (release func(), sole bool, confirmed bool, owner tuiLockOwner) {
	lockPath := dbPath + ".lock"
	if dir := filepath.Dir(lockPath); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o700)
	}
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return func() {}, true, false, tuiLockOwner{} // cannot tell; don't confirm ownership
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return func() {}, false, false, readTUILockOwner(lockPath)
		}
		return func() {}, true, false, tuiLockOwner{}
	}

	me := self()
	writeTUILockOwner(f, me)

	return func() {
		_ = f.Truncate(0)
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true, true, me
}

func currentTUILockOwner() tuiLockOwner {
	o := tuiLockOwner{
		PID:       os.Getpid(),
		StartedAt: time.Now().Unix(),
	}
	if sock := currentTmuxSocket(); sock != "" {
		o.TmuxSocket = sock
		o.TmuxPane = strings.TrimSpace(os.Getenv("TMUX_PANE"))
		o.TmuxSession = queryTmuxSessionName(sock, o.TmuxPane)
	}
	return o
}

func currentTmuxSocket() string {
	raw := strings.TrimSpace(os.Getenv("TMUX"))
	if raw == "" {
		return ""
	}
	sock, _, _ := strings.Cut(raw, ",")
	return strings.TrimSpace(sock)
}

func queryTmuxSessionName(socket, pane string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	args := []string{}
	if socket != "" {
		args = append(args, "-S", socket)
	}
	args = append(args, "display-message", "-p")
	if pane != "" {
		args = append(args, "-t", pane)
	}
	args = append(args, "#{session_name}")
	out, err := exec.CommandContext(ctx, "tmux", args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func writeTUILockOwner(f *os.File, owner tuiLockOwner) {
	b, err := json.Marshal(owner)
	if err != nil {
		return
	}
	_, _ = f.Seek(0, 0)
	_ = f.Truncate(0)
	_, _ = f.Write(append(b, '\n'))
	_ = f.Sync()
}

func readTUILockOwner(lockPath string) tuiLockOwner {
	b, err := os.ReadFile(lockPath)
	if err != nil {
		return tuiLockOwner{}
	}
	var o tuiLockOwner
	if err := json.Unmarshal(b, &o); err != nil {
		return tuiLockOwner{}
	}
	return o
}

type tmuxAttachPlan struct {
	action string   // "" | "switch" | "attach"
	args   []string // arguments to `tmux`
}

// buildTmuxAttachPlan decides whether a second `dxh` invocation can cleanly hand off
// to an already-running `dxh` inside tmux. Never nests tmux inside a different tmux server.
func buildTmuxAttachPlan(owner tuiLockOwner, callerTmuxSock, callerTmuxPane string) tmuxAttachPlan {
	if owner.TmuxSession == "" && owner.TmuxPane == "" {
		return tmuxAttachPlan{}
	}
	baseArgs := func() []string {
		if owner.TmuxSocket != "" {
			return []string{"-S", owner.TmuxSocket}
		}
		return nil
	}
	if callerTmuxSock != "" {
		// Inside tmux: only switch if we're attached to the same tmux server (never nest).
		if owner.TmuxSocket == "" || callerTmuxSock != owner.TmuxSocket {
			return tmuxAttachPlan{}
		}
		if owner.TmuxPane != "" && callerTmuxPane == owner.TmuxPane {
			return tmuxAttachPlan{}
		}
		target := owner.TmuxPane
		if target == "" {
			target = owner.TmuxSession
		}
		return tmuxAttachPlan{
			action: "switch",
			args:   append(baseArgs(), "switch-client", "-t", target),
		}
	}
	if owner.TmuxSession == "" {
		return tmuxAttachPlan{}
	}
	return tmuxAttachPlan{
		action: "attach",
		args:   append(baseArgs(), "attach-session", "-t", owner.TmuxSession),
	}
}

func isStdioTTY() bool {
	inInfo, err1 := os.Stdin.Stat()
	outInfo, err2 := os.Stdout.Stat()
	if err1 != nil || err2 != nil {
		return false
	}
	return (inInfo.Mode()&os.ModeCharDevice) != 0 && (outInfo.Mode()&os.ModeCharDevice) != 0
}

// tryAttachExistingTmux switches or attaches the user's terminal to the existing tmux
// session running dxh. Returns true if the handoff succeeded.
func tryAttachExistingTmux(owner tuiLockOwner) bool {
	if !isStdioTTY() {
		return false
	}
	plan := buildTmuxAttachPlan(owner, currentTmuxSocket(), strings.TrimSpace(os.Getenv("TMUX_PANE")))
	if plan.action == "" {
		return false
	}
	tmuxBin, err := exec.LookPath("tmux")
	if err != nil {
		return false
	}
	// Verify the target tmux session is actually alive before handing off stdio.
	if owner.TmuxSession != "" {
		checkArgs := []string{}
		if owner.TmuxSocket != "" {
			checkArgs = append(checkArgs, "-S", owner.TmuxSocket)
		}
		checkArgs = append(checkArgs, "has-session", "-t", owner.TmuxSession)
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		err := exec.CommandContext(ctx, tmuxBin, checkArgs...).Run()
		cancel()
		if err != nil {
			return false
		}
	}
	// When attaching from outside tmux, pre-select the exact window/pane running dxh.
	if plan.action == "attach" && owner.TmuxPane != "" {
		selArgs := []string{}
		if owner.TmuxSocket != "" {
			selArgs = append(selArgs, "-S", owner.TmuxSocket)
		}
		selArgs = append(selArgs, "select-window", "-t", owner.TmuxPane, ";", "select-pane", "-t", owner.TmuxPane)
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_ = exec.CommandContext(ctx, tmuxBin, selArgs...).Run()
		cancel()
	}
	cmd := exec.Command(tmuxBin, plan.args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run() == nil
}

func formatAlreadyRunningMessage(dbPath string, owner tuiLockOwner) string {
	if owner.Server {
		return fmt.Sprintf("A dxh server (pid %d) owns %s.\nAttach a window to it with: %s=1 dxh", owner.PID, shortHomeDir(dbPath), envServer)
	}
	var b strings.Builder
	b.WriteString("dxh is already running")
	if owner.PID > 0 {
		fmt.Fprintf(&b, " (pid %d", owner.PID)
		if owner.TmuxSession != "" {
			fmt.Fprintf(&b, ", tmux session %q", owner.TmuxSession)
		}
		b.WriteString(")")
	} else if owner.TmuxSession != "" {
		fmt.Fprintf(&b, " (tmux session %q)", owner.TmuxSession)
	}
	fmt.Fprintf(&b, " on %s.\n", shortHomeDir(dbPath))
	b.WriteString("Only one dxh TUI may own a database at a time so sessions and remote-control stay in sync.")
	if owner.TmuxSession != "" {
		fmt.Fprintf(&b, "\nAttach with: tmux attach -t %s", owner.TmuxSession)
	} else {
		b.WriteString("\nTip: run dxh inside tmux to reattach from any terminal, or pass --db <path> for an isolated instance.")
	}
	return b.String()
}
