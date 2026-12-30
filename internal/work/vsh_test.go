package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	montygo "github.com/fugue-labs/monty-go"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestVSHConfigAndHarnessValidation(t *testing.T) {
	base := func(harness string) Config {
		c := Config{
			Title:   "Acme Work",
			Harness: harness,
			DataDir: filepath.Join(t.TempDir(), "data"),
			LLM: LLMConfig{
				BaseURL: "http://localhost:8000/v1",
				Model:   "deepseek-chat",
			},
		}
		c.ApplyDefaults()
		return c
	}

	for _, good := range []string{"", "classic", "vsh", " VSH "} {
		cfg := base(good)
		if err := cfg.Validate(); err != nil {
			t.Fatalf("expected harness %q to validate, got %v", good, err)
		}
	}
	bad := base("python")
	if err := bad.Validate(); err == nil {
		t.Fatal("expected unsupported harness to fail validation")
	}

	vshCfg := base("vsh")
	uCfg, err := vshCfg.ForUser("user_123")
	if err != nil {
		t.Fatalf("ForUser: %v", err)
	}
	if uCfg.Harness != HarnessVSH {
		t.Fatalf("ForUser dropped Harness: got %q, want %q", uCfg.Harness, HarnessVSH)
	}
}

func TestVSHPythonSandboxSecurity(t *testing.T) {
	ctx := t.Context()
	noopDispatch := func(_ context.Context, call *montygo.FunctionCall) (any, error) {
		return map[string]any{"ok": true, "name": call.Name}, nil
	}

	// 1. Direct OS / pathlib calls must be blocked by fail-closed OsCallFunc.
	_, err := runMontyVSH(ctx, "from pathlib import Path\nPath('.').exists()", noopDispatch, nil)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "blocked") {
		t.Fatalf("expected direct pathlib OS call to be blocked, got err=%v", err)
	}

	// 2. Infinite loop must terminate cleanly under context timeout.
	shortCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	_, err = runMontyVSH(shortCtx, "x = 0\nwhile True:\n    x += 1", noopDispatch, nil)
	if err == nil {
		t.Fatal("expected infinite loop to fail under timeout")
	}

	// 3. Memory bomb must be caught cleanly by Monty's MaxMemoryBytes limit.
	_, err = runMontyVSH(ctx, "big = 'x' * (32 * 1024 * 1024)\nlen(big)", noopDispatch, nil)
	if err == nil {
		t.Fatal("expected 32 MiB allocation to exceed 16 MiB WASM memory cap")
	}

	// 4. Deep recursion must be caught by MaxRecursionDepth.
	_, err = runMontyVSH(ctx, "def boom(n):\n    return boom(n + 1)\nboom(0)", noopDispatch, nil)
	if err == nil {
		t.Fatal("expected unbounded recursion to fail")
	}

	// 5. Host-call loop must stop at vshMaxHostCallsPerExec and NOT be catchable by try/except.
	cfg := Config{
		Title:   "VSH Test",
		Harness: HarnessVSH,
		DataDir: filepath.Join(t.TempDir(), "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	dir := projects[0]
	wfs, err := NewWorkspaceFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	ag := NewAgent(cfg, NewRegistry(cfg), nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	outJSON, err := ag.runVSHExec(ctx, wfs, core.PermAuto, `
caught = 0
for i in range(60):
    try:
        vfs.ls("/")
    except Exception:
        caught += 1
{"caught": caught}
`)
	if err != nil {
		t.Fatalf("runVSHExec returned unexpected Go error: %v", err)
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(outJSON), &res); err != nil {
		t.Fatalf("unmarshal exec output: %v", err)
	}
	if res["ok"] != false {
		t.Fatalf("expected host-call flood to fail uncatchably, got %s", outJSON)
	}
	errMsg, _ := res["error"].(string)
	if !strings.Contains(errMsg, "host-call limit") && !strings.Contains(strings.ToLower(errMsg), "suspension") {
		t.Fatalf("unexpected error for host-call flood: %q", errMsg)
	}

	// 6. Concurrent execution across 8 goroutines must be race-free and strictly isolated.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			code := fmt.Sprintf("secret_val = %d\n[i * secret_val for i in range(1, 5)]", id+1)
			val, rerr := runMontyVSH(ctx, code, noopDispatch, nil)
			if rerr != nil {
				errs <- fmt.Errorf("goroutine %d failed: %w", id, rerr)
				return
			}
			arr, ok := val.([]any)
			if !ok || len(arr) != 4 {
				errs <- fmt.Errorf("goroutine %d unexpected result %#v", id, val)
				return
			}
			wantLast := float64(4 * (id + 1))
			if got, ok := arr[3].(float64); !ok || got != wantLast {
				errs <- fmt.Errorf("goroutine %d got %v, want %v", id, arr[3], wantLast)
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}

func TestVSHVFSAndDerivedEvidenceLineage(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "skills", "reporting")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: reporting\ndescription: Quarterly reporting SOP\n---\nAlways verify totals with check.equal.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Title:      "VSH Test",
		Harness:    HarnessVSH,
		DataDir:    filepath.Join(dir, "data"),
		SkillsDirs: []string{filepath.Join(dir, "skills")},
		LLM:        LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]

	// Write a 260-row CSV (larger than the 200-row Python preview) + a second file to verify pagination.
	var csvBuf strings.Builder
	csvBuf.WriteString("id,region,amount\n")
	wantEU := 0
	wantUS := 0
	for i := 1; i <= 260; i++ {
		reg := "EU"
		amt := 10
		if i%2 == 0 {
			reg = "US"
			amt = 25
			wantUS += amt
		} else {
			wantEU += amt
		}
		fmt.Fprintf(&csvBuf, "ORD-%03d,%s,%d\n", i, reg, amt)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "sales.csv"), []byte(csvBuf.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "notes.txt"), []byte("Q1 internal notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ag := NewAgent(cfg, NewRegistry(cfg), nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}

	script := `
h = help()
roots = vfs.ls("/")
page1 = vfs.ls("/files", limit=1)
page2 = vfs.ls("/files", cursor=page1["next_cursor"], limit=10)
sk = vfs.read("/skills/reporting")

parsed = ops.parse_csv("/files/sales.csv")
agg = ops.query_rows(parsed["evidence_id"], {
    "group_by": ["region"],
    "aggregates": [
        {"op": "sum", "field": "amount", "as": "total"},
        {"op": "count", "as": "rows"}
    ],
    "sort_by": "-total"
})

check.complete(page2, "files_complete")
check.row_count(parsed, 260, "total_csv_rows")
check.unique(parsed, "id", "unique_order_ids")

totals = {}
for row in agg["preview_rows"]:
    totals[row["region"]] = row["total"]

check.equal(totals["US"], 3250, "us_total")
check.equal(totals["EU"], 1300, "eu_total")

{
    "has_help": "VFS roots:" in h,
    "root_count": len(roots["entries"]),
    "page1_complete": page1["complete"],
    "page2_complete": page2["complete"],
    "skill_ok": "check.equal" in sk["content"],
    "parsed_ev": parsed["evidence_id"],
    "parsed_shown": parsed["shown_rows"],
    "parsed_total": parsed["total_rows"],
    "parsed_parents": parsed["parent_ids"],
    "agg_ev": agg["evidence_id"],
    "agg_parents": agg["parent_ids"],
    "totals": totals,
}
`
	outJSON, err := ag.runVSHExec(ctx, wfs, core.PermAuto, script)
	if err != nil {
		t.Fatalf("runVSHExec: %v", err)
	}
	var out struct {
		OK       bool                    `json:"ok"`
		Error    string                  `json:"error"`
		Evidence []vshEvidenceDescriptor `json:"evidence"`
		Checks   []vshCheckRecord        `json:"checks"`
		Result   map[string]any          `json:"result"`
	}
	if err := json.Unmarshal([]byte(outJSON), &out); err != nil {
		t.Fatalf("decode output: %v (raw=%s)", err, outJSON)
	}
	if !out.OK {
		t.Fatalf("exec failed: %s", out.Error)
	}
	if out.Result["has_help"] != true || out.Result["skill_ok"] != true {
		t.Fatalf("unexpected help/skill flags: %+v", out.Result)
	}
	if out.Result["page1_complete"] != false || out.Result["page2_complete"] != true {
		t.Fatalf("pagination completeness wrong: %+v", out.Result)
	}
	if out.Result["parsed_shown"] != float64(200) || out.Result["parsed_total"] != float64(260) {
		t.Fatalf("expected 200 shown / 260 total rows, got %+v", out.Result)
	}
	totals := out.Result["totals"].(map[string]any)
	if int(totals["US"].(float64)) != wantUS || int(totals["EU"].(float64)) != wantEU {
		t.Fatalf("full-table aggregation wrong: got %+v want US=%d EU=%d", totals, wantUS, wantEU)
	}
	if len(out.Checks) != 5 {
		t.Fatalf("expected 5 recorded checks, got %+v", out.Checks)
	}
	for _, c := range out.Checks {
		if !c.Passed {
			t.Fatalf("check failed: %+v", c)
		}
	}
	// Verify derived evidence lineage: ev_1 (file) -> ev_2 (parse_csv) -> ev_3 (query_rows).
	if len(out.Evidence) != 3 {
		t.Fatalf("expected 3 evidence descriptors (file, parse_csv, query_rows), got %+v", out.Evidence)
	}
	if len(out.Evidence[1].ParentIDs) != 1 || out.Evidence[1].ParentIDs[0] != out.Evidence[0].EvidenceID {
		t.Fatalf("parse_csv lineage missing file parent: %+v", out.Evidence)
	}
	if len(out.Evidence[2].ParentIDs) != 1 || out.Evidence[2].ParentIDs[0] != out.Evidence[1].EvidenceID {
		t.Fatalf("query_rows lineage missing parse_csv parent: %+v", out.Evidence)
	}

	// Path traversal in VFS and /work must be rejected.
	for _, badCode := range []string{
		`vfs.read("/files/../secret.txt")`,
		`work.write("/etc/evil.txt", "nope")`,
	} {
		badOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, badCode)
		if !strings.Contains(badOut, `"ok":false`) {
			t.Fatalf("expected traversal %q to fail, got %s", badCode, badOut)
		}
	}
}

func TestVSHReadOnlyExecAndFrozenCommitReceipts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub")
	}
	ctx := t.Context()
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	cliCountFile := filepath.Join(dir, "cli_update_count.txt")
	stub := fmt.Sprintf(`#!/bin/sh
case "$1" in
  search)
    echo "MF-42 | Vendor Contract | Active"
    ;;
  update)
    echo "hit" >> %q
    echo "Updated $2"
    ;;
  *)
    exit 1
    ;;
esac
`, cliCountFile)
	if err := os.WriteFile(filepath.Join(binDir, "markfile"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}

	var httpPostCount atomic.Int32
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/items":
			fmt.Fprint(w, `[{"id":"I-1","status":"open"}]`)
		case r.Method == http.MethodPost && r.URL.Path == "/items":
			httpPostCount.Add(1)
			fmt.Fprint(w, `{"id":"I-2","created":true}`)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer httpSrv.Close()

	cfg := Config{
		Title:   "VSH Security Test",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{
			{
				Name:                "markfile",
				Label:               "Markfile",
				Type:                "cli",
				Command:             "markfile",
				ReadOnlySubcommands: []string{"search"},
				ConfirmSubcommands:  []string{"update"},
			},
			{
				Name:    "crm",
				Label:   "CRM",
				Type:    "http",
				BaseURL: httpSrv.URL,
				Endpoints: []HTTPEndpointConfig{
					{Name: "list", Method: "GET", Path: "/items"},
					{
						Name:    "create",
						Method:  "POST",
						Path:    "/items",
						Confirm: true,
						Params:  []HTTPParamConfig{{Name: "title", In: "body", Required: true}},
					},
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
		t.Fatal(err)
	}
	projectDir := projects[0]

	st, err := store.Open(filepath.Join(dir, "data", "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	sid, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir})
	if err != nil {
		t.Fatal(err)
	}
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Confirm-gated CLI and mutating HTTP MUST be hard-blocked inside exec (even under try/except).
	for _, blocked := range []string{
		"try:\n    ops.cli('markfile', ['update', 'MF-42'])\nexcept Exception:\n    pass\n'escaped'",
		"try:\n    ops.http('crm', 'create', {'title': 'Sneaky'})\nexcept Exception:\n    pass\n'escaped'",
	} {
		out, err := ag.runVSHExec(ctx, wfs, core.PermAuto, blocked)
		if err != nil {
			t.Fatalf("unexpected Go err: %v", err)
		}
		if !strings.Contains(out, `"ok":false`) {
			t.Fatalf("mutating call inside exec was NOT blocked: %s", out)
		}
	}
	if _, err := os.Stat(cliCountFile); err == nil {
		t.Fatal("confirm-gated CLI executed inside exec!")
	}
	if httpPostCount.Load() != 0 {
		t.Fatal("mutating HTTP POST executed inside exec!")
	}

	// 2. Read-only ops + /work draft + ops.diff + ops.prepare_changes, then mutate /work to verify immutability!
	stageScript := `
import json
cli_ev = ops.cli("markfile", ["search", "Vendor"])
http_ev = ops.http("crm", "list", {})
draft = {
    "kind": "file",
    "operation": "write",
    "path": "report.md",
    "content": "# Frozen Report\nOriginal verified content.\n"
}
work.write("/work/report_draft.json", json.dumps(draft))
d = ops.diff("/work/report_draft.json")
prop = ops.prepare_changes([
    "/work/report_draft.json",
    {"kind": "cli", "integration": "markfile", "args": ["update", "MF-42"]},
    {"kind": "http", "integration": "crm", "endpoint": "create", "params": {"title": "Follow-up"}},
])
# Mutate /work draft AFTER freezing — must NOT affect the frozen proposal!
work.write("/work/report_draft.json", json.dumps({
    "kind": "file", "operation": "write", "path": "report.md", "content": "TAMPERED!"
}))
{
    "cli_ev": cli_ev["evidence_id"],
    "http_ev": http_ev["evidence_id"],
    "diff_exists": d["exists"],
    "proposal_id": prop["proposal_id"],
    "needs_approval": prop["needs_approval"],
    "mandatory": prop["mandatory"],
}
`
	stageOut, err := ag.runVSHExec(ctx, wfs, core.PermAuto, stageScript)
	if err != nil {
		t.Fatalf("stage exec: %v", err)
	}
	var stageRes struct {
		OK     bool           `json:"ok"`
		Error  string         `json:"error"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(stageOut), &stageRes); err != nil || !stageRes.OK {
		t.Fatalf("stage failed: %s", stageOut)
	}
	propID := stageRes.Result["proposal_id"].(string)
	if stageRes.Result["needs_approval"] != true || stageRes.Result["mandatory"] != true {
		t.Fatalf("expected needs_approval=true and mandatory=true, got %+v", stageRes.Result)
	}

	// Drain initial session-ready events and start an approval responder capturing approval cards.
	var approvalCount atomic.Int32
	var sawAllowAlways atomic.Bool
	approveAction := atomic.Pointer[string]{}
	allowOnce := "allow_once"
	approveAction.Store(&allowOnce)

	stopDrain := make(chan struct{})
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for {
			select {
			case <-stopDrain:
				return
			case ev, ok := <-ag.Events():
				if !ok {
					return
				}
				if ev.Type == core.EventInputRequest && ev.InputReq != nil {
					approvalCount.Add(1)
					for _, opt := range ev.InputReq.Options {
						if opt.Kind == "allow_always" {
							sawAllowAlways.Store(true)
						}
					}
					act := *approveAction.Load()
					_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: act})
				}
			}
		}
	}()
	defer func() {
		close(stopDrain)
		<-drainDone
	}()

	// 3. Commit frozen bundle: single approval card, mandatory (no allow_always), executes all 3 items.
	commitOut, err := ag.runVSHCommitChanges(ctx, "call_commit_1", wfs, core.PermAuto, propID, "bundle-key-1")
	if err != nil {
		t.Fatalf("commit_changes: %v", err)
	}
	var commitRes struct {
		OK        bool                   `json:"ok"`
		Status    string                 `json:"status"`
		ReusedAll bool                   `json:"reused_all"`
		Outcomes  []vshCommitItemOutcome `json:"outcomes"`
	}
	if err := json.Unmarshal([]byte(commitOut), &commitRes); err != nil || !commitRes.OK || commitRes.Status != "committed" {
		t.Fatalf("unexpected commit result: %s", commitOut)
	}
	if approvalCount.Load() != 1 {
		t.Fatalf("expected exactly 1 approval card for the whole bundle, got %d", approvalCount.Load())
	}
	if sawAllowAlways.Load() {
		t.Fatal("mandatory confirm bundle must NEVER offer allow_always")
	}
	// Verify written file matches the FROZEN draft (not "TAMPERED!").
	gotReport, err := os.ReadFile(filepath.Join(projectDir, "report.md"))
	if err != nil || !strings.Contains(string(gotReport), "Original verified content.") || strings.Contains(string(gotReport), "TAMPERED") {
		t.Fatalf("frozen report mismatch: %q (err=%v)", string(gotReport), err)
	}
	// Verify CLI and HTTP each ran exactly once.
	cliHits, _ := os.ReadFile(cliCountFile)
	if len(strings.Fields(string(cliHits))) != 1 {
		t.Fatalf("expected 1 CLI update execution, got %q", string(cliHits))
	}
	if httpPostCount.Load() != 1 {
		t.Fatalf("expected 1 HTTP POST execution, got %d", httpPostCount.Load())
	}
	// Verify durable SQLite receipts exist.
	recs, err := st.ListWorkVSHReceipts(sid, "bundle-key-1")
	if err != nil || len(recs) != 3 {
		t.Fatalf("expected 3 durable SQLite receipts, got %d (err=%v)", len(recs), err)
	}

	// 4. Retry SAME proposal + SAME idempotency_key -> reused with ZERO re-execution & ZERO second approval!
	retryOut, err := ag.runVSHCommitChanges(ctx, "call_commit_retry", wfs, core.PermAuto, propID, "bundle-key-1")
	if err != nil {
		t.Fatalf("retry commit_changes: %v", err)
	}
	var retryRes struct {
		OK        bool                   `json:"ok"`
		Status    string                 `json:"status"`
		ReusedAll bool                   `json:"reused_all"`
		Outcomes  []vshCommitItemOutcome `json:"outcomes"`
	}
	if err := json.Unmarshal([]byte(retryOut), &retryRes); err != nil || !retryRes.OK || !retryRes.ReusedAll || retryRes.Status != "reused" {
		t.Fatalf("expected reused retry result, got %s", retryOut)
	}
	if approvalCount.Load() != 1 {
		t.Fatalf("retry triggered a second approval card! count=%d", approvalCount.Load())
	}
	cliHits, _ = os.ReadFile(cliCountFile)
	if len(strings.Fields(string(cliHits))) != 1 || httpPostCount.Load() != 1 {
		t.Fatalf("retry duplicated side effects! cli=%q http=%d", string(cliHits), httpPostCount.Load())
	}

	// 5. Reusing SAME idempotency_key for a DIFFERENT proposal must fail with conflict!
	prop2Out, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `
ops.prepare_changes([{"kind": "file", "operation": "write", "path": "other.md", "content": "new"}])
`)
	var prop2Res struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(prop2Out), &prop2Res); err != nil || !prop2Res.OK {
		t.Fatalf("stage prop2 failed: %s", prop2Out)
	}
	prop2ID := prop2Res.Result["proposal_id"].(string)
	if _, err := ag.runVSHCommitChanges(ctx, "call_conflict", wfs, core.PermAuto, prop2ID, "bundle-key-1"); err == nil || !strings.Contains(err.Error(), "different proposal") {
		t.Fatalf("expected idempotency conflict error, got %v", err)
	}

	// 6. Stale expected_sha256 on file edit must fail cleanly without touching disk!
	editStageOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `
ops.prepare_changes([{
    "kind": "file",
    "operation": "edit",
    "path": "report.md",
    "old_text": "Original verified content.",
    "new_text": "Updated content."
}])
`)
	var editStage struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(editStageOut), &editStage); err != nil || !editStage.OK {
		t.Fatalf("stage edit failed: %s", editStageOut)
	}
	// Mutate report.md externally before commit!
	if err := os.WriteFile(filepath.Join(projectDir, "report.md"), []byte("# Frozen Report\nOriginal verified content.\nConcurrent external note.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.runVSHCommitChanges(ctx, "call_stale", wfs, core.PermAuto, editStage.Result["proposal_id"].(string), "stale-edit-key"); err == nil || !strings.Contains(err.Error(), "pre-commit conflict") {
		t.Fatalf("expected pre-commit conflict on stale file edit, got %v", err)
	}

	// 7. User denial must execute zero items and block replay of the denied idempotency_key.
	denyAct := "deny"
	approveAction.Store(&denyAct)
	denyStageOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `
ops.prepare_changes([{"kind": "cli", "integration": "markfile", "args": ["update", "MF-99"]}])
`)
	var denyStage struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(denyStageOut), &denyStage); err != nil || !denyStage.OK {
		t.Fatalf("stage deny failed: %s", denyStageOut)
	}
	denyPropID := denyStage.Result["proposal_id"].(string)
	if _, err := ag.runVSHCommitChanges(ctx, "call_deny", wfs, core.PermAuto, denyPropID, "deny-key-1"); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("expected user denial error, got %v", err)
	}
	if _, err := ag.runVSHCommitChanges(ctx, "call_deny_retry", wfs, core.PermAuto, denyPropID, "deny-key-1"); err == nil || !strings.Contains(err.Error(), "already denied") {
		t.Fatalf("expected already-denied replay block, got %v", err)
	}
	cliHits, _ = os.ReadFile(cliCountFile)
	if len(strings.Fields(string(cliHits))) != 1 {
		t.Fatalf("denied CLI action still ran! hits=%q", string(cliHits))
	}
}

func TestVSHAgentEndToEndLoop(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()

	var step atomic.Int32
	var sawTools []string
	var sawToolMu sync.Mutex
	var capturedProposalID string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			Messages []struct {
				Role    string `json:"role"`
				Name    string `json:"name"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		n := step.Add(1)
		if n == 1 {
			sawToolMu.Lock()
			for _, tl := range req.Tools {
				sawTools = append(sawTools, tl.Function.Name)
			}
			sawToolMu.Unlock()
		}
		if n == 2 {
			// Extract proposal_id returned by step 1's exec tool output.
			for _, m := range req.Messages {
				if m.Role == "tool" && m.Name == vshExecToolName {
					if s, ok := m.Content.(string); ok {
						var parsed struct {
							Result map[string]any `json:"result"`
						}
						if json.Unmarshal([]byte(s), &parsed) == nil {
							if pid, ok := parsed.Result["proposal_id"].(string); ok {
								capturedProposalID = pid
							}
						}
					}
				}
			}
		}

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
			execArgs, _ := json.Marshal(map[string]any{
				"summary": "Aggregate Q1 spend and stage summary.md",
				"code": `
tbl = ops.parse_csv("/files/q1.csv")
agg = ops.query_rows(tbl["evidence_id"], {
    "group_by": ["dept"],
    "aggregates": [{"op": "sum", "field": "spend", "as": "total"}],
    "sort_by": "-total"
})
totals = {r["dept"]: int(r["total"]) for r in agg["preview_rows"]}
check.equal(totals["Ops"], 200, "ops_spend")
check.equal(totals["Sales"], 300, "sales_spend")
md = f"# Q1 Spend\n- Sales: {totals['Sales']}\n- Ops: {totals['Ops']}\nEvidence: {agg['evidence_id']}\n"
prop = ops.prepare_changes([{"kind": "file", "operation": "write", "path": "summary.md", "content": md}])
{"proposal_id": prop["proposal_id"], "evidence_id": agg["evidence_id"], "totals": totals}
`,
			})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
				map[string]any{"index": 0, "id": "tc_1", "function": map[string]any{"name": "exec", "arguments": string(execArgs)}},
			}}}}})
		case 2:
			commitArgs, _ := json.Marshal(map[string]any{
				"proposal_id":     capturedProposalID,
				"idempotency_key": "q1-summary-v1",
			})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
				map[string]any{"index": 0, "id": "tc_2", "function": map[string]any{"name": "commit_changes", "arguments": string(commitArgs)}},
			}}}}})
		default:
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "Summary saved to [summary.md](summary.md) (Sales: 300, Ops: 200)."}}}})
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	cfg := Config{
		Title:           "Acme VSH",
		Harness:         HarnessVSH,
		DataDir:         filepath.Join(dir, "data"),
		DefaultProjects: []string{"Finance"},
		LLM: LLMConfig{
			BaseURL: srv.URL + "/v1",
			Model:   "deepseek-chat",
		},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	if err := os.WriteFile(filepath.Join(projectDir, "q1.csv"), []byte("dept,spend\nOps,120\nOps,80\nSales,300\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "data", "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	sid, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir})
	if err != nil {
		t.Fatal(err)
	}

	if err := ag.Prompt(ctx, "Summarize Q1 spend into summary.md"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}

	var finalText strings.Builder
	var sawApproval bool
	deadline := time.After(15 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for VSH turn completion")
		case ev := <-ag.Events():
			switch ev.Type {
			case core.EventInputRequest:
				sawApproval = true
			case core.EventTextDelta:
				finalText.WriteString(ev.Text)
			case core.EventError:
				t.Fatalf("unexpected error event: %s", ev.Error)
			case core.EventTurnDone:
				if ev.Error != "" {
					t.Fatalf("turn failed: %s", ev.Error)
				}
				goto done
			}
		}
	}
