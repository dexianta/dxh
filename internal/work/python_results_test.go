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

	"github.com/dexianta/dxh/internal/adapter"
)

// A personal-workspace task. The first call selects a document, finds the
// order in one system and checks its status in another. The follow-up must
// reload the returned summary, including a value beyond the chat preview.
func TestWorkPythonCoordinationAndResume(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "orders"), []byte(`#!/bin/sh
[ "$1" = lookup ] && [ "$2" = "book" ] || exit 1
printf '{"id":9007199254740993,"units":12}'
`), 0755); err != nil {
		t.Fatal(err)
	}
	var reads, steps atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status/9007199254740993" {
			t.Error(r.URL)
		}
		reads.Add(1)
		fmt.Fprint(w, `{"sent":5,"note":"only the script should see this"}`)
	}))
	defer api.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []chatMessage `json:"messages"`
			Tools    []struct {
				Function struct{ Name, Description string } `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if len(req.Tools) != 5 || req.Tools[0].Function.Name != "python" || !strings.Contains(req.Tools[0].Function.Description, "dxh.call_http") || !strings.Contains(req.Tools[0].Function.Description, "dxh.run_cli") {
			t.Error("only the Python SDK should offer these reads")
		}
		last := req.Messages[len(req.Messages)-1]
		out, _ := last.Content.(string)
		w.Header().Set("Content-Type", "application/json")
		run := func(code string) {
			args, _ := json.Marshal(map[string]string{"code": code, "label": "Outstanding orders"})
			fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":"py","type":"function","function":{"name":"python","arguments":%q}}]}}]}`, string(args))
		}
		switch steps.Add(1) {
		case 1:
			run(`paths=dxh.search_files("book")["matches"]
item=dxh.read_file(paths[0]["path"])
order=dxh.run_cli("orders",["lookup",item["name"]])
progress=dxh.call_http("delivery","status",{"id":order["id"]})
return {"remaining":order["units"]-progress["sent"],"memo":"x"*15000,"id":order["id"]}`)
		case 2:
			if !strings.Contains(out, "Python result_id=e_") || !strings.Contains(out, "preview only") || !strings.Contains(out, `"remaining"`) || strings.Contains(out, "9007199254740993") || strings.Contains(out, "only the script") {
				t.Errorf("first result: %.500s", out)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"Seven remaining."}}]}`)
		case 3:
			run(`saved=dxh.results()
