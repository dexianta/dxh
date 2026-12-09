//go:build unix

package discover

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestInstallMethodAndUpdateCommand(t *testing.T) {
	dir := t.TempDir()
	launcher := filepath.Join(dir, "codex.js")
	if err := os.WriteFile(launcher, []byte("#!/usr/bin/env node\nrequire('x')\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(dir, "codex")
	if err := os.WriteFile(native, []byte{0xcf, 0xfa, 0xed, 0xfe}, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/opt/homebrew/lib/node_modules/@openai/codex/bin/codex.js": MethodNPM,
		"/opt/homebrew/Cellar/codex/0.172.0/bin/codex":              MethodHomebrew,
		"/opt/homebrew/Caskroom/claude-code/2.1.0/claude":           MethodHomebrew,
		launcher: MethodNPM, // a Node script outside node_modules
		native:   MethodBinary,
	} {
		if got := installMethod(path); got != want {
			t.Fatalf("installMethod(%q) = %q, want %q", path, got, want)
		}
	}
	for _, tc := range []struct {
		h      core.Harness
		method string
		want   string
	}{
		{core.HarnessCodex, MethodNPM, "npm install -g @openai/codex@latest"},
		{core.HarnessCodex, MethodHomebrew, "brew upgrade codex"},
		{core.HarnessCodex, MethodBinary, ""},
		{core.HarnessClaude, MethodBinary, "claude update"},
		{core.HarnessClaude, MethodNPM, "npm install -g @anthropic-ai/claude-code@latest"},
		{core.HarnessAgy, MethodBinary, ""},
	} {
		if got := updateCommand(tc.h, tc.method); got != tc.want {
			t.Fatalf("updateCommand(%s, %s) = %q, want %q", tc.h, tc.method, got, tc.want)
		}
	}
}

// Doctor reports an installed CLI's version, and a session listing that never answers as a
// failure within its deadline (not a hang).
func TestDoctorReportsAStuckCLIWithinItsDeadline(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\n--version) echo 'codex-cli 9.9.9' ;;\n*) sleep 30 & wait ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	c := Doctor(ctx, core.HarnessCodex)
	if took := time.Since(start); took > 6*time.Second {
		t.Fatalf("Doctor took %v past a 1s deadline", took)
	}
	if !c.Installed || c.Version != "codex-cli 9.9.9" || c.Method != MethodBinary {
		t.Fatalf("unexpected check: %+v", c)
	}
	if c.ListOK || c.ListErr == "" {
		t.Fatalf("a listing that never answers should be reported as failed: %+v", c)
	}
}