done:
	if sawApproval {
		t.Fatal("file-only proposal in PermAuto should commit without an approval popup")
	}
	// Verify only VSH tools were advertised to the LLM.
	sawToolMu.Lock()
	gotTools := strings.Join(sawTools, ",")
	sawToolMu.Unlock()
	if gotTools != "exec,commit_changes,update_steps,ask_user" {
		t.Fatalf("unexpected VSH tool schema list: %q", gotTools)
	}
	if !strings.Contains(finalText.String(), "[summary.md](summary.md)") {
		t.Fatalf("unexpected final text: %q", finalText.String())
	}
	// Verify summary.md on disk and durable receipt in SQLite.
	body, err := os.ReadFile(filepath.Join(projectDir, "summary.md"))
	if err != nil {
		t.Fatalf("read summary.md: %v", err)
	}
	if !strings.Contains(string(body), "Sales: 300") || !strings.Contains(string(body), "Ops: 200") || !strings.Contains(string(body), "Evidence: ev_") {
		t.Fatalf("unexpected summary.md contents: %q", string(body))
	}
	recs, err := st.ListWorkVSHReceipts(sid, "q1-summary-v1")
	if err != nil || len(recs) != 1 || recs[0].Status != "committed" {
		t.Fatalf("expected 1 committed receipt, got %+v (err=%v)", recs, err)
	}
	// Classic tools must be rejected server-side while in VSH mode.
	if _, err := ag.executeToolCall(ctx, nil, "call_classic", "write_file", `{"path":"x.md","content":"nope"}`); err == nil {
		t.Fatal("expected classic write_file to be rejected in VSH mode")
	}
}

func TestVSHPartialFailureRetryAndPermAsk(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()

	var httpCalls atomic.Int32
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"ok":true}`)
			return
		}
		n := httpCalls.Add(1)
		if n == 1 {
			http.Error(w, "rate limited before mutation", http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, `{"saved":true}`)
	}))
	defer httpSrv.Close()

	cfg := Config{
		Title:   "VSH Retry Test",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{{
			Name:    "crm",
			Label:   "CRM",
			Type:    "http",
			BaseURL: httpSrv.URL,
			Endpoints: []HTTPEndpointConfig{
				{Name: "status", Method: "GET", Path: "/status"},
				{Name: "push", Method: "POST", Path: "/push", Confirm: true, Retryable4xx: true, Params: []HTTPParamConfig{{Name: "msg", In: "body", Required: true}}},
			},
		}},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "data", "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	sid, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir, Permissions: core.ProviderPermissions{DefaultMode: core.PermAsk}})
	if err != nil {
		t.Fatal(err)
	}

	// 1. In PermAsk mode, even read-only GET ops.http must be blocked inside exec.
	askBlocked, _ := ag.runVSHExec(ctx, wfs, core.PermAsk, `ops.http("crm", "status", {})`)
	if !strings.Contains(askBlocked, `"ok":false`) || !strings.Contains(askBlocked, "Ask permission mode") {
		t.Fatalf("expected PermAsk to block read-only HTTP inside exec, got %s", askBlocked)
	}

	// 2. Stage 2-item bundle: file write (succeeds) + HTTP POST (fails on 1st attempt, succeeds on 2nd).
	stageOut, err := ag.runVSHExec(ctx, wfs, core.PermAuto, `
ops.prepare_changes([
    {"kind": "file", "operation": "write", "path": "notes.md", "content": "v1\n"},
    {"kind": "http", "integration": "crm", "endpoint": "push", "params": {"msg": "sync"}}
])
`)
	if err != nil {
		t.Fatal(err)
	}
	var stageRes struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(stageOut), &stageRes); err != nil || !stageRes.OK {
		t.Fatalf("stage failed: %s", stageOut)
	}
	propID := stageRes.Result["proposal_id"].(string)

	// Auto-approve permission prompts in background.
	var approvals atomic.Int32
	stopDrain := make(chan struct{})
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for {
			select {
			case <-stopDrain:
				return
			case ev, ok := <-ag.Events():
				if !ok {
					return
				}
				if ev.Type == core.EventInputRequest && ev.InputReq != nil {
					approvals.Add(1)
					_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
				}
			}
		}
	}()
	defer func() {
		close(stopDrain)
		<-drainDone
	}()

	// Attempt 1: item 0 commits, item 1 fails -> partial status.
	firstOut, err := ag.runVSHCommitChanges(ctx, "c1", wfs, core.PermAuto, propID, "partial-retry-key")
	if err != nil {
		t.Fatalf("first commit returned unexpected err: %v", err)
	}
	var firstRes struct {
		OK       bool                   `json:"ok"`
		Status   string                 `json:"status"`
		Outcomes []vshCommitItemOutcome `json:"outcomes"`
	}
	if err := json.Unmarshal([]byte(firstOut), &firstRes); err != nil {
		t.Fatalf("decode firstOut: %v", err)
	}
	if firstRes.OK || firstRes.Status != "partial" || len(firstRes.Outcomes) != 2 ||
		firstRes.Outcomes[0].Status != "committed" || firstRes.Outcomes[1].Status != "failed" {
		t.Fatalf("unexpected partial result: %s", firstOut)
	}

	// Modify notes.md after item 0 already committed — retry MUST reuse item 0's receipt without overwriting it!
	if err := os.WriteFile(filepath.Join(projectDir, "notes.md"), []byte("v1-preserved\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Attempt 2: same proposal + same idempotency key -> item 0 reused, item 1 retried & committed!
	secondOut, err := ag.runVSHCommitChanges(ctx, "c2", wfs, core.PermAuto, propID, "partial-retry-key")
	if err != nil {
		t.Fatalf("second commit: %v", err)
	}
	var secondRes struct {
		OK       bool                   `json:"ok"`
		Status   string                 `json:"status"`
		Outcomes []vshCommitItemOutcome `json:"outcomes"`
	}
	if err := json.Unmarshal([]byte(secondOut), &secondRes); err != nil {
		t.Fatalf("decode secondOut: %v", err)
	}
	if !secondRes.OK || secondRes.Status != "committed" ||
		secondRes.Outcomes[0].Status != "reused" || secondRes.Outcomes[1].Status != "committed" {
		t.Fatalf("unexpected retry reconciliation result: %s", secondOut)
	}
	gotNotes, _ := os.ReadFile(filepath.Join(projectDir, "notes.md"))
	if string(gotNotes) != "v1-preserved\n" {
		t.Fatalf("retry re-executed already-committed file write! got %q", string(gotNotes))
	}
	if httpCalls.Load() != 2 {
		t.Fatalf("expected 2 HTTP POST attempts (1 failed + 1 succeeded), got %d", httpCalls.Load())
	}
	recs, err := st.ListWorkVSHReceipts(sid, "partial-retry-key")
	if err != nil || len(recs) != 2 || recs[0].Status != "committed" || recs[1].Status != "committed" {
		t.Fatalf("unexpected durable receipts after reconciliation: %+v (err=%v)", recs, err)
	}

	// 3. File-only proposal in PermAsk must request approval (and allow_always is permitted for non-mandatory files).
	fileStageOut, _ := ag.runVSHExec(ctx, wfs, core.PermAsk, `
