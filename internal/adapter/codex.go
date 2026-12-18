package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

type codexPendingReq struct {
	rpcID       json.RawMessage
	method      string
	permissions json.RawMessage // for item/permissions/requestApproval
	questionIDs []string        // for item/tool/requestUserInput
}

// CodexAdapter drives `codex app-server --listen stdio://` over v2 JSON-RPC.
type CodexAdapter struct {
	mu              sync.Mutex
	cmd             *exec.Cmd
	stdin           io.WriteCloser
	peer            *rpcPeer
	launchGen       uint64
	fallbackAllowed bool
	stderrBuf       *ringBuffer
	threadID        string
	activeTurnID    string
	completedTurns  map[string]struct{}
	repliedItems    map[string]struct{}
	model           string
	effort          string
	background      codexBackground
	bus             *eventBus
	closing         atomic.Bool

	reqMu   sync.Mutex
	pending map[string]codexPendingReq
}

func NewCodexAdapter() *CodexAdapter {
	return &CodexAdapter{
		bus:       newEventBus(core.HarnessCodex),
		stderrBuf: newRingBuffer(8192),
		pending:   make(map[string]codexPendingReq),
		background: codexBackground{
			commands: make(map[string]codexCommand),
			agents:   make(map[string]core.SubagentInfo),
		},
	}
}

func (c *CodexAdapter) Harness() core.Harness     { return core.HarnessCodex }
func (c *CodexAdapter) Events() <-chan core.Event { return c.bus.Events() }

func (c *CodexAdapter) emit(ev core.Event) {
	c.bus.Emit(ev)
}

func (c *CodexAdapter) emitMany(evs ...core.Event) {
	c.bus.EmitMany(evs...)
}

func (c *CodexAdapter) launch(ctx context.Context, opts StartOptions) error {
	bin := opts.BinaryPath
	customBin := bin != ""
	if bin == "" {
		bin = resolveBinary("codex")
	}

	// Prefer reusing Codex's shared background app-server daemon via `app-server proxy`
	// so native `codex` and `dxh` share one backend process and serialize writes safely.
	if !customBin {
		c.mu.Lock()
		c.fallbackAllowed = true
		c.mu.Unlock()
		proxyCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		err := c.launchArgs(proxyCtx, bin, []string{"app-server", "proxy"}, opts)
		cancel()
		c.mu.Lock()
		c.fallbackAllowed = false
		c.mu.Unlock()
		if err == nil {
			return nil
		}
		if errors.Is(err, ErrHarnessNotInstalled) {
			return err // same binary for the fallback: no point trying it
		}
		// Reset stderr buffer safely before falling back to standalone stdio server.
		c.stderrBuf.Reset()
	}

	return c.launchArgs(ctx, bin, []string{"app-server", "--listen", "stdio://"}, opts)
}

func (c *CodexAdapter) launchArgs(ctx context.Context, bin string, args []string, opts StartOptions) error {
	cmd := exec.Command(bin, args...)
	cmd.WaitDelay = processWaitDelay
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	applyEnv(cmd, opts.Env)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("codex stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("codex stdout pipe: %w", err)
	}
	cmd.Stderr = c.stderrBuf

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start codex %s: %w", strings.Join(args, " "), classifyStartErr(bin, err))
	}

	c.mu.Lock()
	c.launchGen++
	gen := c.launchGen
	c.cmd = cmd
	c.stdin = stdin
	c.mu.Unlock()

	peer := newRPCPeer(stdout, stdin, opts.RawLog, c.onNotify, c.onRequest, func(exitErr error) {
		c.onExitGen(gen, exitErr)
	})
	c.mu.Lock()
	c.peer = peer
	c.mu.Unlock()

	initParams := map[string]any{
		"clientInfo": map[string]any{
			"name":    "dxh",
			"title":   "Dexian Harness",
			"version": core.Version,
		},
		"capabilities": map[string]any{
			"experimentalApi": true,
		},
	}
	var initRes json.RawMessage
	if err := peer.Call(ctx, "initialize", initParams, &initRes); err != nil {
		_ = c.stopProcessOnly()
		return fmt.Errorf("codex initialize: %w (stderr: %s)", err, c.stderrBuf.Tail(400))
	}
	if err := peer.Notify("initialized", nil); err != nil {
		_ = c.stopProcessOnly()
		return fmt.Errorf("codex initialized notify: %w", err)
	}
	return nil
}

