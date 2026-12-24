package manager

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// InterruptedWork records work a session lost when dxh stopped its harness subprocess
// (a /reload or /update, quit, a crash): a turn that was mid-flight and/or background agents
// and shells. Work a reload paused is resumed automatically on the next start (AutoResume);
// work a quit or crash stopped waits for the next /reload, which picks everything back up.
type InterruptedWork struct {
	At         time.Time           `json:"at"`
	Harness    core.Harness        `json:"harness"`
	Reason     string              `json:"reason"`
	Turn       bool                `json:"turn,omitempty"` // a turn was running / waiting on input
	Subagents  []core.SubagentInfo `json:"subagents,omitempty"`
	BgTasks    []core.BgTaskInfo   `json:"bg_tasks,omitempty"`
	AutoResume bool                `json:"auto_resume,omitempty"` // paused by a reload: dxh picks it back up itself
	// Settled is when dxh had stopped the harness process itself (Close waited for it to
	// exit). Transcript writes up to then were that process's last ones, so the pickup needn't
	// wait for them to settle; a write after it came from someone else.
	Settled time.Time `json:"settled,omitempty"`
}

func (w InterruptedWork) empty() bool {
	return len(w.Subagents) == 0 && len(w.BgTasks) == 0
}

const (
	reasonRestart = "dxh restart" // a deliberate quit
	reasonReload  = "dxh reload"
	reasonCrash   = "dxh crash" // dxh stopped without a clean shutdown (see inflight.go)
)

// pausedTurn reports a turn-only record: a turn that was actively running when a /reload or
// a crash cut it off, with no background work. Those are picked back up too — unlike a
// deliberate quit, which only records background work.
func (w InterruptedWork) pausedTurn() bool {
	return w.empty() && w.Turn && w.AutoResume && (w.Reason == reasonReload || w.Reason == reasonCrash)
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
	dropped := false
	for id, w := range recs {
		mt, live := m.tasks[id]
		// A prompt sent after the interruption supersedes the stopped turn.
		superseded := live && w.Turn && lastUserMessageAt(mt).After(w.At)
		switch {
		case !live, w.empty() && (!w.pausedTurn() || superseded):
			// Task killed/archived, a turn the user has since moved on from, or a legacy
			// turn-only record (e.g. a session that was only waiting on the user).
			delete(recs, id)
			dropped = true
		case superseded:
			w.Turn = false // keep the background work, drop the stale "turn was interrupted"
			recs[id] = w
			dropped = true
		}
	}
	m.interrupted = recs
	// Persisted by the TUI that claims the journal (RecoverInFlightWork), never by a CLI
	// command or second TUI sharing the database.
	m.interruptedPurged = dropped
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

// captureInterruptedLocked snapshots mt's ongoing background work (running subagents and/or
// background tasks) that is about to be lost. turn adds extra context when a turn was also
// mid-flight (StateRunning), but a turn alone never creates a record here (a /reload or a
// crash records a running turn on its own — see pausedTurn).
func captureInterruptedLocked(mt *managedTask, harness core.Harness, reason string, turn bool, now time.Time) (InterruptedWork, bool) {
	w := InterruptedWork{At: now, Harness: harness, Reason: reason}
	for _, s := range mt.subagents {
		if s.Status == "running" {
			w.Subagents = append(w.Subagents, s)
		}
	}
	w.BgTasks = append([]core.BgTaskInfo(nil), mt.bgTasks...)
	if w.empty() {
		return InterruptedWork{}, false
	}
	w.Turn = turn
	return w, true
}

// recordInterruptedLocked stores w for pickup by /reload (when it still applies to the task's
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
	mt.appendTimelineLocked(TimelineItem{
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

// interruptedNoteText renders the timeline note: "⏸ dxh reload paused … · picking it back up
// after the reload", or for a quit/crash "⏸ dxh restart stopped … · /reload to pick it back up".
func interruptedNoteText(w InterruptedWork, resumable bool) string {
	var parts []string
	if w.Turn {
		parts = append(parts, "the running turn")
	}
	for _, s := range w.Subagents {
		parts = append(parts, fmt.Sprintf("agent “%s”", core.OneLine(subagentLabel(s), 48)))
	}
	for _, b := range w.BgTasks {
		parts = append(parts, fmt.Sprintf("shell “%s”", core.OneLine(bgTaskLabel(b), 48)))
	}
	if len(parts) > 4 {
		parts = append(parts[:3], fmt.Sprintf("%d more", len(parts)-3))
	}
	if w.AutoResume && resumable && w.Reason == reasonCrash {
		return fmt.Sprintf("⏸ %s stopped %s · picking it back up", w.Reason, strings.Join(parts, ", "))
	}
	if w.AutoResume && resumable {
		return fmt.Sprintf("⏸ %s paused %s · picking it back up after the reload", w.Reason, strings.Join(parts, ", "))
	}
	note := fmt.Sprintf("⏸ %s stopped %s", w.Reason, strings.Join(parts, ", "))
	if resumable {
		note += " · /reload to pick it back up"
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

// withoutStoppedTurn adapts a resume prompt for a harness that re-attached to the turn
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

// AllInterruptedWork returns a snapshot of all pending interrupted-work records keyed by
// task ID so catalog renders avoid per-task RPCs.
func (m *Manager) AllInterruptedWork() map[string]InterruptedWork {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]InterruptedWork, len(m.interrupted))
	for k, v := range m.interrupted {
		out[k] = v
	}
	return out
}

// InterruptedSessions counts sessions with stopped work waiting for a /reload (work a reload
// already paused is picked back up automatically and isn't counted).
func (m *Manager) InterruptedSessions() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, w := range m.interrupted {
		if !w.AutoResume {
			n++
		}
	}
	return n
}

// SetResumeAfterRestart marks the coming shutdown as a reload: whatever it interrupts — and
// anything an earlier quit or crash left stopped — is picked back up on the next start.
func (m *Manager) SetResumeAfterRestart(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resumeAfterRestart = on
	if on {
		m.markStoppedWorkForResumeLocked()
	}
}

// MarkStoppedWorkForResume marks everything an earlier quit or crash left stopped for pickup,
// as a reload does, but without flagging the coming shutdown: for a session owner that keeps
// running while a window restarts (dxh server).
func (m *Manager) MarkStoppedWorkForResume() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.markStoppedWorkForResumeLocked()
}

func (m *Manager) markStoppedWorkForResumeLocked() {
	changed := false
	for id, w := range m.interrupted {
		if !w.AutoResume {
			w.AutoResume = true
			m.interrupted[id] = w
			changed = true
		}
	}
	if changed {
		m.saveInterruptedWorkLocked()
	}
}

// PendingAutoResume counts sessions whose work a reload paused and dxh should resume itself.
func (m *Manager) PendingAutoResume() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, w := range m.interrupted {
		if w.AutoResume {
			n++
		}
	}
	return n
}

