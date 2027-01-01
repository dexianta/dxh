package adapter

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// writeMockScript creates an executable python3 script simulating a headless harness.
func writeMockScript(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/usr/bin/env python3\n"+body), 0o755); err != nil {
		t.Fatalf("write mock script: %v", err)
	}
	return p
}

func TestAgyAdapterProtocol(t *testing.T) {
	mock := writeMockScript(t, "mock-agy", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "agy-sess-42"}})
    elif m == "session/prompt":
        send({"jsonrpc": "2.0", "method": "session/update", "params": {
            "sessionId": "agy-sess-42",
            "update": {"sessionUpdate": "tool_call", "toolCallId": "tc1", "title": "go test", "kind": "run_command", "status": "in_progress"}
        }})
        send({"jsonrpc": "2.0", "id": "perm-1", "method": "session/request_permission", "params": {
            "sessionId": "agy-sess-42",
            "toolCall": {"toolCallId": "tc1", "title": "Run go test", "kind": "run_command", "rawInput": {"CommandLine": "go test ./..."}},
            "options": [
                {"optionId": "opt-once", "name": "Allow once", "kind": "allow_once"},
                {"optionId": "opt-deny", "name": "Reject", "kind": "reject_once"}
            ]
        }})
        # Wait for permission response
        reply = json.loads(sys.stdin.readline())
        opt = reply["result"]["outcome"]["optionId"]
        send({"jsonrpc": "2.0", "method": "session/update", "params": {
            "sessionId": "agy-sess-42",
            "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "approved:" + opt}}
        }})
        send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	a := NewAgyAdapter()
	defer a.Close()

	sid, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if sid != "agy-sess-42" {
		t.Fatalf("got session %q, want agy-sess-42", sid)
	}
	if err := a.Prompt(ctx, "run tests"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var gotText strings.Builder
	var sawTool, sawPerm, sawDone bool
	for !sawDone {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for agy events")
		case ev := <-a.Events():
			switch ev.Type {
			case core.EventToolActivity:
				sawTool = true
			case core.EventInputRequest:
				sawPerm = true
				if err := a.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"}); err != nil {
					t.Fatalf("Respond: %v", err)
				}
			case core.EventTextDelta:
				gotText.WriteString(ev.Text)
			case core.EventTurnDone:
				sawDone = true
			}
		}
	}
	if !sawTool || !sawPerm || gotText.String() != "approved:opt-once" {
		t.Fatalf("unexpected result tool=%v perm=%v text=%q", sawTool, sawPerm, gotText.String())
	}
}

func TestCodexAdapterProtocol(t *testing.T) {
	mock := writeMockScript(t, "mock-codex", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"userAgent": "codex-mock"}})
    elif m == "thread/start":
        send({"jsonrpc": "2.0", "id": mid, "result": {"thread": {"id": "thr-99"}}})
    elif m == "turn/start":
        send({"jsonrpc": "2.0", "id": mid, "result": {"turn": {"id": "turn-1"}}})
        send({"jsonrpc": "2.0", "method": "turn/started", "params": {"threadId": "thr-99", "turn": {"id": "turn-1"}}})
        send({"jsonrpc": "2.0", "id": 77, "method": "item/commandExecution/requestApproval", "params": {
            "threadId": "thr-99", "turnId": "turn-1", "itemId": "it1", "command": "ls -la", "startedAtMs": 1
        }})
        reply = json.loads(sys.stdin.readline())
        dec = reply["result"]["decision"]
        send({"jsonrpc": "2.0", "method": "item/agentMessage/delta", "params": {
            "threadId": "thr-99", "turnId": "turn-1", "itemId": "m1", "delta": "codex:" + dec
        }})
        send({"jsonrpc": "2.0", "method": "turn/completed", "params": {
            "threadId": "thr-99", "turn": {"id": "turn-1", "status": "completed"}
        }})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c := NewCodexAdapter()
	defer c.Close()

	sid, err := c.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if sid != "thr-99" {
		t.Fatalf("got thread %q, want thr-99", sid)
	}
	if err := c.Prompt(ctx, "list files"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var gotText strings.Builder
	var sawPerm, sawDone bool
	for !sawDone {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for codex events")
		case ev := <-c.Events():
			switch ev.Type {
			case core.EventInputRequest:
				sawPerm = true
				if err := c.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_always"}); err != nil {
					t.Fatalf("Respond: %v", err)
				}
			case core.EventTextDelta:
				gotText.WriteString(ev.Text)
			case core.EventTurnDone:
				sawDone = true
			}
		}
	}
	if !sawPerm || gotText.String() != "codex:acceptForSession" {
		t.Fatalf("unexpected codex result perm=%v text=%q", sawPerm, gotText.String())
	}
}

func TestClaudeAdapterProtocol(t *testing.T) {
	mock := writeMockScript(t, "mock-claude", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

send({"type": "system", "subtype": "init", "session_id": "claude-sess-7"})
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "user":
        send({"type": "control_request", "request_id": "req-9", "request": {
            "subtype": "can_use_tool",
            "tool_name": "Bash",
            "input": {"command": "echo hi"}
        }})
        reply = json.loads(sys.stdin.readline())
        beh = reply["response"]["response"]["behavior"]
        send({"type": "stream_event", "event": {
            "type": "content_block_delta",
            "delta": {"type": "text_delta", "text": "claude:" + beh}
        }})
        send({"type": "result", "subtype": "success", "is_error": False, "result": "claude:" + beh, "session_id": "claude-sess-7"})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cl := NewClaudeAdapter()
	defer cl.Close()

	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := cl.Prompt(ctx, "say hi"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var gotText strings.Builder
	var sawPerm, sawDone bool
	for !sawDone {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for claude events")
		case ev := <-cl.Events():
			switch ev.Type {
			case core.EventInputRequest:
				sawPerm = true
				if err := cl.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"}); err != nil {
					t.Fatalf("Respond: %v", err)
				}
			case core.EventTextDelta:
				gotText.WriteString(ev.Text)
			case core.EventTurnDone:
				sawDone = true
			}
		}
	}
	if !sawPerm || gotText.String() != "claude:allow" {
		t.Fatalf("unexpected claude result perm=%v text=%q", sawPerm, gotText.String())
	}
}

