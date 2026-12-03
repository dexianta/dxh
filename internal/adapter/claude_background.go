package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// claudeBgTask is one entry from Claude's `background_tasks_changed` system event.
type claudeBgTask struct {
	TaskID       string `json:"task_id"`
	TaskType     string `json:"task_type"` // local_bash | local_agent | ...
	Description  string `json:"description"`
	SubagentType string `json:"subagent_type"`
}

// claudeFgSubagent is a foreground Agent/Task tool call whose subagent is streaming
// messages tagged with parent_tool_use_id.
type claudeFgSubagent struct {
	role, typ  string
	background bool // Agent input had run_in_background: tracked via the task list, never as foreground
	started    time.Time
}

// claudeBackground tracks Claude Code's background shells & subagents so the main
// timeline only shows the parent thread while dxh's dock shows what runs behind it.
//
// Claude Code reports background work via system events:
//
//	task_started            {task_id, tool_use_id, task_type, description, is_backgrounded}
//	task_progress           {task_id, tool_use_id, last_tool_name, ...}
//	background_tasks_changed {tasks:[{task_id, task_type, description, subagent_type}]}  (authoritative list)
//	task_notification       {task_id, status, output_file, ...}                          (completion)
//
// and streams subagent messages (foreground or background) with parent_tool_use_id set to
// the tool_use that (re)started them: an Agent call, or a SendMessage that resumed an
// existing agent. Only the task list decides what is "running" in the background; a
// foreground entry exists only for an Agent call seen in the current turn.
type claudeBackground struct {
	mu          sync.Mutex
	tasks       []claudeBgTask               // current background_tasks_changed list
	toolToTask  map[string]string            // spawning tool_use_id -> task_id
	outputs     map[string]string            // task_id -> output file (bash log)
	agentTools  map[string]claudeFgSubagent  // Agent/Task tool_use_id -> role/type (from main-thread input)
	fg          map[string]*claudeFgSubagent // live foreground subagents keyed by parent tool_use_id
	activity    map[string]string            // task_id or parent tool_use_id -> latest subagent activity
	updated     map[string]time.Time
	transcript  string // main session transcript path (for subagent transcript lookup)
	transcriptS string // session ID the transcript path was resolved for
}

func newClaudeBackground() *claudeBackground {
	return &claudeBackground{
		toolToTask: make(map[string]string),
		outputs:    make(map[string]string),
		agentTools: make(map[string]claudeFgSubagent),
		fg:         make(map[string]*claudeFgSubagent),
		activity:   make(map[string]string),
		updated:    make(map[string]time.Time),
	}
}

func isClaudeAgentTool(name string) bool {
	return name == "Agent" || name == "Task"
}

// noteMainToolUse records the description/type of a main-thread Agent tool call so its
// subagent can be labeled once it starts streaming.
func (b *claudeBackground) noteMainToolUse(id, name string, input json.RawMessage) {
	if id == "" || !isClaudeAgentTool(name) {
		return
	}
	var in struct {
		Description     string `json:"description"`
		SubagentType    string `json:"subagent_type"`
		RunInBackground bool   `json:"run_in_background"`
	}
	_ = json.Unmarshal(input, &in)
	b.mu.Lock()
	b.agentTools[id] = claudeFgSubagent{
		role:       strings.TrimSpace(in.Description),
		typ:        strings.TrimSpace(in.SubagentType),
		background: in.RunInBackground,
	}
	b.mu.Unlock()
}

// noteMainToolResult handles a main-thread tool_result: it captures background shell
// output paths and retires a finished foreground subagent. Returns true if the
// background snapshot changed.
func (b *claudeBackground) noteMainToolResult(toolUseID string, content json.RawMessage) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	changed := false
	if b.toolToTask[toolUseID] == "" {
		// Agent launches report "agentId: X"; SendMessage resumes report "resumedAgentId":"X".
		// The agent ID is its task ID, so later subagent messages tagged with this tool_use
		// id can be attributed to the right background task.
		if id := parseClaudeAgentID(claudeToolResultText(content)); id != "" {
			b.toolToTask[toolUseID] = id
		}
	}
	if taskID := b.toolToTask[toolUseID]; taskID != "" {
		if out := parseClaudeOutputPath(content); out != "" && b.outputs[taskID] != out {
			b.outputs[taskID] = out
			changed = true
		}
	}
	if _, ok := b.fg[toolUseID]; ok {
		delete(b.fg, toolUseID)
		delete(b.activity, toolUseID)
		delete(b.updated, toolUseID)
		changed = true
	}
	return changed
}

