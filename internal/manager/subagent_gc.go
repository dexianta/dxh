package manager

import (
	"strconv"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// Sub-agent clean-up: sessions another session started (dxh spawn, the MCP bridge, /parallel)
// pile up in the Catalog's SUB-AGENTS section long after their parent got its answer. The
// owning TUI sweeps them at startup and every few minutes: a sub-agent with no activity for
// subagent_gc_hours (24 by default; 0 turns it off) is killed & archived exactly like the
// Catalog's x/d does. Nothing is deleted: transcripts, files and worktrees stay on disk.

const (
	subagentGCSettingKey   = "subagent_gc_hours"
	defaultSubagentGCHours = 24
	// MaxSubagentGCHours (a year) keeps the window a sane duration: a bigger number must
	// never overflow into a negative window that sweeps everything.
	MaxSubagentGCHours = 24 * 365
)

// Sweep timing; variables so tests can run the loop quickly.
var (
	subagentGCInterval = 10 * time.Minute
	// subagentGCStartDelay lets the TUI report its open session and the first transcript
	// poll notice sessions running elsewhere before the startup sweep.
	subagentGCStartDelay = 10 * time.Second
)

// parseSubagentGCHours reads the setting: "" means the default, "0" or "off" turns it off.
func parseSubagentGCHours(v string) int {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "":
		return defaultSubagentGCHours
	case "off":
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return defaultSubagentGCHours
	}
	return min(max(n, 0), MaxSubagentGCHours)
}

// SubagentGCHours is how long a sub-agent may sit idle before it is archived (0 = never).
func (m *Manager) SubagentGCHours() int {
	return int(m.subagentGCHours.Load())
}

// SetSubagentGCHours saves the clean-up window (0 turns it off) and sweeps soon with it.
func (m *Manager) SetSubagentGCHours(hours int) error {
	hours = min(max(hours, 0), MaxSubagentGCHours)
	prev := m.subagentGCHours.Swap(int32(hours)) // before SaveSetting tells the windows
	if err := m.SaveSetting(subagentGCSettingKey, strconv.Itoa(hours)); err != nil {
		m.subagentGCHours.Store(prev)
		return err
	}
	select {
	case m.subagentGCKick <- struct{}{}:
	default:
	}
	return nil
}

// SetOpenTask records the session the one window in this process has open; the sweep never
// archives it. With several windows use SetOpenTaskFor.
func (m *Manager) SetOpenTask(taskID string) { m.SetOpenTaskFor("", taskID) }

// SetOpenTaskFor records the session window has open ("" when none). The sweep never archives a
// session any window has open.
func (m *Manager) SetOpenTaskFor(window, taskID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if taskID == "" {
		delete(m.openTasks, window)
		return
	}
	if m.openTasks == nil {
		m.openTasks = make(map[string]string)
	}
	m.openTasks[window] = taskID
}

func (m *Manager) taskOpenLocked(taskID string) bool {
	for _, id := range m.openTasks {
		if id == taskID {
			return true
		}
	}
	return false
}

// TakeSubagentGCNotice returns (and clears) how many sub-agents sweeps archived since the
// last call, and the window they used, for a quiet toast. With several windows each uses
// SubagentGCNoticeSince instead, so every one of them gets the toast.
func (m *Manager) TakeSubagentGCNotice() (archived, hours int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	archived, hours = m.subagentGCArchived, m.subagentGCNoticeHours
	m.subagentGCArchived = 0
	return archived, hours
}

// SubagentGCNoticeSince returns how many sub-agents sweeps archived since a reader saw total
// seen, the window they used, and the total to pass next time. Start a reader at
// SubagentGCNoticeSince(-1)'s total, so it never reports sweeps from before it existed.
func (m *Manager) SubagentGCNoticeSince(seen int) (archived, hours, total int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	total = m.subagentGCTotal
	if seen < 0 || seen >= total {
		return 0, m.subagentGCNoticeHours, total
	}
	return total - seen, m.subagentGCNoticeHours, total
}

// StartSubagentGC starts the periodic sweep. Only the TUI that owns the database calls it:
// a CLI command's manager sees every session as idle (it never runs them), so it must not.
func (m *Manager) StartSubagentGC() {
	m.subagentGCOnce.Do(func() { go m.subagentGCLoop() })
}

func (m *Manager) subagentGCLoop() {
	defer core.CrashOnPanic("manager.subagentGC")
	delay, interval := subagentGCStartDelay, subagentGCInterval
	select {
	case <-time.After(delay):
	case <-m.stopWatch:
		return
	}
	m.SweepIdleSubagents(time.Now())
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopWatch:
			return
		case <-ticker.C:
		case <-m.subagentGCKick:
		}
		m.SweepIdleSubagents(time.Now())
	}
}

