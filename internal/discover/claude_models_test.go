package discover

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

// claudeInitializeFixture is Claude Code 2.1.357's initialize response, trimmed to "models"
// (and a few of its overflow entries).
const claudeInitializeFixture = `{"claude_code_version":"2.1.357","models":[
{"value":"default","resolvedModel":"claude-opus-5-6","displayName":"Default (recommended)","description":"Opus 5.6 · For complex work and everyday tasks","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},
{"value":"opus","resolvedModel":"claude-opus-5-6","displayName":"Opus 5.6","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},
{"value":"fable","resolvedModel":"claude-fable-5-2","displayName":"Fable 5.2","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"],"supportsFastMode":true},
{"value":"sonnet","resolvedModel":"claude-sonnet-5-6","displayName":"Sonnet 5.6","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},
{"value":"haiku","resolvedModel":"claude-haiku-5-5","displayName":"Haiku 5.5","supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},
{"value":"claude-opus-5-5","resolvedModel":"claude-opus-5-5","displayName":"Opus 5.5","overflow":true,"supportsEffort":true,"supportedEffortLevels":["low","medium","high","xhigh","max"]},
{"value":"claude-haiku-4-5-20251001","resolvedModel":"claude-haiku-4-5-20251001","displayName":"Haiku 4.5","overflow":true,"supportsThinkingOff":true},
{"value":"claude-opus-4-6","resolvedModel":"claude-opus-4-6","displayName":"Opus 4.6","overflow":true,"supportsEffort":true,"supportedEffortLevels":["low","medium","high","max"]}
]}`

func modelIDs(models []ModelOption) string {
	ids := make([]string, len(models))
	for i, o := range models {
		ids[i] = o.ID
	}
	return strings.Join(ids, ",")
}

// TestParseClaudeModelsFollowsClaudeCode: the picker shows Claude Code's own /model menu —
// pinned to the model each alias resolves to, its default first, older "overflow" models
// left out — so a new model appears without a dxh release.
func TestParseClaudeModelsFollowsClaudeCode(t *testing.T) {
	models, ok := parseClaudeModels([]byte(claudeInitializeFixture))
	if !ok {
		t.Fatal("fixture didn't parse")
	}
	if got, want := modelIDs(models), "claude-opus-5-6,claude-fable-5-2,claude-sonnet-5-6,claude-haiku-5-5"; got != want {
		t.Fatalf("models = %s, want %s", got, want)
	}
	for i, o := range models {
		if o.IsDefault != (i == 0) {
			t.Fatalf("only the first model (Claude Code's default) is the default, got %+v", models)
		}
		if got := strings.Join(o.Efforts, ","); got != "low,medium,high,xhigh,max" {
			t.Fatalf("%s efforts = %q, want Claude Code's levels", o.ID, got)
		}
	}
	if models[0].Label != "Opus 5.6" {
		t.Fatalf("label = %q, want Claude Code's display name", models[0].Label)
	}
	for id, want := range map[string]string{"claude-opus-5-6": "high", "claude-fable-5-2": "high", "claude-sonnet-5-6": "medium", "claude-haiku-5-5": "low"} {
		for _, o := range models {
			if o.ID == id && o.DefaultEffort != want {
				t.Fatalf("%s default effort = %q, want %q", id, o.DefaultEffort, want)
			}
		}
	}
}

// TestParseClaudeModelsKeepsAnOverflowDefault: if Claude Code's default is one of the models
// it keeps off its main menu, that model is still offered (first, as the default).
func TestParseClaudeModelsKeepsAnOverflowDefault(t *testing.T) {
	raw := strings.Replace(claudeInitializeFixture, `"resolvedModel":"claude-opus-5-6","displayName":"Default`, `"resolvedModel":"claude-haiku-4-5-20251001","displayName":"Default`, 1)
	models, ok := parseClaudeModels([]byte(raw))
	if !ok {
		t.Fatal("didn't parse")
	}
	if models[0].ID != "claude-haiku-4-5-20251001" || !models[0].IsDefault || len(models[0].Efforts) != 0 || models[0].DefaultEffort != "" {
		t.Fatalf("expected the overflow default first, without efforts (it supports none), got %+v", models[0])
	}
	if got := modelIDs(models[1:]); got != "claude-opus-5-6,claude-fable-5-2,claude-sonnet-5-6,claude-haiku-5-5" {
		t.Fatalf("rest = %s", got)
	}
	for _, bad := range []string{``, `{}`, `{"models":[]}`, `{"models":[{"value":"default","resolvedModel":"claude-opus-5-6"}]}`, `not json`} {
		if _, ok := parseClaudeModels([]byte(bad)); ok {
			t.Fatalf("parseClaudeModels(%q) should fail", bad)
		}
	}
}

// TestFetchModelsClaudeLiveOrAliases: FetchModels takes Claude's list from Claude Code (Live),
// and when it can't, falls back to Claude Code's aliases, which never name a version.
func TestFetchModelsClaudeLiveOrAliases(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no ~/.claude/settings.json model preference
	orig := probeClaudeInitialize
	t.Cleanup(func() { probeClaudeInitialize = orig })

	probeClaudeInitialize = func(context.Context) ([]byte, error) { return []byte(claudeInitializeFixture), nil }
	pm := FetchModels(context.Background(), core.HarnessClaude)
	if !pm.Live || pm.Models[0].ID != "claude-opus-5-6" || !pm.Models[0].IsDefault {
		t.Fatalf("expected Claude Code's list (live, Opus 5.6 default), got live=%v %+v", pm.Live, pm.Models)
	}
	mi, ei := ProfileFor(core.HarnessClaude).MatchOption(pm.Models, "sonnet", "")
	if pm.Models[mi].ID != "claude-sonnet-5-6" || pm.Models[mi].Efforts[ei] != "medium" {
		t.Fatalf("alias sonnet should match Sonnet 5.6 · medium, got %s · %s", pm.Models[mi].ID, pm.Models[mi].Efforts[ei])
	}

	probeClaudeInitialize = func(context.Context) ([]byte, error) { return nil, errors.New("claude not installed") }
	pm = FetchModels(context.Background(), core.HarnessClaude)
	if pm.Live || modelIDs(pm.Models) != "opus,fable,sonnet,haiku" || !pm.Models[0].IsDefault {
		t.Fatalf("expected the alias fallback (not live), got live=%v %s", pm.Live, modelIDs(pm.Models))
	}
}
