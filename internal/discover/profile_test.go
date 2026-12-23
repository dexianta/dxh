package discover

import (
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

func TestHarnessProfiles(t *testing.T) {
	// 1. Agy profile: combined model+effort IDs, fixed orchestrator models, Thinking label.
	agy := ProfileFor(core.HarnessAgy)
	if agy.EffortLabel() != "Thinking" {
		t.Fatalf("expected agy EffortLabel='Thinking', got %q", agy.EffortLabel())
	}
	if m, e := agy.NormalizeModelEffort("gemini-4-neon", "xhigh"); m != "gemini-4-neon-xhigh" || e != "" {
		t.Fatalf("expected agy base+effort combined, got (%q, %q)", m, e)
	}
	if m, e := agy.NormalizeModelEffort("gemini-4-neon-high", "low"); m != "gemini-4-neon-low" || e != "" {
		t.Fatalf("expected agy explicit tier override to switch suffix, got (%q, %q)", m, e)
	}
	if m, e := agy.NormalizeModelEffort("gemini-pro-orchestrator-neon", "high"); m != "gemini-pro-orchestrator-neon" || e != "" {
		t.Fatalf("expected agy fixed orchestrator to drop effort, got (%q, %q)", m, e)
	}
	if got := strings.Join(agy.BtwModelArgs("gemini-4-neon-xhigh"), " "); got != "--model gemini-4-neon --effort low" {
		t.Fatalf("unexpected agy btw args for suffixed model: %q", got)
	}
	if got := strings.Join(agy.BtwModelArgs("gemini-pro-orchestrator"), " "); got != "--model gemini-pro-orchestrator" {
		t.Fatalf("unexpected agy btw args for orchestrator: %q", got)
	}

	agyModels := agy.DefaultModels().Models
	mi, ei := agy.MatchOption(agyModels, "gemini-4-neon-xhigh", "")
	if agyModels[mi].ID != "gemini-4-neon" || agyModels[mi].Efforts[ei] != "xhigh" {
		t.Fatalf("expected agy MatchOption to select gemini-4-neon + xhigh, got (%+v, %q)", agyModels[mi], agyModels[mi].Efforts[ei])
	}

	// 2. Codex profile: separate model & reasoningEffort, Reasoning label.
	cdx := ProfileFor(core.HarnessCodex)
	if cdx.EffortLabel() != "Reasoning" {
		t.Fatalf("expected codex EffortLabel='Reasoning', got %q", cdx.EffortLabel())
	}
	if m, e := cdx.NormalizeModelEffort("gpt-5.4", "xhigh"); m != "gpt-5.4" || e != "xhigh" {
		t.Fatalf("expected codex to keep model & effort separate, got (%q, %q)", m, e)
	}
	if got := strings.Join(cdx.BtwModelArgs("gpt-5.4"), " "); got != "-m gpt-5.4" {
		t.Fatalf("unexpected codex btw args: %q", got)
	}

	// 3. Claude profile: separate --model & --effort, Effort label, strips accidental suffixes.
	cld := ProfileFor(core.HarnessClaude)
	if cld.EffortLabel() != "Effort" {
		t.Fatalf("expected claude EffortLabel='Effort', got %q", cld.EffortLabel())
	}
	if m, e := cld.NormalizeModelEffort("claude-opus-5-5-high", ""); m != "claude-opus-5-5" || e != "high" {
		t.Fatalf("expected claude to split accidental suffix into separate effort, got (%q, %q)", m, e)
	}
	if got := strings.Join(cld.BtwModelArgs("claude-opus-5-5-high"), " "); got != "--effort low --model claude-opus-5-5" {
		t.Fatalf("unexpected claude btw args: %q", got)
	}
	cldModels := cld.DefaultModels().Models
	if got := strings.Join(cldModels[0].Efforts, ","); got != "low,medium,high,xhigh,max" {
		t.Fatalf("expected claude efforts low..max including xhigh, got %q", got)
	}
	// Until Claude Code answers, the list is its aliases: an alias matches itself, and a
	// session's explicit model ID matches its family's alias; empty effort preselects its default.
	mi, ei = cld.MatchOption(cldModels, "opus", "")
	if cldModels[mi].ID != "opus" || cldModels[mi].Efforts[ei] != "high" {
		t.Fatalf("expected opus -> opus · high, got (%q, %q)", cldModels[mi].ID, cldModels[mi].Efforts[ei])
	}
	mi, ei = cld.MatchOption(cldModels, "claude-sonnet-5-5", "xhigh")
	if cldModels[mi].ID != "sonnet" || cldModels[mi].Efforts[ei] != "xhigh" {
		t.Fatalf("expected claude-sonnet-5-5 -> sonnet · xhigh, got (%q, %q)", cldModels[mi].ID, cldModels[mi].Efforts[ei])
	}
}

func TestDefaultModelsAreExplicit(t *testing.T) {
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		models := ProfileFor(h).DefaultModels().Models
		if len(models) == 0 || !models[0].IsDefault {
			t.Fatalf("%s: expected first model to be the preselected default, got %+v", h, models)
		}
		for _, opt := range models {
			if opt.ID == "" || strings.Contains(strings.ToLower(opt.Label), "default") {
				t.Fatalf("%s: model option must be explicit, got %+v", h, opt)
			}
			for _, e := range opt.Efforts {
				if e == "" {
					t.Fatalf("%s: effort list must not contain an implicit default, got %+v", h, opt)
				}
			}
		}
	}
}

