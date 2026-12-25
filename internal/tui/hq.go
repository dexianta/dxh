package tui

import (
	"fmt"
	"os"
	"path/filepath"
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

// hqFoldersSplitMinWidth is the narrowest terminal width at which HQ renders
// all 3 panes side-by-side: Left (folders) | Center (dialog) | Right (metadata & agents).
const hqFoldersSplitMinWidth = 124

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
	state   hqTopicState
	agents  []*hqSessionItem
	blocked int
	working int
	unread  int
	summary string
	elapsed string
}

type hqFolderHitRow struct {
	yStart int
	yEnd   int
	cwd    string
}

type hqFolderItem struct {
	cwd      string
	label    string
	rootID   string // existing HQ ID for this folder, or "" if not yet opened
	active   bool
	archived bool
	pinned   bool
	pinnedAt time.Time
	blocked  int
	working  int
	unread   int
	workers  int
	latest   time.Time
}

type hqSessionItem struct {
	snap       manager.TaskSnapshot
	isHQ       bool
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

func hqProjectRoot(dir string) string {
	return hq.ProjectRoot(dir)
}

func (m *Model) inHQChat() bool {
	return m.activeHQRootID() != ""
}

func (m *Model) inHQWorker() bool {
	root := m.activeHQRootID()
	return root != "" && root != m.activeTaskID
}

func (m *Model) hqSplitActive() bool {
	return m.inHQChat() && m.showSidebar && m.width >= hqSplitMinWidth && m.height >= 12
}

func (m *Model) hqFoldersSplitActive() bool {
	return m.inHQChat() && m.showSidebar && m.width >= hqFoldersSplitMinWidth && m.height >= 12
}

func (m *Model) hqSideWidth() int {
	if !m.hqSplitActive() {
		return 0
	}
	if m.width >= hqFoldersSplitMinWidth {
		w := (m.width * 26) / 100
		if w < 30 {
			w = 30
		}
		maxW := 40
		if m.width >= 160 {
			maxW = 46
		}
		if w > maxW {
			w = maxW
		}
		if m.width-w-1 < 56 {
			w = m.width - 57
		}
		if w < 28 {
			return 0
		}
		return w
	}
	w := (m.width * 28) / 100
	if w < 32 {
		w = 32
	}
	if w > 44 {
		w = 44
	}
	if m.width-w-1 < 56 {
		w = m.width - 57
	}
	if w < 28 {
		return 0
	}
	return w
}

func (m *Model) hqFoldersWidth() int {
	if !m.hqFoldersSplitActive() {
		return 0
	}
	sideW := m.hqSideWidth()
	w := (m.width * 17) / 100
	if w < 20 {
		w = 20
	}
	if w > 26 {
		w = 26
	}
	reserved := sideW + 1 // right pane + divider
	if sideW == 0 {
		reserved = 0
	}
	if m.width-reserved-w-1 < 56 {
		w = m.width - reserved - 57
	}
	if w < 18 {
		return 0
	}
	return w
}

func (m *Model) chatPaneXOffset() int {
	if leftW := m.hqFoldersWidth(); leftW > 0 {
		return leftW + 1
	}
	return 0
}

func (m *Model) clearHQHitboxes() {
	m.hqSideX, m.hqSideEndX = 0, -1
	m.hqSideTopY, m.hqSideEndY = 0, -1
	m.hqSideRows = nil
	m.hqBadgeX, m.hqBadgeEndX, m.hqBadgeY = 0, -1, -1
	m.hqFoldersX, m.hqFoldersEndX = 0, -1
	m.hqFoldersTopY, m.hqFoldersEndY = 0, -1
	m.hqFoldersRows = nil
	m.hqFolderBadgeX, m.hqFolderBadgeEndX, m.hqFolderBadgeY = 0, -1, -1
	m.hqCatalogPillX, m.hqCatalogPillEndX = 0, -1
}

// hqFleetCounts aggregates blocked, working, unread and HQ counts across
// all local non-archived HQ trees in scope (used by Catalog's top-bar ◈ HQ pill).
func (m *Model) hqFleetCounts() (blocked, working, unread, roots int) {
	if m.mgr == nil || m.onRemoteHost() {
		return 0, 0, 0, 0
	}
	snaps := m.mgr.SortedSnapshots()
	metaFor := m.sessionMetaLookup()
	for _, s := range snaps {
		if s.Task.Archived || s.Task.ID == "" {
			continue
		}
		root := m.hqRootID(s.Task.ID)
		if root == "" {
			continue
		}
		if m.scopeDir != "" && s.Task.Cwd != "" && !m.matchesScopeDir(s.Task.Cwd) {
			continue
		}
		if root == s.Task.ID {
			roots++
		}
		isWorking := s.Task.State == core.StateRunning || countRunningSubagents(s.Subagents) > 0 || len(s.BgTasks) > 0
		isUnread, needsReply := false, false
		if !isWorking && !s.IsEmpty() && s.Task.State != core.StateNeedsInput {
			isUnread, needsReply = m.sessionUnreadOrQuestionWithMeta(s, metaFor)
		}
		isBlocked := s.Task.State == core.StateNeedsInput || s.Task.State == core.StateError || needsReply
		switch {
		case isBlocked:
			blocked++
		case isWorking:
			working++
		case isUnread:
			unread++
		}
	}
	return blocked, working, unread, roots
}

func (m *Model) inHQSideRect(x, y int) bool {
	return m.hqSideEndX >= m.hqSideX && m.hqSideEndY >= m.hqSideTopY &&
		x >= m.hqSideX && x <= m.hqSideEndX && y >= m.hqSideTopY && y <= m.hqSideEndY
}

func (m *Model) inHQFoldersRect(x, y int) bool {
	return m.hqFoldersEndX >= m.hqFoldersX && m.hqFoldersEndY >= m.hqFoldersTopY &&
		x >= m.hqFoldersX && x <= m.hqFoldersEndX && y >= m.hqFoldersTopY && y <= m.hqFoldersEndY
}

// hqFolderItems returns the folder-only list for HQ mode: one row per local project
// folder with rolled-up HQ + worker status (no individual sessions or sub-agents).
func (m *Model) hqFolderItems(activeRootID string) []hqFolderItem {
	if m.mgr == nil {
		return nil
	}
	snaps := m.mgr.SortedSnapshots()
	metaFor := m.sessionMetaLookup()
	pinned := m.mgr.PinnedFolders()
	archived := m.mgr.ArchivedFolders()
	nativeSessions := m.catalogNativeSessions()

	activeCwd := ""
	if activeRootID != "" {
		if s, ok := m.mgr.SnapshotMeta(activeRootID); ok && s.Task.Cwd != "" {
			activeCwd = hq.ProjectRoot(s.Task.Cwd)
		}
	}

	byCwd := make(map[string]*hqFolderItem)
	ensure := func(dir string) *hqFolderItem {
		dir = strings.TrimSpace(dir)
		if dir == "" || isVirtualFolderTab(dir) || isPeerCatalogFolder(dir) {
			return nil
		}
		dir = hq.ProjectRoot(dir)
		if m.scopeDir != "" && !m.matchesScopeDir(dir) {
			return nil
		}
		if it, ok := byCwd[dir]; ok {
			return it
		}
		root := projectRootForTab(dir)
		_, isArchived := archived[root]
		if isArchived && !m.hqFoldersShowArchived {
			return nil
		}
		pinAt, isPin := pinned[dir]
		if !isPin {
			pinAt, isPin = pinned[root]
		}
		it := &hqFolderItem{
			cwd:      dir,
			active:   dir == activeCwd,
			archived: isArchived,
			pinned:   isPin,
			pinnedAt: pinAt,
		}
		byCwd[dir] = it
		return it
	}

	// 1. Include HQ folders, normalized to project root so a repo and
	// its worktrees appear once.
	if activeCwd != "" {
		if it := ensure(activeCwd); it != nil {
			it.rootID = activeRootID
		}
	}
	rootToCwd := make(map[string]string)
	for _, s := range snaps {
		if s.Task.Archived || s.Task.ID == "" {
			continue
		}
		if m.hqRootID(s.Task.ID) == s.Task.ID && s.Task.Cwd != "" {
			cwd := hq.ProjectRoot(s.Task.Cwd)
			if it := ensure(cwd); it != nil {
				if it.rootID == "" || filepath.Clean(s.Task.Cwd) == cwd {
					it.rootID = s.Task.ID
				}
				rootToCwd[s.Task.ID] = cwd
			}
		}
	}

	// Roll up HQ + worker status into each HQ folder entry.
	for _, s := range snaps {
		if s.Task.Archived || s.Task.ID == "" {
			continue
		}
		root := m.hqRootID(s.Task.ID)
		if root == "" {
			continue
		}
		cwd, ok := rootToCwd[root]
		if !ok {
			if root == activeRootID && activeCwd != "" {
				cwd = activeCwd
			} else {
				continue
			}
		}
		it := byCwd[cwd]
		if it == nil {
			continue
		}
		if s.Task.ID != root {
			it.workers++
		}
		working := s.Task.State == core.StateRunning || countRunningSubagents(s.Subagents) > 0 || len(s.BgTasks) > 0
		unread, needsReply := false, false
		if !working && !s.IsEmpty() && s.Task.State != core.StateNeedsInput {
			unread, needsReply = m.sessionUnreadOrQuestionWithMeta(s, metaFor)
		}
		blocked := s.Task.State == core.StateNeedsInput || s.Task.State == core.StateError || needsReply
		switch {
		case blocked:
			it.blocked++
		case working:
			it.working++
		case unread:
			it.unread++
		}
		if ts := s.LastMessageAt; ts.After(it.latest) {
			it.latest = ts
		}
		if ts := s.Task.UpdatedAt; ts.After(it.latest) {
			it.latest = ts
		}
	}

	// 2. Include other local project folders from regular tasks & discovered sessions
	// so the user can switch straight into any project's HQ without visiting Catalog.
	for _, s := range snaps {
		if s.Task.Archived || s.Task.Cwd == "" || m.hqRootID(s.Task.ID) != "" {
			continue
		}
		if expiredCatalogScratch(s.Task.Cwd) {
			continue
		}
		dir := projectRootForTab(s.Task.Cwd)
		if it := ensure(dir); it != nil {
			if ts := s.LastMessageAt; ts.After(it.latest) {
				it.latest = ts
			}
			if ts := s.Task.UpdatedAt; ts.After(it.latest) {
				it.latest = ts
			}
		}
	}
	for _, ds := range nativeSessions {
		if ds.Cwd == "" || expiredCatalogScratch(ds.Cwd) {
			continue
		}
		dir := projectRootForTab(ds.Cwd)
		if it := ensure(dir); it != nil {
			if ds.UpdatedAt.After(it.latest) {
				it.latest = ds.UpdatedAt
			}
		}
	}
	if m.hqFoldersShowArchived {
		for dir := range archived {
			ensure(dir)
		}
	}

	out := make([]hqFolderItem, 0, len(byCwd))
	for _, it := range byCwd {
		out = append(out, *it)
	}

	// Compute crisp folder labels, disambiguating collisions with parent/base
	// and tagging worktree HQs with ⑂.
	baseFor := func(p string) string {
		short := shortenPath(p)
		if short == "~" || short == "/" || short == "" {
			return short
		}
		base := filepath.Base(short)
		if strings.Contains(p, "/worktrees/") && projectRootForTab(p) != p {
			return "⑂ " + base
		}
		return base
	}
	counts := make(map[string]int, len(out))
	for i := range out {
		out[i].label = baseFor(out[i].cwd)
		counts[out[i].label]++
	}
	for i := range out {
		if counts[out[i].label] > 1 {
			parent := filepath.Base(filepath.Dir(out[i].cwd))
			if parent != "" && parent != "." && parent != "/" {
				out[i].label = parent + "/" + out[i].label
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.archived != b.archived {
			return !a.archived
		}
		if a.pinned != b.pinned {
			return a.pinned
		}
		if a.pinned {
			if !a.pinnedAt.Equal(b.pinnedAt) {
				return a.pinnedAt.Before(b.pinnedAt)
			}
			return a.cwd < b.cwd
		}
		if !a.latest.Equal(b.latest) {
			return a.latest.After(b.latest)
		}
		if (a.rootID != "") != (b.rootID != "") {
			return a.rootID != ""
		}
		if a.label != b.label {
			return a.label < b.label
		}
		return a.cwd < b.cwd
	})
	return out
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
	// A topic can also link to a session that was started separately.
	var linkedIDs []string
	seenLink := make(map[string]bool)
	for _, topic := range topics {
		for _, id := range topic.TaskIDs {
			if id != "" && byID[id] == nil && m.hqRootID(id) == "" && !seenLink[id] {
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
				byID[snap.Task.ID] = &it
			}
		}
	}
	nodes := []hqSideNode{{kind: hqNodeHQ, key: hqSessionKey(rootID, rootID), session: &items[0]}}
	assigned := make(map[string]bool)
	done, number := 0, 0
	hasEntries := false
	for _, topic := range topics {
		hasEntries = hasEntries || topic.EntryCount > 0
		var agents []*hqSessionItem
		for _, id := range topic.TaskIDs {
			if it := byID[id]; it != nil {
				agents = append(agents, it)
			}
		}
		if topic.Status == core.HQTopicDone && len(agents) == 0 {
			done++
			continue
		}
		sort.SliceStable(agents, func(i, j int) bool {
			return hqSessionNewer(agents[i].snap, agents[j].snap)
		})
		live := buildHQTopicItem(topic, agents)
		live.elapsed = hqCompactAge(topic.UpdatedAt, m.currentNow())
		nodes = append(nodes, hqSideNode{kind: hqNodeTopic, key: "topic:" + topic.Slug, topic: &live})
		parent := len(nodes) - 1
		for _, agent := range agents {
			id := agent.snap.Task.ID
			if assigned[id] {
				continue
			}
			assigned[id] = true
			number++
			nodes = append(nodes, hqSideNode{kind: hqNodeAgent, key: hqSessionKey(rootID, id), session: agent, topic: &live, number: number})
		}
		if parent < len(nodes)-1 {
			nodes[len(nodes)-1].lastChild = true
		}
	}
	for i := 1; i < len(items); i++ {
		agent := &items[i]
		id := agent.snap.Task.ID
		if !assigned[id] {
			number++
			nodes = append(nodes, hqSideNode{kind: hqNodeAgent, key: hqSessionKey(rootID, id), session: agent, number: number})
		}
	}
	if done > 0 || hasEntries || len(m.mgr.ListHQEntries(project, "", 1)) > 0 || hq.HasHistory(m.mgr, rootID) {
		nodes = append(nodes, hqSideNode{kind: hqNodeHistory, key: "history", doneTopics: done})
	}
	return nodes
}

func hqOneLine(text string) string {
	return stripTerminalControl(strings.Join(strings.Fields(text), " "))
}

func buildHQTopicItem(topic core.HQTopic, agents []*hqSessionItem) hqTopicItem {
	it := hqTopicItem{HQTopic: topic, agents: agents, state: hqTopicState(topic.Status)}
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

func (m *Model) hqProjectLabel(rootID string) string {
	if m.mgr == nil || rootID == "" {
		return ""
	}
	if s, ok := m.mgr.SnapshotMeta(rootID); ok {
		dir := s.Task.Cwd
		if dir != "" {
			base := filepath.Base(shortenPath(dir))
			if base != "" && base != "." && base != "/" {
				return base
			}
		}
		if name := strings.TrimSpace(s.Task.Name); name != "" {
			return name
		}
	}
	return ""
}

func (m *Model) focusHQSide() {
	rootID := m.activeHQRootID()
	if rootID == "" {
		return
	}
	nodes := m.hqSideNodes(rootID)
	m.closeHQFolders()
	m.hqSideFocused = true
	if !m.hqSplitActive() {
		m.hqDrawerOpen = true
	}
	m.hqSelectionKey = hqSessionKey(rootID, m.activeTaskID)
	m.syncHQCursor(nodes)
}

func (m *Model) focusHQFolders() {
	rootID := m.activeHQRootID()
	if rootID == "" {
		return
	}
	folders := m.hqFolderItems(rootID)
	m.hqSideFocused = false
	m.hqDrawerOpen = false
	m.hqFoldersFocused = true
	if !m.hqFoldersSplitActive() {
		m.hqFoldersDrawerOpen = true
	}
	if s, ok := m.mgr.SnapshotMeta(rootID); ok && s.Task.Cwd != "" {
		m.hqFoldersSelectionCwd = hq.ProjectRoot(s.Task.Cwd)
	}
	m.syncHQFoldersCursor(folders)
}

func (m *Model) closeHQFolders() {
	m.hqFoldersFocused = false
	m.hqFoldersDrawerOpen = false
	m.hqFolderNewMode, m.hqFolderNewBuf = false, nil
}

func (m *Model) selectHQFolder(items []hqFolderItem, index int) {
	if len(items) == 0 {
		m.hqFoldersCursor, m.hqFoldersSelectionCwd = 0, ""
		return
	}
	m.hqFoldersCursor = min(max(0, index), len(items)-1)
	m.hqFoldersSelectionCwd = items[m.hqFoldersCursor].cwd
}

func (m *Model) syncHQFoldersCursor(items []hqFolderItem) {
	for i, it := range items {
		if it.cwd == m.hqFoldersSelectionCwd {
			m.selectHQFolder(items, i)
			return
		}
	}
	for i, it := range items {
		if it.active {
			m.selectHQFolder(items, i)
			return
		}
	}
	m.selectHQFolder(items, 0)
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
	m.hqSideFocused, m.hqDrawerOpen = false, false
	m.closeHQFolders()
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
	rootID := m.activeHQRootID()
	nodes := m.hqSideNodes(rootID)
	if len(nodes) == 0 {
		m.hqSideFocused, m.hqDrawerOpen = false, false
		return m, nil
	}
	m.syncHQCursor(nodes)
	node := nodes[m.hqSideCursor]
	key := msg.String()
	switch key {
	case "ctrl+c":
		return m.onChatCtrlCIdle()
	case "esc", "left", "h", "tab", "shift+tab":
		m.hqSideFocused, m.hqDrawerOpen = false, false
	case "q", "ctrl+\\":
		if m.hqSplitActive() {
			m.showSidebar = false
		}
		m.hqSideFocused, m.hqDrawerOpen = false, false
	case "ctrl+p":
		return m, m.returnToCatalog()
	case "?":
		m.hqSideFocused, m.hqDrawerOpen = false, false
		m.openHelp(modeChat)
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

func (m *Model) updateHQFoldersFocus(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rootID := m.activeHQRootID()
	if rootID == "" {
		m.closeHQFolders()
		return m, nil
	}
	if m.hqFolderNewMode {
		return m, m.updateHQFolderNew(msg)
	}
	key := msg.String()
	switch key {
	case "ctrl+c":
		return m.onChatCtrlCIdle()
	case "esc", "right", "l", "tab", "shift+tab":
		m.closeHQFolders()
		return m, nil
	case "ctrl+\\", "q":
		if m.hqFoldersSplitActive() {
			m.showSidebar = false
		}
		m.closeHQFolders()
		return m, nil
	case "ctrl+p":
		return m, m.returnToCatalog()
	case "?":
		m.closeHQFolders()
		m.openHelp(modeChat)
		return m, nil
	case "+", "ctrl+n":
		m.hqFolderNewMode = true
		m.hqFolderNewBuf = []rune(m.resolveNewFolderCandidate(""))
		return m, nil
	case "a":
		m.hqFoldersShowArchived = !m.hqFoldersShowArchived
		m.syncHQFoldersCursor(m.hqFolderItems(rootID))
		return m, nil
	}

	items := m.hqFolderItems(rootID)
	m.syncHQFoldersCursor(items)
	if len(items) == 0 {
		return m, nil
	}
	cursor := m.hqFoldersCursor
	target := items[cursor]
	switch key {
	case "up", "k":
		m.selectHQFolder(items, cursor-1)
	case "down", "j":
		m.selectHQFolder(items, cursor+1)
	case "home", "g":
		m.selectHQFolder(items, 0)
	case "end", "G":
		m.selectHQFolder(items, len(items)-1)
	case "enter", "o", " ":
		return m, m.openHQFolder(target.cwd)
	case "*", "P":
		m.toggleHQFolderPin(target.cwd)
	case "-", "H":
		return m, m.toggleHQFolderArchive(rootID, target, cursor)
	case "b":
		for step := 1; step <= len(items); step++ {
			idx := (cursor + step) % len(items)
			if !items[idx].archived && items[idx].blocked > 0 {
				m.selectHQFolder(items, idx)
				return m, nil
			}
		}
		m.setToast("No blocked HQ folders")
		return m, nil
	}
	return m, nil
}

func (m *Model) toggleHQFolderPin(cwd string) {
	m.toggleFolderPin(cwd)
	m.hqFoldersSelectionCwd = cwd
	m.syncHQFoldersCursor(m.hqFolderItems(m.activeHQRootID()))
}

func (m *Model) toggleHQFolderArchive(rootID string, target hqFolderItem, cursor int) tea.Cmd {
	archived := m.toggleFolderArchive(target.cwd)
	items := m.hqFolderItems(rootID)
	if !archived || m.hqFoldersShowArchived {
		m.syncHQFoldersCursor(items)
		return nil
	}
	if target.active {
		for _, folder := range items {
			if info, err := os.Stat(folder.cwd); err == nil && info.IsDir() {
				return m.openHQFolder(folder.cwd)
			}
		}
	}
	m.selectHQFolder(items, cursor)
	return nil
}

func (m *Model) openHQFolder(cwd string) tea.Cmd {
	if inArchivedFolder(cwd, m.mgr.ArchivedFolders()) {
		m.toggleFolderArchive(cwd)
	}
	m.hqFoldersSelectionCwd = cwd
	m.closeHQFolders()
	return m.openHQ(cwd)
}

func (m *Model) updateHQFolderNew(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.hqFolderNewMode, m.hqFolderNewBuf = false, nil
	case "enter":
		path := strings.TrimSpace(string(m.hqFolderNewBuf))
		if path == "" {
			m.setErrorToast("Enter a folder path")
			return nil
		}
		dir, err := filepath.Abs(core.ExpandHome(m.resolveNewFolderCandidate(path)))
		if err != nil || !m.matchesScopeDir(dir) {
			m.setErrorToast("Choose a folder in this window")
			return nil
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			m.setErrorToast("Create folder error: " + err.Error())
			return nil
		}
		return m.openHQFolder(dir)
	default:
		m.hqFolderNewBuf = editLineBuf(m.hqFolderNewBuf, msg)
	}
	return nil
}

func (m *Model) handleHQMouse(msg tea.MouseMsg) (bool, tea.Cmd) {
	if !m.inHQChat() {
		return false, nil
	}
	// Wheel scrolling inside the HQ folders pane/drawer or right HQ pane/drawer.
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		if m.inHQFoldersRect(msg.X, msg.Y) {
			rootID := m.activeHQRootID()
			items := m.hqFolderItems(rootID)
			if len(items) > 0 {
				m.syncHQFoldersCursor(items)
				delta := 1
				if msg.Button == tea.MouseButtonWheelUp {
					delta = -1
				}
				m.selectHQFolder(items, m.hqFoldersCursor+delta)
			}
			return true, nil
		}
		if m.inHQSideRect(msg.X, msg.Y) {
			nodes := m.hqSideNodes(m.activeHQRootID())
			m.syncHQCursor(nodes)
			delta := 1
			if msg.Button == tea.MouseButtonWheelUp {
				delta = -1
			}
			m.selectHQNode(nodes, m.hqSideCursor+delta)
			return true, nil
		}
		return false, nil
	}

	if msg.Action != tea.MouseActionPress {
		return false, nil
	}
	if msg.Button == tea.MouseButtonRight && m.inHQFoldersRect(msg.X, msg.Y) {
		for _, hit := range m.hqFoldersRows {
			if msg.Y >= hit.yStart && msg.Y <= hit.yEnd {
				m.toggleHQFolderPin(hit.cwd)
				return true, nil
			}
		}
	}
	if msg.Button != tea.MouseButtonLeft {
		return false, nil
	}

	// Clicking "Ctrl+P catalog" in the center header switches cleanly from HQ to Catalog.
	if msg.Y == 0 && m.hqCatalogPillEndX >= m.hqCatalogPillX && msg.X >= m.hqCatalogPillX && msg.X <= m.hqCatalogPillEndX {
		return true, m.returnToCatalog()
	}

	// Medium/narrow mode: clicking the folder badge toggles the HQ folders drawer.
	if m.hqFolderBadgeY >= 0 && msg.Y == m.hqFolderBadgeY && msg.X >= m.hqFolderBadgeX && msg.X <= m.hqFolderBadgeEndX {
		if m.hqFoldersDrawerOpen || m.hqFoldersFocused {
			m.closeHQFolders()
		} else {
			m.focusHQFolders()
		}
		return true, nil
	}

	// Narrow mode: clicking the top-divider HQ status badge toggles the HQ drawer.
	if m.hqBadgeY >= 0 && msg.Y == m.hqBadgeY && msg.X >= m.hqBadgeX && msg.X <= m.hqBadgeEndX {
		if m.hqDrawerOpen {
			m.hqDrawerOpen = false
			m.hqSideFocused = false
		} else {
			m.focusHQSide()
		}
		return true, nil
	}

	if m.inHQFoldersRect(msg.X, msg.Y) {
		for _, hit := range m.hqFoldersRows {
			if msg.Y >= hit.yStart && msg.Y <= hit.yEnd {
				return true, m.openHQFolder(hit.cwd)
			}
		}
		m.hqFoldersFocused = true
		m.hqSideFocused = false
		return true, nil
	}

	// Clicking inside the HQ side pane (split or narrow drawer).
	if m.inHQSideRect(msg.X, msg.Y) {
		for _, hit := range m.hqSideRows {
			if msg.Y < hit.yStart || msg.Y > hit.yEnd {
				continue
			}
			rootID := m.activeHQRootID()
			nodes := m.hqSideNodes(rootID)
			for i, node := range nodes {
				if node.key != hit.key {
					continue
				}
				if node.kind != hqNodeTopic || (m.hqSideFocused && m.hqSelectionKey == node.key) {
					return true, m.openHQSideNode(rootID, node)
				}
				m.closeHQFolders()
				m.hqSideFocused = true
				m.selectHQNode(nodes, i)
				return true, nil
			}
			return true, nil
		}
		m.hqSideFocused = true
		m.closeHQFolders()
		return true, nil
	}

	// Clicking outside the HQ panes returns focus to chat (and closes drawers).
	if m.hqSideFocused || m.hqDrawerOpen || m.hqFoldersFocused || m.hqFoldersDrawerOpen {
		m.hqSideFocused = false
		m.hqDrawerOpen = false
		m.closeHQFolders()
	}
	return false, nil
}

// --- Catalog integration helpers for HQ ---

// openHQFromCatalog switches from Catalog mode into HQ mode for the selected project
// (normalizing worktrees to their project root, or jumping to a blocked/active HQ).
func (m *Model) openHQFromCatalog(flat []catalogEntry) tea.Cmd {
	if m.browsingPeerHost() || isPeerCatalogFolder(m.catalogFolder) {
		m.setToast("Choose This host to open a local project HQ")
		return nil
	}
	if m.catalogFolder != "" && !isVirtualFolderTab(m.catalogFolder) {
		return m.openHQ(hq.ProjectRoot(m.catalogFolder))
	}
	if m.catalogCursor >= 0 && m.catalogCursor < len(flat) {
		sel := flat[m.catalogCursor]
		if sel.RemoteTaskID != "" {
			m.setToast("Select a local session to open HQ")
			return nil
		}
		if id := m.hqRootID(sel.TaskID); id != "" {
			return m.jumpToHQTask(id)
		}
		if !sel.isToggleRow() && sel.Cwd != "" {
			return m.openHQ(hq.ProjectRoot(sel.Cwd))
		}
	}
	if m.scopeDir != "" {
		return m.openHQ(m.scopeDir)
	}
	// If no regular session is highlighted (e.g. only HQ sessions exist), jump to
	// the first blocked HQ or the most recent active HQ.
	folders := m.hqFolderItems("")
	for _, f := range folders {
		if f.blocked > 0 && f.rootID != "" {
			return m.jumpToHQTask(f.rootID)
		}
	}
	for _, f := range folders {
		if f.rootID != "" {
			return m.jumpToHQTask(f.rootID)
		}
	}
	return m.openHQ("")
}
