package adapter

import (
	"context"
	"errors"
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

// Cancel must answer every outstanding session/request_permission with the ACP "cancelled"
// outcome (agy keeps waiting otherwise) and withdraw those requests from the manager.
func TestAgyCancelRepliesCancelledToPendingPermissions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := startAgyMock(t, ctx, "mock-agy-cancel-perm", `
prompt = None
cancelled = False
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s"}})
    elif m == "session/prompt":
        prompt = mid
        send({"jsonrpc": "2.0", "id": 900, "method": "session/request_permission", "params": {
            "sessionId": "s",
            "toolCall": {"toolCallId": "c1", "title": "rm -rf build", "kind": "execute"},
            "options": [{"optionId": "ok", "name": "Allow", "kind": "allow_once"}]}})
    elif m == "session/cancel":
        cancelled = True
    elif m is None and mid == 900:
        out = msg["result"]["outcome"]["outcome"]
        if cancelled and out == "cancelled":
            send({"jsonrpc": "2.0", "id": prompt, "result": {"stopReason": "cancelled"}})
        else:
            text("unexpected outcome " + out)
            send({"jsonrpc": "2.0", "id": prompt, "result": {"stopReason": "end_turn"}})
`)
	if err := a.Prompt(ctx, "go"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var reqID string
	withdrawn := false
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout: agy never released the turn (req %q withdrawn=%v)", reqID, withdrawn)
		case ev := <-a.Events():
			switch ev.Type {
			case core.EventInputRequest:
				reqID = ev.InputReq.ID
				if err := a.Cancel(ctx); err != nil {
					t.Fatalf("Cancel: %v", err)
				}
			case core.EventInputCancelled:
				if ev.InputReq == nil || ev.InputReq.ID != reqID {
					t.Fatalf("withdrew %+v, want request %q", ev.InputReq, reqID)
				}
				withdrawn = true
			case core.EventTextDelta:
				t.Fatalf("mock saw: %s", ev.Text)
			case core.EventTurnDone:
				if !withdrawn {
					t.Fatal("turn ended without withdrawing the pending permission request")
				}
				if !strings.Contains(ev.Text, "cancelled") {
					t.Fatalf("expected a cancelled turn, got %+v", ev)
				}
				a.permMu.Lock()
				n := len(a.pending)
				a.permMu.Unlock()
				if n != 0 {
					t.Fatalf("%d permission requests still pending after Cancel", n)
				}
				return
			}
		}
	}
}

// session/update notifications for another session must not merge into the active turn.
func TestAgyIgnoresUpdatesForOtherSessions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := startAgyMock(t, ctx, "mock-agy-foreign", `
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s"}})
    elif m == "session/prompt":
        text("LEAK", "other")
        update({"sessionUpdate": "agent_thought_chunk", "content": {"type": "text", "text": "foreign thought"}}, "other")
        update({"sessionUpdate": "tool_call", "toolCallId": "x1", "kind": "execute", "status": "pending"}, "other")
        update({"sessionUpdate": "plan", "entries": [{"content": "foreign step", "status": "pending"}]}, "other")
        text("mine")
        send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
`)
	if err := a.Prompt(ctx, "go"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var got strings.Builder
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout; text %q", got.String())
		case ev := <-a.Events():
			switch ev.Type {
			case core.EventTextDelta:
				got.WriteString(ev.Text)
			case core.EventThinkDelta, core.EventToolActivity, core.EventPlanUpdate:
				t.Fatalf("foreign session update leaked into this session: %+v", ev)
			case core.EventTurnDone:
				if got.String() != "mine" {
					t.Fatalf("text = %q, want %q", got.String(), "mine")
				}
				return
			}
		}
	}
}

