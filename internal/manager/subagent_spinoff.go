package manager

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

const (
	sideContextMaxTurns       = 6
	sideContextMaxUserRunes   = 360
	sideContextMaxAsstRunes   = 520
	sideContextMaxTotalRunes  = 2600
	sideTimelineMaxResult     = 8000
	sideHandoffMaxPromptRunes = 240
	sideHandoffMaxResultRunes = 900
	sideHandoffMaxTotalRunes  = 4500
)

// ParseSubagentCommand checks whether raw is a `/sub ...` or `/side ...` command.
// When ok is true, harness is an optional explicit harness override (agy|codex|claude)
// or defaultHarness when omitted, and prompt is the remaining task text.
func ParseSubagentCommand(raw string, defaultHarness core.Harness) (harness core.Harness, prompt string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	cmd, rest, _ := strings.Cut(trimmed[1:], " ")
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "sub", "side":
	default:
		return "", "", false
	}
	harness, prompt = ParseSubagentArgs(rest, defaultHarness)
	return harness, prompt, true
}

// ParseSubagentArgs parses `[agy|codex|claude] <prompt>` for `/sub` / `/side`.
func ParseSubagentArgs(raw string, defaultHarness core.Harness) (harness core.Harness, prompt string) {
	rest := strings.TrimSpace(raw)
	harness = defaultHarness
	if rest == "" {
		return harness, ""
	}
	first, after, hasAfter := strings.Cut(rest, " ")
	if hasAfter {
		if h, ok := core.ParseHarness(first); ok && strings.TrimSpace(after) != "" {
			return h, strings.TrimSpace(after)
		}
	}
	return harness, rest
}

// BuildSubagentName produces a concise, readable name for a spun-off side sub-agent.
func BuildSubagentName(prompt string, attachments []core.Attachment) string {
	clean := core.OneLine(prompt, 42)
	if clean != "" {
		return clean
	}
	switch len(attachments) {
	case 1:
		return "side task [1 image]"
	case 0:
		return "side task"
	default:
		return fmt.Sprintf("side task [%d images]", len(attachments))
	}
}

func truncateRunesEllipsis(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	rs := []rune(s)
	if maxRunes <= 1 {
		return string(rs[:maxRunes])
	}
	return strings.TrimSpace(string(rs[:maxRunes-1])) + "…"
}

