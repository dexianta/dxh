package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

type echoAdapter struct {
	h         core.Harness
	events    chan core.Event
	lastEnv   []string
	lastPerms core.ProviderPermissions
}

func (e *echoAdapter) Harness() core.Harness     { return e.h }
func (e *echoAdapter) Events() <-chan core.Event { return e.events }
func (e *echoAdapter) Start(_ context.Context, opts adapter.StartOptions) (string, error) {
	e.lastEnv = append([]string(nil), opts.Env...)
	e.lastPerms = opts.Permissions
	return "sid-" + string(e.h), nil
}
func (e *echoAdapter) Resume(_ context.Context, _ string, opts adapter.StartOptions) error {
	e.lastEnv = append([]string(nil), opts.Env...)
	e.lastPerms = opts.Permissions
	return nil
}
func (e *echoAdapter) Cancel(context.Context) error                      { return nil }
func (e *echoAdapter) Respond(context.Context, core.InputDecision) error { return nil }
func (e *echoAdapter) Close() error                                      { return nil }
func (e *echoAdapter) Prompt(_ context.Context, text string) error {
	go func() {
		e.events <- core.Event{Type: core.EventTextDelta, Text: "codex-reply: " + text}
		e.events <- core.Event{Type: core.EventTurnDone}
	}()
	return nil
}

