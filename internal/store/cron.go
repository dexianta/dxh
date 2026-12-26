package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// maxCronRuns is how many runs of each job are kept: one a minute would fill the table.
const maxCronRuns = 200

// cronInterrupted is the error of a run whose dxh server went away before it ended.
const cronInterrupted = "dxh stopped before this run finished"

const cronJobColumns = `id, name, project_root, cwd, schedule, timezone, one_shot, harness, model, effort,
	permission, prompt, topic_slug, session_mode, reuse_task_id, overlap_policy, enabled,
	last_run_id, last_task_id, last_run_status, last_run_summary, last_run_at, next_run_at, run_count, created_at, updated_at`

const cronRunColumns = `id, job_id, task_id, trigger_kind, status, summary, error, started_at, finished_at`

// unixNano and fromUnixNano keep a zero time as 0.
func unixNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func fromUnixNano(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}

func scanCronJob(row interface{ Scan(...any) error }) (core.CronJob, error) {
	var j core.CronJob
	var last, next, created, updated int64
	err := row.Scan(&j.ID, &j.Name, &j.ProjectRoot, &j.Cwd, &j.Schedule, &j.Timezone, &j.OneShot, &j.Harness, &j.Model, &j.Effort,
		&j.Permission, &j.Prompt, &j.TopicSlug, &j.SessionMode, &j.ReuseTaskID, &j.OverlapPolicy, &j.Enabled,
		&j.LastRunID, &j.LastTaskID, &j.LastRunStatus, &j.LastRunSummary, &last, &next, &j.RunCount, &created, &updated)
	j.LastRunAt, j.NextRunAt = fromUnixNano(last), fromUnixNano(next)
	j.CreatedAt, j.UpdatedAt = fromUnixNano(created), fromUnixNano(updated)
	return j, err
}

func scanCronRun(row interface{ Scan(...any) error }) (core.CronRun, error) {
	var r core.CronRun
	var started, finished int64
	err := row.Scan(&r.ID, &r.JobID, &r.TaskID, &r.Trigger, &r.Status, &r.Summary, &r.Error, &started, &finished)
	r.StartedAt, r.FinishedAt = fromUnixNano(started), fromUnixNano(finished)
	return r, err
}

// CreateCronJob saves a new job.
func (s *Store) CreateCronJob(j core.CronJob) error {
	_, err := s.db.Exec(`INSERT INTO cron_jobs (`+cronJobColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, j.Name, j.ProjectRoot, j.Cwd, j.Schedule, j.Timezone, boolToInt(j.OneShot), string(j.Harness), j.Model, j.Effort,
		string(j.Permission), j.Prompt, j.TopicSlug, string(j.SessionMode), j.ReuseTaskID, string(j.OverlapPolicy), boolToInt(j.Enabled),
		j.LastRunID, j.LastTaskID, string(j.LastRunStatus), j.LastRunSummary, unixNano(j.LastRunAt), unixNano(j.NextRunAt), j.RunCount,
		unixNano(j.CreatedAt), unixNano(j.UpdatedAt))
	return err
}

// UpdateCronJob saves a job's definition and schedule. The outcome of its runs is left alone:
// one may be ending meanwhile.
func (s *Store) UpdateCronJob(j core.CronJob) error {
	return expectCronJob(j.ID)(s.db.Exec(`UPDATE cron_jobs SET name = ?, project_root = ?, cwd = ?, schedule = ?, timezone = ?, one_shot = ?,
		harness = ?, model = ?, effort = ?, permission = ?, prompt = ?, topic_slug = ?, session_mode = ?, reuse_task_id = ?,
		overlap_policy = ?, enabled = ?, next_run_at = ?, updated_at = ? WHERE id = ?`,
		j.Name, j.ProjectRoot, j.Cwd, j.Schedule, j.Timezone, boolToInt(j.OneShot),
		string(j.Harness), j.Model, j.Effort, string(j.Permission), j.Prompt, j.TopicSlug, string(j.SessionMode), j.ReuseTaskID,
		string(j.OverlapPolicy), boolToInt(j.Enabled), unixNano(j.NextRunAt), unixNano(j.UpdatedAt), j.ID))
}

// SetCronJobSchedule records whether a job is on and when it runs next.
func (s *Store) SetCronJobSchedule(id string, enabled bool, next time.Time) error {
	return expectCronJob(id)(setCronJobSchedule(s.db, id, enabled, next))
}

func setCronJobSchedule(db sqlExecutor, id string, enabled bool, next time.Time) (sql.Result, error) {
	return db.Exec(`UPDATE cron_jobs SET enabled = ?, next_run_at = ? WHERE id = ?`, boolToInt(enabled), unixNano(next), id)
}

// SetCronJobReuseTask records the session a job keeps using.
func (s *Store) SetCronJobReuseTask(id, taskID string) error {
	return expectCronJob(id)(s.db.Exec(`UPDATE cron_jobs SET reuse_task_id = ? WHERE id = ?`, taskID, id))
}

// expectCronJob turns an update that matched no job into an error.
func expectCronJob(id string) func(sql.Result, error) error {
	return func(res sql.Result, err error) error {
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n > 0 {
			return err
		}
		return fmt.Errorf("scheduled job %q not found", id)
	}
}

