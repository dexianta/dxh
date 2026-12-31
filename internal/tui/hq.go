package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

type hqSideTab uint8

const (
	hqTabTopics hqSideTab = iota
	hqTabNotes
	hqTabCron
	hqTabCount
)

type hqHitRow struct {
	yStart int
	yEnd   int
	key    string
}

type hqNodeKind uint8

const (
	hqNodeMain hqNodeKind = iota
	hqNodeTopic
	hqNodeAgent
	hqNodeSharedAgents
	hqNodeNative
	hqNodeOtherTopics
	hqNodeHistory
)

type hqSharedAgentRef struct {
	session *hqSessionItem
	number  int
}

type hqSideNode struct {
	kind       hqNodeKind
	key        string
	session    *hqSessionItem
	topic      *hqTopicItem
	topics     []*hqTopicItem     // all visible topics linked to this agent (primary first)
	shared     []hqSharedAgentRef // linked agents already displayed under an earlier topic
	number     int
	lastChild  bool
	doneTopics int
	native     *core.SubagentInfo
	otherCount int
}

type hqTopicState string

const (
	hqTopicWorking hqTopicState = "working"
	hqTopicUnread  hqTopicState = "unread"
)

type hqTopicItem struct {
	core.HQTopic
	state      hqTopicState
	agents     []*hqSessionItem
	blocked    int
	working    int
	unread     int
	summary    string
	elapsed    string
	ownedCount int
}

type hqSessionItem struct {
	snap       manager.TaskSnapshot
	isMain     bool
	title      string
	provider   core.Harness
	working    bool
	unread     bool
	needsReply bool
	attn       attention
	summary    string
	elapsed    string
}

func (it hqSessionItem) blocked() bool {
	return it.snap.Task.State == core.StateNeedsInput || it.snap.Task.State == core.StateError || it.needsReply
}

func (it hqSessionItem) canClear() bool {
	return !it.working && !it.blocked() && hq.CanClear(it.snap)
}

func (m *Model) threadRootID(taskID string) string {
	if m.mgr == nil || taskID == "" {
		return ""
	}
	return hq.ThreadRoot(taskID, m.mgr.SortedSnapshots(), nil)
}

func (m *Model) activeThreadRootID() string {
	return m.threadRootID(m.activeTaskID)
}

func (m *Model) inChildWorker() bool {
	root := m.activeThreadRootID()
	return root != "" && root != m.activeTaskID
}

func (m *Model) clearHQHitboxes() {
	m.hqSideX, m.hqSideEndX = 0, -1
	m.hqSideTopY, m.hqSideEndY = 0, -1
	m.hqSideRows, m.notesFloatRows = nil, nil
	m.tipX, m.tipEndX, m.tipTopY, m.tipEndY = 0, -1, 0, -1
	m.noteDelPopX, m.noteDelPopEndX, m.noteDelPopTopY, m.noteDelPopEndY = 0, -1, 0, -1
	m.noteDelYesY, m.noteDelNoY = -1, -1
	m.hqDetailRect = warpRect{x1: -1, y1: -1}
	m.hqTabY = -1
	m.hqBadgeX, m.hqBadgeEndX, m.hqBadgeY = 0, -1, -1
	m.chatBackLinkX, m.chatBackLinkEndX = 0, -1
}

func (m *Model) inHQSideRect(x, y int) bool {
	return m.hqSideEndX >= m.hqSideX && m.hqSideEndY >= m.hqSideTopY &&
		x >= m.hqSideX && x <= m.hqSideEndX && y >= m.hqSideTopY && y <= m.hqSideEndY
}

// hqItems returns Main followed by its visible workers, newest activity first.
func (m *Model) hqItems(rootID string) []hqSessionItem {
	if m.mgr == nil || rootID == "" {
		return nil
	}
	return m.threadItems(rootID, hq.ChildWorkers(rootID, m.mgr.SortedSnapshots(), nil))
}

