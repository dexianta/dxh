package discover

import (
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

const (
	// Active LLM wait cutoff (covers slow xhigh reasoning / compaction steps without
	// falsely bouncing a session into YOUR TURN while waiting for a model response).
	llmWaitStaleAfter = 8 * time.Minute

	// Active tool execution cutoff (covers long test suites / builds in a single tool call).
	toolExecStaleAfter = 15 * time.Minute

	// Non-daemon background shell task cutoff (e.g. run_command backgrounded past WaitMsBeforeAsync).
	bgTaskStaleAfter = 20 * time.Minute

	// Upper bound for explicit scheduled timers (e.g. "Timer: 1h, ...").
	maxTimerStaleAfter = 4 * time.Hour
)

// ProbeTranscriptActivity inspects the tail of a native transcript file to determine whether
// an external harness process is currently mid-turn (waiting on LLM, executing a tool, or
// awaiting a non-daemon background task), returning (active, shortActivitySummary).
func ProbeTranscriptActivity(h core.Harness, path string) (bool, string) {
	if path == "" {
		return false, ""
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return false, ""
	}
	age := time.Since(info.ModTime())
	// Quick bailout: non-agy sessions untouched >20m cannot be active; agy may hold an
	// explicit long timer (up to maxTimerStaleAfter) so allow tail inspection up to 4h.
	maxAge := bgTaskStaleAfter
	if h == core.HarnessAgy {
		maxAge = maxTimerStaleAfter
	}
	if age > maxAge {
		return false, ""
	}

	switch h {
	case core.HarnessAgy:
		return probeAgyTranscriptActivity(path, age)
	case core.HarnessClaude:
		return probeClaudeTranscriptActivity(path, age)
	case core.HarnessCodex:
		return probeCodexTranscriptActivity(path, age)
	default:
		if age < 30*time.Second {
			return true, "External · working…"
		}
		return false, ""
	}
}

type agyActivityRow struct {
	Type      string `json:"type"`
	Status    string `json:"status"`
	Content   string `json:"content"`
	ToolCalls []struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"tool_calls"`
}

func probeAgyTranscriptActivity(path string, age time.Duration) (bool, string) {
	lines := readTailLines(path, 512*1024, 256)
	if len(lines) == 0 {
		if age < 15*time.Second {
			return true, "External · active"
		}
		return false, ""
	}

	rows := make([]agyActivityRow, 0, len(lines))
	for _, ln := range lines {
		var r agyActivityRow
		if json.Unmarshal(ln, &r) == nil && r.Type != "" {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		if age < 15*time.Second {
			return true, "External · active"
		}
		return false, ""
	}

	last := rows[len(rows)-1]
	lastStatus := strings.ToUpper(strings.TrimSpace(last.Status))

	// 1. Terminal error / cancellation rows should not keep the session stuck in WORKING.
	if (lastStatus == "ERROR" || lastStatus == "CANCELLED" || lastStatus == "CANCELED") && age > 10*time.Second {
		// Still check if a non-daemon background task was started earlier and is running.
		if ok, note := detectAgyPendingBgTask(rows, age); ok {
			return true, note
		}
		return false, ""
	}

	// 2. Final completed planner response with no tool calls:
	//    normally idle, UNLESS a non-daemon background command (e.g. run_command task-123)
	//    is still running and will wake this session when it finishes.
	if last.Type == "PLANNER_RESPONSE" && lastStatus == "DONE" && len(last.ToolCalls) == 0 && strings.TrimSpace(last.Content) != "" {
		if ok, note := detectAgyPendingBgTask(rows, age); ok {
			return true, note
		}
		return false, ""
	}

	// 3. Planner response with tool calls -> tool(s) currently executing.
	if last.Type == "PLANNER_RESPONSE" && len(last.ToolCalls) > 0 {
		if age > toolExecStaleAfter {
			return false, ""
		}
		toolName := last.ToolCalls[len(last.ToolCalls)-1].Name
		if toolName == "" {
			toolName = "working…"
		}
		return true, "External · " + toolName
	}

	// 4. Mid-stream / empty planner response (e.g. status RUNNING or content not flushed yet).
	if last.Type == "PLANNER_RESPONSE" {
		if lastStatus != "" && lastStatus != "DONE" {
			if age <= llmWaitStaleAfter {
				return true, "External · thinking…"
			}
			return false, ""
		}
		if strings.TrimSpace(last.Content) == "" && age <= 2*time.Minute {
			return true, "External · thinking…"
		}
		return false, ""
	}

	// 5. Tool explicitly running (e.g. GENERIC with status RUNNING).
	if lastStatus != "" && lastStatus != "DONE" {
		if age > toolExecStaleAfter {
			return false, ""
		}
		if _, desc, _, ok := parseAgyBgTaskStart(last.Content); ok && desc != "" {
			return true, "Bg · " + compactOneLine(desc, 48)
		}
		return true, "External · working…"
	}

	// 6. USER_INPUT, SYSTEM_MESSAGE (tool/task/subagent wakeups), CHECKPOINT (compaction),
	//    or GENERIC (completed tool output) at the tail means agy is actively waiting on
	//    the LLM to produce the next PLANNER_RESPONSE.
	switch last.Type {
	case "USER_INPUT", "SYSTEM_MESSAGE", "CHECKPOINT", "GENERIC":
		if age > llmWaitStaleAfter {
			return false, ""
		}
		return true, "External · thinking…"
	}

	return false, ""
}

type agyPendingBgTask struct {
	id          string
	desc        string
	fullCommand string
	summary     string
	logPath     string
	order       int
}

// DiscoverAgyBgTasks inspects the tail of an agy transcript.jsonl and returns any
// non-daemon background shell commands ("Tool is running as a background task with task id: ...")
// that have not yet finished or been killed.
func DiscoverAgyBgTasks(path string) []core.BgTaskInfo {
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return nil
	}
	age := time.Since(info.ModTime())
	if age > maxTimerStaleAfter {
		return nil
	}
	lines := readTailLines(path, 512*1024, 256)
	if len(lines) == 0 {
		return nil
	}
	rows := make([]agyActivityRow, 0, len(lines))
	for _, ln := range lines {
		var r agyActivityRow
		if json.Unmarshal(ln, &r) == nil && r.Type != "" {
			rows = append(rows, r)
		}
	}
	return extractAgyPendingBgTasks(rows, info.ModTime(), age)
}

// detectAgyPendingBgTask inspects recent transcript rows for non-daemon backgrounded
// run_command tasks ("Tool is running as a background task with task id: ...") that have
// not yet reported completion or been killed via manage_task.
func detectAgyPendingBgTask(rows []agyActivityRow, transcriptAge time.Duration) (bool, string) {
	tasks := extractAgyPendingBgTasks(rows, time.Now().Add(-transcriptAge), transcriptAge)
	if len(tasks) == 0 {
		return false, ""
	}
	latest := tasks[len(tasks)-1]
	label := strings.TrimSpace(latest.Command)
	if label == "" {
		label = latest.ID
		if slash := strings.LastIndexByte(label, '/'); slash >= 0 {
			label = label[slash+1:]
		}
	}
	return true, "Bg · " + compactOneLine(label, 48)
}

func extractAgyPendingBgTasks(rows []agyActivityRow, transcriptMod time.Time, transcriptAge time.Duration) []core.BgTaskInfo {
	type runCmdMeta struct {
		fullCmd string
		summary string
	}
	daemonCmds := make(map[string]bool)
	cmdByFirstLine := make(map[string]runCmdMeta)
	pending := make(map[string]*agyPendingBgTask)
	seq := 0

	for _, r := range rows {
		switch r.Type {
		case "PLANNER_RESPONSE":
			for _, tc := range r.ToolCalls {
				switch tc.Name {
				case "run_command":
					cmd, summary, isDaemon := parseRunCommandArgs(tc.Args)
					if cmd != "" {
						firstLine := strings.TrimSpace(strings.SplitN(cmd, "\n", 2)[0])
						if isDaemon {
							daemonCmds[cmd] = true
							if firstLine != "" {
								daemonCmds[firstLine] = true
							}
						} else {
							meta := runCmdMeta{fullCmd: cmd, summary: summary}
							cmdByFirstLine[cmd] = meta
							if firstLine != "" {
								cmdByFirstLine[firstLine] = meta
							}
						}
					}
				case "manage_task":
					if action, taskID := parseManageTaskArgs(tc.Args); action == "kill" && taskID != "" {
						delete(pending, taskID)
						for id := range pending {
							if strings.HasSuffix(id, "/"+taskID) || strings.HasSuffix(taskID, "/"+id) {
								delete(pending, id)
							}
						}
					}
				}
			}

		case "GENERIC", "SYSTEM_MESSAGE":
			low := strings.ToLower(r.Content)
			// Server restart or manage_task list reporting zero tasks stops/clears pending tasks.
			// Ignore code-inspection tool outputs (read_file / grep / run_command output) that merely quote these strings.
			isCodeOutput := strings.Contains(r.Content, "Showing lines ") || strings.Contains(r.Content, "Command output:")
			if !isCodeOutput && (strings.Contains(low, "background tasks have been stopped") ||
				strings.Contains(low, "no running background tasks") ||
				strings.Contains(low, "no active background tasks") ||
				strings.Contains(low, "no running tasks")) {
				clear(pending)
				continue
			}
			if r.Type == "GENERIC" {
				if id, desc, logPath, ok := parseAgyBgTaskStart(r.Content); ok {
					trimmedDesc := strings.TrimSpace(desc)
					if !daemonCmds[trimmedDesc] {
						seq++
						meta := cmdByFirstLine[trimmedDesc]
						pending[id] = &agyPendingBgTask{
							id:          id,
							desc:        desc,
							fullCommand: meta.fullCmd,
							summary:     meta.summary,
							logPath:     logPath,
							order:       seq,
						}
					}
				}
			}
			if len(pending) > 0 {
				isTerm := isBgTaskTerminalMessage(r.Type, low)
				for id := range pending {
					short := id
					if slash := strings.LastIndexByte(id, '/'); slash >= 0 {
						short = id[slash+1:]
					}
					// Any SYSTEM_MESSAGE sent directly by a pending task (e.g. a completed
					// run_command OR a fired one-shot schedule timer: "sender=<conv>/task-N")
					// means that task/timer has fired/completed.
					// Recurring cron jobs ("Cron: ...") stay alive after firing until explicitly
					// killed or terminated (e.g. MaxIterations reached / server restart).
					if r.Type == "SYSTEM_MESSAGE" && (strings.Contains(r.Content, "sender="+id) || (short != "" && strings.Contains(r.Content, "/"+short+" "))) {
						if !isCronBgTaskDesc(pending[id].desc) || isTerm {
							delete(pending, id)
						}
						continue
					}
					if isTerm && (strings.Contains(r.Content, id) || (short != "" && strings.Contains(r.Content, short))) {
						delete(pending, id)
					}
				}
			}
		}
	}

	if len(pending) == 0 {
		return nil
	}

	// Sort pending tasks in start order and keep only fresh ones.
	ordered := make([]*agyPendingBgTask, 0, len(pending))
	for _, bt := range pending {
		ordered = append(ordered, bt)
	}
	for i := 1; i < len(ordered); i++ {
		for j := i; j > 0 && ordered[j].order < ordered[j-1].order; j-- {
			ordered[j], ordered[j-1] = ordered[j-1], ordered[j]
		}
	}

	var out []core.BgTaskInfo
	for _, bt := range ordered {
		effAge := transcriptAge
		updatedAt := transcriptMod
		if bt.logPath != "" {
			if st, err := os.Stat(bt.logPath); err == nil {
				if logAge := time.Since(st.ModTime()); logAge < effAge {
					effAge = logAge
					updatedAt = st.ModTime()
				}
			}
		}
		staleLimit := bgTaskStaleAfter
		if isCronBgTaskDesc(bt.desc) {
			staleLimit = maxTimerStaleAfter
		} else if timerDur := parseTimerDurationFromDesc(bt.desc); timerDur > 0 {
			cand := timerDur + 5*time.Minute
			if cand > maxTimerStaleAfter {
				cand = maxTimerStaleAfter
			}
			if cand > staleLimit {
				staleLimit = cand
			}
		}
		if effAge > staleLimit {
			continue
		}
		cmd := strings.TrimSpace(bt.desc)
		if cmd == "" {
			cmd = bt.id
			if slash := strings.LastIndexByte(cmd, '/'); slash >= 0 {
				cmd = cmd[slash+1:]
			}
		}
		out = append(out, core.BgTaskInfo{
			ID:          bt.id,
			Command:     cmd,
			FullCommand: bt.fullCommand,
			Summary:     bt.summary,
			LogPath:     bt.logPath,
			UpdatedAt:   updatedAt,
		})
	}
	return out
}

func parseAgyBgTaskStart(content string) (taskID, desc, logPath string, ok bool) {
	const marker = "Tool is running as a background task with task id:"
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")

	// Real agy background task notices place the marker at the start of one of the
	// very first header lines (optionally preceded only by blank / Created At / Completed At lines).
	// Never match marker substrings inside read_file, grep, or source-code output!
	markerIdx := -1
	for i := 0; i < len(lines) && i < 4; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "Created At:") || strings.HasPrefix(trimmed, "Completed At:") {
			continue
		}
		if strings.HasPrefix(trimmed, marker) {
			markerIdx = i
			taskID = strings.TrimSpace(strings.TrimPrefix(trimmed, marker))
		}
		break
	}
	if markerIdx < 0 || !isValidBgTaskID(taskID) {
		return "", "", "", false
	}
	for _, ln := range lines[markerIdx+1:] {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "Task Description:") {
			desc = strings.TrimSpace(strings.TrimPrefix(t, "Task Description:"))
		} else if strings.HasPrefix(t, "Task logs are available at:") {
			p := strings.TrimSpace(strings.TrimPrefix(t, "Task logs are available at:"))
			logPath = strings.TrimPrefix(p, "file://")
		} else if strings.HasPrefix(t, "Log output:") {
			break
		}
	}
	return taskID, desc, logPath, true
}

func isValidBgTaskID(id string) bool {
	if id == "" || len(id) > 128 || strings.Contains(id, "..") {
		return false
	}
	hasAlnum := false
	for i, r := range id {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if isAlnum {
			hasAlnum = true
			continue
		}
		if i == 0 {
			return false
		}
		if r != '-' && r != '_' && r != '/' && r != '.' {
			return false
		}
	}
	return hasAlnum
}

// isCronBgTaskDesc reports whether a background task description represents a recurring cron job.
func isCronBgTaskDesc(desc string) bool {
	low := strings.ToLower(strings.TrimSpace(desc))
	return strings.HasPrefix(low, "cron:") || strings.Contains(low, "cron:")
}

// parseTimerDurationFromDesc parses an explicit schedule timer duration from agy's
// "Timer: 30m, Prompt: ..." or "Timer: 1h30m, ..." task description.
func parseTimerDurationFromDesc(desc string) time.Duration {
	low := strings.ToLower(strings.TrimSpace(desc))
	const prefix = "timer:"
	idx := strings.Index(low, prefix)
	if idx < 0 {
		return 0
	}
	rest := strings.TrimSpace(low[idx+len(prefix):])
	if comma := strings.IndexAny(rest, ",; \t\n"); comma >= 0 {
		rest = rest[:comma]
	}
	d, err := time.ParseDuration(rest)
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

func isBgTaskTerminalMessage(rowType, lowerContent string) bool {
	// Never treat an explicit "status: running" check (e.g. manage_task status) as terminal,
	// even if recent stdout log lines happen to mention another command exiting.
	if strings.Contains(lowerContent, "status: running") || strings.Contains(lowerContent, "is still running") {
		return false
	}
	if strings.Contains(lowerContent, "finished with result") ||
		strings.Contains(lowerContent, "status: completed") ||
		strings.Contains(lowerContent, "status: exited") ||
		strings.Contains(lowerContent, "status: failed") ||
		strings.Contains(lowerContent, "status: killed") ||
		strings.Contains(lowerContent, "status: cancelled") ||
		strings.Contains(lowerContent, "status: canceled") ||
		strings.Contains(lowerContent, "has been killed") ||
		strings.Contains(lowerContent, "killed task") {
		return true
	}
	return rowType == "SYSTEM_MESSAGE" && strings.Contains(lowerContent, "command exited with code")
}

func parseRunCommandArgs(raw json.RawMessage) (cmd, summary string, isDaemon bool) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", "", false
	}
	if v, ok := m["CommandLine"].(string); ok {
		cmd = strings.TrimSpace(unquoteJSONArg(v))
	}
	if v, ok := m["toolSummary"].(string); ok {
		summary = strings.TrimSpace(unquoteJSONArg(v))
	}
	switch d := m["IsDaemon"].(type) {
	case bool:
		isDaemon = d
	case string:
		isDaemon = strings.EqualFold(strings.TrimSpace(unquoteJSONArg(d)), "true")
	}
	return cmd, summary, isDaemon
}

func parseManageTaskArgs(raw json.RawMessage) (action, taskID string) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", ""
	}
	if v, ok := m["Action"].(string); ok {
		action = strings.ToLower(strings.TrimSpace(unquoteJSONArg(v)))
	}
	if v, ok := m["TaskId"].(string); ok {
		taskID = strings.TrimSpace(unquoteJSONArg(v))
	}
	return action, taskID
}

func probeClaudeTranscriptActivity(path string, age time.Duration) (bool, string) {
	// Current Claude Code interleaves many bookkeeping rows (api-request, data-flow-records,
	// attachment, last-prompt, …); read enough tail to reach the last conversation row.
	lines := readTailLines(path, 256*1024, 200)
	if len(lines) == 0 {
		if age < 15*time.Second {
			return true, "External · active"
		}
		return false, ""
	}

	type claudeRow struct {
		Type        string          `json:"type"`
		Subtype     string          `json:"subtype"`
		IsSidechain bool            `json:"isSidechain"`
		Message     json.RawMessage `json:"message"`
	}

	// Only conversation rows reflect turn state; every other row type is bookkeeping (and
	// treating it as "last" used to report a working session as idle).
	var last *claudeRow
	for i := len(lines) - 1; i >= 0 && last == nil; i-- {
		var r claudeRow
		if json.Unmarshal(lines[i], &r) != nil || r.IsSidechain {
			continue
		}
		switch r.Type {
		case "user", "assistant", "system", "progress":
			last = &r
		}
	}
	if last == nil {
		return false, ""
	}

	switch last.Type {
	case "system":
		// Claude records these once a turn is over; anything else (compaction, hook output,
		// local command echo) happens mid-turn.
		if last.Subtype == "turn_duration" || last.Subtype == "away_summary" {
			return false, ""
		}
		if age > llmWaitStaleAfter {
			return false, ""
		}
		return true, "External · working…"
	case "user":
		if age > llmWaitStaleAfter {
			return false, ""
		}
		return true, "External · thinking…"
	case "progress":
		if age > llmWaitStaleAfter {
			return false, ""
		}
		return true, "External · working…"
	case "assistant":
		var m struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
				Name string `json:"name"`
			} `json:"content"`
		}
		if json.Unmarshal(last.Message, &m) == nil {
			var toolName string
			hasText := false
			hasThinking := false
			for _, b := range m.Content {
				switch b.Type {
				case "tool_use":
					toolName = b.Name
				case "text":
					if strings.TrimSpace(b.Text) != "" {
						hasText = true
					}
				case "thinking":
					hasThinking = true
				}
			}
			if toolName != "" {
				if age > toolExecStaleAfter {
					return false, ""
				}
				return true, "External · " + toolName
			}
			if !hasText && hasThinking && age <= 3*time.Minute {
				return true, "External · thinking…"
			}
		}
	}
	return false, ""
}

// probeCodexTranscriptActivity inspects the tail of a Codex rollout .jsonl file to determine
// whether a turn is genuinely in flight (tool call executing or LLM reasoning/waiting) vs.
// already finished (task_complete / turn_aborted / final assistant message).
func probeCodexTranscriptActivity(path string, age time.Duration) (bool, string) {
	lines := readTailLines(path, 64*1024, 32)
	if len(lines) == 0 {
		if age < 15*time.Second {
			return true, "External · active"
		}
		return false, ""
	}

	type codexRow struct {
		Type    string `json:"type"`
		Payload struct {
			Type string `json:"type"`
			Role string `json:"role"`
			Name string `json:"name"`
		} `json:"payload"`
	}

	for i := len(lines) - 1; i >= 0; i-- {
		var r codexRow
		if json.Unmarshal(lines[i], &r) != nil || r.Type == "" {
			continue
		}
		switch r.Type {
		case "token_usage_record", "turn_context", "world_state", "session_meta":
			continue

		case "event_msg":
			pt := strings.ToLower(strings.TrimSpace(r.Payload.Type))
			switch pt {
			case "task_complete", "turn_aborted", "turn_cancelled", "turn_canceled", "error":
				return false, ""
			case "task_started", "agent_reasoning", "agent_reasoning_raw_content":
				if age > llmWaitStaleAfter {
					return false, ""
				}
				return true, "External · thinking…"
			case "token_count", "item_completed", "thread_settings_applied", "rate_limits", "":
				continue
			}

		case "response_item":
			pt := strings.ToLower(strings.TrimSpace(r.Payload.Type))
			switch pt {
			case "message":
				role := strings.ToLower(strings.TrimSpace(r.Payload.Role))
				if role == "assistant" {
					return false, ""
				}
				if role == "user" {
					if age > llmWaitStaleAfter {
						return false, ""
					}
					return true, "External · thinking…"
				}
				continue
			case "custom_tool_call", "function_call", "web_search_call":
				if age > toolExecStaleAfter {
					return false, ""
				}
				name := strings.TrimSpace(r.Payload.Name)
				if name == "" {
					name = "working…"
				}
				return true, "External · " + name
			case "custom_tool_call_output", "function_call_output", "reasoning":
				if age > llmWaitStaleAfter {
					return false, ""
				}
				return true, "External · thinking…"
			}
		}
	}
	return false, ""
}
