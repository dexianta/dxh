package remote

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

func cronRelay(t *testing.T, m *manager.Manager, root string) (string, string) {
	t.Helper()
	srv := NewServer(ServerConfig{HostToken: "tok", ServePWA: true})
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	a, err := StartAgent(m, AgentConfig{ServerURL: ts.URL, HostToken: "tok", DefaultTaskID: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Stop)
	waitForCondition(t, 5*time.Second, "registration", func() bool { return a.Status().Connected })
	return ts.URL, a.Status().ShareURL
}

func TestCronRemoteActions(t *testing.T) {
	m, dir := hqFixture(t, nil)
	root := hqTestThread(t, m, dir, "Project chat")
	url, link := cronRelay(t, m, root)
	client := dialTestPhoneClient(t, url, link)
	// Observe independently so an update arriving before the action result counts too.
	observer := dialTestPhoneClient(t, url, link)
	request := func(action string, fields map[string]any, wantOK bool) ClientEnvelope {
		t.Helper()
		fields["type"], fields["req_id"] = action, action
		if err := writeWSJSON(t.Context(), client, fields); err != nil {
			t.Fatal(err)
		}
		got := waitForClientType(t, client, "action_result", func(e ClientEnvelope) bool { return e.ReqID == action })
		if got.OK != wantOK || got.Action != action || (!wantOK && got.Error == "") {
			t.Fatalf("%s: unexpected reply %+v", action, got)
		}
		return got
	}
	update := func() CronJobView {
		t.Helper()
		got := waitForClientType(t, observer, "cron_update", nil)
		if len(got.CronJobs) != 1 {
			t.Fatalf("want one job: %+v", got)
		}
		return got.CronJobs[0]
	}
	const sentence = "check each day at 6pm Barcelona time, of that days agent activity on Microset, and check if there's something to improve"
	draft := request("cron_draft", map[string]any{"text": sentence}, true).CronDraft
	if draft == nil || !draft.Matched || draft.Name == "" || draft.Schedule != "0 18 * * *" ||
		draft.ScheduleDesc != "Daily at 18:00" || draft.Timezone != "Europe/Madrid" || draft.Prompt != sentence {
		t.Fatalf("matched draft: %+v", draft)
	}
	const prompt = "audit slow queries"
	draft = request("cron_draft", map[string]any{"text": prompt}, true).CronDraft
	if draft == nil || draft.Matched || draft.Schedule != "" || draft.Timezone != "" || draft.Prompt != prompt {
		t.Fatalf("unmatched draft: %+v", draft)
	}
	if result := request("cron_list", map[string]any{}, true); len(result.CronJobs) != 0 {
		t.Fatalf("draft created a job: %+v", result.CronJobs)
	}
	input := map[string]any{"cwd": dir, "harness": "codex", "name": "Check", "prompt": "verify",
		"schedule": "bad", "timezone": "Europe/Madrid", "session_mode": "reuse", "overlap_policy": "queue", "topic_slug": "test"}
	if got := request("cron_create", input, false); !strings.Contains(got.Error, "schedule") {
		t.Fatal(got.Error)
	}
	input["schedule"] = "0 9 * * 1-5"
	job := request("cron_create", input, true).CronJob
	if job == nil || job.ID == "" || job.ScheduleDesc != "Weekdays at 09:00" || job.ProjectRoot != dir ||
		!job.Enabled || job.OverlapPolicy != core.CronOverlapQueue || job.TopicSlug != "test" || job.Timezone != "Europe/Madrid" {
		t.Fatalf("created: %+v", job)
	}
	if got := update(); got.ID != job.ID || got.Timezone != job.Timezone {
		t.Fatalf("broadcast creation: %+v", got)
	}
	if err := writeWSJSON(t.Context(), client, ClientEnvelope{Type: "select_task", TaskID: root}); err != nil {
		t.Fatal(err)
	}
	for _, got := range []ClientEnvelope{waitForClientType(t, client, "state_sync", nil), request("cron_list", map[string]any{}, true)} {
		if len(got.CronJobs) != 1 || got.CronJobs[0].ID != job.ID ||
			got.CronJobs[0].ScheduleDesc != job.ScheduleDesc || got.CronJobs[0].Timezone != job.Timezone {
			t.Fatalf("missing job: %+v", got.CronJobs)
		}
	}
	id := job.ID
	request("cron_update", map[string]any{"job_id": id, "prompt": ""}, false)
	request("cron_update", map[string]any{"job_id": id, "schedule": "@every 30m", "topic_slug": ""}, true)
	if got := update(); got.ScheduleDesc != "Every 30m" || got.Prompt != "verify" || got.TopicSlug != "" || got.Timezone != job.Timezone {
		t.Fatalf("partial edit: %+v", got)
	}
	for _, timezone := range []string{"Asia/Tokyo", ""} {
		edited := request("cron_update", map[string]any{"job_id": id, "timezone": timezone}, true).CronJob
		if edited == nil || edited.Timezone != timezone || edited.ID != id {
			t.Fatalf("update timezone to %q: %+v", timezone, edited)
		}
		if got := update(); got.Timezone != timezone {
			t.Fatalf("broadcast timezone %q: %+v", timezone, got)
		}
	}
	request("cron_set_enabled", map[string]any{"job_id": id}, false)
	for _, enabled := range []bool{false, true} {
		request("cron_set_enabled", map[string]any{"job_id": id, "enabled": enabled}, true)
		if got := update(); got.Enabled != enabled || got.NextRunAt.IsZero() == enabled {
			t.Fatalf("toggle: %+v", got)
		}
	}
	// A change entirely outside the remote handler must reach both phones.
	name := "Release check"
	if _, err := m.CronUpdate(id, core.CronJobInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if got := update(); got.Name != name {
		t.Fatal(got)
	}
	waitForClientType(t, client, "cron_update", func(e ClientEnvelope) bool {
		return len(e.CronJobs) == 1 && e.CronJobs[0].Name == name
	})
	var taskID string
	for range 2 {
		run := request("cron_run_now", map[string]any{"job_id": id}, true).CronRun
		if run == nil || run.TaskID == "" || run.Trigger != core.CronTriggerManual || (taskID != "" && run.TaskID != taskID) {
			t.Fatalf("manual run: %+v", run)
		}
		taskID = run.TaskID
		waitForClientType(t, observer, "cron_update", func(e ClientEnvelope) bool {
			return len(e.CronJobs) == 1 && e.CronJobs[0].LastRunID == run.ID && e.CronJobs[0].LastRunStatus == core.CronRunOK
		})
		runs := request("cron_runs", map[string]any{"job_id": id, "limit": 1}, true).CronRuns
		if len(runs) != 1 || runs[0].ID != run.ID || runs[0].Summary != "Remote echo: verify" || runs[0].FinishedAt.IsZero() {
			t.Fatalf("recent runs: %+v", runs)
		}
	}
	request("cron_delete", map[string]any{"job_id": id}, true)
	waitForClientType(t, observer, "cron_update", func(e ClientEnvelope) bool { return e.CronJobs != nil && len(e.CronJobs) == 0 })
	if got := request("cron_list", map[string]any{}, true); got.CronJobs == nil || len(got.CronJobs) != 0 {
		t.Fatalf("after delete: %+v", got)
	}
}

func TestCronLargePromptPreservesSync(t *testing.T) {
	msg := ClientEnvelope{Type: "state_sync", Task: &TaskView{ID: "chat"}, CronJobs: []CronJobView{{CronJob: core.CronJob{Prompt: strings.Repeat("x", 8192)}}}}
	raw, ok := fitClientPayload(msg, 4096)
	var got ClientEnvelope
	if !ok || json.Unmarshal(raw, &got) != nil || got.Task == nil || got.Task.ID != "chat" || got.CronJobs != nil || got.Error == "" {
		t.Fatalf("oversized prompt: %+v", got)
	}
}
