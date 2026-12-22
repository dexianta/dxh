package tui

import (
	"fmt"
	"os"
	"testing"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

// TUI tests must not depend on which harness CLIs the test machine has installed (CI has
// none): treat all as installed; guardrail tests override this per test.
//
// DXH_TEST_BACKEND=codec runs every test with the window talking to the manager through the JSON
// wire form (backend.NewLoopback) instead of calling it directly; see `make test-backends`.
func TestMain(m *testing.M) {
	discover.HarnessInstalledFn = func(core.Harness) bool { return true }
	switch mode := os.Getenv("DXH_TEST_BACKEND"); mode {
	case "", "direct":
	case "codec":
		wrapBackendForTest = func(b backend.Backend) backend.Backend {
			if mgr, ok := b.(*manager.Manager); ok {
				return backend.NewLoopback(mgr)
			}
			return b // already wrapped (a test rebuilt a Model from m.mgr)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown DXH_TEST_BACKEND %q (want direct or codec)\n", mode)
		os.Exit(2)
	}
	os.Exit(m.Run())
}