// noteTaskStarted links a background task to the tool_use that spawned it.
func (b *claudeBackground) noteTaskStarted(taskID, toolUseID string) {
	if taskID == "" || toolUseID == "" {
		return
	}
	b.mu.Lock()
	b.toolToTask[toolUseID] = taskID
	// A backgrounded Agent call is tracked as a background task, not a foreground subagent.
	delete(b.fg, toolUseID)
	b.mu.Unlock()
}

// noteTaskProgress links a task to its tool_use (task_progress carries both, including for
// agents resumed via SendMessage) and seeds activity from last_tool_name. Returns true if
// the background snapshot changed.
func (b *claudeBackground) noteTaskProgress(taskID, toolUseID, lastTool string, now time.Time) bool {
	if taskID == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if toolUseID != "" {
		b.toolToTask[toolUseID] = taskID
		delete(b.fg, toolUseID)
	}
	if lastTool == "" {
		return false
	}
	act := lastTool
	if lastTool == "SubagentHandback" {
		act = "reporting back…"
	}
	if b.activity[taskID] != "" && lastTool != "SubagentHandback" {
		// Message-derived activity (tool + argument) is richer than the bare tool name.
		return false
	}
	if b.activity[taskID] == act {
		return false
	}
	b.activity[taskID] = act
	b.updated[taskID] = now
	return true
}

// clearForeground drops foreground subagents: they can't outlive the turn that spawned
// them (the Agent call blocks it). Returns true if anything was removed.
func (b *claudeBackground) clearForeground() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.fg) == 0 {
		return false
	}
	for id := range b.fg {
		delete(b.activity, id)
		delete(b.updated, id)
	}
	b.fg = make(map[string]*claudeFgSubagent)
	return true
}

// setTasks replaces the authoritative background list; returns true if it changed.
func (b *claudeBackground) setTasks(tasks []claudeBgTask) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	same := len(tasks) == len(b.tasks)
	if same {
		for i := range tasks {
			if tasks[i] != b.tasks[i] {
				same = false
				break
			}
		}
	}
	live := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		live[t.TaskID] = true
	}
	finished := make(map[string]bool)
	for _, t := range b.tasks {
		if !live[t.TaskID] {
			finished[t.TaskID] = true
		}
	}
	b.tasks = append([]claudeBgTask(nil), tasks...)
	// Forget bookkeeping for tasks that left the list so long sessions don't grow unbounded
	// (tasks whose task_started arrived before they were listed are kept).
	for tool, id := range b.toolToTask {
		if finished[id] {
			delete(b.toolToTask, tool)
			delete(b.outputs, id)
			delete(b.activity, id)
			delete(b.updated, id)
		}
	}
	return !same
}

// noteSubagentMessage records activity from a message tagged with parent_tool_use_id.
// handback marks the subagent's final SubagentHandback call; inTurn reports whether the
// main thread is mid-turn. Messages that can't be attributed to a listed background task
// or a foreground Agent call of the current turn are ignored rather than shown as phantom
// subagents. Returns true if the background snapshot changed.
func (b *claudeBackground) noteSubagentMessage(parentID, activity string, handback, inTurn bool, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := parentID
	if taskID := b.toolToTask[parentID]; taskID != "" {
		key = taskID
		if handback {
			activity = "reporting back…"
		}
	} else if _, ok := b.fg[parentID]; ok {
		if handback {
			delete(b.fg, parentID)
			delete(b.activity, parentID)
			delete(b.updated, parentID)
			return true
		}
	} else {
		meta, known := b.agentTools[parentID]
		if !known || meta.background || !inTurn || handback {
			return false
		}
		b.fg[parentID] = &claudeFgSubagent{role: meta.role, typ: meta.typ, started: now}
		if activity == "" {
			activity = "working…"
		}
	}
	if activity == "" || b.activity[key] == activity {
		return false
	}
	b.activity[key] = activity
	b.updated[key] = now
	return true
}

func (b *claudeBackground) hasWork() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.tasks) > 0 || len(b.fg) > 0
}

