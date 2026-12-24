package adapter

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

type claudePendingControl struct {
	requestID   string
	toolName    string
	rawInput    json.RawMessage
	suggestions json.RawMessage // permission_suggestions: what "allow always" should grant
}

// ClaudeAdapter drives `claude` in bidirectional stream-json + stdio permission mode.
type ClaudeAdapter struct {
	mu        sync.Mutex
	writeMu   sync.Mutex
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stderrBuf *ringBuffer
	rawLog    io.Writer
	rawMu     sync.Mutex
	sessionID string
	bus       *eventBus

	// Updated by the stream reader.
	sawStreamDelta   bool
	lastTurnAPIError bool
	responseText     strings.Builder

	inTurn               atomic.Bool
	closing              atomic.Bool
	reqSeq               atomic.Int64
	turnsDone            atomic.Int64 // completed turns (result events) in this process
	supportsSendNow      atomic.Bool  // init capabilities included interrupt_send_now_v1
	supportsMsgLifecycle atomic.Bool  // init capabilities included msg_lifecycle_v1
	unstartedSteers      map[string]struct{}

	bg *claudeBackground

	ctrlMu  sync.Mutex
	pending map[string]claudePendingControl
	// ctlWait holds replies awaited for control requests dxh sent (e.g. get_usage), by request id.
	ctlWait map[string]chan claudeCtlReply
}

func NewClaudeAdapter() *ClaudeAdapter {
	return &ClaudeAdapter{
		bus:             newEventBus(core.HarnessClaude),
		stderrBuf:       newRingBuffer(8192),
		pending:         make(map[string]claudePendingControl),
		unstartedSteers: make(map[string]struct{}),
		bg:              newClaudeBackground(),
	}
}

// CanSteer reports whether this Claude process advertised the non-destructive
// send-now interrupt and message lifecycle capabilities needed to redirect a
// running foreground turn without killing background tasks or subagents.
func (c *ClaudeAdapter) CanSteer() bool {
	return !c.closing.Load() && c.supportsSendNow.Load() && c.supportsMsgLifecycle.Load()
}

func (c *ClaudeAdapter) hasUnstartedSteer() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.unstartedSteers) > 0
}

// HasBackgroundWork reports whether Claude still has background shells or subagents
// running in this process (closing it would kill them).
func (c *ClaudeAdapter) HasBackgroundWork() bool {
	return c.bg.hasWork()
}

func (c *ClaudeAdapter) currentSessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionID
}

// SessionID returns Claude's current native session ID (empty while waiting for
// --fork-session's init envelope to report the newly minted ID).
func (c *ClaudeAdapter) SessionID() string {
	return c.currentSessionID()
}

func (c *ClaudeAdapter) emitBackground() {
	bgs, subs := c.bg.snapshot(c.currentSessionID())
	c.emit(core.Event{Type: core.EventBackground, BgTasks: bgs, Subagents: subs})
}

// beginAutonomousTurn marks a turn Claude started on its own (e.g. after a background
// task or subagent finished) as running, so dxh queues prompts and shows progress.
func (c *ClaudeAdapter) beginAutonomousTurn() {
	if c.closing.Load() || c.turnsDone.Load() == 0 || c.inTurn.Load() {
		return
	}
	if c.inTurn.CompareAndSwap(false, true) {
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	}
}

func (c *ClaudeAdapter) Harness() core.Harness     { return core.HarnessClaude }
func (c *ClaudeAdapter) Events() <-chan core.Event { return c.bus.Events() }

func (c *ClaudeAdapter) emit(ev core.Event) {
	c.bus.Emit(ev)
}

func (c *ClaudeAdapter) emitMany(evs ...core.Event) {
	c.bus.EmitMany(evs...)
}

func (c *ClaudeAdapter) emitAssistantText(text string) {
	c.responseText.WriteString(text)
	c.emit(core.Event{Type: core.EventTextDelta, Text: text})
}

func claudeLaunchArgs(opts StartOptions, sessionID string, resume bool) []string {
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--permission-prompt-tool", "stdio",
	}
	if resume {
		args = append(args, "--resume", sessionID)
		if opts.ForkSession {
			args = append(args, "--fork-session")
		}
	} else if sessionID != "" {
		args = append(args, "--session-id", sessionID)
	}
	prof := discover.ProfileFor(core.HarnessClaude)
	model, effort := prof.NormalizeModelEffort(opts.Model, opts.Effort)
	if model != "" {
		args = append(args, "--model", model)
	}
	if effort != "" {
		args = append(args, "--effort", effort)
	}
	normPerm := prof.NormalizePermissions(opts.Permissions)
	if normPerm.NativeMode != "" {
		args = append(args, "--permission-mode", normPerm.NativeMode)
		if normPerm.NativeMode == "bypassPermissions" {
			args = append(args, "--allow-dangerously-skip-permissions")
		}
	}
	if opts.AppendSystemPrompt != "" {
		args = append(args, "--append-system-prompt", opts.AppendSystemPrompt)
	}
	return args
}

