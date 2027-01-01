package manager

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/cron"
)

// Scheduled work: a job sends its prompt to a session when its schedule comes round. The store
// holds the jobs and their runs; a run is followed to its end as a delivery (agent_messaging.go),
// so whatever settles a turn settles the run too.

// UpdateCron tells windows a scheduled job or one of its runs changed.
const UpdateCron = "cron"

// cronMaxSleep bounds the scheduler's sleep: a timer stands still while the machine sleeps, and
// the clock can be set, so it looks at the time again at least this often.
const cronMaxSleep = time.Minute

const (
	maxCronSummary = 280
	maxCronError   = 500
)

// StartCron cancels the runs the last server left unfinished, moves each job on to its next
// future time (what was missed is not made up for) and starts the scheduler. Only the process
// that owns the database calls it, once.
func (m *Manager) StartCron() {
	m.cronMu.Lock()
	defer m.cronMu.Unlock()
	if m.cronDone != nil || m.cronClosed {
		return
	}
	m.recoverCronLocked(time.Now())
	m.cronDone = make(chan struct{})
	go m.cronLoop(m.cronDone)
}

// stopCron ends the scheduler and waits for a job it is starting. stopWatch is closed by then.
func (m *Manager) stopCron() {
	m.cronMu.Lock()
	m.cronClosed = true
	done := m.cronDone
	m.cronMu.Unlock()
	if done != nil {
		<-done
	}
}

func (m *Manager) cronLoop(done chan struct{}) {
	defer close(done)
	defer core.CrashOnPanic("manager.cron")
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-m.stopWatch:
			return
		case <-m.cronWakeCh:
		case <-timer.C:
		}
		now := time.Now()
		sleep := cronMaxSleep
		next, err := m.runDueCron(now)
		switch {
		case err != nil:
			core.LogWarn("scheduled jobs", "err", err) // look again in a while
		case next.IsZero():
			timer.Stop() // nothing scheduled: a change wakes it
			continue
		default:
			sleep = max(min(next.Sub(time.Now()), cronMaxSleep), 0)
		}
		timer.Reset(sleep)
	}
}

// wakeCron has the scheduler look at the jobs again.
func (m *Manager) wakeCron() {
	select {
	case m.cronWakeCh <- struct{}{}:
	default:
	}
}

func (m *Manager) cronChanged() {
	m.notify("", UpdateCron)
	m.wakeCron()
}

// recoverCronLocked puts the jobs in order after a restart (cronMu held).
func (m *Manager) recoverCronLocked(now time.Time) {
	if _, err := m.store.MarkInterruptedCronRuns(); err != nil {
		core.LogWarn("scheduled jobs", "err", err)
	}
	jobs, err := m.store.ListCronJobs("")
	if err != nil {
		core.LogWarn("scheduled jobs", "err", err)
		return
	}
	for _, job := range jobs {
		if !job.Enabled {
			continue
		}
		next, err := nextCronRun(job, now)
		run := core.CronRun{ID: newID("crun"), JobID: job.ID, Trigger: core.CronTriggerSchedule, StartedAt: now, FinishedAt: now}
		switch missed := !job.NextRunAt.IsZero() && !job.NextRunAt.After(now); {
		case err != nil && !errors.Is(err, errCronNoNext): // this dxh can't read the schedule
			run.Status, run.Error = core.CronRunError, err.Error()
		case missed: // one line in its history, however many times passed
			run.Status, run.Error = core.CronRunSkipped, "missed: dxh wasn't running at the scheduled time"
		}
		if run.Status != "" {
			err = m.store.AddCronRun(run, err == nil, next)
		} else {
			err = m.store.SetCronJobSchedule(job.ID, err == nil, next)
		}
		if err != nil {
			core.LogWarn("scheduled job", "job", job.ID, "err", err)
		}
	}
	m.notify("", UpdateCron)
}

var errCronNoNext = errors.New("this schedule has no time left to run at")

