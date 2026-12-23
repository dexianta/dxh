package discover

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/dexianta/dxh/internal/core"
)

// Claude's model list comes from Claude Code itself, so a new model shows up as soon as
// Claude Code offers it: its `initialize` control request answers with the models on its
// /model menu, the model each one resolves to, and the effort levels each accepts. It runs
// through the same probe as plan usage (runClaudeControlProbe): no settings, hooks, MCP
// servers, model call or transcript.

// probeClaudeInitialize is swapped out in tests.
var probeClaudeInitialize = func(ctx context.Context) ([]byte, error) {
	return runClaudeControlProbe(ctx, "initialize")
}

func fetchClaudeModels(ctx context.Context) (ProviderModels, bool) {
	raw, err := probeClaudeInitialize(ctx)
	if err != nil {
		return ProviderModels{}, false
	}
	models, ok := parseClaudeModels(raw)
	if !ok {
		return ProviderModels{}, false
	}
	return ProviderModels{Harness: core.HarnessClaude, Models: models}, true
}

// claudeModelInfo is one entry of the initialize response's "models".
type claudeModelInfo struct {
	Value                 string   `json:"value"`         // what --model takes: an alias ("opus") or a model ID
	ResolvedModel         string   `json:"resolvedModel"` // the model ID it stands for today
	DisplayName           string   `json:"displayName"`
	Overflow              bool     `json:"overflow"` // older models Claude Code keeps off its main menu
	SupportsEffort        bool     `json:"supportsEffort"`
	SupportedEffortLevels []string `json:"supportedEffortLevels"`
}

// id is the model a session should pin: the model ID an alias resolves to, so a session
// stays on the model it was started with and the picker shows a real version. A value
// that isn't a plain alias (e.g. one with a "[1m]" context suffix) is kept as given.
func (m claudeModelInfo) id() string {
	v := strings.TrimSpace(m.Value)
	if r := strings.TrimSpace(m.ResolvedModel); r != "" && !strings.ContainsAny(v, "[]") {
		return r
	}
	return v
}

// parseClaudeModels turns an initialize response into model options: Claude Code's main
// menu in its order, with its default model first and marked IsDefault. The "default"
// entry itself only says which model is the default; overflow entries are left out like
// codex's hidden models, unless the default is one of them.
func parseClaudeModels(raw []byte) ([]ModelOption, bool) {
	var resp struct {
		Models []claudeModelInfo `json:"models"`
	}
	if json.Unmarshal(raw, &resp) != nil || len(resp.Models) == 0 {
		return nil, false
	}
	defaultID := ""
	for _, m := range resp.Models {
		if m.Value == "default" {
			defaultID = strings.TrimSpace(m.ResolvedModel)
			break
		}
	}
	var models []ModelOption
	seen := map[string]bool{}
	add := func(m claudeModelInfo) {
		id := m.id()
		if id == "" || id == "default" || seen[strings.ToLower(id)] {
			return
		}
		seen[strings.ToLower(id)] = true
		label := strings.TrimSpace(m.DisplayName)
		if label == "" {
			label = id
		}
		var effs []string
		if m.SupportsEffort {
			for _, e := range m.SupportedEffortLevels {
				if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
					effs = append(effs, e)
				}
			}
		}
		models = append(models, ModelOption{ID: id, Label: label, DefaultEffort: claudeDefaultEffort(id, effs), Efforts: effs})
	}
	for _, m := range resp.Models {
		if m.Value != "default" && !m.Overflow {
			add(m)
		}
	}
	if defaultID != "" && !seen[strings.ToLower(defaultID)] {
		for _, m := range resp.Models {
			if m.Value != "default" && strings.EqualFold(m.id(), defaultID) {
				add(m)
				break
			}
		}
	}
	if len(models) == 0 {
		return nil, false
	}
	def := 0
	for i, o := range models {
		if strings.EqualFold(o.ID, defaultID) {
			def = i
			break
		}
	}
	first := models[def]
	first.IsDefault = true
	ordered := append([]ModelOption{first}, models[:def]...)
	return append(ordered, models[def+1:]...), true
}

// claudeDefaultEffort is the effort a new session starts at, which Claude Code doesn't
// report: medium for Sonnet, low for Haiku, high otherwise; always one the model accepts.
func claudeDefaultEffort(id string, efforts []string) string {
	if len(efforts) == 0 {
		return ""
	}
	want := "high"
	switch low := strings.ToLower(id); {
	case strings.Contains(low, "sonnet"):
		want = "medium"
	case strings.Contains(low, "haiku"):
		want = "low"
	}
	for _, try := range []string{want, "high"} {
		for _, e := range efforts {
			if e == try {
				return e
			}
		}
	}
	return efforts[0]
}
