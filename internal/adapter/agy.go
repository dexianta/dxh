package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

type agyPendingPerm struct {
	rpcID      json.RawMessage
	toolCallID string
	options    []acpPermOption
	isQuestion bool
	questions  []core.InputQuestion
}

type agyPendingQuestion struct {
	toolCallID    string
	reqID         string
	questions     []core.InputQuestion
	bufferedText  strings.Builder
	awaitingReply bool
	emitted       bool
}

type acpPermOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// AgyAdapter drives `agy acp` over ACP v1 JSON-RPC stdio.
type AgyAdapter struct {
	mu        sync.Mutex
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	peer      *rpcPeer
	stderrBuf *ringBuffer
	// stderrR is our read end of agy's stderr pipe; stderrDone closes once it hits EOF, so a
	// crash report can include everything agy wrote before dying.
	stderrR    *os.File
	stderrDone chan struct{}
	sessionID  string
	// curModel / curEffort are what agy is actually running (normalized), so a rejected
	// switch can report the real model instead of the requested one. Guarded by mu.
	curModel  string
	curEffort string
	bus       *eventBus
	closing   atomic.Bool

	permMu  sync.Mutex
	pending map[string]agyPendingPerm

	qMu             sync.Mutex
	pendingQuestion *agyPendingQuestion
	answeredQIDs    map[string]bool
	replaying       atomic.Bool
	turnHadText     atomic.Bool
	promptMu        sync.Mutex
	promptGate      writeGate
	promptGen       uint64
	promptDone      <-chan struct{}
	turnActive      bool // a session/prompt is in flight (guarded by promptMu)
}

// agyStderrDrainTimeout bounds how long a crash report waits for agy's stderr to drain
// (a child that inherited stderr can keep it open indefinitely).
const agyStderrDrainTimeout = 500 * time.Millisecond

func NewAgyAdapter() *AgyAdapter {
	return &AgyAdapter{
		bus:          newEventBus(core.HarnessAgy),
		stderrBuf:    newRingBuffer(8192),
		pending:      make(map[string]agyPendingPerm),
		answeredQIDs: make(map[string]bool),
	}
}

func (a *AgyAdapter) Harness() core.Harness     { return core.HarnessAgy }
func (a *AgyAdapter) Events() <-chan core.Event { return a.bus.Events() }
func (a *AgyAdapter) SessionID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessionID
}

func (a *AgyAdapter) emit(ev core.Event) {
	a.bus.Emit(ev)
}

func (a *AgyAdapter) emitMany(evs ...core.Event) {
	a.bus.EmitMany(evs...)
}

func agyLaunchArgs(perms core.ProviderPermissions) []string {
	norm := discover.ProfileFor(core.HarnessAgy).NormalizePermissions(perms)
	args := []string{"acp", "--stdio"}
	if norm.NativeMode == "bypass" {
		args = append(args, "--dangerously-skip-permissions")
	}
	if norm.Sandbox == "sandbox" {
		args = append(args, "--sandbox")
	}
	return args
}

func (a *AgyAdapter) launch(ctx context.Context, opts StartOptions) error {
	bin := harnessBinary("agy", opts)
	args := agyLaunchArgs(opts.Permissions)
	cmd := exec.Command(bin, args...)
	cmd.WaitDelay = processWaitDelay
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	applyEnv(cmd, opts.BaseEnv, opts.Env)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("agy stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("agy stdout pipe: %w", err)
	}
	// Own the stderr pipe (instead of letting exec copy it) so we can tell when agy's
	// stderr has fully drained after a crash.
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("agy stderr pipe: %w", err)
	}
	cmd.Stderr = stderrW

	if err := cmd.Start(); err != nil {
		_ = stderrR.Close()
		_ = stderrW.Close()
		return fmt.Errorf("start agy acp: %w", classifyStartErr(bin, err))
	}
	_ = stderrW.Close()
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		_, _ = io.Copy(a.stderrBuf, stderrR)
	}()

	a.mu.Lock()
	a.cmd = cmd
	a.stdin = stdin
	a.stderrR = stderrR
	a.stderrDone = stderrDone
	a.mu.Unlock()

	a.peer = newRPCPeer(stdout, stdin, opts.RawLog, a.onNotify, a.onRequest, a.onExit)

	initParams := map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs": map[string]any{
				"readTextFile":  false,
				"writeTextFile": false,
			},
		},
		"clientInfo": map[string]any{
			"name":    "dxh",
			"version": core.Version,
		},
	}
	var initRes json.RawMessage
	if err := a.peer.Call(ctx, "initialize", initParams, &initRes); err != nil {
		_ = a.Close()
		return fmt.Errorf("agy initialize: %w (stderr: %s)", err, a.stderrBuf.Tail(400))
	}
	return nil
}

func (a *AgyAdapter) Start(ctx context.Context, opts StartOptions) (string, error) {
	if err := a.launch(ctx, opts); err != nil {
		return "", err
	}
	cwd := opts.Cwd
	if cwd == "" {
		cwd = "."
	}
	var rawRes json.RawMessage
	params := map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	}
	if err := a.peer.Call(ctx, "session/new", params, &rawRes); err != nil {
		_ = a.Close()
		return "", fmt.Errorf("agy session/new: %w (stderr: %s)", err, a.stderrBuf.Tail(400))
	}
	sid, curModel, curEffort := parseAgySessionMeta(rawRes)
	if sid == "" {
		_ = a.Close()
		return "", errors.New("agy session/new returned empty sessionId")
	}

	a.mu.Lock()
	a.sessionID = sid
	a.mu.Unlock()

	curModel, curEffort, note := a.applyRequestedModel(ctx, sid, opts, curModel, curEffort)
	a.emit(core.Event{Type: core.EventSessionReady, SessionID: sid, Model: curModel, Effort: curEffort})
	if note != "" {
		a.emit(core.Event{Type: core.EventSystemNote, Text: note})
	}
	a.emit(core.Event{Type: core.EventStateChanged, State: core.StateIdle})
	return sid, nil
}

