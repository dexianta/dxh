package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
)

// CronHistoryResponse is returned by /cron/runs.
type CronHistoryResponse struct {
	Job  core.CronJob   `json:"job"`
	Runs []core.CronRun `json:"runs"`
}

// cronRequest is the body of the requests about a job. Job is its ID or name.
type cronRequest struct {
	Job     string `json:"job"`
	Project string `json:"project"`
	core.CronJobInput
}

// cronJobRef finds a job by ID, or by name: in the caller's project first, then anywhere.
func (s *Server) cronJobRef(ref, project string) (core.CronJob, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return core.CronJob{}, fmt.Errorf("a scheduled job's ID or name is required")
	}
	if job, ok := s.mgr.CronGet(ref); ok {
		return job, nil
	}
	var here, all []core.CronJob
	for _, job := range s.mgr.CronList("") {
		if strings.EqualFold(job.Name, ref) {
			all = append(all, job)
			if job.ProjectRoot == project {
				here = append(here, job)
			}
		}
	}
	found := here
	if len(found) == 0 {
		found = all
	}
	switch len(found) {
	case 0:
		return core.CronJob{}, fmt.Errorf("scheduled job %q not found", ref)
	case 1:
		return found[0], nil
	}
	ids := make([]string, len(found))
	for i, job := range found {
		ids[i] = job.ID
	}
	return core.CronJob{}, fmt.Errorf("scheduled job %q is ambiguous; use one of the IDs: %s", ref, strings.Join(ids, ", "))
}

// cronChange reads a request that changes scheduled jobs. dir is the directory it is about.
func (s *Server) cronChange(w http.ResponseWriter, r *http.Request) (req cronRequest, dir string, caller core.Task, ok bool) {
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		hqError(w, http.StatusBadRequest, err.Error())
		return req, "", caller, false
	}
	if dir, caller, ok = s.requestDir(w, r, req.Project); !ok {
		return req, "", caller, false
	}
	// A job outlives the session that made it and runs as the host's own, so work a peer forked
	// here must not leave any behind.
	if caller.ForkedFrom != nil && caller.ForkedFrom.SourcePeerID != "" {
		hqError(w, http.StatusForbidden, "a peer's session can't change this host's scheduled jobs")
		return req, "", caller, false
	}
	if caller.PermissionMode == core.PermAsk {
		// As with the sessions it spawns: what it schedules asks too.
		ask := core.PermAsk
		req.Permission = &ask
	}
	return req, dir, caller, true
}

// cronJobChange is cronChange for a request about an existing job.
func (s *Server) cronJobChange(w http.ResponseWriter, r *http.Request) (cronRequest, core.CronJob, bool) {
	req, dir, _, ok := s.cronChange(w, r)
	if !ok {
		return req, core.CronJob{}, false
	}
	job, err := s.cronJobRef(req.Job, hq.ProjectRoot(dir))
	if err != nil {
		hqError(w, http.StatusNotFound, err.Error())
		return req, job, false
	}
	return req, job, true
}

func cronReply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		hqError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleCronList(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.hqProject(w, r, "")
	if !ok {
		return
	}
	if all, _ := strconv.ParseBool(r.URL.Query().Get("all")); all {
		project = ""
	}
	jobs := s.mgr.CronList(project)
	if jobs == nil {
		jobs = []core.CronJob{}
	}
	writeJSON(w, http.StatusOK, jobs)
}

func (s *Server) handleCronRuns(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.hqProject(w, r, "")
	if !ok {
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var err error
		if limit, err = strconv.Atoi(raw); err != nil || limit < 0 {
			hqError(w, http.StatusBadRequest, "limit must be a nonnegative integer")
			return
		}
	}
	job, err := s.cronJobRef(r.URL.Query().Get("job"), project)
	if err != nil {
		hqError(w, http.StatusNotFound, err.Error())
		return
	}
	runs := s.mgr.CronRuns(job.ID, limit)
	if runs == nil {
		runs = []core.CronRun{}
	}
	writeJSON(w, http.StatusOK, CronHistoryResponse{Job: job, Runs: runs})
}