func (c *ClaudeAdapter) launch(opts StartOptions, sessionID string, resume bool) error {
	bin := harnessBinary("claude", opts)
	args := claudeLaunchArgs(opts, sessionID, resume)

	cmd := exec.Command(bin, args...)
	cmd.WaitDelay = processWaitDelay
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	applyEnv(cmd, opts.BaseEnv, opts.Env)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("claude stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("claude stdout pipe: %w", err)
	}
	cmd.Stderr = c.stderrBuf

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start claude: %w", classifyStartErr(bin, err))
	}

	c.mu.Lock()
	c.cmd = cmd
	c.stdin = stdin
	c.rawLog = opts.RawLog
	if resume && opts.ForkSession {
		// Wait for Claude's init envelope to report the newly forked session ID
		// so we never record the source session's ID on the forked run.
		c.sessionID = ""
	} else {
		c.sessionID = sessionID
	}
	c.mu.Unlock()

	go c.readLoop(stdout)
	return nil
}

func (c *ClaudeAdapter) Start(ctx context.Context, opts StartOptions) (string, error) {
	sid := newUUIDv4()
	if err := c.launch(opts, sid, false); err != nil {
		return "", err
	}
	c.emit(core.Event{Type: core.EventSessionReady, SessionID: sid})
	c.emit(core.Event{Type: core.EventStateChanged, State: core.StateIdle})
	return sid, nil
}

func (c *ClaudeAdapter) Resume(ctx context.Context, sessionID string, opts StartOptions) error {
	// claude only reports an unknown session after it has started (a result row plus an exit
	// ~1s later), by which time dxh has already handed it the user's prompt. Check for the
	// transcript up front so the manager can fall back to a fresh thread with context.
	if claudeSessionMissing(sessionID, opts.Env) {
		return fmt.Errorf("%w: no claude conversation %s", ErrSessionNotFound, sessionID)
	}
	if err := c.launch(opts, sessionID, true); err != nil {
		return err
	}
	if !opts.ForkSession {
		c.emit(core.Event{Type: core.EventSessionReady, SessionID: sessionID})
	}
	c.emit(core.Event{Type: core.EventStateChanged, State: core.StateIdle})
	return nil
}

// claudeSessionMissing reports whether no transcript exists for sessionID in any Claude
// project directory (claude --resume finds sessions across projects). It returns false when
// the projects directory can't be read, so an unusual setup never blocks a resume.
func claudeSessionMissing(sessionID string, extraEnv []string) bool {
	if sessionID == "" || strings.ContainsAny(sessionID, `/\*?[`) {
		return false
	}
	root := claudeConfigDir(extraEnv)
	if root == "" {
		return false
	}
	projects := filepath.Join(root, "projects")
	if st, err := os.Stat(projects); err != nil || !st.IsDir() {
		return false
	}
	matches, err := filepath.Glob(filepath.Join(projects, "*", sessionID+".jsonl"))
	return err == nil && len(matches) == 0
}

// claudeConfigDir is where claude keeps its state: CLAUDE_CONFIG_DIR (launch env first, then
// dxh's own environment), else ~/.claude.
func claudeConfigDir(extraEnv []string) string {
	for i := len(extraEnv) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(extraEnv[i], "CLAUDE_CONFIG_DIR="); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	if v := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".claude")
}

func (c *ClaudeAdapter) logRaw(dir string, line []byte) {
	if c.rawLog == nil {
		return
	}
	c.rawMu.Lock()
	defer c.rawMu.Unlock()
	fmt.Fprintf(c.rawLog, "%s %s\n", dir, string(bytesTrimSpace(line)))
}

func (c *ClaudeAdapter) writeJSON(v any) error {
	return c.writeJSONBatch(v)
}