// applyRequestedModel applies opts' model/effort (if any) to a freshly created or loaded
// session whose own metadata reported sessModel/sessEffort. It returns the model/effort agy
// is actually running and, if the switch was rejected, a note explaining it.
func (a *AgyAdapter) applyRequestedModel(ctx context.Context, sid string, opts StartOptions, sessModel, sessEffort string) (model, effort, note string) {
	prof := discover.ProfileFor(core.HarnessAgy)
	model, effort = prof.NormalizeModelEffort(sessModel, sessEffort)
	if opts.Model != "" || opts.Effort != "" {
		wantModel, wantEffort := prof.NormalizeModelEffort(opts.Model, opts.Effort)
		modelApplied, err := a.applyModelAndEffort(ctx, sid, StartOptions{Model: wantModel, Effort: wantEffort})
		if err == nil {
			model, effort = wantModel, wantEffort
		} else {
			if modelApplied {
				model = wantModel
			}
			want := strings.TrimSpace(wantModel + " " + wantEffort)
			note = fmt.Sprintf("agy could not switch to %q: %v", want, err)
			if model != "" {
				note += fmt.Sprintf(" (still using %s)", model)
			}
		}
	}
	a.mu.Lock()
	a.curModel, a.curEffort = model, effort
	a.mu.Unlock()
	return model, effort, note
}

