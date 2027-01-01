package manager

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/core"
)

const maxAutoReplyBytes = 16 * 1024

const hqReplySuccessorPrefix = "hq.reply_successor."

// bgReplyGrace is how long an idle session's background work must have been over before the
// reply that waited for it is sent (harnesses like Claude start a follow-up turn to report
// it). needsUserGrace is how long a message must be stuck on the user before its sender is
// told, so a question answered right away wakes nobody. Overridden in tests.
var (
	bgReplyGrace   = 1500 * time.Millisecond
	needsUserGrace = 20 * time.Second
)

var errDxhStopping = errors.New("dxh is stopping; if it carries on after a restart, the answer arrives as a message")

type agentTurnResult struct {
	task  core.Task
	reply string
	err   error
}

// agentDelivery is one message between sessions, from when it is sent until it is settled:
// for a request, when its sender has been told how it ended; for a reply (AgentMsgReply),
// when the harness it is for has taken it. Every open one with a sending session is in
// Manager.deliveries, which is also what survives a restart (agent_messages_saved.go).
type agentDelivery struct {
	id         uint64
	to         string // the session it was sent to
	fromTaskID string // "" when a human sent it from outside a session
	fromName   string
	mode       core.AgentMessageMode
	text       string // as sent to the harness
	doneCh     chan agentTurnResult
	startIdx   int       // where its turn starts in the timeline; -1 = go by since
	since      time.Time // when its turn started
	outbox     bool      // not accepted by the session it is for yet (see flushOutbox)
	blocked    bool      // in the outbox because that session is open in its own CLI
	begun      bool      // in the timeline, its turn started
	handed     bool      // the harness has it
	replied    bool      // target explicitly messaged fromTaskID back during this turn
	promoted   bool      // the sync sender stopped waiting: the outcome goes out as a message
	resolved   bool
	// onEnd, if set, hears how it ended instead of a sender, with what the turn added to the
	// timeline. It is called once, with m.mu held (cron.go).
	onEnd func(items []TimelineItem, end deliveryEnd)

	stuckSince time.Time // since when it has been waiting on the user
	notified   bool      // its sender was told so
}

// waiting reports that the sender is blocked on the answer.
func (d *agentDelivery) waiting() bool { return d.doneCh != nil && !d.promoted }

// deliveryEnd is how a request ended.
type deliveryEnd struct {
	kind   deliveryEndKind
	detail string // the error, or why it didn't finish
}

type deliveryEndKind int

const (
	endFinished deliveryEndKind = iota
	endFailed
	endStopped // it didn't get to finish
)

var (
	finished         = deliveryEnd{kind: endFinished}
	stoppedCancelled = deliveryEnd{endStopped, "the user cancelled this turn (don't start it again unless they ask)"}
	stoppedForQueue  = deliveryEnd{endStopped, "another message interrupted this turn"}
	stoppedClosed    = deliveryEnd{endStopped, "this session was closed"}
	stoppedCompacted = deliveryEnd{endStopped, "the user compacted this session during the turn"}
	stoppedExited    = deliveryEnd{endStopped, "its agent process exited before finishing the turn"}
	stoppedNative    = deliveryEnd{endStopped, "the user took this session over in its own CLI"}
	stoppedRemoved   = deliveryEnd{endStopped, "the user removed your message from this session's queue before it started"}
	stoppedRestart   = deliveryEnd{endStopped, "dxh stopped before this turn finished, and it wasn't picked back up"}
)

func failedWith(msg string) deliveryEnd { return deliveryEnd{endFailed, strings.TrimSpace(msg)} }

// report is what the sender is told, given what the target wrote during the turn. Never empty.
func (e deliveryEnd) report(wrote, targetID string) string {
	switch e.kind {
	case endFailed:
		if e.detail != "" && !strings.Contains(wrote, e.detail) {
			wrote = strings.TrimSpace(wrote + "\n\nError: " + e.detail)
		}
		if wrote == "" {
			return "Error: the turn failed"
		}
		return wrote
	case endStopped:
		out := "(dxh) Didn't finish: " + e.detail + "."
		if wrote != "" {
			out += "\n\nWritten before it stopped:\n" + wrote
		}
		return out
	}
	if wrote == "" {
		return fmt.Sprintf("(dxh) Finished without writing a reply; `dxh read %s` shows what it did.", targetID)
	}
	return wrote
}

