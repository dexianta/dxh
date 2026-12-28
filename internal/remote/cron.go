package remote

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/cron"
)

func cronJobView(job core.CronJob) CronJobView {
	return CronJobView{CronJob: job, ScheduleDesc: cron.Describe(job.Schedule)}
}

func (a *Agent) cronJobs() []CronJobView {
	jobs := a.mgr.CronList("")
	views := make([]CronJobView, len(jobs))
	for i, job := range jobs {
		views[i] = cronJobView(job)
	}
	return views
}

// The manager emits UpdateCron for remote mutations, local edits, and run transitions.
func (a *Agent) broadcastCron() {
	a.connMu.Lock()
	clients := slices.Collect(maps.Keys(a.clientTasks))
	a.connMu.Unlock()
	if len(clients) == 0 {
		return
	}
	update := ClientEnvelope{Type: "cron_update", CronJobs: a.cronJobs()}
	for _, id := range clients {
		a.sendToClient(id, update)
	}
}

func (a *Agent) cronAction(msg ClientEnvelope, raw json.RawMessage) (ClientEnvelope, error) {
	out := ClientEnvelope{Type: "action_result", ReqID: msg.ReqID, Action: msg.Type, JobID: msg.JobID}
	if msg.Type == "cron_draft" {
		draft := cron.ParseNatural(msg.Text)
		out.CronDraft = &draft
		return out, nil
	}
	if msg.Type != "cron_create" && msg.Type != "cron_list" && strings.TrimSpace(msg.JobID) == "" {
		return out, errors.New("job_id is required")
	}
	var job core.CronJob
	var err error
	switch msg.Type {
	case "cron_list":
		out.CronJobs = a.cronJobs()
		return out, nil
	case "cron_runs":
		out.CronRuns = a.mgr.CronRuns(msg.JobID, msg.Limit)
		return out, nil
	case "cron_run_now":
		run, err := a.mgr.CronRunNow(msg.JobID)
		if run.ID != "" {
			out.CronRun = &run
		}
		return out, err
	case "cron_delete":
		return out, a.mgr.CronDelete(msg.JobID)
	case "cron_set_enabled":
		if msg.Enabled == nil {
			return out, errors.New("enabled is required")
		}
		job, err = a.mgr.CronSetEnabled(msg.JobID, *msg.Enabled)
	case "cron_create", "cron_update":
		// Read the flat input from the original frame. Empty strings and false
		// are explicit edits, unlike absent fields on ClientEnvelope.
		var input core.CronJobInput
		if err := json.Unmarshal(raw, &input); err != nil {
			return out, errors.New("invalid scheduled job input")
		}
		if a.isWorkMode() {
			if msg.Type == "cron_create" && (input.Harness == nil || strings.TrimSpace(string(*input.Harness)) == "") {
				h := core.HarnessWork
				input.Harness = &h
			} else if input.Harness != nil && core.Harness(strings.ToLower(strings.TrimSpace(string(*input.Harness)))) != core.HarnessWork {
				return out, errors.New("scheduled jobs in DXH Work mode must use the built-in work assistant")
			}
			if a.cfg.WorkProjectsRoot != "" {
				if input.Cwd != nil || input.ProjectRoot != nil || msg.Type == "cron_create" {
					rawCwd := ""
					if input.Cwd != nil && strings.TrimSpace(*input.Cwd) != "" {
						rawCwd = *input.Cwd
					} else if input.ProjectRoot != nil && strings.TrimSpace(*input.ProjectRoot) != "" {
						rawCwd = *input.ProjectRoot
					}
					cwd, _, err := a.resolveWorkProjectCwd(rawCwd, false)
					if err != nil {
						return out, err
					}
					input.Cwd = &cwd
					input.ProjectRoot = &cwd
				}
			}
		}
		if msg.Type == "cron_create" {
			job, err = a.mgr.CronCreate(input)
		} else {
			job, err = a.mgr.CronUpdate(msg.JobID, input)
		}
	}
	if err == nil {
		view := cronJobView(job)
		out.CronJob, out.JobID = &view, job.ID
	}
	return out, err
}
