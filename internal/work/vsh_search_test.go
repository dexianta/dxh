package work

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// The web-search entry in docs/work.example.json, run through the sandbox against a stand-in.
func TestVSHWebSearch(t *testing.T) {
	const key = "tvly-test-key-000"
	t.Setenv("TAVILY_API_KEY", key)
	ctx := context.Background()
	var bodies []map[string]any
	reply := `{"query":"q","results":[
		{"title":"Alpha","url":"https://a.example/1","content":"First","score":0.91},
		{"title":"Beta","url":"https://b.example/2","content":"Second","score":0.42}],"response_time":0.5}`
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if r.Method != http.MethodPost || r.URL.Path != "/search" || r.Header.Get("Authorization") != "Bearer "+key {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		bodies = append(bodies, body)
		w.WriteHeader(status)
		fmt.Fprint(w, reply)
	}))
	defer srv.Close()

	example, err := LoadConfigFile(filepath.Join("..", "..", "docs", "work.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	var search IntegrationConfig
	for _, ig := range example.Integrations {
		if ig.Name == "web-search" {
			search = ig
		}
	}
	search.BaseURL = srv.URL
	cfg := Config{
		Harness:      HarnessVSH,
		DataDir:      filepath.Join(t.TempDir(), "data"),
		LLM:          LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{search},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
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
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projects[0]}); err != nil {
		t.Fatal(err)
	}
	wfs, err := NewWorkspaceFS(projects[0])
	if err != nil {
		t.Fatal(err)
	}
	run := func(mode core.PermissionMode, code string) string {
		t.Helper()
		out, err := ag.runVSHExec(ctx, wfs, mode, code)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, key) {
			t.Fatalf("server key leaked into output: %s", out)
		}
		return out
	}
	want := func(out string, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(out, p) {
				t.Fatalf("missing %s in %s", p, out)
			}
		}
	}

	// Discoverable, and a search is directly a table: filter, verify, re-read, re-parse.
	want(run(core.PermAuto, `
tool = vfs.read("/tools/web-search")
s = ops.http("web-search", "search", {"query": "vaccine cold chain", "max_results": 2})
best = ops.query_rows(s["evidence_id"], {"where": [{"field": "score", "op": ">", "value": 0.5}]})
check.row_count(s["evidence_id"], 2, "two results")
check.unique(s["evidence_id"], "url", "distinct pages")
again = vfs.read("/evidence/" + s["evidence_id"])
parsed = ops.parse_json(s["evidence_id"])
emit({"callable": str(tool).count("'callable_in_exec': True"), "rows": s["total_rows"], "urls": [r["url"] for r in best["preview_rows"]],
      "again": "a.example" in str(again), "parsed": parsed["total_rows"]})`),
		`"ok":true`, `"callable":1`, `"rows":2`, `"urls":["https://a.example/1"]`, `"again":true`, `"parsed":2`, `vaccine cold chain`)
	if len(bodies) != 1 || bodies[0]["query"] != "vaccine cold chain" || bodies[0]["max_results"] != float64(2) {
		t.Fatalf("request bodies = %v", bodies)
	}

	// Ask mode still wants a human, and undeclared (e.g. costlier) options never leave the server.
	want(run(core.PermAsk, `ops.http("web-search", "search", {"query": "x"})`), `"ok":false`, "Ask permission mode")
	want(run(core.PermAuto, `ops.http("web-search", "search", {"query": "x", "search_depth": "advanced"})`), `"ok":false`, "undeclared parameter")
	if len(bodies) != 1 {
		t.Fatalf("blocked searches reached the provider: %d requests", len(bodies))
	}

	// No hits is an empty table; a reply without the list stays readable text.
	reply = `{"results":[]}`
	want(run(core.PermAuto, `s = ops.http("web-search", "search", {"query": "x"})
check.row_count(s["evidence_id"], 0)
emit(s["total_rows"])`), `"ok":true`, `"result":0`)
	reply = `{"detail":"odd reply"}`
	want(run(core.PermAuto, `emit(ops.http("web-search", "search", {"query": "x"})["text"])`), `"ok":true`, "odd reply")
	status, reply = 432, `{"detail":{"error":"plan limit reached for `+key+`"}}`
	want(run(core.PermAuto, `ops.http("web-search", "search", {"query": "x"})`), `"ok":false`, "432", "plan limit reached")

	// A refused search is a plain failure that can be retried; a refused mutation stays unknown.
	for outcome, ep := range map[string]HTTPEndpointConfig{"failed": search.Endpoints[0], "unknown": {Method: "POST"}} {
		it := vshProposalItem{Kind: "http", FrozenEndpoint: &ep}
		if got := classifyCommitFailure(ctx, it, &httpStatusError{Method: "POST", StatusCode: 432}); got != outcome {
			t.Fatalf("read_only=%v: 432 classified %q, want %q", ep.ReadOnly, got, outcome)
		}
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
