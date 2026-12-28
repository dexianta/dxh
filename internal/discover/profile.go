package discover

import (
	"strings"

	"github.com/dexianta/dxh/internal/core"
)

// PermissionChoice describes one valid provider-native permission or sandbox value.
type PermissionChoice struct {
	Value string // wire/storage value ("" means provider default)
	Label string // concise pill label
	Desc  string // short plain-language description
	Badge string // compact non-default footer badge ("" for standard default)
}

// HarnessProfile encapsulates harness-specific conventions for model/effort encoding,
// CLI flag generation, permission/sandbox options, UI terminology, and catalog matching
// so adapters, manager, and TUI remain cleanly decoupled from provider quirks.
type HarnessProfile interface {
	Harness() core.Harness
	DisplayName() string
	EffortLabel() string // "Thinking" (agy), "Reasoning" (codex), "Effort" (claude)

	// NormalizeModelEffort canonicalizes (model, effort) into the wire/storage format
	// expected by this harness (e.g. combining ("gemini-4-neon", "xhigh") into
	// ("gemini-4-neon-xhigh", "") for agy, or keeping them separate for codex/claude).
	NormalizeModelEffort(model, effort string) (normModel, normEffort string)

	// DisplayModelEffort formats stored (model, effort) into clean user-facing
	// (baseModel, effortLabel) for headers, footers, Peek panes, and toasts.
	DisplayModelEffort(model, effort string) (displayModel, displayEffort string)

	// ResolveOption converts a selected (ModelOption, effort) from the UI picker into
	// canonical (model, effort) for this harness.
	ResolveOption(opt ModelOption, effort string) (model, eff string)

	// MatchOption selects the best (modelIdx, effortIdx) in models for a task's current (model, effort).
	MatchOption(models []ModelOption, model, effort string) (modelIdx, effortIdx int)

	// BtwModelArgs returns CLI model/effort arguments for a fast ephemeral /btw call.
	BtwModelArgs(model string) []string

	// DefaultModels returns immediate fallback models/efforts before live discovery finishes.
	DefaultModels() ProviderModels

	// DefaultPermissions returns the safe default per-provider permission policy.
	DefaultPermissions() core.ProviderPermissions

	// NormalizePermissions validates and fills defaults for a persisted ProviderPermissions.
	NormalizePermissions(p core.ProviderPermissions) core.ProviderPermissions

	// NativeModeLabel returns the UI label for the provider's native permission/approval mode.
	NativeModeLabel() string

	// NativeModeOptions lists valid provider-native permission/approval modes in UI order.
	NativeModeOptions() []PermissionChoice

	// SandboxLabel returns the UI label for sandbox policy ("" if harness has no CLI sandbox toggle).
	SandboxLabel() string

	// SandboxOptions lists valid sandbox policies (nil if harness has no CLI sandbox toggle).
	SandboxOptions() []PermissionChoice

	// PermissionBadge returns a compact non-default summary tag for the Chat footer ("" when standard).
	PermissionBadge(p core.ProviderPermissions) string
}

// ProfileFor returns the HarnessProfile implementation for h (falling back to a
// clean separate-effort generic profile for unknown harnesses).
func ProfileFor(h core.Harness) HarnessProfile {
	switch h {
	case core.HarnessAgy:
		return agyProfile{}
	case core.HarnessCodex:
		return codexProfile{}
	case core.HarnessClaude:
		return claudeProfile{}
	case core.HarnessWork:
		return workProfile{}
	default:
		return genericProfile{harness: h}
	}
}

func cleanDefaultToken(s string) string {
	s = strings.TrimSpace(s)
	if strings.EqualFold(s, "default") {
		return ""
	}
	return s
}

func defaultOptionEffortIdx(opt ModelOption) int {
	if len(opt.Efforts) == 0 {
		return 0
	}
	if opt.DefaultEffort != "" {
		for i, e := range opt.Efforts {
			if strings.EqualFold(e, opt.DefaultEffort) {
				return i
			}
		}
	}
	return 0
}