func (c *ClaudeAdapter) writeJSONBatch(items ...any) error {
	payloads := make([][]byte, 0, len(items))
	for _, v := range items {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		payloads = append(payloads, b)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	stdin := c.stdin
	c.mu.Unlock()
	if stdin == nil {
		return errors.New("claude adapter not started")
	}
	for _, b := range payloads {
		c.logRaw(">>", b)
		if _, err := stdin.Write(append(b, '\n')); err != nil {
			return err
		}
	}
	return nil
}

func claudeUserMessage(msgUUID, text string, attachments []core.Attachment) map[string]any {
	var content any = text
	if len(attachments) > 0 {
		blocks := make([]map[string]any, 0, len(attachments)+1)
		for _, att := range attachments {
			b64, mime, err := readImageBase64(att)
			if err != nil {
				continue
			}
			blocks = append(blocks, map[string]any{
				"type": "image",
				"source": map[string]any{
					"type":       "base64",
					"media_type": mime,
					"data":       b64,
				},
			})
		}
		if strings.TrimSpace(text) != "" || len(blocks) == 0 {
			blocks = append(blocks, map[string]any{"type": "text", "text": text})
		}
		content = blocks
	}

	msg := map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": content,
		},
	}
	if msgUUID != "" {
		msg["uuid"] = msgUUID
	}
	return msg
}

func (c *ClaudeAdapter) Prompt(ctx context.Context, text string) error {
	return c.PromptMultimodal(ctx, text, nil)
}

func (c *ClaudeAdapter) PromptMultimodal(ctx context.Context, text string, attachments []core.Attachment) error {
	if c.closing.Load() {
		return errors.New("claude adapter closing")
	}
	turnsDone := c.turnsDone.Load()
	c.inTurn.Store(true)

	msg := claudeUserMessage("", text, attachments)
	if err := c.writeJSON(msg); err != nil {
		c.inTurn.Store(false)
		return err
	}
	c.mu.Lock()
	if c.turnsDone.Load() == turnsDone {
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	}
	c.mu.Unlock()
	return nil
}

// SteerPrompt queues a follow-up user message and sends a send_now interrupt so
// Claude stops only the active foreground turn and runs the new message right
// away while keeping background shells and subagents alive (a bare interrupt
// kills background subagents).
func (c *ClaudeAdapter) SteerPrompt(ctx context.Context, text string, attachments []core.Attachment) error {
	if c.closing.Load() {
		return errors.New("claude adapter closing")
	}
	msgUUID := newUUIDv4()
	c.mu.Lock()
	if c.unstartedSteers == nil {
		c.unstartedSteers = make(map[string]struct{})
	}
	c.unstartedSteers[msgUUID] = struct{}{}
	c.mu.Unlock()
	c.inTurn.Store(true)

	msg := claudeUserMessage(msgUUID, text, attachments)
	reqID := fmt.Sprintf("dxh-sendnow-%d", c.reqSeq.Add(1))
	interruptReq := map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request": map[string]any{
			"subtype":  "interrupt",
			"send_now": true,
		},
	}
	// Write user + send_now interrupt back-to-back under writeMu so no concurrent
	// control frame can slip between them on stdin.
	if err := c.writeJSONBatch(msg, interruptReq); err != nil {
		c.mu.Lock()
		delete(c.unstartedSteers, msgUUID)
		c.mu.Unlock()
		return err
	}
	c.mu.Lock()
	if c.inTurn.Load() {
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	}
	c.mu.Unlock()
	return nil
}

type claudeCtlReply struct {
	ok       bool
	errMsg   string
	response json.RawMessage
}

// deliverControlReply hands claude's reply to a control request dxh sent to whoever waits on it.
func (c *ClaudeAdapter) deliverControlReply(raw json.RawMessage) {
	var r struct {
		Subtype   string          `json:"subtype"`
		RequestID string          `json:"request_id"`
		Error     string          `json:"error"`
		Response  json.RawMessage `json:"response"`
	}
	if json.Unmarshal(raw, &r) != nil || r.RequestID == "" {
		return
	}
	c.ctrlMu.Lock()
	ch := c.ctlWait[r.RequestID]
	delete(c.ctlWait, r.RequestID)
	c.ctrlMu.Unlock()
	if ch != nil {
		ch <- claudeCtlReply{ok: r.Subtype == "success", errMsg: r.Error, response: r.Response}
	}
}