func TestMultimodalPromptWireFormats(t *testing.T) {
	imgPath := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(imgPath, []byte("\x89PNG\r\n\x1a\nhello"), 0o644); err != nil {
		t.Fatalf("write img: %v", err)
	}
	att := core.Attachment{Path: imgPath, MimeType: "image/png", Name: "shot.png"}

	// 1. Agy ACP v1 -> {"type":"image","data":"...","mimeType":"image/png"} + text
	agyMock := writeMockScript(t, "mock-agy-img", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"protocolVersion":1}}), flush=True)
    elif m == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"sessionId":"s1"}}), flush=True)
    elif m == "session/prompt":
        blocks = msg["params"]["prompt"]
        kinds = [b["type"] for b in blocks]
        mime = blocks[0].get("mimeType", "")
        print(json.dumps({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":f"agy:{','.join(kinds)}:{mime}"}}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"stopReason":"end_turn"}}), flush=True)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	agy := NewAgyAdapter()
	defer agy.Close()
	if _, err := agy.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: agyMock}); err != nil {
		t.Fatalf("agy Start: %v", err)
	}
	if err := agy.PromptMultimodal(ctx, "describe", []core.Attachment{att}); err != nil {
		t.Fatalf("agy PromptMultimodal: %v", err)
	}
	var agyOut strings.Builder
	for ev := range agy.Events() {
		if ev.Type == core.EventTextDelta {
			agyOut.WriteString(ev.Text)
		}
		if ev.Type == core.EventTurnDone {
			break
		}
	}
	if agyOut.String() != "agy:image,text:image/png" {
		t.Fatalf("unexpected agy multimodal wire result: %q", agyOut.String())
	}

	// 2. Codex v2 -> {"type":"localImage","path":...} + text
	codexMock := writeMockScript(t, "mock-codex-img", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    if m == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"userAgent":"mock"}}), flush=True)
    elif m == "thread/start":
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"thread":{"id":"th1"}}}), flush=True)
    elif m == "turn/start":
        inp = msg["params"]["input"]
        kinds = [b["type"] for b in inp]
        path = inp[0].get("path", "")
        print(json.dumps({"jsonrpc":"2.0","id":msg["id"],"result":{"turn":{"id":"t1","status":"inProgress"}}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":f"codex:{','.join(kinds)}:{path}"}}), flush=True)
        print(json.dumps({"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"id":"t1","status":"completed"}}}), flush=True)
`)
	cdx := NewCodexAdapter()
	defer cdx.Close()
	if _, err := cdx.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: codexMock}); err != nil {
		t.Fatalf("codex Start: %v", err)
	}
	if err := cdx.PromptMultimodal(ctx, "describe", []core.Attachment{att}); err != nil {
		t.Fatalf("codex PromptMultimodal: %v", err)
	}
	var cdxOut strings.Builder
	for ev := range cdx.Events() {
		if ev.Type == core.EventTextDelta {
			cdxOut.WriteString(ev.Text)
		}
		if ev.Type == core.EventTurnDone {
			break
		}
	}
	if cdxOut.String() != "codex:localImage,text:"+imgPath {
		t.Fatalf("unexpected codex multimodal wire result: %q", cdxOut.String())
	}

	// 3. Claude stream-json -> Anthropic content array [{"type":"image","source":{"type":"base64",...}},{"type":"text",...}]
	claudeMock := writeMockScript(t, "mock-claude-img", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "user":
        content = msg["message"]["content"]
        kinds = [b["type"] for b in content]
        mt = content[0]["source"]["media_type"]
        print(json.dumps({"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":f"claude:{','.join(kinds)}:{mt}"}}}), flush=True)
        print(json.dumps({"type":"result","subtype":"success","is_error":False}), flush=True)
`)
	cl := NewClaudeAdapter()
	defer cl.Close()
	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: claudeMock}); err != nil {
		t.Fatalf("claude Start: %v", err)
	}
	if err := cl.PromptMultimodal(ctx, "describe", []core.Attachment{att}); err != nil {
		t.Fatalf("claude PromptMultimodal: %v", err)
	}
	var clOut strings.Builder
	for ev := range cl.Events() {
		if ev.Type == core.EventTextDelta {
			clOut.WriteString(ev.Text)
		}
		if ev.Type == core.EventTurnDone {
			break
		}
	}
	if clOut.String() != "claude:image,text:image/png" {
		t.Fatalf("unexpected claude multimodal wire result: %q", clOut.String())
	}
}

func TestAgyAdapterAskQuestionDrawerFlow(t *testing.T) {
	mock := writeMockScript(t, "mock-agy-question", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

prompt_num = 0
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "agy-q-sess"}})
    elif m == "session/prompt":
        prompt_num += 1
        if prompt_num == 1:
            send({"jsonrpc": "2.0", "method": "session/update", "params": {
                "sessionId": "agy-q-sess",
                "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "Here are two options."}}
            }})
            send({"jsonrpc": "2.0", "method": "session/update", "params": {
                "sessionId": "agy-q-sess",
                "update": {"sessionUpdate": "tool_call", "toolCallId": "call_q1", "title": "Run ask_question", "kind": "other", "status": "in_progress"}
            }})
            send({"jsonrpc": "2.0", "method": "session/update", "params": {
                "sessionId": "agy-q-sess",
                "update": {"sessionUpdate": "tool_call_update", "toolCallId": "call_q1", "title": "Run ask_question", "kind": "other", "status": "pending"}
            }})
            send({"jsonrpc": "2.0", "method": "session/update", "params": {
                "sessionId": "agy-q-sess",
                "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "\nWhich app header style do you prefer?\n- [1] (Recommended) ◈ DXH — purple hub icon\n- [2] [◈ DXH] — solid badge chip"}}
            }})
            send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
        else:
            blocks = msg["params"]["prompt"]
            reply = blocks[0]["text"]
            send({"jsonrpc": "2.0", "method": "session/update", "params": {
                "sessionId": "agy-q-sess",
                "update": {"sessionUpdate": "tool_call_update", "toolCallId": "call_q1", "title": "Run ask_question", "kind": "other", "status": "in_progress"}
            }})
            send({"jsonrpc": "2.0", "method": "session/update", "params": {
                "sessionId": "agy-q-sess",
                "update": {"sessionUpdate": "tool_call_update", "toolCallId": "call_q1", "title": "Run ask_question", "kind": "other", "status": "completed"}
            }})
            send({"jsonrpc": "2.0", "method": "session/update", "params": {
                "sessionId": "agy-q-sess",
                "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "applied:" + reply}}
            }})
            send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	a := NewAgyAdapter()
	defer a.Close()
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := a.Prompt(ctx, "improve header"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var beforeAnswer strings.Builder
	var afterAnswer strings.Builder
	var gotReq *core.InputRequest
	answered := false
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for agy ask_question flow (gotReq=%v answered=%v)", gotReq != nil, answered)
		case ev := <-a.Events():
			switch ev.Type {
			case core.EventTextDelta:
				if answered {
					afterAnswer.WriteString(ev.Text)
				} else {
					beforeAnswer.WriteString(ev.Text)
				}
			case core.EventInputRequest:
				gotReq = ev.InputReq
				if gotReq.Kind != core.InputKindQuestion || len(gotReq.Questions) != 1 || len(gotReq.Questions[0].Options) != 2 {
					t.Fatalf("unexpected InputRequest: %+v", gotReq)
				}
				if gotReq.Questions[0].Question != "Which app header style do you prefer?" {
					t.Fatalf("unexpected question text: %q", gotReq.Questions[0].Question)
				}
				answered = true
				choice := gotReq.Questions[0].Options[0]
				if err := a.Respond(ctx, core.InputDecision{
					RequestID: gotReq.ID,
					Action:    "answer",
					OptionID:  choice.ID,
					Text:      choice.Label,
					Answers:   map[string]string{gotReq.Questions[0].ID: choice.Label},
				}); err != nil {
					t.Fatalf("Respond: %v", err)
				}
			case core.EventTurnDone:
				if !answered {
					t.Fatalf("received EventTurnDone before question was answered")
				}
				if strings.Contains(beforeAnswer.String(), "- [1]") {
					t.Fatalf("expected raw bullet dump suppressed from chat prose, got: %q", beforeAnswer.String())
				}
				if beforeAnswer.String() != "Here are two options." {
					t.Fatalf("expected intro prose intact, got: %q", beforeAnswer.String())
				}
				want := "applied:(Recommended) ◈ DXH — purple hub icon"
				if afterAnswer.String() != want {
					t.Fatalf("got follow-up %q, want %q", afterAnswer.String(), want)
				}
				return
			}
		}
	}
}

func TestParseAgyQuestionTextMultiQuestion(t *testing.T) {
	raw := "\nHow should it collapse?\n- [1] Smooth details\n  with hysteresis\n- [2] Single row\n\nWhich pages? (select all that apply)\n- [1] Reports\n- [2] Models\n"
	qs := parseAgyQuestionText(raw)
	if len(qs) != 2 {
		t.Fatalf("expected 2 questions, got %d: %+v", len(qs), qs)
	}
	if qs[0].Options[0].Label != "Smooth details with hysteresis" {
		t.Fatalf("expected continuation line joined, got %q", qs[0].Options[0].Label)
	}
	if !qs[1].MultiSelect || len(qs[1].Options) != 2 {
		t.Fatalf("expected second question multi-select with 2 options, got %+v", qs[1])
	}
}

func TestAgyAdapterResumeIgnoresReplayedUpdates(t *testing.T) {
	mock := writeMockScript(t, "mock-agy-resume", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/resume":
        send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32601, "message": "use load"}})
    elif m == "session/load":
        # Replay historical ask_question pending + old text during load — must be ignored!
        send({"jsonrpc": "2.0", "method": "session/update", "params": {
            "sessionId": "agy-old",
            "update": {"sessionUpdate": "tool_call_update", "toolCallId": "old_q", "title": "Run ask_question", "kind": "other", "status": "pending"}
        }})
        send({"jsonrpc": "2.0", "method": "session/update", "params": {
            "sessionId": "agy-old",
            "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "replayed old text"}}
        }})
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "agy-old"}})
    elif m == "session/prompt":
        send({"jsonrpc": "2.0", "method": "session/update", "params": {
            "sessionId": "agy-old",
            "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "fresh reply"}}
        }})
        send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	a := NewAgyAdapter()
	defer a.Close()
	if err := a.Resume(ctx, "agy-old", StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if err := a.Prompt(ctx, "next question"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var gotText strings.Builder
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for resumed agy prompt")
		case ev := <-a.Events():
			if ev.Type == core.EventInputRequest {
				t.Fatalf("replayed historical ask_question must not open question drawer: %+v", ev.InputReq)
			}
			if ev.Type == core.EventTextDelta {
				gotText.WriteString(ev.Text)
			}
			if ev.Type == core.EventTurnDone {
				if gotText.String() != "fresh reply" {
					t.Fatalf("got %q, want %q", gotText.String(), "fresh reply")
				}
				return
			}
		}
	}
}