// --- Agy (Antigravity) Profile ---
//
// Agy encodes thinking level directly into model variant IDs (e.g. "gemini-4-neon-xhigh",
// "claude-opus-5-5-high"), while fixed orchestrator models ("gemini-pro-orchestrator*")
// reject separate --effort / thought_level flags altogether.

type agyProfile struct{}

func (agyProfile) Harness() core.Harness { return core.HarnessAgy }
func (agyProfile) DisplayName() string   { return "Antigravity" }
func (agyProfile) EffortLabel() string   { return "Thinking" }

func isAgyFixedModel(model string) bool {
	low := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(low, "orchestrator")
}

func isAgyKnownCombinedBase(model string) bool {
	low := strings.ToLower(strings.TrimSpace(model))
	for _, prefix := range []string{"gemini-4-", "claude-opus-", "claude-sonnet-"} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

func (p agyProfile) NormalizeModelEffort(model, effort string) (string, string) {
	model = cleanDefaultToken(model)
	effort = strings.ToLower(cleanDefaultToken(effort))

	if model == "" {
		return "", effort
	}
	if isAgyFixedModel(model) {
		// Fixed models (e.g. gemini-pro-orchestrator*) reject separate effort flags.
		return model, ""
	}
	base, encodedTier := SplitModelEffort(model, "")
	if encodedTier != "" {
		if effort != "" && effort != encodedTier {
			// User explicitly requested a different effort tier on a suffixed ID: switch suffix.
			return base + "-" + effort, ""
		}
		return model, ""
	}
	if effort != "" && isAgyKnownCombinedBase(model) {
		return model + "-" + effort, ""
	}
	return model, effort
}

func (agyProfile) DisplayModelEffort(model, effort string) (string, string) {
	return SplitModelEffort(model, effort)
}

func (p agyProfile) ResolveOption(opt ModelOption, effort string) (string, string) {
	model, eff := opt.ResolveModelEffort(effort)
	return p.NormalizeModelEffort(model, eff)
}

func (agyProfile) MatchOption(models []ModelOption, model, effort string) (int, int) {
	if len(models) == 0 {
		return 0, 0
	}
	baseModel, splitEff := SplitModelEffort(model, effort)
	modelIdx := 0
	for i, opt := range models {
		if opt.ID == model || (opt.CombineEffort && baseModel != "" && opt.ID == baseModel) {
			modelIdx = i
			break
		}
	}
	sel := models[modelIdx]
	effortIdx := defaultOptionEffortIdx(sel)
	for i, e := range sel.Efforts {
		if strings.EqualFold(e, splitEff) {
			effortIdx = i
			break
		}
	}
	return modelIdx, effortIdx
}

func (agyProfile) BtwModelArgs(model string) []string {
	m := cleanDefaultToken(model)
	if m == "" {
		return []string{"--effort", "low"}
	}
	if isAgyFixedModel(m) {
		return []string{"--model", m}
	}
	base, tier := SplitModelEffort(m, "")
	if tier != "" || isAgyKnownCombinedBase(m) {
		// Strip baked-in effort suffix so "--effort low" keeps /btw snappy without conflict.
		return []string{"--model", base, "--effort", "low"}
	}
	return []string{"--model", m}
}

func (agyProfile) DefaultModels() ProviderModels {
	effs := []string{"low", "medium", "high", "xhigh"}
	return ProviderModels{
		Harness: core.HarnessAgy,
		Models: []ModelOption{
			{ID: "gemini-4-neon", Label: "Gemini 4 Neon", DefaultEffort: "high", Efforts: effs, CombineEffort: true, IsDefault: true},
			{ID: "gemini-4-carbon", Label: "Gemini 4 Carbon", DefaultEffort: "medium", Efforts: []string{"low", "medium", "high"}, CombineEffort: true},
			{ID: "gemini-4-hydrogen", Label: "Gemini 4 Hydrogen", DefaultEffort: "high", Efforts: effs, CombineEffort: true},
			{ID: "gemini-pro-orchestrator", Label: "Orchestrator (Carbon)"},
		},
	}
}

func (agyProfile) DefaultPermissions() core.ProviderPermissions {
	return core.ProviderPermissions{
		Harness:         core.HarnessAgy,
		DefaultMode:     core.PermAuto,
		NativeMode:      "",
		Sandbox:         "",
		SideEffectGuard: true,
	}
}

func (p agyProfile) NormalizePermissions(in core.ProviderPermissions) core.ProviderPermissions {
	return normalizePermissionsWithProfile(p, in)
}

func (agyProfile) NativeModeLabel() string { return "Mode" }

func (agyProfile) NativeModeOptions() []PermissionChoice {
	return []PermissionChoice{
		{Value: "", Label: "dxh-managed", Desc: "route tool prompts through dxh auto/ask + guard"},
		{Value: "bypass", Label: "skip-permissions", Desc: "pass --dangerously-skip-permissions (yolo)", Badge: "yolo"},
	}
}

func (agyProfile) SandboxLabel() string { return "Sandbox" }

func (agyProfile) SandboxOptions() []PermissionChoice {
	return []PermissionChoice{
		{Value: "", Label: "workspace", Desc: "standard terminal access (default)"},
		{Value: "sandbox", Label: "sandbox", Desc: "pass --sandbox (restricted terminal)", Badge: "sandbox"},
	}
}

func (p agyProfile) PermissionBadge(in core.ProviderPermissions) string {
	return buildPermissionBadge(p, in)
}

// --- Codex Profile ---
//
// Codex keeps model ID and reasoningEffort strictly separate (passed via turn/start params).

type codexProfile struct{}

func (codexProfile) Harness() core.Harness { return core.HarnessCodex }
func (codexProfile) DisplayName() string   { return "Codex" }
func (codexProfile) EffortLabel() string   { return "Reasoning" }

func (codexProfile) NormalizeModelEffort(model, effort string) (string, string) {
	return cleanDefaultToken(model), strings.ToLower(cleanDefaultToken(effort))
}

func (codexProfile) DisplayModelEffort(model, effort string) (string, string) {
	return strings.TrimSpace(model), strings.TrimSpace(effort)
}

func (p codexProfile) ResolveOption(opt ModelOption, effort string) (string, string) {
	if opt.ID == "" {
		return "", strings.ToLower(cleanDefaultToken(effort))
	}
	if len(opt.Efforts) == 0 {
		return opt.ID, ""
	}
	return p.NormalizeModelEffort(opt.ID, effort)
}

func (codexProfile) MatchOption(models []ModelOption, model, effort string) (int, int) {
	return matchSeparateOption(models, model, effort)
}

func (codexProfile) BtwModelArgs(model string) []string {
	if m := cleanDefaultToken(model); m != "" {
		return []string{"-m", m}
	}
	return nil
}

func (codexProfile) DefaultModels() ProviderModels {
	effs := []string{"low", "medium", "high", "xhigh"}
	return ProviderModels{
		Harness: core.HarnessCodex,
		Models: []ModelOption{
			{ID: "gpt-5.3-codex", Label: "gpt-5.3-codex", DefaultEffort: "medium", Efforts: effs, IsDefault: true},
			{ID: "gpt-5.2-codex", Label: "gpt-5.2-codex", DefaultEffort: "medium", Efforts: effs},
			{ID: "o3", Label: "o3", DefaultEffort: "high", Efforts: effs},
		},
	}
}

func (codexProfile) DefaultPermissions() core.ProviderPermissions {
	return core.ProviderPermissions{
		Harness:         core.HarnessCodex,
		DefaultMode:     core.PermAuto,
		NativeMode:      "on-request",
		Sandbox:         "workspace-write",
		SideEffectGuard: true,
	}
}

func (p codexProfile) NormalizePermissions(in core.ProviderPermissions) core.ProviderPermissions {
	return normalizePermissionsWithProfile(p, in)
}

func (codexProfile) NativeModeLabel() string { return "Approval" }

func (codexProfile) NativeModeOptions() []PermissionChoice {
	return []PermissionChoice{
		{Value: "on-request", Label: "on-request", Desc: "model asks when outside sandbox (default)"},
		{Value: "never", Label: "never", Desc: "never prompt for approval", Badge: "no-ask"},
	}
}

func (codexProfile) SandboxLabel() string { return "Sandbox" }

func (codexProfile) SandboxOptions() []PermissionChoice {
	return []PermissionChoice{
		{Value: "workspace-write", Label: "workspace-write", Desc: "write inside repo only (default)"},
		{Value: "read-only", Label: "read-only", Desc: "inspect files only, block writes", Badge: "read-only"},
		{Value: "danger-full-access", Label: "full-access", Desc: "unsandboxed host access (danger-full-access)", Badge: "full-access"},
	}
}

func (p codexProfile) PermissionBadge(in core.ProviderPermissions) string {
	return buildPermissionBadge(p, in)
}

// --- Claude Code Profile ---
//
// Claude Code accepts --model and --effort separately via CLI launch flags.

type claudeProfile struct{}

func (claudeProfile) Harness() core.Harness { return core.HarnessClaude }
func (claudeProfile) DisplayName() string   { return "Claude Code" }
func (claudeProfile) EffortLabel() string   { return "Effort" }

func (claudeProfile) NormalizeModelEffort(model, effort string) (string, string) {
	model = cleanDefaultToken(model)
	effort = strings.ToLower(cleanDefaultToken(effort))
	if model == "" {
		return "", effort
	}
	base, splitEff := SplitModelEffort(model, effort)
	return base, strings.ToLower(splitEff)
}

func (p claudeProfile) DisplayModelEffort(model, effort string) (string, string) {
	return p.NormalizeModelEffort(model, effort)
}

func (p claudeProfile) ResolveOption(opt ModelOption, effort string) (string, string) {
	if opt.ID == "" {
		return "", strings.ToLower(cleanDefaultToken(effort))
	}
	if len(opt.Efforts) == 0 {
		return opt.ID, ""
	}
	return p.NormalizeModelEffort(opt.ID, effort)
}

func (claudeProfile) MatchOption(models []ModelOption, model, effort string) (int, int) {
	base, eff := SplitModelEffort(model, effort)
	if id := claudeAliasID(models, base); id != "" {
		base = id
	} else if id := claudeFamilyOption(models, base); id != "" {
		base = id
	}
	return matchSeparateOption(models, base, eff)
}

// claudeAliasID maps a Claude Code model alias ("opus", "sonnet", …) to the model ID in
// models of that family (e.g. "claude-opus-5-6"). Returns "" when model isn't a bare
// alias or no option matches.
func claudeAliasID(models []ModelOption, model string) string {
	alias := strings.ToLower(strings.TrimSpace(model))
	if alias == "" || strings.ContainsAny(alias, "-[]") {
		return ""
	}
	for _, opt := range models {
		if strings.HasPrefix(strings.ToLower(opt.ID), "claude-"+alias+"-") {
			return opt.ID
		}
	}
	return ""
}

// claudeFamilyOption is the reverse of claudeAliasID, for the alias list Claude's picker
// shows until Claude Code answers: "claude-opus-5-6" matches the "opus" option.
func claudeFamilyOption(models []ModelOption, model string) string {
	rest, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(model)), "claude-")
	if !ok {
		return ""
	}
	family, _, _ := strings.Cut(rest, "-")
	for _, opt := range models {
		if family != "" && strings.EqualFold(opt.ID, family) {
			return opt.ID
		}
	}
	return ""
}

