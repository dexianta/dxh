package adapter

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestCodexSteerAckDoesNotReopenCompletedTurn(t *testing.T) {
	bin := writeMockScript(t, "mock-codex-steer-ack", `
import json, sys
def send(obj):
    print(json.dumps({"jsonrpc": "2.0", **obj}), flush=True)
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req:
        continue
    result = {}
    if req["method"] == "thread/start":
        result = {"thread": {"id": "main"}}
    elif req["method"] == "turn/start":
        result = {"turn": {"id": "first"}}
    elif req["method"] == "turn/steer":
        send({"method": "turn/completed", "params": {"threadId": "main", "turn": {"id": "first", "status": "interrupted", "error": None}}})
        result = {"turnId": "first"}
    send({"id": req["id"], "result": result})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := NewCodexAdapter()
	defer a.Close()
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: bin}); err != nil {
		t.Fatal(err)
	}
	if err := a.Prompt(ctx, "start"); err != nil {
		t.Fatal(err)
	}
	if err := a.Prompt(ctx, "follow-up"); err != nil {
		t.Fatal(err)
	}
	a.bus.Finish()

	var state core.TaskState
	var completion core.Event
	for ev := range a.Events() {
		switch ev.Type {
		case core.EventStateChanged:
			state = ev.State
		case core.EventTurnDone:
			completion = ev
		}
	}
	if state != core.StateIdle || completion.Text != "Turn interrupted." || completion.Error != "" {
		t.Fatalf("expected Idle with an interruption notice, got state=%s completion=%+v", state, completion)
	}
}

func TestCodexCompletedMessagesFillMissingStream(t *testing.T) {
	a := NewCodexAdapter()
	defer a.Close()
	a.threadID = "main"
	a.onNotify("turn/started", json.RawMessage(`{"threadId":"main","turn":{"id":"first"}}`))
	a.onNotify("item/agentMessage/delta", json.RawMessage(`{"threadId":"main","turnId":"first","itemId":"streamed","delta":"Streamed."}`))
	a.onNotify("item/completed", json.RawMessage(`{"threadId":"main","turnId":"first","item":{"id":"streamed","type":"agentMessage","text":"Streamed."}}`))
	a.onNotify("item/completed", json.RawMessage(`{"threadId":"main","turnId":"first","item":{"id":"final","type":"agentMessage","text":"Final reply."}}`))
	a.onNotify("turn/completed", json.RawMessage(`{"threadId":"main","turn":{"id":"first","status":"completed"}}`))
	a.bus.Finish()

	var messages []string
	for ev := range a.Events() {
		if ev.Type == core.EventTextDelta {
			messages = append(messages, ev.Text)
		}
	}
	if got := strings.Join(messages, " "); got != "Streamed. Final reply." {
		t.Fatalf("expected both messages once, got %q", got)
	}
}

func TestClaudeResultFillsMissingFinalReply(t *testing.T) {
	a := NewClaudeAdapter()
	defer a.Close()
	a.inTurn.Store(true)
	a.handleLine([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Checking. "}}}`))
	a.handleLine([]byte(`{"type":"result","subtype":"success","result":"First answer."}`))
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"Second answer."}]}}`))
	a.handleLine([]byte(`{"type":"result","subtype":"success","result":"Second answer."}`))
	a.bus.Finish()

	var replies []string
	var text strings.Builder
	for ev := range a.Events() {
		switch ev.Type {
		case core.EventTextDelta:
			text.WriteString(ev.Text)
		case core.EventTurnDone:
			replies = append(replies, text.String())
			text.Reset()
		}
	}
	if len(replies) != 2 || replies[0] != "Checking. First answer." || replies[1] != "Second answer." {
		t.Fatalf("expected one final reply per turn, got %q", replies)
	}
}
