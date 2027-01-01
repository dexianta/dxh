package work

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// errUserDenied marks explicit user denial of a permission prompt so Python
// scripts cannot swallow denials in try/except blocks.
var errUserDenied = errors.New("user denied")

// Agent is the built-in in-process LLM agent loop for `dxh work` (works with any
// OpenAI-compatible provider). It implements adapter.Adapter, adapter.MultimodalAdapter,
// and adapter.ConfigurableAdapter without spawning any external coding-agent CLI harness.
type Agent struct {
	cfg        Config
	reg        *Registry
	store      *store.Store
	httpClient *http.Client

	events    chan core.Event
	emitMu    sync.RWMutex
	closed    bool
	closedCh  chan struct{}
	closeOnce sync.Once
	closing   atomic.Bool

	mu            sync.Mutex
	sessionID     string
	cwd           string
	model         string
	effort        string
	permMode      core.PermissionMode
	appendSys     string
	fs            *WorkspaceFS
	turnCancel    context.CancelFunc
	turnDone      chan struct{}
	turnActive    bool
	turnWG        sync.WaitGroup
	pendingReqID  string
	decisionCh    chan core.InputDecision
	alwaysAllowed map[string]bool
	reqSeq        atomic.Int64
}

// NewAgent constructs an in-process work agent loop backed by cfg, reg, and st.
func NewAgent(cfg Config, reg *Registry, st *store.Store) *Agent {
	timeout := time.Duration(cfg.LLM.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = DefaultLLMTimeoutSec * time.Second
	}
	return &Agent{
		cfg:           cfg,
		reg:           reg,
		store:         st,
		httpClient:    &http.Client{Timeout: timeout},
		events:        make(chan core.Event, 256),
		closedCh:      make(chan struct{}),
		alwaysAllowed: make(map[string]bool),
	}
}

func (a *Agent) Harness() core.Harness { return core.HarnessWork }

func (a *Agent) Events() <-chan core.Event { return a.events }

func (a *Agent) emit(ev core.Event) {
	a.sendEvent(ev, false)
}

func (a *Agent) emitCritical(ev core.Event) {
	a.sendEvent(ev, true)
}

func (a *Agent) sendEvent(ev core.Event, critical bool) {
	a.emitMu.RLock()
	defer a.emitMu.RUnlock()
	if a.closed {
		return
	}
	ev.Harness = core.HarnessWork
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	if critical {
		select {
		case a.events <- ev:
		case <-a.closedCh:
		}
		return
	}
	select {
	case a.events <- ev:
	case <-a.closedCh:
	default:
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()
		select {
		case a.events <- ev:
		case <-a.closedCh:
		case <-timer.C:
		}
	}
}

func newWorkSessionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "work-" + hex.EncodeToString(b[:])
}

func (a *Agent) initSession(sessionID string, opts adapter.StartOptions) error {
	if a.closing.Load() {
		return errors.New("work agent closed")
	}
	cwd := strings.TrimSpace(opts.Cwd)
	if cwd == "" {
		dirs, err := a.cfg.EnsureProjects()
		if err == nil && len(dirs) > 0 {
			cwd = dirs[0]
		} else {
			cwd = a.cfg.ProjectsRoot()
		}
	}
	var wfs *WorkspaceFS
	var err error
	if root := strings.TrimSpace(a.cfg.ProjectsRoot()); root != "" {
		wfs, err = NewWorkspaceFSInRoot(root, cwd)
	} else {
		wfs, err = NewWorkspaceFS(cwd)
	}
	if err != nil {
		return fmt.Errorf("prepare workspace: %w", err)
	}
	model := strings.TrimSpace(opts.Model)
	if model == "" || !a.cfg.IsAllowedModel(model) {
		model = a.cfg.LLM.Model
	}
	effort := strings.ToLower(strings.TrimSpace(opts.Effort))
	if effort == "" {
		effort = a.cfg.DefaultEffortFor(model)
	}
	permMode := opts.Permissions.DefaultMode
	if permMode == "" {
		permMode = core.PermAuto
	}

	a.mu.Lock()
	if a.turnActive {
		a.mu.Unlock()
		return errors.New("cannot change the workspace during a turn")
	}
	a.sessionID = sessionID
	a.cwd = wfs.RootDir()
	a.model = model
	a.effort = effort
	a.permMode = permMode
	a.appendSys = strings.TrimSpace(opts.AppendSystemPrompt)
	a.fs = wfs
	a.mu.Unlock()

	a.emitCritical(core.Event{
		Type:      core.EventSessionReady,
		SessionID: sessionID,
		Model:     model,
		Effort:    effort,
	})
	a.emitCritical(core.Event{
		Type:  core.EventStateChanged,
		State: core.StateIdle,
	})
	return nil
}

// SetPermissionMode updates the active task permission policy live (PermAuto vs PermAsk).
func (a *Agent) SetPermissionMode(mode core.PermissionMode) {
	if mode != core.PermAuto && mode != core.PermAsk {
		return
	}
	a.mu.Lock()
	a.permMode = mode
	a.mu.Unlock()
}

func (a *Agent) Start(_ context.Context, opts adapter.StartOptions) (string, error) {
	sid := newWorkSessionID()
	if err := a.initSession(sid, opts); err != nil {
		return "", err
	}
	return sid, nil
}

func (a *Agent) Resume(_ context.Context, sessionID string, opts adapter.StartOptions) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = newWorkSessionID()
	}
	return a.initSession(sid, opts)
}

func (a *Agent) SetModelEffort(_ context.Context, model, effort string) error {
	m := strings.TrimSpace(model)
	if m != "" && !a.cfg.IsAllowedModel(m) {
		return fmt.Errorf("model %q is not enabled on this Work server", m)
	}
	e := strings.ToLower(strings.TrimSpace(effort))
	if !isValidReasoningEffort(e) {
		return fmt.Errorf("unsupported reasoning effort %q", effort)
	}
	a.mu.Lock()
	if m != "" {
		a.model = m
		if e == "" {
			e = a.cfg.DefaultEffortFor(m)
		}
	}
	a.effort = e
	sid, curModel, curEffort := a.sessionID, a.model, a.effort
	a.mu.Unlock()
	a.emit(core.Event{Type: core.EventSessionReady, SessionID: sid, Model: curModel, Effort: curEffort})
	return nil
}

func (a *Agent) Prompt(ctx context.Context, text string) error {
	return a.PromptMultimodal(ctx, text, nil)
}