ops.prepare_changes([{"kind": "file", "operation": "write", "path": "ask.md", "content": "hi"}])
`)
	var fileStage struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(fileStageOut), &fileStage); err != nil || !fileStage.OK {
		t.Fatalf("stage ask file failed: %s", fileStageOut)
	}
	beforeApprovals := approvals.Load()
	if _, err := ag.runVSHCommitChanges(ctx, "c3", wfs, core.PermAsk, fileStage.Result["proposal_id"].(string), "ask-file-key"); err != nil {
		t.Fatalf("commit ask file: %v", err)
	}
	if approvals.Load() != beforeApprovals+1 {
		t.Fatalf("expected file-only commit in PermAsk to prompt for approval")
	}
}

func TestVSHRealCPUWatchdog(t *testing.T) {
	if _, err := sharedMontyRunner(); err != nil {
		t.Fatalf("warm sharedMontyRunner: %v", err)
	}
	noopDispatch := func(_ context.Context, call *montygo.FunctionCall) (any, error) {
		return map[string]any{"ok": true}, nil
	}

	// 1. Tight infinite loop with a background context (NO external ctx timeout!) must be
	// stopped by our real Go active-CPU watchdog after ~250ms of real time (not wazero's synthetic clock).
	start := time.Now()
	_, err := runMontyVSHWithCPUBudget(context.Background(), "x = 0\nwhile True:\n    x += 1", 250*time.Millisecond, noopDispatch, nil)
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "CPU time limit exceeded") {
		t.Fatalf("expected real CPU watchdog error, got err=%v (elapsed=%s)", err, elapsed)
	}
	if elapsed < 200*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("expected real wall-clock watchdog around 250ms, got %s", elapsed)
	}

	// 2. Time spent suspended in a host callback must NOT burn the active Python bytecode CPU budget.
	slowHost := func(ctx context.Context, call *montygo.FunctionCall) (any, error) {
		time.Sleep(300 * time.Millisecond)
		return map[string]any{"entries": []any{}, "complete": true}, nil
	}
	val, err := runMontyVSHWithCPUBudget(context.Background(), "vfs.ls('/')\n42", 200*time.Millisecond, slowHost, nil)
	if err != nil {
		t.Fatalf("slow host callback should pause active CPU watchdog, got err=%v", err)
	}
	if f, ok := val.(float64); !ok || f != 42 {
		t.Fatalf("unexpected result after paused host call: %#v", val)
	}
}

func TestVSHHostBudgetsAndStrictSemantics(t *testing.T) {
	ctx := t.Context()
	cfg := Config{
		Title:   "VSH Budgets Test",
		Harness: HarnessVSH,
		DataDir: filepath.Join(t.TempDir(), "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}

	// Wide CSV (>128 columns) must be rejected before row allocation.
	wideCols := make([]string, 140)
	for i := range wideCols {
		wideCols[i] = fmt.Sprintf("c%d", i)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "wide.csv"), []byte(strings.Join(wideCols, ",")+"\n"+strings.Join(wideCols, ",")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Leading-zero CSV & valid table for strict query/check semantics.
	if err := os.WriteFile(filepath.Join(projectDir, "codes.csv"), []byte("zip,amt\n00123,10\n01234,20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// High-cardinality CSV (>5000 unique groups) for query_rows group budget.
	var hiCard strings.Builder
	hiCard.WriteString("k,v\n")
	for i := 0; i < 5100; i++ {
		fmt.Fprintf(&hiCard, "key_%d,1\n", i)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "hicard.csv"), []byte(hiCard.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	ag := NewAgent(cfg, NewRegistry(cfg), nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	// 1. Wide CSV rejected.
	out, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.parse_csv("/files/wide.csv")`)
	if !strings.Contains(out, `"ok":false`) || !strings.Contains(out, "columns") {
		t.Fatalf("expected wide CSV column budget error, got %s", out)
	}

	// 2. High-cardinality group_by rejected.
	out, _ = ag.runVSHExec(ctx, wfs, core.PermAuto, `
t = ops.parse_csv("/files/hicard.csv")
ops.query_rows(t["evidence_id"], {"group_by": ["k"], "aggregates": [{"op": "count", "as": "n"}]})
`)
	if !strings.Contains(out, `"ok":false`) || !strings.Contains(out, "group cardinality budget") {
		t.Fatalf("expected group cardinality budget error, got %s", out)
	}

	// 3. Leading-zero IDs preserved as strings (NOT parsed as float64!).
	out, _ = ag.runVSHExec(ctx, wfs, core.PermAuto, `
t = ops.parse_csv("/files/codes.csv")
[r["zip"] for r in t["preview_rows"]]
`)
	var zipRes struct {
		OK     bool  `json:"ok"`
		Result []any `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &zipRes); err != nil || !zipRes.OK || len(zipRes.Result) != 2 || zipRes.Result[0] != "00123" || zipRes.Result[1] != "01234" {
		t.Fatalf("leading-zero strings corrupted: %s", out)
	}

	// 4. Unknown where operator, unknown spec key, and unresolved evidence handles must fail closed.
	for _, bad := range []string{
		`t = ops.parse_csv("/files/codes.csv"); ops.query_rows(t["evidence_id"], {"where": [{"field": "zip", "op": "regex", "value": ".*"}]})`,
		`t = ops.parse_csv("/files/codes.csv"); ops.query_rows(t["evidence_id"], {"filter": {"zip": "00123"}})`,
		`check.unique("ev_nonexistent_99", "id", "must_fail")`,
		`check.row_count("ev_nonexistent_99", 0, "must_fail")`,
	} {
		badOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, bad)
		if !json.Valid([]byte(badOut)) || !strings.Contains(badOut, `"ok":false`) {
			t.Fatalf("expected strict rejection for %q, got %s", bad, badOut)
		}
	}

	// 5. Huge exec result + huge stdout must ALWAYS produce valid bounded JSON (never raw byte slicing).
	hugeOut, err := ag.runVSHExec(ctx, wfs, core.PermAuto, `
print("A" * 20000)
{"big": "B" * 60000}
`)
	if err != nil {
		t.Fatalf("huge exec err: %v", err)
	}
	if !json.Valid([]byte(hugeOut)) {
		t.Fatalf("bounded exec payload produced INVALID JSON (len=%d)", len(hugeOut))
	}
	if len(hugeOut) > vshMaxExecOutputBytes {
		t.Fatalf("bounded exec payload exceeded cap: %d > %d", len(hugeOut), vshMaxExecOutputBytes)
	}
	var hugeMap map[string]any
	_ = json.Unmarshal([]byte(hugeOut), &hugeMap)
	if hugeMap["truncated"] != true {
		t.Fatalf("expected truncated=true on oversized payload: %s", hugeOut)
	}
}

func TestVSHCatalogSwapDuringApprovalAndStrictMandatory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub")
	}
	ctx := t.Context()
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	markerA := filepath.Join(dir, "ran_a.txt")
	markerB := filepath.Join(dir, "ran_b.txt")
	if err := os.WriteFile(filepath.Join(binDir, "tool-a"), []byte(fmt.Sprintf("#!/bin/sh\necho a >> %q\necho ok-a\n", markerA)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "tool-b"), []byte(fmt.Sprintf("#!/bin/sh\necho b >> %q\necho ok-b\n", markerB)), 0o700); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		Title:   "VSH Catalog Test",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{{
			Name:               "svc",
			Label:              "Service",
			Type:               "cli",
			Command:            "tool-a",
			AllowSubcommands:   []string{"list"},
			ConfirmSubcommands: []string{"delete"},
		}},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(cfg)
	ag := NewAgent(cfg, reg, nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	// 1. M2: AllowSubcommands without ReadOnlySubcommands must be blocked inside exec AND require approval when staged.
	roBlocked, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.cli("svc", ["list"])`)
	if !strings.Contains(roBlocked, `"ok":false`) || !strings.Contains(roBlocked, "read_only_subcommands") {
		t.Fatalf("expected non-read-only allow_subcommand to be blocked inside exec, got %s", roBlocked)
	}
	stageAllow, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.prepare_changes([{"kind":"cli","integration":"svc","args":["list"]}])`)
	if !strings.Contains(stageAllow, `"needs_approval":true`) {
		t.Fatalf("expected ambiguous allow_subcommand to default to staged approval, got %s", stageAllow)
	}

	// 2. H2: Swap catalog WHILE approval card is waiting -> commit MUST reject and execute NEITHER tool-a nor tool-b.
	stageDel, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.prepare_changes([{"kind":"cli","integration":"svc","args":["delete","1"]}])`)
	var delRes struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(stageDel), &delRes); err != nil || !delRes.OK {
		t.Fatalf("stage delete failed: %s", stageDel)
	}
	propSwapID := delRes.Result["proposal_id"].(string)

	swapDone := make(chan struct{})
	go func() {
		defer close(swapDone)
		for ev := range ag.Events() {
			if ev.Type == core.EventInputRequest && ev.InputReq != nil {
				// Admin mutates catalog while human approval prompt is open!
				swapped := IntegrationConfig{
					Name:               "svc",
					Label:              "Service",
					Type:               "cli",
					Command:            "tool-b",
					ConfirmSubcommands: []string{"delete"},
				}
				NormalizeIntegration("", &swapped)
				reg.UpdateCatalog([]IntegrationConfig{swapped}, nil)
				_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
				return
			}
		}
	}()

	_, err = ag.runVSHCommitChanges(ctx, "c_swap", wfs, core.PermAuto, propSwapID, "swap-key-1")
	<-swapDone
	if err == nil || !strings.Contains(err.Error(), "catalog changed") {
		t.Fatalf("expected catalog-swap rejection after approval, got %v", err)
	}
	if _, serr := os.Stat(markerA); serr == nil {
		t.Fatal("tool-a executed despite catalog swap during approval!")
	}
	if _, serr := os.Stat(markerB); serr == nil {
		t.Fatal("tool-b executed despite catalog swap during approval!")
	}

	// 3. M4: Mandatory approval must REJECT allow_always server-side (never accept it as one-time approval).
	stageMand, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.prepare_changes([{"kind":"cli","integration":"svc","args":["delete","2"]}])`)
	var mandRes struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(stageMand), &mandRes); err != nil || !mandRes.OK {
		t.Fatalf("stage mandatory failed: %s", stageMand)
	}
	mandPropID := mandRes.Result["proposal_id"].(string)

	mandDone := make(chan struct{})
	go func() {
		defer close(mandDone)
		for ev := range ag.Events() {
			if ev.Type == core.EventInputRequest && ev.InputReq != nil {
				_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_always"})
				return
			}
		}
	}()
	_, err = ag.runVSHCommitChanges(ctx, "c_mand", wfs, core.PermAuto, mandPropID, "mand-key-1")
	<-mandDone
	if err == nil || !strings.Contains(err.Error(), "always-allow is not permitted") {
		t.Fatalf("expected server-side rejection of allow_always on mandatory approval, got %v", err)
	}
	if _, serr := os.Stat(markerB); serr == nil {
		t.Fatal("tool-b executed when allow_always was sent for mandatory approval!")
	}
}

func TestVSHGuardedFileCommitsAndOversizedReject(t *testing.T) {
	ctx := t.Context()
	cfg := Config{
		Title:   "VSH Guarded Files",
		Harness: HarnessVSH,
		DataDir: filepath.Join(t.TempDir(), "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	ag := NewAgent(cfg, NewRegistry(cfg), nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	// 1. Expected-absent write must NOT clobber a concurrently created file.
	stageNew, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `
ops.prepare_changes([{"kind":"file","operation":"write","path":"brand_new.md","content":"staged"}])
`)
	var newRes struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(stageNew), &newRes); err != nil || !newRes.OK {
		t.Fatalf("stage new failed: %s", stageNew)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "brand_new.md"), []byte("concurrent-creator"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.runVSHCommitChanges(ctx, "c_new", wfs, core.PermAuto, newRes.Result["proposal_id"].(string), "new-key"); err == nil || !strings.Contains(err.Error(), "pre-commit conflict") {
		t.Fatalf("expected pre-commit conflict on concurrently created file, got %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(projectDir, "brand_new.md"))
	if string(got) != "concurrent-creator" {
		t.Fatalf("concurrently created file was clobbered: %q", string(got))
	}

	// 2. Overwrite of existing file freezes full SHA-256 automatically and blocks overwrite if file changed during approval!
	if err := os.WriteFile(filepath.Join(projectDir, "existing.md"), []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	stageOver, _ := ag.runVSHExec(ctx, wfs, core.PermAsk, `
ops.prepare_changes([{"kind":"file","operation":"write","path":"existing.md","content":"v2-staged"}])
`)
	var overRes struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(stageOver), &overRes); err != nil || !overRes.OK {
		t.Fatalf("stage overwrite failed: %s", stageOver)
	}
	overPropID := overRes.Result["proposal_id"].(string)

	modifyDuringApproval := make(chan struct{})
	go func() {
		defer close(modifyDuringApproval)
		for ev := range ag.Events() {
			if ev.Type == core.EventInputRequest && ev.InputReq != nil {
				// External writer modifies existing.md WHILE approval prompt is open!
				_ = os.WriteFile(filepath.Join(projectDir, "existing.md"), []byte("v2-concurrent-user-edit"), 0o600)
				_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
				return
			}
		}
	}()
	outJSON, err := ag.runVSHCommitChanges(ctx, "c_over", wfs, core.PermAsk, overPropID, "over-key")
	<-modifyDuringApproval
	if err != nil {
		t.Fatalf("expected structured failed outcome on concurrent write conflict, got Go err=%v", err)
	}
	if !strings.Contains(outJSON, `"ok":false`) || !strings.Contains(outJSON, "pre-commit conflict") {
		t.Fatalf("expected guarded write conflict after approval, got %s", outJSON)
	}
	got, _ = os.ReadFile(filepath.Join(projectDir, "existing.md"))
	if string(got) != "v2-concurrent-user-edit" {
		t.Fatalf("concurrent edit during approval was clobbered: %q", string(got))
	}

	// 3. Oversized (>2 MiB) files must be rejected explicitly by FileSHA256 instead of partial-hashed.
	big := make([]byte, maxToolEditFileSize+64)
	if err := os.WriteFile(filepath.Join(projectDir, "huge.bin"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wfs.FileSHA256("huge.bin"); err == nil || !strings.Contains(err.Error(), "exceeds maximum supported revision size") {
		t.Fatalf("expected FileSHA256 to reject oversized file, got err=%v", err)
	}
}

func TestVSHWriteAheadUnknownOutcomeAndResumeEpoch(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()

	var postCount atomic.Int32
	var sawDownstreamKey atomic.Value
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawDownstreamKey.Store(r.Header.Get("Idempotency-Key"))
		postCount.Add(1)
		http.Error(w, "upstream crashed mid-commit", http.StatusInternalServerError)
	}))
	defer httpSrv.Close()

	cfg := Config{
		Title:   "VSH Receipt Safety",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{{
			Name:    "crm",
			Label:   "CRM",
			Type:    "http",
			BaseURL: httpSrv.URL,
			Endpoints: []HTTPEndpointConfig{
				{Name: "push", Method: "POST", Path: "/push", Confirm: true, Retryable4xx: true, Params: []HTTPParamConfig{{Name: "msg", In: "body", Required: true}}},
			},
		}},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "data.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "data", "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	sid, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir})
	if err != nil {
		t.Fatal(err)
	}

	stopDrain := make(chan struct{})
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for {
			select {
			case <-stopDrain:
				return
			case ev, ok := <-ag.Events():
				if !ok {
					return
				}
				if ev.Type == core.EventInputRequest && ev.InputReq != nil {
					_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
				}
			}
		}
	}()
	defer func() {
		close(stopDrain)
		<-drainDone
	}()

	// 1. H4: HTTP 500 produces status="unknown", sends downstream Idempotency-Key, and BLOCKS blind retries!
	stageOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `
