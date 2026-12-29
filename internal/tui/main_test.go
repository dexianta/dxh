package tui

import (
	"fmt"
	"os"
	"testing"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// TUI tests must not depend on which harness CLIs the test machine has installed (CI has
// none): treat all as installed; guardrail tests override this per test.
//
// DXH_TEST_BACKEND=codec runs every test with the window talking to the manager through the JSON
// wire form (backend.NewLoopback) instead of calling it directly; DXH_TEST_BACKEND=socket goes
// further, through a dxh server on a Unix socket (socketBackendForTest). See `make test-backends`.
func TestMain(m *testing.M) {
	discover.SetHarnessInstalledFn(func(core.Harness) bool { return true })
	spinnerDir = func() string { return "" } // never the packs of whoever runs the tests
	switch mode := os.Getenv("DXH_TEST_BACKEND"); mode {
	case "", "direct":
	case "codec":
		wrapBackendForTest = func(b backend.Backend) backend.Backend {
			if _, ok := b.(*backend.Client); ok {
				return b // already wrapped (a test rebuilt a Model from m.mgr)
			}
			return backend.NewLoopback(b)
		}
	case "socket":
		wrapBackendForTest = func(b backend.Backend) backend.Backend {
			if _, ok := b.(*backend.Client); ok {
				return b
			}
			return socketBackendForTest(b)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown DXH_TEST_BACKEND %q (want direct, codec or socket)\n", mode)
		os.Exit(2)
	}
	code := m.Run()
	closeTestSockets()
	if reportStaleReads() && code == 0 {
		code = 1
	}
	os.Exit(code)
}

// TestBackendModeIsWired: DXH_TEST_BACKEND really puts the chosen transport under every window,
// so a green run in a mode means the suite went through it.
func TestBackendModeIsWired(t *testing.T) {
	m := newTestModel(twoWindowManager(t))
	c, isClient := m.mgr.(*backend.Client)
	switch os.Getenv("DXH_TEST_BACKEND") {
	case "codec":
		if !isClient || c.Done() != nil {
			t.Fatalf("codec mode: window backend is %T, want a loopback client", m.mgr)
		}
	case "socket":
		if !isClient || c.Done() == nil {
			t.Fatalf("socket mode: window backend is %T, want a socket client", m.mgr)
		}
	default:
		if isClient {
			t.Fatal("direct mode: window backend is a client")
		}
		return
	}
	before := c.Stats()["Theme"].Calls
	_ = m.mgr.Theme()
	if c.Stats()["Theme"].Calls != before+1 {
		t.Fatal("a call didn't go through the client")
	}
}