// PlanUsage asks this claude process for the account's plan usage (the get_usage control
// request behind Claude Code's /usage screen) over its existing control channel, and returns
// the raw response. Works mid-turn; no model call.
func (c *ClaudeAdapter) PlanUsage(ctx context.Context) (json.RawMessage, error) {
	if c.closing.Load() {
		return nil, errors.New("claude adapter closing")
	}
	reqID := fmt.Sprintf("dxh-usage-%d", c.reqSeq.Add(1))
	ch := make(chan claudeCtlReply, 1)
	c.ctrlMu.Lock()
	if c.ctlWait == nil {
		c.ctlWait = make(map[string]chan claudeCtlReply)
	}
	c.ctlWait[reqID] = ch
	c.ctrlMu.Unlock()
	defer func() {
		c.ctrlMu.Lock()
		delete(c.ctlWait, reqID)
		c.ctrlMu.Unlock()
	}()
	if err := c.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request":    map[string]any{"subtype": "get_usage"},
	}); err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		if !r.ok {
			return nil, fmt.Errorf("claude get_usage: %s", r.errMsg)
		}
		return r.response, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *ClaudeAdapter) Cancel(ctx context.Context) error {
	if c.closing.Load() {
		return errors.New("claude adapter closing")
	}
	c.mu.Lock()
	clear(c.unstartedSteers)
	c.mu.Unlock()
	reqID := fmt.Sprintf("dxh-int-%d", c.reqSeq.Add(1))
	return c.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request": map[string]any{
			"subtype": "interrupt",
		},
	})
}

func (c *ClaudeAdapter) Respond(ctx context.Context, decision core.InputDecision) error {
	c.ctrlMu.Lock()
	ctrl, ok := c.pending[decision.RequestID]
	if ok {
		delete(c.pending, decision.RequestID)
	}
	c.ctrlMu.Unlock()
	if !ok {
		return fmt.Errorf("%w: claude control request %q", ErrNoPendingRequest, decision.RequestID)
	}

	var respBody map[string]any
	switch decision.Action {
	case "allow_once", "allow_always":
		var inputObj any = map[string]any{}
		if len(ctrl.rawInput) > 0 {
			_ = json.Unmarshal(ctrl.rawInput, &inputObj)
		}
		respBody = map[string]any{
			"behavior":     "allow",
			"updatedInput": inputObj,
		}
		// "Allow always": hand Claude back its own suggested permission rules so it stops
		// asking for this tool/command (without them it behaves exactly like allow once).
		if decision.Action == "allow_always" && len(ctrl.suggestions) > 0 && string(ctrl.suggestions) != "null" {
			var sugg any
			if json.Unmarshal(ctrl.suggestions, &sugg) == nil {
				respBody["updatedPermissions"] = sugg
			}
		}
	case "answer":
		// For AskUserQuestion, attach the user's answer map into updatedInput.
		var inputMap map[string]any
		if err := json.Unmarshal(ctrl.rawInput, &inputMap); err != nil || inputMap == nil {
			inputMap = map[string]any{}
		}
		ansMap := make(map[string]string)
		if len(decision.Answers) > 0 {
			for k, v := range decision.Answers {
				ansMap[k] = v
			}
		} else {
			ans := decision.Text
			if ans == "" {
				ans = decision.OptionID
			}
			// Key by question text if available (what Claude AskUserQuestion expects).
			qs := parseClaudeQuestions(ctrl.rawInput)
			if len(qs) > 0 && qs[0].Question != "" {
				ansMap[qs[0].Question] = ans
			} else {
				ansMap["0"] = ans
			}
		}
		inputMap["answers"] = ansMap
		respBody = map[string]any{
			"behavior":     "allow",
			"updatedInput": inputMap,
		}
	default:
		respBody = map[string]any{
			"behavior": "deny",
			"message":  "Denied by user in dxh",
		}
	}

	err := c.writeJSON(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": ctrl.requestID,
			"response":   respBody,
		},
	})
	if err != nil {
		// Not delivered: keep the request answerable, so the caller can show it again.
		c.ctrlMu.Lock()
		c.pending[decision.RequestID] = ctrl
		c.ctrlMu.Unlock()
		return err
	}
	// Only transition back to Running if a main turn is actually active; background
	// subagents can request permissions after the parent turn has ended.
	if c.inTurn.Load() {
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	} else {
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateIdle})
	}
	return err
}

func (c *ClaudeAdapter) failPendingCtlWait(errMsg string) {
	c.ctrlMu.Lock()
	pending := c.ctlWait
	c.ctlWait = nil
	c.ctrlMu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- claudeCtlReply{ok: false, errMsg: errMsg}:
		default:
		}
	}
}