// buildSideSubagentContext creates a compact, bounded background brief from the parent's
// recent conversation so the side sub-agent understands references like "that file" or
// "check if mobile handles it too" without interrupting or coupling to the parent turn.
func buildSideSubagentContext(parentName string, parentHarness core.Harness, cwd string, timeline []TimelineItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Side sub-agent spawned from parent session %q (%s, cwd: %s).\n", parentName, parentHarness, cwd)
	b.WriteString("The recent parent conversation below is background context only — do NOT hijack or continue the parent's main task; focus strictly on the new side request.")

	type excerpt struct {
		role string
		text string
	}
	var recent []excerpt
	for i := len(timeline) - 1; i >= 0 && len(recent) < sideContextMaxTurns; i-- {
		it := timeline[i]
		switch it.Kind {
		case "user":
			txt := strings.TrimSpace(discover.CleanUserPrompt(it.Text))
			if txt == "" {
				continue
			}
			recent = append(recent, excerpt{
				role: "User",
				text: truncateRunesEllipsis(txt, sideContextMaxUserRunes),
			})
		case "assistant":
			txt := strings.TrimSpace(it.Text)
			if txt == "" {
				continue
			}
			recent = append(recent, excerpt{
				role: "Assistant",
				text: truncateRunesEllipsis(txt, sideContextMaxAsstRunes),
			})
		}
	}
	if len(recent) == 0 {
		return b.String()
	}
	// Reverse to chronological order, keeping the newest entries within the rune budget.
	var lines []string
	total := utf8.RuneCountInString(b.String())
	for i := 0; i < len(recent); i++ {
		line := fmt.Sprintf("- %s: %s", recent[i].role, strings.ReplaceAll(recent[i].text, "\n", " "))
		cost := utf8.RuneCountInString(line) + 1
		if total+cost > sideContextMaxTotalRunes && len(lines) > 0 {
			break
		}
		lines = append(lines, line)
		total += cost
	}
	if len(lines) == 0 {
		return b.String()
	}
	b.WriteString("\n\nRecent parent context:\n")
	for i := len(lines) - 1; i >= 0; i-- {
		b.WriteString(lines[i])
		if i > 0 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// SpawnSideSubagent creates a child sub-agent linked to parentTaskID, passes a lightweight
// summary of the parent's recent context on the wire (keeping the child's displayed prompt
// clean), records an inline side block on the parent timeline, and immediately dispatches
// prompt (+ optional attachments) in parallel without touching, interrupting, or distracting
// the parent session's active turn.
func (m *Manager) SpawnSideSubagent(parentTaskID string, harness core.Harness, prompt string, attachments []core.Attachment) (core.Task, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" && len(attachments) == 0 {
		return core.Task{}, errors.New("prompt or image is required for a side sub-agent")
	}

	m.mu.RLock()
	parent, ok := m.tasks[parentTaskID]
	if !ok {
		m.mu.RUnlock()
		return core.Task{}, fmt.Errorf("parent task %q not found", parentTaskID)
	}
	parentName := parent.task.Name
	parentHarness := parent.task.ActiveHarness
	cwd := parent.task.Cwd
	if harness == "" {
		harness = parent.task.ActiveHarness
	}
	// Copy only the recent tail needed for background context.
	tailStart := 0
	if len(parent.timeline) > 32 {
		tailStart = len(parent.timeline) - 32
	}
	recentTimeline := append([]TimelineItem(nil), parent.timeline[tailStart:]...)
	m.mu.RUnlock()

	name := BuildSubagentName(prompt, attachments)
	child, err := m.SpawnSession(SpawnRequest{
		CallerTaskID: parentTaskID,
		ParentTaskID: parentTaskID,
		Name:         name,
		Harness:      harness,
		Cwd:          cwd,
	})
	if err != nil {
		return core.Task{}, err
	}

	parentCtx := buildSideSubagentContext(parentName, parentHarness, cwd, recentTimeline)
	displayPrompt := formatUserDisplayText(prompt, attachments)
	now := time.Now()
	initUpd := core.SideSubagentUpdate{
		ChildTaskID: child.ID,
		Name:        child.Name,
		Harness:     child.ActiveHarness,
		Prompt:      displayPrompt,
		Status:      "running",
	}

	// Arm parent context on the child AND record the running inline side block on the parent
	// BEFORE dispatching SendPrompt so even an instantaneous child reply finds the block.
	var parentEv *core.Event
	var childTaskToSave *core.Task
	m.mu.Lock()
	if childMT, ok := m.tasks[child.ID]; ok && parentCtx != "" {
		childMT.pendingHandoff = parentCtx
		childMT.task.PendingHandoff = parentCtx
		tc := childMT.task
		childTaskToSave = &tc
	}
	if parentMT, ok := m.tasks[parentTaskID]; ok {
		parentMT.upsertSideSubagent(initUpd, now)
		updCopy := initUpd
		ev := core.Event{
			TaskID:       parentTaskID,
			RunID:        parentMT.task.ActiveRunID,
			Harness:      child.ActiveHarness,
			Type:         core.EventSideSubagent,
			SideSubagent: &updCopy,
			Timestamp:    now,
		}
		parentEv = &ev
	}
	m.mu.Unlock()

	if childTaskToSave != nil || parentEv != nil {
		var evCopy *core.Event
		if parentEv != nil {
			red := redactEventForPersistence(*parentEv)
			evCopy = &red
		}
		m.enqueuePersist(func() {
			if childTaskToSave != nil {
				m.saveLatestTask(*childTaskToSave)
			}
			if evCopy != nil {
				_, _ = m.store.AppendEvent(*evCopy)
			}
		})
	}
	m.notify(parentTaskID, "event")

	if len(attachments) > 0 {
		err = m.SendPromptWithAttachments(child.ID, prompt, attachments)
	} else {
		err = m.SendPrompt(child.ID, prompt)
	}
	if err != nil {
		m.mu.Lock()
		var commit *sideParentCommit
		if childMT, ok := m.tasks[child.ID]; ok {
			commit = m.completeSideSubagentLocked(childMT, "error", err.Error(), time.Now())
		}
		m.mu.Unlock()
		m.flushSideParentCommit(commit)
		return child, err
	}

	return child, nil
}

// upsertSideSubagent inserts or updates an inline Kind=="side" block on mt.timeline without
// touching mt.streamTextIdx or mt.streamThinkIdx so an active parent stream stays seamless.
func (mt *managedTask) upsertSideSubagent(upd core.SideSubagentUpdate, ts time.Time) {
	if upd.ChildTaskID == "" {
		return
	}
	for i := len(mt.timeline) - 1; i >= 0; i-- {
		it := &mt.timeline[i]
		if it.Kind == "side" && it.Side != nil && it.Side.ChildTaskID == upd.ChildTaskID {
			merged := *it.Side
			if upd.Name != "" {
				merged.Name = upd.Name
			}
			if upd.Harness != "" {
				merged.Harness = upd.Harness
			}
			if upd.Prompt != "" {
				merged.Prompt = upd.Prompt
			}
			if upd.Status != "" {
				merged.Status = upd.Status
			}
			if upd.Result != "" || upd.Status == "running" {
				merged.Result = upd.Result
			}
			it.Side = &merged
			it.Harness = merged.Harness
			it.Text = merged.Prompt
			mt.bumpTimelineLocked()
			return
		}
	}
	cp := upd
	mt.appendTimelineLocked(TimelineItem{
		Kind:      "side",
		Harness:   cp.Harness,
		Text:      cp.Prompt,
		Side:      &cp,
		Timestamp: ts,
	})
}

func (mt *managedTask) findSideSubagent(childTaskID string) *core.SideSubagentUpdate {
	for i := len(mt.timeline) - 1; i >= 0; i-- {
		if mt.timeline[i].Kind == "side" && mt.timeline[i].Side != nil && mt.timeline[i].Side.ChildTaskID == childTaskID {
			return mt.timeline[i].Side
		}
	}
	return nil
}

// extractLatestTurnReply returns the assistant text from the child's latest turn (after its
// most recent user message), joining segments if tool calls interleaved the reply.
func extractLatestTurnReply(timeline []TimelineItem) string {
	lastUser := -1
	for i := len(timeline) - 1; i >= 0; i-- {
		if timeline[i].Kind == "user" {
			lastUser = i
			break
		}
	}
	var parts []string
	for i := lastUser + 1; i < len(timeline); i++ {
		if timeline[i].Kind == "assistant" {
			if txt := strings.TrimSpace(timeline[i].Text); txt != "" {
				parts = append(parts, txt)
			}
		}
	}
	if len(parts) == 0 {
		// Fall back to the last error message in that turn if no assistant prose was produced.
		for i := len(timeline) - 1; i > lastUser; i-- {
			if timeline[i].Kind == "error" {
				if txt := strings.TrimSpace(timeline[i].Text); txt != "" {
					return txt
				}
			}
		}
		return ""
	}
	return strings.Join(parts, "\n\n")
}

type sideParentCommit struct {
	parentID   string
	event      core.Event
	parentTask *core.Task
}

func (m *Manager) flushSideParentCommit(c *sideParentCommit) {
	if c == nil || c.parentID == "" {
		return
	}
	evCopy := redactEventForPersistence(c.event)
	var taskCopy *core.Task
	if c.parentTask != nil {
		tc := *c.parentTask
		taskCopy = &tc
	}
	m.enqueuePersist(func() {
		if taskCopy != nil {
			m.saveLatestTask(*taskCopy)
		}
		_, _ = m.store.AppendEvent(evCopy)
	})
	m.notify(c.parentID, "event")
}

// completeSideSubagentLocked updates the parent's inline side block in-place and quietly
// appends a bounded summary to parent.pendingHandoff so the parent LLM learns the outcome
// on the user's NEXT message — without waking or interrupting the parent's active turn.
// Caller must hold m.mu.
func (m *Manager) completeSideSubagentLocked(childMT *managedTask, status string, resultOverride string, ts time.Time) *sideParentCommit {
	if childMT == nil || childMT.task.ParentTaskID == "" {
		return nil
	}
	parentMT, ok := m.tasks[childMT.task.ParentTaskID]
	if !ok {
		return nil
	}
	existing := parentMT.findSideSubagent(childMT.task.ID)
	if existing == nil {
		// Only report back for child sessions that were spawned as inline side blocks (/sub or Ctrl+G).
		return nil
	}

	result := strings.TrimSpace(resultOverride)
	if result == "" {
		result = extractLatestTurnReply(childMT.timeline)
	}
	result = truncateRunesEllipsis(result, sideTimelineMaxResult)

	if ts.IsZero() {
		ts = time.Now()
	}
	upd := core.SideSubagentUpdate{
		ChildTaskID: childMT.task.ID,
		Name:        childMT.task.Name,
		Harness:     childMT.task.ActiveHarness,
		Prompt:      existing.Prompt,
		Status:      status,
		Result:      result,
	}
	parentMT.upsertSideSubagent(upd, ts)

	var parentTaskToSave *core.Task
	if (status == "done" || status == "error") && result != "" {
		note := formatSideHandoffNote(upd)
		parentMT.pendingHandoff = appendBoundedSideHandoff(parentMT.pendingHandoff, childMT.task.ID, note)
		parentMT.task.PendingHandoff = parentMT.pendingHandoff
		tc := parentMT.task
		parentTaskToSave = &tc
	}

	updCopy := upd
	return &sideParentCommit{
		parentID: parentMT.task.ID,
		event: core.Event{
			TaskID:       parentMT.task.ID,
			RunID:        parentMT.task.ActiveRunID,
			Harness:      upd.Harness,
			Type:         core.EventSideSubagent,
			SideSubagent: &updCopy,
			Timestamp:    ts,
		},
		parentTask: parentTaskToSave,
	}
}

func formatSideHandoffNote(upd core.SideSubagentUpdate) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Side sub-agent %s: %q (%s, id:%s)]\n", upd.Status, upd.Name, upd.Harness, upd.ChildTaskID)
	if p := core.OneLine(upd.Prompt, sideHandoffMaxPromptRunes); p != "" {
		fmt.Fprintf(&b, "User asked: %s\n", p)
	}
	fmt.Fprintf(&b, "Result:\n%s", truncateRunesEllipsis(upd.Result, sideHandoffMaxResultRunes))
	return b.String()
}

