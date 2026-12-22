package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestAWindowsEnvLosesItsPaneAndSession: what the server keeps of a window's environment for
// its harnesses drops the window's tmux pane and any dxh session the window itself runs in, so
// a harness never claims that session's identity or bridge, and what a /reload handed the
// window, so a dxh started in a harness's shell doesn't jump into the session reloaded from.
func TestAWindowsEnvLosesItsPaneAndSession(t *testing.T) {
	env := []string{"PATH=/bin", "TMUX=/tmp/tmux-501/default,1,0", "TMUX_PANE=%3", "DXH_TASK_ID=t-1",
		"DXH_SESSION_NAME=outer", "DXH_TASK_TOKEN=secret", "DXH_BRIDGE_SOCK=/tmp/b.sock", "FOO=bar",
		"DXH_RELOAD_TASK_ID=t-2", "DXH_RELOAD_NOTE=✓ Updated dxh", "DXH_RELOAD_ALT_SCREEN=1"}
	got := scrubbedEnv(env)
	if want := []string{"PATH=/bin", "FOO=bar"}; !slices.Equal(got, want) {
		t.Fatalf("kept %q, want %q", got, want)
	}
	if env[1] != "TMUX=/tmp/tmux-501/default,1,0" {
		t.Fatal("scrubbing changed the window's own slice")
	}
	if scrubbedEnv(nil) != nil {
		t.Fatal("no environment became an empty one, which would replace the server's")
	}
}

// TestSpawnFailureNamesAnOlderDxh: a server that lost the database to another server is no
// failure (the window reaches the winner); one that lost it to an older dxh, which opens the
// database itself, is, naming that dxh's pid; any other early exit shows the log.
func TestSpawnFailureNamesAnOlderDxh(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "dxh.db")
	logPath := filepath.Join(dir, "server.log")
	if err := os.WriteFile(logPath, []byte("dxh server error: something broke\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	exit := func(code int) error {
		return exec.Command("sh", "-c", fmt.Sprintf("exit %d", code)).Run()
	}
	writeOwner := func(server bool) {
		rec := fmt.Sprintf(`{"pid":%d,"started_at":1,"server":%v,"tmux_session":"work"}`, os.Getpid(), server)
		if err := os.WriteFile(db+".lock", []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeOwner(true)
	if err := spawnFailure(db, logPath, false, exit(exitServerRunning)); err != nil {
		t.Fatalf("losing to another server: %v", err)
	}
	writeOwner(false)
	err := spawnFailure(db, logPath, false, exit(exitServerRunning))
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("older dxh (pid %d in tmux session work)", os.Getpid())) || !strings.Contains(err.Error(), "/reload") {
		t.Fatalf("losing to an older dxh: %v", err)
	}
	if err := spawnFailure(db, logPath, true, exit(1)); err != nil {
		t.Fatalf("one that served, then died: %v", err)
	}
	if err := spawnFailure(db, logPath, false, exit(1)); err == nil || !strings.Contains(err.Error(), "something broke") {
		t.Fatalf("an early exit: %v", err)
	}
}