func (p claudeProfile) BtwModelArgs(model string) []string {
	m, _ := p.NormalizeModelEffort(model, "")
	if strings.Contains(strings.ToLower(m), "haiku") {
		return []string{"--model", m} // Haiku has no effort levels
	}
	args := []string{"--effort", "low"}
	if m != "" {
		args = append(args, "--model", m)
	}
	return args
}

// DefaultModels is Claude's list until Claude Code reports its own (fetchClaudeModels), or
// when it can't: Claude Code's aliases, which it resolves to the newest model of each
// family, so this list never names a version that goes stale.
func (claudeProfile) DefaultModels() ProviderModels {
	effs := []string{"low", "medium", "high", "xhigh", "max"}
	return ProviderModels{
		Harness: core.HarnessClaude,
		Models: []ModelOption{
			{ID: "opus", Label: "Opus (latest)", DefaultEffort: "high", Efforts: effs, IsDefault: true},
			{ID: "fable", Label: "Fable (latest)", DefaultEffort: "high", Efforts: effs},
			{ID: "sonnet", Label: "Sonnet (latest)", DefaultEffort: "medium", Efforts: effs},
			{ID: "haiku", Label: "Haiku (latest)"},
		},
	}
}

func (claudeProfile) DefaultPermissions() core.ProviderPermissions {
	return core.ProviderPermissions{
		Harness:         core.HarnessClaude,
		DefaultMode:     core.PermAuto,
		NativeMode:      "",
		Sandbox:         "",
		SideEffectGuard: true,
	}
}