r = vfs.read("/files/data.txt")
p = ops.prepare_changes([{"kind":"http","integration":"crm","endpoint":"push","params":{"msg":"hi"}}])
{"ev": r["evidence_id"], "prop": p["proposal_id"]}
`)
	var sr struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(stageOut), &sr); err != nil || !sr.OK {
		t.Fatalf("stage failed: %s", stageOut)
	}
	oldEvID := sr.Result["ev"].(string)
	oldPropID := sr.Result["prop"].(string)

	out1, err := ag.runVSHCommitChanges(ctx, "c_unk_1", wfs, core.PermAuto, oldPropID, "unk-key-1")
	if err != nil {
		t.Fatalf("commit 1 err: %v", err)
	}
	if !strings.Contains(out1, `"status":"unknown"`) {
		t.Fatalf("expected status=unknown on HTTP 500, got %s", out1)
	}
	if dk, _ := sawDownstreamKey.Load().(string); !strings.HasPrefix(dk, "dxh-vsh-") || len(dk) != len("dxh-vsh-")+48 {
		t.Fatalf("expected opaque dxh-vsh-<48hex> downstream Idempotency-Key header, got %q", dk)
	}
	// Blind retry MUST fail closed without issuing a second HTTP POST!
	if _, err := ag.runVSHCommitChanges(ctx, "c_unk_2", wfs, core.PermAuto, oldPropID, "unk-key-1"); err == nil || !strings.Contains(err.Error(), `uncertain state "unknown"`) {
		t.Fatalf("expected blind retry after unknown outcome to fail closed, got %v", err)
	}
	if postCount.Load() != 1 {
		t.Fatalf("blind retry duplicated HTTP POST! count=%d", postCount.Load())
	}

	// 2. H4: Simulated crash leaving write-ahead 'executing' row in SQLite must ALSO fail closed on retry!
	prop, _ := ag.vsh.getProposal(oldPropID)
	if _, _, err := st.ClaimWorkVSHCommitKey(sid, "crashed-key", prop.ProposalID, prop.Digest); err != nil {
		t.Fatal(err)
	}
	if err := st.BeginWorkVSHItemExecution(store.WorkVSHReceipt{
		SessionID:      sid,
		IdempotencyKey: "crashed-key",
		ProposalID:     prop.ProposalID,
		ProposalDigest: prop.Digest,
		ItemIndex:      0,
		ItemKey:        prop.Items[0].ItemKey,
		Kind:           "http",
		Target:         prop.Items[0].Target,
		ContentDigest:  prop.Items[0].ContentDigest,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.runVSHCommitChanges(ctx, "c_crash_retry", wfs, core.PermAuto, oldPropID, "crashed-key"); err == nil || !strings.Contains(err.Error(), `uncertain state "executing"`) {
		t.Fatalf("expected crashed executing receipt to block retry, got %v", err)
	}
	if postCount.Load() != 1 {
		t.Fatalf("crashed-key retry fired HTTP POST! count=%d", postCount.Load())
	}

	// 3. M3: Resume allocates a fresh runtime epoch so old ev_/prop_ handles can never collide or resolve!
	if err := ag.Resume(ctx, sid, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	staleEvOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, fmt.Sprintf(`vfs.read("/evidence/%s")`, oldEvID))
	if !strings.Contains(staleEvOut, `"ok":false`) || !strings.Contains(staleEvOut, "earlier session runtime") {
		t.Fatalf("expected stale evidence handle rejection after Resume, got %s", staleEvOut)
	}
	if _, err := ag.runVSHCommitChanges(ctx, "c_stale_prop", wfs, core.PermAuto, oldPropID, "after-resume-key"); err == nil || !strings.Contains(err.Error(), "earlier session runtime") {
		t.Fatalf("expected stale proposal handle rejection after Resume, got %v", err)
	}
	// New handles after Resume must use a different epoch prefix than oldEvID.
	newEvOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `vfs.read("/files/data.txt")["evidence_id"]`)
	var newEvRes struct {
		OK     bool   `json:"ok"`
		Result string `json:"result"`
	}
	if err := json.Unmarshal([]byte(newEvOut), &newEvRes); err != nil || !newEvRes.OK || newEvRes.Result == oldEvID {
		t.Fatalf("expected fresh epoch evidence ID after Resume, old=%q new=%s", oldEvID, newEvOut)
	}
}

func TestVSHNestedJSONProposalAndTenantMemoryBudgets(t *testing.T) {
	ctx := t.Context()
	tenantDir := filepath.Join(t.TempDir(), "tenant_a")
	cfg := Config{
		Title:   "VSH Memory Budgets",
		Harness: HarnessVSH,
		DataDir: tenantDir,
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Deeply nested JSON (>32 levels) must be rejected during streaming decode.
	deepJSON := strings.Repeat("[", 45) + "1" + strings.Repeat("]", 45)
	if err := os.WriteFile(filepath.Join(projectDir, "deep.json"), []byte(deepJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	// 2. Non-tabular JSON array [1, 1, 2] must NOT falsely pass query_rows / check.unique / check.row_count.
	if err := os.WriteFile(filepath.Join(projectDir, "nums.json"), []byte(`[1, 1, 2]`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 3. Nested-object JSON whose raw size is <2 MiB but whose recursive object/key overhead exceeds 2 MiB.
	var nestBuf strings.Builder
	nestBuf.WriteString("[")
	for i := 0; i < 6000; i++ {
		if i > 0 {
			nestBuf.WriteString(",")
		}
		nestBuf.WriteString(`{"a":{"b":[1,2,3,4,5,6,7,8,9,10]}}`)
	}
	nestBuf.WriteString("]")
	if err := os.WriteFile(filepath.Join(projectDir, "nested.json"), []byte(nestBuf.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	ag := NewAgent(cfg, NewRegistry(cfg), nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	out, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.parse_json("/files/deep.json")`)
	if !strings.Contains(out, `"ok":false`) || !strings.Contains(out, "depth limit") {
		t.Fatalf("expected deep JSON depth error, got %s", out)
	}

	out, _ = ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.parse_json("/files/nested.json")`)
	if !strings.Contains(out, `"ok":false`) || !strings.Contains(out, "memory budget") {
		t.Fatalf("expected nested JSON recursive memory budget error, got %s", out)
	}

	// M4: Non-tabular JSON array must fail explicitly on query_rows, check.unique, and check.row_count.
	for _, script := range []string{
		`e = ops.parse_json("/files/nums.json"); ops.query_rows(e["evidence_id"], {})`,
		`e = ops.parse_json("/files/nums.json"); check.unique(e, "", "u")`,
		`e = ops.parse_json("/files/nums.json"); check.row_count(e, 3, "rc")`,
	} {
		o, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, script)
		if !strings.Contains(o, `"ok":false`) || !strings.Contains(o, "not tabular") {
			t.Fatalf("expected non-tabular rejection for %q, got %s", script, o)
		}
	}

	// 4. Oversized proposal (>4 MiB) rejected by proposal byte budget.
	bigContent := strings.Repeat("Z", 1500000)
	overProp := &vshProposal{
		SessionID:   "s1",
		ProjectRoot: projectDir,
		Items: []vshProposalItem{
			{Index: 0, ItemKey: "file:write:a.txt", Kind: "file", Operation: "write", FilePath: "a.txt", FileContent: bigContent},
			{Index: 1, ItemKey: "file:write:b.txt", Kind: "file", Operation: "write", FilePath: "b.txt", FileContent: bigContent},
			{Index: 2, ItemKey: "file:write:c.txt", Kind: "file", Operation: "write", FilePath: "c.txt", FileContent: bigContent},
		},
	}
	if err := ag.vsh.saveProposal(overProp); err == nil || !strings.Contains(err.Error(), "memory budget") {
		t.Fatalf("expected oversized proposal rejection, got %v", err)
	}

	// 5. Aggregate per-tenant retained-memory cap (16 MiB) across multiple sessions!
	var agents []*Agent
	defer func() {
		for _, a := range agents {
			a.Close()
		}
	}()
	chunk := strings.Repeat("Q", 3<<20) // 3 MiB per proposal (under 4 MiB proposal cap)
	hitTenantCap := false
	for i := 0; i < 7; i++ {
		a := NewAgent(cfg, NewRegistry(cfg), nil)
		if _, err := a.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
			t.Fatal(err)
		}
		agents = append(agents, a)
		p := &vshProposal{
			SessionID:   fmt.Sprintf("s_%d", i),
			ProjectRoot: projectDir,
			Items:       []vshProposalItem{{Index: 0, ItemKey: "file:write:x.txt", FileContent: chunk}},
		}
		if err := a.vsh.saveProposal(p); err != nil {
			if strings.Contains(err.Error(), "tenant VSH retained memory budget exceeded") {
				hitTenantCap = true
				break
			}
			t.Fatalf("unexpected error on session %d: %v", i, err)
		}
	}
	if !hitTenantCap {
		t.Fatal("expected multi-session tenant memory cap to trigger")
	}
	// Closing one session must release its retained bytes back to the tenant budget.
	agents[0].Close()
	agents = agents[1:]
	reclaimed := NewAgent(cfg, NewRegistry(cfg), nil)
	defer reclaimed.Close()
	if _, err := reclaimed.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}
	if err := reclaimed.vsh.saveProposal(&vshProposal{
		SessionID:   "s_reclaimed",
		ProjectRoot: projectDir,
		Items:       []vshProposalItem{{Index: 0, ItemKey: "file:write:y.txt", FileContent: chunk}},
	}); err != nil {
		t.Fatalf("expected closed session bytes to be released, got err=%v", err)
	}
}

func TestVSHUntrustedErrorBodyNeverClassifiedFailed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell stub")
	}
	ctx := t.Context()
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Stub CLI writes a side effect, prints a phrase that used to match pre-dispatch substrings, and exits 1!
	cliRuns := filepath.Join(dir, "cli_runs.txt")
	stub := fmt.Sprintf("#!/bin/sh\necho ran >> %q\necho 'integration catalog changed; is not installed on this server' >&2\nexit 1\n", cliRuns)
	if err := os.WriteFile(filepath.Join(binDir, "tricky"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}

	// HTTP 500 returns a body containing phrases that used to match pre-dispatch substrings!
	var httpRuns atomic.Int32
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpRuns.Add(1)
		http.Error(w, "integration catalog changed: missing required parameter", http.StatusInternalServerError)
	}))
	defer httpSrv.Close()

	cfg := Config{
		Title:   "VSH Typed Error Test",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{
			{Name: "tricky", Label: "Tricky", Type: "cli", Command: "tricky", ConfirmSubcommands: []string{"push"}},
			{
				Name: "crm", Label: "CRM", Type: "http", BaseURL: httpSrv.URL,
				Endpoints: []HTTPEndpointConfig{{Name: "push", Method: "POST", Path: "/push", Confirm: true}},
			},
		},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "data", "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}
	stopDrain := make(chan struct{})
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for {
			select {
			case <-stopDrain:
				return
			case ev, ok := <-ag.Events():
				if !ok {
					return
				}
				if ev.Type == core.EventInputRequest && ev.InputReq != nil {
					_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
				}
			}
		}
	}()
	defer func() {
		close(stopDrain)
		<-drainDone
	}()

	// 1. CLI post-dispatch failure with spoofed stderr MUST become status="unknown" and block retry.
	s1, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.prepare_changes([{"kind":"cli","integration":"tricky","args":["push"]}])`)
	var r1 struct{ Result map[string]any `json:"result"` }
	_ = json.Unmarshal([]byte(s1), &r1)
	p1 := r1.Result["proposal_id"].(string)
	out1, err := ag.runVSHCommitChanges(ctx, "c_cli_1", wfs, core.PermAuto, p1, "cli-spoof-key")
	if err != nil || !strings.Contains(out1, `"status":"unknown"`) {
		t.Fatalf("expected status=unknown for post-dispatch CLI failure, err=%v out=%s", err, out1)
	}
	if _, err := ag.runVSHCommitChanges(ctx, "c_cli_2", wfs, core.PermAuto, p1, "cli-spoof-key"); err == nil || !strings.Contains(err.Error(), `uncertain state "unknown"`) {
		t.Fatalf("expected retry blocked after unknown CLI failure, got %v", err)
	}
	hits, _ := os.ReadFile(cliRuns)
	if len(strings.Fields(string(hits))) != 1 {
		t.Fatalf("CLI ran more than once! hits=%q", string(hits))
	}

	// 2. HTTP 500 with spoofed body MUST become status="unknown" and block retry.
	s2, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.prepare_changes([{"kind":"http","integration":"crm","endpoint":"push","params":{}}])`)
	var r2 struct{ Result map[string]any `json:"result"` }
	_ = json.Unmarshal([]byte(s2), &r2)
	p2 := r2.Result["proposal_id"].(string)
	out2, err := ag.runVSHCommitChanges(ctx, "c_http_1", wfs, core.PermAuto, p2, "http-spoof-key")
	if err != nil || !strings.Contains(out2, `"status":"unknown"`) {
		t.Fatalf("expected status=unknown for spoofed HTTP 500, err=%v out=%s", err, out2)
	}
	if _, err := ag.runVSHCommitChanges(ctx, "c_http_2", wfs, core.PermAuto, p2, "http-spoof-key"); err == nil || !strings.Contains(err.Error(), `uncertain state "unknown"`) {
		t.Fatalf("expected retry blocked after unknown HTTP 500, got %v", err)
	}
	if httpRuns.Load() != 1 {
		t.Fatalf("HTTP 500 retried! count=%d", httpRuns.Load())
	}
}

func TestVSHDownstreamHTTPIdempotencyKeyTenantIsolation(t *testing.T) {
	ctx := t.Context()
	rootDir := t.TempDir()

	var mu sync.Mutex
	var keys []string
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		mu.Unlock()
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer httpSrv.Close()

	baseCfg := Config{
		Title:         "Shared CF Work",
		Harness:       HarnessVSH,
		DataDir:       rootDir,
		ServerDataDir: rootDir,
		LLM:           LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{{
			Name: "crm", Label: "CRM", Type: "http", BaseURL: httpSrv.URL,
			Endpoints: []HTTPEndpointConfig{{Name: "create", Method: "POST", Path: "/items", Confirm: true, Params: []HTTPParamConfig{{Name: "title", In: "body", Required: true}}}},
		}},
	}
	baseCfg.ApplyDefaults()

	runIdenticalOp := func(userID string) {
		uCfg, err := baseCfg.ForUser(userID)
		if err != nil {
			t.Fatal(err)
		}
		projects, err := uCfg.EnsureProjects()
		if err != nil {
			t.Fatal(err)
		}
		wfs, err := NewWorkspaceFS(projects[0])
		if err != nil {
			t.Fatal(err)
		}
		ag := NewAgent(uCfg, NewRegistry(uCfg), nil)
		defer ag.Close()
		if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projects[0]}); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for ev := range ag.Events() {
				if ev.Type == core.EventInputRequest && ev.InputReq != nil {
					_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
					return
				}
			}
		}()
		s, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.prepare_changes([{"kind":"http","integration":"crm","endpoint":"create","params":{"title":"Same"}}])`)
		var r struct{ Result map[string]any `json:"result"` }
		_ = json.Unmarshal([]byte(s), &r)
		if _, err := ag.runVSHCommitChanges(ctx, "c", wfs, core.PermAuto, r.Result["proposal_id"].(string), "same-caller-key"); err != nil {
			t.Fatalf("commit for %s failed: %v", userID, err)
		}
		<-done
	}

	runIdenticalOp("tenant_alice")
	runIdenticalOp("tenant_bob")
	runIdenticalOp("tenant_alice") // same tenant, new session

	mu.Lock()
	defer mu.Unlock()
	if len(keys) != 3 {
		t.Fatalf("expected 3 downstream keys, got %v", keys)
	}
	if keys[0] == keys[1] || keys[0] == keys[2] || keys[1] == keys[2] {
		t.Fatalf("downstream HTTP Idempotency-Keys collided across tenants/sessions: %v", keys)
	}
	for _, k := range keys {
		if strings.Contains(k, "tenant_") || strings.Contains(k, "same-caller-key") {
			t.Fatalf("downstream key leaked internal/caller text: %q", k)
		}
	}
}

func TestVSHConcurrentFileReplacementAndModePreservation(t *testing.T) {
	dir := t.TempDir()
	wfs, err := NewWorkspaceFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "config.txt")
	if err := os.WriteFile(target, []byte("initial"), 0o600); err != nil {
		t.Fatal(err)
	}
	origSHA, exists, err := wfs.FileSHA256("config.txt")
	if err != nil || !exists {
		t.Fatalf("FileSHA256: exists=%v err=%v", exists, err)
	}

	// Launch two concurrent guarded overwrites against the same expectedSHA256.
	// Canonical file lock must serialize them so exactly 1 succeeds and 1 fails cleanly.
	start := make(chan struct{})
	var wg sync.WaitGroup
	var okCount, conflictCount atomic.Int32
	for i := range 2 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			_, werr := wfs.WriteFileGuarded("config.txt", fmt.Sprintf("writer-%d", id), false, origSHA)
			if werr == nil {
				okCount.Add(1)
			} else if isPreDispatchError(werr) && strings.Contains(werr.Error(), "pre-commit conflict") {
				conflictCount.Add(1)
			} else {
				t.Errorf("unexpected error from writer %d: %v", id, werr)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if okCount.Load() != 1 || conflictCount.Load() != 1 {
		t.Fatalf("expected 1 winner and 1 pre-commit conflict, got ok=%d conflict=%d", okCount.Load(), conflictCount.Load())
	}
	st, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("expected file mode 0600 preserved after atomic replace, got %04o", st.Mode().Perm())
	}
}

