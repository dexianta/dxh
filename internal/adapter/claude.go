package adapter

import (
	"bufio"
	"context"
	"crypto/rand"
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

type claudePendingControl struct {
	requestID string
	toolName  string
	rawInput  json.RawMessage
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

	sawStreamDelta atomic.Bool
	inTurn         atomic.Bool
	closing        atomic.Bool
	reqSeq         atomic.Int64

	ctrlMu  sync.Mutex
	pending map[string]claudePendingControl
}

func NewClaudeAdapter() *ClaudeAdapter {
	return &ClaudeAdapter{
		bus:       newEventBus(core.HarnessClaude),
		stderrBuf: newRingBuffer(8192),
		pending:   make(map[string]claudePendingControl),
	}
}

func (c *ClaudeAdapter) Harness() core.Harness    { return core.HarnessClaude }
func (c *ClaudeAdapter) Events() <-chan core.Event { return c.bus.Events() }

func (c *ClaudeAdapter) emit(ev core.Event) {
	c.bus.Emit(ev)
}

func (c *ClaudeAdapter) emitMany(evs ...core.Event) {
	c.bus.EmitMany(evs...)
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
	return args
}

func (c *ClaudeAdapter) launch(opts StartOptions, sessionID string, resume bool) error {
	bin := opts.BinaryPath
	if bin == "" {
		bin = resolveBinary("claude")
	}
	args := claudeLaunchArgs(opts, sessionID, resume)

	cmd := exec.Command(bin, args...)
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	applyEnv(cmd, opts.Env)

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
		return fmt.Errorf("start claude: %w", err)
	}

	c.mu.Lock()
	c.cmd = cmd
	c.stdin = stdin
	c.rawLog = opts.RawLog
	c.sessionID = sessionID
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
	if err := c.launch(opts, sessionID, true); err != nil {
		return err
	}
	c.emit(core.Event{Type: core.EventSessionReady, SessionID: sessionID})
	c.emit(core.Event{Type: core.EventStateChanged, State: core.StateIdle})
	return nil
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
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.logRaw(">>", b)
	b = append(b, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	stdin := c.stdin
	c.mu.Unlock()
	if stdin == nil {
		return errors.New("claude adapter not started")
	}
	_, err = stdin.Write(b)
	return err
}

func (c *ClaudeAdapter) Prompt(ctx context.Context, text string) error {
	return c.PromptMultimodal(ctx, text, nil)
}

func (c *ClaudeAdapter) PromptMultimodal(ctx context.Context, text string, attachments []core.Attachment) error {
	if c.closing.Load() {
		return errors.New("claude adapter closing")
	}
	c.sawStreamDelta.Store(false)
	c.inTurn.Store(true)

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
	if err := c.writeJSON(msg); err != nil {
		c.inTurn.Store(false)
		return err
	}
	c.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	return nil
}

func (c *ClaudeAdapter) Cancel(ctx context.Context) error {
	if c.closing.Load() {
		return errors.New("claude adapter closing")
	}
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
		return fmt.Errorf("no pending claude control request %q", decision.RequestID)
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
	c.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	return err
}

func (c *ClaudeAdapter) readLoop(r io.Reader) {
	defer c.bus.Finish()

	br := bufio.NewReaderSize(r, 1024*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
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
		Type      string          `json:"type"`
		Subtype   string          `json:"subtype"`
		SessionID string          `json:"session_id"`
		Model     string          `json:"model"`
		RequestID string          `json:"request_id"`
		Request       json.RawMessage `json:"request"`
		Event         json.RawMessage `json:"event"`
		Message       json.RawMessage `json:"message"`
		RateLimitInfo json.RawMessage `json:"rate_limit_info"`
		IsError       bool            `json:"is_error"`
		Result        string          `json:"result"`
	}
	if err := json.Unmarshal(line, &env); err != nil {
		return
	}

	switch env.Type {
	case "system":
		if env.SessionID != "" || env.Model != "" {
			c.mu.Lock()
			if env.SessionID != "" {
				c.sessionID = env.SessionID
			}
			sid := c.sessionID
			c.mu.Unlock()
			c.emit(core.Event{Type: core.EventSessionReady, SessionID: sid, Model: strings.TrimSpace(env.Model)})
		}

	case "stream_event":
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
		case "content_block_delta":
			if se.Delta.Type == "text_delta" && se.Delta.Text != "" {
				c.sawStreamDelta.Store(true)
				c.emit(core.Event{Type: core.EventTextDelta, Text: se.Delta.Text})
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
		for _, blk := range m.Content {
			switch blk.Type {
			case "text":
				if !c.sawStreamDelta.Load() && blk.Text != "" {
					c.emit(core.Event{Type: core.EventTextDelta, Text: blk.Text})
				}
			case "tool_use":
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
				Type      string `json:"type"`
				ToolUseID string `json:"tool_use_id"`
				IsError   bool   `json:"is_error"`
			} `json:"content"`
		}
		if json.Unmarshal(env.Message, &m) != nil {
			return
		}
		for _, blk := range m.Content {
			if blk.Type == "tool_result" && blk.ToolUseID != "" {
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

	case "control_request":
		var req struct {
			Subtype  string          `json:"subtype"`
			ToolName string          `json:"tool_name"`
			Input    json.RawMessage `json:"input"`
		}
		if json.Unmarshal(env.Request, &req) != nil {
			return
		}
		if req.Subtype != "can_use_tool" {
			return
		}
		reqID := env.RequestID
		c.ctrlMu.Lock()
		c.pending[reqID] = claudePendingControl{
			requestID: reqID,
			toolName:  req.ToolName,
			rawInput:  req.Input,
		}
		c.ctrlMu.Unlock()

		ir := &core.InputRequest{
			ID:      reqID,
			Kind:    core.InputKindPermission,
			Title:   "Allow " + req.ToolName,
			Details: summarizeRawJSON(req.Input),
			Options: defaultPermOptions(),
		}
		if req.ToolName == "AskUserQuestion" {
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
		c.inTurn.Store(false)
		if env.SessionID != "" {
			c.mu.Lock()
			c.sessionID = env.SessionID
			c.mu.Unlock()
		}
		errStr := ""
		if env.IsError {
			errStr = strings.TrimSpace(env.Result)
			if errStr == "" {
				errStr = "claude turn failed"
			}
		}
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
	c.writeMu.Lock()
	c.mu.Lock()
	stdin := c.stdin
	cmd := c.cmd
	c.stdin = nil
	c.mu.Unlock()
	if stdin != nil {
		_ = stdin.Close()
	}
	c.writeMu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	c.closeEvents()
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