func (c *ClaudeAdapter) readLoop(r io.Reader) {
	defer func() {
		c.failPendingCtlWait("claude process exited")
		c.bus.Finish()
	}()

	br := bufio.NewReaderSize(r, 1024*1024)
	for {
		line, truncated, err := readLineLimited(br, maxAdapterLineBytes)
		if truncated {
			core.LogWarn("claude stream-json line exceeded size cap; skipped", "max_bytes", maxAdapterLineBytes)
		} else if len(line) > 0 {
			c.logRaw("<<", line)
			c.handleLine(line)
		}
		if err != nil {
			if !c.closing.Load() {
				wasInTurn := c.inTurn.Swap(false)
				tail := strings.TrimSpace(c.stderrBuf.Tail(400))
				if !errors.Is(err, io.EOF) {
					msg := err.Error()
					if tail != "" {
						msg += " (" + tail + ")"
					}
					if wasInTurn {
						c.emitMany(
							core.Event{Type: core.EventError, Error: msg},
							core.Event{Type: core.EventTurnDone, Error: msg},
							core.Event{Type: core.EventStateChanged, State: core.StateError},
						)
					} else {
						c.emit(core.Event{Type: core.EventError, Error: msg})
					}
				} else if tail != "" || wasInTurn {
					msg := "claude exited unexpectedly"
					if tail != "" {
						msg = "claude exited: " + tail
					}
					if wasInTurn {
						c.emitMany(
							core.Event{Type: core.EventError, Error: msg},
							core.Event{Type: core.EventTurnDone, Error: msg},
							core.Event{Type: core.EventStateChanged, State: core.StateError},
						)
					} else {
						c.emit(core.Event{Type: core.EventError, Error: msg})
					}
				}
			}
			break
		}
	}
}

