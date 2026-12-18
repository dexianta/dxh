package adapter

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestClaudeSteerPromptPreservesBackgroundWorkAndSuppressesAbortedTurn(t *testing.T) {
	mock := writeMockScript(t, "mock-claude-steer", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

turn1_started = False
steered_uuid = ""
steered_text = ""

for line in sys.stdin:
    msg = json.loads(line)
    t = msg.get("type")
    if t == "user":
        content = msg["message"]["content"]
        if not turn1_started:
            turn1_started = True
            send({"type": "system", "subtype": "init", "session_id": "s-steer",
                  "capabilities": ["interrupt_receipt_v1", "interrupt_send_now_v1", "msg_lifecycle_v1"]})
            send({"type": "assistant", "message": {"content": [
                {"type": "tool_use", "id": "tu-fg", "name": "Agent", "input": {"description": "Inline fg check"}},
                {"type": "tool_use", "id": "tu-bg", "name": "Bash", "input": {"command": "sleep 30", "run_in_background": True}},
            ]}})
            send({"type": "assistant", "parent_tool_use_id": "tu-fg", "message": {"content": [
                {"type": "tool_use", "id": "fg-read", "name": "Read", "input": {"file_path": "/repo/a.go"}}]}})
            send({"type": "system", "subtype": "background_tasks_changed", "tasks": [
                {"task_id": "agent-bg", "task_type": "local_agent", "description": "Review PR", "subagent_type": "general-purpose"},
                {"task_id": "bash-bg", "task_type": "local_bash", "description": "Watch tests"},
            ]})
            send({"type": "stream_event", "event": {"type": "content_block_delta", "delta": {"type": "text_delta", "text": "PART1"}}})
            continue
        steered_uuid = msg.get("uuid", "")
        steered_text = content
        send({"type": "command_lifecycle", "command_uuid": steered_uuid, "state": "queued"})
        continue
    if t == "control_request":
        req = msg.get("request", {})
        if req.get("subtype") == "interrupt":
            if not req.get("send_now"):
                # Bare interrupt kills background subagents in real Claude Code.
                send({"type": "system", "subtype": "background_tasks_changed", "tasks": []})
                send({"type": "result", "subtype": "error_during_execution", "is_error": True, "errors": ["killed bg"]})
                continue
            send({"type": "control_response", "response": {"subtype": "success", "request_id": msg["request_id"],
                  "response": {"still_queued": [steered_uuid], "send_now": "stopped"}}})
            # Trailing delta from the aborted turn must not leak into the steered reply.
            send({"type": "stream_event", "event": {"type": "content_block_delta", "delta": {"type": "text_delta", "text": "STALE_DELTA"}}})
            send({"type": "result", "subtype": "error_during_execution", "is_error": True,
                  "errors": ["[ede_diagnostic] result_type=user stop_reason=tool_use"]})
            # Steered turn begins while background agent & bash stay alive.
            send({"type": "command_lifecycle", "command_uuid": steered_uuid, "state": "started"})
            send({"type": "system", "subtype": "init", "session_id": "s-steer",
                  "capabilities": ["interrupt_receipt_v1", "interrupt_send_now_v1", "msg_lifecycle_v1"]})
            send({"type": "stream_event", "event": {"type": "content_block_delta", "delta": {"type": "text_delta", "text": "STEERED:" + steered_text}}})
            send({"type": "result", "subtype": "success", "is_error": False, "session_id": "s-steer"})
            send({"type": "command_lifecycle", "command_uuid": steered_uuid, "state": "completed"})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cl := NewClaudeAdapter()
	defer cl.Close()
	if _, ok := CanSteer(cl); ok {
		t.Fatal("CanSteer must be false before Claude advertises capabilities")
	}
	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := cl.Prompt(ctx, "initial turn"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var text strings.Builder
	var lastSubs []core.SubagentInfo
	var lastBgs []core.BgTaskInfo
	steered := false
	done := false
	for !done {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for steered turn; steered=%v text=%q", steered, text.String())
		case ev := <-cl.Events():
			switch ev.Type {
			case core.EventBackground:
				lastSubs = ev.Subagents
				lastBgs = ev.BgTasks
			case core.EventTextDelta:
				text.WriteString(ev.Text)
				if !steered && strings.Contains(text.String(), "PART1") {
					if _, ok := CanSteer(cl); !ok {
						t.Fatal("expected CanSteer=true once init advertised interrupt_send_now_v1 + msg_lifecycle_v1")
					}
					steered = true
					if err := cl.SteerPrompt(ctx, "pivot now", nil); err != nil {
						t.Fatalf("SteerPrompt: %v", err)
					}
				}
			case core.EventTurnDone:
				if !steered {
					t.Fatalf("unexpected TurnDone before steer: %+v", ev)
				}
				if ev.Error != "" {
					t.Fatalf("aborted turn error leaked into steered TurnDone: %q", ev.Error)
				}
				done = true
			}
		}
	}

	got := text.String()
	if strings.Contains(got, "STALE_DELTA") {
		t.Fatalf("stale turn delta leaked after steer: %q", got)
	}
	if got != "PART1STEERED:pivot now" {
		t.Fatalf("unexpected text %q", got)
	}
	if !cl.HasBackgroundWork() {
		t.Fatal("expected background work to remain alive after send_now steer")
	}
	if len(lastBgs) != 1 || lastBgs[0].ID != "bash-bg" {
		t.Fatalf("expected bash-bg preserved, got %+v", lastBgs)
	}
	// Foreground subagent tu-fg should be cleared on the aborted turn, while background agent-bg stays alive.
	if len(lastSubs) != 1 || lastSubs[0].ID != "agent-bg" {
		t.Fatalf("expected only background agent-bg to remain, got %+v", lastSubs)
	}
}

func TestClaudeSteerPromptHandlesMidTurnAbsorptionWithoutStalling(t *testing.T) {
	// If Claude absorbs the user message into the active turn before send_now runs,
	// command_lifecycle emits "started" before the single result, so TurnDone must fire.
	mock := writeMockScript(t, "mock-claude-steer-absorbed", `
import sys, json

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

started = False
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "user":
        if not started:
            started = True
            send({"type": "system", "subtype": "init", "session_id": "s-abs",
                  "capabilities": ["interrupt_send_now_v1", "msg_lifecycle_v1"]})
            send({"type": "stream_event", "event": {"type": "content_block_delta", "delta": {"type": "text_delta", "text": "WORKING"}}})
            continue
        u = msg.get("uuid", "")
        send({"type": "command_lifecycle", "command_uuid": u, "state": "queued"})
        send({"type": "command_lifecycle", "command_uuid": u, "state": "started"})
    elif msg.get("type") == "control_request":
        send({"type": "control_response", "response": {"subtype": "success", "request_id": msg["request_id"],
              "response": {"still_queued": [], "send_now": "nothing_waiting"}}})
        send({"type": "stream_event", "event": {"type": "content_block_delta", "delta": {"type": "text_delta", "text": "->ABSORBED"}}})
        send({"type": "result", "subtype": "success", "is_error": False, "session_id": "s-abs"})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cl := NewClaudeAdapter()
	defer cl.Close()
	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := cl.Prompt(ctx, "work"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var text strings.Builder
	steered := false
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout waiting for absorbed steer; text=%q", text.String())
		case ev := <-cl.Events():
			switch ev.Type {
			case core.EventTextDelta:
				text.WriteString(ev.Text)
				if !steered && strings.Contains(text.String(), "WORKING") {
					steered = true
					if err := cl.SteerPrompt(ctx, "adjust", nil); err != nil {
						t.Fatalf("SteerPrompt: %v", err)
					}
				}
			case core.EventTurnDone:
				if got := text.String(); got != "WORKING->ABSORBED" {
					t.Fatalf("unexpected text %q", got)
				}
				return
			}
		}
	}
}

func TestClaudeCanSteerRequiresBothCapabilities(t *testing.T) {
	mock := writeMockScript(t, "mock-claude-old", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "user":
        sys.stdout.write(json.dumps({"type": "system", "subtype": "init", "session_id": "s-old"}) + "\n")
        sys.stdout.write(json.dumps({"type": "result", "subtype": "success", "is_error": False}) + "\n")
        sys.stdout.flush()
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := NewClaudeAdapter()
	defer cl.Close()
	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := cl.Prompt(ctx, "hi"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timeout")
		case ev := <-cl.Events():
			if ev.Type == core.EventTurnDone {
				if _, ok := CanSteer(cl); ok {
					t.Fatal("CanSteer must remain false when init omits capabilities")
				}
				return
			}
		}
	}
}