func (m *Model) threadItems(rootID string, workers []manager.TaskSnapshot) []hqSessionItem {
	root, ok := m.mgr.SnapshotMeta(rootID)
	if !ok {
		return nil
	}
	if cutoff, ok := m.hqCleared[rootID]; ok && root.Task.State == core.StateIdle && !root.LastMessageAt.After(cutoff) {
		root.LastUser, root.LastAssistant, root.Summary = "", "", ""
	}
	metaFor, now := m.sessionMetaLookup(), m.currentNow()
	items := []hqSessionItem{m.hqSessionItem(root, true, metaFor, now)}
	for _, worker := range workers {
		it := m.hqSessionItem(worker, false, metaFor, now)
		if at, ok := m.hqCleared[worker.Task.ID]; ok && worker.Task.ID != m.activeTaskID && it.canClear() && !worker.LastMessageAt.After(at) {
			continue
		}
		items = append(items, it)
	}
	sort.Slice(items[1:], func(i, j int) bool {
		a, b := items[i+1].snap, items[j+1].snap
		if !a.LastMessageAt.Equal(b.LastMessageAt) {
			return a.LastMessageAt.After(b.LastMessageAt)
		}
		if !a.Task.CreatedAt.Equal(b.Task.CreatedAt) {
			return a.Task.CreatedAt.After(b.Task.CreatedAt)
		}
		return a.Task.ID < b.Task.ID
	})
	return items
}

func hqSessionKey(rootID, taskID string) string {
	if taskID == rootID {
		return "main:" + taskID
	}
	return "agent:" + taskID
}

type chatSidePanel struct {
	rootID              string
	items               []hqSessionItem
	native              []core.SubagentInfo
	notes               []core.ParkedItem
	cron                []core.CronJob // this project's scheduled jobs
	topics, otherTopics []hqTopicItem
	recentDoneAll       []hqTopicItem // recent done topics kept for sub-agent topic attribution
	doneTopics          int
}

func (p chatSidePanel) agentCount() int {
	return max(0, len(p.items)-1) + len(p.native)
}

func (p chatSidePanel) hasTopicsOrAgents() bool {
	return len(p.topics) > 0 || p.agentCount() > 0
}

func (p chatSidePanel) visible() bool {
	return p.hasTopicsOrAgents() || len(p.notes) > 0 || len(p.cron) > 0
}

func (p chatSidePanel) has(tab hqSideTab) bool {
	switch tab {
	case hqTabNotes:
		return len(p.notes) > 0
	case hqTabCron:
		return len(p.cron) > 0
	}
	return p.hasTopicsOrAgents()
}