// nextCronRun returns the first time after now that job is due. An interval keeps its rhythm:
// it counts on from the time it was last set for, not from now.
func nextCronRun(job core.CronJob, now time.Time) (time.Time, error) {
	s, err := cron.Parse(job.Schedule)
	if err != nil {
		return time.Time{}, err
	}
	loc, err := cronLocation(job.Timezone)
	if err != nil {
		return time.Time{}, err
	}
	if every := s.Interval(); every > 0 && !job.NextRunAt.IsZero() {
		next := job.NextRunAt
		if !next.After(now) {
			next = next.Add(every * (now.Sub(next)/every + 1))
		}
		return next.UTC(), nil
	}
	// A composite schedule has only one stored next run for all its parts.
	// Keep each interval aligned to creation, including after a restart.
	anchor := job.CreatedAt
	if s.Interval() > 0 {
		anchor = now // a new or re-enabled standalone interval starts now
	}
	next, ok := s.NextFrom(now, anchor, loc)
	if !ok {
		return time.Time{}, errCronNoNext
	}
	return next.UTC(), nil
}

func cronLocation(tz string) (*time.Location, error) {
	if tz == "" { // which LoadLocation takes for UTC
		return time.Local, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q (expected a name like Europe/Berlin)", tz)
	}
	return loc, nil
}

// runDueCron starts every job due at now, and returns when the next one is (zero: none). While
// the server drains, due jobs wait: they run if the stop is called off.
func (m *Manager) runDueCron(now time.Time) (time.Time, error) {
	m.cronMu.Lock()
	defer m.cronMu.Unlock()
	jobs, err := m.store.ListCronJobs("")
	if err != nil {
		return time.Time{}, err
	}
	var earliest time.Time
	for _, job := range jobs {
		if !job.Enabled || job.NextRunAt.IsZero() {
			continue
		}
		next := job.NextRunAt
		if !next.After(now) {
			select {
			case <-m.stopWatch:
				return time.Time{}, nil
			default:
			}
			if _, err := m.fireCronLocked(job, core.CronTriggerSchedule, now, nil); err != nil && !errors.Is(err, ErrDraining) {
				core.LogWarn("scheduled job didn't start", "job", job.ID, "err", err)
			}
			after, ok, err := m.store.GetCronJob(job.ID)
			if err != nil {
				return time.Time{}, err
			}
			if !ok || !after.Enabled || after.NextRunAt.IsZero() {
				continue
			}
			if next = after.NextRunAt; !next.After(now) { // it couldn't start: not again at once
				next = now.Add(cronMaxSleep)
			}
		}
		if earliest.IsZero() || next.Before(earliest) {
			earliest = next
		}
	}
	return earliest, nil
}

// CronStarting reports whether a scheduled job is being started: work in flight that no session
// shows yet, for an owner about to leave.
func (m *Manager) CronStarting() bool { return m.cronStarting.Load() > 0 }

// fireCronLocked starts a run of job (cronMu held). A run that can't start is recorded as failed,
// and returned with the error. env is the environment to launch the harness with (nil: dxh's own).
func (m *Manager) fireCronLocked(job core.CronJob, trigger core.CronTrigger, now time.Time, env []string) (core.CronRun, error) {
	// Counted before the drain gate is read: an owner that closed it either stops this run here
	// or sees it starting and waits. From here on it is work in flight, like a queued prompt.
	m.cronStarting.Add(1)
	defer m.cronStarting.Add(-1)
	if m.Draining() != "" {
		return core.CronRun{}, ErrDraining
	}
	defer m.notify("", UpdateCron)

	now = now.UTC()
	run := core.CronRun{ID: newID("crun"), JobID: job.ID, Trigger: trigger, Status: core.CronRunRunning, StartedAt: now}
	enabled, next := job.Enabled, job.NextRunAt
	if trigger == core.CronTriggerSchedule {
		var err error
		if next, err = nextCronRun(job, now); err != nil {
			enabled = false
		}
	}
	if job.OverlapPolicy != core.CronOverlapQueue {
		running, err := m.store.HasRunningCronRun(job.ID)
		if err != nil {
			return run, err
		}
		if running {
			run.Status, run.Error, run.FinishedAt = core.CronRunSkipped, "the previous run is still going", now
			if job.OneShot && trigger == core.CronTriggerSchedule {
				enabled = false
			}
			if !enabled {
				next = time.Time{}
			}
			return run, m.store.AddCronRun(run, enabled, next)
		}
	}
	if job.OneShot {
		enabled = false
	}
	if !enabled {
		next = time.Time{}
	}
	// Recorded before anything starts, so a crash from here on never runs it twice.
	if err := m.store.AddCronRun(run, enabled, next); err != nil {
		return run, err
	}
	taskID, err := m.startCronRun(job, run, env)
	run.TaskID = taskID
	if err != nil {
		run.Status, run.Error, run.FinishedAt = core.CronRunError, core.OneLine(err.Error(), maxCronError), time.Now()
		_, ferr := m.store.FinishCronRun(run.ID, run.Status, "", run.Error, run.FinishedAt)
		return run, errors.Join(err, ferr)
	}
	return run, nil
}

