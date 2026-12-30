package work

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestConfigLoadAndStrictValidation(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "work.json")
	if err := os.WriteFile(cfgPath, []byte(ExampleConfigJSON()), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfigFile(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate example config: %v", err)
	}
	if cfg.LLM.ChatCompletionsURL() != "http://localhost:8000/v1/chat/completions" {
		t.Fatalf("unexpected completions URL: %q", cfg.LLM.ChatCompletionsURL())
	}

	// Reject unknown fields (such as an accidentally embedded api_key secret).
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"llm":{"base_url":"http://localhost:8000/v1","model":"deepseek-chat","api_key":"sk-nope"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfigFile(badPath); err == nil {
		t.Fatal("expected unknown field api_key to be rejected")
	}
}

func TestWorkspaceFSJailsPathsAndSymlinks(t *testing.T) {
	project := t.TempDir()
	outside := t.TempDir()
	secretFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretFile, filepath.Join(project, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	wfs, err := NewWorkspaceFS(project)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wfs.WriteFile("reports/q4.md", "# Q4 Report\nRevenue up 18%\n"); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := wfs.EditFile("reports/q4.md", "18%", "22%"); err != nil {
		t.Fatalf("EditFile: %v", err)
	}
	got, err := wfs.ReadFile("reports/q4.md", 1, 10)
	if err != nil || !strings.Contains(got, "22%") {
		t.Fatalf("ReadFile = (%q, %v)", got, err)
	}
	hits, err := wfs.SearchFiles("revenue", "")
	if err != nil || !strings.Contains(hits, `"path":"reports/q4.md","line":2`) {
		t.Fatalf("SearchFiles = (%q, %v)", hits, err)
	}
	// Traversal, hidden dotfiles, and symlink escapes must all be rejected.
	for _, bad := range []string{"../secret.txt", "/etc/passwd", ".env", "escape.txt"} {
		if _, err := wfs.ReadFile(bad, 1, 10); err == nil {
			t.Fatalf("expected ReadFile(%q) to be rejected", bad)
		}
	}
}

func TestAgentLoopDeepSeekStreamSkillCLIConfirmAndResume(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	skillDir := filepath.Join(dir, "skills", "markfile")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MARKFILE_TOKEN", "srv-secret-42")
	t.Setenv("UNRELATED_SECRET", "must-not-leak")

	// Stub markfile CLI verifying env_passthrough and no leaked unrelated secrets.
	stub := `#!/bin/sh
if [ -n "$UNRELATED_SECRET" ]; then echo "LEAKED" >&2; exit 2; fi
if [ "$MARKFILE_TOKEN" != "srv-secret-42" ]; then echo "MISSING_TOKEN" >&2; exit 3; fi
case "$1" in
  search)
    echo "MF-101 | Q4 Vendor Renewal | Due Jan 5"
    ;;
  update)
    echo "Updated $2"
    ;;
  *)
    echo "unknown" >&2
    exit 1
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "markfile"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	skillMD := "---\nname: markfile\ndescription: Query and update Markfile records\n---\nUse `markfile search <query>` to find records.\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMD), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mock DeepSeek OpenAI-compatible SSE server:
	// Turn 1 call 1: streams reasoning_content + tool calls read_skill("markfile") and run_cli("markfile", ["search", "Q4"])
	// Turn 1 call 2: calls write_file("q4-summary.md", ...) and confirm-gated run_cli("markfile", ["update", "MF-101"])
	// Turn 1 call 3: streams final prose answer referencing [q4-summary.md](q4-summary.md)
	var step atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := step.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		send := func(obj any) {
			b, _ := json.Marshal(obj)
			fmt.Fprintf(w, "data: %s\n\n", b)
			if flusher != nil {
				flusher.Flush()
			}
		}
		switch n {
		case 1:
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "Let me read the markfile skill first."}}}})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
				map[string]any{"index": 0, "id": "call_1", "function": map[string]any{"name": "python", "arguments": `{"code":"print(dxh.read_skill('markfile'))"}`}},
				map[string]any{"index": 1, "id": "call_2", "function": map[string]any{"name": "python", "arguments": `{"code":"print(dxh.run_cli('markfile',['search','Q4']))"}`}},
			}}}}})
		case 2:
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
				map[string]any{"index": 0, "id": "call_3", "function": map[string]any{"name": "write_file", "arguments": `{"path":"q4-summary.md","content":"# Q4 Summary\n- MF-101 Vendor Renewal\n"}`}},
				map[string]any{"index": 1, "id": "call_4", "function": map[string]any{"name": "run_cli", "arguments": `{"integration":"markfile","args":["update","MF-101"]}`}},
			}}}}})
		default:
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "Done! Created [q4-summary.md](q4-summary.md) and updated MF-101."}}}})
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	cfg := Config{
		Title:   "Acme Work",
		DataDir: filepath.Join(dir, "data"),
		LLM: LLMConfig{
			BaseURL: srv.URL + "/v1",
			Model:   "deepseek-reasoner",
		},
		SkillsDirs: []string{filepath.Join(dir, "skills")},
		Integrations: []IntegrationConfig{{
			Name:                "markfile",
			Label:               "Markfile",
			Description:         "Query Markfile records",
			Type:                "cli",
			Command:             "markfile",
			Skill:               filepath.Join(skillDir, "SKILL.md"),
			ReadOnlySubcommands: []string{"search"},
			ConfirmSubcommands:  []string{"update"},
			EnvPassthrough:      []string{"MARKFILE_TOKEN"},
		}},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatalf("EnsureProjects: %v", err)
	}
	reg := NewRegistry(cfg)
	statuses := reg.Statuses()
	if len(statuses) != 1 || !statuses[0].Ready || !statuses[0].HasSkill {
		t.Fatalf("unexpected integration statuses: %+v", statuses)
	}
	// Disallowed subcommand must be blocked cleanly.
	if _, err := reg.RunCLI(t.Context(), "markfile", []string{"delete", "MF-101"}, dir); err == nil {
		t.Fatal("expected disallowed subcommand delete to fail")
	}

	st, err := store.Open(filepath.Join(dir, "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	projectDir := projects[0]
	ag := NewAgent(cfg, reg, st)
	defer ag.Close()

	sid, err := ag.Start(t.Context(), adapter.StartOptions{Cwd: projectDir})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := ag.Prompt(t.Context(), "Check Q4 Markfile items and summarize"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var gotThought, gotText strings.Builder
	var sawConfirm bool
	deadline := time.After(5 * time.Second)
loop:
	for {
		select {
		case ev := <-ag.Events():
			switch ev.Type {
			case core.EventThinkDelta:
				gotThought.WriteString(ev.Text)
			case core.EventTextDelta:
				gotText.WriteString(ev.Text)
			case core.EventInputRequest:
				sawConfirm = true
				if err := ag.Respond(t.Context(), core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"}); err != nil {
					t.Fatalf("Respond: %v", err)
				}
			case core.EventTurnDone:
				break loop
			case core.EventError:
				t.Fatalf("unexpected EventError: %s", ev.Error)
			}
		case <-deadline:
			t.Fatal("timed out waiting for work agent turn")
		}
	}

	if !sawConfirm {
		t.Fatal("expected confirmation prompt for confirm_subcommands=update")
	}
	if !strings.Contains(gotThought.String(), "markfile skill") {
		t.Fatalf("expected DeepSeek reasoning_content delta, got %q", gotThought.String())
	}
	if !strings.Contains(gotText.String(), "[q4-summary.md](q4-summary.md)") {
		t.Fatalf("expected generated file link in final answer, got %q", gotText.String())
	}
	rawOut, err := os.ReadFile(filepath.Join(projectDir, "q4-summary.md"))
	if err != nil || !strings.Contains(string(rawOut), "MF-101") {
		t.Fatalf("generated workspace file missing/bad: %q err=%v", string(rawOut), err)
	}

	// Verify persisted SQLite history survives resume.
	msgs, err := st.ListWorkMessages(sid)
	if err != nil || len(msgs) < 6 {
		t.Fatalf("expected persisted work_messages in SQLite, got %d (err=%v)", len(msgs), err)
	}
}

func TestSecurityHardeningCLIHTTPSkillsAndLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script fixture")
	}
	dir := t.TempDir()

	// 1. Private ~/.dxh data_dir and empty CLI allowlists must fail validation.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		badHomeCfg := Config{
			DataDir: filepath.Join(home, ".dxh", "work"),
			LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "m"},
		}
		badHomeCfg.ApplyDefaults()
		if err := badHomeCfg.Validate(); err == nil {
			t.Fatal("expected ~/.dxh/work data_dir to be rejected")
		}
	}
	emptyCLICfg := Config{
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "m"},
		Integrations: []IntegrationConfig{{
			Name: "tool", Type: "cli", Command: "echo",
		}},
	}
	emptyCLICfg.ApplyDefaults()
	if err := emptyCLICfg.Validate(); err == nil {
		t.Fatal("expected CLI integration with empty allow_subcommands to fail validation")
	}

	// 2. CLI: block flag smuggling, isolate HOME, redact env_passthrough secrets.
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cliScript := filepath.Join(binDir, "toolcli")
	if err := os.WriteFile(cliScript, []byte("#!/bin/sh\necho \"HOME=$HOME TOKEN=$TOOL_SECRET\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOOL_SECRET", "super-secret-value-12345")

	// 3. HTTP: block undeclared params, path traversal, cross-origin redirects; redact auth token.
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "redirected")
	}))
	defer otherSrv.Close()
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redir" {
			http.Redirect(w, r, otherSrv.URL+"/steal", http.StatusFound)
			return
		}
		fmt.Fprintf(w, "ok %s auth=%s", r.URL.Path, r.Header.Get("Authorization"))
	}))
	defer apiSrv.Close()
	t.Setenv("API_TOKEN", "api-bearer-secret-999")

	// 4. Skill with mismatched frontmatter name still registers under integration alias,
	// and rejects hidden files and symlinks.
	skDir := filepath.Join(dir, "skills", "custom-frontmatter")
	if err := os.MkdirAll(skDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skDir, "SKILL.md"), []byte("---\nname: different-name\ndescription: Custom desc\n---\nBody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skDir, ".secret"), []byte("hidden"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://127.0.0.1:1/v1", Model: "m"},
		Integrations: []IntegrationConfig{
			{
				Name:             "toolcli",
				Type:             "cli",
				Command:          cliScript,
				Skill:            filepath.Join(skDir, "SKILL.md"),
				AllowSubcommands: []string{"show"},
				EnvPassthrough:   []string{"TOOL_SECRET"},
			},
			{
				Name:    "crm",
				Type:    "http",
				BaseURL: apiSrv.URL,
				AuthEnv: "API_TOKEN",
				Endpoints: []HTTPEndpointConfig{
					{Name: "get", Method: "GET", Path: "/items/{id}", Params: []HTTPParamConfig{{Name: "id", In: "path", Required: true}}},
					{Name: "redir", Method: "GET", Path: "/redir"},
				},
			},
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatalf("EnsureProjects: %v", err)
	}
	reg := NewRegistry(cfg)

	// Skill alias registered under integration name "toolcli" despite frontmatter "different-name".
	if !reg.Skills().Has("toolcli") {
		t.Fatal("expected integration skill to register under integration alias 'toolcli'")
	}
	if _, err := reg.Skills().Read("toolcli", ".secret"); err == nil {
		t.Fatal("expected hidden skill resource .secret to be rejected")
	}

	// Flag smuggling before subcommand must fail.
	if _, _, _, err := reg.CLIConfirmationCheck("toolcli", []string{"--config", "/etc/passwd", "show"}); err == nil {
		t.Fatal("expected leading flag smuggling before subcommand to be rejected")
	}
	// CLI runs with isolated HOME = projectDir and redacts TOOL_SECRET.
	out, err := reg.RunCLI(t.Context(), "toolcli", []string{"show"}, projects[0])
	if err != nil {
		t.Fatalf("RunCLI show: %v", err)
	}
	if strings.Contains(out, "super-secret-value-12345") {
		t.Fatalf("expected TOOL_SECRET to be redacted from CLI output, got %q", out)
	}
	if !strings.Contains(out, "HOME="+projects[0]) {
		t.Fatalf("expected isolated HOME=%s, got %q", projects[0], out)
	}

	// HTTP: undeclared param rejected, path traversal rejected, cross-origin redirect blocked, auth redacted.
	if _, err := reg.CallHTTP(t.Context(), "crm", "get", map[string]any{"id": "1", "evil": "2"}); err == nil {
		t.Fatal("expected undeclared HTTP param to be rejected")
	}
	if _, err := reg.CallHTTP(t.Context(), "crm", "get", map[string]any{"id": "../admin"}); err == nil {
		t.Fatal("expected dot-segment path param to be rejected")
	}
	if _, err := reg.CallHTTP(t.Context(), "crm", "redir", nil); err == nil {
		t.Fatal("expected cross-origin HTTP redirect to be blocked")
	}
	httpOut, err := reg.CallHTTP(t.Context(), "crm", "get", map[string]any{"id": "42"})
	if err != nil {
		t.Fatalf("CallHTTP get: %v", err)
	}
	if strings.Contains(httpOut, "api-bearer-secret-999") {
		t.Fatalf("expected API_TOKEN to be redacted from HTTP response, got %q", httpOut)
	}
	confStr := reg.FormatHTTPConfirmation(cfg.Integrations[1], cfg.Integrations[1].Endpoints[0], map[string]any{"id": "42", "api_key": "xyz"})
	if strings.Contains(confStr, "xyz") || !strings.Contains(confStr, "id=42") {
		t.Fatalf("unexpected FormatHTTPConfirmation: %q", confStr)
	}

	// 5. repairHistoryMessages repairs leading orphan tool messages and unmatched assistant tool_calls.
	repaired := repairHistoryMessages([]chatMessage{
		{Role: "tool", ToolCallID: "orphan-0", Content: "stale"},
		{Role: "user", Content: "hi"},
		{Role: "assistant", ToolCalls: []openAIToolCall{{ID: "call-1", Type: "function", Function: openAIToolFunction{Name: "read_file"}}}},
		{Role: "user", Content: "next"},
	})
	if len(repaired) != 4 || repaired[0].Role != "user" || repaired[2].Role != "tool" || repaired[2].ToolCallID != "call-1" {
		t.Fatalf("unexpected repaired history: %+v", repaired)
	}

	// 6. Failed LLM turn must emit EventTurnDone with Error and end in StateError (not StateIdle).
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
	}))
	defer failSrv.Close()
	failCfg := cfg
	failCfg.LLM.BaseURL = failSrv.URL + "/v1"
	st, err := store.Open(filepath.Join(dir, "fail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ag := NewAgent(failCfg, reg, st)
	defer ag.Close()
	if _, err := ag.Start(t.Context(), adapter.StartOptions{Cwd: projects[0]}); err != nil {
		t.Fatal(err)
	}
	if err := ag.Prompt(t.Context(), "trigger error"); err != nil {
		t.Fatal(err)
	}
	var turnDoneErr string
	var finalState core.TaskState
	deadline := time.After(5 * time.Second)
	gotDone := false
	for !gotDone {
		select {
		case ev := <-ag.Events():
			if ev.Type == core.EventTurnDone {
				turnDoneErr = ev.Error
				gotDone = true
			}
			if ev.Type == core.EventStateChanged {
				finalState = ev.State
			}
		case <-deadline:
			t.Fatal("timeout waiting for failed turn")
		}
	}
	// Drain the immediate deferred StateError event.
	select {
	case ev := <-ag.Events():
		if ev.Type == core.EventStateChanged {
			finalState = ev.State
		}
	case <-time.After(500 * time.Millisecond):
	}
	if turnDoneErr == "" {
		t.Fatal("expected EventTurnDone.Error to be populated on LLM failure")
	}
	if finalState != core.StateError {
		t.Fatalf("expected final state StateError, got %q", finalState)
	}
}

func TestMultiWordCLISubcommands(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{
		DataDir: dir,
		LLM:     LLMConfig{BaseURL: "http://127.0.0.1:8000/v1", Model: "test"},
		Integrations: []IntegrationConfig{{
			Name:               "markfile",
			Type:               "cli",
			Command:            "markfile",
			AllowSubcommands:   []string{"ls", "sheet read", "sheet tabs", "base row get"},
			ConfirmSubcommands: []string{"sheet set", "base row", "base row delete"},
		}},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate failed for multi-word subcommands: %v", err)
	}
	reg := NewRegistry(cfg)

	cases := []struct {
		args    []string
		confirm bool
		wantErr bool
	}{
		{[]string{"ls", "docs"}, false, false},
		{[]string{"sheet", "read", "doc-budget-1"}, false, false},
		{[]string{"sheet", "tabs", "doc-budget-1"}, false, false},
		{[]string{"sheet", "set", "doc-budget-1", "A1", "10"}, true, false},
		// Longest prefix wins: "base row get" (3 tokens) overrides "base row" (2 tokens).
		{[]string{"base", "row", "get", "b1", "r1"}, false, false},
		{[]string{"base", "row", "delete", "b1", "r1"}, true, false},
		{[]string{"base", "row", "add", "b1"}, true, false},
		// Unmatched, flag-smuggled, or absolute host paths outside workspace must be rejected.
		{[]string{"sheet", "create", "x.sheet"}, false, true},
		{[]string{"sheet", "read", "/etc/passwd"}, false, true},
		{[]string{"--raw", "sheet", "read", "doc-budget-1"}, false, true},
		{[]string{"sheet", "--flag", "read"}, false, true},
		{[]string{"delete", "doc-x"}, false, true},
	}
	for _, tc := range cases {
		_, conf, _, err := reg.CLIConfirmationCheck("markfile", tc.args)
		if tc.wantErr {
			if err == nil {
				t.Errorf("args=%v: expected error, got nil (confirm=%v)", tc.args, conf)
			}
			continue
		}
		if err != nil {
			t.Errorf("args=%v: unexpected error: %v", tc.args, err)
			continue
		}
		if conf != tc.confirm {
			t.Errorf("args=%v: confirm=%v, want %v", tc.args, conf, tc.confirm)
		}
	}

	// Equal-length conflict must fail safe to confirm=true.
	tieCfg := Config{
		DataDir: dir,
		LLM:     LLMConfig{BaseURL: "http://127.0.0.1:8000/v1", Model: "test"},
		Integrations: []IntegrationConfig{{
			Name:               "mf",
			Type:               "cli",
			Command:            "markfile",
			AllowSubcommands:   []string{"sheet set"},
			ConfirmSubcommands: []string{"sheet set"},
		}},
	}
	tieCfg.ApplyDefaults()
	tieReg := NewRegistry(tieCfg)
	if _, conf, _, err := tieReg.CLIConfirmationCheck("mf", []string{"sheet", "set", "x"}); err != nil || !conf {
		t.Fatalf("expected equal-length tie to require confirmation, got conf=%v err=%v", conf, err)
	}

	// Invalid flag token inside pattern must fail Validate.
	badCfg := Config{
		DataDir: dir,
		LLM:     LLMConfig{BaseURL: "http://127.0.0.1:8000/v1", Model: "test"},
		Integrations: []IntegrationConfig{{
			Name:             "mf",
			Type:             "cli",
			Command:          "markfile",
			AllowSubcommands: []string{"sheet --force"},
		}},
	}
	badCfg.ApplyDefaults()
	if err := badCfg.Validate(); err == nil {
		t.Fatal("expected Validate to reject flag token in multi-word subcommand")
	}
}

func TestPerUserDeviceAuthAndIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stubPath := filepath.Join(binDir, "fake-mf")
	stubScript := `#!/bin/sh
set -eu
cfg="$XDG_CONFIG_HOME/markfile/config.json"
if [ "${1:-}" = "logout" ]; then
  rm -f "$cfg"
  echo "logged out"
  exit 0
fi
if [ ! -f "$cfg" ]; then
  echo "not signed in" >&2
  exit 1
fi
cat "$cfg"
`
	if err := os.WriteFile(stubPath, []byte(stubScript), 0o755); err != nil {
		t.Fatal(err)
	}

	var approved atomic.Bool
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/cli/start":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"device_code":"dev_123","user_code":"CF-9988","expires_in":120,"interval":1}`))
		case "/api/v1/auth/cli/token":
			if !approved.Load() {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"status":"pending"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"token":"mf_tok_alice_secret_999","user":{"email":"alice@causalfoundry.ai"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer authSrv.Close()

	baseCfg := Config{
		DataDir: filepath.Join(dir, "work-root"),
		LLM:     LLMConfig{BaseURL: "http://127.0.0.1:8000/v1", Model: "test"},
		Integrations: []IntegrationConfig{{
			Name:             "markfile",
			Label:            "Markfile",
			Type:             "cli",
			Command:          stubPath,
			AllowSubcommands: []string{"whoami"},
			PerUserConfig:    true,
			DeviceAuth: &DeviceAuthConfig{
				ServerURL:     authSrv.URL,
				ConfigRelPath: "markfile/config.json",
				LogoutCommand: "logout",
			},
		}},
	}
	baseCfg.ApplyDefaults()
	if err := baseCfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Base64url user IDs can legitimately start with "-" or "_"; path traversal must still fail.
	for _, good := range []string{"-leadingDash_1", "_leadingUnderscore-2"} {
		if _, err := baseCfg.ForUser(good); err != nil {
			t.Fatalf("ForUser(%q) unexpectedly failed: %v", good, err)
		}
	}
	for _, bad := range []string{"", ".", "..", "../escape", "a/b", ".hidden"} {
		if _, err := baseCfg.ForUser(bad); err == nil {
			t.Fatalf("ForUser(%q) should have failed", bad)
		}
	}

	aliceCfg, err := baseCfg.ForUser("alice-uid")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aliceCfg.EnsureProjects(); err != nil {
		t.Fatal(err)
	}
	bobCfg, err := baseCfg.ForUser("bob-uid")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bobCfg.EnsureProjects(); err != nil {
		t.Fatal(err)
	}
	regAlice := NewRegistry(aliceCfg)
	defer regAlice.Close()
	regBob := NewRegistry(bobCfg)
	defer regBob.Close()

	// Before connect: both users disconnected; RunCLI gives a friendly sign-in error.
	if st := regAlice.Statuses()[0]; !st.AuthSupported || st.Connected {
		t.Fatalf("expected Alice disconnected before auth, got %+v", st)
	}
	if _, err := regAlice.RunCLI(t.Context(), "markfile", []string{"whoami"}, ""); err == nil || !strings.Contains(err.Error(), "Connect") {
		t.Fatalf("expected friendly connect error before auth, got %v", err)
	}

	// Start Alice's device login and approve it.
	doneCh := make(chan struct{}, 2)
	sess, err := regAlice.StartDeviceAuth(t.Context(), "markfile", func() {
		select {
		case doneCh <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatalf("StartDeviceAuth: %v", err)
	}
	if sess.UserCode != "CF-9988" || !strings.Contains(sess.VerifyURL, "cli=CF-9988") {
		t.Fatalf("unexpected device auth session: %+v", sess)
	}
	if st := regAlice.Statuses()[0]; st.AuthPendingCode != "CF-9988" {
		t.Fatalf("expected pending code in Alice status, got %+v", st)
	}
	// Bob must not see Alice's pending flow!
	if st := regBob.Statuses()[0]; st.AuthPendingCode != "" || st.Connected {
		t.Fatalf("ISOLATION FAILURE: Bob saw Alice's auth state: %+v", st)
	}

	approved.Store(true)
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for device auth approval")
	}

	// Alice is now connected; Bob is still completely disconnected.
	aliceSt := regAlice.Statuses()[0]
	if !aliceSt.Connected || aliceSt.Account != "alice@causalfoundry.ai" {
		t.Fatalf("expected Alice connected, got %+v", aliceSt)
	}
	bobSt := regBob.Statuses()[0]
	if bobSt.Connected || bobSt.Account != "" {
		t.Fatalf("ISOLATION FAILURE: Bob became connected from Alice's login: %+v", bobSt)
	}

	// Alice's CLI run uses her isolated XDG_CONFIG_HOME AND redacts her token from stdout!
	out, err := regAlice.RunCLI(t.Context(), "markfile", []string{"whoami"}, aliceCfg.ProjectsRoot())
	if err != nil {
		t.Fatalf("Alice RunCLI failed: %v", err)
	}
	if !strings.Contains(out, "alice@causalfoundry.ai") {
		t.Fatalf("expected Alice email in output, got %q", out)
	}
	if strings.Contains(out, "mf_tok_alice_secret_999") {
		t.Fatalf("expected Alice's Markfile token to be redacted from CLI output, got %q", out)
	}
	// Bob still cannot run Markfile.
	if _, err := regBob.RunCLI(t.Context(), "markfile", []string{"whoami"}, bobCfg.ProjectsRoot()); err == nil {
		t.Fatal("ISOLATION FAILURE: Bob ran Markfile without connecting his own account")
	}

	// Alice disconnects -> token removed & Connected flips false.
	if err := regAlice.DisconnectIntegration(t.Context(), "markfile"); err != nil {
		t.Fatalf("DisconnectIntegration: %v", err)
	}
	if st := regAlice.Statuses()[0]; st.Connected || st.Account != "" {
		t.Fatalf("expected Alice disconnected after DisconnectIntegration, got %+v", st)
	}

	// Per-user CLI argument confinement: reject --config, --server, parent traversal, and outside paths.
	argCfg := baseCfg
	argCfg.Integrations = []IntegrationConfig{{
		Name:             "markfile",
		Type:             "cli",
		Command:          stubPath,
		AllowSubcommands: []string{"read", "api GET"},
		PerUserConfig:    true,
	}}
	argCfg.ApplyDefaults()
	argUser, _ := argCfg.ForUser("alice-uid")
	argReg := NewRegistry(argUser)
	defer argReg.Close()
	for _, badArgs := range [][]string{
		{"read", "--config=/etc/passwd"},
		{"read", "--server", "https://evil.test"},
		{"read", "../u_bob/config/markfile/config.json"},
		{"read", "/etc/passwd"},
	} {
		if _, _, _, err := argReg.CLIConfirmationCheck("markfile", badArgs); err == nil {
			t.Errorf("expected per-user CLI check to reject %v", badArgs)
		}
	}
	if _, _, matched, err := argReg.CLIConfirmationCheck("markfile", []string{"api", "GET", "/api/v1/folders"}); err != nil || matched != "api GET" {
		t.Errorf("expected api GET /api/v1/folders allowed, got matched=%q err=%v", matched, err)
	}
	// Symlink inside projectDir pointing outside workspace must be rejected by RunCLI.
	if _, err := argUser.EnsureProjects(); err != nil {
		t.Fatal(err)
	}
	projDir := filepath.Join(argUser.ProjectsRoot(), "General")
	outsideFile := filepath.Join(dir, "outside-secret.txt")
	if err := os.WriteFile(outsideFile, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(projDir, "escape.txt")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Fatal(err)
	}
	if _, err := argReg.RunCLI(t.Context(), "markfile", []string{"read", "escape.txt"}, projDir); err == nil {
		t.Fatal("expected symlink escape argument in projectDir to be rejected")
	}
	// Missing output file beneath a symlinked directory pointing outside workspace must also be rejected.
	outsideDir := filepath.Join(dir, "outside-dir")
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(projDir, "out-link")
	if err := os.Symlink(outsideDir, dirLink); err != nil {
		t.Fatal(err)
	}
	if _, err := argReg.RunCLI(t.Context(), "markfile", []string{"read", "out-link/new-output.txt"}, projDir); err == nil {
		t.Fatal("expected non-existent output beneath symlinked directory to be rejected")
	}
	longText := strings.Repeat("Long text\n", 600)
	for _, prefix := range []string{"out-link/", "out-link/new/", "../", outsideDir + "/", "--file=out-link/"} {
		if err := validateCLIArgs("read", []string{"read", prefix + longText}, "", projDir); err == nil {
			t.Errorf("long suffix bypassed path validation for %q", prefix)
		}
	}
	// Dangling symlink pointing outside workspace must be rejected (never fall back to parent dir).
	danglingLink := filepath.Join(projDir, "dangling.txt")
	if err := os.Symlink(filepath.Join(outsideDir, "does-not-exist.txt"), danglingLink); err != nil {
		t.Fatal(err)
	}
	if _, err := argReg.RunCLI(t.Context(), "markfile", []string{"read", "dangling.txt"}, projDir); err == nil {
		t.Fatal("expected dangling symlink argument to be rejected")
	}

	// Legacy unbound plaintext server_token must fail ResolveServerToken.
	plainDir := filepath.Join(dir, "plain-tok")
	if err := os.MkdirAll(plainDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plainDir, "server_token"), []byte("dxgs_unbound_secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plainCfg := baseCfg
	plainCfg.DataDir = plainDir
	plainCfg.ServerURL = "https://dxh.example.com"
	plainCfg.ServerToken = ""
	if err := plainCfg.ResolveServerToken(); err == nil {
		t.Fatal("expected ResolveServerToken to reject legacy unbound plaintext server_token")
	}

	// Secret env_passthrough must fail Validate when per_user_config is enabled.
	badEnvCfg := baseCfg
	badEnvCfg.Integrations = []IntegrationConfig{{
		Name:             "markfile",
		Type:             "cli",
		Command:          stubPath,
		AllowSubcommands: []string{"whoami"},
		PerUserConfig:    true,
		EnvPassthrough:   []string{"MARKFILE_TOKEN"},
	}}
	badEnvCfg.ApplyDefaults()
	if err := badEnvCfg.Validate(); err == nil {
		t.Fatal("expected Validate to reject shared secret env_passthrough with per_user_config")
	}

	// Missing server_token when server_url is set must fail closed in Validate.
	noTokCfg := baseCfg
	noTokCfg.ServerURL = "https://dxh.example.com"
	noTokCfg.ApplyDefaults()
	if err := noTokCfg.Validate(); err == nil {
		t.Fatal("expected Validate to fail closed when server_url is set without a host credential")
	}
}

func TestPerUserDeviceAuthProfilesFormat(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stubPath := filepath.Join(binDir, "fake-microset")
	stubScript := `#!/bin/sh
set -eu
if [ "${1:-}" = "logout" ]; then
  rm -f "$MICROSET_CONFIG"
  echo "Logged out of profile default."
  exit 0
fi
if [ ! -f "$MICROSET_CONFIG" ]; then
  echo "not logged in" >&2
  exit 1
fi
cat "$MICROSET_CONFIG"
`
	if err := os.WriteFile(stubPath, []byte(stubScript), 0o755); err != nil {
		t.Fatal(err)
	}

	var approved atomic.Bool
	var badVerify atomic.Bool
	var authSrv *httptest.Server
	authSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/cli-auth/start":
			w.WriteHeader(http.StatusCreated)
			vurl := authSrv.URL + "/cli-auth#ms_code_abc"
			if badVerify.Load() {
				vurl = "https://evil.example.com/cli-auth#ms_code_abc"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":             "ms_code_abc",
				"verification_url": vurl,
				"expires_in":       120,
			})
		case "/api/cli-auth/poll":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["code"] != "ms_code_abc" {
				http.Error(w, "bad poll code", http.StatusBadRequest)
				return
			}
			if !approved.Load() {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"session":"ms_sess_alice_secret_987"}`))
		case "/api/me":
			c, err := r.Cookie("microset_session")
			if err != nil || c.Value != "ms_sess_alice_secret_987" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"email":"alice@causalfoundry.ai","role":"admin"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer authSrv.Close()

	// Validation rejects unsafe config_env, invalid format, and bad user_info_path.
	for _, badDA := range []*DeviceAuthConfig{
		{ServerURL: authSrv.URL, StartPath: "/api/cli-auth/start", TokenPath: "/api/cli-auth/poll", VerifyPath: "/cli-auth#{code}", ConfigFormat: "bogus"},
		{ServerURL: authSrv.URL, StartPath: "/api/cli-auth/start", TokenPath: "/api/cli-auth/poll", VerifyPath: "/cli-auth#{code}", ConfigEnv: "HOME"},
		{ServerURL: authSrv.URL, StartPath: "/api/cli-auth/start", TokenPath: "/api/cli-auth/poll", VerifyPath: "/cli-auth#{code}", ConfigEnv: "LD_PRELOAD"},
		{ServerURL: authSrv.URL, StartPath: "/api/cli-auth/start", TokenPath: "/api/cli-auth/poll", VerifyPath: "/cli-auth#{code}", ConfigEnv: "MICROSET_TOKEN"},
		{ServerURL: authSrv.URL, StartPath: "/api/cli-auth/start", TokenPath: "/api/cli-auth/poll", VerifyPath: "/cli-auth#{code}", UserInfoPath: "relative/me"},
		{ServerURL: authSrv.URL, StartPath: "/api/cli-auth/start", TokenPath: "/api/cli-auth/poll", VerifyPath: "/cli-auth#{code}", UserInfoPath: "/api/../me"},
	} {
		ig := IntegrationConfig{
			Name:             "microset",
			Type:             "cli",
			Command:          stubPath,
			AllowSubcommands: []string{"me"},
			PerUserConfig:    true,
			DeviceAuth:       badDA,
		}
		NormalizeIntegration("", &ig)
		if err := ValidateIntegration(ig); err == nil {
			t.Fatalf("expected ValidateIntegration to reject %+v", badDA)
		}
	}

	baseCfg := Config{
		DataDir: filepath.Join(dir, "work-root"),
		LLM:     LLMConfig{BaseURL: "http://127.0.0.1:8000/v1", Model: "test"},
		Integrations: []IntegrationConfig{{
			Name:                "microset",
			Label:               "Microset",
			Type:                "cli",
			Command:             stubPath,
			ReadOnlySubcommands: []string{"me"},
			AllowSubcommands:    []string{"me"},
			PerUserConfig:       true,
			DeviceAuth: &DeviceAuthConfig{
				ServerURL:      authSrv.URL,
				StartPath:      "/api/cli-auth/start",
				TokenPath:      "/api/cli-auth/poll",
				VerifyPath:     "/cli-auth#{code}",
				ConfigRelPath:  "microset/config.json",
				ConfigFormat:   "profiles",
				ConfigEnv:      "MICROSET_CONFIG",
				PollField:      "code",
				UserInfoPath:   "/api/me",
				UserInfoCookie: "microset_session",
				LogoutCommand:  "logout",
			},
		}},
	}
	baseCfg.ApplyDefaults()
	if err := baseCfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	aliceCfg, err := baseCfg.ForUser("alice-uid")
	if err != nil {
		t.Fatal(err)
	}
	bobCfg, err := baseCfg.ForUser("bob-uid")
	if err != nil {
		t.Fatal(err)
	}
	regAlice := NewRegistry(aliceCfg)
	defer regAlice.Close()
	regBob := NewRegistry(bobCfg)
	defer regBob.Close()

	// Cross-origin verification_url must be rejected!
	badVerify.Store(true)
	if _, err := regAlice.StartDeviceAuth(t.Context(), "microset", nil); err == nil || !strings.Contains(err.Error(), "untrusted verification URL") {
		t.Fatalf("expected untrusted verification URL rejection, got %v", err)
	}
	badVerify.Store(false)

	// Start Alice's sign-in and approve.
	doneCh := make(chan struct{}, 2)
	sess, err := regAlice.StartDeviceAuth(t.Context(), "microset", func() {
		select {
		case doneCh <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatalf("StartDeviceAuth: %v", err)
	}
	if sess.VerifyURL != authSrv.URL+"/cli-auth#ms_code_abc" {
		t.Fatalf("unexpected VerifyURL: %q", sess.VerifyURL)
	}
	approved.Store(true)
	select {
	case <-doneCh:
	case <-time.After(6 * time.Second):
		t.Fatal("timed out waiting for profile-based device auth completion")
	}

	if st := regAlice.Statuses()[0]; !st.Connected || st.Account != "alice@causalfoundry.ai" {
		t.Fatalf("expected Alice connected as alice@causalfoundry.ai, got %+v", st)
	}
	if st := regBob.Statuses()[0]; st.Connected {
		t.Fatalf("expected Bob still disconnected, got %+v", st)
	}

	// Verify saved file uses Microset profiles JSON format and 0600 permissions.
	cfgFile := filepath.Join(aliceCfg.UserConfigDir(), "microset", "config.json")
	info, err := os.Stat(cfgFile)
	if err != nil {
		t.Fatalf("stat microset config.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config.json mode = %o, want 0600", info.Mode().Perm())
	}
	rawCfg, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	var saved savedProfilesConfig
	if err := json.Unmarshal(rawCfg, &saved); err != nil {
		t.Fatalf("unmarshal profiles config: %v", err)
	}
	if saved.Default != "default" || saved.Profiles["default"].URL != authSrv.URL || saved.Profiles["default"].Session != "ms_sess_alice_secret_987" {
		t.Fatalf("unexpected saved profiles config: %+v", saved)
	}

	// Verify RunCLI passes MICROSET_CONFIG and redacts the session token from CLI output!
	projDir := filepath.Join(aliceCfg.ProjectsRoot(), "General")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := regAlice.RunCLI(t.Context(), "microset", []string{"me"}, projDir)
	if err != nil {
		t.Fatalf("RunCLI microset me: %v", err)
	}
	if strings.Contains(out, "ms_sess_alice_secret_987") {
		t.Fatalf("session token leaked in CLI output: %q", out)
	}
	if !strings.Contains(out, "alice@causalfoundry.ai") {
		t.Fatalf("expected profile JSON output from stub, got %q", out)
	}

	// Disconnect removes local credentials and marks Alice disconnected.
	if err := regAlice.DisconnectIntegration(t.Context(), "microset"); err != nil {
		t.Fatalf("DisconnectIntegration: %v", err)
	}
	if st := regAlice.Statuses()[0]; st.Connected {
		t.Fatalf("expected Alice disconnected after logout, got %+v", st)
	}
}

func TestWorkModelAllowlistEnforcement(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{
		Title:   "CF Work",
		DataDir: filepath.Join(dir, "data"),
		LLM: LLMConfig{
			BaseURL: "https://api.tokenfactory.nebius.com/v1",
			Model:   "deepseek-ai/DeepSeek-V4.1-Flash-1017",
		},
		Models: []ModelSpec{
			{ID: "deepseek-ai/DeepSeek-V4.1-Flash-1017", Label: "DeepSeek V4.1 Flash · Nebius"},
			{ID: "DeepSeek-V4.1-Flash-1214-oQ4e-ngram-mtp", Label: "DeepSeek V4.1 Flash · local", BaseURL: "https://llm.microset.ai/v1"},
		},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()

	// Starting/resuming with a retired or unlisted model falls back cleanly to default LLM.Model.
	if _, err := ag.Start(t.Context(), adapter.StartOptions{Cwd: projects[0], Model: "zai-org/GLM-5.4"}); err != nil {
		t.Fatalf("Start with unlisted model should fallback cleanly: %v", err)
	}
	ag.mu.Lock()
	gotStart := ag.model
	ag.mu.Unlock()
	if gotStart != "deepseek-ai/DeepSeek-V4.1-Flash-1017" {
		t.Fatalf("expected fallback to default model, got %q", gotStart)
	}

	// Switching to the allowed local model succeeds.
	if err := ag.SetModelEffort(t.Context(), "DeepSeek-V4.1-Flash-1214-oQ4e-ngram-mtp", ""); err != nil {
		t.Fatalf("SetModelEffort allowed local model failed: %v", err)
	}

	// Switching to a disallowed model is rejected server-side.
	if err := ag.SetModelEffort(t.Context(), "deepseek-ai/DeepSeek-V4-Pro-0813", ""); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("expected disallowed model to be rejected, got: %v", err)
	}
}
