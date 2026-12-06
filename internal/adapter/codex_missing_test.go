package adapter

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCodexResumeOfMissingThreadIsErrSessionNotFound(t *testing.T) {
	mock := writeMockScript(t, "mock-codex-missing", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {}}) + "\n")
    elif m == "thread/resume":
        sys.stderr.write("WARN some unrelated thing not found\n")
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "error": {"code": -32600, "message": "no rollout found for thread id 01a1fa2a-69d"}}) + "\n")
    sys.stdout.flush()
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	defer c.Close()
	err := c.Resume(ctx, "01a1fa2a-69d", StartOptions{Cwd: t.TempDir(), BinaryPath: mock})
	if err == nil || !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound for a missing thread, got %v", err)
	}
}

func TestCodexMissingThreadMatcherIgnoresUnrelatedErrors(t *testing.T) {
	if isCodexMissingThreadErr(errors.New("rpc error: rate limited")) {
		t.Fatalf("unrelated error must not be classified as missing thread")
	}
	if !isCodexMissingThreadErr(errors.New("no rollout found for conversation id x")) {
		t.Fatalf("conversation variant must match")
	}
}
