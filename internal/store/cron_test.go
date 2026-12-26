package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func testCronJob(id, root, name string) core.CronJob {
	at := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	return core.CronJob{
		ID: id, Name: name, ProjectRoot: root, Cwd: root, Schedule: "@daily", Timezone: "Asia/Tokyo",
		Harness: core.HarnessCodex, Model: "m", Effort: "high", Permission: core.PermAsk, Prompt: "do it",
		TopicSlug: "topic", SessionMode: core.CronSessionReuse, ReuseTaskID: "t_1", OverlapPolicy: core.CronOverlapQueue,
		Enabled: true, NextRunAt: at, CreatedAt: at, UpdatedAt: at,
	}
}

func TestCronJobsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cron.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	job := testCronJob("cr_1", "/a", "beta")
	other := testCronJob("cr_2", "/b", "gamma")
	other.Enabled, other.NextRunAt = false, time.Time{}
	for _, j := range []core.CronJob{job, other, testCronJob("cr_3", "/a", "Alpha")} {
		if err := db.CreateCronJob(j); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = Open(path); err != nil { // the migration runs again
		t.Fatal(err)
	}
	defer db.Close()

	if got, ok, err := db.GetCronJob("cr_1"); err != nil || !ok || got != job {
		t.Fatalf("read back %+v, %v, %v", got, ok, err)
	}
	if got, _, _ := db.GetCronJob("cr_2"); !got.NextRunAt.IsZero() || !got.LastRunAt.IsZero() {
		t.Fatalf("unset times came back as %v, %v", got.NextRunAt, got.LastRunAt)
	}
	if _, ok, err := db.GetCronJob("cr_9"); ok || err != nil {
		t.Fatal("found a job that doesn't exist", err)
	}
	if jobs, err := db.ListCronJobs("/a"); err != nil || len(jobs) != 2 || jobs[0].Name != "Alpha" || jobs[1].Name != "beta" {
		t.Fatalf("project's jobs: %+v, %v", jobs, err)
	}
	if jobs, err := db.ListCronJobs(""); err != nil || len(jobs) != 3 {
		t.Fatalf("all jobs: %+v, %v", jobs, err)
	}
	if n, err := db.CountEnabledCronJobs(); err != nil || n != 2 {
		t.Fatalf("enabled = %d, %v", n, err)
	}

	job.Name, job.Enabled, job.LastRunSummary = "renamed", false, "not saved"
	if err := db.UpdateCronJob(job); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := db.GetCronJob("cr_1"); got.Name != "renamed" || got.Enabled || got.LastRunSummary != "" {
		t.Fatalf("updated to %+v", got)
	}
	if err := db.UpdateCronJob(testCronJob("cr_9", "/a", "x")); err == nil {
		t.Fatal("updated a job that doesn't exist")
	}
	if err := db.DeleteCronJob("cr_9"); err == nil {
		t.Fatal("deleted a job that doesn't exist")
	}
}

func TestCronRuns(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.CreateCronJob(testCronJob("cr_1", "/a", "job")); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	add := func(id string, status core.CronRunStatus, started time.Time) {
		t.Helper()
		r := core.CronRun{ID: id, JobID: "cr_1", Trigger: core.CronTriggerSchedule, Status: status, StartedAt: started}
		if err := db.AddCronRun(r, true, started.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	job := func() core.CronJob {
		j, _, err := db.GetCronJob("cr_1")
		if err != nil {
			t.Fatal(err)
		}
		return j
	}

	add("crun_1", core.CronRunRunning, at)
	if err := db.SetCronRunTask("crun_1", "t_9"); err != nil {
		t.Fatal(err)
	}
	add("crun_2", core.CronRunSkipped, at.Add(time.Minute))
	if j := job(); j.LastRunID != "crun_1" || j.LastTaskID != "t_9" || j.LastRunStatus != core.CronRunRunning || j.RunCount != 1 ||
		!j.LastRunAt.Equal(at) || !j.NextRunAt.Equal(at.Add(61*time.Minute)) {
		t.Fatalf("after a run and a skip: %+v", j)
	}
	if running, err := db.HasRunningCronRun("cr_1"); err != nil || !running {
		t.Fatal("not running", err)
	}
	if ok, err := db.FinishCronRun("crun_1", core.CronRunOK, "done", "", at.Add(time.Hour)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := db.FinishCronRun("crun_1", core.CronRunError, "", "late", at.Add(2*time.Hour)); err != nil || ok {
		t.Fatal("a run ended twice", err)
	}
	if j := job(); j.LastRunStatus != core.CronRunOK || j.LastRunSummary != "done" {
		t.Fatalf("after it ended: %+v", j)
	}

	// Two at once: the earlier one ending says nothing about the latest.
	add("crun_3", core.CronRunRunning, at.Add(2*time.Hour))
	add("crun_4", core.CronRunRunning, at.Add(3*time.Hour))
	if _, err := db.FinishCronRun("crun_3", core.CronRunError, "", "failed", at); err != nil {
		t.Fatal(err)
	}
	if j := job(); j.LastRunID != "crun_4" || j.LastRunStatus != core.CronRunRunning || j.LastRunSummary != "" {
		t.Fatalf("an earlier run's end replaced the latest: %+v", j)
	}
	if n, err := db.MarkInterruptedCronRuns(); err != nil || n != 1 {
		t.Fatalf("interrupted %d, %v", n, err)
	}
	if r, ok, err := db.GetCronRun("crun_4"); err != nil || !ok || r.Status != core.CronRunCancelled || r.Error == "" || r.FinishedAt.IsZero() {
		t.Fatalf("interrupted run: %+v, %v", r, err)
	}
	if j := job(); j.LastRunStatus != core.CronRunCancelled {
		t.Fatalf("interrupted job: %+v", j)
	}
	runs, err := db.ListCronRuns("cr_1", 2)
	if err != nil || len(runs) != 2 || runs[0].ID != "crun_4" || runs[1].ID != "crun_3" {
		t.Fatalf("newest first: %+v, %v", runs, err)
	}

	// History is bounded, but never loses a run still going.
	add("crun_old", core.CronRunRunning, at.Add(-time.Hour))
	for i := range maxCronRuns + 5 {
		add(fmt.Sprintf("crun_s%d", i), core.CronRunSkipped, at.Add(4*time.Hour+time.Duration(i)*time.Second))
	}
	if runs, err = db.ListCronRuns("cr_1", 0); err != nil || len(runs) != maxCronRuns+1 || runs[maxCronRuns].ID != "crun_old" {
		t.Fatalf("kept %d runs, %v", len(runs), err)
	}

	if err := db.DeleteCronJob("cr_1"); err != nil {
		t.Fatal(err)
	}
	if runs, err = db.ListCronRuns("cr_1", 0); err != nil || len(runs) != 0 {
		t.Fatalf("runs outlived their job: %d, %v", len(runs), err)
	}
	if err := db.AddCronRun(core.CronRun{ID: "crun_x", JobID: "cr_1", Trigger: core.CronTriggerManual, Status: core.CronRunRunning, StartedAt: at}, true, at); err == nil {
		t.Fatal("recorded a run of a deleted job")
	}
}
