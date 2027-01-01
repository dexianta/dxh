package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func nativeAgent(t *testing.T, url string, integrations ...IntegrationConfig) *Agent {
	t.Helper()
	cfg := Config{
		DataDir:      filepath.Join(t.TempDir(), "data"),
		LLM:          LLMConfig{BaseURL: url + "/v1", Model: "test", MaxSteps: 4},
		Integrations: integrations,
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	dirs, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	reg := NewRegistry(cfg)
	t.Cleanup(reg.Close)
	a := NewAgent(cfg, reg, st)
	t.Cleanup(func() { a.Close() })
	if _, err := a.Start(t.Context(), adapter.StartOptions{Cwd: dirs[0]}); err != nil {
		t.Fatal(err)
	}
	return a
}

func nativeToolNames(a *Agent) string {
	var names []string
	for _, tool := range a.toolSchemas() {
		names = append(names, tool["function"].(map[string]any)["name"].(string))
	}
	return strings.Join(names, " ")
}

func resultID(out string) string {
	_, suffix, _ := strings.Cut(out, "result_id=")
	id, _, _ := strings.Cut(strings.ReplaceAll(suffix, "\n", " "), " ")
	return id
}

func TestNativeLargeListTurn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("INVENTORY_TOKEN", "secret-keep-private")
	// The first record alone is larger than the old CLI limit. A clipped
	// response cannot answer either how many records or which ID was last.
	stub := `#!/bin/sh
printf '[{"token":"%s","detail":"' "$INVENTORY_TOKEN"
printf '%090000d' 0
printf '"},{"tag":"tail-only"},{"id":9007199254740993}]'
`
	if err := os.WriteFile(filepath.Join(dir, "inventory"), []byte(stub), 0755); err != nil {
		t.Fatal(err)
	}
	var steps atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []chatMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		last := req.Messages[len(req.Messages)-1]
		out, _ := last.Content.(string)
		w.Header().Set("Content-Type", "application/json")
		call := func(id, name, args string) {
			fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":%q,"type":"function","function":{"name":%q,"arguments":%q}}]}}]}`, id, name, args)
		}
		switch steps.Add(1) {
		case 1:
			call("list", "python", `{"code":"dxh.run_cli('inventory', ['list'])"}`)
		case 2:
			if last.Role != "tool" || !strings.Contains(out, "returned_items=3") || len(out) > 200 || strings.Contains(out, "tail-only") || strings.Contains(out, "secret-keep-private") {
				t.Errorf("bad preview: %.120s", out)
			}
			call("calc", "python", fmt.Sprintf(`{"code":"items=dxh.result('%s')\nprint(len(items), items[-1]['id'], items[0]['token'])"}`, resultID(out)))
		case 3:
			if out != "3 9007199254740993 [REDACTED]" {
				t.Errorf("calculation: %.200s", out)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"Three records."}}]}`)
		default:
			t.Error("unnecessary tool round")
		}
	}))
	defer srv.Close()
	a := nativeAgent(t, srv.URL, IntegrationConfig{Name: "inventory", Type: "cli", Command: "inventory", ReadOnlySubcommands: []string{"list"}, EnvPassthrough: []string{"INVENTORY_TOKEN"}})
	if err := a.runTurn(t.Context(), "Summarize inventory.", nil); err != "" {
		t.Fatal(err)
	}
	if steps.Load() != 3 {
		t.Fatalf("steps %d", steps.Load())
	}
	messages, err := a.store.ListWorkMessages(a.sessionID)
	if err != nil || len(messages) != 6 {
		t.Fatalf("history length=%d err=%v", len(messages), err)
	}
	for _, msg := range messages {
		if strings.Contains(msg.Content, "tail-only") || strings.Contains(msg.Content, "secret-keep-private") {
			t.Fatal("private or full output persisted")
		}
	}
	id := resultID(messages[2].Content)
	// Same-thread follow-up turn can reload the redacted result from the thread cache
	// without re-fetching from the CLI, while a different thread is rejected.
	out, err := runPython(t, a, new(turnResults), fmt.Sprintf("items=dxh.result(%q)\nprint(len(items), items[0]['token'])", id))
	if err != nil || out != "3 [REDACTED]" {
		t.Fatalf("same-thread disk reload: out=%q err=%v", out, err)
	}
	if _, err := a.Start(t.Context(), adapter.StartOptions{Cwd: a.cwd}); err != nil {
		t.Fatal(err)
	}
	if _, err := runPython(t, a, new(turnResults), fmt.Sprintf("print(dxh.result(%q))", id)); err == nil {
		t.Fatal("cross-thread ID accepted")
	}
}

func TestNativePythonIsolation(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	reads := new(turnResults)
	calc := func(script string) (string, error) { return runPython(t, a, reads, script) }
	out, err := calc("import math\nx = 9\nprint(math.sqrt(x))")
	if err != nil || out != "3.0" {
		t.Fatalf("calculation: %q, %v", out, err)
	}
	for _, code := range []string{"print(x)", "open('test.txt', 'w')", "import socket", "import pathlib\nprint(pathlib.Path('/').exists())", "ops.cli('list')", strings.Repeat("x", 17000)} {
		if out, err := calc(code); err == nil || out != "" {
			t.Errorf("expected refusal for %.50q, got %.100q, %v", code, out, err)
		}
	}
	if _, err := calc("while True:\n    pass"); err == nil || !strings.Contains(err.Error(), "time budget") {
		t.Fatalf("loop budget: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reads.calculate(ctx, a, "p", "print(2+2)", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestPythonPrintPreviewKeepsReturn(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	turn := new(turnResults)
	out, err := runPython(t, a, turn, "print('count', 3)\nprint('好' * 17000)\nreturn {'n':3}")
	if err != nil || !strings.HasPrefix(out, "count 3\n") || !utf8.ValidString(out) ||
		!strings.Contains(out, "Printed output clipped") || len(out) > (16<<10)+256 ||
		!strings.Contains(out, "Python result_id=e_") || turn.pending == nil {
		t.Fatalf("preview %.60q (size %d), %v", out, len(out), err)
	}
	var result map[string]int
	if err := json.Unmarshal(turn.pending.Value, &result); err != nil || result["n"] != 3 {
		t.Fatalf("return %q, %v", turn.pending.Value, err)
	}
}

func TestCompactCLIInfoAndApprovalDetail(t *testing.T) {
	body := "# Spain's economy in 2026\n\n" + strings.Repeat("Paragraph text about GDP, CPI, and jobs.\n", 100)
	args := []string{"create", "--folder", "Random", "--tags", "economics", "Spain's economy in 2026 – year-end summary", body}

	info := compactCLIInfo(args)
	if strings.ContainsAny(info, "\r\n") {
		t.Fatalf("timeline info must be single-line: %q", info)
	}
	if len([]rune(info)) > 160 {
		t.Fatalf("timeline info too long (%d runes): %q", len([]rune(info)), info)
	}
	if !strings.Contains(info, "create --folder Random --tags economics") || !strings.Contains(info, "KB)") {
		t.Fatalf("unexpected timeline info: %q", info)
	}
	if strings.Contains(info, "Paragraph text") {
		t.Fatalf("document body leaked into timeline info: %q", info)
	}

	detail := formatCLIApprovalDetail("markfile", args)
	if len([]rune(detail)) > 480 {
		t.Fatalf("approval detail too long (%d runes): %q", len([]rune(detail)), detail)
	}
	if !strings.Contains(detail, "markfile create --folder Random --tags economics") || !strings.Contains(detail, "KB)") {
		t.Fatalf("unexpected approval detail: %q", detail)
	}

	// Short commands stay verbatim.
	shortArgs := []string{"delete-block", "6c1a8c21ec0c69bbc7359ca3c53be439", "b_bd52009bd20c54f9_1"}
	if got := compactCLIInfo(shortArgs); got != strings.Join(shortArgs, " ") {
		t.Fatalf("short timeline info changed: got %q", got)
	}
	if got := formatCLIApprovalDetail("markfile", shortArgs); got != "markfile "+strings.Join(shortArgs, " ") {
		t.Fatalf("short approval detail changed: got %q", got)
	}
}

func TestNativeResultBounds(t *testing.T) {
	reads := new(turnResults)
	for _, err := range []error{validateRead("[]", true), validateRead(strings.Repeat("x", maxResultBytes+1), false), validateRead("bin\x00", false)} {
		if err == nil {
			t.Fatal("incomplete or binary input accepted")
		}
	}
	if out := reads.remember("[]", 0, ""); !strings.Contains(out, "returned_items=0") {
		t.Fatal(out)
	}
	if out := reads.remember(`{"items":[1,2],"total":200}`, 0, "items"); !strings.Contains(out, `returned_items=2 field="items"`) {
		t.Fatal(out)
	}
	if out := reads.remember("[1,", 0, ""); strings.Contains(out, "returned_items=") {
		t.Fatal(out)
	}
	if out, _ := truncateTextPreview(strings.Repeat("好", 5000), maxResultPreview); !utf8.ValidString(out) {
		t.Fatal("invalid preview")
	}
	reads.bytes = maxTurnBytes
	if out := reads.remember("[1]", 0, ""); strings.Contains(out, "result_id=") || !strings.Contains(out, "returned_items=1") {
		t.Fatal(out)
	}
}

func TestNativeWebSearch(t *testing.T) {
	const token = "trial-auth-token"
	t.Setenv("TAVILY_API_KEY", token)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/search" || r.Header.Get("Authorization") != "Bearer "+token || string(body) != `{"include_domains":["example.org"],"max_results":2,"query":"public news"}` {
			t.Errorf("unexpected request %s %s %.200s", r.Method, r.URL, body)
		}
		fmt.Fprintf(w, `{"results":[{"title":"%s","text":"%s"},{"url":"https://example.org"}]}`, token, strings.Repeat("x", maxHTTPRespBytes+2048))
	}))
	defer srv.Close()
	example, err := LoadConfigFile(filepath.Join("..", "..", "docs", "work.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ig IntegrationConfig
	for _, item := range example.Integrations {
		if item.Name == "web-search" {
			ig = item
		}
	}
	ig.BaseURL = srv.URL
	a := nativeAgent(t, "http://127.0.0.1:8080", ig)
	if names := nativeToolNames(a); strings.Contains(names, "web_search") || !a.reg.workTools().allows("web_search") || !strings.Contains(names, "python") || strings.Contains(names, "call_http") {
		t.Fatal(names)
	}
	reads := new(turnResults)
	const script = `dxh.web_search("public news",max_results=2,include_domains=["example.org"])`
	out, err := runPython(t, a, reads, script)
	if err != nil || !strings.Contains(out, `returned_items=2 field="results"`) || strings.Contains(out, token) {
		t.Fatalf("%.150s %v", out, err)
	}
	id := resultID(out)
	data, err := runPython(t, a, reads, fmt.Sprintf("hits=dxh.result(%q)['results']\nprint(hits[0]['title'],hits[1]['url'])", id))
	if err != nil || data != "[REDACTED] https://example.org" {
		t.Fatalf("%.100s %v", data, err)
	}
	for _, bad := range []string{`{"query":"x","search_depth":"advanced"}`, `{"query":"x","endpoint":"other"}`, `{"query":""}`} {
		if _, err := runPython(t, a, reads, fmt.Sprintf(`_dxh_read("web_search",%q)`, bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	ig.Endpoints[0].ReadOnly = false
	a.reg.UpdateCatalog([]IntegrationConfig{ig}, nil)
	if names := nativeToolNames(a); strings.Contains(names, "web_search") || !strings.Contains(names, "call_http") {
		t.Fatal(names)
	}
	if _, err := runPython(t, a, reads, script); err == nil {
		t.Fatal("called mutating search endpoint")
	}
	if _, err := runPython(t, a, reads, fmt.Sprintf("print(dxh.result(%q))", id)); err == nil {
		t.Fatal("stale result after config change")
	}
	if calls.Load() != 1 {
		t.Fatalf("requests=%d", calls.Load())
	}
}

func TestNativeWorkspaceInputs(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	reads := new(turnResults)
	ids := []string{}
	for _, text := range []string{`[{"n":8},{"n":9}]`, "label\n"} {
		if _, err := a.fs.WriteFile("input.txt", text); err != nil {
			t.Fatal(err)
		}
		res, err := runPython(t, a, reads, `dxh.read_file("input.txt")`)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, resultID(res))
	}
	res, err := runPython(t, a, reads, fmt.Sprintf("print(dxh.result(%q).strip(),sum(x['n'] for x in dxh.result(%q)))", ids[1], ids[0]))
	if err != nil || res != "label 17" {
		t.Fatalf("got %q %v", res, err)
	}
	for _, args := range []string{`{"path":"input.txt","start_line":1}`, `{"path":"../outside"}`} {
		if out, _ := a.executeToolCall(t.Context(), reads, "f", "read_file", args); strings.Contains(out, "result_id=") {
			t.Errorf("unexpected capture %q", out)
		}
	}
	if _, err := a.executeToolCall(t.Context(), reads, "c", "run_cli", `{"integration":"unknown","args":["read"]}`); err == nil {
		t.Fatal("unconfigured command allowed")
	}
	if names := nativeToolNames(a); strings.Contains(names, "web_search") || strings.Contains(names, "call_http") || strings.Contains(names, "run_cli") {
		t.Fatal(names)
	}
	a.SetPermissionMode(core.PermAsk)
	if out, err := a.executeToolCall(t.Context(), reads, "p", "python", `{"code":"print(6 * 7)"}`); err != nil || out != "42" {
		t.Fatalf("local math %q %v", out, err)
	}
}

func TestNativeApprovalBindsRead(t *testing.T) {
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); fmt.Fprint(w, "[]") }))
	defer api.Close()
	search := IntegrationConfig{Name: "web-search", Type: "http", BaseURL: api.URL, Endpoints: []HTTPEndpointConfig{
		{Name: "search", Path: "/search", Method: "POST", ReadOnly: true, Params: []HTTPParamConfig{{Name: "query", In: "body", Required: true}}},
		{Name: "other", Path: "/other", Method: "GET"},
	}}
	a := nativeAgent(t, "http://127.0.0.1:8080", search)
	if names := nativeToolNames(a); strings.Contains(names, "call_http") || strings.Contains(names, "web_search") || !a.reg.workTools().allows("call_http") || !a.reg.workTools().allows("web_search") {
		t.Fatal(names)
	}
	a.SetPermissionMode(core.PermAsk)
	reads := new(turnResults)
	request := func(decision string, replace bool) error {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := a.executeToolCall(ctx, reads, "s", "python", `{"code":"dxh.web_search('public news')"}`)
			done <- err
		}()
		for {
			select {
			case ev := <-a.Events():
				if ev.Type != core.EventInputRequest {
					continue
				}
				if replace {
					search.Endpoints[0].Path = "/new"
					a.reg.UpdateCatalog([]IntegrationConfig{search}, nil)
				}
				if err := a.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: decision}); err != nil {
					t.Fatal(err)
				}
			case err := <-done:
				return err
			case <-ctx.Done():
				t.Fatal("waiting for approval")
			}
		}
	}
	if err := request("deny", false); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("denied: %v", err)
	}
	if err := request("allow_once", true); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("reconfigured: %v", err)
	}
	if calls.Load() != 0 || len(reads.values) != 0 {
		t.Fatal("unauthorized result")
	}
	if err := request("allow_once", false); err != nil || calls.Load() != 1 || len(reads.values) != 1 {
		t.Fatalf("approved: %v", err)
	}
}

func TestNativeHTTPResponseLimit(t *testing.T) {
	// Even a complete-looking prefix is not a valid input when the transport
	// stopped reading at the limit.
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/read":
			fmt.Fprint(w, "[]", strings.Repeat(" ", maxResultBytes))
		case "/write":
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer api.Close()
	a := nativeAgent(t, "http://127.0.0.1:8080", IntegrationConfig{Name: "records", Type: "http", BaseURL: api.URL, Endpoints: []HTTPEndpointConfig{
		{Name: "read", Path: "/read", Method: "GET"},
		{Name: "write", Path: "/write", Method: "POST"},
	}})
	reads := new(turnResults)
	out, err := runPython(t, a, reads, `dxh.call_http("records","read")`)
	if err == nil || !strings.Contains(err.Error(), "incomplete response") || out != "" || len(reads.values) != 0 {
		t.Fatalf("incomplete reply %.120s, %v", out, err)
	}
	out, err = a.executeToolCall(t.Context(), reads, "http", "call_http", `{"integration":"records","endpoint":"write"}`)
	if err != nil || out != `{"ok":true}` || len(reads.values) != 0 {
		t.Fatalf("mutation reply %.120s, %v", out, err)
	}
}

func TestNativeToolSet(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	if names := nativeToolNames(a); names != "python write_file edit_file update_memory propose_todo update_todo update_steps ask_user" {
		t.Fatal(names)
	}
	if p := a.buildSystemPrompt(); strings.Contains(p, "vfs.") || strings.Contains(p, "ops.") || !strings.Contains(p, "dxh.result") {
		t.Fatal(p)
	}
	t.Setenv("UNSET_TEST_WEB_KEY", "")
	a.reg.UpdateCatalog([]IntegrationConfig{{Name: "web-search", Type: "http", AuthEnv: "UNSET_TEST_WEB_KEY", Endpoints: []HTTPEndpointConfig{
		{Name: "search", Path: "/search", Method: "POST", ReadOnly: true, Params: []HTTPParamConfig{{Name: "query", In: "body", Required: true}}},
	}}}, nil)
	if names := nativeToolNames(a); a.reg.workTools().allows("web_search") || a.reg.workTools().allows("call_http") || strings.Contains(names, "call_http") {
		t.Fatal(names)
	}
	if _, err := a.executeToolCall(t.Context(), new(turnResults), "x", "exec", `{"code":"print(1)"}`); err == nil {
		t.Fatal("shell tool reached from classic")
	}
}

func TestCatalogVersionMonotonicity(t *testing.T) {
	cfg := Config{
		Title:   "Catalog Order",
		DataDir: filepath.Join(t.TempDir(), "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "m"},
	}
	cfg.ApplyDefaults()
	reg := NewRegistry(cfg)
	defer reg.Close()
	v5 := IntegrationConfig{Name: "tool", Type: "cli", Command: "echo", ReadOnlySubcommands: []string{"v5"}}
	v3 := IntegrationConfig{Name: "tool", Type: "cli", Command: "echo", ReadOnlySubcommands: []string{"v3"}}
	NormalizeIntegration("", &v5)
	NormalizeIntegration("", &v3)

	reg.UpdateCatalogVersioned(5, []IntegrationConfig{v5}, nil)
	genAfterV5 := reg.CatalogGeneration()
	// Stale source generation (3 < 5) must be ignored without regressing catalog.
	reg.UpdateCatalogVersioned(3, []IntegrationConfig{v3}, nil)
	if reg.CatalogGeneration() != genAfterV5 {
		t.Fatalf("stale catalog update changed generation: %d -> %d", genAfterV5, reg.CatalogGeneration())
	}
	if _, _, _, ro, sub, err := reg.CLIConfirmationCheckSnapshot("tool", []string{"v5"}); err != nil || !ro || sub != "v5" {
		t.Fatalf("expected v5 catalog retained, got ro=%v sub=%q err=%v", ro, sub, err)
	}
}

func TestReadOnlyEndpointRules(t *testing.T) {
	for _, tc := range []struct {
		ep      HTTPEndpointConfig
		mutates bool
		valid   bool
	}{
		{HTTPEndpointConfig{}, false, true},
		{HTTPEndpointConfig{Method: "POST"}, true, true},
		{HTTPEndpointConfig{Method: "POST", ReadOnly: true}, false, true},
		{HTTPEndpointConfig{Method: "GET", Confirm: true}, true, true},
		{HTTPEndpointConfig{Method: "POST", ReadOnly: true, Confirm: true}, true, false},
		{HTTPEndpointConfig{Method: "DELETE", ReadOnly: true}, false, false},
	} {
		tc.ep.Name, tc.ep.Path = "e", "/e"
		cfg := Config{
			DataDir:      t.TempDir(),
			LLM:          LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "m"},
			Integrations: []IntegrationConfig{{Name: "api", Type: "http", BaseURL: "https://api.example.com", Endpoints: []HTTPEndpointConfig{tc.ep}}},
		}
		cfg.ApplyDefaults()
		if got := tc.ep.mutates(); got != tc.mutates {
			t.Errorf("%+v mutates = %v", tc.ep, got)
		}
		if err := cfg.Validate(); (err == nil) != tc.valid {
			t.Errorf("%+v Validate = %v", tc.ep, err)
		}
	}
}

func TestNativeResumeFiltersRemovedTools(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	history := []store.WorkMessage{
		{Role: "user", Content: "Original question"},
		{Role: "assistant", Reasoning: "old reasoning", ToolCalls: []store.WorkToolCall{{ID: "a", Name: "exec", Arguments: "{}"}}},
		{Role: "tool", ToolCallID: "a", ToolName: "exec", Content: "obsolete"},
		{Role: "assistant", ToolCalls: []store.WorkToolCall{{ID: "b", Name: "commit_changes"}, {ID: "c", Name: "python"}}},
		{Role: "tool", ToolCallID: "b", Content: "obsolete"},
		{Role: "tool", ToolCallID: "c", ToolName: "python", Content: "one file"},
		{Role: "assistant", Content: "Original answer"},
	}
	for _, message := range history {
		if err := a.persistMessage(message); err != nil {
			t.Fatal(err)
		}
	}
	got, err := a.loadHistoryMessages(a.toolSchemas())
	if err != nil || len(got) != 4 || got[0].Content != "Original question" || len(got[1].ToolCalls) != 1 || got[1].ToolCalls[0].ID != "c" || got[2].ToolCallID != "c" || got[3].Content != "Original answer" {
		t.Fatalf("history %v: %#v", err, got)
	}
	saved, err := a.store.ListWorkMessages(a.sessionID)
	if err != nil || len(saved) != len(history) {
		t.Fatal("stored history changed")
	}
	for _, name := range []string{"exec", "commit_changes"} {
		if _, err := a.executeToolCall(t.Context(), new(turnResults), "x", name, "{}"); err == nil || !strings.Contains(err.Error(), "unknown tool") {
			t.Fatalf("retired command %s: %v", name, err)
		}
	}
}

func TestJSONToolIDsSurviveResume(t *testing.T) {
	var steps atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if steps.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"tool_calls":[
				{"type":"function","function":{"name":"update_steps","arguments":"{}"}},
				{"type":"function","function":{"name":"update_steps","arguments":"{}"}}
			]}}]}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"done"}}]}`)
	}))
	defer srv.Close()
	a := nativeAgent(t, srv.URL)
	if err := a.runTurn(t.Context(), "read twice", nil); err != "" {
		t.Fatal(err)
	}
	h, err := a.loadHistoryMessages(a.toolSchemas())
	if err != nil || len(h) != 5 || len(h[1].ToolCalls) != 2 {
		t.Fatalf("resume: %v, %#v", err, h)
	}
	for i, call := range h[1].ToolCalls {
		if call.ID == "" || call.ID != h[2+i].ToolCallID || h[2].ToolCallID == h[3].ToolCallID {
			t.Fatalf("inconsistent tool IDs: %#v", h)
		}
	}
}
