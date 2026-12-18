package adapter

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestCodexBackgroundLifecycle(t *testing.T) {
	c := NewCodexAdapter()
	c.threadID = "parent"
	defer c.Close()

	notify := func(method, params string) {
		t.Helper()
		if !json.Valid([]byte(params)) {
			t.Fatalf("invalid fixture: %s", params)
		}
		c.onNotify(method, json.RawMessage(params))
	}
	notify("turn/started", `{"threadId":"parent","turn":{"id":"first"}}`)
	notify("item/started", `{"threadId":"parent","turnId":"first","item":{"id":"short","type":"commandExecution","processId":"1","command":"pwd"}}`)
	notify("item/completed", `{"threadId":"parent","turnId":"first","item":{"id":"short","type":"commandExecution","status":"completed"}}`)
	notify("item/started", `{"threadId":"parent","turnId":"first","item":{"id":"long","type":"commandExecution","source":"unifiedExecStartup","processId":"2","command":"watch"}}`)
	notify("item/started", `{"threadId":"parent","turnId":"first","item":{"id":"poll","type":"commandExecution","source":"unifiedExecInteraction","processId":"2"}}`)
	notify("item/started", `{"threadId":"other","turnId":"first","item":{"id":"unrelated","type":"commandExecution","processId":"3"}}`)
	notify("item/completed", `{"threadId":"parent","turnId":"first","item":{"type":"collabAgentToolCall","tool":"spawnAgent","agentsStates":{"child":{"status":"running"}}}}`)
	notify("item/started", `{"threadId":"parent","turnId":"first","item":{"type":"subAgentActivity","kind":"started","agentThreadId":"child","agentPath":"root/reviewer"}}`)
	notify("item/completed", `{"threadId":"parent","turnId":"first","item":{"type":"subAgentActivity","kind":"started","agentThreadId":"child","agentPath":"root/reviewer"}}`)
	notify("turn/completed", `{"threadId":"parent","turn":{"id":"first","status":"completed"}}`)
	notify("turn/started", `{"threadId":"parent","turn":{"id":"second"}}`)
	notify("turn/completed", `{"threadId":"parent","turn":{"id":"second","status":"completed"}}`)
	notify("item/completed", `{"threadId":"parent","turnId":"first","item":{"id":"long","type":"commandExecution","status":"completed"}}`)
	notify("item/completed", `{"threadId":"parent","turnId":"second","item":{"type":"subAgentActivity","kind":"completed","agentThreadId":"child"}}`)
	notify("item/completed", `{"threadId":"parent","turnId":"second","item":{"type":"subAgentActivity","kind":"interacted","agentThreadId":"child"}}`)
	notify("item/completed", `{"threadId":"parent","turnId":"second","item":{"type":"collabAgentToolCall","tool":"sendInput","agentsStates":{"legacy":{"status":"running"}}}}`)
	notify("thread/status/changed", `{"threadId":"legacy","status":{"type":"idle"}}`)
	c.bus.Finish()

	type snapshot struct {
		command string
		role    string
	}
	want := []snapshot{
		{role: "Subagent child"},
		{role: "root/reviewer"},
		{command: "watch", role: "root/reviewer"},
		{role: "root/reviewer"},
		{},
		{role: "Subagent legacy"},
		{},
	}
	var last snapshot
	var completedTurns int
	for event := range c.Events() {
		switch event.Type {
		case core.EventBackground:
			if len(want) == 0 || len(event.BgTasks) > 1 || len(event.Subagents) > 1 {
				t.Fatalf("unexpected background event: %+v", event)
			}
			last = snapshot{}
			if len(event.BgTasks) == 1 {
				last.command = event.BgTasks[0].Command
			}
			if len(event.Subagents) == 1 {
				last.role = event.Subagents[0].Role
			}
			if last != want[0] {
				t.Fatalf("background = %+v, want %+v", last, want[0])
			}
			want = want[1:]
		case core.EventTurnDone:
			completedTurns++
			if last != (snapshot{command: "watch", role: "root/reviewer"}) {
				t.Fatalf("turn ended before background work was published: %+v", last)
			}
		}
	}
	if completedTurns != 2 || len(want) != 0 {
		t.Fatalf("completed turns = %d, missing snapshots = %+v", completedTurns, want)
	}
}