func (c *ClaudeAdapter) handleLine(line []byte) {
	var env struct {
		Type          string          `json:"type"`
		Subtype       string          `json:"subtype"`
		SessionID     string          `json:"session_id"`
		Model         string          `json:"model"`
		Capabilities  []string        `json:"capabilities"`
		CommandUUID   string          `json:"command_uuid"`
		State         string          `json:"state"`
		RequestID     string          `json:"request_id"`
		Request       json.RawMessage `json:"request"`
		Event         json.RawMessage `json:"event"`
		Message       json.RawMessage `json:"message"`
		RateLimitInfo     json.RawMessage `json:"rate_limit_info"`
		IsError           bool            `json:"is_error"`
		IsAPIErrorMessage bool            `json:"isApiErrorMessage"`
		Result            string          `json:"result"`
		ParentToolUse string          `json:"parent_tool_use_id"`
		TaskID        string          `json:"task_id"`
		ToolUseID     string          `json:"tool_use_id"`
		Status        string          `json:"status"`
		Description   string          `json:"description"`
		Summary       string          `json:"summary"`
		LastToolName  string          `json:"last_tool_name"`
		Tasks         []claudeBgTask  `json:"tasks"`
		Errors        []string        `json:"errors"`
		Response      json.RawMessage `json:"response"`
	}
	if err := json.Unmarshal(line, &env); err != nil {
		return
	}

	// Subagent traffic (foreground or background Agent calls) is tagged with the spawning
	// tool_use id: keep it out of the main timeline and surface it as subagent activity.
	if env.ParentToolUse != "" && (env.Type == "assistant" || env.Type == "user" || env.Type == "stream_event") {
		c.handleSubagentLine(env.Type, env.ParentToolUse, env.Message)
		return
	}

	switch env.Type {
	case "command_lifecycle":
		if env.CommandUUID != "" && env.State != "" && env.State != "queued" {
			c.mu.Lock()
			delete(c.unstartedSteers, env.CommandUUID)
			c.mu.Unlock()
		}
		return
	case "control_response":
		c.deliverControlReply(env.Response)
		return
	case "system":
		switch env.Subtype {
		case "init":
			for _, cap := range env.Capabilities {
				switch cap {
				case "interrupt_send_now_v1":
					c.supportsSendNow.Store(true)
				case "msg_lifecycle_v1":
					c.supportsMsgLifecycle.Store(true)
				}
			}
			// Claude emits init at the start of every turn, including ones it starts on its own.
			c.beginAutonomousTurn()
		case "background_tasks_changed":
			if c.bg.setTasks(env.Tasks) {
				c.emitBackground()
			}
			return
		case "task_started":
			c.bg.noteTaskStarted(env.TaskID, env.ToolUseID)
			return
		case "task_progress":
			if c.bg.noteTaskProgress(env.TaskID, env.ToolUseID, env.LastToolName, time.Now()) {
				c.emitBackground()
			}
			return
		case "task_notification":
			if note := claudeTaskNotificationNote(env.Status, env.Description, env.Summary); note != "" {
				c.emit(core.Event{Type: core.EventSystemNote, Text: note})
			}
			return
		}
		c.mu.Lock()
		changed := env.SessionID != "" && env.SessionID != c.sessionID
		if env.SessionID != "" {
			c.sessionID = env.SessionID
		}
		sid := c.sessionID
		c.mu.Unlock()
		// Only init / session changes carry session metadata; skip status/thinking_tokens/etc.
		if env.Subtype == "init" || changed {
			c.emit(core.Event{Type: core.EventSessionReady, SessionID: sid, Model: strings.TrimSpace(env.Model)})
		}

	case "stream_event":
		if c.hasUnstartedSteer() {
			return
		}
		var se struct {
			Type         string `json:"type"`
			ContentBlock struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"delta"`
		}
		if json.Unmarshal(env.Event, &se) != nil {
			return
		}
		switch se.Type {
		case "message_start":
			c.sawStreamDelta = false
			c.beginAutonomousTurn()
		case "content_block_delta":
			if se.Delta.Type == "text_delta" && se.Delta.Text != "" {
				c.sawStreamDelta = c.sawStreamDelta || strings.TrimSpace(se.Delta.Text) != ""
				c.emitAssistantText(se.Delta.Text)
			} else if se.Delta.Type == "thinking_delta" && se.Delta.Thinking != "" {
				c.emit(core.Event{Type: core.EventThinkDelta, Text: se.Delta.Thinking})
			}
		case "content_block_start":
			if se.ContentBlock.Type == "tool_use" {
				c.emit(core.Event{
					Type:      core.EventToolActivity,
					ToolID:    se.ContentBlock.ID,
					ToolName:  se.ContentBlock.Name,
					ToolState: core.ToolRunning,
				})
			}
		}

	case "assistant":
		if c.hasUnstartedSteer() {
			return
		}
		if env.IsAPIErrorMessage {
			c.lastTurnAPIError = true
		}
		var m struct {
			Content []struct {
				Type  string          `json:"type"`
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Text  string          `json:"text"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
		}
		if json.Unmarshal(env.Message, &m) != nil {
			return
		}
		c.beginAutonomousTurn()
		for _, blk := range m.Content {
			switch blk.Type {
			case "text":
				if !env.IsAPIErrorMessage && !c.sawStreamDelta && blk.Text != "" {
					c.emitAssistantText(blk.Text)
				}
			case "tool_use":
				c.bg.noteMainToolUse(blk.ID, blk.Name, blk.Input)
				if blk.Name == "TodoWrite" {
					if steps := parseStepsJSON(blk.Input); len(steps) > 0 {
						c.emit(core.Event{Type: core.EventPlanUpdate, Steps: steps})
					}
					continue
				}
				c.emit(core.Event{
					Type:      core.EventToolActivity,
					ToolID:    blk.ID,
					ToolName:  blk.Name,
					ToolInfo:  summarizeRawJSON(blk.Input),
					ToolState: core.ToolRunning,
				})
			}
		}

	case "user":
		var m struct {
			Content []struct {
				Type      string          `json:"type"`
				ToolUseID string          `json:"tool_use_id"`
				IsError   bool            `json:"is_error"`
				Content   json.RawMessage `json:"content"`
			} `json:"content"`
		}
		if json.Unmarshal(env.Message, &m) != nil {
			return
		}
		bgChanged := false
		for _, blk := range m.Content {
			if blk.Type == "tool_result" && blk.ToolUseID != "" {
				if c.bg.noteMainToolResult(blk.ToolUseID, blk.Content) {
					bgChanged = true
				}
				st := core.ToolCompleted
				if blk.IsError {
					st = core.ToolFailed
				}
				c.emit(core.Event{
					Type:      core.EventToolActivity,
					ToolID:    blk.ToolUseID,
					ToolState: st,
				})
			}
		}
		if bgChanged {
			c.emitBackground()
		}

	case "control_cancel_request":
		// Claude withdrew a pending request (e.g. the turn was interrupted): forget it and
		// tell the manager so the prompt doesn't linger on screen.
		c.ctrlMu.Lock()
		_, had := c.pending[env.RequestID]
		delete(c.pending, env.RequestID)
		c.ctrlMu.Unlock()
		if had {
			c.emit(core.Event{Type: core.EventInputCancelled, InputReq: &core.InputRequest{ID: env.RequestID}})
		}

	case "control_request":
		var req struct {
			Subtype     string          `json:"subtype"`
			ToolName    string          `json:"tool_name"`
			Input       json.RawMessage `json:"input"`
			Suggestions json.RawMessage `json:"permission_suggestions"`
		}
		if json.Unmarshal(env.Request, &req) != nil {
			return
		}
		if req.Subtype != "can_use_tool" {
			// Every control request expects a response; an unanswered one stalls Claude.
			_ = c.writeJSON(map[string]any{
				"type": "control_response",
				"response": map[string]any{
					"subtype":    "error",
					"request_id": env.RequestID,
					"error":      fmt.Sprintf("dxh does not support control request %q", req.Subtype),
				},
			})
			return
		}
		reqID := env.RequestID
		c.ctrlMu.Lock()
		c.pending[reqID] = claudePendingControl{
			requestID:   reqID,
			toolName:    req.ToolName,
			rawInput:    req.Input,
			suggestions: req.Suggestions,
		}
		c.ctrlMu.Unlock()

		ir := &core.InputRequest{
			ID:      reqID,
			Kind:    core.InputKindPermission,
			Title:   "Allow " + req.ToolName,
			Details: summarizeRawJSON(req.Input),
			Options: defaultPermOptions(),
		}
		if req.ToolName == "ExitPlanMode" {
			ir.Title = "Approve plan (ExitPlanMode)"
		} else if req.ToolName == "AskUserQuestion" {
			qs := parseClaudeQuestions(req.Input)
			ir.Kind = core.InputKindQuestion
			ir.Title = "Agent question"
			ir.AllowTxt = true
			ir.Questions = qs
			if len(qs) > 0 {
				if qs[0].Header != "" {
					ir.Title = qs[0].Header
				}
				ir.Details = qs[0].Question
				ir.Options = qs[0].Options
			}
		}

		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateNeedsInput})
		c.emit(core.Event{Type: core.EventInputRequest, InputReq: ir})

	case "rate_limit_event":
		rawInfo := env.RateLimitInfo
		if len(rawInfo) == 0 {
			rawInfo = line
		}
		if w, ok := discover.ParseClaudeRateLimitJSON(rawInfo); ok {
			u := &core.ProviderUsage{
				Harness:   core.HarnessClaude,
				Windows:   []core.UsageWindow{w},
				Source:    "claude stream",
				UpdatedAt: time.Now(),
			}
			c.emit(core.Event{Type: core.EventUsage, Usage: u})
		}

	case "result":
		c.mu.Lock()
		superseded := len(c.unstartedSteers) > 0
		if !superseded {
			c.inTurn.Store(false)
		}
		c.turnsDone.Add(1)
		if env.SessionID != "" {
			c.sessionID = env.SessionID
		}
		c.mu.Unlock()
		if c.bg.clearForeground() {
			c.emitBackground()
		}
		if superseded {
			c.responseText.Reset()
			c.sawStreamDelta = false
			c.lastTurnAPIError = false
			return
		}
		result := strings.TrimSpace(env.Result)
		streamed := strings.TrimSpace(c.responseText.String())
		errStr := ""
		if env.IsError {
			if !isFalsePositiveClaudeResultError(env.Subtype, env.Errors, result, streamed, c.lastTurnAPIError) {
				errStr = result
				if errStr == "" {
					// error_during_execution rows carry no result text, only an errors list
					// (e.g. "No conversation found with session ID: …").
					errStr = strings.TrimSpace(strings.Join(env.Errors, "; "))
				}
				if errStr == "" {
					errStr = "claude turn failed"
				}
			}
		} else if result != "" && !strings.HasSuffix(streamed, result) {
			c.emit(core.Event{Type: core.EventTextDelta, Text: env.Result})
		}
		c.responseText.Reset()
		c.sawStreamDelta = false
		c.lastTurnAPIError = false
		nextState := core.StateIdle
		if errStr != "" {
			nextState = core.StateError
		}
		c.emitMany(
			core.Event{Type: core.EventTurnDone, Error: errStr},
			core.Event{Type: core.EventStateChanged, State: nextState},
		)
	}
}