// A tool_call_update omits fields that did not change: it must not rename the tool to
// "tool" (no kind) or flip a finished tool back to running (no status).
func TestAgyToolCallUpdateLeavesAbsentFieldsEmpty(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := startAgyMock(t, ctx, "mock-agy-toolupd", `
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s"}})
    elif m == "session/prompt":
        update({"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "ls -la", "kind": "execute", "status": "in_progress"})
        update({"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed"})
        update({"sessionUpdate": "tool_call_update", "toolCallId": "t1", "content": [{"type": "content", "content": {"type": "text", "text": "out"}}]})
        update({"sessionUpdate": "tool_call", "toolCallId": "t2"})
        send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
`)
	if err := a.Prompt(ctx, "go"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var tools []core.Event
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout; tools %+v", tools)
		case ev := <-a.Events():
			if ev.Type == core.EventToolActivity {
				tools = append(tools, ev)
			}
			if ev.Type != core.EventTurnDone {
				continue
			}
			if len(tools) != 4 {
				t.Fatalf("got %d tool events, want 4: %+v", len(tools), tools)
			}
			type ts struct {
				name  string
				state core.ToolStatus
			}
			want := []ts{
				{"execute", core.ToolRunning}, // initial tool_call
				{"", core.ToolCompleted},      // update with status only: keep the name
				{"", ""},                      // update with neither: keep name and status
				{"tool", core.ToolRunning},    // a bare initial tool_call still gets defaults
			}
			for i, w := range want {
				if tools[i].ToolName != w.name || tools[i].ToolState != w.state {
					t.Fatalf("tool event %d = (%q, %q), want (%q, %q)", i, tools[i].ToolName, tools[i].ToolState, w.name, w.state)
				}
			}
			return
		}
	}
}

// agy dying mid-turn must still end the turn with an error carrying its stderr, before
// the event stream closes.
func TestAgyCrashMidTurnSurfacesStderrAndEndsTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := startAgyMock(t, ctx, "mock-agy-crash", `
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s"}})
    elif m == "session/prompt":
        text("working")
        sys.stderr.write("panic: quota exhausted for project\n")
        sys.stderr.flush()
        sys.exit(3)
`)
	if err := a.Prompt(ctx, "go"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var errText, doneErr string
	var sawDone, sawErrState bool
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timeout: event stream never closed")
		case ev, ok := <-a.Events():
			if !ok {
				if !strings.Contains(errText, "quota exhausted") {
					t.Fatalf("EventError %q lacks agy stderr", errText)
				}
				if !sawDone || !strings.Contains(doneErr, "quota exhausted") {
					t.Fatalf("TurnDone seen=%v err=%q, want it with stderr", sawDone, doneErr)
				}
				if !sawErrState {
					t.Fatal("no StateError after crash")
				}
				return
			}
			switch ev.Type {
			case core.EventError:
				errText += ev.Error
			case core.EventTurnDone:
				sawDone = true
				doneErr = ev.Error
			case core.EventStateChanged:
				if ev.State == core.StateError {
					sawErrState = true
				}
			}
		}
	}
}

const agyModelRejectMock = `
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s",
              "models": {"currentModelId": "gemini-3-flash"}}})
    elif m == "session/set_model":
        if msg["params"]["modelId"] == "bogus-model":
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32602, "message": "unknown model bogus-model"}})
        else:
            send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "session/set_config_option":
        send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32602, "message": "unsupported"}})
`

// A rejected model switch must surface as an error and must not report the requested model
// as the one agy is running.
func TestAgySetModelEffortReportsRejectedModel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := startAgyMock(t, ctx, "mock-agy-model-reject", agyModelRejectMock)
	readyModel := func() string {
		for {
			select {
			case <-ctx.Done():
				t.Fatal("timeout waiting for SessionReady")
			case ev := <-a.Events():
				if ev.Type == core.EventSessionReady {
					return ev.Model
				}
			}
		}
	}
	if got := readyModel(); got != "gemini-3-flash" {
		t.Fatalf("Start reported %q, want gemini-3-flash", got)
	}

	err := a.SetModelEffort(ctx, "bogus-model", "")
	if err == nil || !strings.Contains(err.Error(), "unknown model") {
		t.Fatalf("SetModelEffort(bogus) err = %v, want the agy rejection", err)
	}
	if got := readyModel(); got != "gemini-3-flash" {
		t.Fatalf("after rejected switch SessionReady reported %q, want still gemini-3-flash", got)
	}

	// An explicitly requested effort agy cannot apply is an error too.
	if err := a.SetModelEffort(ctx, "", "low"); err == nil {
		t.Fatal("SetModelEffort(effort only) with no config option support returned nil")
	}
	readyModel()

	if err := a.SetModelEffort(ctx, "gemini-3-pro", ""); err != nil {
		t.Fatalf("SetModelEffort(valid): %v", err)
	}
	if got := readyModel(); got != "gemini-3-pro" {
		t.Fatalf("after valid switch SessionReady reported %q, want gemini-3-pro", got)
	}
}

