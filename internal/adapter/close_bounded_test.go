package adapter

import (
	"context"
	"testing"
	"time"
)

// A harness that starts a long-lived child sharing its stderr (like an MCP server or a
// background shell) must not make Close wait for that child.
const stderrHoldingMock = `
import sys, json, subprocess
subprocess.Popen(["sleep", "6"])  # inherits stdout/stderr
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}}) + "\n")
    elif m in ("session/new", "thread/start"):
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s", "thread": {"id": "t"}}}) + "\n")
    sys.stdout.flush()
`

func TestCloseIsBoundedWhenAChildHoldsStderr(t *testing.T) {
	origWait := processWaitDelay
	processWaitDelay = 250 * time.Millisecond
	t.Cleanup(func() { processWaitDelay = origWait })

	mock := writeMockScript(t, "mock-stderr-holder", stderrHoldingMock)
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
			if _, err := tc.ad.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
				t.Fatalf("Start: %v", err)
			}
			start := time.Now()
			done := make(chan struct{})
			go func() { _ = tc.ad.Close(); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("Close hung while a child held stderr")
			}
			if d := time.Since(start); d > processWaitDelay+time.Second {
				t.Fatalf("Close took %v, want ≤ ~%v", d, processWaitDelay)
			}
		})
	}
}
