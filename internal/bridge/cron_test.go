package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestBridgeCron(t *testing.T) {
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
	dir, ctx := t.TempDir(), context.Background()
	caller, err := mgr.CreateTask("planner", core.HarnessCodex, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.SendAgentMessage(ctx, "", caller.ID, "plan", true); err != nil {
		t.Fatal(err)
	}
	token := ""
	for _, pair := range launched.lastEnv {
		if value, ok := strings.CutPrefix(pair, TokenEnv+"="); ok {
			token = value
		}
	}
	hc := &http.Client{Transport: handlerRoundTripper{h: NewHandler(mgr)}}
	client := NewClientWithHTTP(hc).WithToken(token)
	tryCall := func(name string, args map[string]any) (string, bool) {
		raw, _ := json.Marshal(args)
		return callBridgeTool(hc, token, name, raw)
	}
	call := func(name string, args map[string]any, out any) {
		t.Helper()
		text, failed := tryCall(name, args)
		if failed {
			t.Fatalf("%s: %s", name, text)
		}
		if err := json.Unmarshal([]byte(text), out); err != nil {
			t.Fatalf("%s: %v in %s", name, err, text)
		}
	}

	// Every tool is offered, and none is unknown to the caller.
	offered := map[string]bool{}
	for _, tool := range mcpTools() {
		offered[tool["name"].(string)] = true
	}
	for _, name := range []string{"list", "add", "update", "toggle", "run", "delete", "history"} {
		if !offered["dxh_cron_"+name] {
			t.Errorf("dxh_cron_%s isn't offered", name)
		}
	}

	var job core.CronJob
	call("dxh_cron_add", map[string]any{"schedule": "0 9 * * 1-5", "prompt": "review", "name": "Morning"}, &job)
	if job.Harness != core.HarnessCodex || job.Cwd != dir || job.ProjectRoot != manager.HQProjectRoot(dir) || !job.Enabled {
		t.Fatalf("defaults from the calling session: %+v", job)
	}
	call("dxh_cron_update", map[string]any{"job": "morning", "schedule": "@daily", "overlap_policy": "queue"}, &job)
	if job.Schedule != "@daily" || job.OverlapPolicy != core.CronOverlapQueue || job.Prompt != "review" {
		t.Fatalf("updated %+v", job)
	}
	call("dxh_cron_toggle", map[string]any{"job": job.ID}, &job)
	if job.Enabled {
		t.Fatal("not turned off")
	}
	call("dxh_cron_toggle", map[string]any{"job": job.ID, "enabled": true}, &job)
	if !job.Enabled {
		t.Fatal("not turned on")
	}
	var run core.CronRun
	call("dxh_cron_run", map[string]any{"job": "Morning"}, &run)
	if run.TaskID == "" {
		t.Fatalf("run %+v", run)
	}
	var history CronHistoryResponse
	deadline := time.Now().Add(5 * time.Second)
	for {
		call("dxh_cron_history", map[string]any{"job": job.ID, "limit": 1}, &history)
		if len(history.Runs) == 1 && history.Runs[0].Status == core.CronRunOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("history %+v", history)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(history.Runs[0].Summary, "codex-reply") {
		t.Fatalf("summary %q", history.Runs[0].Summary)
	}

	// Lists are per project unless all are asked for; names must be clear.
	other, name, schedule := t.TempDir(), "morning", "@hourly"
	if _, err := client.CronAdd(ctx, core.CronJobInput{Name: &name, Schedule: &schedule, Prompt: &name, Cwd: &other}); err != nil {
		t.Fatal(err)
	}
	var jobs []core.CronJob
	if call("dxh_cron_list", map[string]any{}, &jobs); len(jobs) != 1 || jobs[0].ID != job.ID {
		t.Fatalf("this project's jobs: %+v", jobs)
	}
	if call("dxh_cron_list", map[string]any{"all": true}, &jobs); len(jobs) != 2 {
		t.Fatalf("all jobs: %+v", jobs)
	}
	if got, err := client.CronHistory(ctx, "morning", 0); err != nil || got.Job.ID != job.ID {
		t.Fatalf("this project's job first: %+v, %v", got.Job, err)
	}
	outside := NewClientWithHTTP(hc) // elsewhere, not in a session
	if _, err := outside.CronHistory(ctx, "morning", 0); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("an ambiguous name: %v", err)
	}
	if _, err := outside.CronAdd(ctx, core.CronJobInput{Schedule: &schedule, Prompt: &name}); err == nil || !strings.Contains(err.Error(), "harness") {
		t.Fatalf("no harness: %v", err)
	}
	if _, err := outside.WithToken("invalid").CronDelete(ctx, job.ID); err == nil {
		t.Fatal("an unknown session deleted a job")
	}

	// A session in ask mode schedules nothing looser.
	if err := mgr.SetPermissionMode(caller.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	auto := core.PermAuto
	if got, err := client.CronAdd(ctx, core.CronJobInput{Name: ptr("asks"), Schedule: &schedule, Prompt: &name, Permission: &auto}); err != nil || got.Permission != core.PermAsk {
		t.Fatalf("scheduled by an ask session: %+v, %v", got, err)
	}
	if got, err := client.CronUpdate(ctx, job.ID, core.CronJobInput{Prompt: &name}); err != nil || got.Permission != core.PermAsk {
		t.Fatalf("changed by an ask session: %+v, %v", got, err)
	}

	call("dxh_cron_delete", map[string]any{"job": job.ID}, &job)
	if text, failed := tryCall("dxh_cron_run", map[string]any{"job": job.ID}); !failed || !strings.Contains(text, "not found") {
		t.Fatalf("ran a deleted job: %s", text)
	}
}

func ptr[T any](v T) *T { return &v }

// TestPeerSessionCantSchedule: a job runs as the host's own work, so a session a peer forked here
// can't leave one behind.
func TestPeerSessionCantSchedule(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	task := core.Task{ID: "t_peer", Name: "peer's", Cwd: t.TempDir(), ActiveHarness: core.HarnessCodex, ActiveRunID: "r_peer",
		ForkedFrom: &core.ForkedFrom{SourcePeer: "peer", SourcePeerID: "p1"}}
	if err := st.CreateTaskAndRun(task, core.Run{ID: "r_peer", TaskID: task.ID, Harness: core.HarnessCodex, Cwd: task.Cwd}); err != nil {
		t.Fatal(err)
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetBridgeSocketPath("/tmp/test-dxh.sock")
	launched := &echoAdapter{h: core.HarnessCodex, events: make(chan core.Event, 16)}
	mgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return launched, nil })
	if _, _, err := mgr.SendAgentMessage(context.Background(), "", task.ID, "go", true); err != nil {
		t.Fatal(err)
	}
	token := ""
	for _, kv := range launched.lastEnv {
		if v, ok := strings.CutPrefix(kv, TokenEnv+"="); ok {
			token = v
		}
	}
	client := NewClientWithHTTP(&http.Client{Transport: tokenRoundTripper{h: NewHandler(mgr), token: token}})
	if _, err := client.CronAdd(context.Background(), core.CronJobInput{Schedule: ptr("@daily"), Prompt: ptr("hi")}); err == nil || !strings.Contains(err.Error(), "peer") {
		t.Fatalf("a peer's session scheduled a job: %v", err)
	}
	if jobs := mgr.CronList(""); len(jobs) != 0 {
		t.Fatalf("saved %+v", jobs)
	}
}
