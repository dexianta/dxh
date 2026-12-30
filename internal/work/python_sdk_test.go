package work

import (
	"context"
	"encoding/json"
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

	"github.com/dexianta/dxh/internal/core"
)

func runPython(t *testing.T, a *Agent, turn *turnResults, code string) (string, error) {
	t.Helper()
	args, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		t.Fatal(err)
	}
	return a.executeToolCall(t.Context(), turn, "py", "python", string(args))
}

func TestPythonSDKOverlappingCLILists(t *testing.T) {
	ig := IntegrationConfig{Name: "records", Type: "cli", Command: "echo",
		ReadOnlySubcommands: []string{"list", "get"},
		AllowSubcommands:    []string{"list", "get"},
	}
	a := nativeAgent(t, "http://127.0.0.1:8080", ig)
	if strings.Contains(nativeToolNames(a), "run_cli") || strings.Contains(a.buildSystemPrompt(), "run_cli actions") {
		t.Fatal("duplicate reads registered as actions")
	}
	ig.AllowSubcommands = append(ig.AllowSubcommands, "export")
	ig.ConfirmSubcommands = []string{"get", "export all"}
	a.reg.UpdateCatalog([]IntegrationConfig{ig}, nil)
	prompt := a.buildSystemPrompt()
	for _, line := range []string{`dxh.run_cli("records", args) reads list`, "run_cli actions export", "run_cli actions requiring approval get, export all"} {
		if !strings.Contains(prompt, line+"\n") {
			t.Errorf("missing %q in %s", line, prompt)
		}
	}
	for _, c := range []struct {
		name        string
		confirm, ro bool
	}{{"list", false, true}, {"get", true, false}, {"export", false, false}, {"export all", true, false}} {
		_, _, confirm, read, sub, err := a.reg.CLIConfirmationCheckSnapshot("records", strings.Fields(c.name))
		if err != nil || sub != c.name || confirm != c.confirm || read != c.ro {
			t.Errorf("route %s: %q, confirm=%t read=%t err=%v", c.name, sub, confirm, read, err)
		}
	}
}