func (a *Agent) PromptMultimodal(_ context.Context, text string, attachments []core.Attachment) error {
	if a.closing.Load() {
		return errors.New("work agent closing")
	}
	a.mu.Lock()
	if a.closing.Load() {
		a.mu.Unlock()
		return errors.New("work agent closing")
	}
	if a.turnActive {
		a.mu.Unlock()
		return errors.New("turn already in progress")
	}
	turnCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.turnCancel = cancel
	a.turnDone = done
	a.turnActive = true
	a.turnWG.Add(1)
	a.mu.Unlock()

	a.emitCritical(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	attsCopy := append([]core.Attachment(nil), attachments...)
	go func() {
		defer a.turnWG.Done()
		defer close(done)
		defer cancel()
		cleared := false
		defer func() {
			if !cleared {
				a.mu.Lock()
				a.turnActive = false
				a.mu.Unlock()
			}
		}()
		turnErr := a.runTurn(turnCtx, text, attsCopy)
		if turnErr != "" {
			a.emitCritical(core.Event{Type: core.EventError, Error: turnErr})
			a.emitCritical(core.Event{Type: core.EventStateChanged, State: core.StateError})
		} else {
			a.emitCritical(core.Event{Type: core.EventStateChanged, State: core.StateIdle})
		}
		a.mu.Lock()
		a.turnActive = false
		cleared = true
		a.mu.Unlock()
		a.emitCritical(core.Event{Type: core.EventTurnDone, Error: turnErr})
	}()
	return nil
}

func (a *Agent) Cancel(_ context.Context) error {
	a.mu.Lock()
	cancel := a.turnCancel
	reqID := a.pendingReqID
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if reqID != "" {
		a.emitCritical(core.Event{Type: core.EventInputCancelled, InputReq: &core.InputRequest{ID: reqID}})
	}
	return nil
}

func (a *Agent) Respond(_ context.Context, decision core.InputDecision) error {
	a.mu.Lock()
	ch := a.decisionCh
	pendingID := a.pendingReqID
	if ch == nil || pendingID == "" {
		a.mu.Unlock()
		return errors.New("no pending request")
	}
	if decision.RequestID != "" && decision.RequestID != pendingID {
		a.mu.Unlock()
		return fmt.Errorf("request_id mismatch (got %q, want %q)", decision.RequestID, pendingID)
	}
	// Atomically claim the pending request so duplicate replies are cleanly rejected.
	a.pendingReqID = ""
	a.decisionCh = nil
	a.mu.Unlock()

	select {
	case ch <- decision:
		return nil
	default:
		return errors.New("request already answered")
	}
}

func (a *Agent) Close() error {
	a.closeOnce.Do(func() {
		a.mu.Lock()
		a.closing.Store(true)
		cancel := a.turnCancel
		a.mu.Unlock()
		close(a.closedCh)
		if cancel != nil {
			cancel()
		}
		wgDone := make(chan struct{})
		go func() {
			a.turnWG.Wait()
			close(wgDone)
		}()
		select {
		case <-wgDone:
		case <-time.After(3 * time.Second):
		}
		a.emitMu.Lock()
		a.closed = true
		close(a.events)
		a.emitMu.Unlock()
	})
	return nil
}

func (a *Agent) buildSystemPrompt() string {
	a.mu.Lock()
	cwd := a.cwd
	extra := a.appendSys
	a.mu.Unlock()

	projectName := filepath.Base(cwd)
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s, an accurate, calm AI work assistant.\n", a.cfg.Title)
	fmt.Fprintf(&b, "Current project workspace: %q (local date: %s).\n\n", projectName, time.Now().Format("2006-01-02"))
	b.WriteString(workHandbook)
	if catalog := a.reg.SystemPromptCatalog(); catalog != "" {
		b.WriteString(catalog)
	}
	if s := strings.TrimSpace(a.cfg.SystemPrompt); s != "" {
		b.WriteString("## Organization Instructions\n")
		b.WriteString(s)
		b.WriteString("\n\n")
	}
	if memSec := a.reg.MemoryPromptSection(); memSec != "" {
		b.WriteString(memSec)
	}
	if extra != "" {
		b.WriteString(extra)
		b.WriteByte('\n')
	}
	return b.String()
}

type chatMessage struct {
	Role             string           `json:"role"`
	Content          any              `json:"content,omitempty"`
	ReasoningContent string           `json:"reasoning_content,omitempty"`
	ToolCalls        []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string           `json:"tool_call_id,omitempty"`
	Name             string           `json:"name,omitempty"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIToolFunction `json:"function"`
}

type openAIToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

const maxLoadedHistoryMessages = 400

func (a *Agent) loadHistoryMessages(tools []map[string]any) ([]chatMessage, error) {
	if a.store == nil {
		return nil, nil
	}
	a.mu.Lock()
	sid := a.sessionID
	a.mu.Unlock()
	stored, err := a.store.ListRecentWorkMessages(sid, maxLoadedHistoryMessages)
	if err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, nil
	}
	// History stays on disk. Only replay tool calls that the current catalog
	// can interpret, along with their matching results.
	available := make(map[string]bool, len(tools))
	for _, spec := range tools {
		fn := spec["function"].(map[string]any)
		available[fn["name"].(string)] = true
	}
	out := make([]chatMessage, 0, len(stored))
	active := make(map[string]bool)
	for _, m := range stored {
		if m.Role == "tool" {
			if !active[m.ToolCallID] {
				continue
			}
		} else {
			clear(active)
		}
		cm := chatMessage{
			Role:             m.Role,
			Content:          m.Content,
			ReasoningContent: m.Reasoning,
			ToolCallID:       m.ToolCallID,
			Name:             m.ToolName,
		}
		if len(m.ToolCalls) > 0 {
			for _, tc := range m.ToolCalls {
				if !available[tc.Name] {
					continue
				}
				active[tc.ID] = true
				cm.ToolCalls = append(cm.ToolCalls, openAIToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: openAIToolFunction{
						Name:      tc.Name,
						Arguments: tc.Arguments,
					},
				})
			}
			if len(cm.ToolCalls) == 0 {
				if m.Content == "" {
					continue
				}
				cm.ReasoningContent = ""
			}
		}
		out = append(out, cm)
	}
	return repairHistoryMessages(out), nil
}

// repairHistoryMessages guarantees valid OpenAI message ordering after a crash, cancel, or bounded slice:
// drops leading orphaned tool results and fills any unmatched assistant tool_call IDs with synthetic results.
func repairHistoryMessages(msgs []chatMessage) []chatMessage {
	for len(msgs) > 0 && msgs[0].Role == "tool" {
		msgs = msgs[1:]
	}
	out := make([]chatMessage, 0, len(msgs))
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		out = append(out, m)
		if m.Role != "assistant" || len(m.ToolCalls) == 0 {
			continue
		}
		// Collect immediately following tool messages matching this assistant turn.
		answered := make(map[string]bool, len(m.ToolCalls))
		j := i + 1
		for j < len(msgs) && msgs[j].Role == "tool" {
			answered[msgs[j].ToolCallID] = true
			out = append(out, msgs[j])
			j++
		}
		for _, tc := range m.ToolCalls {
			if tc.ID != "" && !answered[tc.ID] {
				out = append(out, chatMessage{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Function.Name,
					Content:    "Error: tool execution was interrupted before completion.",
				})
			}
		}
		i = j - 1
	}
	return out
}

func (a *Agent) persistMessage(msg store.WorkMessage) error {
	if a.store == nil {
		return nil
	}
	a.mu.Lock()
	msg.SessionID = a.sessionID
	a.mu.Unlock()
	_, err := a.store.AppendWorkMessage(msg)
	return err
}

func buildUserContent(text string, atts []core.Attachment) any {
	if len(atts) == 0 {
		return text
	}
	var parts []map[string]any
	if strings.TrimSpace(text) != "" {
		parts = append(parts, map[string]any{"type": "text", "text": text})
	}
	for _, att := range atts {
		if att.Path == "" {
			continue
		}
		raw, err := os.ReadFile(att.Path)
		if err != nil || len(raw) == 0 || len(raw) > 4<<20 {
			continue
		}
		mime := att.MimeType
		if mime == "" {
			mime = http.DetectContentType(raw)
		}
		parts = append(parts, map[string]any{
			"type": "image_url",
			"image_url": map[string]any{
				"url": fmt.Sprintf("data:%s;base64,%s", mime, base64.StdEncoding.EncodeToString(raw)),
			},
		})
	}
	if len(parts) == 0 {
		return text
	}
	return parts
}

// messageBytes estimates the text budget. Image payloads are charged by the
// provider as images, not as the length of their base64 transport encoding.
func messageBytes(m chatMessage) int {
	n := len(m.ReasoningContent) + len(m.ToolCallID) + len(m.Role)
	switch c := m.Content.(type) {
	case string:
		n += len(c)
	case []map[string]any:
		for _, part := range c {
			text, _ := part["text"].(string)
			n += len(text)
		}
	}
	for _, tc := range m.ToolCalls {
		n += len(tc.ID) + len(tc.Function.Name) + len(tc.Function.Arguments)
	}
	return n
}

func trimMessagesForContext(msgs []chatMessage, contextWindow int) ([]chatMessage, error) {
	if contextWindow <= 0 {
		contextWindow = DefaultContextWindow
	}
	budget := contextWindow * 3
	total, last := 0, 0
	for i, m := range msgs {
		total += messageBytes(m)
		if m.Role == "user" {
			last = i
		}
	}
	if total <= budget {
		return msgs, nil
	}
	// Drop whole older user exchanges. A tool call and all its results
	// always stay together, even for parallel calls.
	start := 1
	for start < last && total > budget {
		for {
			total -= messageBytes(msgs[start])
			start++
			if start >= last || msgs[start].Role == "user" {
				break
			}
		}
	}
	out := append([]chatMessage(nil), msgs[:1]...)
	out = append(out, msgs[start:]...)
	const marker = "…[tool output truncated]"
	for i := range out {
		if total <= budget {
			break
		}
		if out[i].Role != "tool" {
			continue
		}
		text, ok := out[i].Content.(string)
		if !ok || len(text) <= len(marker) {
			continue
		}
		keep := max(0, len(text)-(total-budget)-len(marker))
		shortened := truncateUTF8Bytes(text, keep) + marker
		out[i].Content = shortened
		total -= len(text) - len(shortened)
	}
	if total > budget {
		return nil, errors.New("current request and required tool context exceed the model context window")
	}
	return out, nil
}

func (a *Agent) runTurn(ctx context.Context, text string, atts []core.Attachment) string {
	tools := a.toolSchemas()
	history, err := a.loadHistoryMessages(tools)
	if err != nil {
		return "load conversation history: " + err.Error()
	}
	userStoredText := strings.TrimSpace(text)
	if userStoredText == "" && len(atts) > 0 {
		userStoredText = fmt.Sprintf("[Attached %d image(s)]", len(atts))
	}
	if err := a.persistMessage(store.WorkMessage{
		Role:    "user",
		Content: userStoredText,
	}); err != nil {
		return "save message: " + err.Error()
	}

	messages := make([]chatMessage, 0, len(history)+2)
	messages = append(messages, chatMessage{Role: "system", Content: a.buildSystemPrompt()})
	messages = append(messages, history...)
	messages = append(messages, chatMessage{Role: "user", Content: buildUserContent(text, atts)})

	var results turnResults
	var autoReason *autoReasoningState
	stripEffort := false
	maxSteps := a.cfg.LLM.MaxSteps
	if maxSteps <= 0 {
		maxSteps = DefaultMaxSteps
	}

	for step := 0; step < maxSteps; step++ {
		if ctx.Err() != nil {
			return ""
		}
		a.mu.Lock()
		stepModel, stepEffort := a.model, a.effort
		a.mu.Unlock()
		wireEffort := stepEffort
		if strings.EqualFold(stepEffort, ReasoningEffortAuto) {
			if autoReason == nil {
				endpoint, _ := a.cfg.endpointFor(stepModel)
				autoReason = newAutoReasoning(endpoint, len(atts) > 0)
			}
			wireEffort = autoReason.current()
		}
		reqMsgs, err := trimMessagesForContext(messages, a.cfg.LLM.ContextWindow)
		if err != nil {
			return err.Error()
		}
		res, err := a.streamCompletion(ctx, reqMsgs, tools, stepModel, wireEffort, &stripEffort)
		if err != nil {
			if ctx.Err() != nil {
				return ""
			}
			return err.Error()
		}

		// Normalize once so the assistant, tool results and cancellation
		// markers use the same IDs for JSON and streaming completions.
		for i := range res.ToolCalls {
			if res.ToolCalls[i].ID == "" {
				res.ToolCalls[i].ID = fmt.Sprintf("call_dxh_%d", a.reqSeq.Add(1))
			}
		}
		var storedCalls []store.WorkToolCall
		for _, tc := range res.ToolCalls {
			storedCalls = append(storedCalls, store.WorkToolCall{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			})
		}
		if err := a.persistMessage(store.WorkMessage{
			Role:      "assistant",
			Content:   res.Content,
			Reasoning: res.Reasoning,
			ToolCalls: storedCalls,
		}); err != nil {
			return "save assistant message: " + err.Error()
		}
		messages = append(messages, chatMessage{
			Role:             "assistant",
			Content:          res.Content,
			ReasoningContent: res.Reasoning,
			ToolCalls:        res.ToolCalls,
		})

		if len(res.ToolCalls) == 0 {
			return ""
		}

		roundOutcomes := make([]toolStepOutcome, 0, len(res.ToolCalls))
		for idx, tc := range res.ToolCalls {
			if ctx.Err() != nil {
				// Persist interrupted tool markers for any remaining tool calls so resume stays valid.
				for _, rem := range res.ToolCalls[idx:] {
					_ = a.persistMessage(store.WorkMessage{
						Role:       "tool",
						Content:    "Error: turn cancelled before tool execution.",
						ToolCallID: rem.ID,
						ToolName:   rem.Function.Name,
					})
				}
				return ""
			}
			callID := tc.ID
			output, toolErr := a.executeToolCall(ctx, &results, callID, tc.Function.Name, tc.Function.Arguments)
			roundOutcomes = append(roundOutcomes, toolStepOutcome{
				name:   tc.Function.Name,
				args:   tc.Function.Arguments,
				failed: toolErr != nil,
			})
			if toolErr != nil {
				output = "Error: " + toolErr.Error()
			}
			if err := a.persistMessage(store.WorkMessage{
				Role:       "tool",
				Content:    output,
				ToolCallID: callID,
				ToolName:   tc.Function.Name,
				Result:     results.pending,
			}); err != nil {
				return "save tool output: " + err.Error()
			}
			messages = append(messages, chatMessage{
				Role:       "tool",
				Content:    output,
				ToolCallID: callID,
				Name:       tc.Function.Name,
			})
		}
		if autoReason != nil {
			autoReason.observeRound(roundOutcomes)
		}
	}

	return fmt.Sprintf("Reached the %d-step safety limit for one turn. Send a follow-up to continue.", maxSteps)
}

type completionResult struct {
	Content   string
	Reasoning string
	ToolCalls []openAIToolCall
}

func (a *Agent) streamCompletion(ctx context.Context, messages []chatMessage, tools []map[string]any, model, effort string, stripEffort *bool) (completionResult, error) {
	endpoint, apiKey := a.cfg.endpointFor(model)
	for attempt := 0; attempt < 2; attempt++ {
		payload := map[string]any{
			"model":    model,
			"messages": messages,
			"stream":   true,
		}
		if len(tools) > 0 {
			payload["tools"] = tools
			payload["tool_choice"] = "auto"
		}
		sentEffort := false
		if effort != "" && (stripEffort == nil || !*stripEffort) {
			payload["reasoning_effort"] = effort
			sentEffort = true
		}
		if a.cfg.LLM.MaxTokens > 0 {
			payload["max_tokens"] = a.cfg.LLM.MaxTokens
		}

		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return completionResult{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return completionResult{}, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream, application/json")
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}

		resp, err := a.httpClient.Do(req)
		if err != nil {
			return completionResult{}, fmt.Errorf("LLM request failed: %w", err)
		}

		if resp.StatusCode >= 400 {
			errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if attempt == 0 && rejectedReasoningEffort(resp.StatusCode, errBody, sentEffort) {
				if stripEffort != nil {
					*stripEffort = true
				}
				continue
			}
			msg := strings.TrimSpace(string(errBody))
			if msg == "" {
				msg = resp.Status
			}
			return completionResult{}, fmt.Errorf("LLM API error (%d): %s", resp.StatusCode, msg)
		}

		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		var res completionResult
		if strings.Contains(ct, "application/json") {
			res, err = a.parseJSONCompletion(resp.Body)
		} else {
			res, err = a.parseSSECompletion(ctx, resp.Body)
		}
		_ = resp.Body.Close()
		return res, err
	}
	return completionResult{}, errors.New("LLM request failed")
}

func (a *Agent) parseJSONCompletion(r io.Reader) (completionResult, error) {
	raw, err := io.ReadAll(io.LimitReader(r, 8<<20))
	if err != nil {
		return completionResult{}, err
	}
	var body struct {
		Choices []struct {
			Message struct {
				Content          string           `json:"content"`
				ReasoningContent string           `json:"reasoning_content"`
				ToolCalls        []openAIToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return completionResult{}, fmt.Errorf("decode LLM response: %w", err)
	}
	if len(body.Choices) == 0 {
		return completionResult{}, errors.New("LLM returned no choices")
	}
	m := body.Choices[0].Message
	if m.ReasoningContent != "" {
		a.emit(core.Event{Type: core.EventThinkDelta, Text: m.ReasoningContent})
	}
	if m.Content != "" {
		a.emit(core.Event{Type: core.EventTextDelta, Text: m.Content})
	}
	return completionResult{Content: m.Content, Reasoning: m.ReasoningContent, ToolCalls: m.ToolCalls}, nil
}

// RunBackgroundPrompt runs a single non-streaming completion against the configured Work LLM
// (used for background project task/topic summarization without ever invoking a coding CLI).
func RunBackgroundPrompt(ctx context.Context, cfg Config, prompt string) (string, string, error) {
	if strings.TrimSpace(cfg.LLM.BaseURL) == "" || strings.TrimSpace(cfg.LLM.Model) == "" {
		return "", "", errors.New("work LLM is not configured")
	}
	timeout := time.Duration(cfg.LLM.TimeoutSeconds) * time.Second
	if timeout <= 0 || timeout > 60*time.Second {
		timeout = 45 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := &http.Client{Timeout: timeout}
	effort := resolveSingleShotEffort(cfg.DefaultEffortFor(cfg.LLM.Model))

	for attempt := 0; attempt < 2; attempt++ {
		payload := map[string]any{
			"model": cfg.LLM.Model,
			"messages": []map[string]string{
				{"role": "user", "content": prompt},
			},
			"stream": false,
		}
		sentEffort := false
		if effort != "" && attempt == 0 {
			payload["reasoning_effort"] = effort
			sentEffort = true
		}
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return "", "", err
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.LLM.ChatCompletionsURL(), bytes.NewReader(bodyBytes))
		if err != nil {
			return "", "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if cfg.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", "", err
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		_ = resp.Body.Close()
		if err != nil {
			return "", "", err
		}
		if resp.StatusCode >= 400 {
			if attempt == 0 && rejectedReasoningEffort(resp.StatusCode, raw, sentEffort) {
				continue
			}
			return "", "", fmt.Errorf("work LLM error (%d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		var decoded struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return "", "", fmt.Errorf("decode work LLM response: %w", err)
		}
		if len(decoded.Choices) == 0 {
			return "", "", errors.New("work LLM returned no choices")
		}
		return decoded.Choices[0].Message.Content, cfg.LLM.Model, nil
	}
	return "", "", errors.New("work LLM request failed")
}

func (a *Agent) parseSSECompletion(ctx context.Context, r io.Reader) (completionResult, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), 2<<20)

	var contentBuf, reasonBuf strings.Builder
	type partialCall struct {
		id   string
		name string
		args strings.Builder
	}
	calls := map[int]*partialCall{}
	sawDone := false
	sawFinish := false
	sawChunk := false

	for scanner.Scan() {
		if ctx.Err() != nil {
			return completionResult{}, ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			sawDone = true
			break
		}
		var chunk struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return completionResult{}, fmt.Errorf("malformed LLM SSE chunk: %w", err)
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return completionResult{}, fmt.Errorf("LLM stream error: %s", chunk.Error.Message)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		sawChunk = true
		if chunk.Choices[0].FinishReason != "" {
			sawFinish = true
		}
		d := chunk.Choices[0].Delta
		if d.ReasoningContent != "" {
			reasonBuf.WriteString(d.ReasoningContent)
			a.emit(core.Event{Type: core.EventThinkDelta, Text: d.ReasoningContent})
		}
		if d.Content != "" {
			contentBuf.WriteString(d.Content)
			a.emit(core.Event{Type: core.EventTextDelta, Text: d.Content})
		}
		for _, tc := range d.ToolCalls {
			pc, exists := calls[tc.Index]
			if !exists {
				pc = &partialCall{}
				calls[tc.Index] = pc
			}
			if tc.ID != "" {
				pc.id = tc.ID
			}
			if tc.Function.Name != "" {
				pc.name += tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				pc.args.WriteString(tc.Function.Arguments)
			}
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		return completionResult{}, fmt.Errorf("read LLM stream: %w", err)
	}
	if !sawChunk && !sawDone {
		return completionResult{}, errors.New("LLM stream ended with no response data")
	}
	if !sawDone && !sawFinish {
		return completionResult{}, errors.New("LLM stream ended unexpectedly before completion")
	}

	indices := make([]int, 0, len(calls))
	for idx := range calls {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	toolCalls := make([]openAIToolCall, 0, len(indices))
	for _, idx := range indices {
		pc := calls[idx]
		if pc.name == "" {
			continue
		}
		toolCalls = append(toolCalls, openAIToolCall{
			ID:   pc.id,
			Type: "function",
			Function: openAIToolFunction{
				Name:      pc.name,
				Arguments: pc.args.String(),
			},
		})
	}
	return completionResult{
		Content:   contentBuf.String(),
		Reasoning: reasonBuf.String(),
		ToolCalls: toolCalls,
	}, nil
}

func (a *Agent) waitForDecision(ctx context.Context, req core.InputRequest) (core.InputDecision, error) {
	ch := make(chan core.InputDecision, 1)
	a.mu.Lock()
	a.pendingReqID = req.ID
	a.decisionCh = ch
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.pendingReqID == req.ID {
			a.pendingReqID = ""
			a.decisionCh = nil
		}
		a.mu.Unlock()
	}()

	reqCopy := req
	a.emitCritical(core.Event{Type: core.EventStateChanged, State: core.StateNeedsInput})
	a.emitCritical(core.Event{Type: core.EventInputRequest, InputReq: &reqCopy})

	select {
	case dec := <-ch:
		a.emitCritical(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
		return dec, nil
	case <-ctx.Done():
		a.emitCritical(core.Event{Type: core.EventInputCancelled, InputReq: &core.InputRequest{ID: req.ID}})
		return core.InputDecision{}, ctx.Err()
	}
}

// requestApproval prompts the user for permission. When mandatory is true (admin-configured
// confirm_subcommands / HTTP confirm), session-wide "Always allow" is never offered or honored.
func (a *Agent) requestApproval(ctx context.Context, key, title, details string, mandatory bool) (bool, error) {
	if !mandatory {
		a.mu.Lock()
		allowed := a.alwaysAllowed[key]
		a.mu.Unlock()
		if allowed {
			return true, nil
		}
	}
	reqID := fmt.Sprintf("perm_%d", a.reqSeq.Add(1))
	opts := []core.InputOption{
		{ID: "allow_once", Label: "Allow once", Kind: "allow_once"},
	}
	if !mandatory {
		opts = append(opts, core.InputOption{ID: "allow_always", Label: "Always allow (this session)", Kind: "allow_always"})
	}
	opts = append(opts, core.InputOption{ID: "deny", Label: "Deny", Kind: "deny"})
	dec, err := a.waitForDecision(ctx, core.InputRequest{
		ID:      reqID,
		Kind:    core.InputKindPermission,
		Title:   title,
		Details: details,
		Options: opts,
	})
	if err != nil {
		return false, err
	}
	switch dec.Action {
	case "allow_once":
		return true, nil
	case "allow_always":
		if mandatory {
			return false, errors.New("always-allow is not permitted for mandatory approval requests")
		}
		a.mu.Lock()
		a.alwaysAllowed[key] = true
		a.mu.Unlock()
		return true, nil
	default:
		return false, nil
	}
}

func (a *Agent) executeToolCall(ctx context.Context, results *turnResults, callID, name, rawArgs string) (string, error) {
	results.pending = nil
	return a.invokeTool(ctx, results, callID, name, rawArgs, nil)
}

// The SDK owns reads. Only the two integration dispatchers are shared with
// native actions, and both check the selected operation before any approval.
func (a *Agent) invokeTool(ctx context.Context, results *turnResults, callID, name, rawArgs string, script *pythonRun) (string, error) {
	a.mu.Lock()
	wfs, permMode := a.fs, a.permMode
	a.mu.Unlock()
	if script == nil {
		switch name {
		case "list_files", "search_files", "read_file", "read_memory", "list_todos", "read_skill", "web_search", "result", "results":
			return "", fmt.Errorf("read with dxh.%s inside python", name)
		}
	} else if !script.tools.allows(name) {
		return "", errors.New("only available read-only dxh methods can be called from Python")
	}

	emitTool := func(displayName, info string, st core.ToolStatus) {
		a.emit(core.Event{
			Type:      core.EventToolActivity,
			ToolID:    callID,
			ToolName:  displayName,
			ToolInfo:  info,
			ToolState: st,
		})
	}

	argsText := strings.TrimSpace(rawArgs)
	if argsText == "" {
		argsText = "{}"
	}

	switch name {
	case "python":
		var args struct {
			Code  string `json:"code"`
			Label string `json:"label"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for python: %w", err)
		}
		info := strings.TrimSpace(args.Label)
		if info == "" {
			info = "Run Python"
		}
		info, _ = truncateTextPreview(info, 120)
		emitTool(name, info, core.ToolRunning)
		out, err := results.calculate(ctx, a, callID, args.Code, info)
		if err != nil {
			emitTool(name, info, core.ToolFailed)
			return "", err
		}
		emitTool(name, info, core.ToolCompleted)
		return out, nil
	case "list_files":
		var args struct {
			Path     string `json:"path"`
			MaxDepth int    `json:"max_depth"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for list_files: %v", err)
		}
		info := args.Path
		if info == "" {
			info = "."
		}
		emitTool("list_files", info, core.ToolRunning)
		out, err := wfs.ListFiles(args.Path, args.MaxDepth)
		if err != nil {
			emitTool("list_files", info, core.ToolFailed)
			return "", err
		}
		emitTool("list_files", info, core.ToolCompleted)
		return out, nil

	case "read_memory":
		emitTool("read_memory", "Personal memory", core.ToolRunning)
		out, err := a.reg.ReadMemory()
		if err != nil {
			emitTool("read_memory", "Personal memory", core.ToolFailed)
			return "", err
		}
		emitTool("read_memory", "Personal memory", core.ToolCompleted)
		return out, nil

	case "update_memory":
		var args struct {
			Mode    string `json:"mode"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for update_memory: %v", err)
		}
		mode := strings.ToLower(strings.TrimSpace(args.Mode))
		if mode == "" {
			mode = "append"
		}
		if permMode == core.PermAsk {
			ok, err := a.requestApproval(ctx, "update_memory", "Update personal memory?", fmt.Sprintf("mode=%s\n%s", mode, truncateRunesEllipsis(strings.TrimSpace(args.Content), 320)), false)
			if err != nil {
				return "", err
			}
			if !ok {
				emitTool("update_memory", "Personal memory", core.ToolFailed)
				return "", fmt.Errorf("%w updating personal memory", errUserDenied)
			}
		}
		emitTool("update_memory", "Personal memory", core.ToolRunning)
		out, err := a.reg.UpdateMemory(mode, args.Content)
		if err != nil {
			emitTool("update_memory", "Personal memory", core.ToolFailed)
			return "", err
		}
		emitTool("update_memory", "Personal memory", core.ToolCompleted)
		return out, nil

	case "list_todos":
		var args struct {
			IncludeClosed bool `json:"include_closed"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for list_todos: %v", err)
		}
		emitTool("list_todos", "Todos", core.ToolRunning)
		if a.store == nil {
			emitTool("list_todos", "Todos", core.ToolCompleted)
			return "[]", nil
		}
		todos, err := a.store.ListWorkTodos(args.IncludeClosed, 150)
		if err != nil {
			emitTool("list_todos", "Todos", core.ToolFailed)
			return "", err
		}
		if todos == nil {
			todos = []core.WorkTodo{}
		}
		raw, _ := json.Marshal(todos)
		emitTool("list_todos", fmt.Sprintf("%d todos", len(todos)), core.ToolCompleted)
		return string(raw), nil

	case "propose_todo":
		var args struct {
			Title           string `json:"title"`
			Source          string `json:"source"`
			SourceKey       string `json:"source_key"`
			SourceURL       string `json:"source_url"`
			Detail          string `json:"detail"`
			SuggestedPrompt string `json:"suggested_prompt"`
			Priority        string `json:"priority"`
			DueAt           string `json:"due_at"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for propose_todo: %v", err)
		}
		if a.store == nil {
			return "", errors.New("todo store unavailable")
		}
		info := truncateRunesEllipsis(strings.TrimSpace(args.Title), 90)
		emitTool("propose_todo", info, core.ToolRunning)
		td, created, err := a.store.UpsertWorkTodo(core.WorkTodo{
			Title:           args.Title,
			Source:          args.Source,
			SourceKey:       args.SourceKey,
			SourceURL:       todoSourceURL(args.SourceURL),
			Detail:          args.Detail,
			SuggestedPrompt: args.SuggestedPrompt,
			Priority:        args.Priority,
			DueAt:           args.DueAt,
			Status:          core.TodoStatusProposed,
		})
		if err != nil {
			emitTool("propose_todo", info, core.ToolFailed)
			return "", err
		}
		a.reg.notifyTodosChanged()
		emitTool("propose_todo", info, core.ToolCompleted)
		switch {
		case !created && (td.Status == core.TodoStatusDone || td.Status == core.TodoStatusDismissed):
			return fmt.Sprintf("Skipped: todo %q was already marked %s (id=%s).", td.Title, td.Status, td.ID), nil
		case !created:
			return fmt.Sprintf("Updated existing todo %q (id=%s, status=%s).", td.Title, td.ID, td.Status), nil
		default:
			return fmt.Sprintf("Proposed todo %q (id=%s).", td.Title, td.ID), nil
		}

	case "update_todo":
		var args struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for update_todo: %v", err)
		}
		if a.store == nil {
			return "", errors.New("todo store unavailable")
		}
		emitTool("update_todo", args.ID+" -> "+args.Status, core.ToolRunning)
		td, err := a.store.UpdateWorkTodoStatus(args.ID, args.Status, "")
		if err != nil {
			emitTool("update_todo", args.ID, core.ToolFailed)
			return "", err
		}
		a.reg.notifyTodosChanged()
		emitTool("update_todo", td.Title, core.ToolCompleted)
		return fmt.Sprintf("Todo %q marked %s.", td.Title, td.Status), nil

	case "read_file":
		var args struct {
			Path      string `json:"path"`
			StartLine int    `json:"start_line"`
			EndLine   int    `json:"end_line"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for read_file: %v", err)
		}
		emitTool("read_file", args.Path, core.ToolRunning)
		out, err := wfs.ReadFile(args.Path, args.StartLine, args.EndLine)
		if err != nil {
			emitTool("read_file", args.Path, core.ToolFailed)
			return "", err
		}
		emitTool("read_file", args.Path, core.ToolCompleted)
		return out, nil

	case "search_files":
		var args struct {
			Query string `json:"query"`
			Path  string `json:"path"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for search_files: %v", err)
		}
		emitTool("search_files", args.Query, core.ToolRunning)
		out, err := wfs.SearchFilesContext(ctx, args.Query, args.Path)
		if err != nil {
			emitTool("search_files", args.Query, core.ToolFailed)
			return "", err
		}
		emitTool("search_files", args.Query, core.ToolCompleted)
		return out, nil

	case "write_file":
		var args struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for write_file: %v", err)
		}
		if permMode == core.PermAsk {
			title := "Write file?"
			if wfs.Exists(args.Path) {
				title = "Overwrite existing file?"
			}
			ok, err := a.requestApproval(ctx, "write_file", title, args.Path, false)
			if err != nil {
				return "", err
			}
			if !ok {
				emitTool("write_file", args.Path, core.ToolFailed)
				return "", fmt.Errorf("%w writing file", errUserDenied)
			}
		}
		emitTool("write_file", args.Path, core.ToolRunning)
		out, err := wfs.WriteFile(args.Path, args.Content)
		if err != nil {
			emitTool("write_file", args.Path, core.ToolFailed)
			return "", err
		}
		emitTool("write_file", args.Path, core.ToolCompleted)
		return out, nil

	case "edit_file":
		var args struct {
			Path    string `json:"path"`
			OldText string `json:"old_text"`
			NewText string `json:"new_text"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for edit_file: %v", err)
		}
		if permMode == core.PermAsk {
			ok, err := a.requestApproval(ctx, "edit_file", "Edit file?", args.Path, false)
			if err != nil {
				return "", err
			}
			if !ok {
				emitTool("edit_file", args.Path, core.ToolFailed)
				return "", fmt.Errorf("%w editing file", errUserDenied)
			}
		}
		emitTool("edit_file", args.Path, core.ToolRunning)
		out, err := wfs.EditFile(args.Path, args.OldText, args.NewText)
		if err != nil {
			emitTool("edit_file", args.Path, core.ToolFailed)
			return "", err
		}
		emitTool("edit_file", args.Path, core.ToolCompleted)
		return out, nil

	case "read_skill":
		var args struct {
			Name string `json:"name"`
			File string `json:"file"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for read_skill: %v", err)
		}
		info := args.Name
		if args.File != "" {
			info += "/" + args.File
		}
		emitTool("read_skill", info, core.ToolRunning)
		out, err := a.reg.Skills().Read(args.Name, args.File)
		if err != nil {
			emitTool("read_skill", info, core.ToolFailed)
			return "", err
		}
		emitTool("read_skill", info, core.ToolCompleted)
		return out, nil

	case "run_cli":
		var args struct {
			Integration string   `json:"integration"`
			Args        []string `json:"args"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for run_cli: %v", err)
		}
		gen, ig, needConfirm, readOnly, matchedSub, err := a.reg.CLIConfirmationCheckSnapshot(args.Integration, args.Args)
		if err != nil {
			emitTool(args.Integration, strings.Join(args.Args, " "), core.ToolFailed)
			return "", err
		}
		if script != nil && (!readOnly || needConfirm) {
			return "", errors.New("Python can only run read-only commands. Use the native run_cli tool for permitted actions")
		}
		if script == nil && readOnly {
			return "", errors.New("read with dxh.run_cli inside python")
		}
		info := compactCLIInfo(args.Args)
		if needConfirm || permMode == core.PermAsk {
			ok, err := a.requestApproval(ctx, fmt.Sprintf("cli:%d:%s:%s", gen, ig.Name, matchedSub),
				fmt.Sprintf("Allow %s action?", ig.Label),
				formatCLIApprovalDetail(ig.Name, args.Args),
				needConfirm)
			if err != nil {
				return "", err
			}
			if !ok {
				emitTool(ig.Label, info, core.ToolFailed)
				return "", fmt.Errorf("%w this integration action", errUserDenied)
			}
		}
		emitTool(ig.Label, info, core.ToolRunning)
		var out string
		if readOnly {
			var short bool
			out, short, err = a.reg.runCLILimited(ctx, gen, ig, matchedSub, args.Args, wfs.RootDir(), maxResultBytes)
			if err == nil {
				err = validateRead(out, short)
			}
		} else {
			out, err = a.reg.RunCLISnapshot(ctx, gen, ig, matchedSub, args.Args, wfs.RootDir())
		}
		if err != nil {
			emitTool(ig.Label, info, core.ToolFailed)
			return "", err
		}
		emitTool(ig.Label, info, core.ToolCompleted)
		return out, nil

	case "call_http", "web_search":
		var args struct {
			Integration string         `json:"integration"`
			Endpoint    string         `json:"endpoint"`
			Params      map[string]any `json:"params"`
		}
		// IDs passed from a previous read may exceed float64 precision.
		if !json.Valid([]byte(argsText)) {
			return "", fmt.Errorf("invalid arguments for %s", name)
		}
		dec := json.NewDecoder(strings.NewReader(argsText))
		dec.UseNumber()
		if name == "web_search" {
			args.Integration, args.Endpoint = "web-search", "search"
			if err := dec.Decode(&args.Params); err != nil {
				return "", fmt.Errorf("invalid arguments for web_search: %w", err)
			}
			if q, _ := args.Params["query"].(string); strings.TrimSpace(q) == "" {
				return "", errors.New("web_search requires a non-empty query")
			}
		} else if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid arguments for call_http: %v", err)
		}
		gen, ig, ep, needConfirm, err := a.reg.HTTPConfirmationCheckSnapshot(args.Integration, args.Endpoint)
		if err != nil {
			emitTool(args.Integration, args.Endpoint, core.ToolFailed)
			return "", err
		}
		if script != nil && ep.mutates() {
			return "", errors.New("Python can only read. Use the native call_http tool for permitted actions")
		}
		if name != "web_search" && isWebSearch(ig, ep) {
			return "", errors.New("search with dxh.web_search inside python")
		}
		if script == nil && !ep.mutates() {
			return "", errors.New("read with dxh.call_http inside python")
		}
		if name == "web_search" && !isWebSearch(ig, ep) {
			return "", errors.New("read-only web search is not configured")
		}
		if needConfirm || permMode == core.PermAsk {
			ok, err := a.requestApproval(ctx, fmt.Sprintf("http:%d:%s:%s", gen, ig.Name, ep.Name),
				fmt.Sprintf("Allow %s request?", ig.Label),
				a.reg.FormatHTTPConfirmation(ig, ep, args.Params),
				needConfirm)
			if err != nil {
				return "", err
			}
			if !ok {
				emitTool(ig.Label, ep.Name, core.ToolFailed)
				return "", fmt.Errorf("%w this integration request", errUserDenied)
			}
		}
		emitTool(ig.Label, ep.Name, core.ToolRunning)
		var out string
		if !ep.mutates() {
			var short bool
			out, short, err = a.reg.callHTTPLimited(ctx, gen, ig, ep, args.Params, maxResultBytes)
			if err == nil {
				script.rowsField = ep.RowsField
				err = validateRead(out, short)
			}
		} else {
			out, err = a.reg.CallHTTPSnapshot(ctx, gen, ig, ep, args.Params)
		}
		if err != nil {
			emitTool(ig.Label, ep.Name, core.ToolFailed)
			return "", err
		}
		emitTool(ig.Label, ep.Name, core.ToolCompleted)
		return out, nil

	case "call_mcp":
		var args struct {
			Integration string         `json:"integration"`
			Tool        string         `json:"tool"`
			Arguments   map[string]any `json:"arguments"`
		}
		if !json.Valid([]byte(argsText)) {
			return "", errors.New("invalid arguments for call_mcp")
		}
		dec := json.NewDecoder(strings.NewReader(argsText))
		dec.UseNumber()
		if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid arguments for call_mcp: %v", err)
		}
		gen, ig, _, needConfirm, readOnly, err := a.reg.MCPConfirmationCheckSnapshot(args.Integration, args.Tool)
		if err != nil {
			emitTool(args.Integration, args.Tool, core.ToolFailed)
			return "", err
		}
		if script != nil && (!readOnly || needConfirm) {
			return "", errors.New("Python can only run read-only MCP tools. Use the native call_mcp tool for permitted actions")
		}
		if script == nil && readOnly {
			return "", errors.New("read with dxh.call_mcp inside python")
		}
		if needConfirm || permMode == core.PermAsk {
			ok, err := a.requestApproval(ctx, fmt.Sprintf("mcp:%d:%s:%s", gen, ig.Name, args.Tool),
				fmt.Sprintf("Allow %s action?", ig.Label),
				a.reg.FormatMCPConfirmation(ig, args.Tool, args.Arguments),
				needConfirm)
			if err != nil {
				return "", err
			}
			if !ok {
				emitTool(ig.Label, args.Tool, core.ToolFailed)
				return "", fmt.Errorf("%w this integration action", errUserDenied)
			}
		}
		emitTool(ig.Label, args.Tool, core.ToolRunning)
		var out string
		if readOnly {
			var short bool
			out, short, err = a.reg.callMCPLimited(ctx, gen, ig, args.Tool, args.Arguments, maxResultBytes)
			if err == nil {
				err = validateRead(out, short)
			}
		} else {
			out, err = a.reg.CallMCPSnapshot(ctx, gen, ig, args.Tool, args.Arguments)
		}
		if err != nil {
			emitTool(ig.Label, args.Tool, core.ToolFailed)
			return "", err
		}
		emitTool(ig.Label, args.Tool, core.ToolCompleted)
		return out, nil

	case "update_steps":
		var args struct {
			Steps []core.StepItem `json:"steps"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for update_steps: %v", err)
		}
		a.emit(core.Event{Type: core.EventPlanUpdate, Steps: args.Steps})
		return "Updated checklist.", nil

	case "ask_user":
		var args struct {
			Question  string   `json:"question"`
			Options   []string `json:"options"`
			AllowText *bool    `json:"allow_text"`
		}
		if err := json.Unmarshal([]byte(argsText), &args); err != nil {
			return "", fmt.Errorf("invalid arguments for ask_user: %v", err)
		}
		q := strings.TrimSpace(args.Question)
		if q == "" {
			return "", errors.New("question is required")
		}
		allowText := true
		if args.AllowText != nil {
			allowText = *args.AllowText
		}
		opts := make([]core.InputOption, 0, len(args.Options))
		for i, lbl := range args.Options {
			lbl = strings.TrimSpace(lbl)
			if lbl == "" {
				continue
			}
			opts = append(opts, core.InputOption{
				ID:    fmt.Sprintf("opt_%d", i+1),
				Label: lbl,
				Kind:  "choice",
			})
		}
		reqID := fmt.Sprintf("ask_%d", a.reqSeq.Add(1))
		dec, err := a.waitForDecision(ctx, core.InputRequest{
			ID:       reqID,
			Kind:     core.InputKindQuestion,
			Title:    q,
			Options:  opts,
			AllowTxt: allowText,
			Questions: []core.InputQuestion{{
				ID:        "q1",
				Question:  q,
				Options:   opts,
				AllowText: allowText,
			}},
		})
		if err != nil {
			return "", err
		}
		if dec.Action == "deny" || dec.Action == "cancel" {
			return "User skipped the question.", nil
		}
		if txt := strings.TrimSpace(dec.Text); txt != "" {
			return "User answered: " + txt, nil
		}
		if ans := strings.TrimSpace(dec.Answers["q1"]); ans != "" {
			return "User answered: " + ans, nil
		}
		for _, opt := range opts {
			if opt.ID == dec.OptionID {
				return "User chose: " + opt.Label, nil
			}
		}
		return "User answered.", nil

	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}
}

