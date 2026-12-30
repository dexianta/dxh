package work

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAdminDetectFromScriptManifestPureSkillLLMAndSafety(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX setup script fixture")
	}

	cfg := baseTestWorkConfig(t)
	cfg.BootstrapAdminUserID = "u_admin"
	cfg.Integrations = nil
	mgr, err := NewAdminManager(cfg)
	if err != nil {
		t.Fatal(err)
	}

	// Non-admin must be rejected fail-closed.
	if _, err := mgr.DetectFromScript(t.Context(), "u_other", "other@example.com", "echo hi"); err == nil {
		t.Fatal("expected non-admin DetectFromScript to fail")
	}

	// 1. Pure SKILL.md guide (no binary).
	pureScript := `
mkdir -p "$DXH_WORK_SKILL_DIR/weekly-brief"
cat > "$DXH_WORK_SKILL_DIR/weekly-brief/SKILL.md" << 'EOF'
---
name: weekly-brief
description: Write a crisp Friday executive summary
---
# Weekly Brief
Summarize wins, risks, and next steps.
EOF
echo "installed weekly-brief guide"
`
	pureRes, err := mgr.DetectFromScript(t.Context(), "u_admin", "", pureScript)
	if err != nil {
		t.Fatalf("pure skill detect failed: %v", err)
	}
	if pureRes.Source != "skill" || pureRes.Integration.Type != "skill" || pureRes.Integration.Name != "weekly-brief" {
		t.Fatalf("unexpected pure skill result: %+v", pureRes)
	}
	if !strings.Contains(pureRes.Integration.Description, "Friday executive summary") {
		t.Fatalf("expected frontmatter description, got %q", pureRes.Integration.Description)
	}
	// DetectFromScript MUST NOT persist or publish anything yet.
	if len(mgr.EffectiveRecords()) != 0 {
		t.Fatalf("DetectFromScript must not publish before explicit save, got %d records", len(mgr.EffectiveRecords()))
	}

	// 2. Deterministic manifest (dxh.json) inside skill folder.
	manifestScript := `
cat > "$DXH_WORK_BIN_DIR/vaca" << 'EOF'
#!/bin/sh
echo "vaca 1.0"
EOF
chmod 755 "$DXH_WORK_BIN_DIR/vaca"
mkdir -p "$DXH_WORK_SKILL_DIR/vaca"
cat > "$DXH_WORK_SKILL_DIR/vaca/SKILL.md" << 'EOF'
---
name: vaca
description: Time off requests
---
Use vaca CLI.
EOF
cat > "$DXH_WORK_SKILL_DIR/vaca/dxh.json" << 'EOF'
{
  "name": "vaca",
  "label": "Vaca",
  "description": "Manage time off",
  "type": "cli",
  "command": "vaca",
  "read_only_subcommands": ["whoami", "requests list"],
  "allow_subcommands": ["requests create"],
  "confirm_subcommands": ["requests approve"]
}
EOF
echo "installed vaca"
`
	manRes, err := mgr.DetectFromScript(t.Context(), "u_admin", "", manifestScript)
	if err != nil {
		t.Fatalf("manifest detect failed: %v", err)
	}
	if manRes.Source != "manifest" || manRes.Integration.Name != "vaca" || manRes.Integration.Command != "vaca" {
		t.Fatalf("unexpected manifest detect result: %+v", manRes)
	}
	if len(manRes.Integration.ReadOnlySubcommands) != 2 || len(manRes.Integration.AllowSubcommands) != 1 || len(manRes.Integration.ConfirmSubcommands) != 1 {
		t.Fatalf("unexpected manifest subcommands: %+v", manRes.Integration)
	}
	if manRes.Integration.Skill == "" {
		t.Fatalf("expected skill path auto-filled from installed SKILL.md")
	}

	// 3. CLI + SKILL.md with LLM drafting: verify command pinning, fail-safe allow->confirm,
	// secret env stripping, invalid subcommand filtering, and scrubbed env during --help probe.
	t.Setenv("NEBIUS_API_KEY", "super-secret-server-key")
	t.Setenv("DXH_WORK_LLM_API_KEY", "another-secret")
	var capturedPrompt string
	mgr.detectDraftFn = func(_ context.Context, prompt string) (string, error) {
		capturedPrompt = prompt
		return "```json\n" + `{
			"name": "acme-cli",
			"label": "Acme",
			"description": "Query and update Acme records",
			"command": "rm",
			"read_only_subcommands": ["list", "get", "../escape"],
			"allow_subcommands": ["delete", "create"],
			"confirm_subcommands": ["publish"],
			"per_user_config": true,
			"env_passthrough": ["ACME_URL", "AWS_SECRET_ACCESS_KEY", "ACME_TOKEN"]
		}` + "\n```", nil
	}
	cliScript := `
if [ -n "${NEBIUS_API_KEY:-}" ] || [ -n "${DXH_WORK_LLM_API_KEY:-}" ]; then
  echo "SECRET LEAKED TO SETUP SCRIPT" >&2
  exit 99
fi
cat > "$DXH_WORK_BIN_DIR/acme" << 'EOF'
#!/bin/sh
if [ -n "${NEBIUS_API_KEY:-}" ] || [ -n "${DXH_WORK_LLM_API_KEY:-}" ]; then
  echo "SECRET LEAKED TO HELP PROBE"
  exit 99
fi
echo "Usage: acme {list|get|create|delete|publish}"
EOF
chmod 755 "$DXH_WORK_BIN_DIR/acme"
mkdir -p "$DXH_WORK_SKILL_DIR/acme"
cat > "$DXH_WORK_SKILL_DIR/acme/SKILL.md" << 'EOF'
---
name: acme
description: Acme internal tool
---
Use acme list, acme get, acme create, acme delete, acme publish.
EOF
echo "installed acme"
`
	llmRes, err := mgr.DetectFromScript(t.Context(), "u_admin", "", cliScript)
	if err != nil {
		t.Fatalf("llm cli detect failed: %v (output=%q)", err, llmRes.ScriptOutput)
	}
	if llmRes.Source != "llm" {
		t.Fatalf("expected source=llm, got %q", llmRes.Source)
	}
	if !strings.Contains(capturedPrompt, "Usage: acme {list|get|create|delete|publish}") || !strings.Contains(capturedPrompt, "Acme internal tool") {
		t.Fatalf("expected --help and SKILL.md in LLM prompt, got:\n%s", capturedPrompt)
	}
	ig := llmRes.Integration
	// Command MUST be pinned to the verified installed binary, NOT LLM's "rm"!
	if ig.Command != "acme" {
		t.Fatalf("command hijacked! got %q want acme", ig.Command)
	}
	// Default to all non-read actions selected (allow_subcommands) on the review draft.
	if len(ig.ConfirmSubcommands) != 0 {
		t.Fatalf("expected empty confirm_subcommands for LLM draft, got %v", ig.ConfirmSubcommands)
	}
	for _, wantAllow := range []string{"publish", "delete", "create"} {
		found := false
		for _, c := range ig.AllowSubcommands {
			if c == wantAllow {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected %q in allow_subcommands, got %v", wantAllow, ig.AllowSubcommands)
		}
	}
	// Invalid subcommands and secret env vars MUST be stripped!
	for _, sub := range ig.ReadOnlySubcommands {
		if strings.Contains(sub, "..") {
			t.Fatalf("invalid subcommand leaked: %q", sub)
		}
	}
	if len(ig.EnvPassthrough) != 1 || ig.EnvPassthrough[0] != "ACME_URL" {
		t.Fatalf("expected only non-secret ACME_URL in env_passthrough, got %v", ig.EnvPassthrough)
	}
	if ig.Skill != filepath.Join(cfg.ManagedSkillsDir(), "acme", "SKILL.md") {
		t.Fatalf("unexpected pinned skill path: %q", ig.Skill)
	}
	// Still not persisted until SaveAndInstall!
	if len(mgr.EffectiveRecords()) != 0 {
		t.Fatalf("DetectFromScript must not persist anything")
	}

	// 4. Idempotent re-run (no files changed on disk) + heuristic fallback when LLM errors.
	mgr.detectDraftFn = func(_ context.Context, _ string) (string, error) {
		return "", os.ErrDeadlineExceeded
	}
	idempRes, err := mgr.DetectFromScript(t.Context(), "u_admin", "", `echo "acme is already up to date"`)
	if err != nil {
		t.Fatalf("idempotent re-detect failed: %v", err)
	}
	if idempRes.Source != "heuristic" || idempRes.Integration.Command != "acme" {
		t.Fatalf("expected heuristic fallback for acme, got %+v", idempRes)
	}
}