row=dxh.result(saved[0]["id"])
print(len(saved),saved[0]["label"],row["remaining"],row["id"])`)
		case 4:
			if out != "1 Outstanding orders 7 9007199254740993" {
				t.Errorf("unexpected follow-up: %.500s", out)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"Found the order."}}]}`)
		default:
			t.Error("extra model step")
		}
	}))
	defer provider.Close()
	a := nativeAgent(t, provider.URL,
		IntegrationConfig{Name: "orders", Type: "cli", Command: "orders", ReadOnlySubcommands: []string{"lookup"}},
		IntegrationConfig{Name: "delivery", Type: "http", BaseURL: api.URL, Endpoints: []HTTPEndpointConfig{
			{Name: "status", Path: "/status/{id}", Params: []HTTPParamConfig{{Name: "id", In: "path", Required: true}}},
		}})
	if _, err := a.fs.WriteFile("request.json", `{"name":"book"}`); err != nil {
		t.Fatal(err)
	}
	if err := a.runTurn(t.Context(), "Check my order.", nil); err != "" {
		t.Fatal(err)
	}
	sid, cwd := a.sessionID, a.cwd
	if err := os.Remove(filepath.Join(cwd, "request.json")); err != nil {
		t.Fatal(err)
	}
	// Recreate the registry and agent, as on restart.
	r := NewRegistry(a.cfg)
	defer r.Close()
	b := NewAgent(a.cfg, r, a.store)
	defer b.Close()
	if err := b.Resume(t.Context(), sid, adapter.StartOptions{Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	if err := b.runTurn(t.Context(), "Which order was that?", nil); err != "" {
		t.Fatal(err)
	}
	if reads.Load() != 1 || steps.Load() != 4 {
		t.Fatalf("requests %d, model steps %d", reads.Load(), steps.Load())
	}
	_, scope := b.resultScope()
	saved, err := b.store.ListWorkResults(sid, scope)
	if err != nil || len(saved) != 1 {
		t.Fatalf("wanted only one saved return, got %v / %v", saved, err)
	}
	load := fmt.Sprintf("print(dxh.result(%q))", saved[0].ID)
	checkDenied := func() {
		t.Helper()
		if out, err := runPython(t, b, new(turnResults), load); err == nil || out != "" {
			t.Fatalf("cross-scope result %.100s: %v", out, err)
		}
	}
	if _, err := b.Start(t.Context(), adapter.StartOptions{Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	checkDenied()
	second := filepath.Join(b.cfg.ProjectsRoot(), "Second")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	if err := b.Resume(t.Context(), sid, adapter.StartOptions{Cwd: second}); err != nil {
		t.Fatal(err)
	}
	checkDenied()
	if err := b.Resume(t.Context(), sid, adapter.StartOptions{Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	r.UpdateCatalog(nil, nil)
	checkDenied()
}

func TestWorkPythonFilePreview(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	if err := os.WriteFile(filepath.Join(a.cwd, "large.txt"), []byte("first\n"+strings.Repeat("x", maxToolEditFileSize)+"\nlast\n"), 0600); err != nil {
		t.Fatal(err)
	}
	turn := new(turnResults)
	out, err := runPython(t, a, turn, `print(dxh.read_file("large.txt", 1, 3))`)
	if err != nil || !strings.Contains(out, "scan truncated") || !strings.HasSuffix(out, "1: first") {
		t.Fatalf("partial scan %.160s, %v", out, err)
	}
	for _, code := range []string{`dxh.read_file("large.txt")`, `dxh.read_file("large.txt", 3)`} {
		if out, err := runPython(t, a, turn, code); err == nil || !strings.Contains(err.Error(), "2 MiB") || out != "" {
			t.Errorf("partial read %.160s, %v", out, err)
		}
	}
}

func TestWorkPythonSDKOnly(t *testing.T) {
	a := nativeAgent(t, "http://127.0.0.1:8080")
	if _, err := a.fs.WriteFile("in.json", `[{"units":5}]`); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"list_files", "read_file", "search_files", "read_skill", "web_search", "result", "results"} {
		if _, err := a.executeToolCall(t.Context(), new(turnResults), "x", name, "{}"); err == nil || !strings.Contains(err.Error(), "inside python") {
			t.Errorf("native %s: %v", name, err)
		}
	}
	turn := new(turnResults)
	out, err := runPython(t, a, turn, `help(dxh.list_files)
items=dxh.list_files()
print(items["truncated"],items["entries"][0]["path"])`)
	if err != nil || !strings.Contains(out, "dxh.list_files(") || !strings.HasSuffix(out, "False in.json") {
		t.Fatal(out, err)
	}
	for _, tc := range []struct{ script, want string }{
		{"x=1\nreturn (", "line 2"},
		{"items=dxh.read_file('in.json')\nreturn items['rows']", "TypeError"},
		{"def f():\n    return 3/0\nreturn f()", "line 2"},
		{"return 'a'*1050000", "1 MiB"},
	} {
		out, err := runPython(t, a, turn, tc.script)
		if out != "" || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "_work()") || turn.pending != nil {
			t.Errorf("expected %q, got %.180s / %v", tc.want, out, err)
		}
		if tc.want == "TypeError" && err != nil {
			id := resultID(err.Error())
			out, err = runPython(t, a, turn, fmt.Sprintf("print(dxh.result(%q)[0]['units'])", id))
			if err != nil || out != "5" {
				t.Errorf("recovery %q / %v", out, err)
			}
		}
	}
}