// startCronRun sends job's prompt to its session, and returns the session.
func (m *Manager) startCronRun(job core.CronJob, run core.CronRun, env []string) (string, error) {
	task, created, err := m.cronTask(job)
	if err != nil {
		return "", err
	}
	fail := func(err error) (string, error) {
		if !created {
			return task.ID, err
		}
		_ = m.KillTask(task.ID) // it never got its prompt
		return "", err
	}
	if created && job.SessionMode == core.CronSessionReuse {
		if err := m.store.SetCronJobReuseTask(job.ID, task.ID); err != nil {
			return fail(err)
		}
	}
	if err := m.store.SetCronRunTask(run.ID, task.ID); err != nil {
		return fail(err)
	}
	if job.TopicSlug != "" {
		if err := m.linkCronTopic(job, task.ID); err != nil { // the work matters more
			core.LogWarn("scheduled job: linking its topic", "job", job.ID, "topic", job.TopicSlug, "err", err)
		}
	}
	m.SetLaunchEnv(task.ID, env)
	d := &agentDelivery{id: m.deliverySeq.Add(1), mode: core.AgentMsgSync, onEnd: func(items []TimelineItem, end deliveryEnd) {
		m.cronRunEnded(run.ID, items, end)
	}}
	if err := m.sendPrompt(task.ID, job.Prompt, nil, false, false, d, false); err != nil {
		return fail(err)
	}
	return task.ID, nil
}

// cronTask returns the session a run of job goes to, and whether it was created for it.
func (m *Manager) cronTask(job core.CronJob) (task core.Task, created bool, err error) {
	if job.SessionMode == core.CronSessionReuse && job.ReuseTaskID != "" {
		m.mu.RLock()
		mt, ok := m.tasks[job.ReuseTaskID] // killed and archived sessions aren't in it
		if ok = ok && mt.task.ActiveHarness == job.Harness &&
			(job.Cwd == "" || filepath.Clean(mt.task.Cwd) == filepath.Clean(job.Cwd)) &&
			(job.Permission == "" || mt.task.PermissionMode == job.Permission); ok {
			task = mt.task
		}
		m.mu.RUnlock()
		if ok {
			return task, false, nil
		}
	}
	if err := checkCronDir(job.Cwd); err != nil {
		return core.Task{}, false, err
	}
	task, err = m.createNamedTask("", job.Name, job.Harness, job.Cwd, job.Model, job.Effort, job.Permission, nil, "")
	return task, err == nil, err
}

// linkCronTopic links a run's session to the job's topic, creating the topic if it's gone.
func (m *Manager) linkCronTopic(job core.CronJob, taskID string) error {
	_, exists, err := m.store.HQTopic(job.ProjectRoot, job.TopicSlug)
	if err != nil {
		return err
	}
	if exists {
		return m.LinkTaskToHQTopic(job.ProjectRoot, job.TopicSlug, taskID)
	}
	_, err = m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: job.ProjectRoot, Slug: job.TopicSlug, LinkTaskIDs: []string{taskID}})
	return err
}

