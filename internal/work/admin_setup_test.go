package work

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func baseTestWorkConfig(t *testing.T) Config {
	t.Helper()
	dir := t.TempDir()
	cfg := Config{
		Title:   "CF Work Test",
		DataDir: dir,
		LLM: LLMConfig{
			BaseURL: "http://127.0.0.1:18080/v1",
			Model:   "company-llm",
		},
		DefaultProjects: []string{"General"},
		Integrations: []IntegrationConfig{
			{
				Name:             "basecli",
				Label:            "BaseCLI",
				Description:      "Startup work.json CLI",
				Type:             "cli",
				Command:          "/bin/echo",
				AllowSubcommands: []string{"hi"},
				PerUserConfig:    true,
				DeviceAuth: &DeviceAuthConfig{
					ServerURL:     "https://base.example.com",
					ConfigRelPath: "basecli/config.json",
				},
			},
		},
	}
	cfg.ApplyDefaults()
	return cfg
}

func TestAdminManagerAuthFailClosedAndPinning(t *testing.T) {
	// 1. Fail closed when neither bootstrap_admin_user_id nor bootstrap_admin_email is configured.
	cfg := baseTestWorkConfig(t)
	mgr, err := NewAdminManager(cfg)
	if err != nil {
		t.Fatalf("NewAdminManager: %v", err)
	}
	if mgr.IsAdmin("u_1", "dexian@causalfoundry.ai") {
		t.Fatal("expected IsAdmin=false when no bootstrap admin is configured")
	}

	// 2. Explicit bootstrap_admin_user_id matches only that exact user ID.
	cfgID := baseTestWorkConfig(t)
	cfgID.BootstrapAdminUserID = "u_admin_exact"
	mgrID, err := NewAdminManager(cfgID)
	if err != nil {
		t.Fatalf("NewAdminManager(id): %v", err)
	}
	if !mgrID.IsAdmin("u_admin_exact", "") {
		t.Fatal("expected exact user ID to be admin")
	}
	if mgrID.IsAdmin("u_other", "dexian@causalfoundry.ai") {
		t.Fatal("expected different user ID to be rejected")
	}

	// 3. bootstrap_admin_email pins first matching user ID on disk and survives reload.
	cfgEmail := baseTestWorkConfig(t)
	cfgEmail.BootstrapAdminEmail = "dexian@causalfoundry.ai"
	mgrEmail, err := NewAdminManager(cfgEmail)
	if err != nil {
		t.Fatalf("NewAdminManager(email): %v", err)
	}
	if mgrEmail.IsAdmin("u_bob", "bob@causalfoundry.ai") {
		t.Fatal("expected non-matching email to be rejected")
	}
	if !mgrEmail.IsAdmin("u_dexian_1", "Dexian@CausalFoundry.ai") {
		t.Fatal("expected matching email to become pinned admin")
	}
	// Different user ID claiming same email must be rejected after pinning.
	if mgrEmail.IsAdmin("u_spoof_2", "dexian@causalfoundry.ai") {
		t.Fatal("expected different user ID to be rejected after pin")
	}
	// Reload from disk and verify pin persists.
	mgrEmailReload, err := NewAdminManager(cfgEmail)
	if err != nil {
		t.Fatalf("NewAdminManager(reload): %v", err)
	}
	if !mgrEmailReload.IsAdmin("u_dexian_1", "") {
		t.Fatal("expected pinned user ID to remain admin after reload even without email")
	}
	if mgrEmailReload.IsAdmin("u_spoof_2", "dexian@causalfoundry.ai") {
		t.Fatal("expected reload to enforce pinned user ID")
	}
}