func parseAgySessionMeta(raw json.RawMessage) (sid, model, effort string) {
	var res struct {
		SessionID string `json:"sessionId"`
		Models    *struct {
			CurrentModelID string `json:"currentModelId"`
		} `json:"models"`
		ConfigOptions []struct {
			ID           string `json:"id"`
			CurrentValue string `json:"currentValue"`
		} `json:"configOptions"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return "", "", ""
	}
	sid = res.SessionID
	if res.Models != nil {
		model = strings.TrimSpace(res.Models.CurrentModelID)
	}
	for _, opt := range res.ConfigOptions {
		low := strings.ToLower(strings.TrimSpace(opt.ID))
		if low == "thought_level" || low == "effort" || low == "reasoning_effort" {
			effort = strings.TrimSpace(opt.CurrentValue)
			break
		}
	}
	return sid, model, effort
}

// SetModelEffort updates the live agy session's model and reasoning effort via ACP.
func (a *AgyAdapter) SetModelEffort(ctx context.Context, model, effort string) error {
	a.mu.Lock()
	sid := a.sessionID
	peer := a.peer
	a.mu.Unlock()
	if peer == nil || sid == "" {
		return errors.New("agy adapter not started")
	}
	normModel, normEffort := discover.ProfileFor(core.HarnessAgy).NormalizeModelEffort(model, effort)
	modelApplied, err := a.applyModelAndEffort(ctx, sid, StartOptions{Model: normModel, Effort: normEffort})
	a.mu.Lock()
	if err != nil {
		// Report what agy is actually running, not the rejected request.
		if modelApplied {
			a.curModel = normModel
		}
	} else {
		if normModel != "" {
			a.curModel = normModel
		}
		a.curEffort = normEffort
	}
	gotModel, gotEffort := a.curModel, a.curEffort
	a.mu.Unlock()
	if err != nil {
		a.emit(core.Event{Type: core.EventSessionReady, SessionID: sid, Model: gotModel, Effort: gotEffort})
		return err
	}
	a.emit(core.Event{Type: core.EventSessionReady, SessionID: sid, Model: normModel, Effort: normEffort})
	return nil
}

// applyModelAndEffort switches the session's model and/or reasoning effort. It fails if agy
// rejects the model, or an explicitly requested effort under every known config id; syncing
// the thought level implied by a tiered model id stays best-effort. modelApplied reports
// whether a requested model switch went through (false if none was requested).
func (a *AgyAdapter) applyModelAndEffort(ctx context.Context, sid string, opts StartOptions) (modelApplied bool, err error) {
	model, effort := discover.ProfileFor(core.HarnessAgy).NormalizeModelEffort(opts.Model, opts.Effort)
	explicitEffort := effort != ""
	if model != "" {
		var ignored json.RawMessage
		if err := a.peer.Call(ctx, "session/set_model", map[string]any{
			"sessionId": sid,
			"modelId":   model,
		}, &ignored); err != nil {
			return false, fmt.Errorf("agy session/set_model %s: %w", model, err)
		}
		modelApplied = true
		// Also sync thought_level explicitly when model encodes a thinking tier
		// (e.g. "gemini-4-neon-xhigh") so ACP configOptions stays aligned.
		if _, tier := discover.SplitModelEffort(model, ""); tier != "" && effort == "" {
			effort = tier
		}
	}
	if effort != "" {
		var ignored json.RawMessage
		// Try standard ACP config option IDs for reasoning effort.
		if err := a.peer.Call(ctx, "session/set_config_option", map[string]any{
			"sessionId": sid,
			"configId":  "thought_level",
			"value":     effort,
		}, &ignored); err != nil {
			if err2 := a.peer.Call(ctx, "session/set_config_option", map[string]any{
				"sessionId": sid,
				"configId":  "effort",
				"value":     effort,
			}, &ignored); err2 != nil && explicitEffort {
				return modelApplied, fmt.Errorf("agy set reasoning effort %s: %w", effort, err)
			}
		}
	}
	return modelApplied, nil
}

func (a *AgyAdapter) Resume(ctx context.Context, sessionID string, opts StartOptions) error {
	if err := a.launch(ctx, opts); err != nil {
		return err
	}
	cwd := opts.Cwd
	if cwd == "" {
		cwd = "."
	}
	params := map[string]any{
		"sessionId":  sessionID,
		"cwd":        cwd,
		"mcpServers": []any{},
	}
	var res json.RawMessage
	if opts.ForkSession {
		a.replaying.Store(true)
		forkErr := a.peer.Call(ctx, "session/fork", params, &res)
		a.replaying.Store(false)
		if forkErr != nil {
			_ = a.Close()
			if isRPCMethodNotFoundErr(forkErr) {
				return fmt.Errorf("agy session/fork %s: %w: %v", sessionID, ErrForkUnsupported, forkErr)
			}
			if isAgyMissingSessionErr(forkErr) {
				return fmt.Errorf("agy session/fork %s: %w: %v", sessionID, ErrSessionNotFound, forkErr)
			}
			return fmt.Errorf("agy session/fork %s: %w", sessionID, forkErr)
		}
		newSID, curModel, curEffort := parseAgySessionMeta(res)
		if newSID == "" || newSID == sessionID {
			_ = a.Close()
			return fmt.Errorf("agy session/fork %s: %w: server did not return a new sessionId", sessionID, ErrForkUnsupported)
		}
		a.mu.Lock()
		a.sessionID = newSID
		a.mu.Unlock()
		curModel, curEffort, note := a.applyRequestedModel(ctx, newSID, opts, curModel, curEffort)
		a.emit(core.Event{Type: core.EventSessionReady, SessionID: newSID, Model: curModel, Effort: curEffort})
		if note != "" {
			a.emit(core.Event{Type: core.EventSystemNote, Text: note})
		}
		a.emit(core.Event{Type: core.EventStateChanged, State: core.StateIdle})
		return nil
	}

	a.replaying.Store(true)
	resumeErr := a.peer.Call(ctx, "session/resume", params, &res)
	if resumeErr != nil {
		// Fallback to session/load if session/resume is rejected.
		if loadErr := a.peer.Call(ctx, "session/load", params, &res); loadErr != nil {
			a.replaying.Store(false)
			_ = a.Close()
			if isAgyMissingSessionErr(resumeErr) && isAgyMissingSessionErr(loadErr) {
				return fmt.Errorf("agy resume/load %s: %w: %v / %v", sessionID, ErrSessionNotFound, resumeErr, loadErr)
			}
			return fmt.Errorf("agy resume/load %s: %v / %w", sessionID, resumeErr, loadErr)
		}
	}
	a.replaying.Store(false)

	_, curModel, curEffort := parseAgySessionMeta(res)

	a.mu.Lock()
	a.sessionID = sessionID
	a.mu.Unlock()

	curModel, curEffort, note := a.applyRequestedModel(ctx, sessionID, opts, curModel, curEffort)
	a.emit(core.Event{Type: core.EventSessionReady, SessionID: sessionID, Model: curModel, Effort: curEffort})
	if note != "" {
		a.emit(core.Event{Type: core.EventSystemNote, Text: note})
	}
	return nil
}

func isAgyMissingSessionErr(err error) bool {
	if err == nil {
		return false
	}
	var rErr *rpcError
	if !errors.As(err, &rErr) {
		return false
	}
	low := strings.ToLower(rErr.Message)
	for _, marker := range []string{
		"session not found",
		"conversation not found",
		"no conversation found",
		"unknown session",
		"invalid session",
		"session expired",
		"not found",
		"does not exist",
	} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

func (a *AgyAdapter) Prompt(ctx context.Context, text string) error {
	return a.PromptMultimodal(ctx, text, nil)
}

// SteerPrompt injects a follow-up user message into an active agy ACP session without
// calling session/cancel (which calls ForceStopCascadeTree and kills running subagents).
func (a *AgyAdapter) SteerPrompt(ctx context.Context, text string, attachments []core.Attachment) error {
	return a.PromptMultimodal(ctx, text, attachments)
}

func (a *AgyAdapter) PromptMultimodal(ctx context.Context, text string, attachments []core.Attachment) error {
	a.mu.Lock()
	sid := a.sessionID
	peer := a.peer
	a.mu.Unlock()
	if peer == nil || sid == "" || a.closing.Load() || peer.IsClosed() {
		return errors.New("agy adapter not running")
	}

	a.qMu.Lock()
	if a.pendingQuestion != nil && a.pendingQuestion.emitted {
		if a.pendingQuestion.toolCallID != "" {
			a.answeredQIDs[a.pendingQuestion.toolCallID] = true
		}
		a.pendingQuestion = nil
	}
	a.qMu.Unlock()

	blocks := make([]map[string]any, 0, len(attachments)+1)
	for _, att := range attachments {
		b64, mime, err := readImageBase64(att)
		if err != nil {
			continue
		}
		blocks = append(blocks, map[string]any{
			"type":     "image",
			"data":     b64,
			"mimeType": mime,
		})
	}
	if strings.TrimSpace(text) != "" || len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}

	return a.startSessionPrompt(ctx, peer, sid, blocks)
}

func (a *AgyAdapter) startSessionPrompt(ctx context.Context, peer *rpcPeer, sid string, blocks []map[string]any) error {
	params := map[string]any{
		"sessionId": sid,
		"prompt":    blocks,
	}
	if err := a.promptGate.acquire(ctx); err != nil {
		return err
	}
	defer a.promptGate.release()
	a.promptMu.Lock()
	defer a.promptMu.Unlock()
	a.turnHadText.Store(false)
	ch, _, err := peer.StartCall(ctx, "session/prompt", params)
	if err != nil {
		return err
	}
	a.promptGen++
	a.turnActive = true
	a.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	done := make(chan struct{})
	a.promptDone = done
	go func(gen uint64) {
		defer close(done)
		a.awaitSessionPrompt(gen, ch)
	}(a.promptGen)
	return nil
}

func (a *AgyAdapter) awaitSessionPrompt(gen uint64, ch <-chan rpcMessage) {
	var res struct {
		StopReason string `json:"stopReason"`
	}
	var err error
	resp, ok := <-ch
	a.promptMu.Lock()
	defer a.promptMu.Unlock()
	// If a newer SteerPrompt superseded this in-flight session/prompt, agy ACP resolves
	// the earlier RPC immediately with end_turn while keeping subagents alive. Ignore
	// this stale completion so the active steered turn does not flip prematurely to Idle.
	if a.promptGen != gen {
		return
	}
	if !ok {
		// The connection dropped (agy exited): onExit reports the crash with agy's stderr
		// and ends the turn before the event stream finishes.
		return
	}
	a.turnActive = false
	if resp.Error != nil {
		err = resp.Error
	} else if len(resp.Result) > 0 {
		if uErr := json.Unmarshal(resp.Result, &res); uErr != nil {
			err = fmt.Errorf("decode session/prompt result: %w", uErr)
		}
	}
	if err != nil {
		if a.closing.Load() {
			return
		}
		a.qMu.Lock()
		if a.pendingQuestion != nil && !a.pendingQuestion.emitted {
			a.pendingQuestion = nil
		}
		a.qMu.Unlock()
		a.emitMany(
			core.Event{Type: core.EventError, Error: err.Error()},
			core.Event{Type: core.EventTurnDone, Error: err.Error()},
			core.Event{Type: core.EventStateChanged, State: core.StateError},
		)
		return
	}

	var inputReq *core.InputRequest
	var fallbackText string
	stopReason := strings.TrimSpace(res.StopReason)
	cancelled := strings.EqualFold(stopReason, "cancelled") || strings.EqualFold(stopReason, "canceled")
	a.qMu.Lock()
	if cancelled {
		a.pendingQuestion = nil
	} else if pq := a.pendingQuestion; pq != nil && pq.awaitingReply && !pq.emitted {
		qs := pq.questions
		if len(qs) == 0 {
			qs = parseAgyQuestionText(pq.bufferedText.String())
		}
		if len(qs) > 0 {
			pq.questions = qs
			pq.emitted = true
			if pq.reqID == "" {
				pq.reqID = "agy-q-" + pq.toolCallID
			}
			title := "Agent question"
			if qs[0].Header != "" {
				title = qs[0].Header
			}
			inputReq = &core.InputRequest{
				ID:        pq.reqID,
				Kind:      core.InputKindQuestion,
				Title:     title,
				Details:   qs[0].Question,
				Options:   qs[0].Options,
				Questions: qs,
				AllowTxt:  true,
			}
		} else {
			fallbackText = pq.bufferedText.String()
			a.pendingQuestion = nil
		}
	} else if pq != nil && !pq.emitted {
		a.pendingQuestion = nil
	}
	a.qMu.Unlock()

	if inputReq != nil {
		a.emit(core.Event{Type: core.EventStateChanged, State: core.StateNeedsInput})
		a.emit(core.Event{Type: core.EventInputRequest, InputReq: inputReq})
		return
	}
	var note string
	if cancelled {
		note = "Turn cancelled."
		if !a.turnHadText.Load() {
			note = "Turn cancelled before responding."
		}
	} else if strings.TrimSpace(fallbackText) != "" {
		a.emit(core.Event{Type: core.EventTextDelta, Text: fallbackText})
	} else if !a.turnHadText.Load() {
		message := "Agent finished with no response."
		if stopReason != "" {
			message = fmt.Sprintf("Agent finished with no response (%s).", stopReason)
		}
		a.emit(core.Event{Type: core.EventSystemNote, Text: message})
	}
	a.emitMany(
		core.Event{Type: core.EventTurnDone, Text: note},
		core.Event{Type: core.EventStateChanged, State: core.StateIdle},
	)
}

func (a *AgyAdapter) Cancel(ctx context.Context) error {
	a.mu.Lock()
	sid := a.sessionID
	peer := a.peer
	a.mu.Unlock()

	a.qMu.Lock()
	wasWaitingQuestion := a.pendingQuestion != nil && a.pendingQuestion.emitted
	if wasWaitingQuestion {
		if a.pendingQuestion.toolCallID != "" {
			a.answeredQIDs[a.pendingQuestion.toolCallID] = true
		}
		a.pendingQuestion = nil
	}
	a.qMu.Unlock()

	if peer == nil || sid == "" || peer.IsClosed() {
		a.cancelPendingPermissions(ctx, nil)
		if wasWaitingQuestion {
			a.emitMany(
				core.Event{Type: core.EventTurnDone},
				core.Event{Type: core.EventStateChanged, State: core.StateIdle},
			)
			return nil
		}
		return errors.New("agy adapter not running")
	}
	err := peer.Notify(ctx, "session/cancel", map[string]any{"sessionId": sid})
	// ACP: after session/cancel the client must answer every outstanding
	// session/request_permission with the "cancelled" outcome, or agy keeps waiting.
	a.cancelPendingPermissions(ctx, peer)
	if wasWaitingQuestion {
		a.emitMany(
			core.Event{Type: core.EventTurnDone},
			core.Event{Type: core.EventStateChanged, State: core.StateIdle},
		)
	}
	return err
}

// cancelPendingPermissions withdraws every outstanding permission request: it emits
// EventInputCancelled for each so the manager drops the dead prompt, and replies the ACP
// "cancelled" outcome to agy (when peer is live).
func (a *AgyAdapter) cancelPendingPermissions(ctx context.Context, peer *rpcPeer) {
	a.permMu.Lock()
	ids := make([]string, 0, len(a.pending))
	perms := make([]agyPendingPerm, 0, len(a.pending))
	for id, p := range a.pending {
		ids = append(ids, id)
		perms = append(perms, p)
	}
	clear(a.pending)
	a.permMu.Unlock()

	// Withdraw before replying: agy may end the turn as soon as it has the reply, and the
	// turn's end must not overtake the withdrawal.
	evs := make([]core.Event, 0, len(ids))
	for i, p := range perms {
		if p.isQuestion {
			a.settleQuestionTool(p.toolCallID)
		}
		evs = append(evs, core.Event{Type: core.EventInputCancelled, InputReq: &core.InputRequest{ID: ids[i]}})
	}
	a.emitMany(evs...)
	if peer == nil {
		return
	}
	for _, p := range perms {
		_ = peer.ReplyResult(ctx, p.rpcID, map[string]any{
			"outcome": map[string]any{"outcome": "cancelled"},
		})
	}
}

func (a *AgyAdapter) Respond(ctx context.Context, decision core.InputDecision) error {
	a.qMu.Lock()
	if pq := a.pendingQuestion; pq != nil && pq.emitted && (decision.RequestID == "" || decision.RequestID == pq.reqID) {
		a.pendingQuestion = nil
		if pq.toolCallID != "" {
			a.answeredQIDs[pq.toolCallID] = true
		}
		a.qMu.Unlock()

		if decision.Action == "cancel" {
			a.emitMany(
				core.Event{Type: core.EventTurnDone},
				core.Event{Type: core.EventStateChanged, State: core.StateIdle},
			)
			return nil
		}
		a.mu.Lock()
		sid := a.sessionID
		peer := a.peer
		a.mu.Unlock()
		if peer == nil || sid == "" || peer.IsClosed() {
			return errors.New("agy adapter not running")
		}
		reply := formatAgyQuestionReply(pq.questions, decision)
		// agy acp answers pending ask_question tools via a text-only session/prompt.
		return a.startSessionPrompt(ctx, peer, sid, []map[string]any{{"type": "text", "text": reply}})
	}
	a.qMu.Unlock()

	a.permMu.Lock()
	p, ok := a.pending[decision.RequestID]
	if ok {
		delete(a.pending, decision.RequestID)
	}
	a.permMu.Unlock()
	if !ok {
		return fmt.Errorf("%w: agy permission request %q", ErrNoPendingRequest, decision.RequestID)
	}
	if p.isQuestion {
		a.settleQuestionTool(p.toolCallID)
	}

	// A permission reply that wasn't delivered keeps its request answerable, so the caller can
	// show it again. (A question has already been settled above; it isn't put back.)
	keep := func(err error) error {
		if err != nil && !p.isQuestion {
			a.permMu.Lock()
			a.pending[decision.RequestID] = p
			a.permMu.Unlock()
		}
		return err
	}

	if decision.Action == "cancel" {
		err := a.peer.ReplyResult(ctx, p.rpcID, map[string]any{
			"outcome": map[string]any{"outcome": "cancelled"},
		})
		a.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
		return keep(err)
	}

	if p.isQuestion && decision.Action == "deny" {
		// Declining a question must decline the gate, never approve it.
		err := a.replyACPDeny(ctx, p)
		a.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
		return err
	}
	if p.isQuestion {
		// Approve the ACP permission gate using a real ACP optionId, then deliver
		// the formatted question answer as a text prompt so agy actually receives it.
		allowID := matchACPOption(p.options, "allow_once")
		if allowID == "" && len(p.options) > 0 {
			allowID = p.options[0].OptionID
		}
		if err := a.peer.ReplyResult(ctx, p.rpcID, map[string]any{
			"outcome": map[string]any{
				"outcome":  "selected",
				"optionId": allowID,
			},
		}); err != nil {
			return err
		}
		reply := strings.TrimSpace(formatAgyQuestionReply(p.questions, decision))
		if reply != "" {
			a.mu.Lock()
			sid := a.sessionID
			peer := a.peer
			a.mu.Unlock()
			if peer != nil && sid != "" && !peer.IsClosed() {
				return a.startSessionPrompt(ctx, peer, sid, []map[string]any{{"type": "text", "text": reply}})
			}
		}
		a.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
		return nil
	}

	optID := decision.OptionID
	if !hasACPOption(p.options, optID) {
		optID = "" // e.g. a question label: not an option agy offered
	}
	if optID == "" && decision.Action == "deny" {
		err := a.replyACPDeny(ctx, p)
		a.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
		return keep(err)
	}
	if optID == "" {
		optID = matchACPOption(p.options, decision.Action)
	}
	if optID == "" && len(p.options) > 0 {
		optID = p.options[0].OptionID
	}

	err := a.peer.ReplyResult(ctx, p.rpcID, map[string]any{
		"outcome": map[string]any{
			"outcome":  "selected",
			"optionId": optID,
		},
	})
	a.emit(core.Event{Type: core.EventStateChanged, State: core.StateRunning})
	return keep(err)
}

// settleQuestionTool disarms the ask_question tracking for a question that was answered
// (or declined) through the session/request_permission path, so the answer turn's text is
// streamed as a normal reply instead of being buffered and re-emitted as a new question.
func (a *AgyAdapter) settleQuestionTool(toolCallID string) {
	a.qMu.Lock()
	defer a.qMu.Unlock()
	if toolCallID != "" {
		a.answeredQIDs[toolCallID] = true
	}
	if pq := a.pendingQuestion; pq != nil && (toolCallID == "" || pq.toolCallID == "" || pq.toolCallID == toolCallID) {
		a.pendingQuestion = nil
	}
}

// replyACPDeny rejects a permission request: with agy's reject option when it offers one,
// otherwise with the ACP "cancelled" outcome — never by falling back to an allow option.
func (a *AgyAdapter) replyACPDeny(ctx context.Context, p agyPendingPerm) error {
	if rejectID := matchACPOption(p.options, "deny"); rejectID != "" {
		return a.peer.ReplyResult(ctx, p.rpcID, map[string]any{
			"outcome": map[string]any{"outcome": "selected", "optionId": rejectID},
		})
	}
	return a.peer.ReplyResult(ctx, p.rpcID, map[string]any{
		"outcome": map[string]any{"outcome": "cancelled"},
	})
}

func hasACPOption(opts []acpPermOption, id string) bool {
	if id == "" {
		return false
	}
	for _, o := range opts {
		if o.OptionID == id {
			return true
		}
	}
	return false
}

// isAgyAskQuestionTool reports whether a tool call is agy's ask_question tool itself (ACP
// titles it "Run ask_question"), as opposed to a command that merely mentions the name.
func isAgyAskQuestionTool(title, kind string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	k := strings.ToLower(strings.TrimSpace(kind))
	return k == "ask_question" || t == "ask_question" || t == "run ask_question"
}

func matchACPOption(opts []acpPermOption, action string) string {
	want := action
	if action == "deny" {
		want = "reject_once"
	}
	for _, o := range opts {
		if o.Kind == want {
			return o.OptionID
		}
	}
	if action == "deny" {
		for _, o := range opts {
			if strings.HasPrefix(o.Kind, "reject") {
				return o.OptionID
			}
		}
	}
	if action == "allow_once" || action == "allow_always" {
		for _, o := range opts {
			if strings.HasPrefix(o.Kind, "allow") {
				return o.OptionID
			}
		}
	}
	return ""
}

func (a *AgyAdapter) onNotify(method string, params json.RawMessage) {
	if method != "session/update" || a.replaying.Load() {
		return
	}
	var payload struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(params, &payload); err != nil {
		return
	}
	// Drop updates addressed to a different session so they never merge into this turn.
	// (Before session/new returns the id is still unknown; let those through.)
	a.mu.Lock()
	ownSID := a.sessionID
	a.mu.Unlock()
	if payload.SessionID != "" && ownSID != "" && payload.SessionID != ownSID {
		return
	}
	var header struct {
		SessionUpdate string `json:"sessionUpdate"`
	}
	if err := json.Unmarshal(payload.Update, &header); err != nil {
		return
	}

	switch header.SessionUpdate {
	case "agent_message_chunk":
		var u struct {
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(payload.Update, &u) == nil && u.Content.Text != "" {
			a.qMu.Lock()
			if a.pendingQuestion != nil && a.pendingQuestion.awaitingReply && !a.pendingQuestion.emitted {
				a.pendingQuestion.bufferedText.WriteString(u.Content.Text)
				a.qMu.Unlock()
				return
			}
			a.qMu.Unlock()
			if strings.TrimSpace(u.Content.Text) != "" {
				a.turnHadText.Store(true)
			}
			a.emit(core.Event{Type: core.EventTextDelta, Text: u.Content.Text})
		}

	case "agent_thought_chunk":
		var u struct {
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(payload.Update, &u) == nil && u.Content.Text != "" {
			a.emit(core.Event{Type: core.EventThinkDelta, Text: u.Content.Text})
		}

	case "plan":
		var u struct {
			Entries []struct {
				Content string `json:"content"`
				Title   string `json:"title"`
				Status  string `json:"status"`
			} `json:"entries"`
		}
		if json.Unmarshal(payload.Update, &u) == nil && len(u.Entries) > 0 {
			steps := make([]core.StepItem, 0, len(u.Entries))
			for _, e := range u.Entries {
				t := strings.TrimSpace(e.Title)
				if t == "" {
					t = strings.TrimSpace(e.Content)
				}
				if t != "" {
					steps = append(steps, core.StepItem{Title: t, Status: normalizeStepStatus(e.Status)})
				}
			}
			if len(steps) > 0 {
				a.emit(core.Event{Type: core.EventPlanUpdate, Steps: steps})
			}
		}

	case "tool_call", "tool_call_update":
		var u struct {
			ToolCallID string          `json:"toolCallId"`
			Name       string          `json:"name"`
			Title      string          `json:"title"`
			Kind       string          `json:"kind"`
			Status     string          `json:"status"`
			RawInput   json.RawMessage `json:"rawInput"`
			Args       json.RawMessage `json:"args"`
		}
		if json.Unmarshal(payload.Update, &u) == nil {
			name := u.Kind
			if name == "" {
				name = "tool"
			}
			if isAgyStepsTool(u.Name, u.Title, u.Kind) {
				steps := parseStepsJSON(u.RawInput)
				if len(steps) == 0 {
					steps = parseStepsJSON(u.Args)
				}
				if len(steps) > 0 {
					a.emit(core.Event{Type: core.EventPlanUpdate, Steps: steps})
				}
				return
			}
			a.qMu.Lock()
			trackedQ := a.pendingQuestion != nil && u.ToolCallID != "" && a.pendingQuestion.toolCallID == u.ToolCallID
			alreadyAnswered := u.ToolCallID != "" && a.answeredQIDs[u.ToolCallID]
			a.qMu.Unlock()
			isAskQuestion := trackedQ ||
				isAgyAskQuestionTool(u.Title, name) || isAgyAskQuestionTool(u.Title, u.Kind) ||
				len(parseAgyQuestions(u.RawInput)) > 0
			if isAskQuestion {
				status := mapACPToolStatus(u.Status)
				qs := parseAgyQuestions(u.RawInput)
				a.qMu.Lock()
				if status == core.ToolCompleted || status == core.ToolFailed {
					if a.pendingQuestion != nil && (u.ToolCallID == "" || a.pendingQuestion.toolCallID == u.ToolCallID) {
						a.pendingQuestion = nil
					}
				} else if !alreadyAnswered {
					if a.pendingQuestion == nil || (u.ToolCallID != "" && a.pendingQuestion.toolCallID != u.ToolCallID) {
						a.pendingQuestion = &agyPendingQuestion{
							toolCallID: u.ToolCallID,
						}
					}
					if len(qs) > 0 {
						a.pendingQuestion.questions = qs
					}
					if status == core.ToolPending {
						a.pendingQuestion.awaitingReply = true
					}
				}
				a.qMu.Unlock()
				return
			}
			info := u.Title
			if p := summarizeRawJSON(u.RawInput); p != "" && (info == "" || info == name) {
				info = p
			}
			state := mapACPToolStatus(u.Status)
			if header.SessionUpdate == "tool_call_update" {
				// Updates only carry the fields that changed: leave absent ones empty so the
				// manager keeps the tool's known name/status instead of renaming it "tool" or
				// flipping a finished tool back to running.
				name = u.Kind
				if strings.TrimSpace(u.Status) == "" {
					state = ""
				}
			}
			a.emit(core.Event{
				Type:      core.EventToolActivity,
				ToolID:    u.ToolCallID,
				ToolName:  name,
				ToolInfo:  info,
				ToolState: state,
			})
		}
	}
}

func normalizeStepStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "completed", "done":
		return "done"
	case "in_progress", "running", "active":
		return "in_progress"
	case "failed", "error":
		return "failed"
	case "skipped":
		return "skipped"
	default:
		return "pending"
	}
}

// isAgyStepsTool reports whether a tool call is agy's step list. agy names it in "name"
// (update_steps) with the title "Run update_steps" and the kind "other"; older builds put the
// bare name in the title or kind.
func isAgyStepsTool(name, title, kind string) bool {
	for _, s := range []string{name, strings.TrimPrefix(strings.TrimSpace(title), "Run "), kind} {
		if strings.EqualFold(strings.TrimSpace(s), "update_steps") {
			return true
		}
	}
	return false
}

func parseStepsJSON(raw json.RawMessage) []core.StepItem {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var w struct {
		Steps json.RawMessage `json:"steps"`
		Todos json.RawMessage `json:"todos"`
		Plan  json.RawMessage `json:"plan"`
	}
	if json.Unmarshal(raw, &w) != nil {
		return nil
	}
	arr := w.Steps
	if len(arr) == 0 {
		arr = w.Todos
	}
	if len(arr) == 0 {
		arr = w.Plan
	}
	if len(arr) == 0 {
		return nil
	}
	var str string
	if json.Unmarshal(arr, &str) == nil && strings.HasPrefix(strings.TrimSpace(str), "[") {
		arr = []byte(str)
	}
	var items []struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Step    string `json:"step"`
		Status  string `json:"status"`
	}
	if json.Unmarshal(arr, &items) != nil {
		return nil
	}
	var out []core.StepItem
	for _, it := range items {
		t := strings.TrimSpace(it.Title)
		if t == "" {
			t = strings.TrimSpace(it.Content)
		}
		if t == "" {
			t = strings.TrimSpace(it.Step)
		}
		if t != "" {
			out = append(out, core.StepItem{Title: t, Status: normalizeStepStatus(it.Status)})
		}
	}
	return out
}

func mapACPToolStatus(s string) core.ToolStatus {
	switch strings.ToLower(s) {
	case "pending":
		return core.ToolPending
	case "in_progress", "running":
		return core.ToolRunning
	case "completed", "done":
		return core.ToolCompleted
	case "failed", "error", "cancelled":
		return core.ToolFailed
	default:
		return core.ToolRunning
	}
}

func (a *AgyAdapter) onRequest(id json.RawMessage, method string, params json.RawMessage) {
	if method != "session/request_permission" {
		_ = a.peer.ReplyError(id, -32601, "method not supported by dxh: "+method)
		return
	}
	var req struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ToolCallID string          `json:"toolCallId"`
			Title      string          `json:"title"`
			Kind       string          `json:"kind"`
			RawInput   json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
		Options []acpPermOption `json:"options"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		_ = a.peer.ReplyError(id, -32602, "invalid permission params")
		return
	}

	reqID := fmt.Sprintf("agy-%s", strings.Trim(string(id), "\""))

	opts := make([]core.InputOption, 0, len(req.Options))
	for _, o := range req.Options {
		kind := o.Kind
		if strings.HasPrefix(kind, "reject") {
			kind = "deny"
		}
		opts = append(opts, core.InputOption{
			ID:    o.OptionID,
			Label: o.Name,
			Kind:  kind,
		})
	}

	title := req.ToolCall.Title
	if title == "" {
		title = "Approve " + req.ToolCall.Kind
	}
	details := summarizeRawJSON(req.ToolCall.RawInput)
	kind := core.InputKindPermission
	var questions []core.InputQuestion
	// Guard ask_question prompts so auto mode never silently skips user questions. Classify
	// structurally (the ask_question tool itself, or a parsed questions array) — never by a
	// substring, which turned e.g. `grep ask_question` permissions into "questions" whose
	// Deny then approved the command.
	if qs := parseAgyQuestions(req.ToolCall.RawInput); isAgyAskQuestionTool(req.ToolCall.Title, req.ToolCall.Kind) || len(qs) > 0 {
		kind = core.InputKindQuestion
		questions = qs
		if len(questions) > 0 {
			title = "Agent question"
			details = questions[0].Question
			if len(questions[0].Options) > 0 {
				opts = questions[0].Options
			}
		}
	}

	a.permMu.Lock()
	a.pending[reqID] = agyPendingPerm{
		rpcID:      id,
		toolCallID: req.ToolCall.ToolCallID,
		options:    req.Options,
		isQuestion: kind == core.InputKindQuestion,
		questions:  questions,
	}
	a.permMu.Unlock()

	a.emit(core.Event{Type: core.EventStateChanged, State: core.StateNeedsInput})
	a.emit(core.Event{
		Type: core.EventInputRequest,
		InputReq: &core.InputRequest{
			ID:        reqID,
			Kind:      kind,
			Title:     title,
			Details:   details,
			Options:   opts,
			Questions: questions,
			AllowTxt:  kind == core.InputKindQuestion,
		},
	})
}

