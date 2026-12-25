package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/bridge"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

type cliEchoAdapter struct {
	h      core.Harness
	events chan core.Event
}

func (e *cliEchoAdapter) Harness() core.Harness     { return e.h }
func (e *cliEchoAdapter) Events() <-chan core.Event { return e.events }
func (e *cliEchoAdapter) Start(context.Context, adapter.StartOptions) (string, error) {
	return "sid-" + string(e.h), nil
}
func (e *cliEchoAdapter) Resume(context.Context, string, adapter.StartOptions) error { return nil }
func (e *cliEchoAdapter) Cancel(context.Context) error                               { return nil }
func (e *cliEchoAdapter) Respond(context.Context, core.InputDecision) error          { return nil }
func (e *cliEchoAdapter) Close() error                                               { return nil }
func (e *cliEchoAdapter) Prompt(_ context.Context, text string) error {
	go func() {
		e.events <- core.Event{Type: core.EventTextDelta, Text: string(e.h) + ": " + text}
		e.events <- core.Event{Type: core.EventTurnDone}
	}()
	return nil
}

type cliRoundTripper struct{ h http.Handler }

func (rt cliRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestBridgeCLICommands(t *testing.T) {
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
		return &cliEchoAdapter{h: h, events: make(chan core.Event, 16)}, nil
	})

	parent, err := mgr.CreateTask("main-agent", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Simulate running inside the parent dxh session.
	t.Setenv("DXH_TASK_ID", parent.ID)
	t.Setenv("DXH_SESSION_NAME", parent.Name)

	client := bridge.NewClientWithHTTP(&http.Client{
		Transport: cliRoundTripper{h: bridge.NewHandler(mgr)},
	})

	// 1. Spawn child codex session with flags AFTER positional arguments.
	var out bytes.Buffer
	if err := runBridgeSpawn(client, []string{"codex", "review", "auth.go", "--name", "codex-rev", "--wait"}, nil, &out); err != nil {
		t.Fatalf("runBridgeSpawn: %v", err)
	}
	if !strings.Contains(out.String(), "Spawned codex-rev (codex") || !strings.Contains(out.String(), "codex: ") {
		t.Fatalf("unexpected spawn output:\n%s", out.String())
	}

	// 2. List sessions as a tree with current session marked by '*'.
	out.Reset()
	if err := runBridgeSessions(client, nil, &out); err != nil {
		t.Fatalf("runBridgeSessions: %v", err)
	}
	if !strings.Contains(out.String(), "* main-agent") || !strings.Contains(out.String(), "└─ codex-rev") {
		t.Fatalf("expected parent '*' and tree child in sessions output:\n%s", out.String())
	}

	// 3. Send message reading body from stdin ('-') and auto-populating From from DXH_SESSION_NAME.
	out.Reset()
	if err := runBridgeSend(client, []string{"codex-rev", "-"}, strings.NewReader("double check edge cases"), &out); err != nil {
		t.Fatalf("runBridgeSend: %v", err)
	}
	if !strings.Contains(out.String(), "[Message from main-agent]: double check edge cases") {
		t.Fatalf("expected auto-attributed reply, got:\n%s", out.String())
	}

	// 4. Send async (--no-wait after positional args).
	out.Reset()
	if err := runBridgeSend(client, []string{"codex-rev", "ping", "--no-wait"}, nil, &out); err != nil {
		t.Fatalf("runBridgeSend --no-wait: %v", err)
	}
	if !strings.Contains(out.String(), "Sent to codex-rev (codex)") {
		t.Fatalf("unexpected async send output:\n%s", out.String())
	}

	// 5. Read session as JSON (--limit and --json after positional arg).
	out.Reset()
	if err := runBridgeRead(client, []string{"codex-rev", "--limit", "6", "--json"}, &out); err != nil {
		t.Fatalf("runBridgeRead: %v", err)
	}
	var readResp bridge.ReadResponse
	if err := json.Unmarshal(out.Bytes(), &readResp); err != nil {
		t.Fatalf("invalid JSON from read: %v\n%s", err, out.String())
	}
	if readResp.Session != "codex-rev" || len(readResp.Items) == 0 {
		t.Fatalf("unexpected read JSON: %+v", readResp)
	}
}

func TestBridgeCLITopicsAndHQAlias(t *testing.T) {
	if !isKnownSubcommand("topics") {
		t.Fatal("topics must take precedence over a directory of the same name")
	}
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
	dir := t.TempDir()
	client := bridge.NewClientWithHTTP(&http.Client{Transport: cliRoundTripper{h: bridge.NewHandler(mgr)}})
	var out bytes.Buffer
	if err := runBridgeSpawn(client, []string{"codex", "--no-parent", "--name", "worker", "--cwd", dir, "--topic", "Auth OAuth", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	var spawned bridge.SpawnResponse
	if err := json.Unmarshal(out.Bytes(), &spawned); err != nil || spawned.ID == "" {
		t.Fatal(out.String(), err)
	}
	for _, test := range []struct {
		alias bool
		args  []string
		want  string
	}{
		{false, []string{"--json"}, spawned.ID},
		{false, []string{"list", "--status", "active", "--json"}, spawned.ID},
		{false, []string{"set", "auth-oauth", "--title", "OAuth", "--status", "blocked", "--summary", "Needs review",
			"--next", "Confirm expiry", "--decision", "Use PKCE", "--decision", "Require TLS", "--question", "Which provider?",
			"--ref", "auth.md", "--keyword", "login", "--task", "other-task", "--json"}, "Require TLS"},
		{false, []string{"log", "auth-oauth", "Tag v0.6.12", "--kind", "milestone", "--details", "Published release", "--json"}, "Tag v0.6.12"},
		{false, []string{"show", "auth-oauth", "--json"}, "Published release"},
		{false, []string{"search", "v0.6.12", "--limit", "1", "--json"}, "Tag v0.6.12"},
		{false, []string{"index", "--json"}, "[blocked] auth-oauth"},
		{true, []string{"topics", "--status", "blocked", "--json"}, spawned.ID},
		{true, []string{"topic", "set", "auth-oauth", "--summary", "Ready for staging", "--json"}, "Ready for staging"},
		{true, []string{"show", "auth-oauth", "--json"}, "Ready for staging"},
		{true, []string{"search", "v0.6.12", "--limit", "1", "--json"}, "Tag v0.6.12"},
		{true, []string{"log", "auth-oauth", "Staging starts Monday", "--json"}, "Staging starts Monday"},
		{true, []string{"index", "--json"}, "[blocked] auth-oauth"},
	} {
		out.Reset()
		run := runBridgeTopics
		if test.alias {
			run = runBridgeHQ
		}
		if err := run(client, append(test.args, "--cwd", dir), &out); err != nil {
			t.Fatal(test.args, err)
		}
		if !json.Valid(out.Bytes()) || !strings.Contains(out.String(), test.want) {
			t.Fatalf("%v: %s", test.args, out.String())
		}
	}
}