func TestClaudeModelsPreferringConfiguredModel(t *testing.T) {
	live, ok := parseClaudeModels([]byte(claudeInitializeFixture))
	if !ok {
		t.Fatal("fixture didn't parse")
	}
	for _, tc := range []struct {
		name       string
		pm         ProviderModels
		configured string
		want       string
	}{
		{"live alias", ProviderModels{Models: live}, "sonnet", "claude-sonnet-5-6"},
		{"live ID", ProviderModels{Models: live}, "claude-fable-5-2", "claude-fable-5-2"},
		{"fallback alias", DefaultProviderModels(core.HarnessClaude), "sonnet", "sonnet"},
	} {
		pm := claudeModelsPreferring(tc.pm, tc.configured)
		if pm.Models[0].ID != tc.want || !pm.Models[0].IsDefault {
			t.Fatalf("%s: expected configured %s first and default, got %+v", tc.name, tc.want, pm.Models[0])
		}
		for _, opt := range pm.Models[1:] {
			if opt.IsDefault {
				t.Fatalf("%s: expected only one default option, got %+v", tc.name, pm.Models)
			}
		}
		if len(pm.Models) != len(tc.pm.Models) {
			t.Fatalf("%s: expected no models dropped, got %d", tc.name, len(pm.Models))
		}
	}
	if got := claudeModelsPreferring(DefaultProviderModels(core.HarnessClaude), "unknown-model").Models[0].ID; got != "opus" {
		t.Fatalf("expected unknown configured model to leave order unchanged, got %q", got)
	}
}

func TestHarnessPermissionProfiles(t *testing.T) {
	// Agy: Mode + Sandbox + badge
	agy := ProfileFor(core.HarnessAgy)
	if agy.NativeModeLabel() != "Mode" || agy.SandboxLabel() != "Sandbox" {
		t.Fatalf("unexpected agy permission labels: mode=%q sandbox=%q", agy.NativeModeLabel(), agy.SandboxLabel())
	}
	agyDef := agy.DefaultPermissions()
	if agyDef.DefaultMode != core.PermAuto || !agyDef.SideEffectGuard || agy.PermissionBadge(agyDef) != "" {
		t.Fatalf("unexpected agy default permissions: %+v badge=%q", agyDef, agy.PermissionBadge(agyDef))
	}
	agyCustom := agy.NormalizePermissions(core.ProviderPermissions{
		Harness:         core.HarnessAgy,
		DefaultMode:     core.PermAsk,
		NativeMode:      "bypass",
		Sandbox:         "sandbox",
		SideEffectGuard: false,
	})
	if got := agy.PermissionBadge(agyCustom); got != "yolo·sandbox·no-guard" {
		t.Fatalf("unexpected agy custom badge: %q", got)
	}

	// Codex: Approval + Sandbox + normalization of invalid values
	cdx := ProfileFor(core.HarnessCodex)
	if cdx.NativeModeLabel() != "Approval" || cdx.SandboxLabel() != "Sandbox" {
		t.Fatalf("unexpected codex permission labels: mode=%q sandbox=%q", cdx.NativeModeLabel(), cdx.SandboxLabel())
	}
	cdxNorm := cdx.NormalizePermissions(core.ProviderPermissions{Harness: core.HarnessCodex, NativeMode: "bogus", Sandbox: "bogus", SideEffectGuard: true})
	if cdxNorm.NativeMode != "on-request" || cdxNorm.Sandbox != "workspace-write" {
		t.Fatalf("expected invalid codex perms to fall back to safe defaults, got %+v", cdxNorm)
	}
	cdxRO := core.ProviderPermissions{Harness: core.HarnessCodex, NativeMode: "on-request", Sandbox: "read-only", SideEffectGuard: true}
	if got := cdx.PermissionBadge(cdxRO); got != "read-only" {
		t.Fatalf("unexpected codex read-only badge: %q", got)
	}

	// Claude: Mode only (no Sandbox option)
	cld := ProfileFor(core.HarnessClaude)
	if cld.SandboxLabel() != "" || len(cld.SandboxOptions()) != 0 {
		t.Fatalf("expected claude to omit sandbox options, got label=%q opts=%+v", cld.SandboxLabel(), cld.SandboxOptions())
	}
	cldPlan := core.ProviderPermissions{Harness: core.HarnessClaude, NativeMode: "plan", SideEffectGuard: true}
	if got := cld.PermissionBadge(cldPlan); got != "plan" {
		t.Fatalf("unexpected claude plan badge: %q", got)
	}
}