// appendBoundedSideHandoff appends (or replaces an existing entry for childID) into handoff
// while keeping total length within sideHandoffMaxTotalRunes.
func appendBoundedSideHandoff(existing, childID, note string) string {
	existing = strings.TrimSpace(existing)
	if existing == "" {
		return truncateRunesEllipsis(note, sideHandoffMaxTotalRunes)
	}
	// Replace any prior unconsumed note for the same child sub-agent (e.g. after a follow-up turn).
	marker := fmt.Sprintf(", id:%s)]", childID)
	blocks := strings.Split(existing, "\n\n[Side sub-agent ")
	var kept []string
	for i, blk := range blocks {
		full := blk
		if i > 0 {
			full = "[Side sub-agent " + blk
		}
		if strings.Contains(full, marker) && strings.HasPrefix(full, "[Side sub-agent ") {
			continue
		}
		if strings.TrimSpace(full) != "" {
			kept = append(kept, strings.TrimSpace(full))
		}
	}
	kept = append(kept, note)
	joined := strings.Join(kept, "\n\n")
	if utf8.RuneCountInString(joined) <= sideHandoffMaxTotalRunes {
		return joined
	}
	// Drop oldest side-subagent blocks first so any non-side handoff prefix and newest side notes survive.
	for len(kept) > 1 && utf8.RuneCountInString(strings.Join(kept, "\n\n")) > sideHandoffMaxTotalRunes {
		dropIdx := -1
		for i := 0; i < len(kept)-1; i++ {
			if strings.HasPrefix(kept[i], "[Side sub-agent ") {
				dropIdx = i
				break
			}
		}
		if dropIdx < 0 {
			break
		}
		kept = append(kept[:dropIdx], kept[dropIdx+1:]...)
	}
	return truncateRunesEllipsis(strings.Join(kept, "\n\n"), sideHandoffMaxTotalRunes)
}

