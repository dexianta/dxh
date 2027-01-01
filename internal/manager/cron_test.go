package manager

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// cronWorld is a manager whose harnesses record their prompts and do nothing until told.
type cronWorld struct {
	t   *testing.T
	st  *store.Store
	mgr *Manager
	dir string

	mu   sync.Mutex
	got  []string
	live []*fakeAdapter // the harness that got each prompt
}

func newCronWorld(t *testing.T) *cronWorld {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	w := &cronWorld{t: t, st: st, dir: t.TempDir()}
	w.open()
	return w
}

func (w *cronWorld) open() {
	w.t.Helper()
	mgr, err := New(w.st, "")
	if err != nil {
		w.t.Fatal(err)
	}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			w.mu.Lock()
			w.got, w.live = append(w.got, text), append(w.live, f)
			w.mu.Unlock()
		}, nil), nil
	})
	w.mgr = mgr
	w.t.Cleanup(mgr.Close)
}

func (w *cronWorld) input(schedule string) core.CronJobInput {
	h, prompt, name := core.HarnessClaude, "check the build", "nightly"
	return core.CronJobInput{Schedule: &schedule, Harness: &h, Prompt: &prompt, Name: &name, Cwd: &w.dir}
}

func (w *cronWorld) create(in core.CronJobInput) core.CronJob {
	w.t.Helper()
	job, err := w.mgr.CronCreate(in)
	if err != nil {
		w.t.Fatal(err)
	}
	return job
}

func (w *cronWorld) runNow(job core.CronJob) core.CronRun {
	w.t.Helper()
	run, err := w.mgr.CronRunNow(job.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	return run
}

// prompted waits for the nth prompt any harness got, and returns that harness.
func (w *cronWorld) prompted(n int) *fakeAdapter {
	w.t.Helper()
	waitCond(w.t, 5*time.Second, func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.got) >= n }, "a prompt")
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.live[n-1]
}

func (w *cronWorld) ended(run core.CronRun) core.CronRun {
	w.t.Helper()
	waitCond(w.t, 5*time.Second, func() bool {
		got, ok, _ := w.st.GetCronRun(run.ID)
		run = got
		return ok && got.Status != core.CronRunRunning
	}, "the run to end")
	return run
}

func (w *cronWorld) job(id string) core.CronJob {
	w.t.Helper()
	job, ok := w.mgr.CronGet(id)
	if !ok {
		w.t.Fatalf("job %s is gone", id)
	}
	return job
}

func ptr[T any](v T) *T { return &v }

// due makes a job due a minute ago.
func (w *cronWorld) due(job core.CronJob) time.Time {
	w.t.Helper()
	at := time.Now().Add(-time.Minute)
	if err := w.st.SetCronJobSchedule(job.ID, true, at); err != nil {
		w.t.Fatal(err)
	}
	return at
}

func TestCronFreshRun(t *testing.T) {
	w := newCronWorld(t)
	in := w.input("@daily")
	in.SessionMode = ptr(core.CronSessionFresh)
	in.Model, in.Effort, in.Permission, in.TopicSlug = ptr("sonnet"), ptr("high"), ptr(core.PermAsk), ptr("Build Health")
	job := w.create(in)
	if !strings.HasPrefix(job.ID, "cr_") || len(job.ID) != 15 || job.ProjectRoot != HQProjectRoot(w.dir) || !job.NextRunAt.After(time.Now()) {
		t.Fatalf("created %+v", job)
	}
	updates, stop := w.mgr.SubscribeUpdates()
	defer stop()

	run := w.runNow(job)
	if !strings.HasPrefix(run.ID, "crun_") || run.Status != core.CronRunRunning || run.Trigger != core.CronTriggerManual {
		t.Fatalf("run %+v", run)
	}
	f := w.prompted(1)
	snap, ok := w.mgr.Snapshot(run.TaskID)
	if !ok || snap.Task.Name != "nightly" || !snap.Task.CustomName || snap.Task.Cwd != w.dir || snap.Task.Effort != "high" || snap.Task.PermissionMode != core.PermAsk {
		t.Fatalf("session %+v", snap.Task)
	}
	if !strings.HasSuffix(w.got[0], "check the build") {
		t.Fatalf("prompt %q", w.got[0])
	}
	if root, slug, ok := w.mgr.HQTopicForTask(run.TaskID); !ok || slug != "build-health" || root != job.ProjectRoot {
		t.Fatalf("topic %q %q", root, slug)
	}
	if got := w.job(job.ID); got.LastRunStatus != core.CronRunRunning || got.LastTaskID != run.TaskID || !got.NextRunAt.Equal(job.NextRunAt) || !got.Enabled {
		t.Fatalf("while running: %+v", got)
	}

	f.emit(core.Event{Type: core.EventTextDelta, Text: "All\n\ngreen."}, core.Event{Type: core.EventTurnDone})
	done := w.ended(run)
	if done.Status != core.CronRunOK || done.Summary != "All green." || done.Error != "" || done.FinishedAt.IsZero() {
		t.Fatalf("ended %+v", done)
	}
	if got := w.job(job.ID); got.LastRunStatus != core.CronRunOK || got.LastRunSummary != "All green." || got.RunCount != 1 || got.LastRunID != run.ID {
		t.Fatalf("job after it: %+v", got)
	}
	heard := false
	for len(updates) > 0 {
		u := <-updates
		heard = heard || u.Kind == UpdateCron
	}
	if !heard {
		t.Fatal("no cron update")
	}
	if again := w.runNow(job); again.TaskID == run.TaskID {
		t.Fatal("a fresh run went to the last run's session")
	}
}