func TestAgyAdapterReportsEmptyAndCancelledTurns(t *testing.T) {
	mock := writeMockScript(t, "mock-agy-empty", `
import sys, json
def send(obj):
    print(json.dumps(obj), flush=True)
turn = 0
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "agy-empty"}})
    elif m == "session/prompt":
        turn += 1
        if turn == 1:
            # Whitespace-only chunk followed by end_turn -> must emit empty-response note.
            send({"jsonrpc": "2.0", "method": "session/update", "params": {
                "sessionId": "agy-empty",
                "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "\n\n"}}
            }})
            send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
        else:
            send({"jsonrpc": "2.0", "method": "session/update", "params": {
                "sessionId": "agy-empty",
                "update": {"sessionUpdate": "tool_call", "toolCallId": "read-1", "kind": "read", "status": "completed"}
            }})
            send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "cancelled"}})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	a := NewAgyAdapter()
	defer a.Close()
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	waitNote := func(prompt string) string {
		if err := a.Prompt(ctx, prompt); err != nil {
			t.Fatalf("Prompt(%q): %v", prompt, err)
		}
		var note string
		for {
			select {
			case <-ctx.Done():
				t.Fatalf("timeout waiting for turn %q", prompt)
			case ev := <-a.Events():
				if ev.Type == core.EventSystemNote {
					note = ev.Text
				}
				if ev.Type == core.EventTurnDone {
					if ev.Text != "" {
						return ev.Text
					}
					return note
				}
			}
		}
	}

	if got := waitNote("empty"); !strings.Contains(got, "no response (end_turn)") {
		t.Fatalf("expected empty-response note, got %q", got)
	}
	if got := waitNote("cancelled"); !strings.Contains(got, "cancelled before responding") {
		t.Fatalf("expected cancelled note, got %q", got)
	}
}

func TestRunBtwAcrossAllHarnesses(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tmpDir := t.TempDir()

	// 1. Agy: verifies --output-format json --disable-slash-commands --effort low --print <prompt>
	// AND verifies temporary conversation_id is immediately cleaned via `conversations clean -y <id>`.
	cleanLog := filepath.Join(tmpDir, "agy-clean.log")
	agyMock := writeMockScript(t, "mock-agy-btw", fmt.Sprintf(`
import sys, json
args = sys.argv[1:]
if len(args) >= 4 and args[0] == "conversations" and args[1] == "clean":
    with open(%q, "w") as f:
        f.write(" ".join(args))
    sys.exit(0)
assert "--output-format" in args and "json" in args, args
assert "--disable-slash-commands" in args, args
assert "--print" in args, args
idx = args.index("--print")
prompt = args[idx + 1]
print(json.dumps({"conversation_id": "ephem-123", "status": "SUCCESS", "response": "agy-btw:" + prompt}))
`, cleanLog))

	got, err := RunBtw(ctx, BtwOptions{Harness: core.HarnessAgy, Cwd: tmpDir, BinaryPath: agyMock}, "what is 2+2?")
	if err != nil {
		t.Fatalf("RunBtw(agy): %v", err)
	}
	if got != "agy-btw:what is 2+2?" {
		t.Fatalf("unexpected agy btw reply: %q", got)
	}
	cleaned, err := os.ReadFile(cleanLog)
	if err != nil || !strings.Contains(string(cleaned), "conversations clean -y ephem-123") {
		t.Fatalf("expected agy temp conversation cleaned up, got err=%v content=%q", err, string(cleaned))
	}

	// 2. Claude: verifies -p --no-session-persistence --tools "" --output-format text.
	claudeMock := writeMockScript(t, "mock-claude-btw", `
import sys
args = sys.argv[1:]
assert "-p" in args and "--no-session-persistence" in args, args
assert "--tools" in args and "" in args, args
print("claude-btw:" + args[-1])
`)
	got, err = RunBtw(ctx, BtwOptions{Harness: core.HarnessClaude, Cwd: tmpDir, BinaryPath: claudeMock}, "quick q")
	if err != nil {
		t.Fatalf("RunBtw(claude): %v", err)
	}
	if got != "claude-btw:quick q" {
		t.Fatalf("unexpected claude btw reply: %q", got)
	}

	// 3. Codex: verifies exec --ephemeral -s read-only -o <path>.
	codexMock := writeMockScript(t, "mock-codex-btw", `
import sys
args = sys.argv[1:]
assert args[0] == "exec" and "--ephemeral" in args and "-o" in args, args
out_path = args[args.index("-o") + 1]
with open(out_path, "w") as f:
    f.write("codex-btw:" + args[-1])
`)
	got, err = RunBtw(ctx, BtwOptions{Harness: core.HarnessCodex, Cwd: tmpDir, BinaryPath: codexMock}, "codex q")
	if err != nil {
		t.Fatalf("RunBtw(codex): %v", err)
	}
	if got != "codex-btw:codex q" {
		t.Fatalf("unexpected codex btw reply: %q", got)
	}

	// 4. Agy model+effort conflict regression:
	//    - Suffixed model (gemini-4-neon-xhigh) strips effort suffix -> --model gemini-4-neon --effort low
	//    - Non-effort model (gemini-pro-orchestrator) omits --effort completely
	agyStrictMock := writeMockScript(t, "mock-agy-btw-strict", `
import sys, json
args = sys.argv[1:]
if len(args) >= 4 and args[0] == "conversations" and args[1] == "clean":
    sys.exit(0)
model = args[args.index("--model") + 1] if "--model" in args else ""
effort = args[args.index("--effort") + 1] if "--effort" in args else ""
if model.endswith(("-xhigh", "-high", "-medium", "-low")) and effort:
    sys.stderr.write(f"invalid model selection (--model {model!r} --effort {effort!r}): conflicts")
    sys.exit(1)
if model == "gemini-pro-orchestrator" and effort:
    sys.stderr.write("--effort is not supported for model gemini-pro-orchestrator")
    sys.exit(1)
print(json.dumps({"conversation_id": "ephem-strict", "status": "SUCCESS", "response": f"{model}|{effort}"}))
`)
	got, err = RunBtw(ctx, BtwOptions{Harness: core.HarnessAgy, Cwd: tmpDir, Model: "gemini-4-neon-xhigh", BinaryPath: agyStrictMock}, "check ram")
	if err != nil {
		t.Fatalf("RunBtw(agy gemini-4-neon-xhigh): %v", err)
	}
	if got != "gemini-4-neon|low" {
		t.Fatalf("expected stripped base model + low effort, got %q", got)
	}

	got, err = RunBtw(ctx, BtwOptions{Harness: core.HarnessAgy, Cwd: tmpDir, Model: "gemini-pro-orchestrator", BinaryPath: agyStrictMock}, "check ram")
	if err != nil {
		t.Fatalf("RunBtw(agy gemini-pro-orchestrator): %v", err)
	}
	if got != "gemini-pro-orchestrator|" {
		t.Fatalf("expected orchestrator without --effort, got %q", got)
	}

	// 5. Leading-dash prompts are protected from CLI flag parsing across all harnesses.
	claudeDashMock := writeMockScript(t, "mock-claude-dash", `
import sys
args = sys.argv[1:]
assert "--" in args and args[args.index("--") + 1] == "--version", args
print("dash-ok")
`)
	if got, err := RunBtw(ctx, BtwOptions{Harness: core.HarnessClaude, Cwd: tmpDir, BinaryPath: claudeDashMock}, "--version"); err != nil || got != "dash-ok" {
		t.Fatalf("claude dash prompt failed: got=%q err=%v", got, err)
	}
	codexDashMock := writeMockScript(t, "mock-codex-dash", `
import sys
args = sys.argv[1:]
assert "--" in args and args[args.index("--") + 1] == "--help", args
with open(args[args.index("-o") + 1], "w") as f:
    f.write("codex-dash-ok")
`)
	if got, err := RunBtw(ctx, BtwOptions{Harness: core.HarnessCodex, Cwd: tmpDir, BinaryPath: codexDashMock}, "--help"); err != nil || got != "codex-dash-ok" {
		t.Fatalf("codex dash prompt failed: got=%q err=%v", got, err)
	}
	agyDashMock := writeMockScript(t, "mock-agy-dash", `
import sys, json
args = sys.argv[1:]
assert "--print=--help" in args, args
print(json.dumps({"status": "SUCCESS", "response": "agy-dash-ok"}))
`)
	if got, err := RunBtw(ctx, BtwOptions{Harness: core.HarnessAgy, Cwd: tmpDir, BinaryPath: agyDashMock}, "--help"); err != nil || got != "agy-dash-ok" {
		t.Fatalf("agy dash prompt failed: got=%q err=%v", got, err)
	}
}

func TestReadLineLimitedSkipsOversizedLine(t *testing.T) {
	input := strings.Repeat("a", 128) + "\n" + "ok\n"
	br := bufio.NewReaderSize(strings.NewReader(input), 16)
	line, trunc, err := readLineLimited(br, 64)
	if err != nil || !trunc || len(line) != 0 {
		t.Fatalf("expected oversized line truncated without error, got len=%d trunc=%v err=%v", len(line), trunc, err)
	}
	line, trunc, err = readLineLimited(br, 64)
	if err != nil || trunc || string(line) != "ok\n" {
		t.Fatalf("expected following line intact, got %q trunc=%v err=%v", string(line), trunc, err)
	}
}

func TestClaudeUnexpectedExitSurfacesStderr(t *testing.T) {
	mock := writeMockScript(t, "mock_claude_crash.py", `
import sys
line = sys.stdin.readline()
sys.stderr.write("Error: invalid API key or expired login\n")
sys.stderr.flush()
sys.exit(1)
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c := NewClaudeAdapter()
	defer c.Close()
	if _, err := c.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := c.Prompt(ctx, "hello"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var gotErr, gotDoneErr string
	for ev := range c.Events() {
		if ev.Type == core.EventError {
			gotErr = ev.Error
		}
		if ev.Type == core.EventTurnDone {
			gotDoneErr = ev.Error
		}
	}
	if !strings.Contains(gotErr, "invalid API key") || !strings.Contains(gotDoneErr, "invalid API key") {
		t.Fatalf("expected Claude mid-turn crash stderr surfaced in EventError and EventTurnDone, got err=%q done=%q", gotErr, gotDoneErr)
	}
}

func TestAdapterPermissionArgsAndParams(t *testing.T) {
	// Agy launch args
	if got := strings.Join(agyLaunchArgs(core.ProviderPermissions{Harness: core.HarnessAgy}), " "); got != "acp --stdio" {
		t.Fatalf("unexpected default agy args: %q", got)
	}
	if got := strings.Join(agyLaunchArgs(core.ProviderPermissions{Harness: core.HarnessAgy, NativeMode: "bypass", Sandbox: "sandbox"}), " "); got != "acp --stdio --dangerously-skip-permissions --sandbox" {
		t.Fatalf("unexpected custom agy args: %q", got)
	}

	// Codex thread/start & thread/resume params
	ap, sb := codexPermissionParams(core.ProviderPermissions{Harness: core.HarnessCodex})
	if ap != "on-request" || sb != "workspace-write" {
		t.Fatalf("unexpected default codex params: approval=%q sandbox=%q", ap, sb)
	}
	ap, sb = codexPermissionParams(core.ProviderPermissions{Harness: core.HarnessCodex, NativeMode: "never", Sandbox: "read-only"})
	if ap != "never" || sb != "read-only" {
		t.Fatalf("unexpected custom codex params: approval=%q sandbox=%q", ap, sb)
	}

	// Claude launch args
	clDef := strings.Join(claudeLaunchArgs(StartOptions{}, "sid-1", false), " ")
	if strings.Contains(clDef, "--permission-mode") {
		t.Fatalf("expected default claude args to omit --permission-mode, got %q", clDef)
	}
	clPlan := strings.Join(claudeLaunchArgs(StartOptions{
		Permissions: core.ProviderPermissions{Harness: core.HarnessClaude, NativeMode: "plan"},
	}, "sid-1", false), " ")
	if !strings.Contains(clPlan, "--permission-mode plan") {
		t.Fatalf("expected claude plan mode flag, got %q", clPlan)
	}
	clBypass := strings.Join(claudeLaunchArgs(StartOptions{
		Permissions: core.ProviderPermissions{Harness: core.HarnessClaude, NativeMode: "bypassPermissions"},
	}, "sid-1", false), " ")
	if !strings.Contains(clBypass, "--permission-mode bypassPermissions --allow-dangerously-skip-permissions") {
		t.Fatalf("expected claude bypassPermissions + allow-dangerously-skip-permissions, got %q", clBypass)
	}
	// An instruction to append goes to claude's system prompt, on a fresh start and a resume.
	for _, resume := range []bool{false, true} {
		args := claudeLaunchArgs(StartOptions{AppendSystemPrompt: "run long work in the background"}, "sid-1", resume)
		if n := len(args); n < 2 || args[n-2] != "--append-system-prompt" || args[n-1] != "run long work in the background" {
			t.Fatalf("resume=%v: expected the instruction appended, got %q", resume, args)
		}
	}
	if strings.Contains(clDef, "--append-system-prompt") {
		t.Fatalf("with nothing to append, claude's args shouldn't carry the flag: %q", clDef)
	}
}

func TestEventBusNeverDropsTurnDoneUnderDeltaBurst(t *testing.T) {
	eb := newEventBus(core.HarnessAgy)
	defer eb.Close()

	// Blast >eventBusCoalesceAt text deltas before any reader starts consuming.
	const nDeltas = 3000
	for i := 0; i < nDeltas; i++ {
		eb.Emit(core.Event{Type: core.EventTextDelta, Text: "a"})
	}
	eb.EmitMany(
		core.Event{Type: core.EventTurnDone},
		core.Event{Type: core.EventStateChanged, State: core.StateIdle},
	)
	eb.Finish()

	var textLen int
	var tail []core.EventType
	var idleAfterDone bool
	sawDone := false
	for ev := range eb.Events() {
		switch ev.Type {
		case core.EventTextDelta:
			textLen += len(ev.Text)
		case core.EventTurnDone:
			sawDone = true
			tail = append(tail, ev.Type)
		case core.EventStateChanged:
			if sawDone && ev.State == core.StateIdle {
				idleAfterDone = true
			}
			tail = append(tail, ev.Type)
		}
	}
	if textLen != nDeltas {
		t.Fatalf("expected all %d delta bytes preserved, got %d", nDeltas, textLen)
	}
	if !sawDone || !idleAfterDone {
		t.Fatalf("expected EventTurnDone followed by StateIdle, got sawDone=%v idleAfterDone=%v tail=%v", sawDone, idleAfterDone, tail)
	}
}

func TestEventBusCloseDoesNotDeadlockWithNoReader(t *testing.T) {
	eb := newEventBus(core.HarnessAgy)
	for i := 0; i < 1000; i++ {
		eb.Emit(core.Event{Type: core.EventTextDelta, Text: "x"})
	}
	done := make(chan struct{})
	go func() {
		eb.Close()
		for range eb.Events() {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("eventBus.Close() deadlocked or failed to close output channel")
	}
}

func TestAgyPromptAndCancelFailFastWhenSubprocessDead(t *testing.T) {
	mock := writeMockScript(t, "mock_agy_exit_after_start.py", `
import sys, json

for raw in sys.stdin:
    msg = json.loads(raw)
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":1}}), flush=True)
    elif method == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"sessionId":"agy-dead-1"}}), flush=True)
        sys.exit(0)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	a := NewAgyAdapter()
	defer a.Close()
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Wait for the mock subprocess to exit and peer readLoop to observe EOF.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !a.peer.IsClosed() {
		time.Sleep(10 * time.Millisecond)
	}
	if !a.peer.IsClosed() {
		t.Fatal("expected rpcPeer to report IsClosed() after subprocess exit")
	}
	if err := a.Prompt(ctx, "hello dead"); err == nil {
		t.Fatal("expected synchronous error from Prompt on dead agy subprocess, got nil")
	}
	if err := a.Cancel(ctx); err == nil {
		t.Fatal("expected synchronous error from Cancel on dead agy subprocess, got nil")
	}
}

func TestRPCPeerStartCallAfterEOFSweepFailsFast(t *testing.T) {
	pr, pw := io.Pipe()
	// Writer that accepts writes even after reader EOF to expose any post-sweep window.
	_, wOut := io.Pipe()
	defer wOut.Close()

	inOnExit := make(chan struct{})
	releaseOnExit := make(chan struct{})
	peer := newRPCPeer(pr, io.Discard, nil, nil, nil, func(error) {
		close(inOnExit)
		<-releaseOnExit
	})

	// Close read side so readLoop hits EOF, sweeps pending, and enters onExit BEFORE close(p.done).
	_ = pw.Close()
	<-inOnExit

	if !peer.IsClosed() {
		close(releaseOnExit)
		t.Fatal("expected IsClosed() == true immediately after EOF sweep while onExit is running")
	}
	if _, _, err := peer.StartCall(context.Background(), "session/prompt", map[string]any{}); err == nil {
		close(releaseOnExit)
		t.Fatal("expected StartCall to fail fast after EOF sweep while onExit is running")
	}
	close(releaseOnExit)
	<-peer.done
}

func TestCodexStaleGenerationOnExitDoesNotFinishBus(t *testing.T) {
	c := NewCodexAdapter()
	defer c.Close()

	// Simulate attempt 1 starting and being replaced by attempt 2 (proxy -> standalone fallback).
	c.mu.Lock()
	c.launchGen = 1
	gen1 := c.launchGen
	c.cmd = &exec.Cmd{}
	c.launchGen = 2
	c.mu.Unlock()

	// Delayed onExit from generation 1 must NOT finish the active event bus or emit an error.
	c.onExitGen(gen1, io.ErrUnexpectedEOF)

	c.emit(core.Event{Type: core.EventTextDelta, Text: "still alive"})
	select {
	case ev, ok := <-c.Events():
		if !ok {
			t.Fatal("stale generation onExit closed active eventBus")
		}
		if ev.Type != core.EventTextDelta || ev.Text != "still alive" {
			t.Fatalf("unexpected event after stale exit: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event on active bus")
	}
}

func TestAgyCloseDuringPromptDoesNotEmitError(t *testing.T) {
	mock := writeMockScript(t, "mock_agy_hang_prompt.py", `
import sys, json, time

for raw in sys.stdin:
    msg = json.loads(raw)
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        print(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":1}}), flush=True)
    elif method == "session/new":
        print(json.dumps({"jsonrpc":"2.0","id":mid,"result":{"sessionId":"agy-hang-1"}}), flush=True)
    elif method == "session/prompt":
        time.sleep(10)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	a := NewAgyAdapter()
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := a.Prompt(ctx, "hang forever"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	// Drain initial ready/idle/running events.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		select {
		case ev := <-a.Events():
			if ev.Type == core.EventStateChanged && ev.State == core.StateRunning {
				goto running
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
running:
	_ = a.Close()
	for ev := range a.Events() {
		if ev.Type == core.EventError || (ev.Type == core.EventStateChanged && ev.State == core.StateError) {
			t.Fatalf("expected no error event during intentional Close, got %+v", ev)
		}
	}
}

func TestAgySteerPromptSupersedesPriorTurnWithoutCancel(t *testing.T) {
	mock := writeMockScript(t, "mock_agy_steer.py", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

first_prompt_id = None
for raw in sys.stdin:
    msg = json.loads(raw)
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        send({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":1}})
    elif method == "session/new":
        send({"jsonrpc":"2.0","id":mid,"result":{"sessionId":"agy-steer-1"}})
    elif method == "session/cancel":
        send({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-steer-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"UNEXPECTED_CANCEL"}}}})
    elif method == "session/prompt":
        txt = msg["params"]["prompt"][0]["text"]
        if first_prompt_id is None:
            first_prompt_id = mid
            # Simulate parent waiting on running subagents: leave first prompt open.
            send({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-steer-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"waiting-on-subs"}}}})
        else:
            # Mirror real agy acp: resolve prior prompt with end_turn immediately, then answer new prompt.
            send({"jsonrpc":"2.0","id":first_prompt_id,"result":{"stopReason":"end_turn"}})
            send({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-steer-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"steered:" + txt}}}})
            send({"jsonrpc":"2.0","id":mid,"result":{"stopReason":"end_turn"}})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	a := NewAgyAdapter()
	defer a.Close()
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := a.Prompt(ctx, "launch subagents"); err != nil {
		t.Fatalf("Prompt 1: %v", err)
	}

	// Wait until first turn streams initial text.
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for first turn output")
		case ev := <-a.Events():
			if ev.Type == core.EventTextDelta && strings.Contains(ev.Text, "waiting-on-subs") {
				goto steerNow
			}
		}
	}
