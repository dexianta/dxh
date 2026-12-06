package discover

import (
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

func TestPermissionTierTable(t *testing.T) {
	cases := []struct {
		h       core.Harness
		mode    string
		sandbox string
		want    core.PermTier
	}{
		{core.HarnessClaude, "", "", core.TierStandard},
		{core.HarnessClaude, "plan", "", core.TierRestricted},
		{core.HarnessClaude, "dontAsk", "", core.TierRestricted},
		{core.HarnessClaude, "acceptEdits", "", core.TierElevated},
		{core.HarnessClaude, "auto", "", core.TierElevated},
		{core.HarnessClaude, "bypassPermissions", "", core.TierUnrestricted},
		{core.HarnessAgy, "", "", core.TierStandard},
		{core.HarnessAgy, "", "sandbox", core.TierRestricted},
		{core.HarnessAgy, "bypass", "", core.TierUnrestricted},
		{core.HarnessAgy, "bypass", "sandbox", core.TierUnrestricted},
		{core.HarnessCodex, "on-request", "workspace-write", core.TierStandard},
		{core.HarnessCodex, "on-request", "read-only", core.TierRestricted},
		{core.HarnessCodex, "never", "read-only", core.TierRestricted},
		{core.HarnessCodex, "never", "workspace-write", core.TierElevated},
		{core.HarnessCodex, "on-request", "danger-full-access", core.TierUnrestricted},
		{core.HarnessCodex, "never", "danger-full-access", core.TierUnrestricted},
	}
	for _, c := range cases {
		p := core.ProviderPermissions{Harness: c.h, NativeMode: c.mode, Sandbox: c.sandbox}
		if got := PermissionTier(c.h, p); got != c.want {
			t.Errorf("%s mode=%q sandbox=%q: tier %v, want %v", c.h, c.mode, c.sandbox, got, c.want)
		}
	}
	// Every provider default is standard.
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		if got := PermissionTier(h, ProfileFor(h).DefaultPermissions()); got != core.TierStandard {
			t.Errorf("%s defaults rank %v, want standard", h, got)
		}
	}
}

func TestClampPermissionsNeverExceedsMax(t *testing.T) {
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		prof := ProfileFor(h)
		modes := prof.NativeModeOptions()
		sandboxes := prof.SandboxOptions()
		if len(sandboxes) == 0 {
			sandboxes = []PermissionChoice{{Value: ""}}
		}
		for _, m := range modes {
			for _, sb := range sandboxes {
				in := core.ProviderPermissions{Harness: h, DefaultMode: core.PermAuto, NativeMode: m.Value, Sandbox: sb.Value, SideEffectGuard: true}
				for max := core.TierRestricted; max <= core.TierUnrestricted; max++ {
					out := ClampPermissions(h, in, max)
					if got := PermissionTier(h, out); got > max {
						t.Errorf("%s %q/%q clamped to %v ranks %v", h, m.Value, sb.Value, max, got)
					}
					if PermissionTier(h, in) <= max && (out.NativeMode != in.NativeMode || out.Sandbox != in.Sandbox) {
						t.Errorf("%s %q/%q within %v must be unchanged, got %q/%q", h, m.Value, sb.Value, max, out.NativeMode, out.Sandbox)
					}
					if out.SideEffectGuard != in.SideEffectGuard || out.DefaultMode != in.DefaultMode {
						t.Errorf("clamp must not touch guard/default mode")
					}
				}
			}
		}
	}
}