// DeleteCronJob deletes a job and its runs.
func (s *Store) DeleteCronJob(id string) error {
	return expectCronJob(id)(s.db.Exec(`DELETE FROM cron_jobs WHERE id = ?`, id))
}

// GetCronJob returns a job by ID.
func (s *Store) GetCronJob(id string) (core.CronJob, bool, error) {
	j, err := scanCronJob(s.db.QueryRow(`SELECT `+cronJobColumns+` FROM cron_jobs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return core.CronJob{}, false, nil
	}
	return j, err == nil, err
}

// ListCronJobs returns the jobs of a project, or of all of them for "", by name.
func (s *Store) ListCronJobs(projectRoot string) ([]core.CronJob, error) {
	query, args := `SELECT `+cronJobColumns+` FROM cron_jobs`, []any(nil)
	if projectRoot != "" {
		query, args = query+` WHERE project_root = ?`, []any{projectRoot}
	}
	rows, err := s.db.Query(query+` ORDER BY project_root, name COLLATE NOCASE, created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []core.CronJob{}
	for rows.Next() {
		j, err := scanCronJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// CountEnabledCronJobs counts the jobs that are on, in every project.
func (s *Store) CountEnabledCronJobs() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM cron_jobs WHERE enabled = 1`).Scan(&n)
	return n, err
}

// AddCronRun records a run and its job's schedule after it, in one step, so that a crash never
// runs a job twice for the same time. A run that starts becomes the job's latest one.
func (s *Store) AddCronRun(r core.CronRun, enabled bool, next time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := expectCronJob(r.JobID)(setCronJobSchedule(tx, r.JobID, enabled, next)); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO cron_runs (`+cronRunColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.JobID, r.TaskID, string(r.Trigger), string(r.Status), r.Summary, r.Error, unixNano(r.StartedAt), unixNano(r.FinishedAt)); err != nil {
		return err
	}
	if r.Status == core.CronRunRunning {
		if _, err := tx.Exec(`UPDATE cron_jobs SET last_run_id = ?, last_task_id = ?, last_run_status = ?, last_run_summary = '',
			last_run_at = ?, run_count = run_count + 1 WHERE id = ?`,
			r.ID, r.TaskID, string(r.Status), unixNano(r.StartedAt), r.JobID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM cron_runs WHERE job_id = ? AND status <> 'running' AND id NOT IN
		(SELECT id FROM cron_runs WHERE job_id = ? ORDER BY started_at DESC, rowid DESC LIMIT ?)`, r.JobID, r.JobID, maxCronRuns); err != nil {
		return err
	}
	return tx.Commit()
}

// SetCronRunTask records the session a run goes to.
func (s *Store) SetCronRunTask(runID, taskID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE cron_runs SET task_id = ? WHERE id = ?`, taskID, runID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE cron_jobs SET last_task_id = ? WHERE last_run_id = ?`, taskID, runID); err != nil {
		return err
	}
	return tx.Commit()
}

// FinishCronRun records how a running run ended, on its job too if no later run started. It
// reports whether the run was still running: a run ends once.
func (s *Store) FinishCronRun(runID string, status core.CronRunStatus, summary, errText string, at time.Time) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE cron_runs SET status = ?, summary = ?, error = ?, finished_at = ? WHERE id = ? AND status = 'running'`,
		string(status), summary, errText, unixNano(at), runID)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if summary == "" {
		summary = errText
	}
	if _, err := tx.Exec(`UPDATE cron_jobs SET last_run_status = ?, last_run_summary = ? WHERE last_run_id = ?`,
		string(status), summary, runID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// HasRunningCronRun reports whether a run of the job is still going.
func (s *Store) HasRunningCronRun(jobID string) (bool, error) {
	var running bool
	err := s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM cron_runs WHERE job_id = ? AND status = 'running')`, jobID).Scan(&running)
	return running, err
}

// GetCronRun returns a run by ID.
func (s *Store) GetCronRun(id string) (core.CronRun, bool, error) {
	r, err := scanCronRun(s.db.QueryRow(`SELECT `+cronRunColumns+` FROM cron_runs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return core.CronRun{}, false, nil
	}
	return r, err == nil, err
}

// ListCronRuns returns a job's runs, newest first. A non-positive limit returns all kept ones.
func (s *Store) ListCronRuns(jobID string, limit int) ([]core.CronRun, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := s.db.Query(`SELECT `+cronRunColumns+` FROM cron_runs WHERE job_id = ? ORDER BY started_at DESC, rowid DESC LIMIT ?`, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []core.CronRun{}
	for rows.Next() {
		r, err := scanCronRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

// MarkInterruptedCronRuns cancels the runs a server that is gone left running, and returns how
// many there were. Only the process that owns the database may call it, before it runs any job.
func (s *Store) MarkInterruptedCronRuns() (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE cron_jobs SET last_run_status = 'cancelled', last_run_summary = ?
		WHERE last_run_id IN (SELECT id FROM cron_runs WHERE status = 'running')`, cronInterrupted); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`UPDATE cron_runs SET status = 'cancelled', error = ?, finished_at = ? WHERE status = 'running'`,
		cronInterrupted, time.Now().UnixNano())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), tx.Commit()
}
