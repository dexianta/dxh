package core

import "time"

// CronSessionMode is where a scheduled job's prompt goes.
type CronSessionMode string

const (
	CronSessionFresh CronSessionMode = "fresh" // a new session each run
	CronSessionReuse CronSessionMode = "reuse" // the same session, for as long as it exists
)

// CronOverlapPolicy is what a run does while an earlier run of the same job is still going.
type CronOverlapPolicy string

const (
	CronOverlapSkip  CronOverlapPolicy = "skip"
	CronOverlapQueue CronOverlapPolicy = "queue" // behind it in a reused session, beside it in a fresh one
)

// CronTrigger is what started a run.
type CronTrigger string

const (
	CronTriggerSchedule CronTrigger = "schedule"
	CronTriggerManual   CronTrigger = "manual"
)

// CronRunStatus is how a run stands or ended.
type CronRunStatus string

const (
	CronRunRunning   CronRunStatus = "running"
	CronRunOK        CronRunStatus = "ok"
	CronRunError     CronRunStatus = "error"
	CronRunSkipped   CronRunStatus = "skipped"
	CronRunCancelled CronRunStatus = "cancelled"
)

// CronJob is a prompt sent to a session on a schedule (internal/cron reads the schedule).
type CronJob struct {
	ID          string `json:"id"` // cr_<12 hex>
	Name        string `json:"name"`
	ProjectRoot string `json:"project_root"`
	Cwd         string `json:"cwd"`

	Schedule string `json:"schedule"`
	Timezone string `json:"timezone"` // IANA name; "" is the server's local time
	OneShot  bool   `json:"one_shot"` // disabled once it has run

	Harness       Harness           `json:"harness"`
	Model         string            `json:"model"`
	Effort        string            `json:"effort"`
	Permission    PermissionMode    `json:"permission"` // "" is the harness's default
	Prompt        string            `json:"prompt"`
	TopicSlug     string            `json:"topic_slug"`
	SessionMode   CronSessionMode   `json:"session_mode"`
	ReuseTaskID   string            `json:"reuse_task_id"`
	OverlapPolicy CronOverlapPolicy `json:"overlap_policy"`
	Enabled       bool              `json:"enabled"`

	// The latest run that started a turn. One skipped over it changes none of these.
	LastRunID      string        `json:"last_run_id"`
	LastTaskID     string        `json:"last_task_id"`
	LastRunStatus  CronRunStatus `json:"last_run_status"`
	LastRunSummary string        `json:"last_run_summary"`
	LastRunAt      time.Time     `json:"last_run_at,omitzero"`
	NextRunAt      time.Time     `json:"next_run_at,omitzero"` // zero: nothing scheduled
	RunCount       int           `json:"run_count"`            // runs started, on schedule or by hand
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

// CronRun is one time a job came up.
type CronRun struct {
	ID         string        `json:"id"` // crun_<12 hex>
	JobID      string        `json:"job_id"`
	TaskID     string        `json:"task_id"`
	Trigger    CronTrigger   `json:"trigger"`
	Status     CronRunStatus `json:"status"`
	Summary    string        `json:"summary"` // the last thing the agent wrote
	Error      string        `json:"error"`   // why it failed, was skipped or was cancelled
	StartedAt  time.Time     `json:"started_at"`
	FinishedAt time.Time     `json:"finished_at,omitzero"`
}

// CronJobInput creates a job, or changes the fields of one that are set. A nil field keeps its
// value on an update and takes its default on a create, which needs a schedule, harness and prompt.
type CronJobInput struct {
	Name          *string            `json:"name,omitempty"`
	ProjectRoot   *string            `json:"project_root,omitempty"` // any directory in the project; default: Cwd's
	Cwd           *string            `json:"cwd,omitempty"`          // default: the project root
	Schedule      *string            `json:"schedule,omitempty"`
	Timezone      *string            `json:"timezone,omitempty"`
	OneShot       *bool              `json:"one_shot,omitempty"` // a recurring schedule's next run only
	Harness       *Harness           `json:"harness,omitempty"`
	Model         *string            `json:"model,omitempty"`
	Effort        *string            `json:"effort,omitempty"`
	Permission    *PermissionMode    `json:"permission,omitempty"`
	Prompt        *string            `json:"prompt,omitempty"`
	TopicSlug     *string            `json:"topic_slug,omitempty"`
	SessionMode   *CronSessionMode   `json:"session_mode,omitempty"`
	ReuseTaskID   *string            `json:"reuse_task_id,omitempty"`
	OverlapPolicy *CronOverlapPolicy `json:"overlap_policy,omitempty"`
	Enabled       *bool              `json:"enabled,omitempty"`
}
