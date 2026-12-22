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

// tuiLockOwner records who holds dbPath+".lock": a dxh server, or an older dxh (before 0.3.0)
// that opened the database in its own window. Messages name it by pid and tmux session.
type tuiLockOwner struct {
	PID         int    `json:"pid"`
	TmuxSocket  string `json:"tmux_socket,omitempty"`
	TmuxSession string `json:"tmux_session,omitempty"`
	TmuxPane    string `json:"tmux_pane,omitempty"`
	StartedAt   int64  `json:"started_at"`
	// Server is set when the owner is a dxh server (`dxh _server`), which windows attach to.
	Server bool `json:"server,omitempty"`
}

// acquireServerLock takes a non-blocking exclusive flock on dbPath+".lock" for a dxh server,
// which records itself as one. sole is false when another process holds it (owner then says who,
// best effort, from the lock file); confirmed is set only when the flock itself was taken.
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

func formatAlreadyRunningMessage(dbPath string, owner tuiLockOwner) string {
	if owner.Server {
		return fmt.Sprintf("A dxh server (pid %d) owns %s; dxh windows attach to it.", owner.PID, shortHomeDir(dbPath))
	}
	if owner.PID > 0 {
		return "An " + strings.TrimPrefix(olderDxhText(dbPath, owner), "an ") + "."
	}
	return fmt.Sprintf("Another dxh has %s open.", shortHomeDir(dbPath))
}

// olderDxhText names an older dxh (before 0.3.0) holding the database in its own window, and how
// to move it onto this one.
func olderDxhText(dbPath string, o tuiLockOwner) string {
	where := ""
	if o.TmuxSession != "" {
		where = " in tmux session " + o.TmuxSession
	}
	return fmt.Sprintf("an older dxh (pid %d%s) has %s open itself. Quit it, or type /reload in it to switch it to this dxh",
		o.PID, where, shortHomeDir(dbPath))
}
