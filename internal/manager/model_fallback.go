package manager

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// isModelUnavailableError reports wording a harness uses to refuse a model for this account,
// e.g. Codex "The 'gpt-5.3-codex' model is not supported when using Codex with a ChatGPT
// account", or Claude "There's an issue with the selected model (…). It may not exist or you
// may not have access to it".
func isModelUnavailableError(msg string) bool {
	low := strings.ToLower(msg)
	if !strings.Contains(low, "model") {
		return false
	}
	for _, k := range []string{
		"not supported", "not found", "does not exist", "may not exist", "not available",
		"do not have access", "don't have access", "not have access", "no access",
		"invalid model", "unknown model", "unsupported model",
	} {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}

// isModelRefusal reports that errText refuses this session's model specifically: the refusal
// wording AND the model's own ID must both appear (Codex and Claude both name it), so a
// transient provider error never drops a model the user chose.
func isModelRefusal(errText, model string) bool {
	model = strings.TrimSpace(model)
	return model != "" && strings.Contains(strings.ToLower(errText), strings.ToLower(model)) && isModelUnavailableError(errText)
}

// modelFallback is a pending recovery from a refused model.
type modelFallback struct {
	harness  core.Harness
	rejected string
	resend   *queuedPrompt
}

// modelFallbackLocked decides whether a failed turn needs a model fallback: the harness
// refused the session's explicit model. It acts once per prompt and only for an explicit
// model, so it can't loop. The caller holds m.mu and passes the result to applyModelFallback
// after unlocking.
func (m *Manager) modelFallbackLocked(mt *managedTask, errText string) *modelFallback {
	rejected := strings.TrimSpace(mt.task.Model)
	if rejected == "" || mt.modelFallbackTried || !isModelRefusal(errText, rejected) {
		return nil
	}
	mt.modelFallbackTried = true
	fb := &modelFallback{harness: mt.task.ActiveHarness, rejected: rejected}
	if q := mt.lastSentPrompt; strings.TrimSpace(q.text) != "" || len(q.attachments) > 0 {
		fb.resend = &q
		// The other session's request goes out again with it: its answer is what comes next,
		// not this refusal.
		mt.fallingBack = true
		for _, d := range mt.activeDeliveries {
			d.startIdx, d.since, d.handed = len(mt.timeline), time.Now(), false
		}
	}
	return fb
}

// fallbackModelFor picks a model this account can use: the harness's own default from its
// live model list (codex / agy model/list), skipping the refused one. ok=false when there is
// no live list. Swapped in tests.
var fallbackModelFor = func(ctx context.Context, h core.Harness, rejected string) (model, effort string, ok bool) {
	pm := discover.FetchModels(ctx, h)
	if !pm.Live {
		return "", "", false
	}
	var pick *discover.ModelOption
	for i := range pm.Models {
		o := &pm.Models[i]
		if o.ID == "" || strings.EqualFold(o.ID, rejected) {
			continue
		}
		if o.IsDefault {
			pick = o
			break
		}
		if pick == nil {
			pick = o
		}
	}
	if pick == nil {
		return "", "", false
	}
	return pick.ID, pick.DefaultEffort, true
}

// applyModelFallback moves the session off the refused model and, when that worked, sends the
// message again; the timeline note says what actually happened. Call without m.mu held.
func (m *Manager) applyModelFallback(taskID string, fb *modelFallback) {
	if fb == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		h, rejected := fb.harness, fb.rejected
		head := fmt.Sprintf("⚠ %s can't use the model %s on this account.", h, rejected)
		model, effort, ok := fallbackModelFor(ctx, h, rejected)
		if !ok && h != core.HarnessClaude {
			// Codex keeps a thread's model unless a turn names another, so clearing it
			// wouldn't help; agy likewise keeps the session's model.
			m.appendSystemNote(taskID, head+" dxh couldn't find another model "+string(h)+" offers this account — pick one with /model and send your message again.")
			m.settleTask(taskID, failedWith(head))
			return
		}
		if err := m.SetTaskModelEffort(taskID, model, effort); err != nil {
			m.appendSystemNote(taskID, fmt.Sprintf("%s dxh couldn't switch this session to another model (%v) — pick one with /model and send your message again.", head, err))
			m.settleTask(taskID, failedWith(head))
			return
		}
		var note string
		if model != "" {
			note = fmt.Sprintf("%s Switched this session to %s, the model %s offers this account", head, model, h)
		} else {
			note = fmt.Sprintf("%s Cleared it, so %s uses the model set for this account", head, h)
		}
		if fb.resend != nil {
			note += ", and sent your message again."
		} else {
			note += " — send your message again."
		}
		m.appendSystemNote(taskID, note+" Choose another with /model.")
		if fb.resend != nil {
			if err := m.sendPromptCore(taskID, fb.resend.text, fb.resend.attachments, true, true); err != nil {
				m.settleTask(taskID, failedWith(err.Error()))
			}
		}
	}()
}

// AddSystemNote appends a system note to a task's timeline and persists it.
func (m *Manager) AddSystemNote(taskID, text string) {
	m.appendSystemNote(taskID, text)
}

// appendSystemNote adds a system note to a task's timeline and history.
func (m *Manager) appendSystemNote(taskID, text string) {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	harness := mt.task.ActiveHarness
	mt.streamTextIdx = -1
	mt.streamThinkIdx = -1
	mt.appendTimelineLocked(TimelineItem{Kind: "system", Harness: harness, Text: text, Timestamp: now})
	ev := core.Event{TaskID: taskID, RunID: mt.task.ActiveRunID, Harness: harness, Type: core.EventSystemNote, Text: text, Timestamp: now}
	m.enqueuePersist(func() { _, _ = m.store.AppendEvent(ev) })
	m.mu.Unlock()
	m.notify(taskID, "event")
}

// turnErrorTextsLocked joins the error items shown since the last user prompt: a harness can
// report the cause (e.g. the refused model) in an error event and end the turn with a
// generic failure.
func turnErrorTextsLocked(mt *managedTask) string {
	var parts []string
	for i := len(mt.timeline) - 1; i >= 0; i-- {
		it := mt.timeline[i]
		if it.Kind == "user" {
			break
		}
		if it.Kind == "error" {
			parts = append(parts, it.Text)
		}
	}
	return strings.Join(parts, "\n")
}