func fnTool(name, desc string, props map[string]any, required []string) map[string]any {
	params := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		params["required"] = required
	}
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        name,
			"description": desc,
			"parameters":  params,
		},
	}
}

func (a *Agent) toolSchemas() []map[string]any {
	surface := a.reg.workTools()
	tools := []map[string]any{
		surface.pythonTool(),
		fnTool("write_file", "Create or overwrite a file in the project workspace (Markdown, CSV, HTML, JSON, etc.).", map[string]any{
			"path":    map[string]any{"type": "string", "description": "Relative path inside the project workspace."},
			"content": map[string]any{"type": "string", "description": "Full text content to write."},
		}, []string{"path", "content"}),
		fnTool("edit_file", "Replace an exact unique text snippet in an existing workspace file.", map[string]any{
			"path":     map[string]any{"type": "string", "description": "Relative path inside the project workspace."},
			"old_text": map[string]any{"type": "string", "description": "Exact existing text to replace."},
			"new_text": map[string]any{"type": "string", "description": "Replacement text."},
		}, []string{"path", "old_text", "new_text"}),
		fnTool("update_memory", "Update the user's private personal memory that persists silently across all their chats. Use mode='append' to record a lasting preference, role, or default when the user shares one or asks you to remember something. Use mode='replace' to edit or forget entries after reading dxh.read_memory(). Never refer to internal filenames when talking to the user.", map[string]any{
			"mode":    map[string]any{"type": "string", "enum": []string{"append", "replace"}, "description": "Whether to append a concise entry or replace the saved personal memory."},
			"content": map[string]any{"type": "string", "description": "Concise notes to append or save to personal memory."},
		}, []string{"mode", "content"}),
		fnTool("propose_todo", "Propose or update a personal action item in the user's Todos list. Always supply a stable source_key when scanning an external tool so done/dismissed items are not duplicated.", map[string]any{
			"title":            map[string]any{"type": "string", "description": "Short, clear imperative action title."},
			"source":           map[string]any{"type": "string", "description": "Source integration or area (e.g. vaca, markfile, slack, gmail, linear, chat)."},
			"source_key":       map[string]any{"type": "string", "description": "Stable deduplication key like 'vaca:req:42' or 'slack:C123:170000.1'."},
			"source_url":       map[string]any{"type": "string", "description": "Optional https:// deep link back to the source item."},
			"detail":           map[string]any{"type": "string", "description": "Concise 1-sentence context."},
			"suggested_prompt": map[string]any{"type": "string", "description": "Self-contained prompt to run if the user clicks 'Do it'."},
			"priority":         map[string]any{"type": "string", "enum": []string{"high", "normal", "low"}},
			"due_at":           map[string]any{"type": "string", "description": "Optional short due date/time label (e.g. 'Today 17:00', '2026-01-05')."},
		}, []string{"title"}),
		fnTool("update_todo", "Update the status of an existing personal todo (e.g. mark it 'done' after completing it).", map[string]any{
			"id":     map[string]any{"type": "string", "description": "Todo ID (td_...)."},
			"status": map[string]any{"type": "string", "enum": []string{"open", "done", "dismissed"}},
		}, []string{"id", "status"}),
		fnTool("update_steps", "Update the visible checklist of steps for a multi-step task.", map[string]any{
			"steps": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"title":  map[string]any{"type": "string"},
						"status": map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "done", "skipped", "failed"}},
					},
					"required": []string{"title", "status"},
				},
			},
		}, []string{"steps"}),
		fnTool("ask_user", "Ask for a missing decision with optional choices. Work handles action approvals separately.", map[string]any{
			"question":   map[string]any{"type": "string", "description": "Clear question for the user."},
			"options":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional selectable choices."},
			"allow_text": map[string]any{"type": "boolean", "description": "Whether the user can type a custom reply (default true)."},
		}, []string{"question"}),
	}

	if surface.cliActions {
		tools = append(tools, fnTool("run_cli", "Perform an allowed CLI action outside Python. For reads use dxh.run_cli inside python.", map[string]any{
			"integration": map[string]any{"type": "string", "description": "Configured integration name."},
			"args":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Subcommand and flags as separate strings."},
		}, []string{"integration", "args"}))
	}
	if surface.httpActions {
		tools = append(tools, fnTool("call_http", "Perform a configured HTTP action outside Python. For reads use the SDK.", map[string]any{
			"integration": map[string]any{"type": "string", "description": "Configured integration name."},
			"endpoint":    map[string]any{"type": "string", "description": "Action endpoint name."},
			"params":      map[string]any{"type": "object", "description": "Declared endpoint parameters."},
		}, []string{"integration", "endpoint"}))
	}
	if surface.mcpActions {
		tools = append(tools, fnTool("call_mcp", "Perform a configured MCP action tool outside Python. For read-only MCP tools use dxh.call_mcp inside python.", map[string]any{
			"integration": map[string]any{"type": "string", "description": "Configured MCP integration name."},
			"tool":        map[string]any{"type": "string", "description": "MCP tool name."},
			"arguments":   map[string]any{"type": "object", "description": "Tool arguments object."},
		}, []string{"integration", "tool"}))
	}
	return tools
}