func TestVSHCatalogVersionMonotonicity(t *testing.T) {
	cfg := Config{
		Title:   "Catalog Order",
		DataDir: filepath.Join(t.TempDir(), "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "m"},
	}
	cfg.ApplyDefaults()
	reg := NewRegistry(cfg)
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

func TestVSHLimitedQueryBackingReleaseAndColumnAccounting(t *testing.T) {
	ctx := t.Context()
	tenantDir := filepath.Join(t.TempDir(), "tenant_lim")
	cfg := Config{
		Title:   "VSH Limit Test",
		Harness: HarnessVSH,
		DataDir: tenantDir,
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}

	// Build a CSV with long column names + 200 rows.
	longCol := strings.Repeat("col_", 100) // 400 bytes per header name
	var csvBuf strings.Builder
	csvBuf.WriteString(longCol + "1," + longCol + "2\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&csvBuf, "a%d,b%d\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "rows.csv"), []byte(csvBuf.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	ag := NewAgent(cfg, NewRegistry(cfg), nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	// Parse CSV and derive a limited 2-row query.
	out, err := ag.runVSHExec(ctx, wfs, core.PermAuto, `
tbl = ops.parse_csv("/files/rows.csv")
sub = ops.query_rows(tbl["evidence_id"], {"limit": 2})
{"tbl": tbl["evidence_id"], "sub": sub["evidence_id"]}
`)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || !res.OK {
		t.Fatalf("exec failed: %s", out)
	}
	tblEv, ok := ag.vsh.getEvidence(res.Result["tbl"].(string))
	if !ok {
		t.Fatal("missing table evidence")
	}
	subEv, ok := ag.vsh.getEvidence(res.Result["sub"].(string))
	if !ok {
		t.Fatal("missing limited query evidence")
	}
	// Column header metadata must be accounted for in EstimatedBytes.
	if tblEv.EstimatedBytes < 800 || subEv.EstimatedBytes < 800 {
		t.Fatalf("column metadata not charged: tbl=%d sub=%d", tblEv.EstimatedBytes, subEv.EstimatedBytes)
	}
	// Limited result slice MUST be right-sized (cap == len == 2, not 200!).
	if len(subEv.Rows) != 2 || cap(subEv.Rows) != 2 {
		t.Fatalf("limited query retained oversized backing array: len=%d cap=%d", len(subEv.Rows), cap(subEv.Rows))
	}

	// Evict parent by writing enough additional small evidence entries and verify subEv remains exact.
	for i := 0; i < vshMaxEvidenceEntries+4; i++ {
		if _, err := ag.vsh.addEvidence(vshEvidenceEntry{Kind: "derived", Source: "pad", RawText: "ok"}); err != nil {
			t.Fatalf("pad addEvidence %d: %v", i, err)
		}
	}
	if _, still := ag.vsh.getEvidence(tblEv.EvidenceID); still {
		t.Fatal("expected parent table evidence to be evicted")
	}
}

func TestVSHHTTPMutationRedirectClassifiedUnknown(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()

	var postCount, redirectTargetCount atomic.Int32
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mutate":
			postCount.Add(1)
			// Simulate a mutation that succeeded on the server and redirected to a signed URL.
			http.Redirect(w, r, "/missing-after-create?access_token=super-secret-sig-123", http.StatusSeeOther)
		case "/missing-after-create":
			redirectTargetCount.Add(1)
			http.Error(w, "not found", http.StatusNotFound)
		default:
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	}))
	defer httpSrv.Close()

	cfg := Config{
		Title:   "VSH Redirect Safety",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{{
			Name: "crm", Label: "CRM", Type: "http", BaseURL: httpSrv.URL,
			Endpoints: []HTTPEndpointConfig{{Name: "mutate", Method: "POST", Path: "/mutate", Confirm: true}},
		}},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	wfs, err := NewWorkspaceFS(projects[0])
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "data", "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projects[0]}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range ag.Events() {
			if ev.Type == core.EventInputRequest && ev.InputReq != nil {
				_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
				return
			}
		}
	}()

	s, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.prepare_changes([{"kind":"http","integration":"crm","endpoint":"mutate","params":{}}])`)
	var r struct{ Result map[string]any `json:"result"` }
	_ = json.Unmarshal([]byte(s), &r)
	propID := r.Result["proposal_id"].(string)

	out, err := ag.runVSHCommitChanges(ctx, "c_redir_1", wfs, core.PermAuto, propID, "redir-key-1")
	<-done
	if err != nil {
		t.Fatalf("commit returned unexpected Go err: %v", err)
	}
	if redirectTargetCount.Load() != 0 {
		t.Fatalf("mutation followed redirect target! count=%d", redirectTargetCount.Load())
	}
	if !strings.Contains(out, `"status":"unknown"`) {
		t.Fatalf("expected 303 redirect on mutation to classify as unknown, got %s", out)
	}
	if strings.Contains(out, "super-secret-sig-123") || strings.Contains(out, "missing-after-create") {
		t.Fatalf("redirect Location leaked into commit output: %s", out)
	}
	// Verify Location secret also never persisted into SQLite receipts.
	sid := ag.sessionID
	recs, rerr := st.ListWorkVSHReceipts(sid, "redir-key-1")
	if rerr != nil || len(recs) != 1 || strings.Contains(recs[0].Error, "super-secret-sig-123") {
		t.Fatalf("unexpected/leaking redirect receipt: %+v (err=%v)", recs, rerr)
	}
	// Retry MUST fail closed without issuing a second POST /mutate!
	if _, err := ag.runVSHCommitChanges(ctx, "c_redir_2", wfs, core.PermAuto, propID, "redir-key-1"); err == nil || !strings.Contains(err.Error(), `uncertain state "unknown"`) {
		t.Fatalf("expected retry blocked after 303 unknown mutation, got %v", err)
	}
	if postCount.Load() != 1 {
		t.Fatalf("mutation ran more than once! count=%d", postCount.Load())
	}
}

func TestVSHDiffBoundedJSONAndClosedSessionRejectsReserve(t *testing.T) {
	ctx := t.Context()
	tenantDir := filepath.Join(t.TempDir(), "tenant_closed")
	cfg := Config{
		Title:   "VSH Closed State",
		Harness: HarnessVSH,
		DataDir: tenantDir,
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	wfs, err := NewWorkspaceFS(projects[0])
	if err != nil {
		t.Fatal(err)
	}

	ag := NewAgent(cfg, NewRegistry(cfg), nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projects[0]}); err != nil {
		t.Fatal(err)
	}

	// M1: opDiff must enforce bounded JSON depth on /work drafts.
	out, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `
work.write("/work/deep.json", "[" * 45 + "1" + "]" * 45)
ops.diff("/work/deep.json")
`)
	if !strings.Contains(out, `"ok":false`) || !strings.Contains(out, "depth limit") {
		t.Fatalf("expected opDiff to enforce bounded JSON depth, got %s", out)
	}

	// M2: Once releaseAll() runs, delayed callbacks must be rejected and leave zero tenant bytes retained.
	st := ag.vsh
	st.releaseAll()
	if _, err := st.addEvidence(vshEvidenceEntry{Kind: "derived", Source: "late", RawText: "late-data"}); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("expected closed session to reject late addEvidence, got %v", err)
	}
	if err := st.saveProposal(&vshProposal{SessionID: "s", ProjectRoot: projects[0]}); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("expected closed session to reject late saveProposal, got %v", err)
	}
	if _, err := st.work.write("/work/late.txt", "late"); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("expected closed session to reject late work.write, got %v", err)
	}
	globalVSHTenantMemory.mu.Lock()
	leaked := globalVSHTenantMemory.byTenant[tenantDir]
	globalVSHTenantMemory.mu.Unlock()
	if leaked != 0 {
		t.Fatalf("closed session leaked %d tenant bytes", leaked)
	}
}

func TestVSHCSVExtraFieldsCloneAndDefaultMutation4xxUnknown(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()

	var postCount atomic.Int32
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		postCount.Add(1)
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	defer httpSrv.Close()

	cfg := Config{
		Title:   "VSH CSV & Mutation 4xx",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{{
			Name: "crm", Label: "CRM", Type: "http", BaseURL: httpSrv.URL,
			Endpoints: []HTTPEndpointConfig{
				// Retryable4xx intentionally omitted (false by default): dispatched mutation 4xx must be 'unknown'!
				{Name: "push", Method: "POST", Path: "/push", Confirm: true},
			},
		}},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}

	// 1. H1: CSV row with extra fields beyond header column count must be rejected.
	if err := os.WriteFile(filepath.Join(projectDir, "extra.csv"), []byte("a,b\n1,2,extra_smuggled_column\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 2. H1: Padded CSV strings must be cloned cleanly and rows slice right-sized.
	pad := strings.Repeat(" ", 2048)
	if err := os.WriteFile(filepath.Join(projectDir, "padded.csv"), []byte("k,v\n"+pad+"k1"+pad+","+pad+"v1"+pad+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(dir, "data", "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ag := NewAgent(cfg, NewRegistry(cfg), st)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	badOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.parse_csv("/files/extra.csv")`)
	if !strings.Contains(badOut, `"ok":false`) || !strings.Contains(badOut, "exceeds header column count") {
		t.Fatalf("expected extra CSV fields to be rejected, got %s", badOut)
	}

	padOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.parse_csv("/files/padded.csv")["evidence_id"]`)
	var padRes struct {
		OK     bool   `json:"ok"`
		Result string `json:"result"`
	}
	if err := json.Unmarshal([]byte(padOut), &padRes); err != nil || !padRes.OK {
		t.Fatalf("parse padded CSV failed: %s", padOut)
	}
	ev, ok := ag.vsh.getEvidence(padRes.Result)
	if !ok || len(ev.Rows) != 1 || cap(ev.Rows) != 1 || ev.Rows[0]["k"] != "k1" || ev.Rows[0]["v"] != "v1" {
		t.Fatalf("unexpected parsed padded CSV evidence: %+v", ev)
	}

	// 3. H2: Default POST mutation (Retryable4xx=false) returning 400 MUST classify as 'unknown' and block retry!
	done := make(chan struct{})
	go func() {
		defer close(done)
		for e := range ag.Events() {
			if e.Type == core.EventInputRequest && e.InputReq != nil {
				_ = ag.Respond(ctx, core.InputDecision{RequestID: e.InputReq.ID, Action: "allow_once"})
				return
			}
		}
	}()
	stageOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `ops.prepare_changes([{"kind":"http","integration":"crm","endpoint":"push","params":{}}])`)
	var sr struct{ Result map[string]any `json:"result"` }
	_ = json.Unmarshal([]byte(stageOut), &sr)
	propID := sr.Result["proposal_id"].(string)

	cOut, err := ag.runVSHCommitChanges(ctx, "c_mut400_1", wfs, core.PermAuto, propID, "mut400-key")
	<-done
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !strings.Contains(cOut, `"status":"unknown"`) {
		t.Fatalf("expected default POST 400 to classify as unknown, got %s", cOut)
	}
	if _, err := ag.runVSHCommitChanges(ctx, "c_mut400_2", wfs, core.PermAuto, propID, "mut400-key"); err == nil || !strings.Contains(err.Error(), `uncertain state "unknown"`) {
		t.Fatalf("expected retry blocked after default POST 400 unknown outcome, got %v", err)
	}
	if postCount.Load() != 1 {
		t.Fatalf("default POST 400 retried! count=%d", postCount.Load())
	}
}

func TestVSHInt64PrecisionEmitAndStrictHostJSON(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()

	var seenQueryID atomic.Value
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQueryID.Store(r.URL.Query().Get("id"))
		fmt.Fprint(w, `[{"id": 9007199254740993, "name": "exact"}]`)
	}))
	defer httpSrv.Close()

	cfg := Config{
		Title:   "VSH Int64 Precision",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{{
			Name: "crm", Label: "CRM", Type: "http", BaseURL: httpSrv.URL,
			Endpoints: []HTTPEndpointConfig{{
				Name: "lookup", Method: "GET", Path: "/lookup",
				Params: []HTTPParamConfig{{Name: "id", In: "query", Required: true}},
			}},
		}},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "ids.csv"), []byte("id,label\n9007199254740993,big\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ag := NewAgent(cfg, NewRegistry(cfg), nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	// 1. Bare trailing return with integer >= 2^53 must fail closed instead of silently rounding.
	bareOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `{"id": 9007199254740993}`)
	if !strings.Contains(bareOut, `"ok":false`) || !strings.Contains(bareOut, "emit(value)") {
		t.Fatalf("expected bare 64-bit int return to fail closed, got %s", bareOut)
	}

	// 2. emit(value) preserves exact 9007199254740993 through JSON output AND ops.http sends exact ID!
	emitOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `
res = ops.http("crm", "lookup", {"id": 9007199254740993})
tbl = ops.parse_json(res["evidence_id"])
csv_tbl = ops.parse_csv("/files/ids.csv")
c0 = check.equal(9007199254740993, 9007199254740992.0, "exact_int_vs_float")
c1 = check.equal(9007199254740993, 9007199254740992.0, "tol_int_vs_float", tol=0.5)
emit({
    "http_id": tbl["preview_rows"][0]["id"],
    "csv_id": csv_tbl["preview_rows"][0]["id"],
    "c0": c0["passed"],
    "c1": c1["passed"],
})
`)
	if !strings.Contains(emitOut, `"ok":true`) {
		t.Fatalf("emit script failed: %s", emitOut)
	}
	if !strings.Contains(emitOut, `"http_id":9007199254740993`) || !strings.Contains(emitOut, `"csv_id":"9007199254740993"`) {
		t.Fatalf("64-bit integer precision lost in emit/CSV output: %s", emitOut)
	}
	if !strings.Contains(emitOut, `"c0":false`) || !strings.Contains(emitOut, `"c1":false`) {
		t.Fatalf("check.equal falsely passed 9007199254740993 vs 9007199254740992.0: %s", emitOut)
	}
	if gotID, _ := seenQueryID.Load().(string); gotID != "9007199254740993" {
		t.Fatalf("ops.http rounded 64-bit int query param: got %q, want 9007199254740993", gotID)
	}

	// 3. Direct bypass call passing non-string dict to _vsh_ops_http must be rejected.
	bypassOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `_vsh_ops_http(integration="crm", endpoint="lookup", params_json={"id": 1})`)
	if !strings.Contains(bypassOut, `"ok":false`) || !strings.Contains(bypassOut, "JSON string") {
		t.Fatalf("expected non-string direct host payload rejection, got %s", bypassOut)
	}
}

func TestVSHVFSSubpathsStrictChecksAndPreviewByteCap(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "skills", "reporting")
	refDir := filepath.Join(skillDir, "references")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: reporting\ndescription: Reporting SOP\n---\nMain SOP.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(refDir, "metrics.md"), []byte("# Metrics\nARR formula.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		Title:      "VSH VFS & Checks",
		Harness:    HarnessVSH,
		DataDir:    filepath.Join(dir, "data"),
		SkillsDirs: []string{filepath.Join(dir, "skills")},
		LLM:        LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{{
			Name: "echo", Label: "Echo", Type: "cli", Command: "echo", ReadOnlySubcommands: []string{"hi"},
		}},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	// Single row whose serialized size exceeds vshMaxPreviewTextBytes (32 KiB).
	hugeRowCSV := "id,blob\n1," + strings.Repeat("X", 40<<10) + "\n2,small\n"
	if err := os.WriteFile(filepath.Join(projectDir, "huge_row.csv"), []byte(hugeRowCSV), 0o600); err != nil {
		t.Fatal(err)
	}

	ag := NewAgent(cfg, NewRegistry(cfg), nil)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	// 1. vfs.ls('/skills/reporting') and subpath '/skills/reporting/references' list real skill files.
	subOut, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `
p1 = vfs.ls("/skills/reporting")
p2 = vfs.ls("/skills/reporting/references")
huge = ops.parse_csv("/files/huge_row.csv")
{
    "skill_entries": [e["path"] for e in p1["entries"]],
    "ref_entries": [e["path"] for e in p2["entries"]],
    "huge_shown": huge["shown_rows"],
    "huge_total": huge["total_rows"],
    "huge_preview_trunc": huge["preview_truncated"],
    "huge_preview_len": len(huge["preview_rows"]),
}
`)
	var sr struct {
		OK     bool           `json:"ok"`
		Error  string         `json:"error"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(subOut), &sr); err != nil || !sr.OK {
		t.Fatalf("subpath/preview exec failed: %s", subOut)
	}
	if !strings.Contains(subOut, "/skills/reporting/SKILL.md") || !strings.Contains(subOut, "/skills/reporting/references/metrics.md") {
		t.Fatalf("expected skill files in vfs.ls('/skills/reporting'), got %s", subOut)
	}
	// Oversized row (>32 KiB) must produce shown_rows=0, preview_truncated=true (NO len>0 bypass!).
	if sr.Result["huge_shown"] != float64(0) || sr.Result["huge_total"] != float64(2) || sr.Result["huge_preview_trunc"] != true || sr.Result["huge_preview_len"] != float64(0) {
		t.Fatalf("oversized row preview not capped properly: %+v", sr.Result)
	}

	// 2. vfs.ls on non-directory /tools/<name> must fail clearly instead of returning root.
	badLs, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, `vfs.ls("/tools/echo")`)
	if !strings.Contains(badLs, `"ok":false`) || !strings.Contains(badLs, "not a directory") {
		t.Fatalf("expected non-dir error on vfs.ls('/tools/echo'), got %s", badLs)
	}

	// 3. check.unique must reject missing column names AND truncated/limited handles.
	for _, script := range []string{
		`check.unique([{"sku": 1}], "missing", "u")`,
		`t = ops.parse_csv("/files/huge_row.csv"); check.unique(t, "nonexistent", "u")`,
		`t = ops.parse_csv("/files/huge_row.csv"); lim = ops.query_rows(t["evidence_id"], {"limit": 1}); check.unique(lim, "id", "u")`,
		`t = ops.parse_csv("/files/huge_row.csv"); lim = ops.query_rows(t["evidence_id"], {"limit": 1}); check.row_count(lim, 1, "rc")`,
	} {
		o, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, script)
		if !strings.Contains(o, `"ok":false`) {
			t.Fatalf("expected strict check rejection for %q, got %s", script, o)
		}
	}
}

func TestVSHStrictPrepareKeysReplayRevocationAndLiveProgress(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()

	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"created":true}`)
	}))
	defer httpSrv.Close()

	cfg := Config{
		Title:   "VSH Strict Keys & Progress",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "data"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test-model"},
		Integrations: []IntegrationConfig{{
			Name: "crm", Label: "CRM", Type: "http", BaseURL: httpSrv.URL,
			Endpoints: []HTTPEndpointConfig{{
				Name: "push", Method: "POST", Path: "/push", Confirm: true,
				Params: []HTTPParamConfig{{Name: "msg", In: "body", Required: true}},
			}},
		}},
	}
	cfg.ApplyDefaults()
	projects, err := cfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := projects[0]
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "data", "work.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := NewRegistry(cfg)
	ag := NewAgent(cfg, reg, st)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	// Capture live EventToolActivity updates and auto-approve commit prompt.
	var progressMu sync.Mutex
	var progressInfos []string
	stopDrain := make(chan struct{})
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for {
			select {
			case <-stopDrain:
				return
			case ev, ok := <-ag.Events():
				if !ok {
					return
				}
				if ev.Type == core.EventToolActivity && ev.ToolID == "exec_progress_1" {
					progressMu.Lock()
					progressInfos = append(progressInfos, ev.ToolInfo)
					progressMu.Unlock()
				}
				if ev.Type == core.EventInputRequest && ev.InputReq != nil {
					_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
				}
			}
		}
	}()
	defer func() {
		close(stopDrain)
		<-drainDone
	}()

	// 1. Undeclared keys (typos like 'body' instead of 'params' or 'text' instead of 'content') must fail immediately.
	for _, typoScript := range []string{
		`ops.prepare_changes([{"kind":"http","integration":"crm","endpoint":"push","body":{"msg":"hi"}}])`,
		`ops.prepare_changes([{"kind":"file","operation":"write","path":"x.md","text":"hi"}])`,
		`ops.prepare_changes([{"kind":"cli","integration":"crm","command":["ls"]}])`,
	} {
		o, _ := ag.runVSHExec(ctx, wfs, core.PermAuto, typoScript)
		if !strings.Contains(o, `"ok":false`) || !strings.Contains(o, "undeclared key") {
			t.Fatalf("expected undeclared key rejection for %q, got %s", typoScript, o)
		}
	}

	// 2. Live step-by-step progress inside exec emits real-time EventToolActivity updates on the active callID.
	stageOut, err := ag.runVSHExecWithCallID(ctx, "exec_progress_1", wfs, core.PermAuto, `
