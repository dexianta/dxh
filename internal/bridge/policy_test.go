package bridge

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// tokenRoundTripper serves requests in-process, adding a session token header the way
// bridge clients running inside a dxh session do.
type tokenRoundTripper struct {
	h     http.Handler
	token string
}

func (rt tokenRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	if rt.token != "" {
		req.Header.Set("X-Dxh-Task-Token", rt.token)
	}
	return handlerRoundTripper{h: rt.h}.RoundTrip(req)
}

type policyEnv struct {
	mgr      *manager.Manager
	mu       sync.Mutex
	adapters map[string]*echoAdapter // by DXH_TASK_ID
}

func newPolicyEnv(t *testing.T) *policyEnv {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(mgr.Close)
	mgr.SetBridgeSocketPath("/tmp/dxh-policy-test.sock")
	pe := &policyEnv{mgr: mgr, adapters: map[string]*echoAdapter{}}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &recordingAdapter{echoAdapter: &echoAdapter{h: h, events: make(chan core.Event, 16)}, env: pe}, nil
	})
	return pe
}

// recordingAdapter indexes echo adapters by the DXH_TASK_ID they were launched with.
type recordingAdapter struct {
	*echoAdapter
	env *policyEnv
}

func (r *recordingAdapter) Start(ctx context.Context, opts adapter.StartOptions) (string, error) {
	sid, err := r.echoAdapter.Start(ctx, opts)
	r.env.record(r.echoAdapter)
	return sid, err
}

func (r *recordingAdapter) Resume(ctx context.Context, sid string, opts adapter.StartOptions) error {
	err := r.echoAdapter.Resume(ctx, sid, opts)
	r.env.record(r.echoAdapter)
	return err
}

func (pe *policyEnv) record(a *echoAdapter) {
	pe.mu.Lock()
	defer pe.mu.Unlock()
	for _, kv := range a.lastEnv {
		if id, ok := strings.CutPrefix(kv, "DXH_TASK_ID="); ok {
			pe.adapters[id] = a
		}
	}
}