steerNow:
	if err := a.SteerPrompt(ctx, "status?", nil); err != nil {
		t.Fatalf("SteerPrompt: %v", err)
	}

	var got strings.Builder
	turnDoneCount := 0
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for steered reply, got=%q turnDone=%d", got.String(), turnDoneCount)
		case ev := <-a.Events():
			switch ev.Type {
			case core.EventTextDelta:
				got.WriteString(ev.Text)
			case core.EventTurnDone:
				turnDoneCount++
				if !strings.Contains(got.String(), "steered:status?") {
					t.Fatalf("premature EventTurnDone before steered reply arrived (got=%q)", got.String())
				}
				if strings.Contains(got.String(), "UNEXPECTED_CANCEL") {
					t.Fatalf("session/cancel must not be sent during SteerPrompt")
				}
				return
			}
		}
	}
}

func TestAgyStartWithXHighDoesNotLeakStaleHighEffort(t *testing.T) {
	mock := writeMockScript(t, "mock_agy_xhigh.py", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

seen_set_model = None
seen_thought = None
for raw in sys.stdin:
    msg = json.loads(raw)
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        send({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":1}})
    elif method == "session/new":
        send({"jsonrpc":"2.0","id":mid,"result":{
            "sessionId": "agy-xh-1",
            "models": {"currentModelId": "gemini-4-neon-high"},
            "configOptions": [{"id": "thought_level", "currentValue": "high"}]
        }})
    elif method == "session/set_model":
        seen_set_model = msg["params"].get("modelId")
        send({"jsonrpc":"2.0","id":mid,"result":{}})
    elif method == "session/set_config_option":
        if msg["params"].get("configId") == "thought_level":
            seen_thought = msg["params"].get("value")
        send({"jsonrpc":"2.0","id":mid,"result":{}})
    elif method == "session/prompt":
        send({"jsonrpc":"2.0","method":"session/update","params":{
            "sessionId": "agy-xh-1",
            "update": {"sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": f"{seen_set_model}|{seen_thought}"}}
        }})
        send({"jsonrpc":"2.0","id":mid,"result":{"stopReason":"end_turn"}})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	a := NewAgyAdapter()
	defer a.Close()
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock, Model: "gemini-4-neon-xhigh"}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// First event must be EventSessionReady with Model="gemini-4-neon-xhigh" and Effort="" (not stale "high").
	select {
	case ev := <-a.Events():
		if ev.Type != core.EventSessionReady {
			t.Fatalf("expected EventSessionReady, got %+v", ev)
		}
		if ev.Model != "gemini-4-neon-xhigh" || ev.Effort != "" {
			t.Fatalf("expected (gemini-4-neon-xhigh, \"\"), got (%q, %q)", ev.Model, ev.Effort)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for EventSessionReady")
	}

	if err := a.Prompt(ctx, "check"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var text strings.Builder
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for reply, got %q", text.String())
		case ev := <-a.Events():
			if ev.Type == core.EventTextDelta {
				text.WriteString(ev.Text)
			} else if ev.Type == core.EventTurnDone {
				if text.String() != "gemini-4-neon-xhigh|xhigh" {
					t.Fatalf("expected agy to receive set_model=gemini-4-neon-xhigh and thought_level=xhigh, got %q", text.String())
				}
				return
			}
		}
	}
}

func TestClaudeRespondOutsideTurnAndCloseDoesNotDeadlock(t *testing.T) {
	// 1. Background subagent permission response after main turn ended must emit StateIdle, not StateRunning.
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { _, _ = io.Copy(io.Discard, pr) }()

	cl := NewClaudeAdapter()
	cl.mu.Lock()
	cl.stdin = pw
	cl.mu.Unlock()
	cl.inTurn.Store(false)
	cl.ctrlMu.Lock()
	cl.pending["bg-req-1"] = claudePendingControl{requestID: "bg-req-1", toolName: "Bash"}
	cl.ctrlMu.Unlock()

	if err := cl.Respond(context.Background(), core.InputDecision{RequestID: "bg-req-1", Action: "allow_once"}); err != nil {
		t.Fatalf("Respond: %v", err)
	}
	select {
	case ev := <-cl.Events():
		if ev.Type != core.EventStateChanged || ev.State != core.StateIdle {
			t.Fatalf("expected StateIdle for permission response outside active turn, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for state event")
	}
	_ = cl.Close()

	// 2. Close() must not deadlock when a writer is blocked on a full stdin pipe while holding writeMu.
	rBlocked, wBlocked := io.Pipe()
	defer rBlocked.Close()
	cl2 := NewClaudeAdapter()
	cl2.mu.Lock()
	cl2.stdin = wBlocked
	cl2.mu.Unlock()

	writeStarted := make(chan struct{})
	writeDone := make(chan error, 1)
	go func() {
		close(writeStarted)
		writeDone <- cl2.writeJSON(map[string]any{"type": "user", "message": "blocks on unbuffered pipe"})
	}()
	<-writeStarted
	time.Sleep(25 * time.Millisecond)

	closeDone := make(chan struct{})
	go func() {
		_ = cl2.Close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(time.Second):
		t.Fatal("ClaudeAdapter.Close deadlocked while stdin.Write held writeMu")
	}
	select {
	case err := <-writeDone:
		if err == nil {
			t.Fatal("expected blocked writeJSON to fail after Close closed stdin")
		}
	case <-time.After(time.Second):
		t.Fatal("blocked writeJSON did not unblock after Close")
	}
}

func TestCodexFastTurnCompleteAndProxyFallbackExit(t *testing.T) {
	// 1. Proxy fast-exit while fallbackAllowed==true must NOT finish the eventBus.
	c := NewCodexAdapter()
	defer c.Close()
	c.mu.Lock()
	c.launchGen = 1
	c.cmd = &exec.Cmd{}
	c.fallbackAllowed = true
	c.mu.Unlock()

	c.onExitGen(1, io.EOF)

	c.emit(core.Event{Type: core.EventTextDelta, Text: "bus-still-open"})
	select {
	case ev, ok := <-c.Events():
		if !ok || ev.Text != "bus-still-open" {
			t.Fatalf("expected eventBus to remain open during proxy fallback, got ok=%v ev=%+v", ok, ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out reading from eventBus after proxy fast-exit")
	}

	// 2. turn/completed arriving before turn/start response returns must not leave adapter stuck Running.
	mock := writeMockScript(t, "mock_codex_fast_complete.py", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for raw in sys.stdin:
    msg = json.loads(raw)
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        send({"jsonrpc":"2.0","id":mid,"result":{"userAgent":"codex-mock"}})
    elif method == "thread/start":
        send({"jsonrpc":"2.0","id":mid,"result":{"thread":{"id":"thr-fast"}}})
    elif method == "turn/start":
        # Emit turn/completed BEFORE replying to turn/start to force the fast-fail race.
        send({"jsonrpc":"2.0","method":"turn/completed","params":{
            "threadId":"thr-fast",
            "turn":{"id":"turn-fast-1","status":"failed","error":{"message":"usage limit"}}
        }})
        send({"jsonrpc":"2.0","id":mid,"result":{"turn":{"id":"turn-fast-1"}}})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c2 := NewCodexAdapter()
	defer c2.Close()
	if _, err := c2.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := c2.Prompt(ctx, "fast fail"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	// Wait for TurnDone, then drain briefly to verify no trailing StateRunning arrives and activeTurnID is empty.
	sawDone := false
	lastState := core.TaskState("")
	doneTimer := time.NewTimer(3 * time.Second)
	defer doneTimer.Stop()
	var settle <-chan time.Time
	for {
		select {
		case ev := <-c2.Events():
			if ev.Type == core.EventTurnDone {
				sawDone = true
				settle = time.After(150 * time.Millisecond)
			}
			if ev.Type == core.EventStateChanged {
				lastState = ev.State
			}
		case <-settle:
			if lastState == core.StateRunning {
				t.Fatalf("fast-completed turn left adapter stuck in StateRunning")
			}
			c2.mu.Lock()
			tid := c2.activeTurnID
			c2.mu.Unlock()
			if tid != "" {
				t.Fatalf("expected activeTurnID cleared after fast complete, got %q", tid)
			}
			return
		case <-doneTimer.C:
			if !sawDone {
				t.Fatal("expected EventTurnDone")
			}
			return
		}
	}
}

func TestAgyPermissionAskQuestionSendsValidOptionAndAnswer(t *testing.T) {
	mock := writeMockScript(t, "mock_agy_perm_question.py", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for raw in sys.stdin:
    msg = json.loads(raw)
    mid = msg.get("id")
    method = msg.get("method")
    if method == "initialize":
        send({"jsonrpc":"2.0","id":mid,"result":{"protocolVersion":1}})
    elif method == "session/new":
        send({"jsonrpc":"2.0","id":mid,"result":{"sessionId":"agy-pq-1"}})
    elif method == "session/prompt":
        txt = msg["params"]["prompt"][0]["text"]
        if txt == "start":
            send({"jsonrpc":"2.0","id":"pq-1","method":"session/request_permission","params":{
                "sessionId":"agy-pq-1",
                "toolCall":{
                    "toolCallId":"tc-q1",
                    "title":"ask_question",
                    "kind":"ask_question",
                    "rawInput":{"questions":[{"question":"Pick db?","options":["Postgres","SQLite"]}]}
                },
                "options":[
                    {"optionId":"acp-allow-once","name":"Allow once","kind":"allow_once"},
                    {"optionId":"acp-deny","name":"Deny","kind":"reject_once"}
                ]
            }})
            perm_reply = json.loads(sys.stdin.readline())
            chosen_opt = perm_reply["result"]["outcome"]["optionId"]
            # Also read the follow-up answer prompt.
            ans_msg = json.loads(sys.stdin.readline())
            ans_txt = ans_msg["params"]["prompt"][0]["text"]
            send({"jsonrpc":"2.0","id":mid,"result":{"stopReason":"end_turn"}})
            send({"jsonrpc":"2.0","method":"session/update","params":{
                "sessionId":"agy-pq-1",
                "update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":f"opt={chosen_opt}|ans={ans_txt}"}}
            }})
            send({"jsonrpc":"2.0","id":ans_msg["id"],"result":{"stopReason":"end_turn"}})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	a := NewAgyAdapter()
	defer a.Close()
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := a.Prompt(ctx, "start"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var got strings.Builder
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for agy permission question flow, got=%q", got.String())
		case ev := <-a.Events():
			switch ev.Type {
			case core.EventInputRequest:
				if err := a.Respond(ctx, core.InputDecision{
					RequestID: ev.InputReq.ID,
					Action:    "answer",
					Text:      "SQLite",
				}); err != nil {
					t.Fatalf("Respond: %v", err)
				}
			case core.EventTextDelta:
				got.WriteString(ev.Text)
			case core.EventTurnDone:
				if got.String() != "opt=acp-allow-once|ans=SQLite" {
					t.Fatalf("expected valid ACP optionId + answer delivered, got %q", got.String())
				}
				return
			}
		}
	}
}

func TestParseClaudeBgSessionConflictAndForkArgs(t *testing.T) {
	msg := "claude exited: Error: That session is running in the background (700abe16). Run `claude attach 700abe16` to open it, or `claude stop 700abe16` first to resume it here. Add --fork-session to branch off a copy instead."
	bgID, ok := ParseClaudeBgSessionConflict(msg)
	if !ok || bgID != "700abe16" {
		t.Fatalf("expected bgID=700abe16, got (%q, %v)", bgID, ok)
	}
	if _, ok := ParseClaudeBgSessionConflict("running in the background (bad;id)"); ok {
		t.Fatal("expected shell metacharacters in bgID to be rejected")
	}
	if _, ok := ParseClaudeBgSessionConflict("ordinary error"); ok {
		t.Fatal("expected ordinary error not to match")
	}

	args := claudeLaunchArgs(StartOptions{ForkSession: true}, "sess-123", true)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--resume sess-123 --fork-session") {
		t.Fatalf("expected --resume sess-123 --fork-session in claudeLaunchArgs, got %q", joined)
	}
	startArgs := strings.Join(claudeLaunchArgs(StartOptions{ForkSession: true}, "sess-123", false), " ")
	if strings.Contains(startArgs, "--fork-session") {
		t.Fatalf("expected --fork-session omitted on non-resume start, got %q", startArgs)
	}
}

func TestClaudeBackgroundTasksSubagentsAndAutonomousTurn(t *testing.T) {
	// Replays the stream-json sequence real Claude Code emits for a background Bash task and
	// a background subagent, including the turn Claude starts on its own afterwards.
	mock := writeMockScript(t, "mock-claude-bg", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

# Startup init before any turn must NOT be treated as an autonomous turn.
send({"type": "system", "subtype": "init", "session_id": "sess-bg", "model": "claude-opus-5-5"})
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") != "user":
        continue
    send({"type": "system", "subtype": "init", "session_id": "sess-bg", "model": "claude-opus-5-5"})
    send({"type": "assistant", "parent_tool_use_id": None, "message": {"content": [
        {"type": "tool_use", "id": "tu-bash", "name": "Bash", "input": {"command": "sleep 8", "run_in_background": True}},
        {"type": "tool_use", "id": "tu-agent", "name": "Agent", "input": {"description": "Review API", "subagent_type": "reviewer", "run_in_background": True}}]}})
    send({"type": "system", "subtype": "background_tasks_changed", "session_id": "sess-bg", "tasks": [
        {"task_id": "bash1", "task_type": "local_bash", "description": "Sleep 8 seconds"},
        {"task_id": "agent1", "task_type": "local_agent", "description": "Review API", "subagent_type": "reviewer"}]})
    send({"type": "system", "subtype": "task_started", "session_id": "sess-bg", "task_id": "bash1", "tool_use_id": "tu-bash", "task_type": "local_bash"})
    send({"type": "system", "subtype": "task_started", "session_id": "sess-bg", "task_id": "agent1", "tool_use_id": "tu-agent", "task_type": "local_agent"})
    send({"type": "user", "parent_tool_use_id": None, "message": {"content": [
        {"type": "tool_result", "tool_use_id": "tu-bash", "content": "Command running in background with ID: bash1. Output is being written to: /tmp/claude/tasks/bash1.output"},
        {"type": "tool_result", "tool_use_id": "tu-agent", "content": [{"type": "text", "text": "Async agent launched successfully"}]}]}})
    send({"type": "assistant", "parent_tool_use_id": None, "message": {"content": [{"type": "text", "text": "STARTED"}]}})
    send({"type": "result", "subtype": "success", "is_error": False, "session_id": "sess-bg"})
    # --- turn ended; background work continues ---
    send({"type": "assistant", "parent_tool_use_id": "tu-agent", "message": {"content": [
        {"type": "tool_use", "id": "sub-read", "name": "Read", "input": {"file_path": "/repo/api.go"}}]}})
    send({"type": "user", "parent_tool_use_id": "tu-agent", "message": {"content": [
        {"type": "tool_result", "tool_use_id": "sub-read", "content": "package api"}]}})
    check_in = json.loads(next(sys.stdin))
    assert check_in["message"]["content"] == "check in"
    send({"type": "assistant", "parent_tool_use_id": None, "message": {"content": [{"type": "text", "text": "CHECK-IN"}]}})
    send({"type": "result", "subtype": "success", "is_error": False, "session_id": "sess-bg"})
    send({"type": "system", "subtype": "task_notification", "session_id": "sess-bg", "task_id": "bash1", "status": "completed", "description": "Sleep 8 seconds"})
    send({"type": "system", "subtype": "background_tasks_changed", "session_id": "sess-bg", "tasks": []})
    # Claude wakes itself up.
    send({"type": "system", "subtype": "init", "session_id": "sess-bg", "model": "claude-opus-5-5"})
    send({"type": "stream_event", "parent_tool_use_id": None, "event": {"type": "message_start"}})
    send({"type": "stream_event", "parent_tool_use_id": None, "event": {"type": "content_block_delta", "delta": {"type": "text_delta", "text": "FINISHED"}}})
    send({"type": "result", "subtype": "success", "is_error": False, "session_id": "sess-bg"})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cl := NewClaudeAdapter()
	defer cl.Close()
	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Drain the startup init: it must not flip the session to running.
	deadline := time.After(300 * time.Millisecond)
drainStartup:
	for {
		select {
		case ev := <-cl.Events():
			if ev.Type == core.EventStateChanged && ev.State == core.StateRunning {
				t.Fatalf("startup init must not start an autonomous turn")
			}
		case <-deadline:
			break drainStartup
		}
	}

	if err := cl.Prompt(ctx, "kick off background work"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var (
		turnsDone       int
		sawAutonomous   bool
		sawBgSnapshot   bool
		sawSubActivity  bool
		sawEmptyBg      bool
		note            string
		text            strings.Builder
		toolNames       []string
		sessionReadies  int
		sawLogPath      bool
	)
	for turnsDone < 3 {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout; turnsDone=%d text=%q", turnsDone, text.String())
		case ev := <-cl.Events():
			switch ev.Type {
			case core.EventSessionReady:
				sessionReadies++
			case core.EventToolActivity:
				if ev.ToolName != "" {
					toolNames = append(toolNames, ev.ToolName)
				}
			case core.EventTextDelta:
				text.WriteString(ev.Text)
			case core.EventSystemNote:
				note = ev.Text
			case core.EventStateChanged:
				if ev.State == core.StateRunning && turnsDone == 2 {
				sawAutonomous = true
				}
			case core.EventBackground:
				if len(ev.BgTasks) == 1 && len(ev.Subagents) == 1 {
					sawBgSnapshot = true
					if ev.BgTasks[0].LogPath == "/tmp/claude/tasks/bash1.output" {
						sawLogPath = true
					}
					sub := ev.Subagents[0]
					if sub.ID != "agent1" || sub.Role != "Review API" || sub.Type != "reviewer" || sub.Status != "running" {
						t.Fatalf("unexpected subagent %+v", sub)
					}
					if strings.HasPrefix(sub.Activity, "Read") {
						sawSubActivity = true
					}
				}
				if len(ev.BgTasks) == 0 && len(ev.Subagents) == 0 {
					sawEmptyBg = true
				}
			case core.EventTurnDone:
				turnsDone++
				if turnsDone == 1 {
					if err := cl.Prompt(ctx, "check in"); err != nil {
						t.Fatalf("Prompt during background work: %v", err)
					}
				}
			}
		}
	}

	if !sawBgSnapshot || !sawSubActivity || !sawEmptyBg || !sawLogPath {
		t.Fatalf("background snapshots: bg=%v subActivity=%v empty=%v logPath=%v", sawBgSnapshot, sawSubActivity, sawEmptyBg, sawLogPath)
	}
	for _, n := range toolNames {
		if n == "Read" {
			t.Fatalf("subagent tool call leaked into main timeline: %v", toolNames)
		}
	}
	if !sawAutonomous {
		t.Fatalf("expected StateRunning for Claude's self-started turn")
	}
	if note != "Background task finished · Sleep 8 seconds" {
		t.Fatalf("unexpected task notification note %q", note)
	}
	if got := text.String(); got != "STARTEDCHECK-INFINISHED" {
		t.Fatalf("unexpected main text %q", got)
	}
	if sessionReadies > 4 {
		t.Fatalf("expected SessionReady only for init/session changes, got %d", sessionReadies)
	}
	if cl.HasBackgroundWork() {
		t.Fatalf("expected no background work after tasks list emptied")
	}
}

func TestClaudeResumedAgentsAndForegroundSubagents(t *testing.T) {
	// Mirrors a real session: a foreground Agent call inside a turn, then three reviewers
	// resumed via SendMessage (not Agent), plus stray subagent traffic from an unknown parent.
	mock := writeMockScript(t, "mock-claude-resume", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") != "user":
        continue
    send({"type": "system", "subtype": "init", "session_id": "sess-r"})
    # Foreground subagent: lives only inside this turn.
    send({"type": "assistant", "message": {"content": [
        {"type": "tool_use", "id": "tu-fg", "name": "Agent", "input": {"description": "Inline check", "subagent_type": "Explore"}}]}})
    send({"type": "assistant", "parent_tool_use_id": "tu-fg", "message": {"content": [
        {"type": "tool_use", "id": "fg-grep", "name": "Grep", "input": {"pattern": "foo"}}]}})
    send({"type": "user", "parent_tool_use_id": "tu-fg", "message": {"content": [
        {"type": "tool_result", "tool_use_id": "fg-grep", "content": "match"}]}})
    send({"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "tu-fg", "content": "found it"}]}})
    # Resume an existing reviewer via SendMessage.
    send({"type": "assistant", "message": {"content": [
        {"type": "tool_use", "id": "tu-send", "name": "SendMessage", "input": {"to": "a9a9eb2b45fbf5cf3", "summary": "Resume review"}}]}})
    send({"type": "user", "message": {"content": [{"type": "tool_result", "tool_use_id": "tu-send",
        "content": "{\"success\":true,\"message\":\"Resuming agent a9a9eb2\",\"resumedAgentId\":\"a9a9eb2b45fbf5cf3\"}"}]}})
    send({"type": "system", "subtype": "background_tasks_changed", "tasks": [
        {"task_id": "a9a9eb2b45fbf5cf3", "task_type": "local_agent", "description": "Review run lifecycle", "subagent_type": "general-purpose"}]})
    send({"type": "assistant", "message": {"content": [{"type": "text", "text": "resumed"}]}})
    send({"type": "result", "subtype": "success", "is_error": False})
    # Stray traffic from a parent we never saw must not become a phantom subagent.
    send({"type": "assistant", "parent_tool_use_id": "tu-ghost", "message": {"content": [
        {"type": "tool_use", "id": "g1", "name": "Bash", "input": {"command": "ls"}}]}})
    send({"type": "assistant", "parent_tool_use_id": "tu-send", "message": {"content": [
        {"type": "tool_use", "id": "r1", "name": "Read", "input": {"file_path": "/repo/run.go"}}]}})
    send({"type": "system", "subtype": "task_progress", "task_id": "a9a9eb2b45fbf5cf3", "tool_use_id": "tu-send", "last_tool_name": "Read"})
    send({"type": "assistant", "parent_tool_use_id": "tu-send", "message": {"content": [
        {"type": "tool_use", "id": "h1", "name": "SubagentHandback", "input": {"message": "## Findings\nlong report"}}]}})
    send({"type": "system", "subtype": "task_notification", "task_id": "a9a9eb2b45fbf5cf3", "status": "completed", "description": "Review run lifecycle"})
    send({"type": "system", "subtype": "background_tasks_changed", "tasks": []})
    send({"type": "system", "subtype": "init", "session_id": "sess-r"})
    send({"type": "assistant", "message": {"content": [{"type": "text", "text": " done"}]}})
    send({"type": "result", "subtype": "success", "is_error": False})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := NewClaudeAdapter()
	defer cl.Close()
	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := cl.Prompt(ctx, "resume reviewers"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var snaps [][]core.SubagentInfo
	var mainTools []string
	turns := 0
	for turns < 2 {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout after %d turns", turns)
		case ev := <-cl.Events():
			switch ev.Type {
			case core.EventBackground:
				snaps = append(snaps, ev.Subagents)
			case core.EventToolActivity:
				if ev.ToolName != "" {
					mainTools = append(mainTools, ev.ToolName)
				}
			case core.EventTurnDone:
				turns++
			}
		}
	}

	var sawFg, sawResumedRead, sawReporting bool
	for _, subs := range snaps {
		for _, s := range subs {
			if s.Role == "subagent" || s.ID == "tu-ghost" {
				t.Fatalf("phantom subagent in snapshot: %+v", s)
			}
			if s.ID == "tu-fg" && s.Role == "Inline check" && s.Activity == "Grep foo" {
				sawFg = true
			}
			if s.ID == "a9a9eb2b45fbf5cf3" && s.Role == "Review run lifecycle" {
				if s.Activity == "Read /repo/run.go" {
					sawResumedRead = true
				}
				if s.Activity == "reporting back…" {
					sawReporting = true
				}
				if strings.Contains(s.Activity, "Findings") {
					t.Fatalf("handback report leaked into activity: %q", s.Activity)
				}
			}
		}
	}
	if !sawFg || !sawResumedRead || !sawReporting {
		t.Fatalf("fg=%v resumedRead=%v reporting=%v snaps=%+v", sawFg, sawResumedRead, sawReporting, snaps)
	}
	if last := snaps[len(snaps)-1]; len(last) != 0 {
		t.Fatalf("expected no subagents after everything finished, got %+v", last)
	}
	for _, n := range mainTools {
		if n == "Grep" || n == "Read" || n == "Bash" || n == "SubagentHandback" {
			t.Fatalf("subagent tool leaked into main timeline: %v", mainTools)
		}
	}
	if cl.HasBackgroundWork() {
		t.Fatalf("expected no background work at the end")
	}
}

func TestCodexNativeThreadFork(t *testing.T) {
	mock := writeMockScript(t, "mock-codex-fork", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    mid = req.get("id")
    m = req.get("method")
    params = req.get("params") or {}
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"serverInfo": {"name": "mock"}}})
    elif m == "thread/fork":
        tid = params.get("threadId", "")
        if tid == "unsupported":
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32601, "message": "Method not found"}})
        else:
            send({"jsonrpc": "2.0", "id": mid, "result": {
                "thread": {"id": "forked-" + tid, "status": {"type": "idle"}},
                "model": "gpt-5.4",
                "reasoningEffort": "high",
            }})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewCodexAdapter()
	defer ad.Close()
	if err := ad.Resume(ctx, "src-thread-1", StartOptions{BinaryPath: mock, Cwd: t.TempDir(), ForkSession: true}); err != nil {
		t.Fatalf("CodexAdapter.Resume(ForkSession=true): %v", err)
	}
	if got := ad.SessionID(); got != "forked-src-thread-1" {
		t.Fatalf("SessionID() = %q, want forked-src-thread-1", got)
	}
	var readyID string
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timeout waiting for EventSessionReady")
		case ev := <-ad.Events():
			if ev.Type == core.EventSessionReady {
				readyID = ev.SessionID
			}
			if ev.Type == core.EventStateChanged {
				if readyID != "forked-src-thread-1" {
					t.Fatalf("EventSessionReady SessionID = %q, want forked-src-thread-1", readyID)
				}
				goto checkUnsupported
			}
		}
	}

checkUnsupported:
	ad2 := NewCodexAdapter()
	defer ad2.Close()
	err := ad2.Resume(ctx, "unsupported", StartOptions{BinaryPath: mock, Cwd: t.TempDir(), ForkSession: true})
	if !errors.Is(err, ErrForkUnsupported) {
		t.Fatalf("expected ErrForkUnsupported, got %v", err)
	}
}