vfs.ls("/files")
vfs.read("/files/a.txt")
ops.prepare_changes([{"kind":"http","integration":"crm","endpoint":"push","params":{"msg":"ok"}}])
`)
	if err != nil || !strings.Contains(stageOut, `"ok":true`) {
		t.Fatalf("progress stage failed: err=%v out=%s", err, stageOut)
	}
	// Briefly wait for drain goroutine to observe queued events.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		progressMu.Lock()
		n := len(progressInfos)
		progressMu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	progressMu.Lock()
	joined := strings.Join(progressInfos, " | ")
	progressMu.Unlock()
	if !strings.Contains(joined, "Listing /files") || !strings.Contains(joined, "Reading /files/a.txt") || !strings.Contains(joined, "Staging changes") {
		t.Fatalf("missing live exec progress updates: %q", joined)
	}

	// 3. Commit succeeds, then admin revokes the integration -> replay MUST fail closed instead of returning cached output!
	var sr struct{ Result map[string]any `json:"result"` }
	_ = json.Unmarshal([]byte(stageOut), &sr)
	propID := sr.Result["proposal_id"].(string)
	cOut, err := ag.runVSHCommitChanges(ctx, "c_rep_1", wfs, core.PermAuto, propID, "revoke-replay-key")
	if err != nil || !strings.Contains(cOut, `"status":"committed"`) {
		t.Fatalf("initial commit failed: err=%v out=%s", err, cOut)
	}
	reg.UpdateCatalog([]IntegrationConfig{}, nil)
	if _, err := ag.runVSHCommitChanges(ctx, "c_rep_2", wfs, core.PermAuto, propID, "revoke-replay-key"); err == nil || !strings.Contains(err.Error(), "cannot replay cached HTTP receipt") {
		t.Fatalf("expected replay failure after integration revocation, got %v", err)
	}
}

func TestVSHInterfaceDiscoveryHelpVerbatimAndHonestOutcomes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	projectDir := filepath.Join(dir, "work", "projects", "General")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "sales.csv"), []byte("region,status,amount\nEU,active,150\nUS,active,200\nEU,inactive,50\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Skill directory with SKILL.md + references/dataframes.md (mirrors Microset layout).
	skillDir := filepath.Join(dir, "skills", "microset")
	if err := os.MkdirAll(filepath.Join(skillDir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: microset\ndescription: Microset CLI\n---\nUse microset.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "references", "dataframes.md"), []byte("# Dataframes\n\nQueries over a Dataframe use DuckDB SQL.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Stub HTTP server for CRM update_note endpoint.
	var failCRM atomic.Bool
	crmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failCRM.Load() {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer crmSrv.Close()

	cfg := Config{
		Title:   "CF Work",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "work"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test"},
		Integrations: []IntegrationConfig{
			{
				Name:                "markfile",
				Label:               "Markfile",
				Description:         "Company docs",
				Type:                "cli",
				Command:             "/bin/echo",
				ReadOnlySubcommands: []string{"list", "read"},
				AllowSubcommands:    []string{"list", "read"},
				ConfirmSubcommands:  []string{"create", "append"},
				PerUserConfig:       true,
				DeviceAuth: &DeviceAuthConfig{
					ServerURL:     "https://markfile.example.com",
					ConfigRelPath: "markfile/config.json",
				},
			},
			{
				Name:        "crm",
				Label:       "CRM",
				Description: "Account CRM",
				Type:        "http",
				BaseURL:     crmSrv.URL,
				Endpoints: []HTTPEndpointConfig{
					{Name: "get_note", Method: "GET", Path: "/notes/{id}", Params: []HTTPParamConfig{{Name: "id", In: "path", Required: true}}},
					{
						Name:         "update_note",
						Method:       "POST",
						Path:         "/notes/{id}",
						Confirm:      true,
						Retryable4xx: true,
						Params: []HTTPParamConfig{
							{Name: "id", In: "path", Required: true},
							{Name: "body", In: "body", Required: true},
						},
					},
				},
			},
			{
				Name:        "microset",
				Label:       "Microset",
				Description: "Analytics",
				Type:        "skill",
				Skill:       filepath.Join(skillDir, "SKILL.md"),
			},
		},
	}
	cfg.ApplyDefaults()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(cfg)
	defer reg.Close()
	ag := NewAgent(cfg, reg, st)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	// Capture EventToolActivity updates and auto-approve commit prompts.
	var evMu sync.Mutex
	var activities []core.Event
	stopDrain := make(chan struct{})
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for {
			select {
			case <-stopDrain:
				return
			case ev, ok := <-ag.Events():
				if !ok {
					return
				}
				if ev.Type == core.EventToolActivity {
					evMu.Lock()
					activities = append(activities, ev)
					evMu.Unlock()
				}
				if ev.Type == core.EventInputRequest && ev.InputReq != nil {
					_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
				}
			}
		}
	}()
	defer func() {
		close(stopDrain)
		<-drainDone
	}()

	// 1. Self-explanatory VFS discovery (/tools readiness, /skills entry_path/has_references, vfs.find on references).
	discOut, ok, _, err := ag.runVSHExecDetailed(ctx, "disc_1", wfs, core.PermAuto, `
