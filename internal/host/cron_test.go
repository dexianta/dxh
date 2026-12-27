package host

import (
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

func TestPeerCronScoping(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	mgr := newTestManager(t)
	l := Wrap(mgr, WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)

	schedule, harness, prompt := "@daily", core.HarnessClaude, "hi"
	permAuto, permAsk := core.PermAuto, core.PermAsk
	secretDir := t.TempDir() // outside $HOME and without any accessible task
	secretIn := core.CronJobInput{Schedule: &schedule, Harness: &harness, Prompt: &prompt, Cwd: &secretDir, Permission: &permAsk}
	secretJob, err := mgr.CronCreate(secretIn)
	if err != nil {
		t.Fatal(err)
	}

	projDir := t.TempDir()
	if _, err := mgr.CreateTask("main", core.HarnessClaude, projDir); err != nil {
		t.Fatal(err)
	}
	autoJob, err := mgr.CronCreate(core.CronJobInput{
		Schedule: &schedule, Harness: &harness, Prompt: &prompt, Cwd: &projDir, Permission: &permAuto,
	})
	if err != nil {
		t.Fatal(err)
	}

	peerRec := store.PeerRecord{ID: "p", Name: "peer", URL: "http://127.0.0.1:1", OutboundToken: "tok", MaxPermission: core.PermAsk}
	if err := mgr.Store().CreatePeer(peerRec); err != nil {
		t.Fatal(err)
	}
	askPeer := newPeerScopedBackend(l, l.Connect(), peerRec)
	t.Cleanup(askPeer.close)

	// Out-of-scope folder is invisible and immutable.
	if _, ok := askPeer.CronGet(secretJob.ID); ok || len(askPeer.CronRuns(secretJob.ID, 0)) != 0 {
		t.Fatal("a peer sees an out-of-scope job")
	}
	if got := askPeer.CronList(""); len(got) != 1 || got[0].ID != autoJob.ID {
		t.Fatalf("askPeer CronList = %+v, want only accessible project job", got)
	}
	if !askPeer.AllowUpdate(manager.Update{Kind: manager.UpdateCron}) {
		t.Fatal("peer should receive UpdateCron cache invalidation")
	}
	_, createSecret := askPeer.CronCreate(secretIn)
	_, updateSecret := askPeer.CronUpdate(secretJob.ID, secretIn)
	_, enableSecret := askPeer.CronSetEnabled(secretJob.ID, false)
	_, runSecret := askPeer.CronRunNow(secretJob.ID)
	for i, err := range []error{createSecret, updateSecret, enableSecret, runSecret, askPeer.CronDelete(secretJob.ID)} {
		if err == nil {
			t.Errorf("out-of-scope mutation %d unexpectedly succeeded", i)
		}
	}
	if got, ok := mgr.CronGet(secretJob.ID); !ok || got != secretJob {
		t.Fatalf("a peer changed out-of-scope %+v into %+v", secretJob, got)
	}

	// Ask-capped peer cannot modify/run/delete an existing auto-mode job, but can manage an ask job.
	if _, err := askPeer.CronSetEnabled(autoJob.ID, false); err == nil {
		t.Fatal("ask-capped peer toggled auto-mode job")
	}
	if err := askPeer.CronDelete(autoJob.ID); err == nil {
		t.Fatal("ask-capped peer deleted auto-mode job")
	}
	created, err := askPeer.CronCreate(core.CronJobInput{
		Schedule: &schedule, Harness: &harness, Prompt: &prompt, Cwd: &projDir,
	})
	if err != nil {
		t.Fatalf("ask-capped peer CronCreate in accessible project failed: %v", err)
	}
	if created.Permission != core.PermAsk {
		t.Fatalf("ask-capped peer job permission = %q, want ask", created.Permission)
	}
	if err := askPeer.CronDelete(created.ID); err != nil {
		t.Fatalf("ask-capped peer CronDelete own ask job failed: %v", err)
	}
}
