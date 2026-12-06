package adapter

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

const claudeControlMock = `
import sys, json

def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()

def text(t):
    send({"type": "stream_event", "event": {"type": "content_block_delta", "delta": {"type": "text_delta", "text": t}}})

for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") != "user":
        continue
    case = msg["message"]["content"]
    send({"type": "system", "subtype": "init", "session_id": "s"})
    if case == "unknown":
        send({"type": "control_request", "request_id": "x1", "request": {"subtype": "elicitation", "message": "?"}})
        reply = json.loads(sys.stdin.readline())
        r = reply.get("response", {})
        text("reply:%s:%s" % (r.get("subtype"), r.get("request_id")))
    elif case == "cancel":
        send({"type": "control_request", "request_id": "p1", "request": {"subtype": "can_use_tool", "tool_name": "Bash", "input": {"command": "ls"}}})
        send({"type": "control_cancel_request", "request_id": "p1"})
        text("withdrawn")
    elif case == "always":
        send({"type": "control_request", "request_id": "p2", "request": {"subtype": "can_use_tool", "tool_name": "Bash",
              "input": {"command": "npm test"},
              "permission_suggestions": [{"type": "addRules", "rules": [{"toolName": "Bash", "ruleContent": "npm test"}], "behavior": "allow", "destination": "session"}]}})
        reply = json.loads(sys.stdin.readline())
        body = reply["response"]["response"]
        text("perms:%s" % ("yes" if body.get("updatedPermissions") else "no"))
    send({"type": "result", "subtype": "success", "is_error": False, "session_id": "s"})
`

func runClaudeControlCase(t *testing.T, mock, prompt string, onReq func(*ClaudeAdapter, *core.InputRequest)) (string, []core.Event) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := NewClaudeAdapter()
	defer cl.Close()
	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := cl.Prompt(ctx, prompt); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var text strings.Builder
	var evs []core.Event
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout; text %q", text.String())
		case ev := <-cl.Events():
			evs = append(evs, ev)
			switch ev.Type {
			case core.EventInputRequest:
				if onReq != nil {
					onReq(cl, ev.InputReq)
				}
			case core.EventTextDelta:
				text.WriteString(ev.Text)
			case core.EventTurnDone:
				return text.String(), evs
			}
		}
	}
}

func TestClaudeRepliesToUnknownControlRequests(t *testing.T) {
	mock := writeMockScript(t, "mock-claude-ctrl", claudeControlMock)
	got, _ := runClaudeControlCase(t, mock, "unknown", nil)
	if got != "reply:error:x1" {
		t.Fatalf("unknown control request must get an error response, mock saw %q", got)
	}
}

func TestClaudeControlCancelWithdrawsPendingRequest(t *testing.T) {
	mock := writeMockScript(t, "mock-claude-ctrl", claudeControlMock)
	_, evs := runClaudeControlCase(t, mock, "cancel", nil)
	var cancelled bool
	for _, ev := range evs {
		if ev.Type == core.EventInputCancelled && ev.InputReq != nil && ev.InputReq.ID == "p1" {
			cancelled = true
		}
	}
	if !cancelled {
		t.Fatalf("expected EventInputCancelled for p1")
	}
}

func TestClaudeAllowAlwaysSendsSuggestedPermissions(t *testing.T) {
	mock := writeMockScript(t, "mock-claude-ctrl", claudeControlMock)
	got, _ := runClaudeControlCase(t, mock, "always", func(cl *ClaudeAdapter, req *core.InputRequest) {
		_ = cl.Respond(context.Background(), core.InputDecision{RequestID: req.ID, Action: "allow_always"})
	})
	if got != "perms:yes" {
		t.Fatalf("allow_always must carry updatedPermissions, mock saw %q", got)
	}
}
