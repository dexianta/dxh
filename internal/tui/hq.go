package tui

import (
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
	taskID string
}

type hqFolderHitRow struct {
	yStart int
	yEnd   int
	cwd    string
}

type hqFolderItem struct {
	cwd      string
	label    string
	rootID   string // existing HQ coordinator ID for this folder, or "" if not yet opened
	active   bool
	pinned   bool
	pinnedAt time.Time
	blocked  int
	working  int
	unread   int
	workers  int
	latest   time.Time
}

type hqSessionItem struct {
	snap          manager.TaskSnapshot
	isCoordinator bool
	title         string
	provider      core.Harness
	working       bool
	unread        bool
	needsReply    bool
	failed        bool
	attn          attention
	summary       string
	elapsed       string
}

func (it hqSessionItem) blocked() bool {
	return it.snap.Task.State == core.StateNeedsInput || it.snap.Task.State == core.StateError || it.needsReply
}

func (it hqSessionItem) canClear() bool {
	return !it.working && !it.blocked() && hq.CanClear(it.snap)
}

func (m *Model) activeHQRootID() string {
	if m.mgr == nil || m.activeTaskID == "" {
		return ""
	}
	return m.hqRootID(m.activeTaskID)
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
		if w > 40 {
			w = 40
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

// hqFleetCounts aggregates blocked, working, unread and coordinator counts across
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
// folder with rolled-up HQ coordinator + worker status (no individual sessions or sub-agents).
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
		pinAt, isPin := pinned[dir]
		if !isPin {
			if root := projectRootForTab(dir); root == dir {
				pinAt, isPin = pinned[root]
			}
		}
		it := &hqFolderItem{
			cwd:      dir,
			active:   dir == activeCwd,
			pinned:   isPin,
			pinnedAt: pinAt,
		}
		byCwd[dir] = it
		return it
	}

	// 1. Always include the active HQ folder and every existing non-archived HQ coordinator folder,
	// normalized to project root so a repo and its worktrees appear once.
	if activeCwd != "" {
		if it := ensure(activeCwd); it != nil {
			it.rootID = activeRootID
			it.active = true
		}
	}
	rootToCwd := make(map[string]string)
	for _, s := range snaps {
		if s.Task.Archived || s.Task.ID == "" {
			continue
		}
		if m.hqRootID(s.Task.ID) == s.Task.ID && s.Task.Cwd != "" {
			cwd := hq.ProjectRoot(s.Task.Cwd)
			if cwd != activeCwd && inArchivedFolder(cwd, archived) {
				continue
			}
			if it := ensure(cwd); it != nil {
				if it.rootID == "" || filepath.Clean(s.Task.Cwd) == cwd {
					it.rootID = s.Task.ID
				}
				rootToCwd[s.Task.ID] = cwd
			}
		}
	}

	// Roll up HQ coordinator + worker status into each HQ folder entry.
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
		if expiredCatalogScratch(s.Task.Cwd) || inArchivedFolder(s.Task.Cwd, archived) {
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
		if ds.Cwd == "" || expiredCatalogScratch(ds.Cwd) || inArchivedFolder(ds.Cwd, archived) {
			continue
		}
		dir := projectRootForTab(ds.Cwd)
		if it := ensure(dir); it != nil {
			if ds.UpdatedAt.After(it.latest) {
				it.latest = ds.UpdatedAt
			}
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

// hqItems returns the ordered sessions belonging to HQ rootID: the coordinator
// first (index 0), followed by all non-archived delegated worker sessions sorted by
// last message time, newest first. Blockers remain reachable with b.
func (m *Model) hqItems(rootID string) []hqSessionItem {
	if m.mgr == nil || rootID == "" {
		return nil
	}
	snaps := m.mgr.SortedSnapshots()
	metaFor := m.sessionMetaLookup()
	now := m.currentNow()

	makeItem := func(s manager.TaskSnapshot, isCoord bool) hqSessionItem {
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
		title := strings.Join(strings.Fields(m.coordinatorTitle(s.Task)), " ")
		if title == "" {
			title = s.Task.ID
		}
		summary := hqSessionSummary(s, working, needsReply, unread)
		return hqSessionItem{
			snap:          s,
			isCoordinator: isCoord,
			title:         title,
			provider:      s.Task.ActiveHarness,
			working:       working,
			unread:        unread,
			needsReply:    needsReply,
			failed:        failed,
			attn:          attn,
			summary:       summary,
			elapsed:       childTaskElapsed(s, now),
		}
	}

	var coord *hqSessionItem
	var workers []hqSessionItem
	for _, s := range snaps {
		if s.Task.ID == rootID {
			if cutoff, ok := m.hqCleared[rootID]; ok && s.Task.State == core.StateIdle && !s.LastMessageAt.After(cutoff) {
				s.LastUser, s.LastAssistant, s.Summary = "", "", ""
			}
			it := makeItem(s, true)
			coord = &it
			continue
		}
		if s.Task.Archived || s.Task.ID == "" {
			continue
		}
		if m.hqRootID(s.Task.ID) == rootID {
			it := makeItem(s, false)
			if at, ok := m.hqCleared[s.Task.ID]; ok && s.Task.ID != m.activeTaskID && it.canClear() && !s.LastMessageAt.After(at) {
				continue
			}
			workers = append(workers, it)
		}
	}
	if coord == nil {
		if s, ok := m.mgr.SnapshotMeta(rootID); ok {
			it := makeItem(s, true)
			coord = &it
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
	if coord != nil {
		out = append(out, *coord)
	}
	out = append(out, workers...)
	return out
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
		if it.isCoordinator {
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
	items := m.hqItems(rootID)
	m.hqFoldersFocused = false
	m.hqFoldersDrawerOpen = false
	m.hqSideFocused = true
	if !m.hqSplitActive() {
		m.hqDrawerOpen = true
	}
	m.hqSelectionID = m.activeTaskID
	m.syncHQCursor(items)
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

func (m *Model) syncHQFoldersCursor(items []hqFolderItem) {
	m.hqFoldersCursor = 0
	for i, it := range items {
		if it.cwd == m.hqFoldersSelectionCwd {
			m.hqFoldersCursor = i
			return
		}
	}
	for i, it := range items {
		if it.active {
			m.hqFoldersCursor = i
			m.hqFoldersSelectionCwd = it.cwd
			return
		}
	}
}

// Track focus by ID when a change of state moves the selected row.
func (m *Model) syncHQCursor(items []hqSessionItem) {
	m.hqSideCursor = 0
	for i, it := range items {
		if it.snap.Task.ID == m.hqSelectionID {
			m.hqSideCursor = i
			return
		}
	}
}

func (m *Model) jumpToHQTask(taskID string) tea.Cmd {
	m.hqSideFocused = false
	m.hqDrawerOpen = false
	m.hqFoldersFocused = false
	m.hqFoldersDrawerOpen = false
	if taskID == "" {
		return nil
	}
	if taskID == m.activeTaskID {
		m.mode = modeChat
		return nil
	}
	return m.jumpToTask(taskID)
}

func (m *Model) returnToHQCoordinator() tea.Cmd {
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
	if rootID == "" {
		m.hqSideFocused = false
		m.hqDrawerOpen = false
		return m, nil
	}
	items := m.hqItems(rootID)
	if len(items) == 0 {
		m.hqSideFocused = false
		m.hqDrawerOpen = false
		return m, nil
	}
	m.syncHQCursor(items)
	defer func() { m.hqSelectionID = items[m.hqSideCursor].snap.Task.ID }()
	key := msg.String()
	switch key {
	case "ctrl+c":
		return m.onChatCtrlCIdle()
	case "esc", "left", "h", "tab", "shift+tab":
		m.hqSideFocused = false
		m.hqDrawerOpen = false
		return m, nil
	case "ctrl+\\":
		m.hqSideFocused = false
		if m.width < hqSplitMinWidth {
			m.hqDrawerOpen = false
		} else {
			m.showSidebar = false
		}
		return m, nil
	case "q":
		m.hqSideFocused = false
		if m.hqSplitActive() {
			m.showSidebar = false
		} else {
			m.hqDrawerOpen = false
		}
		return m, nil
	case "ctrl+p":
		m.hqSideFocused = false
		m.hqDrawerOpen = false
		return m, m.returnToCatalog()
	case "?":
		m.hqSideFocused = false
		m.hqDrawerOpen = false
		m.openHelp(modeChat)
		return m, nil
	case "up", "k":
		if m.hqSideCursor > 0 {
			m.hqSideCursor--
		}
		return m, nil
	case "down", "j":
		if m.hqSideCursor < len(items)-1 {
			m.hqSideCursor++
		}
		return m, nil
	case "home", "g":
		m.hqSideCursor = 0
		return m, nil
	case "end", "G":
		m.hqSideCursor = len(items) - 1
		return m, nil
	case "enter", "o", " ":
		target := items[m.hqSideCursor]
		return m, m.jumpToHQTask(target.snap.Task.ID)
	case "c", "0":
		return m, m.jumpToHQTask(rootID)
	case "b":
		// Jump cursor to the next blocked item in the HQ side list.
		for step := 1; step <= len(items); step++ {
			idx := (m.hqSideCursor + step) % len(items)
			if items[idx].blocked() {
				m.hqSideCursor = idx
				return m, nil
			}
		}
		m.setToast("No blocked HQ agents")
		return m, nil
	default:
		if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
			// 1..9 open worker #1..#9 directly (index 1..9 when coordinator is at index 0).
			idx := int(key[0] - '0')
			if idx < len(items) {
				m.hqSideCursor = idx
				return m, m.jumpToHQTask(items[idx].snap.Task.ID)
			}
		}
	}
	return m, nil
}

func (m *Model) updateHQFoldersFocus(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rootID := m.activeHQRootID()
	if rootID == "" {
		m.hqFoldersFocused = false
		m.hqFoldersDrawerOpen = false
		return m, nil
	}
	items := m.hqFolderItems(rootID)
	if len(items) == 0 {
		m.hqFoldersFocused = false
		m.hqFoldersDrawerOpen = false
		return m, nil
	}
	m.syncHQFoldersCursor(items)
	defer func() {
		if m.hqFoldersCursor >= 0 && m.hqFoldersCursor < len(items) {
			m.hqFoldersSelectionCwd = items[m.hqFoldersCursor].cwd
		}
	}()
	key := msg.String()
	switch key {
	case "ctrl+c":
		return m.onChatCtrlCIdle()
	case "esc", "right", "l", "tab", "shift+tab":
		m.hqFoldersFocused = false
		m.hqFoldersDrawerOpen = false
		return m, nil
	case "ctrl+\\":
		m.hqFoldersFocused = false
		if !m.hqFoldersSplitActive() {
			m.hqFoldersDrawerOpen = false
		} else {
			m.showSidebar = false
		}
		return m, nil
	case "q":
		m.hqFoldersFocused = false
		if m.hqFoldersSplitActive() {
			m.showSidebar = false
		} else {
			m.hqFoldersDrawerOpen = false
		}
		return m, nil
	case "ctrl+p":
		m.hqFoldersFocused = false
		m.hqFoldersDrawerOpen = false
		return m, m.returnToCatalog()
	case "?":
		m.hqFoldersFocused = false
		m.hqFoldersDrawerOpen = false
		m.openHelp(modeChat)
		return m, nil
	case "up", "k":
		if m.hqFoldersCursor > 0 {
			m.hqFoldersCursor--
		}
		return m, nil
	case "down", "j":
		if m.hqFoldersCursor < len(items)-1 {
			m.hqFoldersCursor++
		}
		return m, nil
	case "home", "g":
		m.hqFoldersCursor = 0
		return m, nil
	case "end", "G":
		m.hqFoldersCursor = len(items) - 1
		return m, nil
	case "enter", "o", " ":
		target := items[m.hqFoldersCursor]
		m.hqFoldersFocused = false
		m.hqFoldersDrawerOpen = false
		return m, m.openHQ(target.cwd)
	case "b":
		for step := 1; step <= len(items); step++ {
			idx := (m.hqFoldersCursor + step) % len(items)
			if items[idx].blocked > 0 {
				m.hqFoldersCursor = idx
				return m, nil
			}
		}
		m.setToast("No blocked HQ folders")
		return m, nil
	}
	return m, nil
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
				if msg.Button == tea.MouseButtonWheelUp {
					m.hqFoldersCursor = max(0, m.hqFoldersCursor-1)
				} else {
					m.hqFoldersCursor = min(len(items)-1, m.hqFoldersCursor+1)
				}
				m.hqFoldersSelectionCwd = items[m.hqFoldersCursor].cwd
			}
			return true, nil
		}
		if m.inHQSideRect(msg.X, msg.Y) {
			rootID := m.activeHQRootID()
			items := m.hqItems(rootID)
			if len(items) > 0 {
				m.syncHQCursor(items)
				if msg.Button == tea.MouseButtonWheelUp {
					m.hqSideCursor = max(0, m.hqSideCursor-1)
				} else {
					m.hqSideCursor = min(len(items)-1, m.hqSideCursor+1)
				}
				m.hqSelectionID = items[m.hqSideCursor].snap.Task.ID
			}
			return true, nil
		}
		return false, nil
	}

	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return false, nil
	}

	// Clicking "Ctrl+P catalog" in the center header switches cleanly from HQ to Catalog.
	if msg.Y == 0 && m.hqCatalogPillEndX >= m.hqCatalogPillX && msg.X >= m.hqCatalogPillX && msg.X <= m.hqCatalogPillEndX {
		return true, m.returnToCatalog()
	}

	// Medium/narrow mode: clicking the folder badge toggles the HQ folders drawer.
	if m.hqFolderBadgeY >= 0 && msg.Y == m.hqFolderBadgeY && msg.X >= m.hqFolderBadgeX && msg.X <= m.hqFolderBadgeEndX {
		if m.hqFoldersDrawerOpen {
			m.hqFoldersDrawerOpen = false
			m.hqFoldersFocused = false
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

	// Clicking inside the HQ folders pane or drawer opens that folder's HQ.
	if m.inHQFoldersRect(msg.X, msg.Y) {
		for _, hit := range m.hqFoldersRows {
			if msg.Y >= hit.yStart && msg.Y <= hit.yEnd {
				m.hqFoldersSelectionCwd = hit.cwd
				m.hqFoldersFocused = false
				m.hqFoldersDrawerOpen = false
				return true, m.openHQ(hit.cwd)
			}
		}
		m.hqFoldersFocused = true
		m.hqSideFocused = false
		return true, nil
	}

	// Clicking inside the HQ side pane (split or narrow drawer).
	if m.inHQSideRect(msg.X, msg.Y) {
		for _, hit := range m.hqSideRows {
			if msg.Y >= hit.yStart && msg.Y <= hit.yEnd {
				m.hqSelectionID = hit.taskID
				return true, m.jumpToHQTask(hit.taskID)
			}
		}
		m.hqSideFocused = true
		m.hqFoldersFocused = false
		return true, nil
	}

	// Clicking outside the HQ panes returns focus to chat (and closes drawers).
	if m.hqSideFocused || m.hqDrawerOpen || m.hqFoldersFocused || m.hqFoldersDrawerOpen {
		m.hqSideFocused = false
		m.hqDrawerOpen = false
		m.hqFoldersFocused = false
		m.hqFoldersDrawerOpen = false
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
	// the first blocked HQ or the most recent active HQ coordinator.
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