func (s *Server) handleCronCreate(w http.ResponseWriter, r *http.Request) {
	req, dir, caller, ok := s.cronChange(w, r)
	if !ok {
		return
	}
	if req.ProjectRoot == nil && req.Project != "" {
		req.ProjectRoot = &dir
	}
	if req.Cwd == nil && req.ProjectRoot == nil {
		req.Cwd = &dir
	}
	if req.Harness == nil && caller.ID != "" {
		req.Harness = &caller.ActiveHarness
	}
	job, err := s.mgr.CronCreate(req.CronJobInput)
	cronReply(w, job, err)
}

func (s *Server) handleCronUpdate(w http.ResponseWriter, r *http.Request) {
	if req, job, ok := s.cronJobChange(w, r); ok {
		job, err := s.mgr.CronUpdate(job.ID, req.CronJobInput)
		cronReply(w, job, err)
	}
}

// handleCronToggle turns a job on or off, or the other way when the request doesn't say.
func (s *Server) handleCronToggle(w http.ResponseWriter, r *http.Request) {
	if req, job, ok := s.cronJobChange(w, r); ok {
		on := !job.Enabled
		if req.Enabled != nil {
			on = *req.Enabled
		}
		job, err := s.mgr.CronSetEnabled(job.ID, on)
		cronReply(w, job, err)
	}
}

func (s *Server) handleCronRun(w http.ResponseWriter, r *http.Request) {
	if _, job, ok := s.cronJobChange(w, r); ok {
		run, err := s.mgr.CronRunNow(job.ID)
		cronReply(w, run, err)
	}
}

func (s *Server) handleCronDelete(w http.ResponseWriter, r *http.Request) {
	if _, job, ok := s.cronJobChange(w, r); ok {
		cronReply(w, job, s.mgr.CronDelete(job.ID))
	}
}

// CronList returns the scheduled jobs of a project ("": the current directory's), or all.
func (c *Client) CronList(ctx context.Context, project string, all bool) ([]core.CronJob, error) {
	var out []core.CronJob
	q := url.Values{"project": {project}, "all": {strconv.FormatBool(all)}}
	err := c.requestJSON(ctx, http.MethodGet, "/cron/jobs?"+q.Encode(), nil, &out)
	return out, err
}

// CronHistory returns the latest runs of a job, by ID or name. A limit of 0 returns all.
func (c *Client) CronHistory(ctx context.Context, job string, limit int) (CronHistoryResponse, error) {
	var out CronHistoryResponse
	q := url.Values{"job": {job}, "limit": {strconv.Itoa(limit)}}
	err := c.requestJSON(ctx, http.MethodGet, "/cron/runs?"+q.Encode(), nil, &out)
	return out, err
}

// CronAdd creates a scheduled job, in the current directory unless input says otherwise.
func (c *Client) CronAdd(ctx context.Context, input core.CronJobInput) (core.CronJob, error) {
	var out core.CronJob
	err := c.postJSON(ctx, "/cron/jobs", input, &out)
	return out, err
}

// CronUpdate changes the fields of a job that input sets.
func (c *Client) CronUpdate(ctx context.Context, job string, input core.CronJobInput) (core.CronJob, error) {
	var out core.CronJob
	err := c.postJSON(ctx, "/cron/update", cronRequest{Job: job, CronJobInput: input}, &out)
	return out, err
}

// CronSetEnabled turns a job on or off.
func (c *Client) CronSetEnabled(ctx context.Context, job string, enabled bool) (core.CronJob, error) {
	var out core.CronJob
	err := c.postJSON(ctx, "/cron/toggle", cronRequest{Job: job, CronJobInput: core.CronJobInput{Enabled: &enabled}}, &out)
	return out, err
}

