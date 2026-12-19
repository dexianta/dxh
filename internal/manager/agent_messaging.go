package manager

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/core"
)

const maxAutoReplyBytes = 16 * 1024

// bgReplyGrace is how long dxh waits after background work clears on an idle task
// before finalizing deferred agent deliveries (giving harnesses like Claude time to
// start a follow-up completion turn). Overridden in tests for speed.
var bgReplyGrace = 1500 * time.Millisecond

type agentTurnResult struct {
	task  core.Task
	reply string
	err   error
}

type agentDelivery struct {
	id         uint64
	fromTaskID string
	fromName   string
	mode       core.AgentMessageMode
	doneCh     chan agentTurnResult
	startIdx   int
	replied    bool // target explicitly called SendAgentMessage back to fromTaskID during this turn
	promoted   bool // sync caller timed out / cancelled ctx before completion -> promote to async auto-reply
	resolved   bool
}

type autoReplyJob struct {
	fromTaskID string
	fromName   string
	toTaskID   string
	reply      string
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
func (m *Manager) SendAgentMessageWithSender(ctx context.Context, fromTaskID, fromLabel, targetRef, message string, wait bool) (targetTask core.Task, reply string, err error) {
	target, err := m.ResolveTask(targetRef)
	if err != nil {
		return core.Task{}, "", err
	}

	fromTaskID = strings.TrimSpace(fromTaskID)
	fromLabel = strings.TrimSpace(fromLabel)

	// If the caller is itself currently servicing a request from target.ID, mark those
	// deliveries as explicitly replied so dxh won't send a duplicate auto-reply when the
	// caller's turn ends. For async replies back to the requester, also mark this delivery
	// as AgentMsgReply so the requester summarizing for the user won't bounce back to us.
	repliedToRequest := false
	if fromTaskID != "" && fromTaskID != target.ID {
		repliedToRequest = m.markDeliveriesReplied(fromTaskID, target.ID)
	}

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

	if err := m.sendPromptCoreWithDelivery(target.ID, formatted, nil, false, false, d); err != nil {
		return target, "", err
	}
	if !wait {
		return target, "", nil
	}

	select {
	case res := <-d.doneCh:
		return res.task, res.reply, res.err
	case <-ctx.Done():
		if fromTaskID != "" && fromTaskID != target.ID {
			m.mu.Lock()
			if !d.resolved {
				d.promoted = true
			}
			m.mu.Unlock()
		}
		return target, "", ctx.Err()
	}
}

func (m *Manager) markDeliveriesReplied(taskID, recipientTaskID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	mt, ok := m.tasks[taskID]
	if !ok {
		return false
	}
	repliedToRequest := false
	for _, d := range mt.activeDeliveries {
		if d != nil && d.fromTaskID == recipientTaskID {
			d.replied = true
			if d.mode != core.AgentMsgReply {
				repliedToRequest = true
			}
		}
	}
	for _, d := range mt.deferredDeliveries {
		if d != nil && d.fromTaskID == recipientTaskID {
			d.replied = true
			if d.mode != core.AgentMsgReply {
				repliedToRequest = true
			}
		}
	}
	return repliedToRequest
}

func (m *Manager) beginDeliveryLocked(mt *managedTask, d *agentDelivery) {
	if mt == nil || d == nil || d.resolved {
		return
	}
	d.startIdx = len(mt.timeline)
	mt.activeDeliveries = append(mt.activeDeliveries, d)
}

func extractTurnReplyLocked(mt *managedTask, startIdx int) string {
	if mt == nil {
		return ""
	}
	if startIdx < 0 {
		startIdx = 0
	}
	if startIdx > len(mt.timeline) {
		startIdx = len(mt.timeline)
	}
	var parts []string
	for i := startIdx; i < len(mt.timeline); i++ {
		item := mt.timeline[i]
		if item.Kind == "assistant" && strings.TrimSpace(item.Text) != "" {
			parts = append(parts, item.Text)
		} else if item.Kind == "error" && strings.TrimSpace(item.Text) != "" {
			parts = append(parts, "Error: "+item.Text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

// resolveTurnDeliveriesLocked settles deliveries when a turn finishes in EventTurnDone.
// If background work is still running after a clean turn, active deliveries are deferred
// until background work finishes so Claude /background turns return their final answer.
// Returns any post-unlock auto-reply jobs to dispatch.
func (m *Manager) resolveTurnDeliveriesLocked(mt *managedTask, evError string, turnFailed, wasUserCancel, wasInterruptedForQueue bool) []autoReplyJob {
	if mt == nil || (len(mt.activeDeliveries) == 0 && len(mt.deferredDeliveries) == 0) {
		return nil
	}

	if !turnFailed && !wasUserCancel && !wasInterruptedForQueue && hasBackgroundWorkLocked(mt) {
		if len(mt.activeDeliveries) > 0 {
			mt.deferredDeliveries = append(mt.deferredDeliveries, mt.activeDeliveries...)
			mt.activeDeliveries = nil
		}
		return nil
	}

	var toResolve []*agentDelivery
	if !hasBackgroundWorkLocked(mt) || turnFailed || wasUserCancel {
		toResolve = append(toResolve, mt.deferredDeliveries...)
		mt.deferredDeliveries = nil
	}
	toResolve = append(toResolve, mt.activeDeliveries...)
	mt.activeDeliveries = nil

	var syncErr error
	if wasUserCancel {
		syncErr = errors.New("target turn cancelled")
	} else if wasInterruptedForQueue {
		syncErr = errors.New("target turn interrupted")
	}

	return m.finalizeDeliveriesLocked(mt, toResolve, evError, turnFailed, wasUserCancel || wasInterruptedForQueue, syncErr)
}

func (m *Manager) finalizeDeliveriesLocked(mt *managedTask, deliveries []*agentDelivery, evError string, turnFailed, suppressAutoReply bool, syncErr error) []autoReplyJob {
	var jobs []autoReplyJob
	for _, d := range deliveries {
		if d == nil || d.resolved {
			continue
		}
		d.resolved = true
		reply := extractTurnReplyLocked(mt, d.startIdx)
		if reply == "" && turnFailed && strings.TrimSpace(evError) != "" {
			reply = "Error: " + strings.TrimSpace(evError)
		}
		if d.doneCh != nil {
			select {
			case d.doneCh <- agentTurnResult{task: mt.task, reply: reply, err: syncErr}:
			default:
			}
		}
		shouldAutoReply := !suppressAutoReply &&
			d.fromTaskID != "" &&
			d.fromTaskID != mt.task.ID &&
			d.mode != core.AgentMsgReply &&
			!d.replied &&
			(d.mode == core.AgentMsgAsync || d.promoted) &&
			reply != ""
		if shouldAutoReply {
			jobs = append(jobs, autoReplyJob{
				fromTaskID: mt.task.ID,
				fromName:   mt.task.Name,
				toTaskID:   d.fromTaskID,
				reply:      reply,
			})
		}
	}
	return jobs
}

// failDeliveriesLocked unblocks any pending sync/queued deliveries when a task errors,
// exits, drops its queue, or is killed/closed.
func (m *Manager) failDeliveriesLocked(mt *managedTask, err error, includeQueued, sendErrorReply bool) []autoReplyJob {
	if mt == nil {
		return nil
	}
	var all []*agentDelivery
	all = append(all, mt.deferredDeliveries...)
	mt.deferredDeliveries = nil
	all = append(all, mt.activeDeliveries...)
	mt.activeDeliveries = nil
	if includeQueued {
		for i := range mt.queuedPrompts {
			if mt.queuedPrompts[i].delivery != nil {
				all = append(all, mt.queuedPrompts[i].delivery)
				mt.queuedPrompts[i].delivery = nil
			}
		}
	}
	if len(all) == 0 {
		return nil
	}
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	return m.finalizeDeliveriesLocked(mt, all, errMsg, sendErrorReply, !sendErrorReply, err)
}

func (m *Manager) scheduleDeferredDeliveryFlush(taskID string, ids []uint64) {
	if len(ids) == 0 {
		return
	}
	want := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		want[id] = struct{}{}
	}
	grace := bgReplyGrace
	go func() {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-m.stopWatch:
			return
		case <-timer.C:
		}
		var jobs []autoReplyJob
		m.mu.Lock()
		if m.shuttingDown {
			m.mu.Unlock()
			return
		}
		mt, ok := m.tasks[taskID]
		if !ok || mt.task.State == core.StateRunning || hasBackgroundWorkLocked(mt) || len(mt.deferredDeliveries) == 0 {
			m.mu.Unlock()
			return
		}
		var flush, keep []*agentDelivery
		for _, d := range mt.deferredDeliveries {
			if d == nil {
				continue
			}
			if _, match := want[d.id]; match {
				flush = append(flush, d)
			} else {
				keep = append(keep, d)
			}
		}
		mt.deferredDeliveries = keep
		jobs = m.finalizeDeliveriesLocked(mt, flush, "", false, false, nil)
		m.mu.Unlock()
		m.runAutoReplies(jobs)
	}()
}

func (m *Manager) runAutoReplies(jobs []autoReplyJob) {
	for _, job := range jobs {
		j := job
		go m.deliverAutoReply(j)
	}
}

func (m *Manager) deliverAutoReply(job autoReplyJob) {
	m.mu.RLock()
	if m.shuttingDown {
		m.mu.RUnlock()
		return
	}
	_, exists := m.tasks[job.toTaskID]
	m.mu.RUnlock()
	if !exists {
		return
	}

	body := truncateAutoReply(job.reply, job.fromTaskID)
	formatted := core.FormatAgentMessageWithOptions(core.AgentMessageOptions{
		FromName: job.fromName,
		FromID:   job.fromTaskID,
		Body:     body,
		Mode:     core.AgentMsgReply,
	})
	replyDelivery := &agentDelivery{
		id:         m.deliverySeq.Add(1),
		fromTaskID: job.fromTaskID,
		fromName:   job.fromName,
		mode:       core.AgentMsgReply,
	}
	_ = m.sendPromptCoreWithDelivery(job.toTaskID, formatted, nil, false, false, replyDelivery)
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
