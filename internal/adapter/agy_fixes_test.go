package adapter

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// agyMockPrelude is shared python boilerplate: a send() helper plus initialize/session/new.
const agyMockPrelude = `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def update(u, sid="s"):
    send({"jsonrpc": "2.0", "method": "session/update", "params": {"sessionId": sid, "update": u}})

def text(t, sid="s"):
    update({"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": t}}, sid)
`

// startAgyMock starts an AgyAdapter against a python mock and drains Start's own events.
func startAgyMock(t *testing.T, ctx context.Context, name, body string) *AgyAdapter {
	t.Helper()
	mock := writeMockScript(t, name, agyMockPrelude+body)
	a := NewAgyAdapter()
	t.Cleanup(func() { _ = a.Close() })
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	return a
}

// A question delivered via session/request_permission (after agy already announced the
// ask_question tool as pending) must not leave pendingQuestion armed: the answer turn's text
// is a normal reply, not a second bogus question.
func TestAgyPermissionQuestionAnswerTurnIsNotReEmittedAsQuestion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := startAgyMock(t, ctx, "mock-agy-permq", `
QS = {"questions": [{"question": "Pick db?", "options": ["Postgres", "SQLite"]}]}
first = None
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s"}})
    elif m == "session/prompt":
        txt = msg["params"]["prompt"][0]["text"]
        if txt == "start":
            first = mid
            update({"sessionUpdate": "tool_call", "toolCallId": "tc-q1", "title": "Run ask_question",
                    "kind": "other", "status": "pending", "rawInput": QS})
            send({"jsonrpc": "2.0", "id": "perm-1", "method": "session/request_permission", "params": {
                "sessionId": "s",
                "toolCall": {"toolCallId": "tc-q1", "title": "Run ask_question", "kind": "other", "rawInput": QS},
                "options": [{"optionId": "ok", "name": "Allow", "kind": "allow_once"}]}})
        else:
            send({"jsonrpc": "2.0", "id": first, "result": {"stopReason": "end_turn"}})
            text("Using " + txt + ".")
            send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
`)
	if err := a.Prompt(ctx, "start"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var got strings.Builder
	questions := 0
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout; text %q", got.String())
		case ev := <-a.Events():
			switch ev.Type {
			case core.EventInputRequest:
				questions++
				if questions > 1 {
					t.Fatalf("answer turn re-emitted as a second question: %+v", ev.InputReq)
				}
				if err := a.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "answer", Text: "SQLite"}); err != nil {
					t.Fatalf("Respond: %v", err)
				}
			case core.EventTextDelta:
				got.WriteString(ev.Text)
			case core.EventTurnDone:
				if got.String() != "Using SQLite." {
					t.Fatalf("answer turn text = %q, want %q", got.String(), "Using SQLite.")
				}
				a.qMu.Lock()
				pq := a.pendingQuestion
				a.qMu.Unlock()
				if pq != nil {
					t.Fatalf("pendingQuestion still set after answering: %+v", pq)
				}
				return
			}
		}
	}
}
