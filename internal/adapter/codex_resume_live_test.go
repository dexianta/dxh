package adapter

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// The mock app-server reports thread "live" as still running turn-live (dxh restarted while
// the shared daemon kept working) and thread "stale" as idle but with a rollout that ended
// mid-turn. Every turn/start / turn/steer call is appended to $CALLS.
const codexResumeLiveMock = `
import sys, json, os
calls = open(os.environ["CALLS"], "a")
def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "thread/resume":
        tid = msg["params"]["threadId"]
        status = {"type": "active", "activeFlags": []} if tid == "live" else {"type": "idle"}
        send({"jsonrpc": "2.0", "id": mid, "result": {"thread": {"id": tid, "status": status,
              "turns": [{"id": "turn-old", "status": "completed"}, {"id": "turn-live", "status": "inProgress"}]}}})
    elif m == "thread/backgroundTerminals/list":
        send({"jsonrpc": "2.0", "id": mid, "result": {"data": []}})
    elif m in ("turn/start", "turn/steer"):
        calls.write("%s:%s\n" % (m, msg["params"].get("expectedTurnId", ""))); calls.flush()
        send({"jsonrpc": "2.0", "id": mid, "result": {"turn": {"id": "turn-new"}}})
`

func resumeCodexMock(t *testing.T, threadID string) (*CodexAdapter, string, []core.Event) {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("CALLS", calls)
	mock := writeMockScript(t, "mock-codex-resume-live", codexResumeLiveMock)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Resume(ctx, threadID, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	var evs []core.Event
	for {
		select {
		case ev := <-c.Events():
			evs = append(evs, ev)
			continue
		case <-time.After(150 * time.Millisecond):
		}
		break
	}
	if err := c.Prompt(ctx, "hello"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	b, _ := os.ReadFile(calls)
	return c, strings.TrimSpace(string(b)), evs
}

func lastState(evs []core.Event) core.TaskState {
	var st core.TaskState
	for _, ev := range evs {
		if ev.Type == core.EventStateChanged {
			st = ev.State
		}
	}
	return st
}

func TestCodexResumeAdoptsTurnStillRunning(t *testing.T) {
	_, calls, evs := resumeCodexMock(t, "live")
	if st := lastState(evs); st != core.StateRunning {
		t.Fatalf("resuming into a running turn must report Running, got %q", st)
	}
	if calls != "turn/steer:turn-live" {
		t.Fatalf("a prompt during the adopted turn must steer it, calls: %q", calls)
	}
}

func TestCodexResumeIgnoresStaleInProgressTurn(t *testing.T) {
	_, calls, evs := resumeCodexMock(t, "stale")
	if st := lastState(evs); st != core.StateIdle {
		t.Fatalf("an idle thread must resume Idle, got %q", st)
	}
	if calls != "turn/start:" {
		t.Fatalf("an idle thread must start a fresh turn, calls: %q", calls)
	}
}

func TestCodexResumeSendsExcludeTurnsAndAdoptsViaTurnsList(t *testing.T) {
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("CALLS", calls)
	mock := writeMockScript(t, "mock-codex-exclude-turns", `
import sys, json, os
calls = open(os.environ["CALLS"], "a")
def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "thread/resume":
        p = msg["params"]
        calls.write("resume:excludeTurns=%s\n" % p.get("excludeTurns")); calls.flush()
        send({"jsonrpc": "2.0", "id": mid, "result": {
            "thread": {"id": p["threadId"], "status": {"type": "active"}, "turns": []},
        }})
    elif m == "thread/turns/list":
        p = msg["params"]
        calls.write("turns_list:limit=%s:dir=%s:view=%s\n" % (p.get("limit"), p.get("sortDirection"), p.get("itemsView"))); calls.flush()
        send({"jsonrpc": "2.0", "id": mid, "result": {
            "data": [{"id": "turn-live-99", "status": "inProgress"}],
        }})
    elif m == "thread/backgroundTerminals/list":
        send({"jsonrpc": "2.0", "id": mid, "result": {"data": []}})
    elif m in ("turn/start", "turn/steer"):
        calls.write("%s:%s\n" % (m, msg["params"].get("expectedTurnId", ""))); calls.flush()
        send({"jsonrpc": "2.0", "id": mid, "result": {"turn": {"id": "turn-next"}}})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Resume(ctx, "thr-huge", StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if !c.HasActiveTurn() {
		t.Fatal("expected active turn adopted via thread/turns/list")
	}
	if err := c.Prompt(ctx, "follow up"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	b, _ := os.ReadFile(calls)
	got := strings.TrimSpace(string(b))
	want := strings.Join([]string{
		"resume:excludeTurns=True",
		"turns_list:limit=1:dir=desc:view=notLoaded",
		"turn/steer:turn-live-99",
	}, "\n")
	if got != want {
		t.Fatalf("unexpected RPC sequence:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestCodexForkSendsExcludeTurnsWithoutTurnsList(t *testing.T) {
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("CALLS", calls)
	mock := writeMockScript(t, "mock-codex-fork-exclude-turns", `
import sys, json, os
calls = open(os.environ["CALLS"], "a")
def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "thread/fork":
        p = msg["params"]
        calls.write("fork:excludeTurns=%s\n" % p.get("excludeTurns")); calls.flush()
        send({"jsonrpc": "2.0", "id": mid, "result": {
            "thread": {"id": "thr-forked", "status": {"type": "active"}, "turns": []},
        }})
    elif m == "thread/turns/list":
        calls.write("UNEXPECTED_TURNS_LIST\n"); calls.flush()
        send({"jsonrpc": "2.0", "id": mid, "result": {"data": []}})
    elif m == "thread/backgroundTerminals/list":
        send({"jsonrpc": "2.0", "id": mid, "result": {"data": []}})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Resume(ctx, "thr-src", StartOptions{Cwd: t.TempDir(), BinaryPath: mock, ForkSession: true}); err != nil {
		t.Fatalf("Fork Resume: %v", err)
	}
	if c.SessionID() != "thr-forked" {
		t.Fatalf("SessionID = %q, want thr-forked", c.SessionID())
	}
	if c.HasActiveTurn() {
		t.Fatal("fork must not adopt an active turn")
	}
	b, _ := os.ReadFile(calls)
	if got := strings.TrimSpace(string(b)); got != "fork:excludeTurns=True" {
		t.Fatalf("unexpected calls: %q", got)
	}
}

func TestCodexResumeExcludeTurnsUnsupportedFallback(t *testing.T) {
	mock := writeMockScript(t, "mock-codex-old-server", `
import sys, json
def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "thread/resume":
        p = msg["params"]
        if "excludeTurns" in p:
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32602, "message": "unknown field 'excludeTurns'"}})
        else:
            send({"jsonrpc": "2.0", "id": mid, "result": {
                "thread": {"id": p["threadId"], "status": {"type": "active"},
                           "turns": [{"id": "turn-legacy", "status": "inProgress"}]},
            }})
    elif m == "thread/backgroundTerminals/list":
        send({"jsonrpc": "2.0", "id": mid, "result": {"data": []}})
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Resume(ctx, "thr-old", StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Resume fallback failed: %v", err)
	}
	if !c.HasActiveTurn() {
		t.Fatal("expected legacy fallback to adopt turn-legacy")
	}
}
