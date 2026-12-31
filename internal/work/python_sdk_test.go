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
		`_dxh_host_read("write_file",'{"path":"oops","content":"x"}')`,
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
	script := fmt.Sprintf("print('first')\nfor i in range(%d):\n    dxh.read_file('notes.txt')", maxScriptReads+1)
	out, err := runPython(t, a, turn, script)
	if err == nil || !strings.Contains(err.Error(), "read limit") || !strings.Contains(err.Error(), "Completed reads") || !strings.Contains(err.Error(), "Printed output before error:\nfirst") || out != "" || turn.sdkCalls != maxScriptReads {
		t.Fatalf("script cap %.200s / %v / %d", out, err, turn.sdkCalls)
	}
	turn.sdkCalls = maxSDKReadsPerTurn
	if _, err := runPython(t, a, turn, `dxh.read_file("notes.txt")`); err == nil || !strings.Contains(err.Error(), "turn") {
		t.Fatal(err)
	}
	if _, err := runPython(t, a, turn, "x = 0\nprint(2 / x)"); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatal(err)
	}
}

func TestPythonSDKMontyShimsAndHints(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	if _, err := a.fs.WriteFile("rows.json", `[{"k":"a","v":1},{"k":"b","v":9007199254740993}]`); err != nil {
		t.Fatal(err)
	}
	turn := new(turnResults)
	// Pre-imported json with default=str, next() on generator expr, help("dxh.<method>"),
	// and shadowing json without breaking host calls or return serialization.
	out, err := runPython(t, a, turn, `help("dxh.read_file")
rows = dxh.read_file("rows.json")
found = next((r for r in rows if r["k"] == "b"), None)
missing = next((r for r in rows if r["k"] == "z"), "fallback")
encoded = json.dumps({"tag": {1}, "id": found["v"]}, default=str)
print(found["v"], missing, encoded)
return {"ok": True, "id": found["v"]}`)
	if err != nil {
		t.Fatalf("shim script failed: %v", err)
	}
	for _, want := range []string{"dxh.read_file(", "9007199254740993 fallback", `"id": 9007199254740993`, "Python result_id=e_"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in output:\n%s", want, out)
		}
	}

	// Shadowing `json` locally must not break host SDK calls or return serialization.
	shadowOut, err := runPython(t, a, new(turnResults), `json = "shadowed"
again = dxh.read_file("rows.json")
return {"n": len(again), "v": json}`)
	if err != nil || !strings.Contains(shadowOut, `"n": 2`) || !strings.Contains(shadowOut, `"shadowed"`) {
		t.Fatalf("shadowed json broke host bridge: out=%q err=%v", shadowOut, err)
	}

	// Empty generator without default raises StopIteration cleanly.
	if _, err := runPython(t, a, new(turnResults), `next(x for x in [] if x)`); err == nil || !strings.Contains(err.Error(), "StopIteration") {
		t.Fatalf("expected StopIteration, got %v", err)
	}
	// % formatting error appends f-string hint.
	if _, err := runPython(t, a, new(turnResults), `print("%s" % "hi")`); err == nil || !strings.Contains(err.Error(), "f-strings") {
		t.Fatalf("expected f-string hint, got %v", err)
	}
	// Explicit `import json` with default= appends omit-import hint.
	if _, err := runPython(t, a, new(turnResults), "import json\nprint(json.dumps({'a': 1}, default=str))"); err == nil || !strings.Contains(err.Error(), "omit 'import json'") {
		t.Fatalf("expected default= hint, got %v", err)
	}
}

func TestPythonSDKRecoverableErrorsAndTryExcept(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	if _, err := a.fs.WriteFile("ok.json", `{"n":42}`); err != nil {
		t.Fatal(err)
	}

	// 1. try/except catches recoverable read errors (e.g. missing file) cleanly.
	turn := new(turnResults)
	out, err := runPython(t, a, turn, `data = dxh.read_file("ok.json")
try:
    extra = dxh.read_file("does-not-exist.json")
except RuntimeError as exc:
    extra = {"fallback": True, "err": str(exc)}
print(data["n"], extra["fallback"])`)
	if err != nil || !strings.Contains(out, "42 True") {
		t.Fatalf("try/except recovery failed: out=%q err=%v", out, err)
	}

	// 2. Uncaught read error preserves prior completed receipts and bounded stdout.
	turn2 := new(turnResults)
	out2, err2 := runPython(t, a, turn2, `first = dxh.read_file("ok.json")
print("saw_n=", first["n"])
dxh.read_file("missing.json")`)
	if err2 == nil || out2 != "" {
		t.Fatalf("expected uncaught read error, got out=%q err=%v", out2, err2)
	}
	msg := err2.Error()
	if !strings.Contains(msg, "Printed output before error:\nsaw_n= 42") || !strings.Contains(msg, "Completed reads (reuse with dxh.result):") {
		t.Fatalf("expected preserved stdout and receipts on read error, got:\n%s", msg)
	}
	rid := resultID(msg)
	if rid == "" {
		t.Fatalf("missing result_id in error:\n%s", msg)
	}
	reloaded, err := runPython(t, a, turn2, fmt.Sprintf(`print(dxh.result(%q)["n"])`, rid))
	if err != nil || reloaded != "42" {
		t.Fatalf("expected reload of preserved receipt %s, got out=%q err=%v", rid, reloaded, err)
	}

	// 3. try/except loop hammering host reads terminates cleanly via MaxSuspensions.
	_, errLoop := runPython(t, a, new(turnResults), `for _ in range(100):
    try:
        dxh.read_file("missing.json")
    except Exception:
        pass`)
	if errLoop == nil || !strings.Contains(errLoop.Error(), "host-call limit") {
		t.Fatalf("expected suspension limit on catch loop, got %v", errLoop)
	}
}

func TestPythonSDKPermissionDenialNotCatchable(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[1,2]`)
	}))
	defer api.Close()
	ig := IntegrationConfig{Name: "inv", Type: "http", BaseURL: api.URL,
		Endpoints: []HTTPEndpointConfig{{Name: "list", Path: "/list"}}}
	a := nativeAgent(t, "http://127.0.0.1:8080", ig)
	a.SetPermissionMode(core.PermAsk)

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
	out, err := new(turnResults).calculate(ctx, a, "p", `try:
    dxh.call_http("inv", "list")
    print("unexpected")
except Exception:
    print("swallowed")`, "")
	if err == nil || !strings.Contains(err.Error(), "denied") || out != "" {
		t.Fatalf("permission denial must abort fatally even inside try/except: out=%q err=%v", out, err)
	}
}