// Start with a model agy rejects keeps reporting the model agy actually runs.
func TestAgyStartWithRejectedModelReportsActualModel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mock := writeMockScript(t, "mock-agy-model-reject-start", agyMockPrelude+agyModelRejectMock)
	a := NewAgyAdapter()
	defer a.Close()
	if _, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock, Model: "bogus-model"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	var note string
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timeout")
		case ev := <-a.Events():
			switch ev.Type {
			case core.EventSessionReady:
				if ev.Model != "gemini-3-flash" {
					t.Fatalf("SessionReady reported %q, want the running gemini-3-flash", ev.Model)
				}
			case core.EventSystemNote:
				note = ev.Text
			case core.EventStateChanged:
				if !strings.Contains(note, "bogus-model") {
					t.Fatalf("no note explaining the rejected model, got %q", note)
				}
				return
			}
		}
	}
}

// A start failure must still carry what agy printed to stderr (Close drains it first).
func TestAgyStartFailureIncludesStderr(t *testing.T) {
	mock := writeMockScript(t, "mock-agy-init-fail", `
import sys
sys.stdin.readline()
sys.stderr.write("error: not logged in, run agy auth\n")
sys.stderr.flush()
sys.exit(1)
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := NewAgyAdapter()
	defer a.Close()
	_, err := a.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock})
	if err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Fatalf("Start err = %v, want agy's stderr in it", err)
	}
}

func TestAgyResumeClassifiesMissingSessionOnlyFromRPCError(t *testing.T) {
	missingMock := writeMockScript(t, "mock-agy-resume-missing", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}}) + "\n")
    elif m in ("session/resume", "session/load"):
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "error": {"code": -32000, "message": "session not found"}}) + "\n")
    sys.stdout.flush()
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := NewAgyAdapter()
	defer a.Close()
	if err := a.Resume(ctx, "gone-1", StartOptions{Cwd: t.TempDir(), BinaryPath: missingMock}); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound for missing agy session, got %v", err)
	}

	transientMock := writeMockScript(t, "mock-agy-resume-transient", `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}}) + "\n")
    elif m in ("session/resume", "session/load"):
        sys.stderr.write("WARN plugin not found (404)\n")
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": mid, "error": {"code": -32000, "message": "daemon temporarily busy"}}) + "\n")
    sys.stdout.flush()
`)
	a2 := NewAgyAdapter()
	defer a2.Close()
	err := a2.Resume(ctx, "busy-1", StartOptions{Cwd: t.TempDir(), BinaryPath: transientMock})
	if err == nil || errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("transient RPC error with 'not found' on stderr must NOT be ErrSessionNotFound, got %v", err)
	}
}

// TestAgyStepsToolIsAStepList: agy reports its step list as a tool call named update_steps,
// titled "Run update_steps" with the kind "other" (as captured from agy). It is the session's
// step list, not a tool row, from the first call and its update alike.
func TestAgyStepsToolIsAStepList(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a := startAgyMock(t, ctx, "mock-agy-steps", `
steps = {"steps": [{"status": "done", "title": "Sync main"}, {"status": "in_progress", "title": "Run validation"}, {"status": "pending", "title": "Push"}]}
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method")
    mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1}})
    elif m == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "s"}})
    elif m == "session/prompt":
        update({"sessionUpdate": "tool_call", "toolCallId": "c1", "name": "update_steps", "args": steps, "status": "in_progress", "kind": "other", "title": "Run update_steps", "rawInput": steps})
        update({"sessionUpdate": "tool_call_update", "toolCallId": "c1", "name": "update_steps", "args": steps, "status": "completed", "kind": "other", "title": "Run update_steps"})
        send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
`)
	if err := a.Prompt(ctx, "go"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	var plans [][]core.StepItem
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("timeout; plans %+v", plans)
		case ev := <-a.Events():
			switch ev.Type {
			case core.EventToolActivity:
				t.Fatalf("the step list showed as a tool: %+v", ev)
			case core.EventPlanUpdate:
				plans = append(plans, ev.Steps)
			case core.EventTurnDone:
				if len(plans) != 2 {
					t.Fatalf("got %d step lists, want 2 (the call, and its update with only args): %+v", len(plans), plans)
				}
				want := []core.StepItem{{Title: "Sync main", Status: "done"}, {Title: "Run validation", Status: "in_progress"}, {Title: "Push", Status: "pending"}}
				for _, p := range plans {
					if len(p) != len(want) {
						t.Fatalf("steps %+v", p)
					}
					for i := range want {
						if p[i] != want[i] {
							t.Fatalf("step %d = %+v, want %+v", i, p[i], want[i])
						}
					}
				}
				return
			}
		}
	}
}