// cronRunEnded records how a run's turn ended. It is called with m.mu held, so the write goes
// through the persist queue.
func (m *Manager) cronRunEnded(runID string, items []TimelineItem, end deliveryEnd) {
	status, errText := core.CronRunOK, ""
	switch {
	case end.kind == endFailed || end == stoppedExited:
		status, errText = core.CronRunError, end.detail
		if errText == "" {
			errText = "the turn failed"
		}
	case end.kind == endStopped:
		status, errText = core.CronRunCancelled, end.detail
	}
	summary := ""
	for _, it := range slices.Backward(items) {
		if it.Kind == "assistant" && strings.TrimSpace(it.Text) != "" {
			summary = core.OneLine(it.Text, maxCronSummary)
			break
		}
	}
	at := time.Now()
	m.enqueuePersist(func() {
		if _, err := m.store.FinishCronRun(runID, status, summary, core.OneLine(errText, maxCronError), at); err != nil {
			core.LogWarn("scheduled run", "run", runID, "err", err)
		}
		m.notify("", UpdateCron)
	})
}

// CronList returns the scheduled jobs of the project dir is in, or every one for "".
func (m *Manager) CronList(projectRoot string) []core.CronJob {
	if strings.TrimSpace(projectRoot) != "" {
		projectRoot = HQProjectRoot(core.ExpandHome(strings.TrimSpace(projectRoot)))
	} else {
		projectRoot = ""
	}
	jobs, _ := m.store.ListCronJobs(projectRoot)
	return jobs
}

// CronGet returns a scheduled job by ID.
func (m *Manager) CronGet(id string) (core.CronJob, bool) {
	job, ok, err := m.store.GetCronJob(strings.TrimSpace(id))
	return job, ok && err == nil
}

// CronRuns returns a job's runs, newest first; a non-positive limit returns all that are kept.
func (m *Manager) CronRuns(jobID string, limit int) []core.CronRun {
	runs, _ := m.store.ListCronRuns(strings.TrimSpace(jobID), limit)
	return runs
}

// CronEnabled counts the jobs that are on.
func (m *Manager) CronEnabled() (int, error) { return m.store.CountEnabledCronJobs() }

// CronCreate adds a scheduled job.
func (m *Manager) CronCreate(input core.CronJobInput) (core.CronJob, error) {
	now := time.Now().UTC()
	job := core.CronJob{ID: newID("cr"), SessionMode: core.CronSessionReuse, OverlapPolicy: core.CronOverlapSkip, Enabled: true, CreatedAt: now}
	m.cronMu.Lock()
	err := m.applyCronInput(&job, input, now)
	if err == nil {
		err = m.store.CreateCronJob(job)
	}
	m.cronMu.Unlock()
	if err != nil {
		return core.CronJob{}, err
	}
	m.cronChanged()
	return job, nil
}

// CronUpdate changes the fields of a job that input sets. A run in progress goes on as it was.
func (m *Manager) CronUpdate(id string, input core.CronJobInput) (core.CronJob, error) {
	m.cronMu.Lock()
	job, err := m.cronJob(id)
	if err == nil {
		err = m.applyCronInput(&job, input, time.Now().UTC())
	}
	if err == nil {
		err = m.store.UpdateCronJob(job)
	}
	m.cronMu.Unlock()
	if err != nil {
		return core.CronJob{}, err
	}
	m.cronChanged()
	return job, nil
}

// CronSetEnabled turns a job on or off.
func (m *Manager) CronSetEnabled(id string, enabled bool) (core.CronJob, error) {
	return m.CronUpdate(id, core.CronJobInput{Enabled: &enabled})
}

// CronDelete removes a job and its history. A session it started stays, and finishes its turn.
func (m *Manager) CronDelete(id string) error {
	m.cronMu.Lock()
	err := m.store.DeleteCronJob(strings.TrimSpace(id))
	m.cronMu.Unlock()
	if err == nil {
		m.cronChanged()
	}
	return err
}

