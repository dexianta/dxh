package manager

import (
	"fmt"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// isModelUnavailableError reports a harness refusing the session's model for this account,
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
		"unavailable", "do not have access", "don't have access", "not have access",
		"no access", "invalid model", "unknown model", "unsupported model",
	} {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}

// modelFallbackLocked handles a turn the harness refused because of the session's explicit
// model: it clears the model in memory (the harness then uses its own default for this
// account), explains it in the timeline, and returns the prompt to send again. It acts once
// per prompt, and only for an explicitly set model, so it can't loop. The caller holds m.mu
// and, after unlocking, passes the results to applyModelFallback.
func (m *Manager) modelFallbackLocked(taskID string, mt *managedTask, harness core.Harness, errText string, now time.Time) (*queuedPrompt, *core.Event) {
	rejected := strings.TrimSpace(mt.task.Model)
	if rejected == "" || mt.modelFallbackTried || !isModelUnavailableError(errText) {
		return nil, nil
	}
	mt.modelFallbackTried = true
	var resend *queuedPrompt
	if q := mt.lastSentPrompt; strings.TrimSpace(q.text) != "" || len(q.attachments) > 0 {
		resend = &q
	}
	note := fmt.Sprintf("⚠ %s can't use the model %s on this account. This session now uses %s's own default model", harness, rejected, harness)
	if resend != nil {
		note += " and your message was sent again"
	} else {
		note += " — send your message again"
	}
	note += ". Pick a specific model with /model."
	mt.streamTextIdx = -1
	mt.streamThinkIdx = -1
	mt.timeline = append(mt.timeline, TimelineItem{Kind: "system", Harness: harness, Text: note, Timestamp: now})
	ev := core.Event{TaskID: taskID, RunID: mt.task.ActiveRunID, Harness: harness, Type: core.EventSystemNote, Text: note, Timestamp: now}
	return resend, &ev
}

// applyModelFallback persists the note, drops the model (live where the harness allows it,
// otherwise on its next launch) and sends the prompt again. Call without m.mu held.
func (m *Manager) applyModelFallback(taskID string, resend *queuedPrompt, note *core.Event) {
	if note == nil {
		return
	}
	ev := *note
	m.enqueuePersist(func() { _, _ = m.store.AppendEvent(ev) })
	m.notify(taskID, "event")
	go func() {
		_ = m.SetTaskModelEffort(taskID, "", "")
		if resend != nil {
			_ = m.sendPromptCore(taskID, resend.text, resend.attachments, true, true)
		}
	}()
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
