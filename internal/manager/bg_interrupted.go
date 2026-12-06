package manager

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// InterruptedWork records work a session lost when dxh stopped its harness subprocess
// (quit, /reload force, a crash, a forced restart): a turn that was mid-flight and/or
// background agents and shells. It drives the timeline note and /resume-bg.
type InterruptedWork struct {
	At        time.Time           `json:"at"`
	Harness   core.Harness        `json:"harness"`
	Reason    string              `json:"reason"`
	Turn      bool                `json:"turn,omitempty"` // a turn was running / waiting on input
	Subagents []core.SubagentInfo `json:"subagents,omitempty"`
	BgTasks   []core.BgTaskInfo   `json:"bg_tasks,omitempty"`
}

func (w InterruptedWork) empty() bool {
	return !w.Turn && len(w.Subagents) == 0 && len(w.BgTasks) == 0
}

// interruptedWorkSettingKey stores every pending InterruptedWork record (keyed by task ID)
// as one JSON blob in the settings table.
const interruptedWorkSettingKey = "interrupted_work"

func (m *Manager) loadInterruptedWork() {
	raw, err := m.store.GetSetting(interruptedWorkSettingKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return
	}
	var recs map[string]InterruptedWork
	if json.Unmarshal([]byte(raw), &recs) != nil {
		return
	}
	for id := range recs {
		if _, ok := m.tasks[id]; !ok {
			delete(recs, id) // task killed/archived since
		}
	}
	m.interrupted = recs
}

// saveInterruptedWorkLocked queues a snapshot of the pending records for persistence.
func (m *Manager) saveInterruptedWorkLocked() {
	b, err := json.Marshal(m.interrupted)
	if err != nil {
		return
	}
	val := string(b)
	m.enqueuePersist(func() {
		_ = m.store.SetSetting(interruptedWorkSettingKey, val)
	})
}

// captureInterruptedLocked snapshots mt's in-flight work that is about to be lost. turn
// reports whether a turn was mid-flight. Returns false when nothing was running.
func captureInterruptedLocked(mt *managedTask, harness core.Harness, reason string, turn bool, now time.Time) (InterruptedWork, bool) {
	w := InterruptedWork{At: now, Harness: harness, Reason: reason, Turn: turn}
	for _, s := range mt.subagents {
		if s.Status == "running" {
			w.Subagents = append(w.Subagents, s)
		}
	}
	w.BgTasks = append([]core.BgTaskInfo(nil), mt.bgTasks...)
	return w, !w.empty()
}

// recordInterruptedLocked stores w for /resume-bg (when it still applies to the task's
// harness), appends a timeline note, and returns the note event for the caller to persist
// after releasing m.mu.
func (m *Manager) recordInterruptedLocked(taskID string, mt *managedTask, w InterruptedWork) core.Event {
	resumable := w.Harness == mt.task.ActiveHarness
	if resumable {
		if m.interrupted == nil {
			m.interrupted = make(map[string]InterruptedWork)
		}
		m.interrupted[taskID] = w
		m.saveInterruptedWorkLocked()
	}
	text := interruptedNoteText(w, resumable)
	mt.timeline = append(mt.timeline, TimelineItem{
		Kind:      "system",
		Harness:   w.Harness,
		Text:      text,
		Timestamp: w.At,
	})
	mt.streamTextIdx = -1
	mt.streamThinkIdx = -1
	return core.Event{
		TaskID:    taskID,
		RunID:     mt.task.ActiveRunID,
		Harness:   w.Harness,
		Type:      core.EventSystemNote,
		Text:      text,
		Timestamp: w.At,
	}
}

// interruptedNoteText renders "⏸ dxh reload stopped … · /resume-bg to restart it".
func interruptedNoteText(w InterruptedWork, resumable bool) string {
	var parts []string
	if w.Turn {
		parts = append(parts, "the running turn")
	}
	for _, s := range w.Subagents {
		parts = append(parts, fmt.Sprintf("agent “%s”", truncateLine(subagentLabel(s), 48)))
	}
	for _, b := range w.BgTasks {
		parts = append(parts, fmt.Sprintf("shell “%s”", truncateLine(bgTaskLabel(b), 48)))
	}
	if len(parts) > 4 {
		parts = append(parts[:3], fmt.Sprintf("%d more", len(parts)-3))
	}
	note := fmt.Sprintf("⏸ %s stopped %s", w.Reason, strings.Join(parts, ", "))
	if resumable {
		note += " · /resume-bg to have " + string(w.Harness) + " pick it back up"
	}
	return note
}

func subagentLabel(s core.SubagentInfo) string {
	if r := strings.TrimSpace(s.Role); r != "" {
		return r
	}
	if s.Type != "" {
		return s.Type
	}
	return s.ID
}

