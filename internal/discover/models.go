package discover

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// ModelOption describes one selectable model and its valid reasoning effort tiers.
type ModelOption struct {
	ID            string   `json:"id"`                       // empty string "" represents provider default
	Label         string   `json:"label"`                    // user-facing name
	DefaultEffort string   `json:"default_effort"`           // provider default reasoning effort for this model
	Efforts       []string `json:"efforts"`                  // valid reasoning effort options (empty = built-in / none)
	CombineEffort bool     `json:"combine_effort,omitempty"` // true when provider encodes effort in model ID (e.g. agy: gemini-4-neon-xhigh)
	IsDefault     bool     `json:"is_default"`
}

// ResolveModelEffort converts a selected (ModelOption, effort) pair into the exact
// (model, effort) arguments expected by the provider harness. For CombineEffort models
// (like agy's "gemini-4-neon" + "xhigh"), it returns ("gemini-4-neon-xhigh", "").
func (o ModelOption) ResolveModelEffort(effort string) (string, string) {
	if o.ID == "" {
		return "", effort
	}
	if !o.CombineEffort {
		if len(o.Efforts) == 0 {
			return o.ID, ""
		}
		return o.ID, effort
	}
	eff := strings.TrimSpace(effort)
	if eff == "" {
		eff = o.DefaultEffort
	}
	if eff == "" && len(o.Efforts) > 0 {
		eff = o.Efforts[0]
	}
	if eff != "" {
		return o.ID + "-" + eff, ""
	}
	return o.ID, ""
}

// ProviderModels holds the selectable models & efforts for one provider harness.
type ProviderModels struct {
	Harness core.Harness  `json:"harness"`
	Models  []ModelOption `json:"models"`
	// Live: the list came from the harness itself for this account (e.g. codex model/list).
	// The built-in fallback isn't Live, so dxh never pins a model from it on its own.
	Live bool `json:"live,omitempty"`
}

// DefaultProviderModels returns immediate, sensible defaults before live model probing finishes.
func DefaultProviderModels(h core.Harness) ProviderModels {
	return ProfileFor(h).DefaultModels()
}

// FetchModels probes a provider live for its available models and reasoning efforts,
// falling back cleanly to DefaultProviderModels on error.
func FetchModels(ctx context.Context, h core.Harness) ProviderModels {
	mCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	switch h {
	case core.HarnessCodex:
		if pm, ok := fetchCodexModels(mCtx); ok {
			pm.Live = true
			return pm
		}
	case core.HarnessAgy:
		if pm, ok := fetchAgyModels(mCtx); ok {
			pm.Live = true
			return pm
		}
	case core.HarnessClaude:
		pm, ok := fetchClaudeModels(mCtx)
		if ok {
			pm.Live = true
		} else {
			pm = DefaultProviderModels(h)
		}
		return claudeModelsPreferring(pm, claudeConfiguredModel())
	}
	return DefaultProviderModels(h)
}

// claudeConfiguredModel returns the "model" set in ~/.claude/settings.json ("" if unset).
func claudeConfiguredModel() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		return ""
	}
	var cfg struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return ""
	}
	return strings.TrimSpace(cfg.Model)
}

// claudeModelsPreferring moves the option matching configured (an alias like "opus"
// or a full model ID) to the front and marks it IsDefault, so pickers preselect the
// user's configured Claude model as an explicit choice.
func claudeModelsPreferring(pm ProviderModels, configured string) ProviderModels {
	base, _ := SplitModelEffort(configured, "")
	if id := claudeAliasID(pm.Models, base); id != "" {
		base = id
	}
	idx := -1
	for i, opt := range pm.Models {
		if base != "" && strings.EqualFold(opt.ID, base) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return pm
	}
	models := make([]ModelOption, 0, len(pm.Models))
	pref := pm.Models[idx]
	pref.IsDefault = true
	models = append(models, pref)
	for i, opt := range pm.Models {
		if i == idx {
			continue
		}
		opt.IsDefault = false
		models = append(models, opt)
	}
	pm.Models = models
	return pm
}

