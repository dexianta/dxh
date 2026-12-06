package adapter

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// The mock sends a session/request_permission whose shape depends on the prompt text, then
// echoes back the outcome dxh replied with as an agent message: "outcome:<optionId|cancelled>".
const agyDenyMock = `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

CASES = {
    "grep": ({"title": "grep -n ask_question agy.go", "kind": "execute",
              "rawInput": {"CommandLine": "grep -n ask_question agy.go"}},
             [{"optionId": "ok", "name": "Allow", "kind": "allow_once"}, {"optionId": "no", "name": "Reject", "kind": "reject_once"}]),
    "noreject": ({"title": "Run command", "kind": "execute", "rawInput": {"CommandLine": "rm -rf build"}},
                 [{"optionId": "ok", "name": "Allow", "kind": "allow_once"}]),
    "question": ({"title": "Run ask_question", "kind": "other",
                  "rawInput": {"questions": [{"question": "Which env?", "options": ["dev", "prod"]}]}},
                 [{"optionId": "ok", "name": "Allow", "kind": "allow_once"}, {"optionId": "no", "name": "Reject", "kind": "reject_once"}]),
}

pending = None
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s"}})
    elif m == "session/prompt":
        text = msg["params"]["prompt"][0]["text"]
        if text in CASES:
            tool, opts = CASES[text]
            tool = dict(tool, toolCallId="call_1")
            pending = mid
            send({"jsonrpc": "2.0", "id": 900, "method": "session/request_permission",
                  "params": {"sessionId": "s", "toolCall": tool, "options": opts}})
        else:
            send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
    elif m is None and mid == 900:
        out = msg["result"]["outcome"]
        val = out.get("optionId") if out.get("outcome") == "selected" else out.get("outcome")
        send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": "s",
              "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "outcome:" + str(val)}}}})
        send({"jsonrpc": "2.0", "id": pending, "result": {"stopReason": "end_turn"}})
`

func TestAgyDenyNeverApproves(t *testing.T) {
	mock := writeMockScript(t, "mock-agy-deny", agyDenyMock)
	cases := []struct {
		name     string
		wantKind core.InputKind
		want     string
	}{
		{"grep", core.InputKindPermission, "outcome:no"},            // mentions ask_question but is a plain command
		{"noreject", core.InputKindPermission, "outcome:cancelled"}, // no reject option: cancel, not allow
		{"question", core.InputKindQuestion, "outcome:no"},          // declining a real question rejects the gate
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			a := NewAgyAdapter()
			defer a.Close()
			if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
				t.Fatalf("Start: %v", err)
			}
			if err := a.Prompt(ctx, tc.name); err != nil {
				t.Fatalf("Prompt: %v", err)
			}
			var text strings.Builder
			for {
				select {
				case <-ctx.Done():
					t.Fatalf("timeout; text so far %q", text.String())
				case ev := <-a.Events():
					switch ev.Type {
					case core.EventInputRequest:
						if ev.InputReq.Kind != tc.wantKind {
							t.Fatalf("request classified as %q, want %q (%+v)", ev.InputReq.Kind, tc.wantKind, ev.InputReq)
						}
						if err := a.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "deny"}); err != nil {
							t.Fatalf("Respond: %v", err)
						}
					case core.EventTextDelta:
						text.WriteString(ev.Text)
					case core.EventTurnDone:
						if !strings.Contains(text.String(), tc.want) {
							t.Fatalf("deny replied %q, want %q", text.String(), tc.want)
						}
						return
					}
				}
			}
		})
	}
}