func parseAgyQuestions(raw json.RawMessage) []core.InputQuestion {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var p struct {
		Questions []struct {
			Header        string            `json:"header"`
			Question      string            `json:"question"`
			Options       []json.RawMessage `json:"options"`
			IsMultiSelect bool              `json:"is_multi_select"`
			MultiSelect   bool              `json:"multiSelect"`
			MultiSnake    bool              `json:"multi_select"`
		} `json:"questions"`
	}
	if json.Unmarshal(raw, &p) != nil || len(p.Questions) == 0 {
		return nil
	}
	out := make([]core.InputQuestion, 0, len(p.Questions))
	for i, q := range p.Questions {
		var opts []core.InputOption
		for _, rawOpt := range q.Options {
			var s string
			if json.Unmarshal(rawOpt, &s) == nil && strings.TrimSpace(s) != "" {
				opts = append(opts, core.InputOption{ID: s, Label: s, Kind: "choice"})
				continue
			}
			var obj struct {
				ID          string `json:"id"`
				Label       string `json:"label"`
				Description string `json:"description"`
			}
			if json.Unmarshal(rawOpt, &obj) == nil && strings.TrimSpace(obj.Label) != "" {
				id := obj.ID
				if id == "" {
					id = obj.Label
				}
				opts = append(opts, core.InputOption{ID: id, Label: obj.Label, Description: obj.Description, Kind: "choice"})
			}
		}
		out = append(out, core.InputQuestion{
			ID:          fmt.Sprintf("q%d", i+1),
			Header:      strings.TrimSpace(q.Header),
			Question:    strings.TrimSpace(q.Question),
			Options:     opts,
			MultiSelect: q.IsMultiSelect || q.MultiSelect || q.MultiSnake,
			AllowText:   true,
		})
	}
	return out
}