func (p claudeProfile) NormalizePermissions(in core.ProviderPermissions) core.ProviderPermissions {
	return normalizePermissionsWithProfile(p, in)
}

func (claudeProfile) NativeModeLabel() string { return "Mode" }

func (claudeProfile) NativeModeOptions() []PermissionChoice {
	return []PermissionChoice{
		{Value: "", Label: "dxh-managed", Desc: "standard stdio prompts via dxh auto/ask + guard"},
		{Value: "acceptEdits", Label: "acceptEdits", Desc: "auto-accept file edits, prompt on bash", Badge: "acceptEdits"},
		{Value: "auto", Label: "claude-auto", Desc: "Claude's built-in auto classifier", Badge: "claude-auto"},
		{Value: "plan", Label: "plan", Desc: "read-only planning mode (no edits)", Badge: "plan"},
		{Value: "dontAsk", Label: "dontAsk", Desc: "deny unapproved tools without prompting", Badge: "dontAsk"},
		{Value: "bypassPermissions", Label: "bypass", Desc: "skip all permission checks (yolo)", Badge: "bypass"},
	}
}

func (claudeProfile) SandboxLabel() string               { return "" }
func (claudeProfile) SandboxOptions() []PermissionChoice { return nil }

func (p claudeProfile) PermissionBadge(in core.ProviderPermissions) string {
	return buildPermissionBadge(p, in)
}