// ResumeAfterReload picks back up every session a reload (or crash) paused. It returns how
// many were resumed and how many must wait because their transcript is still being written —
// the stopped harness's last writes settling, or an orphaned one still running — which the
// caller retries shortly. A failed resume keeps its record, so the next start retries it.
func (m *Manager) ResumeAfterReload() (resumed, waiting int, err error) {
	m.mu.RLock()
	var ids []string
	for id, w := range m.interrupted {
		if w.AutoResume {
			ids = append(ids, id)
		}
	}
	m.mu.RUnlock()
	for _, id := range ids {
		if _, rerr := m.ResumeInterrupted(id); rerr != nil {
			if errors.Is(rerr, ErrDraining) {
				return resumed, 0, nil // left marked, for the next start
			}
			if errors.Is(rerr, ErrExternalSessionActive) {
				waiting++
			} else if err == nil {
				err = rerr
			}
			continue
		}
		resumed++
	}
	return resumed, waiting, err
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
	force := false
	if mt := m.tasks[taskID]; mt != nil && !w.Settled.IsZero() && mt.liveAdapter == nil {
		// dxh stopped this harness itself: its own last transcript writes don't mean another
		// process is driving the session, unless something wrote after it was gone.
		mod, found := transcriptModTime(mt.task.ActiveHarness, mt.nativeID)
		force = !found || !mod.After(w.Settled)
	}
	m.mu.Unlock()
	if err := m.sendPromptInternal(taskID, resumePrompt(w), nil, force); err != nil {
		m.mu.Lock()
		if _, exists := m.interrupted[taskID]; !exists {
			if m.interrupted == nil {
				m.interrupted = make(map[string]InterruptedWork)
			}
			m.interrupted[taskID] = w // keep it so the user can retry
			m.saveInterruptedWorkLocked()
		}
		m.mu.Unlock()
		m.notify(taskID, "state")
		return w, err
	}
	return w, nil
}

// clearInterruptedLocked drops a task's record (e.g. the harness restarted the work itself).
func (m *Manager) clearInterruptedLocked(taskID string) bool {
	if _, ok := m.interrupted[taskID]; ok {
		delete(m.interrupted, taskID)
		m.saveInterruptedWorkLocked()
		return true
	}
	return false
}

// clearInterruptedTurnLocked drops the "turn was stopped" part of a task's record once the
// harness turns out to still be running that turn; background work stays listed.
func (m *Manager) clearInterruptedTurnLocked(taskID string) bool {
	w, ok := m.interrupted[taskID]
	if !ok || !w.Turn {
		return false
	}
	w.Turn = false
	if w.empty() {
		delete(m.interrupted, taskID)
	} else {
		m.interrupted[taskID] = w
	}
	m.saveInterruptedWorkLocked()
	return true
}