// snapshot builds the BgTasks/Subagents lists for EventBackground.
func (b *claudeBackground) snapshot(sessionID string) ([]core.BgTaskInfo, []core.SubagentInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var bgs []core.BgTaskInfo
	var subs []core.SubagentInfo
	for _, t := range b.tasks {
		desc := strings.TrimSpace(t.Description)
		if t.TaskType == "local_agent" {
			role := desc
			if role == "" {
				role = "subagent"
			}
			act := b.activity[t.TaskID]
			if act == "" {
				act = "working…"
			}
			subs = append(subs, core.SubagentInfo{
				ID:         t.TaskID,
				Role:       role,
				Type:       t.SubagentType,
				Status:     "running",
				Activity:   act,
				Transcript: b.subagentTranscriptLocked(sessionID, t.TaskID),
				UpdatedAt:  b.updated[t.TaskID],
			})
			continue
		}
		cmd := desc
		if cmd == "" {
			cmd = t.TaskType
		}
		bgs = append(bgs, core.BgTaskInfo{
			ID:      t.TaskID,
			Command: cmd,
			Summary: desc,
			LogPath: b.outputs[t.TaskID],
		})
	}
	fgIDs := make([]string, 0, len(b.fg))
	for id := range b.fg {
		fgIDs = append(fgIDs, id)
	}
	sort.Slice(fgIDs, func(i, j int) bool { return b.fg[fgIDs[i]].started.Before(b.fg[fgIDs[j]].started) })
	for _, id := range fgIDs {
		f := b.fg[id]
		role := f.role
		if role == "" {
			role = "subagent"
		}
		act := b.activity[id]
		if act == "" {
			act = "working…"
		}
		subs = append(subs, core.SubagentInfo{
			ID:        id,
			Role:      role,
			Type:      f.typ,
			Status:    "running",
			Activity:  act,
			UpdatedAt: b.updated[id],
		})
	}
	return bgs, subs
}

// subagentTranscriptLocked resolves <session>/subagents/agent-<taskID>.jsonl next to the
// main Claude transcript ("" if not found).
func (b *claudeBackground) subagentTranscriptLocked(sessionID, taskID string) string {
	if sessionID == "" || taskID == "" {
		return ""
	}
	if b.transcriptS != sessionID || b.transcript == "" {
		b.transcript = discover.LocateTranscript(core.HarnessClaude, sessionID)
		b.transcriptS = sessionID
	}
	if b.transcript == "" {
		return ""
	}
	p := filepath.Join(strings.TrimSuffix(b.transcript, ".jsonl"), "subagents", "agent-"+taskID+".jsonl")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// parseClaudeOutputPath extracts "Output is being written to: <path>" from a tool_result
// content (string or content-block array).
func parseClaudeOutputPath(content json.RawMessage) string {
	text := claudeToolResultText(content)
	_, rest, ok := strings.Cut(text, "Output is being written to:")
	if !ok {
		return ""
	}
	rest = strings.TrimSpace(rest)
	if nl := strings.IndexAny(rest, "\r\n"); nl >= 0 {
		rest = rest[:nl]
	}
	return strings.TrimRight(strings.TrimSpace(rest), ".")
}

// parseClaudeAgentID extracts the agent (task) ID from an Agent launch result
// ("agentId: a95daaf00de1ce7f7") or a SendMessage resume result ("resumedAgentId":"...").
func parseClaudeAgentID(text string) string {
	for _, marker := range []string{`"resumedAgentId":"`, "agentId: "} {
		_, rest, ok := strings.Cut(text, marker)
		if !ok {
			continue
		}
		end := 0
		for end < len(rest) && ((rest[end] >= 'a' && rest[end] <= 'z') || (rest[end] >= '0' && rest[end] <= '9')) {
			end++
		}
		if end >= 6 {
			return rest[:end]
		}
	}
	return ""
}

// claudeToolActivity renders a subagent tool call as a short "Tool arg" label.
func claudeToolActivity(name string, input json.RawMessage) string {
	if name == "SubagentHandback" {
		return "reporting back…"
	}
	var in map[string]any
	if json.Unmarshal(input, &in) == nil {
		for _, k := range []string{"command", "file_path", "pattern", "path", "url", "query", "description"} {
			if v, ok := in[k].(string); ok && strings.TrimSpace(v) != "" {
				arg := strings.SplitN(strings.TrimSpace(v), "\n", 2)[0]
				return name + " " + truncateRunes(arg, 60)
			}
		}
	}
	return name
}

func claudeToolResultText(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	var b strings.Builder
	for _, blk := range blocks {
		if blk.Text != "" {
			b.WriteString(blk.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