// parseAgyQuestionText parses the markdown bullet fallback that `agy acp` streams
// when an ask_question tool pauses awaiting a text reply (e.g. "Question?\n- [1] Opt A\n- [2] Opt B").
func parseAgyQuestionText(text string) []core.InputQuestion {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []core.InputQuestion
	var cur *core.InputQuestion

	flush := func() {
		if cur == nil {
			return
		}
		cur.Question = strings.TrimSpace(cur.Question)
		if cur.Question != "" || len(cur.Options) > 0 {
			low := strings.ToLower(cur.Question)
			if strings.Contains(low, "select all that apply") || strings.Contains(low, "multi-select") || strings.Contains(low, "multiple choices") {
				cur.MultiSelect = true
			}
			cur.ID = fmt.Sprintf("q%d", len(out)+1)
			cur.AllowText = true
			out = append(out, *cur)
		}
		cur = nil
	}

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			if cur != nil && len(cur.Options) > 0 {
				flush()
			}
			continue
		}
		if optLabel, ok := parseNumberedQuestionOption(trimmed); ok {
			if cur == nil {
				cur = &core.InputQuestion{}
			}
			cur.Options = append(cur.Options, core.InputOption{
				ID:    optLabel,
				Label: optLabel,
				Kind:  "choice",
			})
			continue
		}
		// Indented continuation of the previous option label.
		if cur != nil && len(cur.Options) > 0 && (strings.HasPrefix(rawLine, "  ") || strings.HasPrefix(rawLine, "\t")) {
			last := &cur.Options[len(cur.Options)-1]
			last.Label = strings.TrimSpace(last.Label + " " + trimmed)
			last.ID = last.Label
			continue
		}
		// New question heading after a previous question's options.
		if cur != nil && len(cur.Options) > 0 {
			flush()
		}
		if cur == nil {
			cur = &core.InputQuestion{Question: trimmed}
		} else if cur.Question == "" {
			cur.Question = trimmed
		} else {
			cur.Question += "\n" + trimmed
		}
	}
	flush()
	return out
}