var ErrQueueChanged = errors.New("queue changed in another window, check the queue and try again")

// MoveQueuedPromptToSubagent keeps the prompt in the queue until the child accepts it.
// The reservation follows the item through concurrent appends, prepends and dispatches.
// Never hold the manager lock across a launch.
func (m *Manager) MoveQueuedPromptToSubagent(taskID, promptID string) (child core.Task, err error) {
	m.mu.Lock()
	mt := m.tasks[taskID]
	if mt == nil || promptID == "" || len(mt.queuedPrompts) == 0 {
		m.mu.Unlock()
		return core.Task{}, ErrQueueChanged
	}
	i := len(mt.queuedPrompts) - 1
	q := mt.queuedPrompts[i]
	if q.id != promptID || q.moving || (i == 0 && mt.interruptingForQueue) {
		m.mu.Unlock()
		return core.Task{}, ErrQueueChanged
	}
	if m.drain != "" {
		m.mu.Unlock()
		return core.Task{}, ErrDraining
	}
	if q.delivery != nil {
		m.mu.Unlock()
		return core.Task{}, errors.New("an agent message must stay in the session handling its reply")
	}
	mt.queuedPrompts[i].moving = true
	harness := mt.task.ActiveHarness
	m.mu.Unlock()
	accepted := false
	defer func() {
		m.mu.Lock()
		if m.tasks[taskID] != mt {
			m.mu.Unlock()
			return
		}
		for i, item := range mt.queuedPrompts {
			if item.id == promptID {
				if accepted {
					m.removeQueuedLocked(mt, i, "queued prompt moved to side sub-agent")
				} else {
					mt.queuedPrompts[i].moving = false
				}
				break
			}
		}
		// The parent may have finished while the head was reserved.
		next, ready := mt.claimIdlePrompt(time.Now())
		m.mu.Unlock()
		m.notify(taskID, "event")
		if ready {
			go m.sendPromptCoreWithDelivery(taskID, next.text, next.attachments, true, next.shown, next.delivery)
		}
	}()
	prompt := q.text
	if h, p, isSub := ParseSubagentCommand(prompt, harness); isSub && (p != "" || len(q.attachments) > 0) {
		harness, prompt = h, p
	}
	child, err = m.SpawnSideSubagent(taskID, harness, prompt, q.attachments)
	accepted = err == nil
	return child, err
}