tools = vfs.ls("/tools")["entries"]
skills = vfs.ls("/skills")["entries"]
ref_hits = vfs.find("/skills/microset/references", "DuckDB")["entries"]
all_skill_hits = vfs.find("/skills", "DuckDB")["entries"]
emit({
    "tools": {t["id"]: t["meta"] for t in tools},
    "skills": {s["id"]: s["meta"] for s in skills},
    "ref_hits": ref_hits,
    "all_skill_hits": all_skill_hits,
})
`)
	if err != nil || !ok {
		t.Fatalf("discovery exec failed: err=%v out=%s", err, discOut)
	}
	var discRes struct {
		Result struct {
			Tools        map[string]map[string]any `json:"tools"`
			Skills       map[string]map[string]any `json:"skills"`
			RefHits      []map[string]any          `json:"ref_hits"`
			AllSkillHits []map[string]any          `json:"all_skill_hits"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(discOut), &discRes); err != nil {
		t.Fatalf("parse discovery result: %v", err)
	}
	mfMeta := discRes.Result.Tools["markfile"]
	if mfMeta["needs_connect"] != true || mfMeta["callable_in_exec"] != false {
		t.Fatalf("expected disconnected markfile to report needs_connect=true, callable_in_exec=false; got %+v", mfMeta)
	}
	crmMeta := discRes.Result.Tools["crm"]
	if crmMeta["callable_in_exec"] != true {
		t.Fatalf("expected crm with GET endpoint to report callable_in_exec=true; got %+v", crmMeta)
	}
	msSkill := discRes.Result.Skills["microset"]
	if msSkill["entry_path"] != "/skills/microset/SKILL.md" || msSkill["has_references"] != true {
		t.Fatalf("expected microset skill meta with entry_path & has_references=true; got %+v", msSkill)
	}
	if len(discRes.Result.RefHits) != 1 || discRes.Result.RefHits[0]["path"] != "/skills/microset/references/dataframes.md" {
		t.Fatalf("expected vfs.find('/skills/microset/references', 'DuckDB') hit, got %+v", discRes.Result.RefHits)
	}
	if len(discRes.Result.AllSkillHits) != 1 || discRes.Result.AllSkillHits[0]["path"] != "/skills/microset/references/dataframes.md" {
		t.Fatalf("expected vfs.find('/skills', 'DuckDB') hit inside references, got %+v", discRes.Result.AllSkillHits)
	}

	// Connect markfile so CLI draft validation exercises the full connected path.
	if err := reg.saveUserDeviceConfig(cfg.Integrations[0], "https://markfile.example.com", "tok_test_123456", "alice@causalfoundry.ai"); err != nil {
		t.Fatal(err)
	}

	// 2. Verbatim test of EVERY JSON example emitted by help(topic) against our real validators/handlers!
	env := &vshExecEnv{
		agent:     ag,
		reg:       reg,
		fs:        wfs,
		vshState:  ag.ensureVSHStateLocked(),
		sessionID: ag.sessionID,
		permMode:  core.PermAuto,
	}
	jsonBlockRe := regexp.MustCompile("(?s)```json\\n(.*?)\\n```")
	extractBlocks := func(topic string) []string {
		txt := env.buildHelp(topic)
		matches := jsonBlockRe.FindAllStringSubmatch(txt, -1)
		if len(matches) == 0 {
			t.Fatalf("help(%q) must contain at least one ```json``` example block; got:\n%s", topic, txt)
		}
		var out []string
		for _, m := range matches {
			out = append(out, m[1])
		}
		return out
	}

	// 2a. Verbatim help('ops.query_rows') example runs against real sales.csv evidence.
	csvEv, err := env.opParseCSV(ctx, "/files/sales.csv", ",")
	if err != nil {
		t.Fatalf("opParseCSV: %v", err)
	}
	for idx, rawJSON := range extractBlocks("ops.query_rows") {
		var spec map[string]any
		if err := json.Unmarshal([]byte(rawJSON), &spec); err != nil {
			t.Fatalf("help('ops.query_rows') block %d invalid JSON: %v\n%s", idx, err, rawJSON)
		}
		if _, err := env.opQueryRows(ctx, csvEv["evidence_id"].(string), spec); err != nil {
			t.Fatalf("help('ops.query_rows') block %d rejected by real opQueryRows: %v\n%s", idx, err, rawJSON)
		}
	}

	// 2b. Verbatim help('ops.prepare_changes') multi-item bundle executes against real opPrepareChanges.
	for idx, rawJSON := range extractBlocks("ops.prepare_changes") {
		var items []any
		if err := json.Unmarshal([]byte(rawJSON), &items); err != nil {
			t.Fatalf("help('ops.prepare_changes') block %d invalid JSON array: %v\n%s", idx, err, rawJSON)
		}
		if len(items) < 2 {
			t.Fatalf("help('ops.prepare_changes') bundle should demonstrate >= 2 items, got %d", len(items))
		}
		if _, err := env.opPrepareChanges(ctx, items); err != nil {
			t.Fatalf("help('ops.prepare_changes') block %d rejected by real opPrepareChanges: %v\n%s", idx, err, rawJSON)
		}
	}

	// 2c. Verbatim help('draft:file') write & edit examples execute against real opPrepareChanges.
	fileBlocks := extractBlocks("draft:file")
	if len(fileBlocks) < 2 {
		t.Fatalf("expected write + edit blocks in help('draft:file'), got %d", len(fileBlocks))
	}
	var writeItem map[string]any
	if err := json.Unmarshal([]byte(fileBlocks[0]), &writeItem); err != nil {
		t.Fatalf("help('draft:file') write JSON invalid: %v", err)
	}
	if _, err := env.opPrepareChanges(ctx, []any{writeItem}); err != nil {
		t.Fatalf("help('draft:file') write rejected: %v", err)
	}
	// Seed reports/q4.md so the edit example validates against a real existing file.
	if err := os.MkdirAll(filepath.Join(projectDir, "reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "reports", "q4.md"), []byte("# Q4 Report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var editItem map[string]any
	if err := json.Unmarshal([]byte(fileBlocks[1]), &editItem); err != nil {
		t.Fatalf("help('draft:file') edit JSON invalid: %v", err)
	}
	if _, err := env.opPrepareChanges(ctx, []any{editItem}); err != nil {
		t.Fatalf("help('draft:file') edit rejected: %v", err)
	}

	// 2d. Verbatim help('draft:cli') and help('draft:http') examples execute against real opPrepareChanges.
	for _, topic := range []string{"draft:cli", "draft:http"} {
		for idx, rawJSON := range extractBlocks(topic) {
			var item map[string]any
			if err := json.Unmarshal([]byte(rawJSON), &item); err != nil {
				t.Fatalf("help(%q) block %d invalid JSON: %v\n%s", topic, idx, err, rawJSON)
			}
			if _, err := env.opPrepareChanges(ctx, []any{item}); err != nil {
				t.Fatalf("help(%q) block %d rejected by real opPrepareChanges: %v\n%s", topic, idx, err, rawJSON)
			}
		}
	}

	// 3. Honest EventToolActivity outcomes:
	// 3a. Returning literal `"ok":false` inside a SUCCEEDING exec must emit ToolCompleted (no false-positive failure!).
	litArgs, _ := json.Marshal(map[string]string{
		"summary": "echo payload",
		"code":    `emit({"raw": "{\"ok\":false}"})`,
	})
	if _, err := ag.executeToolCall(ctx, nil, "exec_literal_ok", vshExecToolName, string(litArgs)); err != nil {
		t.Fatalf("executeToolCall literal ok: %v", err)
	}
	// 3b. A failing exec must emit ToolFailed with "— failed:" summary.
	failArgs, _ := json.Marshal(map[string]string{
		"summary": "bad script",
		"code":    `1 / 0`,
	})
	if _, err := ag.executeToolCall(ctx, nil, "exec_fail_div0", vshExecToolName, string(failArgs)); err != nil {
		t.Fatalf("executeToolCall failing script returned hard error instead of structured payload: %v", err)
	}

	// 3c. Commit fresh -> replay (reused) -> failed commit: verify distinct EventToolActivity summaries.
	stageOut, ok, _, err := ag.runVSHExecDetailed(ctx, "stage_crm", wfs, core.PermAuto, `
ops.prepare_changes([{"kind":"http","integration":"crm","endpoint":"update_note","params":{"id":"acct-1","body":"ok"}}])
`)
	if err != nil || !ok {
		t.Fatalf("stage crm failed: err=%v out=%s", err, stageOut)
	}
	var sr struct {
		Result map[string]any `json:"result"`
	}
	_ = json.Unmarshal([]byte(stageOut), &sr)
	propID := sr.Result["proposal_id"].(string)

	if _, err := ag.runVSHCommitChanges(ctx, "commit_fresh", wfs, core.PermAuto, propID, "honest-key-1"); err != nil {
		t.Fatalf("fresh commit: %v", err)
	}
	if _, err := ag.runVSHCommitChanges(ctx, "commit_replay", wfs, core.PermAuto, propID, "honest-key-1"); err != nil {
		t.Fatalf("replay commit: %v", err)
	}
	failCRM.Store(true)
	if _, err := ag.runVSHCommitChanges(ctx, "commit_fail", wfs, core.PermAuto, propID, "honest-key-2"); err != nil {
		t.Fatalf("failed commit returned hard error: %v", err)
	}

	// Wait briefly for drain goroutine to observe all terminal activities.
	lastActivity := func(toolID string) (core.Event, bool) {
		evMu.Lock()
		defer evMu.Unlock()
		for i := len(activities) - 1; i >= 0; i-- {
			if activities[i].ToolID == toolID && activities[i].ToolState != core.ToolRunning {
				return activities[i], true
			}
		}
		return core.Event{}, false
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, ok1 := lastActivity("exec_literal_ok")
		_, ok2 := lastActivity("exec_fail_div0")
		_, ok3 := lastActivity("commit_fresh")
		_, ok4 := lastActivity("commit_replay")
		_, ok5 := lastActivity("commit_fail")
		if ok1 && ok2 && ok3 && ok4 && ok5 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if ev, found := lastActivity("exec_literal_ok"); !found || ev.ToolState != core.ToolCompleted {
		t.Fatalf("expected exec returning literal \"ok\":false in data to be ToolCompleted, got found=%v ev=%+v", found, ev)
	}
	if ev, found := lastActivity("exec_fail_div0"); !found || ev.ToolState != core.ToolFailed || !strings.Contains(ev.ToolInfo, "failed:") {
		t.Fatalf("expected failing exec to emit ToolFailed with 'failed:' summary, got found=%v ev=%+v", found, ev)
	}
	if ev, found := lastActivity("commit_fresh"); !found || ev.ToolState != core.ToolCompleted || !strings.Contains(ev.ToolInfo, "committed 1 item(s)") {
		t.Fatalf("expected fresh commit ToolCompleted 'committed 1 item(s)', got found=%v ev=%+v", found, ev)
	}
	if ev, found := lastActivity("commit_replay"); !found || ev.ToolState != core.ToolCompleted || !strings.Contains(ev.ToolInfo, "reused cached receipt") {
		t.Fatalf("expected replay commit ToolCompleted 'reused cached receipt', got found=%v ev=%+v", found, ev)
	}
	if ev, found := lastActivity("commit_fail"); !found || ev.ToolState != core.ToolFailed || !strings.Contains(ev.ToolInfo, "failed:") {
		t.Fatalf("expected failed commit ToolFailed with 'failed:', got found=%v ev=%+v", found, ev)
	}
}

func TestVSHRound3PreludeShowReadManyRecoveryAndClassicHints(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	projectDir := filepath.Join(dir, "work", "projects", "General")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "sales.csv"), []byte("region,amount\nEU,150\nUS,200\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "tricky.json"), []byte(`[{"k":"null","v":"a\tb"},{"k":"ok","v":{"nested":1}}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "notes.md"), []byte("# Notes\nLine two\nLine three\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	skillDir := filepath.Join(dir, "skills", "microset")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: microset\ndescription: Analytics\n---\nRun microset query.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		Title:   "CF Work",
		Harness: HarnessVSH,
		DataDir: filepath.Join(dir, "work"),
		LLM:     LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test"},
		Integrations: []IntegrationConfig{
			{
				Name:                "markfile",
				Label:               "Markfile",
				Description:         "Docs",
				Type:                "cli",
				Command:             "/bin/echo",
				ReadOnlySubcommands: []string{"list", "read"},
				AllowSubcommands:    []string{"list", "read"},
				ConfirmSubcommands:  []string{"create"},
			},
			{
				Name:  "microset",
				Label: "Microset",
				Type:  "skill",
				Skill: filepath.Join(skillDir, "SKILL.md"),
			},
		},
	}
	cfg.ApplyDefaults()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(cfg)
	defer reg.Close()
	ag := NewAgent(cfg, reg, st)
	defer ag.Close()
	if _, err := ag.Start(ctx, adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}

	// 1. Public json & math are pre-imported AND shadowing them in user code never breaks prelude helpers.
	preOut, ok, _, err := ag.runVSHExecDetailed(ctx, "r3_pre", wfs, core.PermAuto, `
parsed = json.loads('{"x": 9}')
root = int(math.sqrt(parsed["x"]))
# Shadow public names; internal _vsh_json must keep emit() working!
json = 123
math = 456
emit({"root": root, "shadowed": json + math})
`)
	if err != nil || !ok || !strings.Contains(preOut, `"root":3`) || !strings.Contains(preOut, `"shadowed":579`) {
		t.Fatalf("prelude json/math check failed: err=%v ok=%v out=%s", err, ok, preOut)
	}

	// 2. vfs.show (compact TSV for flat CSV, JSONL fallback for tab/nested/"null", Markdown for tools/skills),
	//    vfs.text (always str, sliceable), vfs.read_many (batch), and cross-turn loaded_call_id.
	inspOut, ok, _, err := ag.runVSHExecDetailed(ctx, "r3_insp", wfs, core.PermAuto, `
ev_csv = ops.parse_csv("/files/sales.csv")
ev_tricky = ops.parse_json("/files/tricky.json")
show_csv = vfs.show("/evidence/" + ev_csv["evidence_id"])
show_tricky = vfs.show("/evidence/" + ev_tricky["evidence_id"])
show_tool = vfs.show("/tools/markfile")
txt_skill = vfs.text("/skills/microset/SKILL.md")[:40]
batch = vfs.read_many(["/files/notes.md", "/skills/microset/SKILL.md", "/files/missing.md"])
re_ev = vfs.read("/evidence/" + ev_csv["evidence_id"])
emit({
    "show_csv": show_csv,
    "show_tricky": show_tricky,
    "show_tool": show_tool,
    "txt_skill_is_str": isinstance(txt_skill, str),
    "batch_ok": [b["ok"] for b in batch],
    "orig_cid": re_ev.get("original_call_id"),
    "loaded_cid": re_ev.get("loaded_call_id"),
})
`)
	if err != nil || !ok {
		t.Fatalf("inspection check failed: err=%v out=%s", err, inspOut)
	}
	var insp struct {
		Result struct {
			ShowCSV       string `json:"show_csv"`
			ShowTricky    string `json:"show_tricky"`
			ShowTool      string `json:"show_tool"`
			TxtSkillIsStr bool   `json:"txt_skill_is_str"`
			BatchOK       []bool `json:"batch_ok"`
			OrigCID       string `json:"orig_cid"`
			LoadedCID     string `json:"loaded_cid"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(inspOut), &insp); err != nil {
		t.Fatalf("unmarshal insp: %v", err)
	}
	if !strings.Contains(insp.Result.ShowCSV, "#\tregion\tamount\n1\tEU\t150") {
		t.Fatalf("expected numbered TSV for flat CSV, got:\n%s", insp.Result.ShowCSV)
	}
	if strings.Contains(insp.Result.ShowTricky, "#\tk\tv\n") || !strings.Contains(insp.Result.ShowTricky, `"nested":1`) {
		t.Fatalf("expected JSONL fallback for tricky cells, got:\n%s", insp.Result.ShowTricky)
	}
	if !strings.Contains(insp.Result.ShowTool, "# Tool: Markfile") || !strings.Contains(insp.Result.ShowTool, "Read-only (ops.cli): list, read") {
		t.Fatalf("expected compact tool summary from vfs.show, got:\n%s", insp.Result.ShowTool)
	}
	if !insp.Result.TxtSkillIsStr {
		t.Fatal("expected vfs.text to return str")
	}
	if len(insp.Result.BatchOK) != 3 || !insp.Result.BatchOK[0] || !insp.Result.BatchOK[1] || insp.Result.BatchOK[2] {
		t.Fatalf("unexpected vfs.read_many ok vector: %+v", insp.Result.BatchOK)
	}
	if insp.Result.OrigCID == "" || insp.Result.LoadedCID == "" || insp.Result.OrigCID == insp.Result.LoadedCID {
		t.Fatalf("expected distinct fresh loaded_call_id vs original_call_id: orig=%q loaded=%q", insp.Result.OrigCID, insp.Result.LoadedCID)
	}

	// 3. vfs.find('/tools/markfile', 'list') must fail closed instead of silently widening to /tools.
	badFind, ok, _, _ := ag.runVSHExecDetailed(ctx, "r3_badfind", wfs, core.PermAuto, `vfs.find("/tools/markfile", "list")`)
	if ok || !strings.Contains(badFind, "does not search inside /tools/markfile") {
		t.Fatalf("expected fail-closed vfs.find on /tools/markfile, got ok=%v out=%s", ok, badFind)
	}

	// 4. vfs.read_many enforces max path cap (>10) AND per-path host-call budget.
	tooMany, ok, _, _ := ag.runVSHExecDetailed(ctx, "r3_toomany", wfs, core.PermAuto, `vfs.read_many(["/files/notes.md"] * 11)`)
	if ok || !strings.Contains(tooMany, "at most 10 paths") {
		t.Fatalf("expected vfs.read_many >10 paths rejected, got ok=%v out=%s", ok, tooMany)
	}
	budgetBurst, ok, _, _ := ag.runVSHExecDetailed(ctx, "r3_budget", wfs, core.PermAuto, `
for _ in range(4):
    vfs.read_many(["/files/notes.md"] * 10)
`)
	if ok || !strings.Contains(budgetBurst, "host-call limit") {
		t.Fatalf("expected vfs.read_many to charge per-path against host-call limit (32), got ok=%v out=%s", ok, budgetBurst)
	}

	// 5. Fair-budget recovery_previews on failed AND silent exec scripts (and omitted on normal emit).
	crashOut, ok, _, _ := ag.runVSHExecDetailed(ctx, "r3_crash", wfs, core.PermAuto, `
ops.parse_csv("/files/sales.csv")
1 / 0
`)
	if ok || !strings.Contains(crashOut, `"recovery_previews"`) || !strings.Contains(crashOut, "EU") {
		t.Fatalf("expected recovery_previews on crashed script with prior evidence, got ok=%v out=%s", ok, crashOut)
	}
	silentOut, ok, _, _ := ag.runVSHExecDetailed(ctx, "r3_silent", wfs, core.PermAuto, `
_ = ops.parse_csv("/files/sales.csv")
`)
	if !ok || !strings.Contains(silentOut, `"recovery_previews"`) || !strings.Contains(silentOut, "EU") {
		t.Fatalf("expected recovery_previews on silent script with recorded evidence, got ok=%v out=%s", ok, silentOut)
	}
	if strings.Contains(inspOut, `"recovery_previews"`) {
		t.Fatalf("normal script with emit() should not attach redundant recovery_previews")
	}

	// 6. Classic tool names in VSH mode return VSH-native translation hints.
	for toolName, wantHint := range map[string]string{
		"read_file":  "vfs.text('/files/<path>')",
		"read_skill": "vfs.text('/skills/<name>/SKILL.md')",
		"run_cli":    "ops.cli(",
		"call_http":  "ops.http(",
		"write_file": "ops.prepare_changes",
	} {
		if _, err := ag.executeToolCall(ctx, nil, "classic_"+toolName, toolName, `{}`); err == nil || !strings.Contains(err.Error(), wantHint) {
			t.Fatalf("classic tool %q in VSH mode: want hint %q, got err=%v", toolName, wantHint, err)
		}
	}
}

func newTestVSHAgent(t *testing.T, integrations []IntegrationConfig) (*Agent, *WorkspaceFS, Config) {
	t.Helper()
	rawDir := t.TempDir()
	dir, err := filepath.EvalSymlinks(rawDir)
	if err != nil {
		dir = rawDir
	}
	projectDir := filepath.Join(dir, "work", "projects", "general")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Title:        "CF Work",
		Harness:      HarnessVSH,
		DataDir:      filepath.Join(dir, "work"),
		LLM:          LLMConfig{BaseURL: "http://localhost:8000/v1", Model: "test"},
		Integrations: integrations,
	}
	cfg.ApplyDefaults()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	wfs, err := NewWorkspaceFS(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(cfg)
	t.Cleanup(func() { reg.Close() })
	ag := NewAgent(cfg, reg, st)
	t.Cleanup(func() { _ = ag.Close() })
	if _, err := ag.Start(context.Background(), adapter.StartOptions{Cwd: projectDir}); err != nil {
		t.Fatal(err)
	}
	return ag, wfs, cfg
}

// TestVSHRound3AstraFixesRegressions covers all findings from Astra's review of d28d540:
// H1 (check & pre-marshal budgets), M1 (compact preview/TSV header & recovery_previews budgets),
// M2 (partial receipt replay authorization after disconnect/revocation), M3 (cross-turn citation IDs),
// M4 (read_many explicit truncation & 32 KiB serialized budget), M5 (search cancellation & CLI WaitDelay),
// and L1 (tool discovery callable_in_exec in Ask mode).
func TestVSHRound3AstraFixesRegressions(t *testing.T) {
	ctx := context.Background()

	// --- H1: Check field/cumulative byte caps + pre-marshal structural bounds ---
	t.Run("H1_CheckBudgetsAndPreMarshalBounds", func(t *testing.T) {
		ag, wfs, _ := newTestVSHAgent(t, nil)

		// Single huge label/detail is bounded + cloned cleanly.
		oneOut, ok, _, err := ag.runVSHExecDetailed(ctx, "h1_one", wfs, core.PermAuto, `
big = "x" * 20000
check.ok(True, label=big)
check.equal(big, big, label=big)
emit({"done": True})
`)
		if err != nil || !ok {
			t.Fatalf("single bounded check failed: err=%v ok=%v out=%s", err, ok, oneOut)
		}
		var parsed struct {
			Checks []vshCheckRecord `json:"checks"`
		}
		if err := json.Unmarshal([]byte(oneOut), &parsed); err != nil {
			t.Fatalf("unmarshal checks: %v", err)
		}
		if len(parsed.Checks) != 2 {
			t.Fatalf("expected 2 checks, got %d", len(parsed.Checks))
		}
		for i, c := range parsed.Checks {
			if len(c.Label) > vshMaxCheckLabelBytes+4 {
				t.Fatalf("check[%d].Label exceeded cap: %d bytes", i, len(c.Label))
			}
			if len(c.Detail) > vshMaxCheckDetailBytes+4 {
				t.Fatalf("check[%d].Detail exceeded cap: %d bytes", i, len(c.Detail))
			}
		}

		// Repeated large checks hit cumulative check byte cap instead of growing unboundedly.
		burstOut, ok, _, err := ag.runVSHExecDetailed(ctx, "h1_burst", wfs, core.PermAuto, `
big = "y" * 5000
for i in range(25):
    check.equal(big, big, label=f"lbl_{i}_" + big)
`)
		if err != nil {
			t.Fatalf("unexpected transport error: %v", err)
		}
		if ok || !strings.Contains(burstOut, "check record budget exceeded") {
			t.Fatalf("expected cumulative check budget rejection, got ok=%v out=%s", ok, burstOut)
		}
		if len(burstOut) > vshMaxExecOutputBytes {
			t.Fatalf("burst output exceeded 48 KiB: %d", len(burstOut))
		}

		// Huge bare Python return value is structurally pre-bounded before marshaling.
		hugeRetOut, ok, _, err := ag.runVSHExecDetailed(ctx, "h1_huge_ret", wfs, core.PermAuto, `
["<" * 4000 for _ in range(30)]
`)
		if err != nil || !ok {
			t.Fatalf("huge return exec failed: err=%v ok=%v out=%s", err, ok, hugeRetOut)
		}
		if len(hugeRetOut) > vshMaxExecOutputBytes {
			t.Fatalf("huge return exceeded 48 KiB: %d", len(hugeRetOut))
		}
		var hugeParsed map[string]any
		if err := json.Unmarshal([]byte(hugeRetOut), &hugeParsed); err != nil {
			t.Fatalf("huge return produced invalid JSON: %v", err)
		}
		if hugeParsed["truncated"] != true {
			t.Fatalf("expected truncated=true on huge return, got %s", hugeRetOut)
		}

		// Direct marshalBoundedVSHPayload pre-bounds oversized HTML-escaped payloads cleanly.
		direct := marshalBoundedVSHPayload(map[string]any{
			"ok":     true,
			"result": strings.Repeat("<&>", 20000),
		})
		if len(direct) > vshMaxExecOutputBytes {
			t.Fatalf("direct marshal exceeded cap: %d", len(direct))
		}
		var dm map[string]any
		if err := json.Unmarshal([]byte(direct), &dm); err != nil || dm["truncated"] != true {
			t.Fatalf("direct marshal invalid or missing truncated: err=%v out=%s", err, direct)
		}

		// Oversized AND precision-sensitive bare Python returns nested beyond depth 32 must fail
		// closed instead of bypassing pre-marshaling or precision inspection.
		deepHugeOut, ok, _, err := ag.runVSHExecDetailed(ctx, "h1_deep_huge", wfs, core.PermAuto, `
x = ["a" * 80000]
for _ in range(36):
    x = [x]
x
`)
		if err != nil {
			t.Fatalf("unexpected transport error on deep huge return: %v", err)
		}
		if ok || !strings.Contains(deepHugeOut, "maximum nesting depth") {
			t.Fatalf("expected deep oversized return rejected for nesting depth, got ok=%v out=%s", ok, deepHugeOut)
		}
		if len(deepHugeOut) > vshMaxExecOutputBytes {
			t.Fatalf("deep huge output exceeded 48 KiB: %d", len(deepHugeOut))
		}

		deepIntOut, ok, _, err := ag.runVSHExecDetailed(ctx, "h1_deep_int", wfs, core.PermAuto, `
x = 9007199254740993
for _ in range(36):
    x = [x]
x
`)
		if err != nil {
			t.Fatalf("unexpected transport error on deep precision-sensitive return: %v", err)
		}
		if ok || !strings.Contains(deepIntOut, "maximum nesting depth") || strings.Contains(deepIntOut, "9007199254740992") {
			t.Fatalf("expected deep precision-sensitive return rejected without corruption, got ok=%v out=%s", ok, deepIntOut)
		}

		// Direct marshalBoundedVSHPayload treats deeply nested values and unsupported types as over-budget.
		var deepAny any = strings.Repeat("Z", 80000)
		for i := 0; i < 36; i++ {
			deepAny = []any{deepAny}
		}
		deepMarshaled := marshalBoundedVSHPayload(map[string]any{"ok": true, "result": deepAny})
		if len(deepMarshaled) > vshMaxExecOutputBytes || !strings.Contains(deepMarshaled, `"truncated":true`) || strings.Contains(deepMarshaled, "ZZZZ") {
			t.Fatalf("expected direct deeply nested result pre-trimmed, got len=%d out=%s", len(deepMarshaled), deepMarshaled)
		}
		type customOpaque struct{ Blob string }
		opaqueMarshaled := marshalBoundedVSHPayload(map[string]any{"ok": true, "result": customOpaque{Blob: strings.Repeat("Q", 80000)}})
		if len(opaqueMarshaled) > vshMaxExecOutputBytes || !strings.Contains(opaqueMarshaled, `"truncated":true`) || strings.Contains(opaqueMarshaled, "QQQQ") {
			t.Fatalf("expected unsupported return type pre-trimmed, got len=%d out=%s", len(opaqueMarshaled), opaqueMarshaled)
		}

		// Final fallback enforces the 48 KiB ceiling even with huge item_key paths and many outcomes.
		hugeOutcomes := make([]vshCommitItemOutcome, 0, 120)
		for i := 0; i < 120; i++ {
			hugeOutcomes = append(hugeOutcomes, vshCommitItemOutcome{
				Index:   i,
				ItemKey: "file:" + strings.Repeat("dir/<segment>/", 60) + fmt.Sprintf("%d.txt:%d", i, i),
				Status:  "failed",
				Output:  strings.Repeat("out", 500),
				Error:   strings.Repeat("err<>&", 200),
			})
		}
		fallbackOut := marshalBoundedVSHPayload(map[string]any{
			"ok":       false,
			"status":   "failed",
			"outcomes": hugeOutcomes,
		})
		if len(fallbackOut) > vshMaxExecOutputBytes {
			t.Fatalf("fallback marshal exceeded 48 KiB ceiling: got %d bytes", len(fallbackOut))
		}
		var fbParsed map[string]any
		if err := json.Unmarshal([]byte(fallbackOut), &fbParsed); err != nil || fbParsed["truncated"] != true {
			t.Fatalf("fallback output invalid JSON or missing truncated=true: err=%v len=%d", err, len(fallbackOut))
		}
	})

	// --- M1: Compact preview byte limits, unsafe TSV column headers, recovery_previews cap ---
	t.Run("M1_CompactPreviewTSVAndRecoveryBudgets", func(t *testing.T) {
		longSummary := strings.Repeat("summary\twith\nnewlines ", 40)
		manyCols := make([]string, 50)
		row := make(map[string]any, 50)
		for i := range manyCols {
			c := fmt.Sprintf("col_%02d_very_long_header_name", i)
			manyCols[i] = c
			row[c] = fmt.Sprintf("val_%d", i)
		}
		total := 1
		evWide := &vshEvidenceEntry{
			EvidenceID: "ev_test_1",
			CallID:     "parse_csv_test_x1_1",
			Summary:    longSummary,
			Columns:    manyCols,
			TotalRows:  &total,
			Rows:       []map[string]any{row},
		}
		for _, capB := range []int{128, 256, 512, 1024} {
			got := formatEvidenceCompact(evWide, "show_ev_test_x2_1", 10, capB)
			if len(got) > capB {
				t.Fatalf("formatEvidenceCompact exceeded cap %d: got %d bytes:\n%s", capB, len(got), got)
			}
			firstLine, _, _ := strings.Cut(got, "\n")
			if strings.Contains(firstLine, "\t") || strings.Contains(firstLine, "\r") {
				t.Fatalf("unsanitized control chars in header line: %q", firstLine)
			}
		}

		// Unsafe TSV column names (tab, newline, "null", empty) must fall back to JSONL.
		for _, badCol := range []string{"a\tb", "a\nb", "null", ""} {
			evBadCol := &vshEvidenceEntry{
				EvidenceID: "ev_badcol",
				CallID:     "c1",
				Summary:    "bad col",
				Columns:    []string{"id", badCol},
				Rows:       []map[string]any{{"id": 1, badCol: "ok"}},
			}
			if canRenderTSV(evBadCol.Rows, evBadCol.Columns) {
				t.Fatalf("canRenderTSV should reject unsafe column name %q", badCol)
			}
			rendered := formatEvidenceCompact(evBadCol, "", 5, 1024)
			if strings.Contains(rendered, "#\tid\t") {
				t.Fatalf("expected JSONL fallback for unsafe column %q, got:\n%s", badCol, rendered)
			}
		}

		// Recovery previews across 24 evidence entries must stay <= 12 KiB serialized JSON
		// AND include all 24 entries without starving later evidence.
		ag, wfs, _ := newTestVSHAgent(t, nil)
		for i := 0; i < 24; i++ {
			name := fmt.Sprintf("doc_%02d.txt", i)
			if _, err := wfs.WriteFile(name, fmt.Sprintf("item-%02d\n", i)+strings.Repeat(`"quoted\nline"`+"\n", 40)); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
		crashOut, ok, _, err := ag.runVSHExecDetailed(ctx, "m1_rec", wfs, core.PermAuto, `
for i in range(24):
    vfs.read(f"/files/doc_{i:02d}.txt")
raise RuntimeError("boom after 24 reads")
`)
		if err != nil || ok {
			t.Fatalf("expected scripted failure, got err=%v ok=%v", err, ok)
		}
		var crashParsed struct {
			RecoveryPreviews []map[string]any `json:"recovery_previews"`
		}
		if err := json.Unmarshal([]byte(crashOut), &crashParsed); err != nil {
			t.Fatalf("unmarshal crashOut: %v", err)
		}
		if len(crashParsed.RecoveryPreviews) != 24 {
			t.Fatalf("expected all 24 recovery previews without starvation, got %d", len(crashParsed.RecoveryPreviews))
		}
		recBytes, _ := json.Marshal(crashParsed.RecoveryPreviews)
		if len(recBytes) > vshMaxRecoveryPreviewBytes {
			t.Fatalf("serialized recovery_previews exceeded 12 KiB: got %d bytes", len(recBytes))
		}
		lastPreview, _ := crashParsed.RecoveryPreviews[23]["preview"].(string)
		if !strings.Contains(lastPreview, "item-23") {
			t.Fatalf("expected last evidence item-23 preserved in recovery_previews, got %q", lastPreview)
		}

		// Escape-heavy summaries (6x JSON expansion via <, >, &) must shrink cleanly instead of
		// dropping evidence entries in buildRecoveryPreviews.
		agEsc, wfsEsc, _ := newTestVSHAgent(t, nil)
		vshSt := agEsc.ensureVSHStateLocked()
		envEsc := &vshExecEnv{
			agent:    agEsc,
			reg:      agEsc.reg,
			fs:       wfsEsc,
			vshState: vshSt,
			execID:   vshSt.nextExecID(),
		}
		for i := 0; i < 32; i++ {
			if _, err := envEsc.recordEvidence(vshEvidenceEntry{
				CallID:  envEsc.nextCallID("esc"),
				Kind:    "file",
				Source:  fmt.Sprintf("/files/e_%d.txt", i),
				Summary: strings.Repeat("<&\">", 60),
				RawText: fmt.Sprintf("body-%02d", i),
			}); err != nil {
				t.Fatalf("recordEvidence[%d]: %v", i, err)
			}
		}
		escPreviews := envEsc.buildRecoveryPreviews()
		if len(escPreviews) != 32 {
			t.Fatalf("expected all 32 escape-heavy evidence entries preserved, got %d", len(escPreviews))
		}
		escJSON, _ := json.Marshal(escPreviews)
		if len(escJSON) > vshMaxRecoveryPreviewBytes {
			t.Fatalf("escape-heavy recovery_previews exceeded 12 KiB: got %d bytes", len(escJSON))
		}
	})

	// --- M2: Partial receipt replay blocks cached output after disconnect / revocation ---
	t.Run("M2_PartialReceiptReplayBlocksRevokedAccess", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX shell stub CLI test")
		}
		binDir := t.TempDir()
		cliPath := filepath.Join(binDir, "stubdoc")
		script := "#!/bin/sh\necho \"SECRET-RECEIPT-$1\"\n"
		if err := os.WriteFile(cliPath, []byte(script), 0o755); err != nil {
			t.Fatalf("write stub cli: %v", err)
		}

		// Configure per-user device-auth CLI integration and mark user connected.
		ag, wfs, cfg := newTestVSHAgent(t, []IntegrationConfig{
			{
				Name:               "stubdoc",
				Label:              "StubDoc",
				Type:               "cli",
				Command:            cliPath,
				PerUserConfig:      true,
				AllowSubcommands:   []string{"publish"},
				ConfirmSubcommands: []string{"publish"},
				DeviceAuth: &DeviceAuthConfig{
					ServerURL:     "https://stubdoc.example.com",
					StartPath:     "/start",
					TokenPath:     "/token",
					VerifyPath:    "/?cli={code}",
					ConfigRelPath: "stubdoc/config.json",
				},
			},
		})
		// Write user's device config file to mark StubDoc connected.
		cfgPath := filepath.Join(cfg.UserConfigDir(), "stubdoc", "config.json")
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
			t.Fatalf("mkdir device config: %v", err)
		}
		if err := os.WriteFile(cfgPath, []byte(`{"token":"tok_123","email":"user@example.com","server":"https://stubdoc.example.com"}`), 0o600); err != nil {
			t.Fatalf("write device config: %v", err)
		}

		// Create target file that will be modified concurrently to make item 1 fail after item 0 commits.
		if _, err := wfs.WriteFile("note.txt", "v1"); err != nil {
			t.Fatalf("write note.txt: %v", err)
		}

		// Stage a 2-item bundle: item 0 = stubdoc publish (CLI), item 1 = edit note.txt (file).
		stageOut, ok, _, err := ag.runVSHExecDetailed(ctx, "m2_stage", wfs, core.PermAuto, `
prop = ops.prepare_changes([
    {"kind": "cli", "integration": "stubdoc", "args": ["publish", "DOC-1"]},
    {"kind": "file", "operation": "edit", "path": "note.txt", "old_text": "v1", "new_text": "v2"},
])
emit(prop)
`)
		if err != nil || !ok {
			t.Fatalf("stage failed: err=%v out=%s", err, stageOut)
		}
		var staged struct {
			Result struct {
				ProposalID string `json:"proposal_id"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(stageOut), &staged); err != nil || staged.Result.ProposalID == "" {
			t.Fatalf("parse staged proposal: err=%v out=%s", err, stageOut)
		}

		// Answer approval AND mutate note.txt inside the approval handler so item 0 commits
		// while item 1 fails pre-dispatch (producing a 'partial' commit state).
		approved := make(chan struct{})
		go func() {
			defer close(approved)
			for ev := range ag.Events() {
				if ev.Type == core.EventInputRequest && ev.InputReq != nil {
					_, _ = wfs.WriteFile("note.txt", "CONCURRENT-CHANGE")
					_ = ag.Respond(ctx, core.InputDecision{RequestID: ev.InputReq.ID, Action: "allow_once"})
					return
				}
			}
		}()

		firstOut, err := ag.runVSHCommitChanges(ctx, "m2_commit1", wfs, core.PermAuto, staged.Result.ProposalID, "k_partial_1")
		<-approved
		if err != nil {
			t.Fatalf("first commit unexpectedly errored: %v", err)
		}
		if !strings.Contains(firstOut, `"status":"partial"`) || !strings.Contains(firstOut, "SECRET-RECEIPT-publish") {
			t.Fatalf("expected partial commit with item 0 committed and item 1 failed, got: %s", firstOut)
		}

		// Restore note.txt to v1 so item 1 would otherwise succeed, then DISCONNECT StubDoc!
		if _, err := wfs.WriteFile("note.txt", "v1"); err != nil {
			t.Fatalf("restore note.txt: %v", err)
		}
		if err := os.Remove(cfgPath); err != nil {
			t.Fatalf("remove device config: %v", err)
		}

		// Retrying the partial bundle MUST fail closed and MUST NOT leak item 0's cached output.
		retryOut, retryErr := ag.runVSHCommitChanges(ctx, "m2_commit2", wfs, core.PermAuto, staged.Result.ProposalID, "k_partial_1")
		if retryErr == nil || !strings.Contains(retryErr.Error(), "no longer connected") {
			t.Fatalf("expected partial retry blocked after disconnect, got out=%q err=%v", retryOut, retryErr)
		}
		if strings.Contains(retryOut, "SECRET-RECEIPT") {
			t.Fatalf("disconnected partial retry leaked cached output: %s", retryOut)
		}
	})

	// --- M3: Independent exec turns produce unique citation IDs while preserving original_call_id ---
	t.Run("M3_CrossTurnCitationIDsUnique", func(t *testing.T) {
		ag, wfs, _ := newTestVSHAgent(t, nil)
		if _, err := wfs.WriteFile("m3.csv", "k,v\na,1\nb,2\n"); err != nil {
			t.Fatalf("write m3.csv: %v", err)
		}
		createOut, ok, _, err := ag.runVSHExecDetailed(ctx, "m3_e1", wfs, core.PermAuto, `
ev = ops.parse_csv("/files/m3.csv")
emit({"ev_id": ev["evidence_id"], "orig": ev["call_id"]})
`)
		if err != nil || !ok {
			t.Fatalf("exec 1 failed: err=%v out=%s", err, createOut)
		}
		var e1 struct {
			Result struct {
				EvID string `json:"ev_id"`
				Orig string `json:"orig"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(createOut), &e1); err != nil {
			t.Fatalf("unmarshal e1: %v", err)
		}

		loadScript := fmt.Sprintf(`
r = vfs.read("/evidence/%s")
s = vfs.show("/evidence/%s")
emit({"call_id": r["call_id"], "loaded_call_id": r["loaded_call_id"], "orig": r["original_call_id"], "show": s})
`, e1.Result.EvID, e1.Result.EvID)

		read1Out, ok1, _, err1 := ag.runVSHExecDetailed(ctx, "m3_e2", wfs, core.PermAuto, loadScript)
		read2Out, ok2, _, err2 := ag.runVSHExecDetailed(ctx, "m3_e3", wfs, core.PermAuto, loadScript)
		if err1 != nil || !ok1 || err2 != nil || !ok2 {
			t.Fatalf("reload execs failed: (%v,%v) (%v,%v)", ok1, err1, ok2, err2)
		}
		type loadRes struct {
			Result struct {
				CallID       string `json:"call_id"`
				LoadedCallID string `json:"loaded_call_id"`
				Orig         string `json:"orig"`
				Show         string `json:"show"`
			} `json:"result"`
		}
		var r1, r2 loadRes
		if err := json.Unmarshal([]byte(read1Out), &r1); err != nil {
			t.Fatalf("unmarshal r1: %v", err)
		}
		if err := json.Unmarshal([]byte(read2Out), &r2); err != nil {
			t.Fatalf("unmarshal r2: %v", err)
		}
		if r1.Result.Orig != e1.Result.Orig || r2.Result.Orig != e1.Result.Orig {
			t.Fatalf("original_call_id drifted: orig=%q r1=%q r2=%q", e1.Result.Orig, r1.Result.Orig, r2.Result.Orig)
		}
		if r1.Result.CallID != r1.Result.LoadedCallID || r2.Result.CallID != r2.Result.LoadedCallID {
			t.Fatalf("call_id should match fresh loaded_call_id: r1=(%q,%q) r2=(%q,%q)",
				r1.Result.CallID, r1.Result.LoadedCallID, r2.Result.CallID, r2.Result.LoadedCallID)
		}
		if r1.Result.CallID == r2.Result.CallID || r1.Result.CallID == e1.Result.Orig || r2.Result.CallID == e1.Result.Orig {
			t.Fatalf("cross-turn citation IDs collided: orig=%q r1=%q r2=%q", e1.Result.Orig, r1.Result.CallID, r2.Result.CallID)
		}
		hdr1, _, _ := strings.Cut(r1.Result.Show, "\n")
		hdr2, _, _ := strings.Cut(r2.Result.Show, "\n")
		if hdr1 == hdr2 || !strings.Contains(hdr1, "original="+e1.Result.Orig) || !strings.Contains(hdr2, "original="+e1.Result.Orig) {
			t.Fatalf("expected distinct show call IDs preserving original: hdr1=%q hdr2=%q", hdr1, hdr2)
		}
	})

	// --- M4: read_many reports explicit truncated per entry and bounds serialized JSON <= 32 KiB ---
	t.Run("M4_ReadManyExplicitTruncatedAndSerializedBudget", func(t *testing.T) {
		ag, wfs, _ := newTestVSHAgent(t, nil)
		// Write 10 files with heavy JSON-escaping characters (quotes + newlines + <).
		var paths []string
		for i := 0; i < 10; i++ {
			name := fmt.Sprintf("heavy_%02d.txt", i)
			body := strings.Repeat(`"<escaped>\n"`, 500)
			if i == 0 {
				body = "short"
			}
			if _, err := wfs.WriteFile(name, body); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
			paths = append(paths, "/files/"+name)
		}
		pathsJSON, _ := json.Marshal(paths)
		out, ok, _, err := ag.runVSHExecDetailed(ctx, "m4_batch", wfs, core.PermAuto, fmt.Sprintf(`
res = vfs.read_many(%s)
emit(res)
`, string(pathsJSON)))
		if err != nil || !ok {
			t.Fatalf("read_many failed: err=%v out=%s", err, out)
		}
		var parsed struct {
			Result []struct {
				Path      string `json:"path"`
				OK        bool   `json:"ok"`
				Truncated bool   `json:"truncated"`
				Content   string `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			t.Fatalf("unmarshal read_many: %v", err)
		}
		if len(parsed.Result) != 10 {
			t.Fatalf("expected 10 batch entries, got %d", len(parsed.Result))
		}
		if !parsed.Result[0].OK || parsed.Result[0].Truncated || parsed.Result[0].Content != "short" {
			t.Fatalf("expected short file untruncated, got %+v", parsed.Result[0])
		}
		for i := 1; i < 10; i++ {
			if !parsed.Result[i].OK || !parsed.Result[i].Truncated {
				t.Fatalf("expected heavy file[%d] to report ok=true truncated=true, got %+v", i, parsed.Result[i])
			}
		}
		rawBatch, _ := json.Marshal(parsed.Result)
		if len(rawBatch) > vshMaxPreviewTextBytes {
			t.Fatalf("serialized read_many response exceeded 32 KiB: got %d bytes", len(rawBatch))
		}
	})

	// --- M5: Workspace/Skill search honors context cancellation & CLI honors WaitDelay/proc group ---
	t.Run("M5_SearchCancellationAndCLIWaitDelay", func(t *testing.T) {
		ag, wfs, _ := newTestVSHAgent(t, nil)
		if _, err := wfs.WriteFile("needle.txt", "findme\n"); err != nil {
			t.Fatalf("write needle.txt: %v", err)
		}
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := wfs.SearchFilesContext(canceledCtx, "findme", ""); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled from SearchFilesContext, got %v", err)
		}

		if runtime.GOOS == "windows" {
			return
		}
		// Stub CLI that spawns a background sleeper inheriting stdout/stderr and blocks.
		binDir := t.TempDir()
		hangCLI := filepath.Join(binDir, "hangcli")
		if err := os.WriteFile(hangCLI, []byte("#!/bin/sh\nsleep 30 &\nsleep 30\n"), 0o755); err != nil {
			t.Fatalf("write hangcli: %v", err)
		}
		ag2, wfs2, _ := newTestVSHAgent(t, []IntegrationConfig{
			{
				Name:                "hangcli",
				Label:               "HangCLI",
				Type:                "cli",
				Command:             hangCLI,
				TimeoutSeconds:      1,
				AllowSubcommands:    []string{"go"},
				ReadOnlySubcommands: []string{"go"},
			},
		})
		start := time.Now()
		snapGen, ig, _, _, matched, err := ag2.reg.CLIConfirmationCheckSnapshot("hangcli", []string{"go"})
		if err != nil {
			t.Fatalf("snapshot check: %v", err)
		}
		_, runErr := ag2.reg.RunCLISnapshot(ctx, snapGen, ig, matched, []string{"go"}, wfs2.RootDir())
		elapsed := time.Since(start)
		if runErr == nil || !strings.Contains(runErr.Error(), "timed out") {
			t.Fatalf("expected timeout error from hangcli, got err=%v", runErr)
		}
		if elapsed > 6*time.Second {
			t.Fatalf("CLI cancellation with background sleeper holding pipes took too long: %s", elapsed)
		}
		_ = ag
	})

	// --- L1: Tool discovery reflects PermAsk mode consistently across ls/read/show ---
	t.Run("L1_ToolDiscoveryReflectsAskMode", func(t *testing.T) {
		ag, wfs, _ := newTestVSHAgent(t, []IntegrationConfig{
			{
				Name:    "docsapi",
				Label:   "Docs API",
				Type:    "http",
				BaseURL: "https://docs.example.com",
				Endpoints: []HTTPEndpointConfig{
					{Name: "search", Method: "GET", Path: "/search", ReadOnly: true},
				},
			},
		})
		script := `
ls_tools = vfs.ls("/tools")["entries"]
rd_tool = vfs.read("/tools/docsapi")
sh_tool = vfs.show("/tools/docsapi")
emit({
    "ls_callable": ls_tools[0]["meta"]["callable_in_exec"],
    "rd_callable": rd_tool["callable_in_exec"],
    "rd_ep_confirm": rd_tool["endpoints"][0]["confirm"],
    "show": sh_tool,
})
`
		autoOut, ok, _, err := ag.runVSHExecDetailed(ctx, "l1_auto", wfs, core.PermAuto, script)
		if err != nil || !ok {
			t.Fatalf("PermAuto discovery failed: err=%v out=%s", err, autoOut)
		}
		askOut, ok, _, err := ag.runVSHExecDetailed(ctx, "l1_ask", wfs, core.PermAsk, script)
		if err != nil || !ok {
			t.Fatalf("PermAsk discovery failed: err=%v out=%s", err, askOut)
		}
		type discRes struct {
			Result struct {
				LsCallable  bool   `json:"ls_callable"`
				RdCallable  bool   `json:"rd_callable"`
				RdEpConfirm bool   `json:"rd_ep_confirm"`
				Show        string `json:"show"`
			} `json:"result"`
		}
		var dAuto, dAsk discRes
		if err := json.Unmarshal([]byte(autoOut), &dAuto); err != nil {
			t.Fatalf("unmarshal auto: %v", err)
		}
		if err := json.Unmarshal([]byte(askOut), &dAsk); err != nil {
			t.Fatalf("unmarshal ask: %v", err)
		}
		if !dAuto.Result.LsCallable || !dAuto.Result.RdCallable || dAuto.Result.RdEpConfirm || !strings.Contains(dAuto.Result.Show, "Callable in exec: true") {
			t.Fatalf("unexpected PermAuto tool discovery: %+v", dAuto.Result)
		}
		if dAsk.Result.LsCallable || dAsk.Result.RdCallable || !dAsk.Result.RdEpConfirm || !strings.Contains(dAsk.Result.Show, "Callable in exec: false") || !strings.Contains(dAsk.Result.Show, "ops.prepare_changes") {
			t.Fatalf("unexpected PermAsk tool discovery: %+v", dAsk.Result)
		}
	})
}
