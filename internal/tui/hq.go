package tui

import (
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

// hqSplitMinWidth is the narrowest terminal width at which HQ renders the
// persistent side-by-side worker list next to chat. Below this width HQ uses
// the narrow fallback (persistent top status bar + toggleable HQ drawer).
const hqSplitMinWidth = 92

type hqHitRow struct {
	yStart int
	yEnd   int
	taskID string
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

func (m *Model) hqSideWidth() int {
	if !m.hqSplitActive() {
		return 0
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

func (m *Model) clearHQHitboxes() {
	m.hqSideX, m.hqSideEndX = 0, -1
	m.hqSideTopY, m.hqSideEndY = 0, -1
	m.hqSideRows = nil
	m.hqBadgeX, m.hqBadgeEndX, m.hqBadgeY = 0, -1, -1
}

func (m *Model) inHQSideRect(x, y int) bool {
	return m.hqSideEndX >= m.hqSideX && m.hqSideEndY >= m.hqSideTopY &&
		x >= m.hqSideX && x <= m.hqSideEndX && y >= m.hqSideTopY && y <= m.hqSideEndY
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
	m.hqSideFocused = true
	if !m.hqSplitActive() {
		m.hqDrawerOpen = true
	}
	m.hqSelectionID = m.activeTaskID
	m.syncHQCursor(items)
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

func (m *Model) handleHQMouse(msg tea.MouseMsg) (bool, tea.Cmd) {
	if !m.inHQChat() {
		return false, nil
	}
	// Wheel scrolling inside the HQ side pane or narrow drawer.
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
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

	// Clicking inside the HQ side pane (split or narrow drawer).
	if m.inHQSideRect(msg.X, msg.Y) {
		for _, hit := range m.hqSideRows {
			if msg.Y >= hit.yStart && msg.Y <= hit.yEnd {
				m.hqSelectionID = hit.taskID
				return true, m.jumpToHQTask(hit.taskID)
			}
		}
		m.hqSideFocused = true
		return true, nil
	}

	// Clicking outside the HQ side pane returns focus to chat (and closes narrow drawer).
	if m.hqSideFocused || m.hqDrawerOpen {
		m.hqSideFocused = false
		m.hqDrawerOpen = false
	}
	return false, nil
}

// --- Catalog integration helpers for HQ ---

// openHQFromCatalog resolves the selected project's folder in Catalog and calls openHQ(cwd).
func (m *Model) openHQFromCatalog(flat []catalogEntry) tea.Cmd {
	if m.browsingPeerHost() || isPeerCatalogFolder(m.catalogFolder) {
		m.setToast("Choose This host to open a local project HQ")
		return nil
	}
	// Use the actual working directory. A project tab may fold several
	// isolated worktrees under the same name.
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
			return m.openHQ(sel.Cwd)
		}
	}
	if m.scopeDir != "" {
		return m.openHQ(m.scopeDir)
	}
	if m.catalogFolder != "" && !isVirtualFolderTab(m.catalogFolder) {
		return m.openHQ(m.catalogFolder)
	}
	return m.openHQ("")
}