func TestCronRunOutcomes(t *testing.T) {
	for name, tc := range map[string]struct {
		end    func(w *cronWorld, run core.CronRun, f *fakeAdapter)
		status core.CronRunStatus
		err    string
	}{
		"failed": {func(w *cronWorld, _ core.CronRun, f *fakeAdapter) {
			f.emit(core.Event{Type: core.EventTurnDone, Error: "rate limited"})
		}, core.CronRunError, "rate limited"},
		"cancelled": {func(w *cronWorld, run core.CronRun, f *fakeAdapter) {
			go func() { _ = w.mgr.CancelTurn(run.TaskID) }()
			time.Sleep(50 * time.Millisecond)
			f.emit(core.Event{Type: core.EventTurnDone})
		}, core.CronRunCancelled, "cancelled"},
		"closed": {func(w *cronWorld, run core.CronRun, _ *fakeAdapter) {
			_ = w.mgr.KillTask(run.TaskID)
		}, core.CronRunCancelled, "closed"},
		"exited": {func(_ *cronWorld, _ core.CronRun, f *fakeAdapter) { _ = f.Close() }, core.CronRunError, "exited"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newCronWorld(t)
			job := w.create(w.input("@daily"))
			run := w.runNow(job)
			f := w.prompted(1)
			waitCond(t, 2*time.Second, func() bool { s, _ := w.mgr.Snapshot(run.TaskID); return s.Live }, "the harness")
			tc.end(w, run, f)
			if got := w.ended(run); got.Status != tc.status || !strings.Contains(got.Error, tc.err) {
				t.Fatalf("ended %+v", got)
			}
			if got := w.job(job.ID); got.LastRunStatus != tc.status || got.LastRunSummary == "" {
				t.Fatalf("job %+v", got)
			}
		})
	}
}

func TestCronOverlap(t *testing.T) {
	w := newCronWorld(t)
	in := w.input("@daily")
	in.SessionMode = ptr(core.CronSessionFresh)
	job := w.create(in)
	first := w.runNow(job)
	w.prompted(1)
	skipped := w.runNow(job)
	if skipped.Status != core.CronRunSkipped || skipped.TaskID != "" {
		t.Fatalf("second run %+v", skipped)
	}
	w.due(job)
	if _, err := w.mgr.runDueCron(time.Now()); err != nil {
		t.Fatal(err)
	}
	got := w.job(job.ID)
	if got.LastRunID != first.ID || got.RunCount != 1 || !got.NextRunAt.After(time.Now()) {
		t.Fatalf("job after skips %+v", got)
	}
	if runs := w.mgr.CronRuns(job.ID, 0); len(runs) != 3 || runs[0].Status != core.CronRunSkipped || runs[0].Trigger != core.CronTriggerSchedule {
		t.Fatalf("runs %+v", runs)
	}

	if _, err := w.mgr.CronUpdate(job.ID, core.CronJobInput{OverlapPolicy: ptr(core.CronOverlapQueue)}); err != nil {
		t.Fatal(err)
	}
	if beside := w.runNow(job); beside.Status != core.CronRunRunning || beside.TaskID == first.TaskID {
		t.Fatalf("queued fresh run %+v", beside)
	}
	w.prompted(2)
}