func TestPythonSDKDependentReads(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CATALOG_TOKEN", "secret-do-not-print")
	stub := `#!/bin/sh
case "$1" in
  list) printf '[{"detail":"%090000d"},{"id":9007199254740993}]' 0 ;;
  get) [ "$2" = "9007199254740993" ] || exit 2
       printf '{"units":41,"token":"%s"}' "$CATALOG_TOKEN" ;;
  *) touch should-never-run ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "catalog"), []byte(stub), 0755); err != nil {
		t.Fatal(err)
	}
	cfg := IntegrationConfig{Name: "catalog", Type: "cli", Command: "catalog", ReadOnlySubcommands: []string{"list", "get"}, AllowSubcommands: []string{"export"}, ConfirmSubcommands: []string{"delete"}, EnvPassthrough: []string{"CATALOG_TOKEN"}}
	a := nativeAgent(t, "http://127.0.0.1:8080", cfg)
	prompt := a.buildSystemPrompt()
	if !strings.Contains(prompt, `dxh.run_cli("catalog", args) reads list, get`) || strings.Contains(prompt, "dxh.read_skill") {
		t.Fatal(prompt)
	}
	if _, err := a.fs.WriteFile("options.json", `{"offset":1}`); err != nil {
		t.Fatal(err)
	}
	turn := new(turnResults)
	out, err := runPython(t, a, turn, `items=dxh.run_cli("catalog", ["list"])
record=dxh.run_cli("catalog", ["get", str(items[-1]["id"])])
opts=dxh.read_file("options.json")
print(len(items), record["units"]+opts["offset"],record["token"])`)
	if err != nil || !strings.HasSuffix(out, "2 42 [REDACTED]") {
		t.Fatalf("nested data: %.200s %v", out, err)
	}
	if len(turn.values) != 3 || turn.sdkCalls != 3 {
		t.Fatalf("unexpected retained values or read count: %d / %d", len(turn.values), turn.sdkCalls)
	}
	// This integration exposes native actions too. Its list operation must
	// still have exactly one route.
	if out, err := a.executeToolCall(t.Context(), turn, "direct", "run_cli", `{"integration":"catalog","args":["list"]}`); err == nil || !strings.Contains(err.Error(), "dxh.run_cli") || out != "" {
		t.Fatalf("direct CLI read: %.120s, %v", out, err)
	}
	for _, code := range []string{
		`dxh.run_cli("catalog", ["delete"])`, `dxh.run_cli("catalog", ["export"])`,
		`dxh.run_cli("catalog", ["unknown"])`, `dxh.read_file("../outside")`,
		`dxh.write_file("oops","x")`, `_dxh_read("write_file",'{"path":"oops","content":"x"}')`,
		`_dxh_read("python", "{}")`, `_dxh_read("commit_changes","{}")`,
	} {
		if out, err := runPython(t, a, turn, code); err == nil || out != "" || strings.Contains(err.Error(), "montygo: external function") {
			t.Errorf("script %s: %.120s, %v", code, out, err)
		}
	}
	if a.fs.Exists("oops") || a.fs.Exists("should-never-run") {
		t.Fatal("write from Python")
	}
}

func TestPythonSDKHTTP(t *testing.T) {
	var count atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		b, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/search":
			if string(b) != `{"max_results":2,"query":"public query"}` {
				t.Errorf("search request: %s", b)
			}
			fmt.Fprint(w, `{"results":[{"key":9007199254740993}]}`)
		case "/details":
			if r.URL.Query().Get("id") != "9007199254740993" {
				t.Errorf("details: %s", r.URL)
			}
			fmt.Fprint(w, "Example")
		default:
			t.Error("mutation or unknown path reached server")
		}
	}))
	defer api.Close()
	ig := IntegrationConfig{Name: "web-search", Type: "http", BaseURL: api.URL, Endpoints: []HTTPEndpointConfig{
		{Name: "search", Path: "/search", Method: "POST", ReadOnly: true, Params: []HTTPParamConfig{{Name: "query", In: "body", Required: true}, {Name: "max_results", In: "body"}}},
		{Name: "details", Path: "/details", Params: []HTTPParamConfig{{Name: "id", Required: true}}},
		{Name: "update", Path: "/update", Method: "POST"},
		{Name: "private", Path: "/private", Method: "GET", Confirm: true},
	}}
	a := nativeAgent(t, "http://127.0.0.1:8080", ig)
	turn := new(turnResults)
	prompt := a.buildSystemPrompt()
	if !strings.Contains(prompt, `dxh.call_http("web-search", "details", params)`) || !strings.Contains(prompt, "dxh.web_search(query, **options)") ||
		strings.Contains(prompt, `dxh.call_http("web-search", "update"`) || strings.Contains(prompt, `dxh.call_http("web-search", "private"`) {
		t.Fatal(prompt)
	}
	out, err := runPython(t, a, turn, `search=dxh.web_search("public query",max_results=2)
print(dxh.call_http("web-search","details",{"id":search["results"][0]["key"]}))`)
	if err != nil || !strings.HasSuffix(out, "\nExample") {
		t.Fatalf("search: %.120s %v", out, err)
	}
	for _, code := range []string{`dxh.call_http("web-search","update")`, `dxh.call_http("web-search","private")`, `dxh.web_search("x",unexpected=3)`} {
		if _, err := runPython(t, a, turn, code); err == nil {
			t.Errorf("accepted %s", code)
		}
	}
	for _, call := range []string{"web_search", "call_http"} {
		if _, err := a.executeToolCall(t.Context(), turn, "x", call, `{"integration":"web-search","endpoint":"details","params":{"id":1},"query":"test"}`); err == nil {
			t.Errorf("direct %s read slipped through", call)
		}
	}
	if count.Load() != 2 {
		t.Fatalf("unexpected HTTP calls: %d", count.Load())
	}
}

func TestPythonSDKRechecksPermissionBetweenReads(t *testing.T) {
	api := httptest.NewUnstartedServer(nil)
	ig := IntegrationConfig{Name: "inventory", Type: "http", BaseURL: "http://" + api.Listener.Addr().String(),
		Endpoints: []HTTPEndpointConfig{{Name: "list", Path: "/list"}}}
	a := nativeAgent(t, "http://127.0.0.1:8080", ig)
	var count atomic.Int32
	if prompt := a.buildSystemPrompt(); !strings.Contains(prompt, `dxh.call_http("inventory", "list")`) {
		t.Fatal(prompt)
	}
	api.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		count.Add(1)
		a.SetPermissionMode(core.PermAsk)
		fmt.Fprint(w, `[1,2]`)
	})
	api.Start()
	defer api.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		for {
			select {
			case ev := <-a.Events():
				if ev.Type == core.EventInputRequest {
					_ = a.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "deny"})
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	out, err := new(turnResults).calculate(ctx, a, "p", `for i in range(2):
    print(dxh.call_http("inventory", "list"))`, "")
	if err == nil || !strings.Contains(err.Error(), "denied") || count.Load() != 1 || out != "" {
		t.Fatalf("changed permission: %q, %v, %d requests", out, err, count.Load())
	}
}

func TestPythonSDKCapsAndDiagnostics(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	if _, err := a.fs.WriteFile("notes.txt", "hello"); err != nil {
		t.Fatal(err)
	}
	turn := new(turnResults)
	out, err := runPython(t, a, turn, "print('first')\nfor i in range(9):\n    dxh.read_file('notes.txt')")
	if err == nil || !strings.Contains(err.Error(), "read limit") || out != "" || turn.sdkCalls != maxScriptReads {
		t.Fatalf("script cap %.120s / %v / %d", out, err, turn.sdkCalls)
	}
	turn.sdkCalls = maxSDKReadsPerTurn
	if _, err := runPython(t, a, turn, `dxh.read_file("notes.txt")`); err == nil || !strings.Contains(err.Error(), "turn") {
		t.Fatal(err)
	}
	if _, err := runPython(t, a, turn, "x = 0\nprint(2 / x)"); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatal(err)
	}
}