type handlerRoundTripper struct{ h http.Handler }

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestBridgeMCPCrossHarnessMessaging(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &echoAdapter{h: h, events: make(chan core.Event, 16)}, nil
	})

	parent, _ := mgr.CreateTask("auth-fix", core.HarnessAgy, t.TempDir())

	client := &http.Client{Transport: handlerRoundTripper{h: NewHandler(mgr)}}

	// Drive MCP stdio: initialize -> tools/list -> dxh_spawn_session (codex child with wait=true) -> dxh_list_sessions
	inLines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"dxh_spawn_session","arguments":{"name":"review","harness":"codex","parent_session":"auth-fix","prompt":"check diff","wait":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"dxh_list_sessions","arguments":{}}}`,
	}
	var out bytes.Buffer
	if err := serveMCPWithClient(strings.NewReader(strings.Join(inLines, "\n")+"\n"), &out, client, ""); err != nil {
		t.Fatalf("serveMCPWithClient: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 MCP responses, got %d:\n%s", len(lines), out.String())
	}

	// Verify spawn response contains codex reply
	if !strings.Contains(lines[2], "codex-reply:") || !strings.Contains(lines[2], "check diff") {
		t.Fatalf("expected codex reply in spawn response, got: %s", lines[2])
	}

	// Verify child session linked to parent in list_sessions
	var listResp map[string]any
	if err := json.Unmarshal([]byte(lines[3]), &listResp); err != nil {
		t.Fatalf("unmarshal list resp: %v", err)
	}
	if !strings.Contains(lines[3], parent.ID) || !strings.Contains(lines[3], "review") {
		t.Fatalf("expected parent link %s and child 'review' in list_sessions: %s", parent.ID, lines[3])
	}
}

func TestBridgeClientAndEnvInjection(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()
	mgr.SetBridgeSocketPath("/tmp/test-dxh.sock")

	var lastAdapter *echoAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		a := &echoAdapter{h: h, events: make(chan core.Event, 16)}
		lastAdapter = a
		return a, nil
	})

	parent, err := mgr.CreateTask("planner", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	cli := NewClientWithHTTP(&http.Client{Transport: handlerRoundTripper{h: NewHandler(mgr)}})
	ctx := context.Background()

	// Spawn a child codex session and wait for its reply.
	spawned, err := cli.SpawnSession(ctx, SpawnRequest{
		Name:          "reviewer",
		Harness:       "codex",
		ParentSession: parent.ID,
		Prompt:        "check auth.go",
		Wait:          true,
	})
	if err != nil {
		t.Fatalf("SpawnSession: %v", err)
	}
	if spawned.Name != "reviewer" || spawned.Harness != core.HarnessCodex {
		t.Fatalf("unexpected spawn result: %+v", spawned)
	}
	if !strings.Contains(spawned.Reply, "codex-reply:") || !strings.Contains(spawned.Reply, "check auth.go") {
		t.Fatalf("expected codex reply, got: %q", spawned.Reply)
	}

	// Verify DXH_TASK_ID, DXH_SESSION_NAME, and DXH_BRIDGE_SOCK were injected into the spawned adapter.
	if lastAdapter == nil {
		t.Fatalf("expected adapter to be instantiated")
	}
	envJoined := strings.Join(lastAdapter.lastEnv, "\n")
	for _, want := range []string{
		"DXH_TASK_ID=" + spawned.ID,
		"DXH_SESSION_NAME=reviewer",
		"DXH_BRIDGE_SOCK=/tmp/test-dxh.sock",
	} {
		if !strings.Contains(envJoined, want) {
			t.Fatalf("expected %q in adapter env, got:\n%s", want, envJoined)
		}
	}

	// ListSessions should return both parent and child linked by ParentTaskID.
	list, err := cli.ListSessions(ctx)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(list.Sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(list.Sessions))
	}
	foundChild := false
	for _, s := range list.Sessions {
		if s.ID == spawned.ID && s.ParentTaskID == parent.ID {
			foundChild = true
		}
	}
	if !foundChild {
		t.Fatalf("expected child %s linked to parent %s in %+v", spawned.ID, parent.ID, list.Sessions)
	}

	// SendMessage should deliver message and return reply.
	waitTrue := true
	sent, err := cli.SendMessage(ctx, SendRequest{
		Session: "reviewer",
		From:    "planner",
		Message: "also check tests",
		Wait:    &waitTrue,
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if !strings.Contains(sent.Reply, "[Message from planner]: also check tests") {
		t.Fatalf("unexpected send reply: %+v", sent)
	}

	// ReadSession should return recent timeline entries.
	readResp, err := cli.ReadSession(ctx, "reviewer", 10)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	if readResp.Session != "reviewer" || len(readResp.Items) < 2 {
		t.Fatalf("unexpected ReadSession response: %+v", readResp)
	}
}

func TestBridgeSpawnWithParentHonorsExplicitCwdAndInheritsAsk(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	parentDir := t.TempDir()
	customDir := t.TempDir()
	parent, err := mgr.CreateTask("ask-parent", core.HarnessAgy, parentDir)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SetPermissionMode(parent.ID, core.PermAsk); err != nil {
		t.Fatalf("SetPermissionMode: %v", err)
	}

	cli := NewClientWithHTTP(&http.Client{Transport: handlerRoundTripper{h: NewHandler(mgr)}})

	spawned, err := cli.SpawnSession(context.Background(), SpawnRequest{
		Name:          "custom-cwd-child",
		Harness:       "codex",
		ParentSession: parent.ID,
		Cwd:           customDir,
	})
	if err != nil {
		t.Fatalf("SpawnSession: %v", err)
	}
	if spawned.Cwd != customDir {
		t.Fatalf("expected explicit --cwd %q honored with parent_session, got %q", customDir, spawned.Cwd)
	}
	snap, ok := mgr.Snapshot(spawned.ID)
	if !ok || snap.Task.PermissionMode != core.PermAsk {
		t.Fatalf("expected child spawned from PermAsk parent to inherit PermAsk, got ok=%v mode=%q", ok, snap.Task.PermissionMode)
	}
}

func TestBridgeHQTopicsAndMCP(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetBridgeSocketPath("/tmp/test-dxh.sock")
	var launched *echoAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		launched = &echoAdapter{h: h, events: make(chan core.Event, 16)}
		return launched, nil
	})
	dir := t.TempDir()
	parent, err := mgr.CreateTask("Planning HQ", core.HarnessCodex, dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, _, err := mgr.SendAgentMessage(ctx, "", parent.ID, "plan", true); err != nil {
		t.Fatal(err)
	}
	token := ""
	for _, pair := range launched.lastEnv {
		if value, ok := strings.CutPrefix(pair, TokenEnv+"="); ok {
			token = value
		}
	}
	if token == "" {
		t.Fatal("adapter did not receive a bridge token")
	}

	httpClient := &http.Client{Transport: handlerRoundTripper{h: NewHandler(mgr)}}
	client := NewClientWithHTTP(httpClient).WithToken(token)
	child, err := client.SpawnSession(ctx, SpawnRequest{Harness: "codex", ParentSession: parent.ID, TopicSlug: "  Auth OAuth  "})
	if err != nil {
		t.Fatal(err)
	}
	topics, err := client.HQTopics(ctx, "", "active")
	if err != nil || len(topics) != 1 || topics[0].ProjectRoot != dir || topics[0].Slug != "auth-oauth" ||
		len(topics[0].TaskIDs) != 1 || topics[0].TaskIDs[0] != child.ID {
		t.Fatal(topics, err)
	}

	call := func(tool string, args map[string]any, out any) {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		result, failed := callBridgeTool(httpClient, token, tool, raw)
		if failed {
			t.Fatalf("%s: %s", tool, result)
		}
		if err := json.Unmarshal([]byte(result), out); err != nil {
			t.Fatal(result, err)
		}
	}
	var topic core.HQTopic
	call("dxh_hq_topic_set", map[string]any{"slug": "auth-oauth", "status": "blocked", "summary": "Check v0.6.12", "add_decisions": []string{"Use PKCE"}}, &topic)
	if topic.Status != core.HQTopicBlocked || topic.Summary != "Check v0.6.12" || len(topic.Decisions) != 1 || len(topic.TaskIDs) != 1 {
		t.Fatal(topic)
	}
	var log core.HQTopicEntry
	call("dxh_hq_log", map[string]any{"topic_slug": "auth-oauth", "summary": "Run /hq", "kind": "decision", "details": "Release v0.6.12"}, &log)
	if log.ID == 0 || log.Actor != parent.Name || log.TaskID != parent.ID {
		t.Fatal(log)
	}
	var show HQTopicResponse
	call("dxh_hq_show", map[string]any{"slug": "auth-oauth"}, &show)
	if show.Topic.EntryCount != 1 || len(show.Entries) != 1 || show.Entries[0] != log {
		t.Fatal(show)
	}
	var hits []core.HQSearchHit
	call("dxh_hq_search", map[string]any{"q": "v0.6.12", "limit": 1}, &hits)
	if len(hits) != 1 || len(hits[0].Entries) != 1 || hits[0].Topic.Slug != topic.Slug {
		t.Fatal(hits)
	}
	var index HQIndexResponse
	call("dxh_hq_index", map[string]any{}, &index)
	if index.ProjectRoot != dir || !strings.Contains(index.Index, "[blocked] auth-oauth") {
		t.Fatal(index)
	}
	if list, err := client.HQTopics(ctx, "", "done"); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if list, err := client.HQTopics(ctx, t.TempDir(), "all"); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if _, err := client.HQTopics(ctx, "", "unknown"); err == nil {
		t.Fatal("invalid status accepted")
	}
	if _, err := client.WithToken("invalid").HQIndex(ctx, dir); err == nil {
		t.Fatal("invalid bridge token accepted")
	}

	var spawned SpawnResponse
	call("dxh_spawn_session", map[string]any{
		"harness": "codex", "parent_session": parent.ID, "name": "Second worker", "topic": "auth-oauth",
	}, &spawned)
	updated, err := client.HQShow(ctx, "", "auth-oauth")
	if err != nil || updated.Topic.Status != core.HQTopicBlocked || len(updated.Topic.TaskIDs) != 2 || spawned.ID == "" {
		t.Fatal(updated, spawned, err)
	}
}

func TestBridgeReadArchivedHQ(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &echoAdapter{h: h, events: make(chan core.Event, 16)}, nil
	})
	task, err := mgr.CreateTask("HQ", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := task.ID
	if err := mgr.SaveSetting(core.HQRootPrefix+root, "1"); err != nil {
		t.Fatal(err)
	}
	client := NewClientWithHTTP(&http.Client{Transport: handlerRoundTripper{h: NewHandler(mgr)}})
	ctx := context.Background()
	if _, err := client.SendMessage(ctx, SendRequest{Session: root, Message: "saved transcript"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		snap, _ := mgr.Snapshot(root)
		if snap.HQTurnComplete() && snap.LastAssistant != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("HQ turn did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	fresh, err := hq.ClearFresh(mgr, root, nil, nil)
	if err != nil || fresh == "" {
		t.Fatal(fresh, err)
	}
	res, err := client.ReadSession(ctx, root, 12)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) < 2 || !strings.Contains(res.Items[len(res.Items)-1].Text, "saved transcript") {
		t.Fatal(res)
	}
	if _, err := client.SendMessage(ctx, SendRequest{Session: root, Message: "second prompt"}); err == nil {
		t.Fatal("archived session accepted a prompt")
	}
}

func TestCallBridgeToolOmitsNullQueryParams(t *testing.T) {
	var gotQuery string
	rt := handlerRoundTripper{h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})}
	hc := &http.Client{Transport: rt}
	out, isErr := callBridgeTool(hc, "", "dxh_hq_search", json.RawMessage(`{"q":"oauth","project":null,"limit":null}`))
	if isErr {
		t.Fatalf("unexpected error: %s", out)
	}
	if strings.Contains(gotQuery, "nil") || strings.Contains(gotQuery, "project=") || strings.Contains(gotQuery, "limit=") {
		t.Fatalf("null JSON fields leaked into query string: %q", gotQuery)
	}
	if gotQuery != "q=oauth" {
		t.Fatalf("got query %q, want %q", gotQuery, "q=oauth")
	}
}
