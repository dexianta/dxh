package tui

import (
	"context"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
)

const (
	catalogConnectionSetting = adapter.CatalogConnectionSetting
	btwConnectionSetting     = adapter.BtwConnectionSetting
)

type catalogConnection = adapter.APIConnection
type llmProviderChoice = adapter.LLMProviderChoice

func connectionKeySetting(name string) string { return adapter.ConnectionKeySetting(name) }

func catalogConnectionPath() (string, error) { return adapter.ConnectionsPath() }

func catalogConnections() ([]catalogConnection, error) { return adapter.LoadConnections() }

func readCatalogConnections(path string) ([]catalogConnection, error) {
	return adapter.ReadConnections(path)
}

func validateCatalogConnections(list []catalogConnection) error {
	return adapter.ValidateConnections(list)
}

func addCatalogConnection(conn catalogConnection) ([]catalogConnection, error) {
	return adapter.AddConnection(conn)
}

func (m *Model) llmProviderChoice(setting string) (llmProviderChoice, error) {
	return adapter.ReadLLMProviderChoice(m.local().Setting, setting)
}

func (m *Model) selectedLLMProvider(setting string) (core.Harness, catalogConnection, error) {
	return adapter.ResolveLLMProvider(m.local().Setting, setting)
}

func catalogFallbackHarness(preferred core.Harness) core.Harness {
	return adapter.FallbackHarness(preferred)
}

func runPrivateHarness(ctx context.Context, run func(context.Context, adapter.BtwOptions, string) (string, error), harness core.Harness, prompt string, quick bool) (string, string, error) {
	return adapter.RunPrivateHarness(ctx, run, harness, prompt, quick)
}