// CronRun starts a run of a job now, without waiting for it to end.
func (c *Client) CronRun(ctx context.Context, job string) (core.CronRun, error) {
	var out core.CronRun
	err := c.postJSON(ctx, "/cron/run", cronRequest{Job: job}, &out)
	return out, err
}

// CronDelete deletes a job and its history, and returns it as it was.
func (c *Client) CronDelete(ctx context.Context, job string) (core.CronJob, error) {
	var out core.CronJob
	err := c.postJSON(ctx, "/cron/delete", cronRequest{Job: job}, &out)
	return out, err
}

func cronMCPTools() []map[string]any {
	prop := func(kind, description string) map[string]any {
		return map[string]any{"type": kind, "description": description}
	}
	enum := func(description string, values ...string) map[string]any {
		return map[string]any{"type": "string", "enum": values, "description": description}
	}
	tool := func(name, description string, properties map[string]any, required ...string) map[string]any {
		schema := map[string]any{"type": "object", "properties": properties}
		if len(required) > 0 {
			schema["required"] = required
		}
		return map[string]any{"name": name, "description": description, "inputSchema": schema}
	}
	project := prop("string", "Project directory. Defaults to the calling session's project or the current directory.")
	job := prop("string", "Scheduled job ID or name")
	settings := func(more map[string]any) map[string]any {
		out := map[string]any{
			"project":        project,
			"name":           prop("string", "Short name; also names the sessions it starts"),
			"schedule":       prop("string", "5-field cron (\"0 9 * * 1-5\"), a macro (@daily), an interval (\"every 30m\") or one time (\"2026-01-31 09:00\" or RFC 3339)"),
			"timezone":       prop("string", "IANA timezone such as Europe/Berlin. Defaults to the machine's."),
			"one_shot":       prop("boolean", "Run a recurring schedule only once, at its next time"),
			"prompt":         prop("string", "What to ask the agent on each run. Include full task specifics (with reuse, the default, context carries over across runs; with fresh, each run starts cold)."),
			"harness":        enum("Defaults to the calling session's", "agy", "codex", "claude"),
			"model":          prop("string", "Model override"),
			"effort":         prop("string", "Reasoning effort override"),
			"permission":     enum("Permission mode. ask waits for the user to answer. A session in ask mode can only schedule ask.", "auto", "ask"),
			"cwd":            prop("string", "Working directory. Defaults to the calling session's."),
			"topic_slug":     prop("string", "Project topic to link each session to"),
			"session_mode":   enum("reuse keeps one session across runs so context carries over (default); fresh starts a new session each run", "reuse", "fresh"),
			"reuse_task_id":  prop("string", "Existing session ID to reuse"),
			"overlap_policy": enum("What to do when the previous run is still going (default skip)", "skip", "queue"),
			"enabled":        prop("boolean", "Whether the schedule is on"),
		}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	return []map[string]any{
		tool("dxh_cron_list", "List scheduled jobs with their next run and how the last one went.", map[string]any{
			"project": project, "all": prop("boolean", "List every project's jobs"),
		}),
		tool("dxh_cron_add", "Schedule a prompt to run in a session, on a cron schedule, at an interval or once. Only when the user asks for it.", settings(nil), "schedule", "prompt"),
		tool("dxh_cron_update", "Change the given fields of a scheduled job.", settings(map[string]any{"job": job}), "job"),
		tool("dxh_cron_toggle", "Turn a scheduled job on or off.", map[string]any{
			"job": job, "enabled": prop("boolean", "On or off. Omit to switch to the other."),
		}, "job"),
		tool("dxh_cron_run", "Run a scheduled job now. Returns once it has started; dxh_cron_history shows how it went.", map[string]any{"job": job}, "job"),
		tool("dxh_cron_delete", "Delete a scheduled job and its history.", map[string]any{"job": job}, "job"),
		tool("dxh_cron_history", "List a scheduled job's latest runs.", map[string]any{
			"job": job, "limit": prop("integer", "Maximum runs (default 20, 0 for all kept)"),
		}, "job"),
	}
}