func TestAdminManagerSaveInstallHotReloadAndDelete(t *testing.T) {
	cfg := baseTestWorkConfig(t)
	cfg.BootstrapAdminUserID = "u_admin"
	mgr, err := NewAdminManager(cfg)
	if err != nil {
		t.Fatalf("NewAdminManager: %v", err)
	}

	// Inject sensitive server secrets into process env to prove scrubbed-env isolation.
	t.Setenv("LLM_API_KEY", "sk-super-secret-llm-key-99999")
	t.Setenv("DXH_WORK_SERVER_TOKEN", "dxgs_super_secret_host_token")
	t.Setenv("INTERNAL_API_SECRET", "top-secret-api-value-12345")

	// Non-admin is always rejected.
	if _, err := mgr.SaveAndInstall(context.Background(), "u_bob", "bob@example.com", AdminIntegrationInput{
		Integration: IntegrationConfig{
			Name:             "greetcli",
			Type:             "cli",
			Command:          "greetcli",
			AllowSubcommands: []string{"hello"},
		},
	}); err == nil || !strings.Contains(err.Error(), "admin access required") {
		t.Fatalf("expected admin access required error for non-admin, got: %v", err)
	}

	// Failing setup script publishes NOTHING.
	failRes, failErr := mgr.SaveAndInstall(context.Background(), "u_admin", "admin@example.com", AdminIntegrationInput{
		Integration: IntegrationConfig{
			Name:             "brokencli",
			Type:             "cli",
			Command:          "brokencli",
			AllowSubcommands: []string{"run"},
		},
		SetupScript: "echo 'about to fail' && exit 7",
	})
	if failErr == nil {
		t.Fatal("expected failing setup script to return error")
	}
	if !strings.Contains(failRes.ScriptOutput, "about to fail") {
		t.Fatalf("expected script output on failure, got %q", failRes.ScriptOutput)
	}
	if _, err := os.Stat(cfg.AdminStorePath()); !os.IsNotExist(err) {
		t.Fatalf("failed setup must not persist managed_integrations.json, stat err=%v", err)
	}

	// Script succeeds but command is missing -> publishes NOTHING.
	if _, err := mgr.SaveAndInstall(context.Background(), "u_admin", "admin@example.com", AdminIntegrationInput{
		Integration: IntegrationConfig{
			Name:             "ghostcli",
			Type:             "cli",
			Command:          "definitely_not_installed_xyz_987",
			AllowSubcommands: []string{"ping"},
		},
		SetupScript: "echo 'did not install binary'",
	}); err == nil || !strings.Contains(err.Error(), "not found after setup") {
		t.Fatalf("expected missing binary error, got: %v", err)
	}

	// Build a tenant-scoped Registry BEFORE installing the new tool, and seed per-user credentials
	// for basecli to prove hot-reload preserves tenant auth files and DataDir.
	userCfg, err := mgr.EffectiveConfig().ForUser("u_bob")
	if err != nil {
		t.Fatalf("ForUser: %v", err)
	}
	userReg := NewRegistry(userCfg)
	defer userReg.Close()
	if err := userReg.saveUserDeviceConfig(cfg.Integrations[0], "https://base.example.com", "tok_bob_123", "bob@example.com"); err != nil {
		t.Fatalf("saveUserDeviceConfig: %v", err)
	}

	// Install a real CLI + SKILL.md via one-time bash script and dump env to check scrubbing.
	installScript := `
set -eu
env
mkdir -p "$DXH_WORK_BIN_DIR" "$DXH_WORK_SKILL_DIR/greetcli"
cat <<'EOF' > "$DXH_WORK_BIN_DIR/greetcli"
#!/bin/sh
echo "hello from managed greetcli: $*"
EOF
chmod +x "$DXH_WORK_BIN_DIR/greetcli"
cat <<'EOF' > "$DXH_WORK_SKILL_DIR/greetcli/SKILL.md"
---
name: greetcli
description: Friendly greeting CLI skill
---
Use greetcli hello <name> to greet teammates.
EOF
echo "installed greetcli OK"
`
	res, err := mgr.SaveAndInstall(context.Background(), "u_admin", "admin@example.com", AdminIntegrationInput{
		Integration: IntegrationConfig{
			Name:             "greetcli",
			Label:            "GreetCLI",
			Description:      "Managed greeting tool",
			Type:             "cli",
			Command:          "greetcli",
			AllowSubcommands: []string{"hello"},
		},
		SetupScript: installScript,
	})
	if err != nil {
		t.Fatalf("SaveAndInstall failed: %v (output: %s)", err, res.ScriptOutput)
	}
	if !res.ScriptRan || !strings.Contains(res.ScriptOutput, "installed greetcli OK") {
		t.Fatalf("unexpected script result: %+v", res)
	}
	// Verify server secrets were NEVER exposed to the setup script!
	for _, secret := range []string{"sk-super-secret-llm-key-99999", "dxgs_super_secret_host_token", "top-secret-api-value-12345"} {
		if strings.Contains(res.ScriptOutput, secret) {
			t.Fatalf("SECRET LEAKED to setup script environment: %q", secret)
		}
	}
	// Verify auto-detected skill path.
	if res.Integration.Skill == "" || !strings.HasSuffix(res.Integration.Skill, filepath.Join("greetcli", "SKILL.md")) {
		t.Fatalf("expected auto-detected skill path, got %q", res.Integration.Skill)
	}

	// Verify managed_integrations.json permissions (0600) and audit JSONL entry.
	st, err := os.Stat(cfg.AdminStorePath())
	if err != nil {
		t.Fatalf("stat managed_integrations.json: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("managed_integrations.json mode = %o, want 0600", st.Mode().Perm())
	}
	auditRaw, err := os.ReadFile(cfg.AdminAuditPath())
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(auditRaw)), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected at least 3 audit lines (fail, missing bin, ok), got %d", len(lines))
	}
	var lastAudit map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &lastAudit); err != nil {
		t.Fatalf("parse audit line: %v", err)
	}
	if lastAudit["ok"] != true || lastAudit["integration"] != "greetcli" || lastAudit["script_sha256"] == "" {
		t.Fatalf("unexpected audit record: %+v", lastAudit)
	}

	// Live hot-reload onto Bob's existing tenant Registry!
	eff := mgr.EffectiveConfig()
	userReg.UpdateCatalog(eff.Integrations, eff.SkillsDirs)

	// Bob's existing basecli credential must still be connected!
	var foundBase, foundGreet bool
	for _, s := range userReg.Statuses() {
		if s.Name == "basecli" {
			foundBase = true
			if !s.Connected || s.Account != "bob@example.com" {
				t.Fatalf("expected basecli per-user auth preserved across hot-reload, got %+v", s)
			}
		}
		if s.Name == "greetcli" {
			foundGreet = true
			if !s.Ready || !s.HasSkill {
				t.Fatalf("expected greetcli ready+skill after hot-reload, got %+v", s)
			}
		}
	}
	if !foundBase || !foundGreet {
		t.Fatalf("expected both basecli and greetcli in hot-reloaded statuses (base=%v greet=%v)", foundBase, foundGreet)
	}

	// Bob can immediately run the newly installed CLI and read its SKILL.md!
	projDir := filepath.Join(userCfg.ProjectsRoot(), "General")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cliOut, err := userReg.RunCLI(context.Background(), "greetcli", []string{"hello", "team"}, projDir)
	if err != nil {
		t.Fatalf("RunCLI greetcli after hot-reload: %v", err)
	}
	if !strings.Contains(cliOut, "hello from managed greetcli: hello team") {
		t.Fatalf("unexpected greetcli output: %q", cliOut)
	}
	skillBody, err := userReg.Skills().Read("greetcli", "")
	if err != nil || !strings.Contains(skillBody, "greet teammates") {
		t.Fatalf("Skills().Read(greetcli): body=%q err=%v", skillBody, err)
	}

	// Delete both greetcli (managed) and basecli (startup config override) and verify persistence across reload.
	if err := mgr.DeleteIntegration("u_admin", "admin@example.com", "greetcli"); err != nil {
		t.Fatalf("DeleteIntegration greetcli: %v", err)
	}
	if err := mgr.DeleteIntegration("u_admin", "admin@example.com", "basecli"); err != nil {
		t.Fatalf("DeleteIntegration basecli: %v", err)
	}
	mgrReloaded, err := NewAdminManager(cfg)
	if err != nil {
		t.Fatalf("NewAdminManager reload after delete: %v", err)
	}
	if len(mgrReloaded.EffectiveConfig().Integrations) != 0 {
		t.Fatalf("expected 0 effective integrations after deleting both, got %+v", mgrReloaded.EffectiveConfig().Integrations)
	}
}

func TestAdminManagerSetupScriptTimeout(t *testing.T) {
	cfg := baseTestWorkConfig(t)
	cfg.BootstrapAdminUserID = "u_admin"
	mgr, err := NewAdminManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mgr.setupTimeout = 250 * time.Millisecond

	start := time.Now()
	_, err = mgr.SaveAndInstall(context.Background(), "u_admin", "admin@example.com", AdminIntegrationInput{
		Integration: IntegrationConfig{
			Name:             "slowcli",
			Type:             "cli",
			Command:          "slowcli",
			AllowSubcommands: []string{"run"},
		},
		SetupScript: "sleep 15",
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got: %v", err)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("expected process-group timeout to finish promptly, took %s", time.Since(start))
	}
}