// stopProcessOnly kills a failed launch attempt without closing the adapter's events channel
// so launch() can cleanly fall back from proxy mode to standalone stdio mode.
func (c *CodexAdapter) stopProcessOnly() error {
	c.mu.Lock()
	c.launchGen++ // invalidate any in-flight onExit from the aborted attempt
	stdin := c.stdin
	cmd := c.cmd
	c.stdin = nil
	c.cmd = nil
	c.peer = nil
	c.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	return nil
}

func codexPermissionParams(perms core.ProviderPermissions) (approvalPolicy, sandbox string) {
	norm := discover.ProfileFor(core.HarnessCodex).NormalizePermissions(perms)
	return norm.NativeMode, norm.Sandbox
}

func (c *CodexAdapter) Start(ctx context.Context, opts StartOptions) (string, error) {
	if err := c.launch(ctx, opts); err != nil {
		return "", err
	}
	approvalPolicy, sandbox := codexPermissionParams(opts.Permissions)
	params := map[string]any{
		"approvalPolicy": approvalPolicy,
		"sandbox":        sandbox,
	}
	if opts.Cwd != "" {
		params["cwd"] = opts.Cwd
	}
	if opts.Model != "" {
		params["model"] = opts.Model
	}

	var res struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort"`
	}
	if err := c.peer.Call(ctx, "thread/start", params, &res); err != nil {
		_ = c.Close()
		return "", fmt.Errorf("codex thread/start: %w (stderr: %s)", err, c.stderrBuf.Tail(400))
	}
	if res.Thread.ID == "" {
		_ = c.Close()
		return "", errors.New("codex thread/start returned empty thread.id")
	}

	effModel := opts.Model
	if effModel == "" {
		effModel = strings.TrimSpace(res.Model)
	}
	effEffort := opts.Effort
	if effEffort == "" {
		effEffort = strings.TrimSpace(res.ReasoningEffort)
	}

	c.mu.Lock()
	c.threadID = res.Thread.ID
	c.model = opts.Model
	c.effort = opts.Effort
	c.mu.Unlock()

	c.emit(core.Event{Type: core.EventSessionReady, SessionID: res.Thread.ID, Model: effModel, Effort: effEffort})
	c.emit(core.Event{Type: core.EventStateChanged, State: core.StateIdle})
	return res.Thread.ID, nil
}

// SetModelEffort updates the model and reasoning effort used on subsequent turns.
func (c *CodexAdapter) SetModelEffort(_ context.Context, model, effort string) error {
	c.mu.Lock()
	c.model = model
	c.effort = effort
	tid := c.threadID
	c.mu.Unlock()
	c.emit(core.Event{Type: core.EventSessionReady, SessionID: tid, Model: model, Effort: effort})
	return nil
}

