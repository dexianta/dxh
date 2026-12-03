package discover

import (
	"context"
	"encoding/json"
	"os/exec"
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
			return pm
		}
	case core.HarnessAgy:
		if pm, ok := fetchAgyModels(mCtx); ok {
			return pm
		}
	}
	return DefaultProviderModels(h)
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
	defaultLabel := "default (provider config)"
	defaultEff := "medium"
	defaultEffs := []string{"", "low", "medium", "high", "xhigh"}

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
		effs := []string{""}
		for _, e := range m.SupportedReasoningEfforts {
			if e.ReasoningEffort != "" {
				effs = append(effs, e.ReasoningEffort)
			}
		}
		if len(effs) == 1 {
			effs = defaultEffs
		}
		if m.IsDefault {
			defaultLabel = "default (" + label + ")"
			if m.DefaultReasoningEffort != "" {
				defaultEff = m.DefaultReasoningEffort
			}
			defaultEffs = effs
		}
		models = append(models, ModelOption{
			ID:            id,
			Label:         label,
			DefaultEffort: m.DefaultReasoningEffort,
			Efforts:       effs,
			IsDefault:     m.IsDefault,
		})
	}
	if len(models) == 0 {
		return ProviderModels{}, false
	}

	// Prepend explicit "default" option so user can always inherit provider config.
	all := append([]ModelOption{{
		ID:            "",
		Label:         defaultLabel,
		DefaultEffort: defaultEff,
		Efforts:       defaultEffs,
		IsDefault:     true,
	}}, models...)
	return ProviderModels{Harness: core.HarnessCodex, Models: all}, true
}

func fetchAgyModels(ctx context.Context) (ProviderModels, bool) {
	bin := resolveBin("agy")
	out, err := exec.CommandContext(ctx, bin, "models").Output()
	if err != nil {
		return ProviderModels{}, false
	}
	models, ok := ParseAgyModelsOutput(string(out))
	if !ok {
		return ProviderModels{}, false
	}
	all := append([]ModelOption{{
		ID:            "",
		Label:         "default (provider config)",
		DefaultEffort: "high",
		Efforts:       []string{"", "low", "medium", "high", "xhigh"},
		IsDefault:     true,
	}}, models...)
	return ProviderModels{Harness: core.HarnessAgy, Models: all}, true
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
