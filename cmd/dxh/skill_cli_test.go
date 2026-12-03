package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillCLIInstallShowAndSymlinkPreservation(t *testing.T) {
	// 1. `dxh skill show` prints bundled SKILL.md including TUI guide & CLI commands.
	var showBuf bytes.Buffer
	if err := runSkill([]string{"show"}, &showBuf); err != nil {
		t.Fatalf("runSkill show: %v", err)
	}
	showOut := showBuf.String()
	for _, want := range []string{"name: dxh", "/btw", "/park", "/usage", "dxh sessions", "references/guide.md"} {
		if !strings.Contains(showOut, want) {
			t.Fatalf("expected %q in bundled SKILL.md", want)
		}
	}

	// 2. `dxh skill install --target all` installs SKILL.md + references/guide.md across agents, claude, codex.
	fakeHome := t.TempDir()
	var instBuf bytes.Buffer
	if err := runSkillInstall([]string{"--target", "all"}, fakeHome, &instBuf); err != nil {
		t.Fatalf("runSkillInstall all: %v", err)
	}
	for _, sub := range []string{".agents/skills/dxh", ".claude/skills/dxh", ".codex/skills/dxh"} {
		base := filepath.Join(fakeHome, sub)
		if _, err := os.Stat(filepath.Join(base, "SKILL.md")); err != nil {
			t.Fatalf("expected SKILL.md at %s: %v", base, err)
		}
		if _, err := os.Stat(filepath.Join(base, "references", "guide.md")); err != nil {
			t.Fatalf("expected references/guide.md at %s: %v", base, err)
		}
	}

	// 3. Existing symlink is preserved without --force and replaced when --force is passed.
	linkHome := t.TempDir()
	linkTarget := filepath.Join(t.TempDir(), "repo-skill")
	if err := os.MkdirAll(linkTarget, 0o755); err != nil {
		t.Fatalf("mkdir linkTarget: %v", err)
	}
	agentsDir := filepath.Join(linkHome, ".agents", "skills", "dxh")
	if err := os.MkdirAll(filepath.Dir(agentsDir), 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}
	if err := os.Symlink(linkTarget, agentsDir); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	var keepBuf bytes.Buffer
	if err := runSkillInstall([]string{"--target", "agy"}, linkHome, &keepBuf); err != nil {
		t.Fatalf("runSkillInstall agy (keep symlink): %v", err)
	}
	if !strings.Contains(keepBuf.String(), "kept symlink") {
		t.Fatalf("expected symlink preserved without --force, got %q", keepBuf.String())
	}
	if fi, err := os.Lstat(agentsDir); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected %s to remain a symlink", agentsDir)
	}

	var forceBuf bytes.Buffer
	if err := runSkillInstall([]string{"--target", "agy", "--force"}, linkHome, &forceBuf); err != nil {
		t.Fatalf("runSkillInstall agy --force: %v", err)
	}
	if fi, err := os.Lstat(agentsDir); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected --force to replace symlink with real directory")
	}
	if _, err := os.Stat(filepath.Join(agentsDir, "SKILL.md")); err != nil {
		t.Fatalf("expected SKILL.md after --force install: %v", err)
	}
}