func (m *Model) chatSidePanel(snap manager.TaskSnapshot) chatSidePanel {
	var p chatSidePanel
	if m.mgr == nil || snap.Task.ID == "" {
		return p
	}
	snaps := m.mgr.SortedSnapshots()
	parents := manager.SubagentParents(snaps)
	p.rootID = hq.ThreadRoot(snap.Task.ID, snaps, parents)
	workers := hq.ChildWorkers(p.rootID, snaps, parents)
	p.items = m.threadItems(p.rootID, workers)
	p.native = snap.Subagents
	p.notes = m.hqProjectNotes(snap.Task.Cwd)
	if len(p.items) == 0 {
		return p
	}

	lineage := map[string]bool{p.rootID: true}
	for _, worker := range workers {
		lineage[worker.Task.ID] = true
	}
	byID := make(map[string]*hqSessionItem, len(p.items)-1)
	for i := 1; i < len(p.items); i++ {
		byID[p.items[i].snap.Task.ID] = &p.items[i]
	}
	project := snapshotProject(p.items[0].snap)
	p.cron = m.projectCronJobs(project)
	now := m.currentNow()
	const (
		maxRecentDoneTopics = 2
		topicStaleAge       = 24 * time.Hour
	)
	var openTopics, recentDone, otherProjectTopics []hqTopicItem
	for _, topic := range m.mgr.ListHQTopics(project) {
		if topic.Status == core.HQTopicDone {
			p.doneTopics++
		}
		var agents []*hqSessionItem
		relevant := false
		for _, id := range topic.TaskIDs {
			relevant = relevant || lineage[id]
			if it := byID[id]; it != nil {
				agents = append(agents, it)
			}
		}
		if topic.Status == core.HQTopicDone && !relevant {
			continue
		}
		sort.SliceStable(agents, func(i, j int) bool {
			return hqSessionNewer(agents[i].snap, agents[j].snap)
		})
		item := buildHQTopicItem(topic, agents)
		item.elapsed = hqCompactAge(topic.UpdatedAt, now)
		switch {
		case topic.Status == core.HQTopicDone:
			recentDone = append(recentDone, item)
		case relevant:
			openTopics = append(openTopics, item)
		default:
			otherProjectTopics = append(otherProjectTopics, item)
		}
	}
	isUrgentTopic := func(t hqTopicItem) bool {
		return t.blocked > 0 || t.working > 0 || t.unread > 0 || t.Status == core.HQTopicBlocked
	}
	topicRank := func(t hqTopicItem) int {
		if isUrgentTopic(t) {
			return 0
		}
		if t.Status == core.HQTopicParked {
			return 2
		}
		return 1
	}
	topicNewer := func(a, b hqTopicItem) bool {
		if ra, rb := topicRank(a), topicRank(b); ra != rb {
			return ra < rb
		}
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.UpdatedAt.After(b.UpdatedAt)
		}
		if a.ownedCount != b.ownedCount {
			return a.ownedCount > b.ownedCount
		}
		return a.Slug < b.Slug
	}
	sort.SliceStable(openTopics, func(i, j int) bool { return topicNewer(openTopics[i], openTopics[j]) })
	sort.SliceStable(recentDone, func(i, j int) bool {
		if !recentDone[i].UpdatedAt.Equal(recentDone[j].UpdatedAt) {
			return recentDone[i].UpdatedAt.After(recentDone[j].UpdatedAt)
		}
		return recentDone[i].Slug < recentDone[j].Slug
	})
	sort.SliceStable(otherProjectTopics, func(i, j int) bool { return topicNewer(otherProjectTopics[i], otherProjectTopics[j]) })

	// Show only the most recent relevant topics inline: urgent (working/blocked/unread) topics
	// are never hidden; idle open topics beyond the cap or older than 24h (when newer topics
	// exist) tuck cleanly into "Other topics" so the pane stays focused and leaves room for
	// the dedicated Sub-agents section.
	maxInlineOpen := 4
	if p.agentCount() > 0 {
		maxInlineOpen = 3
	}
	hasRecentOpen := false
	for _, t := range openTopics {
		if isUrgentTopic(t) || (!t.UpdatedAt.IsZero() && now.Sub(t.UpdatedAt) <= topicStaleAge) {
			hasRecentOpen = true
			break
		}
	}
	var visibleOpen, overflowOpen []hqTopicItem
	for _, t := range openTopics {
		if isUrgentTopic(t) {
			visibleOpen = append(visibleOpen, t)
			continue
		}
		stale := hasRecentOpen && !t.UpdatedAt.IsZero() && now.Sub(t.UpdatedAt) > topicStaleAge
		if !stale && len(visibleOpen) < maxInlineOpen {
			visibleOpen = append(visibleOpen, t)
		} else {
			overflowOpen = append(overflowOpen, t)
		}
	}
	p.otherTopics = append(overflowOpen, otherProjectTopics...)
	p.recentDoneAll = recentDone

	doneLimit := 0
	if len(visibleOpen) == 0 {
		doneLimit = maxRecentDoneTopics
	} else if len(visibleOpen) < maxInlineOpen {
		doneLimit = 1
	}
	var visibleDone []hqTopicItem
	for _, t := range recentDone {
		if len(visibleDone) >= doneLimit {
			break
		}
		// Keep older done topics in / history when active topics are already shown.
		if len(visibleOpen) > 0 && !t.UpdatedAt.IsZero() && now.Sub(t.UpdatedAt) > topicStaleAge {
			continue
		}
		visibleDone = append(visibleDone, t)
	}
	p.topics = append(visibleOpen, visibleDone...)
	return p
}

