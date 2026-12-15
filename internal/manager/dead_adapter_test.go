package manager

import (
	"context"
	"errors"
	"testing"

	"github.com/dexianta/dxh/internal/adapter"
)

// TestDeadAdapterErrorsFromEveryHarness: what each adapter actually returns once its process
// is gone counts as dead, so a prompt sent in that window is resent after a resume instead of
// failing the task; ordinary request errors don't.
func TestDeadAdapterErrorsFromEveryHarness(t *testing.T) {
	ctx := context.Background()
	claude := adapter.NewClaudeAdapter()
	_ = claude.Close()
	for name, ad := range map[string]adapter.Adapter{
		"agy":    adapter.NewAgyAdapter(),
		"codex":  adapter.NewCodexAdapter(),
		"claude": claude,
	} {
		err := ad.Prompt(ctx, "hello")
		if err == nil || !isDeadAdapterError(err) {
			t.Errorf("%s: %v should count as a dead adapter", name, err)
		}
	}
	for _, err := range []error{
		errors.New("rpc error -32602: invalid params"),
		adapter.ErrTurnBusy,
		errors.New("model not found"),
	} {
		if isDeadAdapterError(err) {
			t.Errorf("%v is not a dead adapter", err)
		}
	}
}
