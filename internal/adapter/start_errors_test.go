package adapter

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// A harness binary that doesn't exist is ErrHarnessNotInstalled (for every adapter); a working
// folder that doesn't exist is a different problem and must not be reported as "not installed".
func TestStartErrorsClassifyMissingBinaryOnly(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-cli")
	for _, tc := range []struct {
		name string
		ad   Adapter
	}{
		{"claude", NewClaudeAdapter()},
		{"codex", NewCodexAdapter()},
		{"agy", NewAgyAdapter()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			defer tc.ad.Close()
			_, err := tc.ad.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: missing})
			if !errors.Is(err, ErrHarnessNotInstalled) {
				t.Fatalf("missing binary: want ErrHarnessNotInstalled, got %v", err)
			}
		})
	}

	mock := writeMockScript(t, "mock-any", "import sys\nfor _ in sys.stdin: pass\n")
	cl := NewClaudeAdapter()
	defer cl.Close()
	_, err := cl.Start(context.Background(), StartOptions{Cwd: filepath.Join(t.TempDir(), "gone"), BinaryPath: mock})
	if err == nil || errors.Is(err, ErrHarnessNotInstalled) {
		t.Fatalf("missing working folder must fail without claiming the CLI is missing, got %v", err)
	}
}
