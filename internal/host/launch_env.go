package host

import (
	"context"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

// launchEnv is a window's commands with the window's environment recorded on each session the
// window can cause a harness launch in, before the command runs, so the harness gets the
// window's PATH, keys and proxies rather than whatever the server started with (docs/server.md
// §8.5). Every Commands method that can launch a harness, now or at the session's next turn, is
// declared here; TestEveryLaunchingCommandRecordsTheEnv keeps the list complete.
type launchEnv struct {
	backend.Commands
	m   *manager.Manager
	env []string // nil: a window in the server's own process, whose env is the server's
}

func (e launchEnv) stamp(taskID string) {
	if len(e.env) > 0 && taskID != "" {
		e.m.SetLaunchEnv(taskID, e.env)
	}
}

// created records the env on a session a command just made. Creating doesn't launch: the
// window's first prompt does, and it records the env too.
func (e launchEnv) created(t core.Task, err error) (core.Task, error) {
	if err == nil {
		e.stamp(t.ID)
	}
	return t, err
}

func (e launchEnv) CreateTask(name string, harness core.Harness, cwd string) (core.Task, error) {
	return e.created(e.Commands.CreateTask(name, harness, cwd))
}

func (e launchEnv) CreateTaskWithOptions(name string, harness core.Harness, cwd, model, effort string) (core.Task, error) {
	return e.created(e.Commands.CreateTaskWithOptions(name, harness, cwd, model, effort))
}

func (e launchEnv) CreateFreshTask(taskID string) (core.Task, error) {
	return e.created(e.Commands.CreateFreshTask(taskID))
}

func (e launchEnv) CreateTaskFromParked(parkedID, name string, harness core.Harness, cwd, model, effort string) (core.Task, error) {
	return e.created(e.Commands.CreateTaskFromParked(parkedID, name, harness, cwd, model, effort))
}

func (e launchEnv) SpawnSession(req manager.SpawnRequest) (core.Task, error) {
	return e.created(e.Commands.SpawnSession(req))
}

func (e launchEnv) SpawnParallelInDir(parentTaskID, name string, harness core.Harness, customCwd, model, effort string) (core.Task, error) {
	return e.created(e.Commands.SpawnParallelInDir(parentTaskID, name, harness, customCwd, model, effort))
}

// SpawnSideSubagent starts its child's turn before returning, so the env goes on the parent
// first, where the child finds it.
func (e launchEnv) SpawnSideSubagent(parentTaskID string, harness core.Harness, prompt string, attachments []core.Attachment) (core.Task, error) {
	e.stamp(parentTaskID)
	return e.created(e.Commands.SpawnSideSubagent(parentTaskID, harness, prompt, attachments))
}

// ForkTask may start the fork's first turn before returning, so the env goes in with the request.
func (e launchEnv) ForkTask(ctx context.Context, req manager.ForkRequest) (manager.ForkResult, error) {
	if len(e.env) > 0 {
		req.LaunchEnv = e.env
	}
	return e.Commands.ForkTask(ctx, req)
}

func (e launchEnv) ImportSession(ctx context.Context, s discover.Session, customName string) (core.Task, error) {
	return e.created(e.Commands.ImportSession(ctx, s, customName))
}

func (e launchEnv) SendPrompt(taskID, text string) error {
	e.stamp(taskID)
	return e.Commands.SendPrompt(taskID, text)
}

func (e launchEnv) Supervise(taskID string, req core.SuperviseRequest) error {
	e.stamp(taskID) // its supervisor starts from the same environment
	return e.Commands.Supervise(taskID, req)
}

func (e launchEnv) SendPromptWithAttachments(taskID, text string, attachments []core.Attachment) error {
	e.stamp(taskID)
	return e.Commands.SendPromptWithAttachments(taskID, text, attachments)
}

func (e launchEnv) SendPromptNowWithAttachments(taskID, text string, attachments []core.Attachment) error {
	e.stamp(taskID)
	return e.Commands.SendPromptNowWithAttachments(taskID, text, attachments)
}

func (e launchEnv) SendPromptForceWithAttachments(taskID, text string, attachments []core.Attachment) error {
	e.stamp(taskID)
	return e.Commands.SendPromptForceWithAttachments(taskID, text, attachments)
}

func (e launchEnv) SendQueuedNow(taskID string) error {
	e.stamp(taskID)
	return e.Commands.SendQueuedNow(taskID)
}

func (e launchEnv) CompactTask(taskID, focus string) error {
	e.stamp(taskID)
	return e.Commands.CompactTask(taskID, focus)
}

// SendAgentMessage records the env on the session the message goes to, which it may start.
func (e launchEnv) SendAgentMessage(ctx context.Context, fromLabel, targetRef, message string, wait bool) (core.Task, string, error) {
	if len(e.env) > 0 {
		if t, err := e.m.ResolveTask(targetRef); err == nil {
			e.stamp(t.ID)
		}
	}
	return e.Commands.SendAgentMessage(ctx, fromLabel, targetRef, message, wait)
}

// CronRunNow starts a session's turn before returning, so the env goes in with the request. A run
// on schedule has no window: its new session starts from the server's environment.
func (e launchEnv) CronRunNow(id string) (core.CronRun, error) {
	if len(e.env) > 0 {
		return e.m.CronRunNowWithEnv(id, e.env)
	}
	return e.Commands.CronRunNow(id)
}

// The settings below relaunch the harness at the session's next turn.

func (e launchEnv) SetTaskModelEffort(taskID, model, effort string) error {
	e.stamp(taskID)
	return e.Commands.SetTaskModelEffort(taskID, model, effort)
}

func (e launchEnv) SetPermissionMode(taskID string, mode core.PermissionMode) error {
	e.stamp(taskID)
	return e.Commands.SetPermissionMode(taskID, mode)
}

func (e launchEnv) TogglePermissionMode(taskID string) (core.PermissionMode, error) {
	e.stamp(taskID)
	return e.Commands.TogglePermissionMode(taskID)
}

func (e launchEnv) LoadParkedIntoTask(taskID, parkedID string) (core.ParkedItem, error) {
	e.stamp(taskID)
	return e.Commands.LoadParkedIntoTask(taskID, parkedID)
}

func (e launchEnv) MoveQueuedPromptToSubagent(selection backend.QueueSelection) (backend.SideSession, error) {
	e.stamp(selection.TaskID)
	child, err := e.Commands.MoveQueuedPromptToSubagent(selection)
	if err == nil {
		e.stamp(child.ID)
	}
	return child, err
}