// CronRunNow starts a run of a job, on or off, without waiting for it to end. Its schedule stays
// as it was, except that a one-shot job has then had its run.
func (m *Manager) CronRunNow(id string) (core.CronRun, error) {
	return m.CronRunNowWithEnv(id, nil)
}

// CronRunNowWithEnv is CronRunNow with the environment to launch the harness with.
func (m *Manager) CronRunNowWithEnv(id string, env []string) (core.CronRun, error) {
	m.cronMu.Lock()
	defer m.cronMu.Unlock()
	job, err := m.cronJob(id)
	if err != nil {
		return core.CronRun{}, err
	}
	return m.fireCronLocked(job, core.CronTriggerManual, time.Now(), env)
}

func (m *Manager) cronJob(id string) (core.CronJob, error) {
	id = strings.TrimSpace(id)
	job, ok, err := m.store.GetCronJob(id)
	if err == nil && !ok {
		err = fmt.Errorf("scheduled job %q not found", id)
	}
	return job, err
}

func checkCronDir(dir string) error {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("working directory %s doesn't exist", dir)
	}
	return nil
}

func cronPath(p string) (string, error) {
	p = core.ExpandHome(strings.TrimSpace(p))
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q must be an absolute path", p)
	}
	return filepath.Clean(p), nil
}

// applyCronInput sets on job what input does, checks the result and works out when it runs next.
func (m *Manager) applyCronInput(job *core.CronJob, in core.CronJobInput, now time.Time) error {
	was := *job
	for _, f := range []struct{ dst, src *string }{
		{&job.Name, in.Name}, {&job.Schedule, in.Schedule}, {&job.Timezone, in.Timezone}, {&job.Model, in.Model},
		{&job.Effort, in.Effort}, {&job.Prompt, in.Prompt}, {&job.ReuseTaskID, in.ReuseTaskID},
	} {
		if f.src != nil {
			*f.dst = strings.TrimSpace(*f.src)
		}
	}
	if in.Harness != nil {
		job.Harness = core.Harness(strings.ToLower(strings.TrimSpace(string(*in.Harness))))
	}
	if in.Permission != nil {
		job.Permission = *in.Permission
	}
	if in.Enabled != nil {
		job.Enabled = *in.Enabled
	}
	if err := applyCronDirs(job, in); err != nil {
		return err
	}

	if job.Prompt == "" {
		return errors.New("a scheduled job needs a prompt")
	}
	if job.Name == "" {
		job.Name = core.OneLine(job.Prompt, 40)
	}
	if !core.IsValidHarness(job.Harness) {
		return fmt.Errorf("invalid harness %q (expected agy, codex, claude, or work)", job.Harness)
	}
	switch job.Permission {
	case "", core.PermAuto, core.PermAsk:
	default:
		return fmt.Errorf("invalid permission mode %q (expected auto or ask)", job.Permission)
	}
	if in.TopicSlug != nil {
		job.TopicSlug = core.NormalizeHQTopicSlug(*in.TopicSlug)
		if job.TopicSlug == "" && strings.TrimSpace(*in.TopicSlug) != "" {
			return fmt.Errorf("invalid topic slug %q", *in.TopicSlug)
		}
	}
	if in.OverlapPolicy != nil {
		job.OverlapPolicy = *in.OverlapPolicy
	}
	if job.OverlapPolicy != core.CronOverlapSkip && job.OverlapPolicy != core.CronOverlapQueue {
		return fmt.Errorf("invalid overlap policy %q (expected skip or queue)", job.OverlapPolicy)
	}
	if err := m.applyCronSession(job, was, in); err != nil {
		return err
	}
	return applyCronSchedule(job, was, in, now)
}