func (m *Model) hqSideNodes(rootID string) []hqSideNode {
	snap, ok := m.mgr.SnapshotMeta(m.activeTaskID)
	if !ok || (rootID != "" && rootID != m.activeThreadRootID()) {
		snap, ok = m.mgr.SnapshotMeta(rootID)
	}
	if !ok {
		return nil
	}
	return m.hqSideNodesForPanel(m.chatSidePanel(snap))
}

func (m *Model) hqSideNodesForPanel(p chatSidePanel) []hqSideNode {
	if len(p.items) == 0 {
		return nil
	}
	nodes := []hqSideNode{{kind: hqNodeMain, key: hqSessionKey(p.rootID, p.rootID), session: &p.items[0]}}

	// Collect linked topics per sub-agent across visible topics, overflow/other open topics,
	// and (as fallback) recent done topics so sub-agents in the dedicated SUB-AGENTS category
	// always display their primary topic even if that topic rolled into Other topics.
	agentTopics := make(map[string][]*hqTopicItem)
	seenTopicForAgent := make(map[string]map[string]bool)
	recordTopicLinks := func(list []hqTopicItem) {
		for i := range list {
			topic := &list[i]
			for _, agent := range topic.agents {
				id := agent.snap.Task.ID
				if seenTopicForAgent[id] == nil {
					seenTopicForAgent[id] = make(map[string]bool)
				}
				if seenTopicForAgent[id][topic.Slug] {
					continue
				}
				seenTopicForAgent[id][topic.Slug] = true
				agentTopics[id] = append(agentTopics[id], topic)
			}
		}
	}
	recordTopicLinks(p.topics)
	recordTopicLinks(p.otherTopics)
	for i := range p.recentDoneAll {
		topic := &p.recentDoneAll[i]
		for _, agent := range topic.agents {
			id := agent.snap.Task.ID
			// Only attach a done topic if the sub-agent has no open topic linked.
			if len(agentTopics[id]) == 0 {
				if seenTopicForAgent[id] == nil {
					seenTopicForAgent[id] = make(map[string]bool)
				}
				if !seenTopicForAgent[id][topic.Slug] {
					seenTopicForAgent[id][topic.Slug] = true
					agentTopics[id] = append(agentTopics[id], topic)
				}
			}
		}
	}

	// 1. TOPICS section (pure topic rows; no nested agent trees).
	for i := range p.topics {
		topic := &p.topics[i]
		nodes = append(nodes, hqSideNode{kind: hqNodeTopic, key: "topic:" + topic.Slug, topic: topic})
	}
	if len(p.otherTopics) > 0 {
		nodes = append(nodes, hqSideNode{kind: hqNodeOtherTopics, key: "other-topics", otherCount: len(p.otherTopics)})
		if m.hqOtherTopicsExpanded {
			for i := range p.otherTopics {
				topic := &p.otherTopics[i]
				nodes = append(nodes, hqSideNode{kind: hqNodeTopic, key: "topic:" + topic.Slug, topic: topic})
			}
		}
	}

	// 2. SUB-AGENTS section (dedicated category for all thread sub-agents, linked or orphan).
	// Preserve p.items[1:] newest-activity order so [1]..[9] matches Alt+1..9 and hqItems.
	for i := 1; i < len(p.items); i++ {
		agent := &p.items[i]
		id := agent.snap.Task.ID
		linked := agentTopics[id]
		var primary *hqTopicItem
		if len(linked) > 0 {
			primary = linked[0]
		}
		nodes = append(nodes, hqSideNode{
			kind:    hqNodeAgent,
			key:     hqSessionKey(p.rootID, id),
			session: agent,
			topic:   primary,
			topics:  linked,
			number:  i,
		})
	}
	for i := range p.native {
		sub := &p.native[i]
		nodes = append(nodes, hqSideNode{kind: hqNodeNative, key: nativeDockKey(*sub), native: sub})
	}
	return append(nodes, hqSideNode{kind: hqNodeHistory, key: "history", doneTopics: p.doneTopics})
}