// SweepIdleSubagents archives every sub-agent idle for longer than the configured window as
// of now, and returns how many it archived.
func (m *Manager) SweepIdleSubagents(now time.Time) int {
	hours := m.SubagentGCHours()
	if hours <= 0 {
		return 0
	}
	window := time.Duration(hours) * time.Hour

	// Plan under the read lock. Whether a task is a sub-agent (its parent exists) is decided
	// here, once: archiving a parent first must not turn its old child into a top-level session.
	m.mu.RLock()
	if m.shuttingDown {
		m.mu.RUnlock()
		return 0
	}
	var ids []string
	for id, mt := range m.tasks {
		if _, ok := m.tasks[mt.task.ParentTaskID]; !ok { // no parent ("" included): not a sub-agent
			continue
		}
		if m.subagentCollectableLocked(mt, now, window) {
			ids = append(ids, id)
		}
	}
	m.mu.RUnlock()
	if m.afterSubagentGCPlan != nil {
		m.afterSubagentGCPlan()
	}

	// Archive one at a time through KillTask's path, re-checking under the write lock in case
	// a prompt, a question or a pin landed in between. The store write happens off the lock.
	archived := 0
	for _, id := range ids {
		ok, err := m.killTask(id, func(mt *managedTask) bool {
			return !m.shuttingDown && m.subagentCollectableLocked(mt, now, window)
		})
		if ok && err == nil {
			archived++
		}
	}
	if archived > 0 {
		m.mu.Lock()
		m.subagentGCArchived += archived
		m.subagentGCTotal += archived
		m.subagentGCNoticeHours = hours
		m.mu.Unlock()
		m.notify("", "subagent_gc")
	}
	return archived
}

// subagentCollectableLocked reports whether mt may be archived: idle past the window, nothing
// pending, not pinned, not open in the TUI, and not the parent of a sub-agent still active.
// Callers hold m.mu (read or write).
func (m *Manager) subagentCollectableLocked(mt *managedTask, now time.Time, window time.Duration) bool {
	id := mt.task.ID
	if m.taskOpenLocked(id) || m.subagentBusyLocked(mt) || m.taskPinnedLocked(mt) {
		return false
	}
	if now.Sub(taskLastActivity(mt)) <= window {
		return false
	}
	for _, child := range m.tasks {
		if child.task.ParentTaskID != id || child == mt {
			continue
		}
		if m.subagentBusyLocked(child) || now.Sub(taskLastActivity(child)) <= window {
			return false
		}
	}
	return true
}

// subagentBusyLocked: working, waiting on the user, or holding work that's in flight or
// stopped by a restart and waiting for /reload to pick it back up.
func (m *Manager) subagentBusyLocked(mt *managedTask) bool {
	if mt.task.State == core.StateRunning || mt.task.State == core.StateNeedsInput {
		return true
	}
	if mt.pendingInput != nil || len(mt.pendingQueue) > 0 || mt.pendingBgConflict != nil {
		return true
	}
	if hasBackgroundWorkLocked(mt) || mt.launching || mt.externalActive || mt.dispatchingQueued ||
		mt.interruptingForQueue || len(mt.queuedPrompts) > 0 {
		return true
	}
	if worker := m.supervisedByLocked(mt.task.ID); worker != nil && worker.sup.on() && worker.sup.SupervisorID == mt.task.ID {
		return true // its next check may be a long turn away
	}
	_, stopped := m.interrupted[mt.task.ID]
	return stopped
}

// taskPinnedLocked reports a ★ on the session, under either key the Catalog may have used
// (its native session, or the dxh task before a native ID existed).
func (m *Manager) taskPinnedLocked(mt *managedTask) bool {
	if m.sessionMeta["task:"+mt.task.ID].Pinned {
		return true
	}
	return mt.nativeID != "" && m.sessionMeta[string(mt.task.ActiveHarness)+":"+mt.nativeID].Pinned
}

// taskLastActivity is the newest of the last message and the task's own update time (plus
// local turns, adapter events and transcript writes, so a session in use is never "idle").
func taskLastActivity(mt *managedTask) time.Time {
	last := mt.task.UpdatedAt
	for _, t := range []time.Time{latestTimelineMessageTime(mt.timeline), mt.lastLocalTurnAt, mt.lastAdapterEventAt, mt.lastFileMod} {
		if t.After(last) {
			last = t
		}
	}
	return last
}