// SendAgentMessage delivers a cross-session message from one session (or user @mention) to targetRef,
// optionally waiting for the target turn to finish and returning its latest assistant reply.
func (m *Manager) SendAgentMessage(ctx context.Context, fromLabel, targetRef, message string, wait bool) (targetTask core.Task, reply string, err error) {
	return m.SendAgentMessageWithSender(ctx, "", fromLabel, targetRef, message, wait)
}

// SendAgentMessageWithSender delivers a cross-session message from callerTaskID (empty when sent
// by a human outside a session) to targetRef.
//
// Collaboration semantics when fromTaskID != "":
//   - Sync (wait=true): tags the message so the target knows the sender is blocked waiting and
//     waits for this specific prompt's turn (including queued turns and active background work).
//     If ctx expires before the target finishes, the delivery is promoted to a one-shot async
//     auto-reply so the target's final answer is still delivered back to fromTaskID.
//   - Async (wait=false): tags the message with fromTaskID and tells the target how to reply via
//     `dxh send <fromTaskID> "..." --no-wait`. If the target finishes its turn (and any background
//     work) without explicitly messaging fromTaskID back, dxh automatically forwards its final
//     reply once as a [Reply from <target>] message (which never loops back).
//
// Either way the sender hears how it ended even when the turn never finished (cancelled,
// closed, crashed, ...), and is told once if the target is stuck waiting on the user; a sync
// sender stops waiting then, and gets the outcome as a message.
func (m *Manager) SendAgentMessageWithSender(ctx context.Context, fromTaskID, fromLabel, targetRef, message string, wait bool) (targetTask core.Task, reply string, err error) {
	target, err := m.ResolveTask(targetRef)
	if err != nil {
		return core.Task{}, "", err
	}

	fromTaskID = strings.TrimSpace(fromTaskID)
	fromLabel = strings.TrimSpace(fromLabel)

	// If the caller is itself servicing a request from target.ID, this answers it: once it is
	// sent, dxh won't forward the caller's final reply as well, and an async one is marked as a
	// reply so the requester summarizing for the user won't bounce back to us.
	repliedToRequest := fromTaskID != "" && fromTaskID != target.ID && m.answersRequest(fromTaskID, target.ID, false)

	mode := core.AgentMsgAsync
	if wait {
		mode = core.AgentMsgSync
	} else if repliedToRequest {
		mode = core.AgentMsgReply
	}

	var formatted string
	if fromTaskID != "" {
		if fromLabel == "" {
			if snap, ok := m.Snapshot(fromTaskID); ok {
				fromLabel = snap.Task.Name
			}
		}
		formatted = core.FormatAgentMessageWithOptions(core.AgentMessageOptions{
			FromName: fromLabel,
			FromID:   fromTaskID,
			Body:     message,
			Mode:     mode,
		})
	} else if fromLabel != "" {
		formatted = core.FormatAgentMessage(fromLabel, message)
	} else {
		formatted = message
	}

	var d *agentDelivery
	if wait || fromTaskID != "" {
		d = &agentDelivery{
			id:         m.deliverySeq.Add(1),
			fromTaskID: fromTaskID,
			fromName:   fromLabel,
			mode:       mode,
		}
		if wait {
			d.doneCh = make(chan agentTurnResult, 1)
		}
	}

	if err := m.sendPrompt(target.ID, formatted, nil, false, false, d, true); err != nil {
		return target, "", err
	}
	if repliedToRequest {
		m.answersRequest(fromTaskID, target.ID, true)
	}
	if !wait {
		return target, "", nil
	}

	select {
	case res := <-d.doneCh:
		if ctx.Err() == nil {
			return res.task, res.reply, res.err
		}
		m.mu.Lock()
		d.doneCh <- res // settled as the wait ended: sort out below who still hears it
		m.mu.Unlock()
	case <-ctx.Done():
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	select {
	case res := <-d.doneCh:
		if !errors.Is(ctx.Err(), context.Canceled) || fromTaskID == "" {
			return res.task, res.reply, res.err
		}
		// The caller hung up (e.g. its shell tool timed out), so nobody reads this return.
		body := res.reply
		if res.err != nil {
			body = res.err.Error()
		}
		if body == "" {
			body = finished.report("", target.ID)
		}
		m.postReplyLocked(res.task, fromTaskID, body)
	default:
		d.promoted = true
		m.queueInflightSync()
	}
	return target, "", ctx.Err()
}

// answersRequest reports whether taskID is working on a request from requesterID. With mark
// set it also records that taskID has messaged them back itself.
func (m *Manager) answersRequest(taskID, requesterID string, mark bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	mt, ok := m.tasks[taskID]
	if !ok {
		return false
	}
	requesterID = m.replyDestinationLocked(requesterID)
	answers := false
	for _, d := range slices.Concat(mt.activeDeliveries, mt.deferredDeliveries) {
		if d.fromTaskID == requesterID && d.mode != core.AgentMsgReply {
			answers = true
			d.replied = d.replied || mark
		}
	}
	return answers
}

// replyDestinationLocked follows a rollover only when the old HQ has gone away.
func (m *Manager) replyDestinationLocked(id string) string {
	var seen []string
	for next := id; next != "" && !slices.Contains(seen, next); {
		if m.tasks[next] != nil {
			return next
		}
		seen = append(seen, next)
		next = m.Setting(hqReplySuccessorPrefix + next)
	}
	return id
}

func (m *Manager) migratePendingRepliesLocked(oldRootID, newRootID string) {
	for _, d := range m.deliveries {
		if d.mode != core.AgentMsgReply && d.fromTaskID == oldRootID {
			d.fromTaskID = newRootID
		}
		if d.mode == core.AgentMsgReply && d.outbox && d.to == oldRootID {
			d.to = newRootID
			d.begun = false // any previous timeline entry belongs to the old root
		}
	}
}

// HoldHQReplies keeps replies in the outbox while ClearFresh prepares the replacement.
// The outbox lock ensures any dispatch to the old root has finished before it is inspected.
func (m *Manager) HoldHQReplies(rootID string) func() {
	m.outboxMu.Lock()
	m.mu.Lock()
	if m.heldHQReplies == nil {
		m.heldHQReplies = make(map[string]int)
	}
	m.heldHQReplies[rootID]++
	m.mu.Unlock()
	m.outboxMu.Unlock()
	return func() {
		m.mu.Lock()
		if m.heldHQReplies[rootID]--; m.heldHQReplies[rootID] == 0 {
			delete(m.heldHQReplies, rootID)
		}
		m.mu.Unlock()
		go m.flushOutbox()
	}
}

// openDeliveryLocked notes that d is on its way to taskID as text.
func (m *Manager) openDeliveryLocked(d *agentDelivery, taskID, text string) {
	if d == nil || d.resolved {
		return
	}
	d.to, d.text = taskID, text
	if d.fromTaskID == "" {
		return // a human waiting on a terminal: nothing to tell them once that is gone
	}
	if m.deliveries == nil {
		m.deliveries = make(map[uint64]*agentDelivery)
	}
	m.deliveries[d.id] = d
	m.queueInflightSync()
}

// closeDeliveryLocked forgets a delivery that is settled.
func (m *Manager) closeDeliveryLocked(d *agentDelivery) {
	d.resolved, d.outbox = true, false
	if _, ok := m.deliveries[d.id]; ok {
		delete(m.deliveries, d.id)
		m.queueInflightSync()
	}
}

func (m *Manager) beginDeliveryLocked(mt *managedTask, d *agentDelivery) {
	if mt == nil || d == nil || d.resolved {
		return
	}
	d.startIdx, d.since = len(mt.timeline), time.Now()
	d.begun, d.handed, d.outbox = true, false, false
	mt.activeDeliveries = append(mt.activeDeliveries, d)
}

// dispatchingDeliveryLocked finds the delivery a prompt being handed to the harness carries
// (the prompt may have a handoff in front of it).
func dispatchingDeliveryLocked(mt *managedTask, prompt string) (int, *agentDelivery) {
	for i, d := range mt.activeDeliveries {
		if !d.handed && d.text != "" && strings.HasSuffix(prompt, d.text) {
			return i, d
		}
	}
	return -1, nil
}

// promptTaken records that the harness accepted prompt.
func (m *Manager) promptTaken(taskID, runID, prompt string, token dispatchToken) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mt, ok := m.tasks[taskID]
	if !ok || !token.current(mt, runID) {
		return
	}
	if h := token.handoff; h != "" && strings.HasPrefix(mt.pendingHandoff, h) {
		mt.pendingHandoff = strings.TrimPrefix(mt.pendingHandoff, h)
		mt.task.PendingHandoff = mt.pendingHandoff
		mt.dispatchHandoff = ""
		task := mt.task
		m.enqueuePersist(func() { m.saveLatestTask(task) })
	}
	if i, d := dispatchingDeliveryLocked(mt, prompt); d != nil {
		d.handed = true
		if d.mode == core.AgentMsgReply { // it arrived, which is all a reply is for
			mt.activeDeliveries = slices.Delete(mt.activeDeliveries, i, i+1)
			m.closeDeliveryLocked(d)
		}
		m.queueInflightSync()
	}
}