func TestCronReusedSession(t *testing.T) {
	w := newCronWorld(t)
	in := w.input("@daily")
	in.OverlapPolicy = ptr(core.CronOverlapQueue)
	job := w.create(in)
	if job.SessionMode != core.CronSessionReuse {
		t.Fatalf("default SessionMode = %q, want reuse", job.SessionMode)
	}
	first := w.runNow(job)
	f := w.prompted(1)
	waitCond(t, 2*time.Second, func() bool { s, _ := w.mgr.Snapshot(first.TaskID); return s.Live }, "the harness")
	second := w.runNow(job)
	if second.TaskID != first.TaskID || w.job(job.ID).ReuseTaskID != first.TaskID {
		t.Fatalf("runs in %s and %s", first.TaskID, second.TaskID)
	}
	if s, _ := w.mgr.Snapshot(first.TaskID); len(s.QueuedPrompts) != 1 {
		t.Fatalf("queued %q", s.QueuedPrompts)
	}
	f.emit(core.Event{Type: core.EventTextDelta, Text: "one"}, core.Event{Type: core.EventTurnDone})
	if got := w.ended(first); got.Status != core.CronRunOK || got.Summary != "one" {
		t.Fatalf("first %+v", got)
	}
	w.prompted(2).emit(core.Event{Type: core.EventTextDelta, Text: "two"}, core.Event{Type: core.EventTurnDone})
	if got := w.ended(second); got.Status != core.CronRunOK || got.Summary != "two" {
		t.Fatalf("second %+v", got)
	}

	// New settings, or a closed session, start another.
	if _, err := w.mgr.CronUpdate(job.ID, core.CronJobInput{Name: ptr("renamed")}); err != nil || w.job(job.ID).ReuseTaskID != first.TaskID {
		t.Fatal("a rename dropped the session", err)
	}
	if err := w.mgr.KillTask(first.TaskID); err != nil {
		t.Fatal(err)
	}
	third := w.runNow(job)
	if third.TaskID == first.TaskID || w.job(job.ID).ReuseTaskID != third.TaskID {
		t.Fatalf("after its session closed: %+v", third)
	}
	if got, err := w.mgr.CronUpdate(job.ID, core.CronJobInput{Model: ptr("opus")}); err != nil || got.ReuseTaskID != "" {
		t.Fatalf("kept a session with the old model: %+v, %v", got, err)
	}

	// An existing session can be picked, if it runs on the job's harness.
	mine, err := w.mgr.CreateTask("mine", core.HarnessClaude, w.dir)
	if err != nil {
		t.Fatal(err)
	}
	other, err := w.mgr.CreateTask("other", core.HarnessCodex, w.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := w.mgr.CronUpdate(job.ID, core.CronJobInput{ReuseTaskID: &mine.ID}); err != nil || got.ReuseTaskID != mine.ID {
		t.Fatal(got, err)
	}
	if _, err := w.mgr.CronUpdate(job.ID, core.CronJobInput{ReuseTaskID: &other.ID}); err == nil {
		t.Fatal("reuses a session of another harness")
	}
}

// TestCronScheduler: the running scheduler starts what is due, is woken by a change, and stops
// with the manager.
func TestCronScheduler(t *testing.T) {
	w := newCronWorld(t)
	w.mgr.StartCron()
	time.Sleep(50 * time.Millisecond) // asleep, with nothing scheduled
	job := w.create(w.input("every 1h"))
	at := w.due(job)
	w.mgr.wakeCron()
	w.prompted(1)
	waitCond(t, 2*time.Second, func() bool { return w.job(job.ID).NextRunAt.After(time.Now()) }, "the next run")
	got := w.job(job.ID)
	if want := at.Add(time.Hour); !got.NextRunAt.Equal(want) {
		t.Fatalf("next at %v, want the interval's rhythm: %v", got.NextRunAt, want)
	}
	if runs := w.mgr.CronRuns(job.ID, 0); len(runs) != 1 || runs[0].Trigger != core.CronTriggerSchedule {
		t.Fatalf("runs %+v", runs)
	}

	soon := w.create(w.input(time.Now().Add(2200 * time.Millisecond).UTC().Format(time.RFC3339)))
	w.prompted(2)
	if got := w.job(soon.ID); got.Enabled || !got.NextRunAt.IsZero() || got.RunCount != 1 {
		t.Fatalf("a one-shot after its run: %+v", got)
	}
	w.mgr.Close()
	select {
	case <-w.mgr.cronDone:
	default:
		t.Fatal("the scheduler outlived its manager")
	}
}

func TestCronManualOneShotIsSpent(t *testing.T) {
	w := newCronWorld(t)
	in := w.input("@daily")
	in.OneShot = ptr(true)
	job := w.create(in)
	w.runNow(job)
	if got := w.job(job.ID); got.Enabled || !got.NextRunAt.IsZero() {
		t.Fatalf("still scheduled: %+v", got)
	}
}

// TestCronAfterRestart: runs cut off are cancelled, times that passed are not made up for, and
// each job goes on from now.
func TestCronAfterRestart(t *testing.T) {
	w := newCronWorld(t)
	daily, hourly := w.create(w.input("@daily")), w.create(w.input("every 1h"))
	later := w.create(w.input("every 2h"))
	once := w.create(w.input(time.Now().Add(time.Hour).Format("2006-01-02 15:04")))
	run := w.runNow(daily)
	w.prompted(1)
	w.mgr.Close()
	for _, job := range []core.CronJob{daily, hourly, once} {
		if err := w.st.SetCronJobSchedule(job.ID, true, time.Now().Add(-50*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.st.UpdateCronJob(func() core.CronJob {
		j, _, _ := w.st.GetCronJob(once.ID)
		j.Schedule = "2020-01-01 09:00"
		return j
	}()); err != nil {
		t.Fatal(err)
	}

	w.open()
	w.mgr.StartCron()
	if got, _, _ := w.st.GetCronRun(run.ID); got.Status != core.CronRunCancelled {
		t.Fatalf("a run cut off: %+v", got)
	}
	for _, job := range []core.CronJob{daily, hourly} {
		got := w.job(job.ID)
		if !got.Enabled || !got.NextRunAt.After(time.Now()) || got.NextRunAt.After(time.Now().Add(25*time.Hour)) {
			t.Fatalf("%s goes on at %v", job.Schedule, got.NextRunAt)
		}
		if runs := w.mgr.CronRuns(job.ID, 0); runs[0].Status != core.CronRunSkipped || !strings.Contains(runs[0].Error, "missed") {
			t.Fatalf("%s: runs %+v", job.Schedule, runs)
		}
	}
	if got := w.job(later.ID); !got.NextRunAt.Equal(later.NextRunAt) {
		t.Fatalf("a restart moved an interval from %v to %v", later.NextRunAt, got.NextRunAt)
	}
	if got, runs := w.job(once.ID), w.mgr.CronRuns(once.ID, 0); got.Enabled || len(runs) != 1 || runs[0].Status != core.CronRunSkipped {
		t.Fatalf("a missed one-shot: %+v, %+v", got, runs)
	}
	time.Sleep(100 * time.Millisecond)
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.got) != 1 {
		t.Fatalf("made up for missed runs: %q", w.got)
	}
}

// TestCronWaitsOutADrain: a job due while the server is being stopped neither runs nor is used
// up, and runs once the stop is called off.
func TestCronWaitsOutADrain(t *testing.T) {
	w := newCronWorld(t)
	w.mgr.StartCron()
	w.mgr.Drain(DrainStopping)
	job := w.create(w.input("@daily"))
	at := w.due(job)
	w.mgr.wakeCron()
	if _, err := w.mgr.CronRunNow(job.ID); !errors.Is(err, ErrDraining) {
		t.Fatalf("run now while draining: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := w.job(job.ID); !got.NextRunAt.Equal(at) || len(w.mgr.CronRuns(job.ID, 0)) != 0 {
		t.Fatalf("while draining: %+v", got)
	}
	w.mgr.Undrain()
	w.prompted(1)
}

func TestCronRunThatCantStart(t *testing.T) {
	w := newCronWorld(t)
	job := w.create(w.input("@daily"))
	job.Cwd = w.dir + "/gone"
	if err := w.st.UpdateCronJob(job); err != nil {
		t.Fatal(err)
	}
	run, err := w.mgr.CronRunNow(job.ID)
	if err == nil || run.Status != core.CronRunError {
		t.Fatalf("%+v, %v", run, err)
	}
	if got := w.job(job.ID); got.LastRunStatus != core.CronRunError || !strings.Contains(got.LastRunSummary, "doesn't exist") {
		t.Fatalf("job %+v", got)
	}
	if n := len(w.mgr.SortedSnapshots()); n != 0 {
		t.Fatalf("left %d sessions behind", n)
	}
}

func TestCronInput(t *testing.T) {
	w := newCronWorld(t)
	for name, change := range map[string]func(in *core.CronJobInput){
		"no schedule":     func(in *core.CronJobInput) { in.Schedule = nil },
		"bad schedule":    func(in *core.CronJobInput) { in.Schedule = ptr("61 * * * *") },
		"never":           func(in *core.CronJobInput) { in.Schedule = ptr("0 0 31 2 *") },
		"past":            func(in *core.CronJobInput) { in.Schedule = ptr("2020-01-01 09:00") },
		"bad timezone":    func(in *core.CronJobInput) { in.Timezone = ptr("Mars/Olympus") },
		"no prompt":       func(in *core.CronJobInput) { in.Prompt = ptr("  ") },
		"no harness":      func(in *core.CronJobInput) { in.Harness = nil },
		"bad permission":  func(in *core.CronJobInput) { in.Permission = ptr(core.PermissionMode("yolo")) },
		"bad mode":        func(in *core.CronJobInput) { in.SessionMode = ptr(core.CronSessionMode("x")) },
		"bad overlap":     func(in *core.CronJobInput) { in.OverlapPolicy = ptr(core.CronOverlapPolicy("x")) },
		"no directory":    func(in *core.CronJobInput) { in.Cwd = nil },
		"relative cwd":    func(in *core.CronJobInput) { in.Cwd = ptr("src") },
		"missing cwd":     func(in *core.CronJobInput) { in.Cwd = ptr(w.dir + "/gone") },
		"unknown session": func(in *core.CronJobInput) { in.ReuseTaskID = ptr("t_gone") },
	} {
		in := w.input("@daily")
		change(&in)
		if job, err := w.mgr.CronCreate(in); err == nil {
			t.Errorf("%s: accepted %+v", name, job)
		}
	}
	if jobs := w.mgr.CronList(""); len(jobs) != 0 {
		t.Fatalf("saved %+v", jobs)
	}

	job := w.create(w.input("every 1h"))
	if got, err := w.mgr.CronUpdate(job.ID, core.CronJobInput{Prompt: ptr("other")}); err != nil || got.Prompt != "other" || !got.NextRunAt.Equal(job.NextRunAt) || got.Name != "nightly" {
		t.Fatalf("a new prompt changed more: %+v, %v", got, err)
	}
	off, err := w.mgr.CronSetEnabled(job.ID, false)
	if err != nil || off.Enabled || !off.NextRunAt.IsZero() {
		t.Fatal(off, err)
	}
	if n, _ := w.mgr.CronEnabled(); n != 0 {
		t.Fatalf("%d on", n)
	}
	if on, err := w.mgr.CronSetEnabled(job.ID, true); err != nil || on.NextRunAt.Before(time.Now().Add(59*time.Minute)) {
		t.Fatal(on, err)
	}
	tz, err := w.mgr.CronUpdate(job.ID, core.CronJobInput{Schedule: ptr("0 9 * * *"), Timezone: ptr("Asia/Tokyo")})
	if err != nil || tz.NextRunAt.UTC().Hour() != 0 {
		t.Fatalf("09:00 in Tokyo: %v, %v", tz.NextRunAt, err)
	}
	if len(w.mgr.CronList(w.dir)) != 1 || len(w.mgr.CronList(t.TempDir())) != 0 {
		t.Fatal("listed under the wrong project")
	}
	if err := w.mgr.CronDelete(job.ID); err != nil || w.mgr.CronDelete(job.ID) == nil {
		t.Fatal("delete", err)
	}
	if _, err := w.mgr.CronSetEnabled(job.ID, true); err == nil {
		t.Fatal("turned on a deleted job")
	}
}

func TestCronIndependentIntervals(t *testing.T) {
	w := newCronWorld(t)
	job := w.create(w.input("every 5m; every 7m"))
	for _, pair := range [][2]time.Duration{{0, 5}, {5, 7}, {7, 10}, {10, 14}, {34, 35}, {35, 40}} {
		next, err := nextCronRun(job, job.CreatedAt.Add(pair[0]*time.Minute))
		if err != nil || !next.Equal(job.CreatedAt.Add(pair[1]*time.Minute)) {
			t.Fatalf("after %dm got %v, %v, want %dm", pair[0], next.Sub(job.CreatedAt), err, pair[1])
		}
		job.NextRunAt = next
	}
}