func fetchCodexModels(ctx context.Context) (ProviderModels, bool) {
	bin := resolveBin("codex")
	raw, err := codexOneShot(ctx, bin, false, []any{
		map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "initialize",
			"params": map[string]any{
				"clientInfo":   map[string]any{"name": "dxh", "title": "Dexian Harness", "version": core.Version},
				"capabilities": map[string]any{"experimentalApi": true},
			},
		},
		map[string]any{"jsonrpc": "2.0", "method": "initialized"},
		map[string]any{"jsonrpc": "2.0", "id": 2, "method": "model/list", "params": map[string]any{}},
	}, 2)
	if err != nil {
		return ProviderModels{}, false
	}

	var resp struct {
		Data []struct {
			ID                        string `json:"id"`
			Model                     string `json:"model"`
			DisplayName               string `json:"displayName"`
			IsDefault                 bool   `json:"isDefault"`
			Hidden                    bool   `json:"hidden"`
			DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
			SupportedReasoningEfforts []struct {
				ReasoningEffort string `json:"reasoningEffort"`
			} `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &resp) != nil || len(resp.Data) == 0 {
		return ProviderModels{}, false
	}

	var models []ModelOption
	defaultEffs := []string{"low", "medium", "high", "xhigh"}

	for _, m := range resp.Data {
		if m.Hidden {
			continue
		}
		id := m.Model
		if id == "" {
			id = m.ID
		}
		if id == "" {
			continue
		}
		label := strings.TrimSpace(m.DisplayName)
		if label == "" {
			label = id
		}
		var effs []string
		for _, e := range m.SupportedReasoningEfforts {
			if e.ReasoningEffort != "" {
				effs = append(effs, e.ReasoningEffort)
			}
		}
		if len(effs) == 0 {
			effs = defaultEffs
		}
		opt := ModelOption{
			ID:            id,
			Label:         label,
			DefaultEffort: m.DefaultReasoningEffort,
			Efforts:       effs,
			IsDefault:     m.IsDefault,
		}
		if m.IsDefault {
			// Provider's default model goes first so pickers preselect it explicitly.
			models = append([]ModelOption{opt}, models...)
		} else {
			models = append(models, opt)
		}
	}
	if len(models) == 0 {
		return ProviderModels{}, false
	}
	return ProviderModels{Harness: core.HarnessCodex, Models: models}, true
}

func fetchAgyModels(ctx context.Context) (ProviderModels, bool) {
	bin := resolveBin("agy")
	out, err := harnessCmd(ctx, bin, "models").Output()
	if err != nil {
		return ProviderModels{}, false
	}
	models, ok := ParseAgyModelsOutput(string(out))
	if !ok {
		return ProviderModels{}, false
	}
	models[0].IsDefault = true
	return ProviderModels{Harness: core.HarnessAgy, Models: models}, true
}

// ParseAgyModelsOutput parses `agy models` output and groups effort-suffixed variants
// (e.g. gemini-4-neon-high/xhigh/medium/low -> Gemini 4 Neon with Efforts [low medium high xhigh])
// while keeping fixed non-effort models (like gemini-pro-orchestrator) effort-free.
func ParseAgyModelsOutput(raw string) ([]ModelOption, bool) {
	type group struct {
		id         string
		label      string
		defaultEff string
		effSet     map[string]bool
		combined   bool
	}
	var order []string
	byID := make(map[string]*group)

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Available") || strings.HasPrefix(line, "Fetching") || strings.HasPrefix(line, "MODEL") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "─") {
			continue
		}
		clean := strings.TrimLeft(line, "*-•› ")
		var id, display string
		if tab := strings.IndexByte(clean, '\t'); tab >= 0 {
			id = strings.TrimSpace(clean[:tab])
			display = strings.TrimSpace(clean[tab+1:])
		} else {
			fields := strings.Fields(clean)
			if len(fields) == 0 {
				continue
			}
			id = fields[0]
			if len(fields) > 1 {
				display = strings.TrimSpace(strings.TrimPrefix(clean, id))
			}
		}
		if id == "" || strings.HasPrefix(id, "(") {
			continue
		}
		if display == "" {
			display = id
		}

		base, tier := SplitModelEffort(id, "")
		if tier != "" {
			cleanLabel := stripTrailingEffortParen(display)
			g, exists := byID[base]
			if !exists {
				g = &group{
					id:         base,
					label:      cleanLabel,
					defaultEff: tier,
					effSet:     make(map[string]bool),
					combined:   true,
				}
				byID[base] = g
				order = append(order, base)
			}
			g.effSet[tier] = true
		} else {
			if _, exists := byID[id]; !exists {
				byID[id] = &group{
					id:    id,
					label: display,
				}
				order = append(order, id)
			}
		}
	}
	if len(order) == 0 {
		return nil, false
	}

	tierOrder := []string{"low", "medium", "high", "xhigh", "max"}
	models := make([]ModelOption, 0, len(order))
	for _, id := range order {
		g := byID[id]
		var effs []string
		if g.combined {
			for _, t := range tierOrder {
				if g.effSet[t] {
					effs = append(effs, t)
				}
			}
		}
		models = append(models, ModelOption{
			ID:            g.id,
			Label:         g.label,
			DefaultEffort: g.defaultEff,
			Efforts:       effs,
			CombineEffort: g.combined,
		})
	}
	return models, true
}

func stripTrailingEffortParen(label string) string {
	s := strings.TrimSpace(label)
	for _, suffix := range []string{"(xhigh)", "(high)", "(medium)", "(low)", "(max)"} {
		if strings.HasSuffix(strings.ToLower(s), suffix) {
			return strings.TrimSpace(s[:len(s)-len(suffix)])
		}
	}
	return s
}