// --- Built-in DXH Work agent profile ---

type workProfile struct {
	genericProfile
}

func (workProfile) Harness() core.Harness { return core.HarnessWork }
func (workProfile) DisplayName() string   { return "Assistant" }
func (workProfile) EffortLabel() string   { return "Reasoning" }
func (workProfile) DefaultModels() ProviderModels {
	return ProviderModels{
		Harness: core.HarnessWork,
		Models:  []ModelOption{{ID: "", Label: "default (server config)", IsDefault: true}},
	}
}
func (workProfile) DefaultPermissions() core.ProviderPermissions {
	return core.ProviderPermissions{
		Harness:         core.HarnessWork,
		DefaultMode:     core.PermAuto,
		SideEffectGuard: true,
	}
}
func (p workProfile) NormalizePermissions(in core.ProviderPermissions) core.ProviderPermissions {
	return normalizePermissionsWithProfile(p, in)
}

// --- Generic fallback profile ---

type genericProfile struct {
	harness core.Harness
}

func (g genericProfile) Harness() core.Harness { return g.harness }
func (g genericProfile) DisplayName() string   { return string(g.harness) }
func (g genericProfile) EffortLabel() string   { return "Effort" }
func (g genericProfile) NormalizeModelEffort(model, effort string) (string, string) {
	return cleanDefaultToken(model), strings.ToLower(cleanDefaultToken(effort))
}
func (g genericProfile) DisplayModelEffort(model, effort string) (string, string) {
	return SplitModelEffort(model, effort)
}
func (g genericProfile) ResolveOption(opt ModelOption, effort string) (string, string) {
	return opt.ResolveModelEffort(effort)
}
func (g genericProfile) MatchOption(models []ModelOption, model, effort string) (int, int) {
	return matchSeparateOption(models, model, effort)
}
func (g genericProfile) BtwModelArgs(model string) []string {
	if m := cleanDefaultToken(model); m != "" {
		return []string{"--model", m}
	}
	return nil
}
func (g genericProfile) DefaultModels() ProviderModels {
	return ProviderModels{
		Harness: g.harness,
		Models:  []ModelOption{{ID: "", Label: "default (provider config)", IsDefault: true}},
	}
}