func hqOneLine(text string) string {
	return stripTerminalControl(strings.Join(strings.Fields(text), " "))
}

func buildHQTopicItem(topic core.HQTopic, agents []*hqSessionItem) hqTopicItem {
	it := hqTopicItem{HQTopic: topic, agents: agents, ownedCount: len(agents), state: hqTopicState(topic.Status)}
	it.summary = hqOneLine(topic.Summary)
	var blocker, activity string
	for _, agent := range agents {
		switch {
		case agent.blocked():
			it.blocked++
			if blocker == "" {
				blocker = agent.summary
			}
		case agent.working:
			it.working++
			if activity == "" {
				activity = agent.summary
			}
		case agent.unread:
			it.unread++
		}
	}
	switch {
	case topic.Status == core.HQTopicBlocked || it.blocked > 0:
		it.state = hqTopicState(core.HQTopicBlocked)
		if len(topic.OpenQuestions) > 0 {
			blocker = topic.OpenQuestions[0]
		}
		if blocker != "" {
			it.summary = hqOneLine(blocker)
		}
	case it.working > 0:
		it.state = hqTopicWorking
		if it.summary == "" {
			it.summary = hqOneLine(activity)
		}
	case it.unread > 0:
		it.state = hqTopicUnread
	}
	if it.summary == "" {
		switch {
		case topic.NextStep != "":
			it.summary = "Next: " + hqOneLine(topic.NextStep)
		case len(topic.Decisions) > 0:
			it.summary = hqOneLine(topic.Decisions[len(topic.Decisions)-1])
		case len(topic.Refs) > 0:
			it.summary = hqOneLine(topic.Refs[0])
		default:
			it.summary = "Active · no summary yet"
		}
	}
	return it
}

func (n hqSideNode) blocked() bool {
	switch n.kind {
	case hqNodeTopic:
		return n.topic.state == hqTopicState(core.HQTopicBlocked)
	case hqNodeAgent:
		return n.session.blocked()
	}
	return false
}

func hqNumberedAgent(nodes []hqSideNode, number int) (hqSideNode, bool) {
	for _, node := range nodes {
		if node.kind == hqNodeAgent && node.number == number {
			return node, true
		}
	}
	return hqSideNode{}, false
}

func hqSessionNewer(a, b manager.TaskSnapshot) bool {
	lastActivity := func(s manager.TaskSnapshot) time.Time {
		if s.LastMessageAt.IsZero() {
			return s.Task.UpdatedAt
		}
		return s.LastMessageAt
	}
	at, bt := lastActivity(a), lastActivity(b)
	if !at.Equal(bt) {
		return at.After(bt)
	}
	return a.Task.ID < b.Task.ID
}

func urgentHQAgent(agents []*hqSessionItem) *hqSessionItem {
	priority := func(it *hqSessionItem) int {
		switch {
		case it.blocked():
			return 3
		case it.working:
			return 2
		case it.unread:
			return 1
		}
		return 0
	}
	var best *hqSessionItem
	for _, agent := range agents {
		if best == nil || priority(agent) > priority(best) ||
			(priority(agent) == priority(best) && hqSessionNewer(agent.snap, best.snap)) {
			best = agent
		}
	}
	return best
}

