package adapter

import (
	"context"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestCodexErrorsAreReadableFilteredAndNotDuplicated(t *testing.T) {
	mock := writeMockScript(t, "mock-codex-errors", `
import sys, json
def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "thread/start":
        send({"jsonrpc": "2.0", "id": mid, "result": {"thread": {"id": "thr-1"}}})
    elif m == "turn/start":
        send({"jsonrpc": "2.0", "id": mid, "result": {"turn": {"id": "turn-1"}}})
        send({"jsonrpc": "2.0", "method": "turn/started", "params": {"threadId": "thr-1", "turn": {"id": "turn-1"}}})
        # a subagent's error, a transient retry, then the real one
        send({"jsonrpc": "2.0", "method": "error", "params": {"threadId": "child-9", "error": {"message": "subagent blew up"}}})
        send({"jsonrpc": "2.0", "method": "error", "params": {"threadId": "thr-1", "willRetry": True, "error": {"message": "Reconnecting... 1/5"}}})
        send({"jsonrpc": "2.0", "method": "error", "params": {"threadId": "thr-1", "turnId": "turn-1", "willRetry": False, "error": {"message": "Usage limit reached"}}})
        send({"jsonrpc": "2.0", "method": "turn/completed", "params": {"threadId": "thr-1",
              "turn": {"id": "turn-1", "status": "failed", "error": {"message": "Usage limit reached"}}}})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	defer c.Close()
	if _, err := c.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := c.Prompt(ctx, "go"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var errs []string
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout; errors so far %q", errs)
		case ev := <-c.Events():
			switch ev.Type {
			case core.EventError:
				errs = append(errs, ev.Error)
			case core.EventTurnDone:
				if len(errs) != 1 || errs[0] != "Usage limit reached" {
					t.Fatalf("expected exactly the main thread's readable error, got %q", errs)
				}
				if ev.Error != "Usage limit reached" {
					t.Fatalf("TurnDone error should be the parsed message (so the manager de-dups it), got %q", ev.Error)
				}
				return
			}
		}
	}
}

func TestCodexErrorMessageShapes(t *testing.T) {
	for raw, want := range map[string]string{
		`"plain string"`:                 "plain string",
		`{"message":"top level"}`:        "top level",
		`{"error":{"message":"nested"}}`: "nested",
		`{"codexErrorInfo":"x"}`:         "",
		`null`:                           "",
	} {
		if got := codexErrorMessage([]byte(raw)); got != want {
			t.Fatalf("codexErrorMessage(%s) = %q, want %q", raw, got, want)
		}
	}
}