func (g genericProfile) DefaultPermissions() core.ProviderPermissions {
	return core.ProviderPermissions{
		Harness:         g.harness,
		DefaultMode:     core.PermAuto,
		SideEffectGuard: true,
	}
}

func (g genericProfile) NormalizePermissions(in core.ProviderPermissions) core.ProviderPermissions {
	return normalizePermissionsWithProfile(g, in)
}

func (g genericProfile) NativeModeLabel() string               { return "Mode" }
func (g genericProfile) NativeModeOptions() []PermissionChoice { return []PermissionChoice{{Value: "", Label: "dxh-managed", Desc: "route tool prompts through dxh"}} }
func (g genericProfile) SandboxLabel() string                  { return "" }
func (g genericProfile) SandboxOptions() []PermissionChoice    { return nil }
func (g genericProfile) PermissionBadge(in core.ProviderPermissions) string {
	return buildPermissionBadge(g, in)
}

func normalizePermissionsWithProfile(p HarnessProfile, in core.ProviderPermissions) core.ProviderPermissions {
	def := p.DefaultPermissions()
	out := in
	out.Harness = p.Harness()
	if out.DefaultMode != core.PermAsk {
		out.DefaultMode = core.PermAuto
	}
	if opts := p.NativeModeOptions(); len(opts) > 0 {
		valid := false
		for _, o := range opts {
			if o.Value == out.NativeMode {
				valid = true
				break
			}
		}
		if !valid {
			out.NativeMode = def.NativeMode
		}
	} else {
		out.NativeMode = ""
	}
	if opts := p.SandboxOptions(); len(opts) > 0 {
		valid := false
		for _, o := range opts {
			if o.Value == out.Sandbox {
				valid = true
				break
			}
		}
		if !valid {
			out.Sandbox = def.Sandbox
		}
	} else {
		out.Sandbox = ""
	}
	return out
}

func buildPermissionBadge(p HarnessProfile, in core.ProviderPermissions) string {
	norm := p.NormalizePermissions(in)
	var parts []string
	for _, o := range p.NativeModeOptions() {
		if o.Value == norm.NativeMode && o.Badge != "" {
			parts = append(parts, o.Badge)
			break
		}
	}
	for _, o := range p.SandboxOptions() {
		if o.Value == norm.Sandbox && o.Badge != "" {
			parts = append(parts, o.Badge)
			break
		}
	}
	if !norm.SideEffectGuard {
		parts = append(parts, "no-guard")
	}
	return strings.Join(parts, "·")
}

func matchSeparateOption(models []ModelOption, model, effort string) (int, int) {
	if len(models) == 0 {
		return 0, 0
	}
	modelIdx := 0
	for i, opt := range models {
		if opt.ID == model {
			modelIdx = i
			break
		}
	}
	sel := models[modelIdx]
	effortIdx := defaultOptionEffortIdx(sel)
	for i, e := range sel.Efforts {
		if strings.EqualFold(e, effort) {
			effortIdx = i
			break
		}
	}
	return modelIdx, effortIdx
}