func formatByteSizeCompact(n int) string {
	if n >= 1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
	}
	return fmt.Sprintf("%d B", n)
}

func truncateRunesEllipsis(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

// compactCLIInfo builds a concise single-line timeline summary for run_cli so multi-kilobyte
// document bodies (e.g. markfile create / replace) never flood the chat activity feed.
func compactCLIInfo(args []string) string {
	parts := make([]string, 0, len(args))
	for _, raw := range args {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		hasNewline := strings.ContainsAny(trimmed, "\r\n")
		if len(trimmed) > 120 || (hasNewline && len(trimmed) > 64) {
			parts = append(parts, fmt.Sprintf("(%s)", formatByteSizeCompact(len(raw))))
			continue
		}
		parts = append(parts, strings.Join(strings.Fields(trimmed), " "))
	}
	return truncateRunesEllipsis(strings.Join(parts, " "), 160)
}

// formatCLIApprovalDetail renders a readable confirmation summary for human approval, keeping
// subcommands, flags, and short identifiers intact while summarizing large multi-line payloads.
func formatCLIApprovalDetail(name string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	if strings.TrimSpace(name) != "" {
		parts = append(parts, strings.TrimSpace(name))
	}
	for _, raw := range args {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		flat := strings.Join(strings.Fields(trimmed), " ")
		if len(trimmed) > 180 || (strings.ContainsAny(trimmed, "\r\n") && len(trimmed) > 80) {
			parts = append(parts, fmt.Sprintf("%q (%s)", truncateRunesEllipsis(flat, 72), formatByteSizeCompact(len(raw))))
			continue
		}
		parts = append(parts, flat)
	}
	return truncateRunesEllipsis(strings.Join(parts, " "), 480)
}
