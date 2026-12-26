package host

import (
	"errors"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// TestWindowSchedulesJobs: a window manages jobs over the socket, reading back its own changes at
// once, and a run it asks for gets its environment.
func TestWindowSchedulesJobs(t *testing.T) {
	mgr := newTestManager(t)
	launch := envHarness(t, mgr)
	l := Wrap(mgr, WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	w := envServer(t, l)([]string{"FOO=window"})
	dir := t.TempDir()

	if jobs := w.CronList(""); len(jobs) != 0 {
		t.Fatalf("jobs %+v", jobs)
	}
	schedule, harness, prompt := "@daily", core.HarnessClaude, "hi"
	job, err := w.CronCreate(core.CronJobInput{Schedule: &schedule, Harness: &harness, Prompt: &prompt, Cwd: &dir})
	if err != nil {
		t.Fatal(err)
	}
	if jobs := w.CronList(dir); len(jobs) != 1 || jobs[0] != job {
		t.Fatalf("jobs %+v, want %+v", jobs, job)
	}
	name := "renamed"
	if _, err := w.CronUpdate(job.ID, core.CronJobInput{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.CronSetEnabled(job.ID, false); err != nil {
		t.Fatal(err)
	}
	if got, ok := w.CronGet(job.ID); !ok || got.Name != name || got.Enabled || !got.NextRunAt.IsZero() {
		t.Fatalf("job %+v", got)
	}
	run, err := w.CronRunNow(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if o := launch("run", run.TaskID); envOf(o.BaseEnv, "FOO") != "window" {
		t.Fatalf("a run from a window started with %q", o.BaseEnv)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if runs := w.CronRuns(job.ID, 1); len(runs) == 1 && runs[0].Status == core.CronRunOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the window never saw the run end: %+v", w.CronRuns(job.ID, 1))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := w.CronDelete(job.ID); err != nil {
		t.Fatal(err)
	}
	if jobs := w.CronList(""); len(jobs) != 0 {
		t.Fatalf("deleted, but listed: %+v", jobs)
	}
}

func TestPeersCantSchedule(t *testing.T) {
	mgr := newTestManager(t)
	l := Wrap(mgr, WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	schedule, harness, prompt, dir := "@daily", core.HarnessClaude, "hi", t.TempDir()
	in := core.CronJobInput{Schedule: &schedule, Harness: &harness, Prompt: &prompt, Cwd: &dir}
	job, err := mgr.CronCreate(in)
	if err != nil {
		t.Fatal(err)
	}
	p := newPeerScopedBackend(l, l.Connect(), store.PeerRecord{ID: "p", Name: "peer"})
	t.Cleanup(p.close)

	if _, ok := p.CronGet(job.ID); ok || len(p.CronList("")) != 0 || len(p.CronRuns(job.ID, 0)) != 0 {
		t.Fatal("a peer sees the host's jobs")
	}
	if p.AllowUpdate(manager.Update{Kind: manager.UpdateCron}) {
		t.Fatal("a peer hears of the host's jobs")
	}
	_, create := p.CronCreate(in)
	_, update := p.CronUpdate(job.ID, in)
	_, enable := p.CronSetEnabled(job.ID, false)
	_, run := p.CronRunNow(job.ID)
	for i, err := range []error{create, update, enable, run, p.CronDelete(job.ID)} {
		if !errors.Is(err, errPeerCron) {
			t.Errorf("mutation %d by a peer: %v", i, err)
		}
	}
	if got, ok := mgr.CronGet(job.ID); !ok || got != job {
		t.Fatalf("a peer changed %+v into %+v", job, got)
	}
}