func bgTaskLabel(b core.BgTaskInfo) string {
	for _, v := range []string{b.Summary, b.Command, b.FullCommand, b.ID} {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return "background command"
}

const (
	resumePromptHeader = "Your session was interrupted"
	resumeTurnLine     = "- Your previous turn was interrupted before it finished.\n"
)

// withoutStoppedTurn adapts a /resume-bg prompt for a harness that re-attached to the turn
// the record calls stopped (Codex's shared app-server kept it running): it drops the
// "previous turn was interrupted" line, and if nothing else was stopped it just says so.
// Other prompts are returned unchanged.
func withoutStoppedTurn(prompt string) string {
	if !strings.HasPrefix(prompt, resumePromptHeader) || !strings.Contains(prompt, resumeTurnLine) {
		return prompt
	}
	prompt = strings.Replace(prompt, resumeTurnLine, "", 1)
	if !strings.Contains(prompt, "\n- ") {
		return "dxh restarted and reconnected to your running turn; nothing else was stopped. Carry on."
	}
	return prompt
}

// resumePrompt asks the harness to restart what was lost. Claude can resume a stopped
// background agent by its agent ID via SendMessage, so those IDs are spelled out.
func resumePrompt(w InterruptedWork) string {
	var b strings.Builder
	fmt.Fprintf(&b, resumePromptHeader+" (%s), which stopped work you had in progress:\n", w.Reason)
	if w.Turn {
		b.WriteString(resumeTurnLine)
	}
	for _, s := range w.Subagents {
		if w.Harness == core.HarnessClaude && s.ID != "" {
			fmt.Fprintf(&b, "- Background agent %q (agent ID %s) — resume it with SendMessage to %q so it continues where it left off.\n", subagentLabel(s), s.ID, s.ID)
		} else {
			fmt.Fprintf(&b, "- Subagent %q — relaunch it if its work is still needed.\n", subagentLabel(s))
		}
	}
	for _, t := range w.BgTasks {
		cmd := strings.TrimSpace(t.FullCommand)
		if cmd == "" {
			cmd = strings.TrimSpace(t.Command)
		}
		label := bgTaskLabel(t)
		if cmd != "" && cmd != label {
			fmt.Fprintf(&b, "- Background command %q: %s\n", label, cmd)
		} else {
			fmt.Fprintf(&b, "- Background command %q\n", label)
		}
	}
	b.WriteString("\nRestart whatever is still needed (resume the agents, re-run background commands such as dev servers in the background), skip anything that already finished or is no longer useful, then continue the task.")
	return b.String()
}

// InterruptedWork returns the pending record for a task (ok=false if none).
func (m *Manager) InterruptedWork(taskID string) (InterruptedWork, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	w, ok := m.interrupted[taskID]
	return w, ok
}

// InterruptedSessions counts sessions with stopped work waiting for /resume-bg.
func (m *Manager) InterruptedSessions() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.interrupted)
}

// ResumeInterrupted sends the resume prompt for a task's stopped work and clears the record.
func (m *Manager) ResumeInterrupted(taskID string) (InterruptedWork, error) {
	m.mu.Lock()
	w, ok := m.interrupted[taskID]
	if !ok {
		m.mu.Unlock()
		return InterruptedWork{}, fmt.Errorf("nothing was stopped in this session")
	}
	delete(m.interrupted, taskID)
	m.saveInterruptedWorkLocked()
	m.mu.Unlock()
	if err := m.SendPrompt(taskID, resumePrompt(w)); err != nil {
		m.mu.Lock()
		if _, exists := m.interrupted[taskID]; !exists {
			if m.interrupted == nil {
				m.interrupted = make(map[string]InterruptedWork)
			}
			m.interrupted[taskID] = w // keep it so the user can retry
			m.saveInterruptedWorkLocked()
		}
		m.mu.Unlock()
		return w, err
	}
	return w, nil
}

// clearInterruptedLocked drops a task's record (e.g. the harness restarted the work itself).
func (m *Manager) clearInterruptedLocked(taskID string) {
	if _, ok := m.interrupted[taskID]; ok {
		delete(m.interrupted, taskID)
		m.saveInterruptedWorkLocked()
	}
}

// clearInterruptedTurnLocked drops the "turn was stopped" part of a task's record once the
// harness turns out to still be running that turn; background work stays listed.
func (m *Manager) clearInterruptedTurnLocked(taskID string) {
	w, ok := m.interrupted[taskID]
	if !ok || !w.Turn {
		return
	}
	w.Turn = false
	if w.empty() {
		delete(m.interrupted, taskID)
	} else {
		m.interrupted[taskID] = w
	}
	m.saveInterruptedWorkLocked()
}
