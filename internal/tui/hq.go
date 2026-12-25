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

// hqSplitMinWidth is the narrowest terminal width at which HQ renders the
// persistent side-by-side right metadata+agents pane next to chat.
const hqSplitMinWidth = 92

type hqSideTab uint8

const (
	hqTabHQ hqSideTab = iota
	hqTabNotes
)

type hqHitRow struct {
	yStart int
	yEnd   int
	key    string
}

type hqNodeKind uint8

const (
	hqNodeHQ hqNodeKind = iota
	hqNodeTopic
	hqNodeAgent
	hqNodeHistory
)

type hqSideNode struct {
	kind       hqNodeKind
	key        string
	session    *hqSessionItem
	topic      *hqTopicItem
	number     int
	lastChild  bool
	doneTopics int
}

type hqTopicState string

const (
	hqTopicWorking hqTopicState = "working"
	hqTopicUnread  hqTopicState = "unread"
)

type hqTopicItem struct {
	core.HQTopic
	state       hqTopicState
	agents      []*hqSessionItem
	blocked     int
	working     int
	unread      int
	summary     string
	elapsed     string
	linkLabel   string
	projectOnly bool
	ownedCount  int
}

type hqSessionItem struct {
	snap       manager.TaskSnapshot
	isHQ       bool
	linked     bool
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

func (m *Model) activeHQRootID() string {
	if m.mgr == nil || m.activeTaskID == "" || m.onRemoteHost() {
		return ""
	}
	if root := m.hqRootID(m.activeTaskID); root != "" {
		return root
	}
	if m.activeTaskID == m.hqVisitTaskID && m.hqRootID(m.hqVisitRootID) == m.hqVisitRootID {
		return m.hqVisitRootID
	}
	return ""
}

func (m *Model) inHQChat() bool {
	return m.activeHQRootID() != ""
}

func (m *Model) inHQWorker() bool {
	root := m.activeHQRootID()
	return root != "" && root != m.activeTaskID
}

func (m *Model) hqSplitActive() bool {
	return m.inHQChat() && m.showSidebar && m.width >= hqSplitMinWidth
}

func (m *Model) hqSideWidth() int {
	if !m.hqSplitActive() {
		return 0
	}
	return min(max(32, m.width*28/100), 46)
}

func (m *Model) clearHQHitboxes() {
	m.hqSideX, m.hqSideEndX = 0, -1
	m.hqSideTopY, m.hqSideEndY = 0, -1
	m.hqSideRows = nil
	m.hqTabY = -1
	m.hqBadgeX, m.hqBadgeEndX, m.hqBadgeY = 0, -1, -1
	m.hqCatalogPillX, m.hqCatalogPillEndX = 0, -1
}

func (m *Model) inHQSideRect(x, y int) bool {
	return m.hqSideEndX >= m.hqSideX && m.hqSideEndY >= m.hqSideTopY &&
		x >= m.hqSideX && x <= m.hqSideEndX && y >= m.hqSideTopY && y <= m.hqSideEndY
}

// hqItems returns the ordered sessions belonging to HQ rootID: the HQ
// first (index 0), followed by all non-archived delegated worker sessions sorted by
// last message time, newest first. Blockers remain reachable with b.
func (m *Model) hqItems(rootID string) []hqSessionItem {
	if m.mgr == nil || rootID == "" {
		return nil
	}
	snaps := m.mgr.SortedSnapshots()
	metaFor := m.sessionMetaLookup()
	now := m.currentNow()

	var rootItem *hqSessionItem
	var workers []hqSessionItem
	for _, s := range snaps {
		if s.Task.ID == rootID {
			if cutoff, ok := m.hqCleared[rootID]; ok && s.Task.State == core.StateIdle && !s.LastMessageAt.After(cutoff) {
				s.LastUser, s.LastAssistant, s.Summary = "", "", ""
			}
			it := m.hqSessionItem(s, true, metaFor, now)
			rootItem = &it
			continue
		}
		if s.Task.Archived || s.Task.ID == "" {
			continue
		}
		if m.hqRootID(s.Task.ID) == rootID {
			it := m.hqSessionItem(s, false, metaFor, now)
			if at, ok := m.hqCleared[s.Task.ID]; ok && s.Task.ID != m.activeTaskID && it.canClear() && !s.LastMessageAt.After(at) {
				continue
			}
			workers = append(workers, it)
		}
	}
	if rootItem == nil {
		if s, ok := m.mgr.SnapshotMeta(rootID); ok {
			it := m.hqSessionItem(s, true, metaFor, now)
			rootItem = &it
		}
	}

	sort.Slice(workers, func(i, j int) bool {
		a, b := workers[i].snap, workers[j].snap
		if !a.LastMessageAt.Equal(b.LastMessageAt) {
			return a.LastMessageAt.After(b.LastMessageAt)
		}
		if !a.Task.CreatedAt.Equal(b.Task.CreatedAt) {
			return a.Task.CreatedAt.After(b.Task.CreatedAt)
		}
		return a.Task.ID < b.Task.ID
	})
	out := make([]hqSessionItem, 0, len(workers)+1)
	if rootItem != nil {
		out = append(out, *rootItem)
	}
	out = append(out, workers...)
	return out
}

func hqSessionKey(rootID, taskID string) string {
	if taskID == rootID {
		return "hq:" + taskID
	}
	return "agent:" + taskID
}

func (m *Model) hqSideNodes(rootID string) []hqSideNode {
	items := m.hqItems(rootID)
	if len(items) == 0 || !items[0].isHQ {
		return nil
	}
	project := hq.ProjectRoot(items[0].snap.Task.Cwd)
	topics := m.mgr.ListHQTopics(project)
	byID := make(map[string]*hqSessionItem, len(items)-1)
	for i := 1; i < len(items); i++ {
		byID[items[i].snap.Task.ID] = &items[i]
	}
	// Separately started sessions can be opened from their topics. Their activity
	// belongs to the project, while the numbered agents belong to this HQ.
	var linkedIDs []string
	seenLink := make(map[string]bool)
	for _, topic := range topics {
		for _, id := range topic.TaskIDs {
			if id != "" && m.hqRootID(id) == "" && !seenLink[id] {
				linkedIDs = append(linkedIDs, id)
				seenLink[id] = true
			}
		}
	}
	if len(linkedIDs) > 0 {
		metaFor, now := m.sessionMetaLookup(), m.currentNow()
		for _, snap := range m.mgr.SnapshotRows(linkedIDs) {
			if !snap.Task.Archived && m.matchesScopeDir(snap.Task.Cwd) {
				it := m.hqSessionItem(snap, false, metaFor, now)
				it.linked = true
				byID[snap.Task.ID] = &it
			}
		}
	}

	groups := [3][]*hqTopicItem{}
	done := 0
	hasEntries := false
	for _, topic := range topics {
		hasEntries = hasEntries || topic.EntryCount > 0
		var owned, linked []*hqSessionItem
		var ownLink, otherHQ bool
		for _, id := range topic.TaskIDs {
			switch m.hqRootID(id) {
			case rootID:
				ownLink = true
				if it := byID[id]; it != nil {
					owned = append(owned, it)
				}
			case "":
				if it := byID[id]; it != nil {
					linked = append(linked, it)
				}
			default:
				otherHQ = true
			}
		}
		if topic.Status == core.HQTopicDone && len(owned)+len(linked) == 0 {
			done++
			continue
		}
		sort.SliceStable(owned, func(i, j int) bool {
			return hqSessionNewer(owned[i].snap, owned[j].snap)
		})
		live := buildHQTopicItem(topic, owned)
		live.agents = append(owned, linked...)
		live.elapsed = hqCompactAge(topic.UpdatedAt, m.currentNow())
		switch {
		case otherHQ && len(linked) > 0:
			live.linkLabel = "Other HQ and linked sessions"
		case otherHQ:
			live.linkLabel = "Other HQ"
		case len(linked) > 0:
			live.linkLabel = "Linked sessions"
		}
		group := 1
		if ownLink {
			group = 0
		} else if live.linkLabel != "" {
			live.projectOnly = true
			group = 2
		}
		groups[group] = append(groups[group], &live)
	}

	nodes := []hqSideNode{{kind: hqNodeHQ, key: hqSessionKey(rootID, rootID), session: &items[0]}}
	assigned := make(map[string]bool)
	number := 0
	addAgent := func(agent *hqSessionItem, topic *hqTopicItem) {
		id := agent.snap.Task.ID
		if assigned[id] {
			return
		}
		assigned[id] = true
		node := hqSideNode{kind: hqNodeAgent, key: hqSessionKey(rootID, id), session: agent, topic: topic}
		if !agent.linked {
			number++
			node.number = number
		}
		nodes = append(nodes, node)
	}
	addTopics := func(topics []*hqTopicItem) {
		for _, topic := range topics {
			nodes = append(nodes, hqSideNode{kind: hqNodeTopic, key: "topic:" + topic.Slug, topic: topic})
			parent := len(nodes) - 1
			for _, agent := range topic.agents {
				addAgent(agent, topic)
			}
			if parent < len(nodes)-1 {
				nodes[len(nodes)-1].lastChild = true
			}
		}
	}
	addTopics(groups[0])
	addTopics(groups[1])
	for i := 1; i < len(items); i++ {
		addAgent(&items[i], nil)
	}
	addTopics(groups[2])
	if done > 0 || hasEntries || len(m.mgr.ListHQEntries(project, "", 1)) > 0 || hq.HasHistory(m.mgr, rootID) {
		nodes = append(nodes, hqSideNode{kind: hqNodeHistory, key: "history", doneTopics: done})
	}
	return nodes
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
		return !n.topic.projectOnly && n.topic.state == hqTopicState(core.HQTopicBlocked)
	case hqNodeAgent:
		return !n.session.linked && n.session.blocked()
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

func (m *Model) hqSessionItem(s manager.TaskSnapshot, isHQ bool, metaFor func(string) core.SessionMeta, now time.Time) hqSessionItem {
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
	title := hqOneLine(m.hqTitle(s.Task))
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
		isHQ:       isHQ,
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

func hqWorkerCounts(items []hqSessionItem) (blocked, working, unread, workers int) {
	for _, it := range items {
		if it.isHQ {
			continue
		}
		workers++
		switch {
		case it.blocked():
			blocked++
		case it.working:
			working++
		case it.unread:
			unread++
		}
	}
	return blocked, working, unread, workers
}

func (m *Model) focusHQSide() {
	m.showSidebar = true
	m.sidebarFocused = false
	m.hqSideFocused = true
	m.hqDrawerOpen = !m.hqSplitActive()
}

func (m *Model) blurHQSide() {
	m.hqSideFocused, m.hqDrawerOpen = false, false
	m.clearHover()
	m.cancelNoteFloatDelete()
}

func (m *Model) toggleHQSide() {
	if m.hqSplitActive() || m.hqDrawerOpen {
		m.showSidebar = false
		m.blurHQSide()
	} else if m.width >= hqSplitMinWidth {
		m.showSidebar = true
	} else {
		m.focusHQSide()
	}
}

func (m *Model) selectHQTab(tab hqSideTab) {
	if m.hqSideTab != tab {
		m.clearHover()
		m.cancelNoteFloatDelete()
		m.hqSideRows, m.notesFloatRows = nil, nil
	}
	m.hqSideTab = tab
	m.focusHQSide()
}

func (m *Model) selectHQNode(nodes []hqSideNode, index int) {
	if len(nodes) == 0 {
		m.hqSideCursor, m.hqSelectionKey = 0, ""
		return
	}
	m.hqSideCursor = min(max(0, index), len(nodes)-1)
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

func (m *Model) jumpToHQTask(taskID string) tea.Cmd {
	m.blurHQSide()
	if taskID == "" {
		return nil
	}
	rootID := m.hqRootID(taskID)
	visitRootID := m.activeHQRootID()
	cmd := m.jumpToTask(taskID)
	if rootID == "" && visitRootID != "" {
		m.hqVisitTaskID, m.hqVisitRootID = taskID, visitRootID
	}
	m.hqSelectionKey = hqSessionKey(rootID, taskID)
	return cmd
}

func (m *Model) returnToHQ() tea.Cmd {
	rootID := m.activeHQRootID()
	if rootID == "" || rootID == m.activeTaskID {
		return nil
	}
	return m.jumpToHQTask(rootID)
}

func (m *Model) cycleHQSession(delta int) tea.Cmd {
	rootID := m.activeHQRootID()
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
	return m.jumpToHQTask(items[next].snap.Task.ID)
}

func (m *Model) nextHQBlocker() string {
	items := m.hqItems(m.activeHQRootID())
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

func (m *Model) updateHQSideFocus(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	m.clearHover()
	switch key {
	case "tab", "shift+tab":
		if m.hqSideTab == hqTabHQ {
			m.selectHQTab(hqTabNotes)
		} else {
			m.selectHQTab(hqTabHQ)
		}
		return m, nil
	case "q", "ctrl+\\":
		m.toggleHQSide()
		return m, nil
	}
	if m.noteDelConfirmID != "" {
		return m.updateNoteDeleteConfirm(key)
	}
	switch key {
	case "ctrl+c":
		return m.onChatCtrlCIdle()
	case "esc", "left", "h":
		m.blurHQSide()
		return m, nil
	case "?":
		m.blurHQSide()
		m.openHelp(modeChat)
		return m, nil
	}
	rootID := m.activeHQRootID()
	if m.hqSideTab == hqTabNotes {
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
	case "c", "0":
		return m, m.jumpToHQTask(rootID)
	case "s":
		if node.kind == hqNodeTopic {
			m.cycleHQTopicStatus(node.topic.HQTopic)
		}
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
		m.setToast("No blocked topics or agents")
	default:
		if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
			if agent, ok := hqNumberedAgent(nodes, int(key[0]-'0')); ok {
				return m, m.jumpToHQTask(agent.session.snap.Task.ID)
			}
		}
	}
	return m, nil
}

func (m *Model) openHQSideNode(rootID string, node hqSideNode) tea.Cmd {
	switch node.kind {
	case hqNodeHQ, hqNodeAgent:
		return m.jumpToHQTask(node.session.snap.Task.ID)
	case hqNodeTopic:
		if agent := urgentHQAgent(node.topic.agents); agent != nil {
			return m.jumpToHQTask(agent.snap.Task.ID)
		}
		m.openHQHistory(rootID, node.topic.Slug)
	case hqNodeHistory:
		m.openHQHistory(rootID, "")
	}
	return nil
}

func (m *Model) cycleHQTopicStatus(topic core.HQTopic) {
	next := core.HQTopicActive
	switch topic.Status {
	case core.HQTopicActive:
		next = core.HQTopicParked
	case core.HQTopicParked:
		next = core.HQTopicDone
	}
	if _, err := m.mgr.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: topic.ProjectRoot, Slug: topic.Slug, Status: &next}); err != nil {
		m.setErrorToast(err.Error())
		return
	}
	m.setToast(fmt.Sprintf("%s · %s", hqOneLine(topic.Title), next))
}
