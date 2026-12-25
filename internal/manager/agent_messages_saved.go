package manager

import (
	"cmp"
	"encoding/json"
	"slices"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// Open agent messages survive a restart: Manager.deliveries is written to the settings table
// whenever it changes, and the process that claims the in-flight journal (RecoverInFlightWork)
// takes it up again. A message can arrive twice if dxh is killed at the wrong moment, but it
// doesn't get lost.
const agentMessagesSettingKey = "agent_messages"

type savedMessages struct {
	// Auto: dxh carries on by itself (a reload, an update, a crash). After a deliberate stop
	// nothing wakes a session: messages wait in its paused queue.
	Auto     bool           `json:"auto,omitempty"`
	Messages []savedMessage `json:"messages,omitempty"`
}

type savedMessage struct {
	To       string                `json:"to"`
	From     string                `json:"from"`
	FromName string                `json:"from_name,omitempty"`
	Mode     core.AgentMessageMode `json:"mode"`
	Text     string                `json:"text,omitempty"`   // until the harness has it
	Begun    bool                  `json:"begun,omitempty"`  // already in the timeline
	Handed   bool                  `json:"handed,omitempty"` // the harness has it
	Since    time.Time             `json:"since,omitzero"`
	Replied  bool                  `json:"replied,omitempty"`
	Notified bool                  `json:"notified,omitempty"`
}

// savedMessagesLocked is the open messages as they are saved.
func (m *Manager) savedMessagesLocked(auto bool) string {
	ds := make([]*agentDelivery, 0, len(m.deliveries))
	for _, d := range m.deliveries {
		ds = append(ds, d)
	}
	slices.SortFunc(ds, func(a, b *agentDelivery) int { return cmp.Compare(a.id, b.id) })
	out := savedMessages{Auto: auto}
	for _, d := range ds {
		s := savedMessage{
			To: d.to, From: d.fromTaskID, FromName: d.fromName, Mode: d.mode,
			Begun: d.begun, Handed: d.handed, Since: d.since, Replied: d.replied, Notified: d.notified,
		}
		switch {
		case d.handed:
		case d.mode == core.AgentMsgReply:
			s.Text = redactSecrets(d.text) // a transcript excerpt, saved like the transcript
		default:
			s.Text = d.text
		}
		out.Messages = append(out.Messages, s)
	}
	if len(out.Messages) == 0 {
		return ""
	}
	b, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(b)
}

// syncAgentMessages saves the open messages if they changed. Persist worker only, like
// syncInflight, and only for the process that owns the journal.
func (m *Manager) syncAgentMessages() {
	m.mu.RLock()
	if !m.journalOwner || m.shuttingDown {
		m.mu.RUnlock()
		return
	}
	val := m.savedMessagesLocked(true)
	m.mu.RUnlock()
	if val != m.lastAgentMessages && m.store.SetSetting(agentMessagesSettingKey, val) == nil {
		m.lastAgentMessages = val
	}
}

// closeAgentMessagesLocked saves the open messages as dxh stops and releases whoever is
// waiting on one; the answer reaches a waiting session as a message after the restart.
func (m *Manager) closeAgentMessagesLocked() {
	if m.journalOwner {
		val := m.savedMessagesLocked(m.resumeAfterRestart || m.drain == DrainLeaving)
		m.enqueuePersist(func() { _ = m.store.SetSetting(agentMessagesSettingKey, val) })
	}
	stopWaiting := func(d *agentDelivery) {
		if d == nil || !d.waiting() || d.resolved {
			return
		}
		select {
		case d.doneCh <- agentTurnResult{err: errDxhStopping}:
		default:
		}
	}
	for _, mt := range m.tasks {
		for _, d := range slices.Concat(mt.activeDeliveries, mt.deferredDeliveries) {
			stopWaiting(d)
		}
		for _, q := range mt.queuedPrompts {
			stopWaiting(q.delivery)
		}
	}
	for _, d := range m.deliveries { // one taken off a queue and not sent yet is only here
		stopWaiting(d)
	}
}

// restoreAgentMessagesLocked takes up the messages the last process left open. Call it once
// the interrupted-work records are in place: they say which sessions carry on.
func (m *Manager) restoreAgentMessagesLocked(raw string) {
	m.lastAgentMessages = raw
	var saved savedMessages
	if raw == "" || json.Unmarshal([]byte(raw), &saved) != nil {
		return
	}
	m.restoredAt = time.Now()
	hold := func(d *agentDelivery) { // wait in the session's queue for the user
		mt := m.tasks[d.to]
		d.outbox, d.notified = false, true
		mt.queuedPrompts = append(mt.queuedPrompts, queuedPrompt{id: newID("q"), text: d.text, shown: d.begun, delivery: d})
		mt.queuePaused = true
		mt.lastActivity = "Agent message waiting (Enter to send)"
	}
	for _, s := range saved.Messages {
		if s.Mode == core.AgentMsgReply {
			if to := m.replyDestinationLocked(s.To); to != s.To {
				s.To, s.Begun = to, false
			}
		} else {
			s.From = m.replyDestinationLocked(s.From)
		}
		d := &agentDelivery{
			id: m.deliverySeq.Add(1), fromTaskID: s.From, fromName: s.FromName, mode: s.Mode,
			promoted: true, startIdx: -1, since: s.Since,
			begun: s.Begun, handed: s.Handed, replied: s.Replied, notified: s.Notified,
		}
		mt := m.tasks[s.To]
		switch {
		case mt == nil:
			m.settleLocked(&managedTask{task: core.Task{ID: s.To, Name: s.To}}, []*agentDelivery{d}, stoppedClosed)
		case !s.Handed:
			// The harness never got it: send it (again).
			m.openDeliveryLocked(d, s.To, s.Text)
			if saved.Auto {
				d.outbox = true
				if w, ok := m.interrupted[s.To]; ok && w.empty() && mt.nativeID == "" {
					// The turn that was cut off is this message, on a harness still starting.
					m.clearInterruptedLocked(s.To)
				}
			} else {
				hold(d)
			}
		default:
			m.openDeliveryLocked(d, s.To, "")
			mt.activeDeliveries = append(mt.activeDeliveries, d)
			if _, stopped := m.interrupted[s.To]; !stopped {
				m.settleTurnLocked(mt, stoppedRestart)
			}
		}
	}
	if !saved.Auto {
		for _, d := range m.outboxLocked() { // what settling the above had to say
			hold(d)
		}
	}
	m.queueInflightSync()
}

// pickupWait bounds how long messages wait for the sessions a restart paused to be picked
// back up first. The owner tries for about two minutes (host.Local.ResumePausedWork).
const pickupWait = 3 * time.Minute

// awaitsPickupLocked reports a session about to be told to carry on after a restart: that
// comes before any message.
func (m *Manager) awaitsPickupLocked(taskID string) bool {
	w, ok := m.interrupted[taskID]
	return ok && w.AutoResume && time.Since(m.restoredAt) < pickupWait
}