func applyCronDirs(job *core.CronJob, in core.CronJobInput) error {
	var cwd, project string
	var err error
	if in.Cwd != nil && strings.TrimSpace(*in.Cwd) != "" {
		if cwd, err = cronPath(*in.Cwd); err != nil {
			return err
		}
	}
	if in.ProjectRoot != nil && strings.TrimSpace(*in.ProjectRoot) != "" {
		if project, err = cronPath(*in.ProjectRoot); err != nil {
			return err
		}
	}
	if cwd == "" && job.Cwd == "" {
		cwd = project
	}
	if project == "" {
		project = cwd
	}
	if cwd != "" {
		if err := checkCronDir(cwd); err != nil {
			return err
		}
		job.Cwd = cwd
	}
	if project != "" {
		job.ProjectRoot = HQProjectRoot(project)
	}
	if job.Cwd == "" {
		return errors.New("a scheduled job needs a project or working directory")
	}
	return nil
}

func (m *Manager) applyCronSession(job *core.CronJob, was core.CronJob, in core.CronJobInput) error {
	picked := in.ReuseTaskID != nil && job.ReuseTaskID != ""
	switch {
	case in.SessionMode != nil:
		job.SessionMode = *in.SessionMode
	case picked:
		job.SessionMode = core.CronSessionReuse
	}
	switch job.SessionMode {
	case core.CronSessionFresh:
		job.ReuseTaskID = ""
		return nil
	case core.CronSessionReuse:
	default:
		return fmt.Errorf("invalid session mode %q (expected fresh or reuse)", job.SessionMode)
	}
	if picked {
		m.mu.RLock()
		mt, ok := m.tasks[job.ReuseTaskID]
		matchesHarness := ok && mt.task.ActiveHarness == job.Harness
		matchesCwd := ok && (job.Cwd == "" || filepath.Clean(mt.task.Cwd) == filepath.Clean(job.Cwd))
		var taskPerm core.PermissionMode
		if ok {
			taskPerm = mt.task.PermissionMode
		}
		matchesPerm := ok && (job.Permission == "" || taskPerm == job.Permission)
		m.mu.RUnlock()
		if !ok {
			return fmt.Errorf("session %q not found", job.ReuseTaskID)
		}
		if !matchesHarness {
			return fmt.Errorf("session %q doesn't run on %s", job.ReuseTaskID, job.Harness)
		}
		if !matchesCwd {
			return fmt.Errorf("session %q belongs to a different project", job.ReuseTaskID)
		}
		if !matchesPerm {
			return fmt.Errorf("session %q has permission mode %s, want %s", job.ReuseTaskID, taskPerm, job.Permission)
		}
		return nil
	}
	// The session it has been using was started with the old settings: the next run starts one
	// with the new ones.
	if job.Harness != was.Harness || job.Cwd != was.Cwd || job.Model != was.Model || job.Effort != was.Effort || job.Permission != was.Permission {
		job.ReuseTaskID = ""
	}
	return nil
}

func applyCronSchedule(job *core.CronJob, was core.CronJob, in core.CronJobInput, now time.Time) error {
	job.Schedule = cron.Canonicalize(job.Schedule)
	s, err := cron.Parse(job.Schedule)
	if err != nil {
		return err
	}
	if strings.EqualFold(job.Timezone, "local") {
		job.Timezone = ""
	}
	if _, err := cronLocation(job.Timezone); err != nil {
		return err
	}
	if job.Schedule != was.Schedule {
		job.OneShot = false // unless said again
	}
	if in.OneShot != nil {
		job.OneShot = *in.OneShot
	}
	job.OneShot = job.OneShot || s.OneShot()
	job.UpdatedAt = now
	if !job.Enabled {
		job.NextRunAt = time.Time{}
		return nil
	}
	if was.Enabled && !was.NextRunAt.IsZero() && job.Schedule == was.Schedule && job.Timezone == was.Timezone {
		return nil
	}
	job.NextRunAt = time.Time{} // an interval starts over
	if job.NextRunAt, err = nextCronRun(*job, now); err != nil {
		if s.AllOneShot() {
			return fmt.Errorf("%q has already passed", job.Schedule)
		}
		return fmt.Errorf("%q never comes round", job.Schedule)
	}
	return nil
}