func (c *CodexAdapter) Resume(ctx context.Context, sessionID string, opts StartOptions) error {
	if err := c.launch(ctx, opts); err != nil {
		return err
	}
	// Resume may replay live notifications before the RPC reply arrives.
	c.mu.Lock()
	c.threadID = sessionID
	c.mu.Unlock()
	approvalPolicy, sandbox := codexPermissionParams(opts.Permissions)
	params := map[string]any{
		"threadId":       sessionID,
		"approvalPolicy": approvalPolicy,
		"sandbox":        sandbox,
	}
	if opts.Cwd != "" {
		params["cwd"] = opts.Cwd
	}
	var res struct {
		Thread struct {
			ID     string `json:"id"`
			Status struct {
				Type string `json:"type"`
			} `json:"status"`
			Turns []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"turns"`
		} `json:"thread"`
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoningEffort"`
	}
	if err := c.peer.Call(ctx, "thread/resume", params, &res); err != nil {
		_ = c.Close()
		if isCodexMissingThreadErr(err) {
			// Classify from the RPC error itself, never the stderr tail (unrelated log lines
			// containing "not found" must not trigger a fresh-thread fallback).
			return fmt.Errorf("codex thread/resume %s: %w: %v", sessionID, ErrSessionNotFound, err)
		}
		return fmt.Errorf("codex thread/resume %s: %w (stderr: %s)", sessionID, err, c.stderrBuf.Tail(400))
	}
	tid := res.Thread.ID
	if tid == "" {
		tid = sessionID
	}
	effModel := opts.Model
	if effModel == "" {
		effModel = strings.TrimSpace(res.Model)
	}
	effEffort := opts.Effort
	if effEffort == "" {
		effEffort = strings.TrimSpace(res.ReasoningEffort)
	}

	// The shared app-server may still be running a turn on this thread (dxh restarted
	// mid-turn). Adopt it so the next prompt steers into it rather than colliding with it via
	// turn/start. Only a live ("active") thread counts: a rollout left mid-turn by a crash can
	// list an inProgress turn that nothing is running any more.
	liveTurn := ""
	if res.Thread.Status.Type == "active" {
		for i := len(res.Thread.Turns) - 1; i >= 0; i-- {
			if res.Thread.Turns[i].Status == "inProgress" {
				liveTurn = res.Thread.Turns[i].ID
				break
			}
		}
	}

	c.mu.Lock()
	c.threadID = tid
	c.model = opts.Model
	c.effort = opts.Effort
	if liveTurn != "" && c.activeTurnID == "" {
		if _, done := c.completedTurns[liveTurn]; !done {
			c.activeTurnID = liveTurn
		}
	}
	state := core.StateIdle
	if c.activeTurnID != "" {
		state = core.StateRunning
	}
	c.emitMany(
		core.Event{Type: core.EventSessionReady, SessionID: tid, Model: effModel, Effort: effEffort},
		core.Event{Type: core.EventStateChanged, State: state},
	)
	c.mu.Unlock()

	c.restoreCodexTerminals(ctx, tid)
	return nil
}

// HasActiveTurn reports whether a turn is in flight (e.g. one adopted on Resume).
func (c *CodexAdapter) HasActiveTurn() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeTurnID != ""
}

func (c *CodexAdapter) Prompt(ctx context.Context, text string) error {
	return c.PromptMultimodal(ctx, text, nil)
}

func (c *CodexAdapter) PromptMultimodal(ctx context.Context, text string, attachments []core.Attachment) error {
	c.mu.Lock()
	tid := c.threadID
	turnID := c.activeTurnID
	peer := c.peer
	model := c.model
	effort := c.effort
	c.mu.Unlock()
	if peer == nil || tid == "" || c.closing.Load() || peer.IsClosed() {
		return errors.New("codex adapter not running")
	}

	input := make([]map[string]any, 0, len(attachments)+1)
	for _, att := range attachments {
		if strings.TrimSpace(att.Path) != "" {
			input = append(input, map[string]any{
				"type": "localImage",
				"path": att.Path,
			})
		}
	}
	if strings.TrimSpace(text) != "" || len(input) == 0 {
		input = append(input, map[string]any{"type": "text", "text": text})
	}

	// If a turn is already in flight, use Codex's native turn/steer RPC to inject the
	// follow-up right after the active tool call without cancelling the turn.
	if turnID != "" {
		steerParams := map[string]any{
			"threadId":       tid,
			"expectedTurnId": turnID,
			"input":          input,
		}
		steerErr := peer.Call(ctx, "turn/steer", steerParams, nil)
		if steerErr == nil {
			return nil
		}
		if peer.IsClosed() {
			return errors.New("codex rpc connection closed")
		}
		if !codexTurnGone(steerErr) {
			// Codex refused to steer a turn that is still running (e.g. not steerable right
			// now, or the call timed out). Starting a new turn would fail and make the
			// manager reconnect — killing the running work — so report "busy" instead.
			return fmt.Errorf("codex turn/steer: %w: %v", ErrTurnBusy, steerErr)
		}
		// The turn just completed before steer arrived: clear the stale turnID and fall
		// through to turn/start.
		c.mu.Lock()
		if c.activeTurnID == turnID {
			c.activeTurnID = ""
		}
		c.mu.Unlock()
	}

	params := map[string]any{
		"threadId": tid,
		"input":    input,
	}
	if model != "" {
		params["model"] = model
	}
	if effort != "" {
		params["effort"] = effort
	}
	var res struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := peer.Call(ctx, "turn/start", params, &res); err != nil {
		return fmt.Errorf("codex turn/start: %w", err)
	}
	c.mu.Lock()
	if _, done := c.completedTurns[res.Turn.ID]; !done && c.activeTurnID == "" {
		c.activeTurnID = res.Turn.ID
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	}
	c.mu.Unlock()
	return nil
}