// parseNumberedQuestionOption matches agy ACP bullet options like "- [1] Label", "* [2] Label", or "[1] Label".
func parseNumberedQuestionOption(trimmed string) (string, bool) {
	s := trimmed
	if strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") || strings.HasPrefix(s, "• ") {
		s = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(s, "- "), "* "), "• "))
	}
	if !strings.HasPrefix(s, "[") {
		return "", false
	}
	closeIdx := strings.IndexByte(s, ']')
	if closeIdx <= 1 || closeIdx > 4 {
		return "", false
	}
	for i := 1; i < closeIdx; i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", false
		}
	}
	label := strings.TrimSpace(s[closeIdx+1:])
	if label == "" {
		return "", false
	}
	return label, true
}

func formatAgyQuestionReply(qs []core.InputQuestion, decision core.InputDecision) string {
	if len(qs) <= 1 {
		if len(qs) == 1 {
			if v := strings.TrimSpace(decision.Answers[qs[0].ID]); v != "" {
				return v
			}
			if v := strings.TrimSpace(decision.Answers[qs[0].Question]); v != "" {
				return v
			}
		}
		if v := strings.TrimSpace(decision.Text); v != "" {
			return v
		}
		return strings.TrimSpace(decision.OptionID)
	}
	var lines []string
	for i, q := range qs {
		ans := strings.TrimSpace(decision.Answers[q.ID])
		if ans == "" {
			ans = strings.TrimSpace(decision.Answers[q.Question])
		}
		if ans == "" && i == len(qs)-1 {
			ans = strings.TrimSpace(decision.Text)
		}
		if ans != "" {
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, ans))
		}
	}
	if len(lines) == 0 {
		return strings.TrimSpace(decision.Text)
	}
	return strings.Join(lines, "\n")
}