func (m *Model) hqSessionItem(s manager.TaskSnapshot, isMain bool, metaFor func(string) core.SessionMeta, now time.Time) hqSessionItem {
	working := s.Task.State == core.StateRunning || countRunningSubagents(s.Subagents) > 0 || len(s.BgTasks) > 0
	unread, needsReply := false, false
	if !working && !s.IsEmpty() && s.Task.State != core.StateNeedsInput {
		unread, needsReply = m.sessionUnreadOrQuestionWithMeta(s, metaFor)
	}
	failed := s.Task.State == core.StateError
	attn := attnNone
	switch {
	case failed:
		attn = attnError
	case s.Task.State == core.StateNeedsInput:
		attn = attnApproval
	case needsReply:
		attn = attnQuestion
	case unread:
		attn = attnUnread
	}
	title := hqOneLine(s.Task.Name)
	if title == "" {
		title = s.Task.ID
	}
	summary := hqSessionSummary(s, working, needsReply, unread)
	elapsed := hqCompactAge(s.LastMessageAt, now)
	if s.LastMessageAt.IsZero() {
		elapsed = hqCompactAge(s.Task.UpdatedAt, now)
	}
	if s.Task.State == core.StateRunning || (s.Task.State == core.StateNeedsInput && !s.RunningSince.IsZero()) {
		elapsed = childTaskElapsed(s, now)
	}
	return hqSessionItem{
		snap:       s,
		isMain:     isMain,
		title:      title,
		provider:   s.Task.ActiveHarness,
		working:    working,
		unread:     unread,
		needsReply: needsReply,
		attn:       attn,
		summary:    summary,
		elapsed:    elapsed,
	}
}