func (c *CodexAdapter) Cancel(ctx context.Context) error {
	c.mu.Lock()
	tid := c.threadID
	turnID := c.activeTurnID
	peer := c.peer
	c.mu.Unlock()
	if peer == nil || tid == "" || peer.IsClosed() {
		return errors.New("codex adapter not running")
	}
	if turnID == "" {
		return nil
	}
	if err := peer.Call(ctx, "turn/interrupt", map[string]any{
		"threadId": tid,
		"turnId":   turnID,
	}, nil); err != nil {
		return err
	}
	// The daemon can keep background terminals after the foreground turn ends.
	c.restoreCodexTerminals(ctx, tid)
	return nil
}

func (c *CodexAdapter) Respond(ctx context.Context, decision core.InputDecision) error {
	c.reqMu.Lock()
	req, ok := c.pending[decision.RequestID]
	if ok {
		delete(c.pending, decision.RequestID)
	}
	c.reqMu.Unlock()
	if !ok {
		return fmt.Errorf("%w: codex request %q", ErrNoPendingRequest, decision.RequestID)
	}

	var err error
	switch req.method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		d := "decline"
		switch decision.Action {
		case "allow_once":
			d = "accept"
		case "allow_always":
			d = "acceptForSession"
		case "cancel":
			d = "cancel"
		default:
			d = "decline"
		}
		err = c.peer.ReplyResult(req.rpcID, map[string]any{"decision": d})

	case "item/permissions/requestApproval":
		if decision.Action == "allow_once" || decision.Action == "allow_always" {
			scope := "turn"
			if decision.Action == "allow_always" {
				scope = "session"
			}
			err = c.peer.ReplyResult(req.rpcID, map[string]any{
				"permissions": req.permissions,
				"scope":       scope,
			})
		} else {
			err = c.peer.ReplyResult(req.rpcID, map[string]any{
				"permissions": map[string]any{},
			})
		}

	case "item/tool/requestUserInput":
		answers := map[string]any{}
		fallback := decision.Text
		if fallback == "" {
			fallback = decision.OptionID
		}
		for _, qid := range req.questionIDs {
			ans := fallback
			if decision.Answers != nil {
				if v, ok := decision.Answers[qid]; ok && v != "" {
					ans = v
				}
			}
			answers[qid] = map[string]any{"answers": []string{ans}}
		}
		err = c.peer.ReplyResult(req.rpcID, map[string]any{"answers": answers})

	default:
		err = c.peer.ReplyError(req.rpcID, -32601, "unhandled codex request method: "+req.method)
	}
	if err != nil {
		// Not delivered: keep the request answerable, so the caller can show it again.
		c.reqMu.Lock()
		c.pending[decision.RequestID] = req
		c.reqMu.Unlock()
		return err
	}

	c.mu.Lock()
	if c.activeTurnID != "" {
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	} else {
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateIdle})
	}
	c.mu.Unlock()
	return err
}