func (a *AgyAdapter) onExit(err error) {
	if !a.closing.Load() {
		a.mu.Lock()
		stderrDone := a.stderrDone
		a.mu.Unlock()
		if stderrDone != nil {
			select {
			case <-stderrDone:
			case <-time.After(agyStderrDrainTimeout):
			}
		}
		// The RPC read loop has already delivered the last response or closed
		// the outstanding call. Let that waiter settle before classifying EOF.
		a.promptMu.Lock()
		done := a.promptDone
		a.promptMu.Unlock()
		if done != nil {
			<-done
		}
		a.promptMu.Lock()
		inTurn := a.turnActive
		a.turnActive = false
		if inTurn {
			a.promptGen++
		}
		if !a.closing.Load() && (inTurn || err != nil) {
			msg := "agy exited unexpectedly"
			if inTurn {
				msg = "agy exited during the turn"
			}
			if err != nil {
				msg += ": " + err.Error()
			}
			if tail := a.stderrBuf.Tail(400); tail != "" {
				msg += " (stderr: " + tail + ")"
			}
			if inTurn {
				a.qMu.Lock()
				if a.pendingQuestion != nil && !a.pendingQuestion.emitted {
					a.pendingQuestion = nil
				}
				a.qMu.Unlock()
				a.emitMany(
					core.Event{Type: core.EventError, Error: msg},
					core.Event{Type: core.EventTurnDone, Error: msg},
					core.Event{Type: core.EventStateChanged, State: core.StateError},
				)
			} else {
				a.emit(core.Event{Type: core.EventError, Error: msg})
			}
		}
		a.promptMu.Unlock()
	}
	a.bus.Finish()
}

