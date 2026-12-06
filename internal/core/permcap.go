package core

import "strings"

// PermTier ranks a provider's native permission/sandbox settings by how much an agent
// may do without the user approving it. Higher is looser. It is a coarse cross-harness
// scale used to keep sessions spawned by other sessions from escalating privileges.
type PermTier int

const (
	// TierRestricted: read-only / plan-like (claude plan or dontAsk, codex read-only
	// sandbox, agy --sandbox).
	TierRestricted PermTier = iota
	// TierStandard: dxh-managed prompts (the provider defaults).
	TierStandard
	// TierElevated: edits auto-accepted or never asking inside a sandbox (claude
	// acceptEdits/auto, codex approval=never with workspace-write).
	TierElevated
	// TierUnrestricted: permission checks skipped or no sandbox (claude
	// bypassPermissions, agy skip-permissions, codex danger-full-access).
	TierUnrestricted
)

var tierNames = [...]string{"restricted", "standard", "elevated", "unrestricted"}

func (t PermTier) String() string {
	if t >= TierRestricted && int(t) < len(tierNames) {
		return tierNames[t]
	}
	return "unrestricted"
}

// ParsePermTier parses a tier name written by PermTier.String.
func ParsePermTier(s string) (PermTier, bool) {
	for i, n := range tierNames {
		if n == s {
			return PermTier(i), true
		}
	}
	return TierUnrestricted, false
}

// PermCap is a per-task ceiling on native permission/sandbox looseness, recorded when
// a session spawns another session so the child can never run looser than its spawner,
// whatever the child harness's provider defaults are. Encoded as "<tier>" or
// "<tier>+guard" ("+guard" forces the side-effect guard on). Empty means no cap.
type PermCap string

// NewPermCap builds a cap at tier, optionally forcing the side-effect guard on.
func NewPermCap(tier PermTier, guard bool) PermCap {
	s := tier.String()
	if guard {
		s += "+guard"
	}
	return PermCap(s)
}

// Tier returns the cap's ceiling; ok is false when no cap is set. An unparseable cap
// is treated as the tightest tier.
func (c PermCap) Tier() (PermTier, bool) {
	if c == "" {
		return TierUnrestricted, false
	}
	name, _, _ := strings.Cut(string(c), "+")
	if t, ok := ParsePermTier(name); ok {
		return t, true
	}
	return TierRestricted, true
}

// Guard reports whether the cap forces the side-effect guard on.
func (c PermCap) Guard() bool {
	return strings.HasSuffix(string(c), "+guard")
}
