package discover

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

func writeSkillFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverSkillsIn(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()

	// 1. Shared ~/.agents/skills/ci-runner (folded block scalar >-)
	writeSkillFile(t, filepath.Join(home, ".agents", "skills", "ci-runner"), `---
name: ci-runner
description: >-
  Discover and inspect self-hosted CI runners
  and recent build logs.
---
# CI Runner
`)
	// Symlink ~/.claude/skills/ci-runner -> ~/.agents/skills/ci-runner (must follow symlink and merge cleanly)
	if err := os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".agents", "skills", "ci-runner"), filepath.Join(home, ".claude", "skills", "ci-runner")); err != nil {
		t.Fatal(err)
	}

	// 2. Claude-only skill with quoted single-line description
	writeSkillFile(t, filepath.Join(home, ".claude", "skills", "agent-status"), `---
name: agent-status
description: "Scan recent Claude and Codex sessions."
---
# Agent status
`)

	// 3. Codex-only skill + hidden .system directory that must be skipped
	writeSkillFile(t, filepath.Join(home, ".codex", "skills", "workspace-cli"), `---
name: workspace-cli
description: >
  Operate a demo workspace
  through its CLI.
---
`)
	writeSkillFile(t, filepath.Join(home, ".codex", "skills", ".system", "internal-helper"), `---
name: internal-helper
description: should be skipped
---
`)

	// 4. Project-local skill overriding a user skill of the same name + a project-only skill
	writeSkillFile(t, filepath.Join(home, ".codex", "skills", "deploy"), `---
name: deploy
description: Global deploy helper
---
`)
	writeSkillFile(t, filepath.Join(proj, ".claude", "skills", "deploy"), `---
name: deploy
description: Project-specific deploy runbook
---
`)
	writeSkillFile(t, filepath.Join(proj, ".agents", "skills", "repo-guide"), `# Repo Guide

Plain prose fallback when no frontmatter exists.
`)

	skills := DiscoverSkillsIn(proj, home)
	if len(skills) != 5 {
		t.Fatalf("expected 5 skills (skipping .system, merging ci-runner & deploy), got %d: %+v", len(skills), skills)
	}

	// Project skills come first, sorted alphabetically: deploy, repo-guide
	if skills[0].Name != "deploy" || skills[0].Scope != SkillScopeProject {
		t.Fatalf("expected skills[0] to be project skill 'deploy', got %+v", skills[0])
	}
	if skills[0].Description != "Project-specific deploy runbook" {
		t.Fatalf("expected project description precedence, got %q", skills[0].Description)
	}
	if !strings.HasPrefix(skills[0].Path, filepath.Join(proj, ".claude")) {
		t.Fatalf("expected project path precedence, got %q", skills[0].Path)
	}
	if !skills[0].HasHarness(core.HarnessClaude) || !skills[0].HasHarness(core.HarnessCodex) {
		t.Fatalf("expected merged harnesses claude+codex on deploy, got %+v", skills[0].Harnesses)
	}

	if skills[1].Name != "repo-guide" || skills[1].Scope != SkillScopeProject {
		t.Fatalf("expected skills[1] to be project skill 'repo-guide', got %+v", skills[1])
	}
	if skills[1].Description != "Plain prose fallback when no frontmatter exists." {
		t.Fatalf("expected prose fallback description, got %q", skills[1].Description)
	}

	// User skills next, sorted alphabetically: agent-status, ci-runner, workspace-cli
	if skills[2].Name != "agent-status" || skills[2].Description != "Scan recent Claude and Codex sessions." {
		t.Fatalf("unexpected skills[2]: %+v", skills[2])
	}
	if !skills[2].HasHarness(core.HarnessClaude) || skills[2].HasHarness(core.HarnessCodex) {
		t.Fatalf("expected agent-status to be claude-only, got %+v", skills[2].Harnesses)
	}

	if skills[3].Name != "ci-runner" || skills[3].Description != "Discover and inspect self-hosted CI runners and recent build logs." {
		t.Fatalf("unexpected skills[3]: %+v", skills[3])
	}
	if len(skills[3].Sources) != 2 {
		t.Fatalf("expected 2 merged sources (agents + claude symlink) for ci-runner, got %+v", skills[3].Sources)
	}
	if got := skills[3].PathForHarness(core.HarnessClaude); !strings.Contains(got, filepath.Join(".claude", "skills", "ci-runner")) {
		t.Fatalf("expected PathForHarness(claude) to prefer .claude symlink, got %q", got)
	}
	if got := skills[3].PathForHarness(core.HarnessAgy); !strings.Contains(got, filepath.Join(".agents", "skills", "ci-runner")) {
		t.Fatalf("expected PathForHarness(agy) to prefer .agents path, got %q", got)
	}

	if skills[4].Name != "workspace-cli" || skills[4].Description != "Operate a demo workspace through its CLI." {
		t.Fatalf("unexpected skills[4]: %+v", skills[4])
	}
	if !skills[4].HasHarness(core.HarnessCodex) || skills[4].HasHarness(core.HarnessClaude) {
		t.Fatalf("expected workspace-cli to be codex-only, got %+v", skills[4].Harnesses)
	}
}