// turnItemsLocked is what was added to mt's timeline since d's turn started.
func turnItemsLocked(mt *managedTask, d *agentDelivery) []TimelineItem {
	if !d.begun {
		return nil
	}
	// The timeline may have been trimmed or rebuilt meanwhile, or be from after a restart:
	// then the position is off, and the time decides.
	i := d.startIdx
	if i < 0 || i > len(mt.timeline) || (i > 0 && mt.timeline[i-1].Timestamp.After(d.since)) {
		i = 0
		for i < len(mt.timeline) && !mt.timeline[i].Timestamp.After(d.since) {
			i++
		}
	}
	return mt.timeline[i:]
}

// turnReplyLocked is what mt wrote since d's turn started.
func turnReplyLocked(mt *managedTask, d *agentDelivery) string {
	var parts []string
	for _, item := range turnItemsLocked(mt, d) {
		if strings.TrimSpace(item.Text) == "" {
			continue
		}
		switch item.Kind {
		case "assistant":
			parts = append(parts, item.Text)
		case "error":
			parts = append(parts, "Error: "+item.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

// settleTurnDoneLocked settles the running turn's deliveries when the turn ended by itself.
// While background work goes on they wait for it, so Claude's background turns answer with
// their final result.
func (m *Manager) settleTurnDoneLocked(mt *managedTask, end deliveryEnd) {
	if end.kind == endFinished && hasBackgroundWorkLocked(mt) {
		m.superviseTurnEndedLocked(mt, end)
		mt.deferredDeliveries = append(mt.deferredDeliveries, mt.activeDeliveries...)
		mt.activeDeliveries = nil
		return
	}
	if end == stoppedForQueue && hasBackgroundWorkLocked(mt) {
		m.superviseTurnEndedLocked(mt, end)
		ds := mt.activeDeliveries // the background work, and whoever waits for it, goes on
		mt.activeDeliveries = nil
		m.settleLocked(mt, ds, end)
		return
	}
	m.settleTurnLocked(mt, end)
}

// settleTurnLocked settles every delivery mt was working on. Whatever drops a session's
// harness mid-turn must call it: a delivery left behind would be answered with whatever the
// session does next.
func (m *Manager) settleTurnLocked(mt *managedTask, end deliveryEnd) {
	ds := slices.Concat(mt.deferredDeliveries, mt.activeDeliveries)
	mt.deferredDeliveries, mt.activeDeliveries = nil, nil
	mt.deliveriesQuietSince = time.Time{}
	m.superviseTurnEndedLocked(mt, end)
	m.settleLocked(mt, ds, end)
}

// settleQueuedLocked settles the deliveries of prompts still queued on mt.
func (m *Manager) settleQueuedLocked(mt *managedTask, end deliveryEnd) {
	var ds []*agentDelivery
	for i := range mt.queuedPrompts {
		if d := mt.queuedPrompts[i].delivery; d != nil {
			ds = append(ds, d)
			mt.queuedPrompts[i].delivery = nil
		}
	}
	m.settleLocked(mt, ds, end)
}

// settleLocked is the only way a request ends: it tells each sender, once, how it went. A
// sender still waiting gets it as the answer; any other gets a message, unless it finished
// and the target already messaged them back. Replies never produce another message.
func (m *Manager) settleLocked(mt *managedTask, ds []*agentDelivery, end deliveryEnd) {
	told := make(map[string]bool) // one message per sender: the first covers the whole turn
	for _, d := range ds {
		if d == nil || d.resolved {
			continue
		}
		waiting := d.waiting()
		m.closeDeliveryLocked(d)
		if d.onEnd != nil {
			d.onEnd(turnItemsLocked(mt, d), end)
			continue
		}
		if d.mode == core.AgentMsgReply {
			continue
		}
		wrote := turnReplyLocked(mt, d)
		if waiting {
			res := agentTurnResult{task: mt.task, reply: wrote}
			switch end.kind {
			case endFailed:
				res.reply = end.report(wrote, mt.task.ID)
			case endStopped:
				res.reply, res.err = "", errors.New(truncateAutoReply(end.report(wrote, mt.task.ID), mt.task.ID))
			}
			select {
			case d.doneCh <- res:
			default:
			}
			continue
		}
		if (end.kind == endFinished && d.replied) || told[d.fromTaskID] {
			continue
		}
		told[d.fromTaskID] = true
		m.postReplyLocked(mt.task, d.fromTaskID, end.report(wrote, mt.task.ID))
	}
}

// settleTask is settleTurnLocked for a caller that doesn't hold m.mu.
func (m *Manager) settleTask(taskID string, end deliveryEnd) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mt, ok := m.tasks[taskID]; ok {
		mt.fallingBack = false
		m.settleTurnLocked(mt, end)
	}
}

// postReplyLocked puts a message from dxh on worker's behalf in the outbox for toTaskID.
func (m *Manager) postReplyLocked(worker core.Task, toTaskID, body string) {
	toTaskID = m.replyDestinationLocked(toTaskID)
	if toTaskID == "" || toTaskID == worker.ID || m.tasks[toTaskID] == nil {
		return
	}
	d := &agentDelivery{
		id:         m.deliverySeq.Add(1),
		fromTaskID: worker.ID,
		fromName:   worker.Name,
		mode:       core.AgentMsgReply,
		outbox:     true,
	}
	m.openDeliveryLocked(d, toTaskID, core.FormatAgentMessageWithOptions(core.AgentMessageOptions{
		FromName: worker.Name,
		FromID:   worker.ID,
		Body:     truncateAutoReply(body, worker.ID),
		Mode:     core.AgentMsgReply,
	}))
	go m.flushOutbox()
}

// flushOutbox sends what is in the outbox, oldest first. What can't go now stays for the next
// tick of the watchdog: a session open in its own CLI, or one about to be picked back up.
func (m *Manager) flushOutbox() {
	defer core.CrashOnPanic("manager.flushOutbox")
	m.outboxMu.Lock()
	defer m.outboxMu.Unlock()

	m.mu.Lock()
	ready := m.outboxLocked()
	m.mu.Unlock()
	for _, d := range ready {
		m.mu.Lock()
		mt := m.tasks[d.to]
		if !d.outbox || m.shuttingDown || m.drain == DrainLeaving || m.awaitsPickupLocked(d.to) ||
			(d.mode == core.AgentMsgReply && m.heldHQReplies[d.to] > 0) {
			m.mu.Unlock()
			continue
		}
		if mt != nil && mt.queuePaused && len(mt.queuedPrompts) > 0 && mt.task.State != core.StateRunning {
			// The user stopped this session with prompts waiting: join them, don't restart it.
			d.outbox = false
			mt.queuedPrompts = append(mt.queuedPrompts, queuedPrompt{id: newID("q"), text: d.text, shown: d.begun, delivery: d})
			m.mu.Unlock()
			m.notify(d.to, "event")
			continue
		}
		m.mu.Unlock()
		err := m.sendPromptCoreWithDelivery(d.to, d.text, nil, false, d.begun, d)
		if err != nil {
			m.mu.Lock()
			if d.blocked = errors.Is(err, ErrExternalSessionActive); !d.blocked {
				m.closeDeliveryLocked(d)
			}
			m.mu.Unlock()
		}
	}
}

func (m *Manager) outboxLocked() []*agentDelivery {
	var out []*agentDelivery
	for _, d := range m.deliveries {
		if d.outbox {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b *agentDelivery) int { return cmp.Compare(a.id, b.id) })
	return out
}

// tendDeliveries runs on the watchdog's tick. It retries the outbox, sends replies that
// waited for background work, tells senders whose request is stuck on the user, and settles
// any delivery whose turn is gone without having said so.
func (m *Manager) tendDeliveries(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shuttingDown {
		return
	}
	if len(m.outboxLocked()) > 0 {
		go m.flushOutbox()
	}
	for id, mt := range m.tasks {
		if len(mt.activeDeliveries) == 0 && len(mt.deferredDeliveries) == 0 {
			continue
		}
		idle := mt.task.State != core.StateRunning && !mt.launching && !mt.dispatchingQueued && !mt.fallingBack && mt.pendingInput == nil
		if !idle || hasBackgroundWorkLocked(mt) {
			mt.deliveriesQuietSince = time.Time{}
			continue
		}
		if mt.deliveriesQuietSince.IsZero() {
			mt.deliveriesQuietSince = now
		}
		if now.Sub(mt.deliveriesQuietSince) < bgReplyGrace {
			continue
		}
		w, stopped := m.interrupted[id]
		switch {
		case len(mt.activeDeliveries) == 0:
			m.settleTurnLocked(mt, finished)
		case mt.liveAdapter != nil, stopped && !w.AutoResume, m.awaitsPickupLocked(id):
			// Its turn is still to end, or to be picked back up (by the user's /reload).
		case stopped:
			m.settleTurnLocked(mt, stoppedRestart)
		default:
			m.settleTurnLocked(mt, stoppedExited)
		}
	}
	for _, d := range m.deliveries {
		m.tellStuckLocked(d, now)
	}
}

// tellStuckLocked tells a request's sender, once, that it is waiting on the user.
func (m *Manager) tellStuckLocked(d *agentDelivery, now time.Time) {
	mt := m.tasks[d.to]
	if mt == nil || d.mode == core.AgentMsgReply || d.notified || d.outbox {
		return
	}
	why := ""
	switch {
	case mt.pendingInput != nil:
		why = "it is waiting for the user to answer (" + pendingAttentionNote(mt.pendingInput) + ")"
	case !d.begun && mt.queuePaused:
		why = "your message is in this session's queue, which the user has to resume"
	default:
		d.stuckSince = time.Time{}
		return
	}
	if d.stuckSince.IsZero() {
		d.stuckSince = now
	}
	if now.Sub(d.stuckSince) < needsUserGrace {
		return
	}
	d.notified = true
	body := "(dxh) Not finished yet: " + why + ". You will get the result when it ends, so don't send this again."
	if d.waiting() {
		select {
		case d.doneCh <- agentTurnResult{task: mt.task, reply: body}:
		default:
		}
		d.promoted = true
		m.queueInflightSync()
		return
	}
	m.postReplyLocked(mt.task, d.fromTaskID, body)
}

func truncateAutoReply(text, fromTaskID string) string {
	if len(text) <= maxAutoReplyBytes {
		return text
	}
	cut := maxAutoReplyBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return strings.TrimRight(text[:cut], " \t\r\n") +
		fmt.Sprintf("\n\n… (truncated; run `dxh read %s` for full output)", fromTaskID)
}