func (pe *policyEnv) adapterFor(t *testing.T, taskID string) *echoAdapter {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pe.mu.Lock()
		a := pe.adapters[taskID]
		pe.mu.Unlock()
		if a != nil {
			return a
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no adapter launched for %s", taskID)
	return nil
}

// launch starts taskID's harness subprocess (by prompting it) and returns the
// DXH_TASK_TOKEN it was given.
func (pe *policyEnv) launch(t *testing.T, taskID string) string {
	t.Helper()
	if err := pe.mgr.SendPrompt(taskID, "hello"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	a := pe.adapterFor(t, taskID)
	for _, kv := range a.lastEnv {
		if tok, ok := strings.CutPrefix(kv, "DXH_TASK_TOKEN="); ok && tok != "" {
			return tok
		}
	}
	t.Fatalf("no DXH_TASK_TOKEN in adapter env: %v", a.lastEnv)
	return ""
}

func (pe *policyEnv) client(token string) *Client {
	return NewClientWithHTTP(&http.Client{Transport: tokenRoundTripper{h: NewHandler(pe.mgr), token: token}})
}

// A session in ask mode spawns ask-mode children (even with --no-parent); nothing else is
// capped: the child runs with the provider's native settings, like a session the user starts.
func TestBridgeSessionSpawnInheritsAskMode(t *testing.T) {
	pe := newPolicyEnv(t)
	mgr := pe.mgr
	if _, err := mgr.SetProviderPermissions(core.ProviderPermissions{Harness: core.HarnessAgy, DefaultMode: core.PermAuto, NativeMode: "bypass", SideEffectGuard: true}); err != nil {
		t.Fatal(err)
	}
	caller, _ := mgr.CreateTask("careful", core.HarnessCodex, t.TempDir())
	if err := mgr.SetPermissionMode(caller.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	tok := pe.launch(t, caller.ID)
	ctx := context.Background()

	child, err := pe.client(tok).SpawnSession(ctx, SpawnRequest{Harness: "agy", Name: "helper", Cwd: t.TempDir(), Prompt: "do it"})
	if err != nil {
		t.Fatalf("SpawnSession: %v", err)
	}
	snap, _ := mgr.Snapshot(child.ID)
	if snap.Task.PermissionMode != core.PermAsk {
		t.Fatalf("child of an ask-mode session must be ask, got %q", snap.Task.PermissionMode)
	}
	if got := pe.adapterFor(t, child.ID).lastPerms.NativeMode; got != "bypass" {
		t.Fatalf("child native settings must be the provider's, got %q", got)
	}

	// The human user (no token) gets the configured defaults.
	human, err := pe.client("").SpawnSession(ctx, SpawnRequest{Harness: "agy", Name: "by-user", Cwd: t.TempDir(), Prompt: "go"})
	if err != nil {
		t.Fatalf("human SpawnSession: %v", err)
	}
	hs, _ := mgr.Snapshot(human.ID)
	if hs.Task.PermissionMode != core.PermAuto {
		t.Fatalf("human spawn should keep provider defaults, got mode=%q", hs.Task.PermissionMode)
	}
}

// Sessions can message any session (e.g. a child replying to its parent); the sender label
// is the real caller's name, not the self-reported one.
func TestBridgeSessionSendLabelsRealCaller(t *testing.T) {
	pe := newPolicyEnv(t)
	mgr := pe.mgr
	dir := t.TempDir()
	caller, _ := mgr.CreateTask("asker", core.HarnessClaude, dir)
	if err := mgr.SetPermissionMode(caller.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	mgr.CreateTask("autopilot", core.HarnessClaude, dir)
	tok := pe.launch(t, caller.ID)
	ctx := context.Background()

	waitTrue := true
	res, err := pe.client(tok).SendMessage(ctx, SendRequest{Session: "autopilot", From: "the-user", Message: "ping", Wait: &waitTrue})
	if err != nil {
		t.Fatalf("send from an ask session to an auto session: %v", err)
	}
	if !strings.Contains(res.Reply, "[Message from asker]: ping") {
		t.Fatalf("expected sender label to be the real caller, got %q", res.Reply)
	}
}

func TestBridgeRejectsUnknownToken(t *testing.T) {
	pe := newPolicyEnv(t)
	pe.mgr.CreateTask("x", core.HarnessClaude, t.TempDir())
	wait := false
	_, err := pe.client("forged-token").SendMessage(context.Background(), SendRequest{Session: "x", Message: "hi", Wait: &wait})
	if err == nil || !strings.Contains(err.Error(), "DXH_TASK_TOKEN") {
		t.Fatalf("expected unknown token to be rejected, got %v", err)
	}
	_, err = pe.client("forged-token").SpawnSession(context.Background(), SpawnRequest{Harness: "codex", Cwd: t.TempDir()})
	if err == nil {
		t.Fatalf("expected spawn with unknown token to be rejected")
	}
}

func TestMCPForwardsSessionTokenInHeader(t *testing.T) {
	pe := newPolicyEnv(t)
	caller, _ := pe.mgr.CreateTask("mcp-caller", core.HarnessClaude, t.TempDir())
	_ = pe.mgr.SetPermissionMode(caller.ID, core.PermAsk)
	tok := pe.launch(t, caller.ID)

	hc := &http.Client{Transport: handlerRoundTripper{h: NewHandler(pe.mgr)}}
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"dxh_spawn_session","arguments":{"name":"via-mcp","harness":"codex"}}}` + "\n"
	var out strings.Builder
	if err := serveMCPWithClient(strings.NewReader(in), &out, hc, tok); err != nil {
		t.Fatal(err)
	}
	child, err := pe.mgr.ResolveTask("via-mcp")
	if err != nil {
		t.Fatalf("child not spawned: %v (%s)", err, out.String())
	}
	if child.PermissionMode != core.PermAsk {
		t.Fatalf("MCP spawn from an ask session must be ask, got %q", child.PermissionMode)
	}
}

func TestBridgeSessionAsyncSendAutoRepliesBackToCaller(t *testing.T) {
	pe := newPolicyEnv(t)
	caller, _ := pe.mgr.CreateTask("agent-a", core.HarnessClaude, t.TempDir())
	target, _ := pe.mgr.CreateTask("agent-b", core.HarnessCodex, t.TempDir())

	tok := pe.launch(t, caller.ID)
	// Wait for caller's initial launch prompt ("hello") to finish.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if snap, ok := pe.mgr.Snapshot(caller.ID); ok && snap.Task.State == core.StateIdle && len(snap.Timeline) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	waitFalse := false
	if _, err := pe.client(tok).SendMessage(context.Background(), SendRequest{
		Session: target.ID,
		Message: "please inspect schema",
		Wait:    &waitFalse,
	}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	// Target (echoAdapter) finishes its turn without calling dxh send back,
	// so dxh must automatically deliver [Reply from agent-b] back to caller.
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap, ok := pe.mgr.Snapshot(caller.ID)
		if ok {
			for _, it := range snap.Timeline {
				if it.Kind == "user" {
					if from, body, isReply, ok := core.ParseAgentMessageDetailed(it.Text); ok && isReply && from == "agent-b" && strings.Contains(body, "please inspect schema") {
						return
					}
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	snap, _ := pe.mgr.Snapshot(caller.ID)
	t.Fatalf("expected auto-reply from agent-b in agent-a timeline, got: %+v", snap.Timeline)
}
