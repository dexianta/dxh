package tui

import (
	"os"
	"testing"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// TUI tests must not depend on which harness CLIs the test machine has installed (CI has
// none): treat all as installed; guardrail tests override this per test.
func TestMain(m *testing.M) {
	discover.HarnessInstalledFn = func(core.Harness) bool { return true }
	os.Exit(m.Run())
}