func (c *CodexAdapter) isOtherThread(threadID string) bool {
	if threadID == "" {
		return false
	}
	c.mu.Lock()
	main := c.threadID
	c.mu.Unlock()
	return main != "" && threadID != main
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (c *CodexAdapter) onNotify(method string, params json.RawMessage) {
	switch method {
	case "turn/started":
		var p struct {
			ThreadID      string `json:"threadId"`
			ThreadIDSnake string `json:"thread_id"`
			Turn          struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &p) != nil || p.Turn.ID == "" {
			return
		}
		tid := firstNonEmpty(p.ThreadID, p.ThreadIDSnake)
		c.mu.Lock()
		if tid != "" && c.threadID != "" && tid != c.threadID {
			c.mu.Unlock()
			return
		}
		c.activeTurnID = p.Turn.ID
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
		c.mu.Unlock()

	case "item/agentMessage/delta":
		var p struct {
			ThreadID      string `json:"threadId"`
			ThreadIDSnake string `json:"thread_id"`
			TurnID        string `json:"turnId"`
			ItemID        string `json:"itemId"`
			Delta         string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil && p.Delta != "" {
			if c.isOtherThread(firstNonEmpty(p.ThreadID, p.ThreadIDSnake)) {
				return
			}
			c.mu.Lock()
			if _, done := c.completedTurns[p.TurnID]; !done {
				if p.ItemID != "" && strings.TrimSpace(p.Delta) != "" {
					c.markRepliedItemLocked(p.ItemID)
				}
				c.emit(core.Event{Type: core.EventTextDelta, Text: p.Delta})
			}
			c.mu.Unlock()
		}

	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		var p struct {
			ThreadID      string `json:"threadId"`
			ThreadIDSnake string `json:"thread_id"`
			Delta         string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil && p.Delta != "" {
			if c.isOtherThread(firstNonEmpty(p.ThreadID, p.ThreadIDSnake)) {
				return
			}
			c.emit(core.Event{Type: core.EventThinkDelta, Text: p.Delta})
		}

	case "turn/plan/updated":
		var p struct {
			ThreadID      string `json:"threadId"`
			ThreadIDSnake string `json:"thread_id"`
		}
		_ = json.Unmarshal(params, &p)
		if c.isOtherThread(firstNonEmpty(p.ThreadID, p.ThreadIDSnake)) {
			return
		}
		if steps := parseStepsJSON(params); len(steps) > 0 {
			c.emit(core.Event{Type: core.EventPlanUpdate, Steps: steps})
		}

	case "item/started":
		c.handleItemEvent(params, core.ToolRunning)

	case "item/completed":
		c.handleItemEvent(params, core.ToolCompleted)

	case "thread/status/changed", "thread/closed":
		var p struct {
			ThreadID string `json:"threadId"`
			Status   struct {
				Type string `json:"type"`
			} `json:"status"`
		}
		if json.Unmarshal(params, &p) == nil {
			switch p.Status.Type {
			case "idle", "notLoaded", "systemError":
				c.removeCodexAgent(p.ThreadID)
			default:
				if method == "thread/closed" {
					c.removeCodexAgent(p.ThreadID)
				}
			}
		}

	case "turn/completed":
		var p struct {
			ThreadID      string `json:"threadId"`
			ThreadIDSnake string `json:"thread_id"`
			Turn          struct {
				ID     string          `json:"id"`
				Status string          `json:"status"`
				Error  json.RawMessage `json:"error"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}

		tid := firstNonEmpty(p.ThreadID, p.ThreadIDSnake)
		c.mu.Lock()
		if tid != "" && c.threadID != "" && tid != c.threadID {
			c.mu.Unlock()
			return
		}
		c.promoteCodexCommandsLocked(p.Turn.ID)
		if p.Turn.ID != "" {
			if _, done := c.completedTurns[p.Turn.ID]; done {
				c.mu.Unlock()
				return
			}
			if c.completedTurns == nil || len(c.completedTurns) >= 64 {
				c.completedTurns = make(map[string]struct{})
			}
			c.completedTurns[p.Turn.ID] = struct{}{}
			if c.activeTurnID != "" && c.activeTurnID != p.Turn.ID {
				c.mu.Unlock()
				return
			}
		}
		c.activeTurnID = ""
		clear(c.repliedItems)

		errStr := ""
		if len(p.Turn.Error) > 0 && string(p.Turn.Error) != "null" {
			// Same parsing as the "error" notification, so the manager's de-dup sees one
			// message instead of a raw-JSON error shown twice.
			if errStr = codexErrorMessage(p.Turn.Error); errStr == "" {
				errStr = strings.TrimSpace(string(p.Turn.Error))
			}
		}
		if p.Turn.Status == "failed" && errStr == "" {
			errStr = "Codex turn failed."
		}
		var note string
		if p.Turn.Status == "interrupted" {
			note = "Turn interrupted."
		}
		nextState := core.StateIdle
		if errStr != "" {
			nextState = core.StateError
		}
		c.emitMany(
			core.Event{Type: core.EventTurnDone, Error: errStr, Text: note},
			core.Event{Type: core.EventStateChanged, State: nextState},
		)
		c.mu.Unlock()

	case "account/rateLimits/updated":
		if u, ok := discover.ParseCodexRateLimitsJSON(params); ok {
			u.Source = "codex stream"
			c.emit(core.Event{Type: core.EventUsage, Usage: &u})
		}

	case "error":
		var p struct {
			ThreadID  string          `json:"threadId"`
			WillRetry bool            `json:"willRetry"`
			Error     json.RawMessage `json:"error"`
			Message   string          `json:"message"`
		}
		_ = json.Unmarshal(params, &p)
		c.mu.Lock()
		mainThread := c.threadID
		c.mu.Unlock()
		if p.ThreadID != "" && mainThread != "" && p.ThreadID != mainThread {
			return // a subagent's / other thread's error, not this session's
		}
		if p.WillRetry {
			return // transient ("Reconnecting… 1/5"); Codex retries on its own
		}
		msg := codexErrorMessage(p.Error)
		if msg == "" {
			msg = strings.TrimSpace(p.Message)
		}
		if msg == "" {
			msg = strings.TrimSpace(string(params))
		}
		c.emit(core.Event{Type: core.EventError, Error: msg})
	}
}

// codexErrorMessage extracts the human-readable message from Codex's error shapes
// ({"message":…}, {"error":{"message":…}}, a bare string); "" if there is none.
func codexErrorMessage(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return strings.TrimSpace(str)
	}
	var obj struct {
		Message string `json:"message"`
		Error   *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if m := strings.TrimSpace(obj.Message); m != "" {
			return m
		}
		if obj.Error != nil {
			return strings.TrimSpace(obj.Error.Message)
		}
	}
	return ""
}

type codexItemEvent struct {
	ThreadID      string `json:"threadId"`
	ThreadIDSnake string `json:"thread_id"`
	TurnID        string `json:"turnId"`
	Item          struct {
		ID             string `json:"id"`
		Type           string `json:"type"`
		Text           string `json:"text"`
		Command        string `json:"command"`
		Tool           string `json:"tool"`
		Server         string `json:"server"`
		Query          string `json:"query"`
		Status         string `json:"status"`
		Source         string `json:"source"`
		ProcessID      string `json:"processId"`
		Kind           string `json:"kind"`
		AgentThreadID  string `json:"agentThreadId"`
		AgentPath      string `json:"agentPath"`
		SenderThreadID string `json:"senderThreadId"`
		AgentStates    map[string]struct {
			Status string `json:"status"`
		} `json:"agentsStates"`
	} `json:"item"`
}

func (c *CodexAdapter) handleItemEvent(params json.RawMessage, status core.ToolStatus) {
	var p codexItemEvent
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	p.ThreadID = firstNonEmpty(p.ThreadID, p.ThreadIDSnake)
	if c.isOtherThread(p.ThreadID) {
		return
	}
	switch p.Item.Type {
	case "agentMessage":
		if status != core.ToolCompleted || strings.TrimSpace(p.Item.Text) == "" {
			return
		}
		c.mu.Lock()
		_, replied := c.repliedItems[p.Item.ID]
		_, done := c.completedTurns[p.TurnID]
		if !replied && !done {
			if p.Item.ID != "" {
				c.markRepliedItemLocked(p.Item.ID)
			}
			c.emit(core.Event{Type: core.EventTextDelta, Text: p.Item.Text})
		}
		c.mu.Unlock()
	case "commandExecution":
		c.trackCodexCommand(p, status == core.ToolRunning)
		if strings.EqualFold(p.Item.Status, "failed") || strings.EqualFold(p.Item.Status, "declined") {
			status = core.ToolFailed
		}
		c.emit(core.Event{
			Type:      core.EventToolActivity,
			ToolID:    p.Item.ID,
			ToolName:  "shell",
			ToolInfo:  p.Item.Command,
			ToolState: status,
		})
	case "subAgentActivity", "collabAgentToolCall":
		c.trackCodexAgents(p, status == core.ToolRunning)
	case "fileChange":
		if strings.EqualFold(p.Item.Status, "failed") || strings.EqualFold(p.Item.Status, "declined") {
			status = core.ToolFailed
		}
		c.emit(core.Event{
			Type:      core.EventToolActivity,
			ToolID:    p.Item.ID,
			ToolName:  "file_change",
			ToolInfo:  "applying file patch",
			ToolState: status,
		})
	case "mcpToolCall", "dynamicToolCall":
		name := p.Item.Tool
		if p.Item.Server != "" {
			name = p.Item.Server + "/" + name
		}
		c.emit(core.Event{
			Type:      core.EventToolActivity,
			ToolID:    p.Item.ID,
			ToolName:  name,
			ToolState: status,
		})
	case "webSearch":
		c.emit(core.Event{
			Type:      core.EventToolActivity,
			ToolID:    p.Item.ID,
			ToolName:  "web_search",
			ToolInfo:  p.Item.Query,
			ToolState: status,
		})
	}
}

func (c *CodexAdapter) markRepliedItemLocked(id string) {
	if c.repliedItems == nil {
		c.repliedItems = make(map[string]struct{})
	}
	c.repliedItems[id] = struct{}{}
}

func (c *CodexAdapter) onRequest(id json.RawMessage, method string, params json.RawMessage) {
	reqID := fmt.Sprintf("codex-%s", strings.Trim(string(id), "\""))

	switch method {
	case "item/commandExecution/requestApproval":
		var p struct {
			Command string `json:"command"`
			Reason  string `json:"reason"`
			Cwd     string `json:"cwd"`
		}
		_ = json.Unmarshal(params, &p)
		c.reqMu.Lock()
		c.pending[reqID] = codexPendingReq{rpcID: id, method: method}
		c.reqMu.Unlock()

		details := p.Command
		if p.Reason != "" {
			details = p.Command + " — " + p.Reason
		}
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateNeedsInput})
		c.emit(core.Event{
			Type: core.EventInputRequest,
			InputReq: &core.InputRequest{
				ID:      reqID,
				Kind:    core.InputKindPermission,
				Title:   "Approve command",
				Details: details,
				Options: defaultPermOptions(),
			},
		})

	case "item/fileChange/requestApproval":
		var p struct {
			Reason    string `json:"reason"`
			GrantRoot string `json:"grantRoot"`
		}
		_ = json.Unmarshal(params, &p)
		c.reqMu.Lock()
		c.pending[reqID] = codexPendingReq{rpcID: id, method: method}
		c.reqMu.Unlock()

		details := p.Reason
		if details == "" {
			details = p.GrantRoot
		}
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateNeedsInput})
		c.emit(core.Event{
			Type: core.EventInputRequest,
			InputReq: &core.InputRequest{
				ID:      reqID,
				Kind:    core.InputKindPermission,
				Title:   "Approve file changes",
				Details: details,
				Options: defaultPermOptions(),
			},
		})

	case "item/permissions/requestApproval":
		var p struct {
			Reason      string          `json:"reason"`
			Permissions json.RawMessage `json:"permissions"`
		}
		_ = json.Unmarshal(params, &p)
		c.reqMu.Lock()
		c.pending[reqID] = codexPendingReq{rpcID: id, method: method, permissions: p.Permissions}
		c.reqMu.Unlock()

		details := p.Reason
		if details == "" {
			details = summarizeRawJSON(p.Permissions)
		}
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateNeedsInput})
		c.emit(core.Event{
			Type: core.EventInputRequest,
			InputReq: &core.InputRequest{
				ID:      reqID,
				Kind:    core.InputKindPermission,
				Title:   "Approve permissions",
				Details: details,
				Options: defaultPermOptions(),
			},
		})

	case "item/tool/requestUserInput":
		var p struct {
			Questions []struct {
				ID       string `json:"id"`
				Header   string `json:"header"`
				Question string `json:"question"`
				IsOther  bool   `json:"isOther"`
				Options  []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
		}
		_ = json.Unmarshal(params, &p)
		qids := make([]string, 0, len(p.Questions))
		for _, q := range p.Questions {
			qids = append(qids, q.ID)
		}
		c.reqMu.Lock()
		c.pending[reqID] = codexPendingReq{rpcID: id, method: method, questionIDs: qids}
		c.reqMu.Unlock()

		title := "Agent question"
		details := ""
		var opts []core.InputOption
		var questions []core.InputQuestion
		allowTxt := true
		for i, q := range p.Questions {
			var qOpts []core.InputOption
			for _, o := range q.Options {
				qOpts = append(qOpts, core.InputOption{
					ID:          o.Label,
					Label:       o.Label,
					Description: o.Description,
					Kind:        "choice",
				})
			}
			questions = append(questions, core.InputQuestion{
				ID:        q.ID,
				Header:    q.Header,
				Question:  q.Question,
				Options:   qOpts,
				AllowText: true,
			})
			if i == 0 {
				if q.Header != "" {
					title = q.Header
				}
				details = q.Question
				opts = qOpts
			}
		}
		c.emit(core.Event{Type: core.EventStateChanged, State: core.StateNeedsInput})
		c.emit(core.Event{
			Type: core.EventInputRequest,
			InputReq: &core.InputRequest{
				ID:        reqID,
				Kind:      core.InputKindQuestion,
				Title:     title,
				Details:   details,
				Options:   opts,
				Questions: questions,
				AllowTxt:  allowTxt,
			},
		})

	default:
		_ = c.peer.ReplyError(id, -32601, "unsupported server request: "+method)
	}
}

func defaultPermOptions() []core.InputOption {
	return []core.InputOption{
		{ID: "allow_once", Label: "Allow once", Kind: "allow_once"},
		{ID: "allow_always", Label: "Allow for session", Kind: "allow_always"},
		{ID: "deny", Label: "Deny", Kind: "deny"},
	}
}

func (c *CodexAdapter) onExitGen(gen uint64, err error) {
	c.mu.Lock()
	if gen != c.launchGen || c.cmd == nil || c.fallbackAllowed {
		c.mu.Unlock()
		// Expected exit during proxy->standalone fallback or explicit Close().
		return
	}
	inTurn := c.activeTurnID != ""
	c.activeTurnID = ""
	c.mu.Unlock()
	if c.closing.Load() {
		return
	}
	tail := strings.TrimSpace(c.stderrBuf.Tail(400))
	if err != nil || inTurn || tail != "" {
		msg := "codex exited unexpectedly"
		if err != nil {
			msg = err.Error()
		}
		if tail != "" && !strings.Contains(msg, tail) {
			msg += " (" + tail + ")"
		}
		if inTurn {
			c.emitMany(
				core.Event{Type: core.EventError, Error: msg},
				core.Event{Type: core.EventTurnDone, Error: msg},
				core.Event{Type: core.EventStateChanged, State: core.StateError},
			)
		} else {
			c.emit(core.Event{Type: core.EventError, Error: msg})
		}
	}
	c.bus.Finish()
}

func (c *CodexAdapter) closeEvents() {
	c.bus.Close()
}

func (c *CodexAdapter) Close() error {
	c.closing.Store(true)
	c.mu.Lock()
	c.launchGen++
	stdin := c.stdin
	cmd := c.cmd
	c.stdin = nil
	c.cmd = nil
	c.mu.Unlock()

	stopProcess(cmd, stdin)
	c.closeEvents()
	return nil
}

// isCodexMissingThreadErr matches Codex's "thread is gone" resume errors, e.g.
// "no rollout found for thread id …" (deleted/archived thread or another machine's ID).
func isCodexMissingThreadErr(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	for _, marker := range []string{"no rollout found", "thread not found", "unknown thread", "no such thread"} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

// codexTurnGone reports whether a turn/steer error means the targeted turn is no longer
// running (so a fresh turn/start is right), as opposed to a live turn refusing the steer.
func codexTurnGone(err error) bool {
	low := strings.ToLower(err.Error())
	for _, marker := range []string{"no active turn", "no_active_turn", "expected_turn_mismatch", "turn mismatch", "turn not found", "unknown turn"} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}
