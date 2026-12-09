package adapter

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The mock answers just enough of each harness's start-up handshake, then ignores stdin EOF.
// Under "clean" it exits on SIGTERM after writing $MARKER (standing in for a harness stopping
// its MCP servers / background shells); under "stubborn" it ignores SIGTERM.
const termAwareMock = `
import sys, json, os, signal, time
mode = os.environ.get("TERM_MODE", "clean")
def on_term(signum, frame):
    if mode == "stubborn":
        return
    open(os.environ["MARKER"], "w").write("cleaned up")
    sys.exit(0)
signal.signal(signal.SIGTERM, on_term)
open(os.environ["MARKER"] + ".ready", "w").write("1")
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}}) + "\n")
    elif m in ("session/new", "thread/start"):
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s", "thread": {"id": "t"}}}) + "\n")
    sys.stdout.flush()
while True:
    time.sleep(0.05)
`

func termAdapters() []struct {
	name string
	new  func() Adapter
} {
	return []struct {
		name string
		new  func() Adapter
	}{
		{"claude", func() Adapter { return NewClaudeAdapter() }},
		{"codex", func() Adapter { return NewCodexAdapter() }},
		{"agy", func() Adapter { return NewAgyAdapter() }},
	}
}

// Close must SIGTERM the harness so it can clean up after itself, not SIGKILL it straight away
// (which orphans the MCP servers and background shells it started).
func TestCloseLetsHarnessShutDownCleanly(t *testing.T) {
	mock := writeMockScript(t, "mock-term-aware", termAwareMock)
	for _, tc := range termAdapters() {
		t.Run(tc.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "marker")
			t.Setenv("MARKER", marker)
			t.Setenv("TERM_MODE", "clean")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ad := tc.new()
			if _, err := ad.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
				t.Fatalf("Start: %v", err)
			}
			waitForFile(t, marker+".ready") // python has installed its SIGTERM handler
			start := time.Now()
			_ = ad.Close()
			if b, err := os.ReadFile(marker); err != nil || string(b) != "cleaned up" {
				t.Fatalf("harness never got to clean up (SIGKILLed?): %v %q", err, b)
			}
			// Normally ~50ms; under heavy load the pipe drain can take up to WaitDelay.
			if d := time.Since(start); d > processTermGrace+processWaitDelay {
				t.Fatalf("Close took %v", d)
			}
		})
	}
}

// A harness that ignores SIGTERM is killed after the grace period: Close stays bounded.
func TestCloseKillsHarnessIgnoringSigterm(t *testing.T) {
	origGrace := processTermGrace
	processTermGrace = 150 * time.Millisecond
	t.Cleanup(func() { processTermGrace = origGrace })

	mock := writeMockScript(t, "mock-term-aware", termAwareMock)
	for _, tc := range termAdapters() {
		t.Run(tc.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "marker")
			t.Setenv("MARKER", marker)
			t.Setenv("TERM_MODE", "stubborn")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ad := tc.new()
			if _, err := ad.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
				t.Fatalf("Start: %v", err)
			}
			waitForFile(t, marker+".ready")
			done := make(chan struct{})
			go func() { _ = ad.Close(); close(done) }()
			select {
			case <-done:
			case <-time.After(processTermGrace + 3*time.Second):
				t.Fatalf("Close hung on a harness that ignores SIGTERM")
			}
		})
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("mock harness never became ready (%s)", path)
}
