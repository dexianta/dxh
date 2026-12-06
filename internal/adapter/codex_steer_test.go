package adapter

import (
	"context"
	"errors"
	"testing"
	"time"
)

const codexSteerMock = `
import sys, json
def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()
mode = None
starts = 0
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "thread/start":
        send({"jsonrpc": "2.0", "id": mid, "result": {"thread": {"id": "thr-1"}}})
    elif m == "turn/start":
        starts += 1
        if starts == 1:
            send({"jsonrpc": "2.0", "id": mid, "result": {"turn": {"id": "turn-1"}}})
            send({"jsonrpc": "2.0", "method": "turn/started", "params": {"threadId": "thr-1", "turn": {"id": "turn-1"}}})
        else:
            send({"jsonrpc": "2.0", "id": mid, "result": {"turn": {"id": "turn-%d" % starts}}})
    elif m == "turn/steer":
        text = msg["params"]["input"][-1]["text"]
        if text == "busy":
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32600, "message": "active_turn_not_steerable"}})
        else:
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32600, "message": "no active turn"}})
`

func TestCodexSteerRefusedWhileRunningIsBusyNotDead(t *testing.T) {
	mock := writeMockScript(t, "mock-codex-steer", codexSteerMock)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	defer c.Close()
	if _, err := c.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := c.Prompt(ctx, "first"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	time.Sleep(100 * time.Millisecond) // let turn/started land

	err := c.Prompt(ctx, "busy")
	if !errors.Is(err, ErrTurnBusy) {
		t.Fatalf("a refused steer on a live turn must be ErrTurnBusy, got %v", err)
	}
	c.mu.Lock()
	still := c.activeTurnID
	c.mu.Unlock()
	if still == "" {
		t.Fatalf("a busy refusal must not forget the running turn")
	}

	// "no active turn": the turn really ended, so a fresh turn/start is right.
	if err := c.Prompt(ctx, "after"); err != nil {
		t.Fatalf("steer on a finished turn should fall through to turn/start, got %v", err)
	}
}
