package manager

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dexianta/dxh/internal/core"
)

// The drain gate: an owner on its way out (a dxh server leaving when idle, or being stopped,
// docs/server.md §8.2) first stops the manager from starting turns, so nothing starts between
// "nothing is happening" and the exit.

// ErrDraining refuses a new prompt or session while the owner is on its way out.
var ErrDraining = errors.New("the dxh server is stopping once its current work finishes")

// Why an owner drains, as Draining reports it.
const (
	DrainLeaving    = "leaving"    // idle exit: no window is attached to hear it
	DrainStopping   = "stopping"   // `dxh server stop`
	DrainRestarting = "restarting" // `dxh server restart`
)

// UpdateDraining tells windows the owner started or stopped draining (Draining says which).
const UpdateDraining = "draining"

// BusyReason says what keeps the manager from being idle: a turn running or starting, a prompt
// queued or waiting on the user's answer, or a harness's background work. "" means idle.
func (m *Manager) BusyReason() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.busyReasonLocked()
}

// DrainIfIdle stops the manager from starting turns if it is idle, in one step, so nothing
// starts in between. It returns "" when it did, and otherwise what is still going on.
func (m *Manager) DrainIfIdle() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if why := m.busyReasonLocked(); why != "" {
		return why
	}
	m.drain = DrainLeaving
	return ""
}

// Drain stops the manager from starting turns from outside, whatever is going on, for why
// (DrainStopping, DrainRestarting). What is running finishes and queues run out; BusyReason
// says when that is done.
func (m *Manager) Drain(why string) {
	m.mu.Lock()
	m.drain = why
	m.mu.Unlock()
	m.notify("", UpdateDraining)
}

// Undrain lets the manager start turns again.
func (m *Manager) Undrain() {
	m.mu.Lock()
	was := m.drain
	m.drain = ""
	m.mu.Unlock()
	if was != "" {
		m.wakeCron() // jobs that came due meanwhile
	}
	if was != "" && was != DrainLeaving {
		m.notify("", UpdateDraining)
	}
}

// Draining says why the manager refuses new turns, or "" if it doesn't.
func (m *Manager) Draining() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.drain
}

func (m *Manager) busyReasonLocked() string {
	var busy []string
	for _, mt := range m.tasks {
		var why string
		switch {
		case mt.launching:
			why = "starting"
		case mt.dispatchingQueued:
			// A queued prompt taken off the queue and not yet sent: the task still looks idle
			// and its queue empty, but leaving now would lose the prompt.
			why = "sending a queued prompt"
		case mt.pendingInput != nil:
			why = "waiting on you"
		case len(mt.queuedPrompts) > 0:
			why = fmt.Sprintf("%d queued", len(mt.queuedPrompts))
		case mt.liveAdapter != nil && (mt.task.State == core.StateRunning || mt.task.State == core.StateNeedsInput):
			why = "working"
		case mt.liveAdapter != nil && hasBackgroundWorkLocked(mt):
			why = "background work"
		case len(mt.deferredDeliveries) > 0:
			why = "sending its reply"
		case m.superviseBusyLocked(mt):
			why = "being supervised"
		default:
			continue
		}
		label := strings.TrimSpace(mt.task.Name)
		if label == "" {
			label = mt.task.ID
		}
		busy = append(busy, label+" ("+why+")")
	}
	for _, d := range m.outboxLocked() {
		if !d.blocked { // one held up by a session's own CLI is saved, and can wait days
			busy = append(busy, d.fromName+" (sending its reply)")
		}
	}
	switch len(busy) {
	case 0:
		return ""
	case 1:
		return busy[0]
	default:
		return fmt.Sprintf("%s and %d more", busy[0], len(busy)-1)
	}
}
