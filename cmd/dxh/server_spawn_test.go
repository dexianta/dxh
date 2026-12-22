package main

import (
	"slices"
	"testing"
)

// TestAWindowsEnvLosesItsPaneAndSession: what the server keeps of a window's environment for
// its harnesses drops the window's tmux pane and any dxh session the window itself runs in, so
// a harness never claims that session's identity or bridge.
func TestAWindowsEnvLosesItsPaneAndSession(t *testing.T) {
	env := []string{"PATH=/bin", "TMUX=/tmp/tmux-501/default,1,0", "TMUX_PANE=%3", "DXH_TASK_ID=t-1",
		"DXH_SESSION_NAME=outer", "DXH_TASK_TOKEN=secret", "DXH_BRIDGE_SOCK=/tmp/b.sock", "FOO=bar"}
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
