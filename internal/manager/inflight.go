package manager

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// inflightWorkSettingKey is dxh's write-ahead journal of the work its own harness processes
// are doing right now: per session, a running turn and/or background agents and shells.
// It is rewritten from live state whenever a task is saved or its background work changes,
// and cleared by a clean shutdown (Close records what it stops instead). Anything still in it
// when the TUI next starts was cut off without a shutdown — a crash, a kill, a closed
// terminal — and is picked back up like a reload.
//
// Only harness processes dxh launched are journaled (a session observed through its native
// transcript is driven by another process and keeps running on its own), and only a turn dxh
// itself started counts — the same rules Close records by.
const inflightWorkSettingKey = "inflight_work"

// inflightLocked computes the journal from live state (m.mu held).
func (m *Manager) inflightLocked() map[string]InterruptedWork {
	out := make(map[string]InterruptedWork)
	for id, mt := range m.tasks {
		if mt.liveAdapter == nil && !mt.launching {
			continue
		}
		turn := runningOwnTurn(mt)
		w, ok := captureInterruptedLocked(mt, mt.task.ActiveHarness, reasonCrash, turn, time.Time{})
		if !ok && turn {
			w, ok = InterruptedWork{Harness: mt.task.ActiveHarness, Reason: reasonCrash, Turn: true}, true
		}
		if ok {
			w.AutoResume = true
			out[id] = w
		}
	}
	return out
}

// syncInflight rewrites the journal when the live work changed. It runs on the persist
// worker (so writes are serialized and always carry the newest state) and only in the
// process that claimed the journal (see RecoverInFlightWork).
func (m *Manager) syncInflight() {
	m.syncAgentMessages()
	m.mu.RLock()
	if !m.journalOwner || m.shuttingDown {
		m.mu.RUnlock()
		return
	}
	recs := m.inflightLocked()
	m.mu.RUnlock()
	key, err := json.Marshal(recs)
	if err != nil || string(key) == m.lastInflight {
		return
	}
	now := time.Now()
	for id, w := range recs {
		w.At = now
		recs[id] = w
	}
	if b, err := json.Marshal(recs); err == nil && m.store.SetSetting(inflightWorkSettingKey, string(b)) == nil {
		m.lastInflight = string(key) // a failed write is retried on the next change
	}
}

// runningOwnTurn reports a turn dxh's own harness process is running: StateRunning (never
// StateNeedsInput, which waits on the user) and not a turn another process drove that dxh
// only observed through the transcript.
func runningOwnTurn(mt *managedTask) bool {
	return mt.task.State == core.StateRunning && !mt.externalActive
}

// OwnsJournal reports whether this process claimed the journal (RecoverInFlightWork): only
// that TUI picks paused work back up, so a second TUI or a CLI command never wakes sessions.
func (m *Manager) OwnsJournal() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.journalOwner
}

// queueInflightSync schedules a journal rewrite after a change that doesn't save the task
// row (background work appearing or ending, an adapter exiting).
func (m *Manager) queueInflightSync() {
	m.enqueuePersist(m.syncInflight)
}

// RecoverInFlightWork claims the journal for this process and turns whatever the previous
// run left in it — work cut off without a shutdown — into interrupted records that dxh picks
// back up by itself. Call it once, from the TUI that owns the database, before building the
// model; CLI commands sharing the database must not (they'd mistake the live TUI's journal
// for a crash). Returns how many sessions it recovered.
func (m *Manager) RecoverInFlightWork() int {
	raw, _ := m.store.GetSetting(inflightWorkSettingKey)
	messages, _ := m.store.GetSetting(agentMessagesSettingKey)
	var recs map[string]InterruptedWork
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &recs)
	}

	m.mu.Lock()
	m.journalOwner = true
	m.lastInflight = "{}"
	if m.interruptedPurged {
		m.saveInterruptedWorkLocked() // persist what loadInterruptedWork dropped as stale
		m.interruptedPurged = false
	}
	now := time.Now() // after the user's latest prompt, so the record isn't read as superseded
	var notes []core.Event
	for id, w := range recs {
		mt, ok := m.tasks[id]
		if !ok || w.Harness != mt.task.ActiveHarness {
			continue
		}
		if m.supervisedByLocked(id) != nil {
			continue // likewise done over (loadSupervision)
		}
		if old, recorded := m.interrupted[id]; recorded {
			// e.g. background work an earlier quit stopped: keep it alongside what the crash cut off.
			w.Subagents = mergeSubagents(old.Subagents, w.Subagents)
			w.BgTasks = mergeBgTasks(old.BgTasks, w.BgTasks)
		}
		w.Reason = reasonCrash
		w.AutoResume = true
		w.At = now
		notes = append(notes, m.recordInterruptedLocked(id, mt, w))
	}
	m.restoreAgentMessagesLocked(messages)
	m.mu.Unlock()

	// Queued after the recovered records, so a kill in between can't lose them.
	m.enqueuePersist(func() { _ = m.store.SetSetting(inflightWorkSettingKey, "{}") })
	for _, ev := range notes {
		evCopy := ev
		m.enqueuePersist(func() { _, _ = m.store.AppendEvent(evCopy) })
	}
	return len(notes)
}

// MarkUncleanExit flags the coming shutdown as unplanned (the TUI panicked or was killed):
// like a reload, whatever it stops — a running turn included — is picked back up on the
// next start.
func (m *Manager) MarkUncleanExit() {
	m.mu.Lock()
	m.resumeAfterRestart = true // not SetResumeAfterRestart: work an earlier quit stopped stays put
	m.uncleanExit = true
	m.mu.Unlock()
}

func mergeSubagents(a, b []core.SubagentInfo) []core.SubagentInfo {
	out := append([]core.SubagentInfo(nil), b...)
	for _, s := range a {
		if !slices.ContainsFunc(out, func(x core.SubagentInfo) bool { return x.ID == s.ID }) {
			out = append(out, s)
		}
	}
	return out
}

func mergeBgTasks(a, b []core.BgTaskInfo) []core.BgTaskInfo {
	out := append([]core.BgTaskInfo(nil), b...)
	for _, t := range a {
		if !slices.ContainsFunc(out, func(x core.BgTaskInfo) bool { return x.ID == t.ID }) {
			out = append(out, t)
		}
	}
	return out
}

// lastUserMessageAt is when the session last got a prompt (zero if never).
func lastUserMessageAt(mt *managedTask) time.Time {
	var latest time.Time
	for _, it := range mt.timeline {
		if it.Kind == "user" && it.Timestamp.After(latest) {
			latest = it.Timestamp
		}
	}
	return latest
}