func TestCodexResumeRestoresLiveTerminals(t *testing.T) {
	mock := writeMockScript(t, "mock-codex-background", `
import json, sys

def send(msg):
    print(json.dumps({"jsonrpc": "2.0", **msg}), flush=True)

lists = 0
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    if "id" not in msg:
        continue
    result = {}
    if m == "thread/resume":
        result = {"thread": {"id": "parent"}}
    elif m == "thread/backgroundTerminals/list":
        lists += 1
        if lists == 1:
            send({"method": "item/completed", "params": {"threadId": "parent", "turnId": "old",
                  "item": {"id": "stale", "type": "commandExecution", "status": "completed"}}})
            send({"method": "turn/started", "params": {"threadId": "child", "turn": {"id": "child-turn"}}})
            send({"method": "item/started", "params": {"threadId": "parent", "turnId": "old",
                  "item": {"type": "subAgentActivity", "kind": "started", "agentThreadId": "child"}}})
        result = {"data": [{"itemId": "stale" if lists == 1 else "live", "command": "watch"}]}
    elif m == "turn/start":
        result = {"turn": {"id": "new"}}
        send({"method": "item/completed", "params": {"threadId": "parent", "turnId": "old",
              "item": {"id": "live", "type": "commandExecution", "status": "completed"}}})
    send({"id": msg["id"], "result": result})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	defer c.Close()
	if err := c.Resume(ctx, "parent", StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatal(err)
	}
	if err := c.Prompt(ctx, "show status"); err != nil {
		t.Fatal(err)
	}
	var restored bool
	for {
		select {
		case <-ctx.Done():
			t.Fatal("terminal snapshot or completion missing")
		case ev := <-c.Events():
			if ev.Type != core.EventBackground {
				continue
			}
			if len(ev.Subagents) != 1 || ev.Subagents[0].ID != "child" {
				t.Fatalf("expected the child to stay active during the follow-up, got %+v", ev.Subagents)
			}
			if restored {
				if len(ev.BgTasks) != 0 {
					t.Fatalf("completed terminal still shown: %+v", ev.BgTasks)
				}
				return
			}
			if len(ev.BgTasks) == 0 {
				continue // Child activity arrived before the terminal snapshot.
			}
			if len(ev.BgTasks) != 1 || ev.BgTasks[0].ID != "live" {
				t.Fatalf("wrong restored terminals: %+v", ev.BgTasks)
			}
			restored = true
		}
	}
}

func TestCodexInterruptReportsStoppedAgentAndRestoresSurvivingTerminal(t *testing.T) {
	mock := writeMockScript(t, "mock-codex-interrupt-background", `
import json, sys

def send(msg):
    print(json.dumps({"jsonrpc": "2.0", **msg}), flush=True)

def item(method, value):
    send({"method": method, "params": {"threadId": "parent", "turnId": "turn", "item": value}})

for line in sys.stdin:
    msg = json.loads(line)
    if "id" not in msg:
        continue
    result = {}
    if msg["method"] == "thread/start":
        result = {"thread": {"id": "parent"}}
    elif msg["method"] == "turn/start":
        result = {"turn": {"id": "turn"}}
        item("item/started", {"id": "terminal", "type": "commandExecution",
             "processId": "2", "command": "watch"})
        item("item/started", {"type": "subAgentActivity", "kind": "started",
             "agentThreadId": "child", "agentPath": "root/reviewer"})
    elif msg["method"] == "turn/interrupt":
        item("item/completed", {"id": "terminal", "type": "commandExecution", "status": "failed"})
        item("item/completed", {"type": "subAgentActivity", "kind": "interrupted", "agentThreadId": "child"})
        send({"method": "turn/completed", "params": {"threadId": "parent",
              "turn": {"id": "turn", "status": "interrupted"}}})
    elif msg["method"] == "thread/backgroundTerminals/list":
        result = {"data": [{"itemId": "terminal", "command": "watch"}]}
    send({"id": msg["id"], "result": result})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	defer c.Close()
	if _, err := c.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatal(err)
	}
	if err := c.Prompt(ctx, "run checks"); err != nil {
		t.Fatal(err)
	}
	if err := c.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	var stopped bool
	for {
		select {
		case <-ctx.Done():
			t.Fatal("surviving terminal was not restored")
		case ev := <-c.Events():
			if ev.Type == core.EventSystemNote && ev.Text == "Subagent interrupted · root/reviewer" {
				stopped = true
			}
			if ev.Type == core.EventBackground && len(ev.BgTasks) > 0 {
				if !stopped || len(ev.Subagents) != 0 || len(ev.BgTasks) != 1 || ev.BgTasks[0].ID != "terminal" {
					t.Fatalf("unexpected background state after interrupt: stopped=%t, event=%+v", stopped, ev)
				}
				return
			}
		}
	}
}

func TestCodexSubagentNotificationsIsolatedFromMainThread(t *testing.T) {
	c := NewCodexAdapter()
	c.threadID = "parent"
	defer c.Close()

	// Main thread is idle (activeTurnID == ""), while subagent thread "child" streams deltas, tools, and plan updates.
	c.onNotify("turn/started", json.RawMessage(`{"threadId":"child","turn":{"id":"sub-turn-1"}}`))
	c.onNotify("item/agentMessage/delta", json.RawMessage(`{"threadId":"child","delta":"subagent secret prose"}`))
	c.onNotify("item/reasoning/textDelta", json.RawMessage(`{"threadId":"child","delta":"subagent thought"}`))
	c.onNotify("turn/plan/updated", json.RawMessage(`{"threadId":"child","plan":[{"step":"substep","status":"in_progress"}]}`))
	c.onNotify("item/started", json.RawMessage(`{"threadId":"child","turnId":"sub-turn-1","item":{"id":"cmd-sub","type":"commandExecution","command":"echo sub"}}`))
	c.onNotify("item/completed", json.RawMessage(`{"thread_id":"child","turnId":"sub-turn-1","item":{"id":"cmd-sub","type":"commandExecution","command":"echo sub"}}`))
	c.onNotify("turn/completed", json.RawMessage(`{"threadId":"child","turn":{"id":"sub-turn-1","status":"completed"}}`))
	c.bus.Finish()

	if c.activeTurnID != "" {
		t.Fatalf("subagent turn/started must not overwrite main activeTurnID, got %q", c.activeTurnID)
	}
	for ev := range c.Events() {
		t.Fatalf("expected zero main-thread events from subagent notifications, got %+v", ev)
	}
}