func hqCompactAge(ts, now time.Time) string {
	if ts.IsZero() {
		return ""
	}
	d := now.Sub(ts)
	if d < time.Minute {
		return "now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	if d < 7*24*time.Hour {
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
	return fmt.Sprintf("%dw", int(d/(7*24*time.Hour)))
}

func hqSessionSummary(s manager.TaskSnapshot, working, needsReply, unread bool) string {
	single := func(v string) string { return strings.Join(strings.Fields(v), " ") }
	switch {
	case s.Task.State == core.StateNeedsInput:
		if s.PendingInput != nil {
			if title := single(s.PendingInput.Title); title != "" {
				return title
			}
			if len(s.PendingInput.Questions) > 0 {
				if q := single(s.PendingInput.Questions[0].Question); q != "" {
					return q
				}
			}
			if det := single(s.PendingInput.Details); det != "" {
				return det
			}
		}
		if note := single(s.Task.AttentionNote); note != "" {
			return note
		}
		return "Needs approval / input"
	case s.Task.State == core.StateError:
		if note := single(s.Task.AttentionNote); note != "" {
			return note
		}
		if act := formatCompactActivity(s.LastActivity); act != "" {
			return act
		}
		return "Turn failed"
	case needsReply:
		if sum := single(s.Summary); sum != "" {
			return sum
		}
		return "Waiting on your reply"
	case working:
		return childTaskActivity(s)
	case unread:
		if sum := single(s.Summary); sum != "" {
			return sum
		}
		return "Finished · new update"
	default:
		if sum := single(s.Summary); sum != "" {
			return sum
		}
		if act := formatCompactActivity(s.LastActivity); act != "" && act != "Idle" && act != "Ready" {
			return act
		}
		return "idle"
	}
}

func hqWorkerCounts(items []hqSessionItem) (blocked, working, unread int) {
	for _, it := range items {
		if it.isMain {
			continue
		}
		switch {
		case it.blocked():
			blocked++
		case it.working:
			working++
		case it.unread:
			unread++
		}
	}
	return blocked, working, unread
}

func (m *Model) focusHQSide() {
	m.showSidebar = true
	m.hqSideFocused = true
}

func (m *Model) blurHQSide() {
	m.hqSideFocused = false
	m.clearHover()
	m.cancelNoteFloatDelete()
	m.cronDeleteID = ""
}

func (m *Model) toggleHQSide() {
	m.showSidebar = !m.showSidebar
	if !m.showSidebar {
		m.blurHQSide()
	}
}

func (m *Model) selectHQTab(tab hqSideTab) {
	if m.hqSideTab != tab {
		m.clearHover()
		m.cancelNoteFloatDelete()
		m.cronDeleteID = ""
		m.hqSideRows, m.notesFloatRows = nil, nil
	}
	m.hqSideTab = tab
	m.hqShowTabs = true
	m.focusHQSide()
}

func (m *Model) switchHQTab(delta int) {
	m.selectHQTab((m.hqSideTab + hqSideTab(delta+int(hqTabCount))) % hqTabCount)
}

// tabDelta is the way a Tab key moves: Shift+Tab goes back.
func tabDelta(key string) int {
	if key == "shift+tab" {
		return -1
	}
	return 1
}

func (m *Model) selectHQNode(nodes []hqSideNode, index int) {
	if len(nodes) == 0 {
		m.hqSideCursor, m.hqSelectionKey = 0, ""
		return
	}
	first := 0
	if !m.inChildWorker() && len(nodes) > 1 {
		first = 1 // The Main row is only shown while visiting a sub-agent.
	}
	m.hqSideCursor = min(max(first, index), len(nodes)-1)
	m.hqSelectionKey = nodes[m.hqSideCursor].key
}

func (m *Model) syncHQCursor(nodes []hqSideNode) {
	for i, node := range nodes {
		if node.key == m.hqSelectionKey {
			m.selectHQNode(nodes, i)
			return
		}
	}
	m.selectHQNode(nodes, 0)
}

func (m *Model) jumpToThreadTask(taskID string) tea.Cmd {
	m.blurHQSide()
	if taskID == "" {
		return nil
	}
	cmd := m.jumpToTask(taskID)
	m.hqSelectionKey = hqSessionKey(m.threadRootID(taskID), taskID)
	return cmd
}

func (m *Model) returnToMain() tea.Cmd {
	rootID := m.activeThreadRootID()
	if rootID == "" || rootID == m.activeTaskID {
		return nil
	}
	return m.jumpToThreadTask(rootID)
}

func (m *Model) cycleThreadSessions(delta int) tea.Cmd {
	rootID := m.activeThreadRootID()
	items := m.hqItems(rootID)
	if len(items) <= 1 {
		return nil
	}
	cur := 0
	for i, it := range items {
		if it.snap.Task.ID == m.activeTaskID {
			cur = i
			break
		}
	}
	next := (cur + delta + len(items)) % len(items)
	return m.jumpToThreadTask(items[next].snap.Task.ID)
}

func (m *Model) nextHQBlocker() string {
	items := m.hqItems(m.activeThreadRootID())
	var first string
	afterActive := false
	for _, item := range items {
		if item.snap.Task.ID == m.activeTaskID {
			afterActive = true
			continue
		}
		if !item.blocked() {
			continue
		}
		if afterActive {
			return item.snap.Task.ID
		}
		if first == "" {
			first = item.snap.Task.ID
		}
	}
	return first
}

func (m *Model) hqSingleTabHeader() bool {
	if m.hqShowTabs || m.hqSideTab == hqTabTopics {
		return false
	}
	snap, ok := m.chatMeta()
	if !ok {
		return false
	}
	side := m.chatSidePanel(snap)
	if !side.has(m.hqSideTab) {
		return false
	}
	for tab := range hqTabCount {
		if tab != m.hqSideTab && side.has(tab) {
			return false
		}
	}
	return true
}

func (m *Model) updateSidebarFocus(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	m.clearHover()
	switch key {
	case "tab", "shift+tab":
		m.switchHQTab(tabDelta(key))
		return m, nil
	case "q", "ctrl+\\":
		m.toggleHQSide()
		return m, nil
	}
	if m.noteDelConfirmID != "" {
		return m.updateNoteDeleteConfirm(key)
	}
	if m.cronDeleteID != "" && m.cronConfirmKey(key) {
		return m, nil
	}
	switch key {
	case "ctrl+c":
		return m.onChatCtrlCIdle()
	case "esc":
		m.blurHQSide()
		return m, nil
	case "c", "0":
		return m, m.returnToMain()
	case "left", "h":
		if m.hqSideTab > hqTabTopics && !m.hqSingleTabHeader() {
			m.selectHQTab(m.hqSideTab - 1)
			return m, nil
		}
		m.blurHQSide()
		return m, nil
	case "right", "l":
		if m.hqSideTab < hqTabCount-1 {
			m.selectHQTab(m.hqSideTab + 1)
		} else if !m.hqShowTabs {
			m.selectHQTab(m.hqSideTab)
		}
		return m, nil
	case "?":
		m.blurHQSide()
		m.openHelp(modeChat)
		return m, nil
	}
	rootID := m.activeThreadRootID()
	if m.hqSideTab != hqTabTopics {
		if key == "/" || key == "H" {
			m.openHQHistory(rootID, "")
			return m, nil
		}
		if m.hqSideTab == hqTabCron {
			return m, m.updateCronFocus(key)
		}
		return m.updateHQNotesFocus(msg, m.hqProjectNotes(m.activeTaskCwd()))
	}
	nodes := m.hqSideNodes(rootID)
	if len(nodes) == 0 {
		m.blurHQSide()
		return m, nil
	}
	m.syncHQCursor(nodes)
	node := nodes[m.hqSideCursor]
	switch key {
	case "up", "k":
		m.selectHQNode(nodes, m.hqSideCursor-1)
	case "down", "j":
		m.selectHQNode(nodes, m.hqSideCursor+1)
	case "home", "g":
		m.selectHQNode(nodes, 0)
	case "end", "G":
		m.selectHQNode(nodes, len(nodes)-1)
	case "enter", "o", " ":
		return m, m.openHQSideNode(rootID, node)
	case "/", "H":
		query := ""
		if node.kind == hqNodeTopic {
			query = node.topic.Slug
		}
		m.openHQHistory(rootID, query)
	case "b":
		for step := 1; step <= len(nodes); step++ {
			i := (m.hqSideCursor + step) % len(nodes)
			if nodes[i].blocked() {
				m.selectHQNode(nodes, i)
				return m, nil
			}
		}
		m.setToast("No blocked topics or sub-agents")
	default:
		if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
			if agent, ok := hqNumberedAgent(nodes, int(key[0]-'0')); ok {
				return m, m.jumpToThreadTask(agent.session.snap.Task.ID)
			}
		}
	}
	return m, nil
}