func (a *AgyAdapter) closeEvents() {
	a.bus.Close()
}

func (a *AgyAdapter) Close() error {
	a.closing.Store(true)
	a.mu.Lock()
	stdin := a.stdin
	cmd := a.cmd
	stderrR := a.stderrR
	stderrDone := a.stderrDone
	a.stdin = nil
	a.cmd = nil
	a.stderrR = nil
	a.mu.Unlock()

	stopProcess(cmd, stdin)
	if stderrR != nil {
		// Let the copier capture what agy wrote (start-failure errors quote it), then close
		// our end in case a child that inherited agy's stderr keeps it open.
		select {
		case <-stderrDone:
		case <-time.After(agyStderrDrainTimeout):
		}
		_ = stderrR.Close()
	}
	a.closeEvents()
	return nil
}

// ringBuffer keeps the last N bytes of subprocess stderr for error diagnostics.
type ringBuffer struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func newRingBuffer(max int) *ringBuffer {
	return &ringBuffer{max: max}
}

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf.Write(p)
	if r.buf.Len() > r.max {
		b := r.buf.Bytes()
		r.buf.Reset()
		r.buf.Write(b[len(b)-r.max:])
	}
	return len(p), nil
}

func (r *ringBuffer) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf.Reset()
}

func (r *ringBuffer) Tail(n int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := strings.TrimSpace(r.buf.String())
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func summarizeRawJSON(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err == nil {
		for _, k := range []string{"CommandLine", "command", "cmd", "Path", "file_path", "path"} {
			if v, ok := m[k]; ok {
				if s, ok := v.(string); ok && s != "" {
					return s
				}
			}
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 240 {
		return s[:240] + "..."
	}
	return s
}
