package discover

import "github.com/dexianta/dxh/internal/core"

// PermissionTier ranks harness h's native permission mode and sandbox on the coarse
// cross-harness core.PermTier scale. Values the profile does not know are normalized to
// the provider default first; anything still unrecognised ranks as unrestricted.
func PermissionTier(h core.Harness, p core.ProviderPermissions) core.PermTier {
	norm := ProfileFor(h).NormalizePermissions(p)
	switch h {
	case core.HarnessClaude:
		switch norm.NativeMode {
		case "":
			return core.TierStandard
		case "plan", "dontAsk":
			return core.TierRestricted
		case "acceptEdits", "auto":
			return core.TierElevated
		default: // bypassPermissions
			return core.TierUnrestricted
		}
	case core.HarnessAgy:
		if norm.NativeMode != "" { // bypass = --dangerously-skip-permissions
			return core.TierUnrestricted
		}
		switch norm.Sandbox {
		case "sandbox":
			return core.TierRestricted
		case "":
			return core.TierStandard
		default:
			return core.TierUnrestricted
		}
	case core.HarnessCodex:
		var base core.PermTier
		switch norm.Sandbox {
		case "read-only":
			base = core.TierRestricted
		case "workspace-write":
			base = core.TierStandard
		default: // danger-full-access
			return core.TierUnrestricted
		}
		switch norm.NativeMode {
		case "on-request":
			return base
		case "never":
			if base == core.TierRestricted {
				return core.TierRestricted // nothing to approve: writes are blocked anyway
			}
			return core.TierElevated
		default:
			return core.TierUnrestricted
		}
	default:
		if norm.NativeMode == "" && norm.Sandbox == "" {
			return core.TierStandard
		}
		return core.TierUnrestricted
	}
}

type nativeSetting struct{ mode, sandbox string }

// tierSettings lists, per harness, the native mode / sandbox used when a session is
// clamped down to a tier. Missing tiers fall back to the next tighter one.
var tierSettings = map[core.Harness]map[core.PermTier]nativeSetting{
	core.HarnessClaude: {
		core.TierRestricted: {"plan", ""},
		core.TierStandard:   {"", ""},
		core.TierElevated:   {"acceptEdits", ""},
	},
	core.HarnessAgy: {
		core.TierRestricted: {"", "sandbox"},
		core.TierStandard:   {"", ""},
	},
	core.HarnessCodex: {
		core.TierRestricted: {"on-request", "read-only"},
		core.TierStandard:   {"on-request", "workspace-write"},
		core.TierElevated:   {"never", "workspace-write"},
	},
}

// ClampPermissions returns p with its native mode / sandbox tightened so that
// PermissionTier(h, result) <= max. Settings already at or below max are returned
// unchanged (after normalization). DefaultMode and SideEffectGuard are left as is.
func ClampPermissions(h core.Harness, p core.ProviderPermissions, max core.PermTier) core.ProviderPermissions {
	norm := ProfileFor(h).NormalizePermissions(p)
	if PermissionTier(h, norm) <= max {
		return norm
	}
	table := tierSettings[h]
	for t := max; t >= core.TierRestricted; t-- {
		if s, ok := table[t]; ok {
			norm.NativeMode, norm.Sandbox = s.mode, s.sandbox
			return norm
		}
	}
	// No setting at or below max exists for this harness (only reachable for unknown
	// harnesses): fall back to the tightest known one.
	norm.NativeMode, norm.Sandbox = "", ""
	return norm
}
