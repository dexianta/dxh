package tui

import (
	"context"
	"errors"
	"testing"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// The Catalog's summaries ask claude for its quick model (Haiku, which takes no effort level)
// and fall back to the default if the account refuses it; /btw and the other harnesses keep
// their defaults. The label says which model answered.
func TestCatalogSummariesUseAQuickModel(t *testing.T) {
	var models []string
	refuse := false
	run := func(_ context.Context, opts adapter.BtwOptions, _ string) (string, error) {
		models = append(models, opts.Model)
		if refuse && opts.Model != "" {
			return "", errors.New("model not available")
		}
		return "ok", nil
	}
	if _, label, err := runPrivateHarness(context.Background(), run, core.HarnessClaude, "p", true); err != nil || label != "claude · haiku" || models[0] != "haiku" {
		t.Fatalf("claude summaries should use Haiku: %v %q %v", models, label, err)
	}
	models, refuse = nil, true
	if _, label, err := runPrivateHarness(context.Background(), run, core.HarnessClaude, "p", true); err != nil || label != "claude" || len(models) != 2 || models[1] != "" {
		t.Fatalf("a refused quick model should fall back to the default: %v %q %v", models, label, err)
	}
	models, refuse = nil, false
	runPrivateHarness(context.Background(), run, core.HarnessClaude, "p", false)
	runPrivateHarness(context.Background(), run, core.HarnessCodex, "p", true)
	if models[0] != "" || models[1] != "" {
		t.Fatalf("/btw and codex should keep their default models: %v", models)
	}
	args := discover.ProfileFor(core.HarnessClaude).BtwModelArgs("haiku")
	if len(args) != 2 || args[0] != "--model" || args[1] != "haiku" {
		t.Fatalf("Haiku takes no effort level: %v", args)
	}
	if args := discover.ProfileFor(core.HarnessClaude).BtwModelArgs(""); len(args) != 2 || args[1] != "low" {
		t.Fatalf("the default model keeps low effort: %v", args)
	}
}