func TestAgyNativeSessionFork(t *testing.T) {
	mock := writeMockScript(t, "mock-agy-fork", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    req = json.loads(line)
    mid = req.get("id")
    m = req.get("method")
    params = req.get("params") or {}
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/fork":
        sid = params.get("sessionId", "")
        if sid == "unsupported":
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32601, "message": "Method not found"}})
        else:
            send({"jsonrpc": "2.0", "id": mid, "result": {
                "sessionId": "forked-" + sid,
                "models": {"currentModelId": "gemini-4-neon-xhigh"},
            }})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ad := NewAgyAdapter()
	defer ad.Close()
	if err := ad.Resume(ctx, "agy-src-1", StartOptions{BinaryPath: mock, Cwd: t.TempDir(), ForkSession: true}); err != nil {
		t.Fatalf("AgyAdapter.Resume(ForkSession=true): %v", err)
	}
	if got := ad.SessionID(); got != "forked-agy-src-1" {
		t.Fatalf("SessionID() = %q, want forked-agy-src-1", got)
	}

	ad2 := NewAgyAdapter()
	defer ad2.Close()
	err := ad2.Resume(ctx, "unsupported", StartOptions{BinaryPath: mock, Cwd: t.TempDir(), ForkSession: true})
	if !errors.Is(err, ErrForkUnsupported) {
		t.Fatalf("expected ErrForkUnsupported, got %v", err)
	}
}