func (m *Model) openHQSideNode(rootID string, node hqSideNode) tea.Cmd {
	switch node.kind {
	case hqNodeMain, hqNodeAgent:
		return m.jumpToThreadTask(node.session.snap.Task.ID)
	case hqNodeTopic:
		if agent := urgentHQAgent(node.topic.agents); agent != nil {
			return m.jumpToThreadTask(agent.snap.Task.ID)
		}
		m.openHQHistory(rootID, node.topic.Slug)
	case hqNodeSharedAgents:
		agents := make([]*hqSessionItem, 0, len(node.shared))
		for _, ref := range node.shared {
			agents = append(agents, ref.session)
		}
		if agent := urgentHQAgent(agents); agent != nil {
			return m.jumpToThreadTask(agent.snap.Task.ID)
		}
	case hqNodeNative:
		snap, ok := m.mgr.SnapshotMeta(m.activeTaskID)
		if ok {
			for i, item := range m.dockInspectItems(snap) {
				if item.Key == node.key {
					return m.openDockInspect(snap, i)
				}
			}
		}
	case hqNodeOtherTopics:
		m.hqOtherTopicsExpanded = !m.hqOtherTopicsExpanded
	case hqNodeHistory:
		m.openHQHistory(rootID, "")
	}
	return nil
}
