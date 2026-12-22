package adapter

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

// TestApplyEnvNeverWritesIntoItsBase: one window's environment is the base of every session
// that window drives, and launches run at once. Built with room to spare, a base appended to in
// place would hand one launch another's DXH_TASK_ID; each launch must get its own, over the
// window's, with PWD naming the harness's folder.
func TestApplyEnvNeverWritesIntoItsBase(t *testing.T) {
	base := make([]string, 0, 64)
	base = append(base, "FOO=window", "DXH_TASK_ID=from-the-window", "PWD=/window/dir", "OLDPWD=/before")
	dir := t.TempDir()
	var wg sync.WaitGroup
	envs := make([][]string, 32)
	for i := range envs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command("true")
			cmd.Dir = dir
			applyEnv(cmd, base, []string{"DXH_TASK_ID=" + strconv.Itoa(i)})
			envs[i] = cmd.Environ()
		}()
	}
	wg.Wait()
	for i, env := range envs {
		if got := envValueOr(env, "DXH_TASK_ID"); got != strconv.Itoa(i) {
			t.Fatalf("launch %d runs as task %q", i, got)
		}
		if got := envValueOr(env, "FOO"); got != "window" {
			t.Fatalf("launch %d lost the window's FOO: %q", i, got)
		}
		if got := envValueOr(env, "PWD"); got != dir {
			t.Fatalf("launch %d has PWD %q, want the harness's folder %q", i, got, dir)
		}
		if _, ok := envValue(env, "OLDPWD"); ok {
			t.Fatalf("launch %d kept the window's OLDPWD", i)
		}
	}
	if len(base) != 4 || base[1] != "DXH_TASK_ID=from-the-window" {
		t.Fatalf("the base changed: %q", base)
	}
	// Without a base, a launch with nothing extra keeps dxh's own environment untouched.
	cmd := exec.Command("true")
	applyEnv(cmd, nil, nil)
	if cmd.Env != nil {
		t.Fatalf("no base and no extras set %q", cmd.Env)
	}
}

func envValueOr(env []string, key string) string {
	v, _ := envValue(env, key)
	return v
}

// TestHarnessFoundAlongTheWindowsPath: the harness binary comes from the window's PATH, which
// may have a claude the server's doesn't (nvm, a venv). Relative and non-executable entries are
// passed over.
func TestHarnessFoundAlongTheWindowsPath(t *testing.T) {
	notExec, withBin := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(notExec, "claude"), []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(withBin, "claude")
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=relative/bin" + string(filepath.ListSeparator) + notExec + string(filepath.ListSeparator) + withBin}
	if got := harnessBinary("claude", StartOptions{BaseEnv: env}); got != want {
		t.Fatalf("found %q, want the window's %q", got, want)
	}
	if got := harnessBinary("claude", StartOptions{BaseEnv: env, BinaryPath: "/set/claude"}); got != "/set/claude" {
		t.Fatalf("BinaryPath lost to the window's PATH: %q", got)
	}
}