// isFalsePositiveClaudeResultError detects Claude Code's quirk where a normal completed
// assistant reply is followed by a `result` envelope with `is_error: true`, empty `errors`,
// non-error subtype, and `result` equal to the exact normal assistant text already streamed.
func isFalsePositiveClaudeResultError(subtype string, errs []string, result, streamed string, apiError bool) bool {
	if apiError || len(errs) > 0 {
		return false
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(subtype)), "error_") {
		return false
	}
	if result == "" || streamed == "" || !strings.HasSuffix(streamed, result) {
		return false
	}
	return !looksLikeClaudeErrorText(result)
}

func looksLikeClaudeErrorText(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	for _, prefix := range []string{
		"api error",
		"error:",
		"invalid api key",
		"credit balance",
		"prompt is too long",
		"rate limit",
		"overloaded",
		"not logged in",
		"oauth token",
		"authentication",
		"permission denied",
		"no conversation found",
		"there's an issue with the selected model",
		"there is an issue with the selected model",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// handleSubagentLine records activity for a message streamed by a subagent
// (parent_tool_use_id set) without touching the main timeline.
func (c *ClaudeAdapter) handleSubagentLine(typ, parentID string, raw json.RawMessage) {
	activity := ""
	handback := false
	if typ == "assistant" {
		var m struct {
			Content []struct {
				Type  string          `json:"type"`
				Name  string          `json:"name"`
				Text  string          `json:"text"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &m) == nil {
			for _, blk := range m.Content {
				switch blk.Type {
				case "tool_use":
					if blk.Name == "" {
						continue
					}
					if blk.Name == "SubagentHandback" {
						handback = true
					}
					activity = claudeToolActivity(blk.Name, blk.Input)
				case "text":
					if t := strings.TrimSpace(blk.Text); t != "" && activity == "" {
						activity = "writing…"
					}
				}
			}
		}
	}
	if c.bg.noteSubagentMessage(parentID, activity, handback, c.inTurn.Load(), time.Now()) {
		c.emitBackground()
	}
}

// claudeTaskNotificationNote renders a background task completion as a timeline note.
func claudeTaskNotificationNote(status, description, summary string) string {
	label := strings.TrimSpace(description)
	if label == "" {
		label = strings.TrimSpace(summary)
	}
	if label == "" {
		label = "background task"
	}
	label = core.Truncate(label, 80)
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "":
		return "Background task finished · " + label
	case "failed", "error":
		return "Background task failed · " + label
	case "killed", "stopped", "cancelled", "canceled":
		return "Background task stopped · " + label
	default:
		return "Background task " + strings.ToLower(status) + " · " + label
	}
}

func parseClaudeQuestions(raw json.RawMessage) []core.InputQuestion {
	var p struct {
		Questions []struct {
			Header      string `json:"header"`
			Question    string `json:"question"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(raw, &p) != nil || len(p.Questions) == 0 {
		return nil
	}
	out := make([]core.InputQuestion, 0, len(p.Questions))
	for _, q := range p.Questions {
		opts := make([]core.InputOption, 0, len(q.Options))
		for _, o := range q.Options {
			opts = append(opts, core.InputOption{
				ID:          o.Label,
				Label:       o.Label,
				Description: o.Description,
				Kind:        "choice",
			})
		}
		out = append(out, core.InputQuestion{
			ID:          q.Question,
			Header:      q.Header,
			Question:    q.Question,
			Options:     opts,
			MultiSelect: q.MultiSelect,
			AllowText:   true,
		})
	}
	return out
}

func (c *ClaudeAdapter) closeEvents() {
	c.bus.Close()
}

func (c *ClaudeAdapter) Close() error {
	c.closing.Store(true)
	// Close stdin without waiting for writeMu so a blocked stdin.Write unblocks
	// immediately instead of deadlocking Close().
	c.mu.Lock()
	stdin := c.stdin
	cmd := c.cmd
	c.stdin = nil
	c.cmd = nil
	c.mu.Unlock()

	stopProcess(cmd, stdin)
	c.closeEvents()
	return nil
}

// ParseClaudeBgSessionConflict detects Claude Code's error when resuming a session
// currently owned by a background daemon ("That session is running in the background (<id>)")
// and returns the validated background session ID.
func ParseClaudeBgSessionConflict(msg string) (string, bool) {
	const marker = "running in the background ("
	idx := strings.Index(strings.ToLower(msg), marker)
	if idx < 0 {
		return "", false
	}
	rest := msg[idx+len(marker):]
	closeIdx := strings.IndexByte(rest, ')')
	if closeIdx <= 0 || closeIdx > 64 {
		return "", false
	}
	id := strings.TrimSpace(rest[:closeIdx])
	if len(id) < 4 {
		return "", false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_') {
			return "", false
		}
	}
	return id, true
}

// StopClaudeBackgroundSession stops a Claude Code background daemon session (preserving its
// conversation history) so dxh can cleanly resume it. env is the session's launch environment
// (StartOptions.BaseEnv), so it runs the same claude the session does; nil is dxh's own.
func StopClaudeBackgroundSession(ctx context.Context, bgID string, env []string) error {
	bgID = strings.TrimSpace(bgID)
	if bgID == "" {
		return errors.New("empty background session id")
	}
	cmd := exec.CommandContext(ctx, resolveBinaryIn("claude", env), "stop", bgID)
	cmd.WaitDelay = processWaitDelay
	applyEnv(cmd, env, nil)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("claude stop %s: %w (%s)", bgID, err, msg)
		}
		return fmt.Errorf("claude stop %s: %w", bgID, err)
	}
	return nil
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