func TestClaudeNativeForkDefersSessionID(t *testing.T) {
	cfgDir := t.TempDir()
	projDir := filepath.Join(cfgDir, "projects", "demo")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "src-claude-1.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mock := writeMockScript(t, "mock-claude-fork", `
import sys, json

assert "--resume" in sys.argv and "--fork-session" in sys.argv, f"missing fork flags: {sys.argv}"
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") != "user":
        continue
    sys.stdout.write(json.dumps({"type": "system", "subtype": "init", "session_id": "forked-claude-1", "model": "claude-opus-5-5"}) + "\n")
    sys.stdout.write(json.dumps({"type": "assistant", "message": {"content": [{"type": "text", "text": "forked ok"}]}}) + "\n")
    sys.stdout.write(json.dumps({"type": "result", "subtype": "success", "is_error": False, "session_id": "forked-claude-1"}) + "\n")
    sys.stdout.flush()
    break
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cl := NewClaudeAdapter()
	defer cl.Close()
	if err := cl.Resume(ctx, "src-claude-1", StartOptions{
		BinaryPath:  mock,
		Cwd:         t.TempDir(),
		Env:         []string{"CLAUDE_CONFIG_DIR=" + cfgDir},
		ForkSession: true,
	}); err != nil {
		t.Fatalf("ClaudeAdapter.Resume(ForkSession=true): %v", err)
	}
	// Must NOT claim the source session ID before Claude emits its init envelope.
	if got := cl.SessionID(); got != "" {
		t.Fatalf("expected empty SessionID before init, got %q", got)
	}
	if err := cl.Prompt(ctx, "hello"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var readyIDs []string
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for turn done; readyIDs=%v", readyIDs)
		case ev := <-cl.Events():
			if ev.Type == core.EventSessionReady {
				readyIDs = append(readyIDs, ev.SessionID)
			}
			if ev.Type == core.EventTurnDone {
				if len(readyIDs) != 1 || readyIDs[0] != "forked-claude-1" {
					t.Fatalf("expected only forked-claude-1 in EventSessionReady, got %v", readyIDs)
				}
				if got := cl.SessionID(); got != "forked-claude-1" {
					t.Fatalf("SessionID() = %q, want forked-claude-1", got)
				}
				return
			}
		}
	}
}
