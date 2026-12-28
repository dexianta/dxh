package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

const hqHistoryLimit = 100

type hqSearch struct {
	rootID       string
	lineageTasks map[string]bool
	project      string
	records      []hq.Record
	query        []rune
	hits         []hqHistoryMatch
	cursor       int
	detailScroll int
	detailRows   int
}

type hqHistoryMatch struct {
	topic   *core.HQTopic
	entries []core.HQTopicEntry
	entry   *core.HQTopicEntry
	legacy  *hq.Record
}

func (m *Model) clearHQ(root string) {
	snap, ok := m.mgr.Snapshot(root)
	if !ok {
		m.setErrorToast("Main thread unavailable")
		return
	}
	workers := hq.ChildWorkers(root, m.mgr.SortedSnapshots(), nil)
	// Use the thread history store for reversible clears. The full backend also
	// implements TopicStore, which would publish these excerpts to linked Topics.
	store := struct{ hq.Store }{m.mgr}
	hidden, err := hq.Clear(store, snap, workers, m.hqCleared)
	if err != nil {
		m.setErrorToast(hqErrorMessage(err))
		return
	}
	if len(hidden) == 0 {
		m.setToast("No completed work to clear")
		return
	}
	if m.hqCleared == nil {
		m.hqCleared = make(map[string]time.Time)
	}
	for id, at := range hidden {
		m.hqCleared[id] = at
	}
	m.resetHQViewport()
	m.setToast("View cleared · /topics history to search · /restore to undo")
}

func (m *Model) resetHQViewport() {
	m.tlCache = timelineRenderCache{}
	m.scrollFromBottom, m.hqSideScroll = 0, 0
	m.scrollAnchorTaskID = ""
	m.hqSelectionKey = hqSessionKey(m.activeThreadRootID(), m.activeTaskID)
}

func (m *Model) threadClearedIDs(root string) []string {
	snaps := m.mgr.SortedSnapshots()
	parents := manager.SubagentParents(snaps)
	var ids []string
	for id := range m.hqCleared {
		if hq.ThreadRoot(id, snaps, parents) == root {
			ids = append(ids, id)
		}
	}
	return ids
}

func (m *Model) threadViewCommand(snap manager.TaskSnapshot, action, arg string) tea.Cmd {
	root := m.threadRootID(snap.Task.ID)
	if action == "restore" {
		if arg != "" {
			m.setToast("Usage · /restore")
			return nil
		}
		for _, id := range m.threadClearedIDs(root) {
			delete(m.hqCleared, id)
		}
		m.resetHQViewport()
		m.setToast("View restored")
		return nil
	}
	if snap.Task.ParentTaskID != "" || root != snap.Task.ID || (arg != "" && arg != "--fresh") {
		m.setToast("Use /clear or /clear --fresh from Main")
		return nil
	}
	if arg == "" {
		m.clearHQ(root)
		return nil
	}
	cleared := m.threadClearedIDs(root)
	id, err := m.mgr.ClearHQFresh(root, m.hqCleared)
	if err != nil {
		m.setErrorToast(hqErrorMessage(err))
		return nil
	}
	for _, clearedID := range cleared {
		delete(m.hqCleared, clearedID)
	}
	cmd := m.jumpToThreadTask(id)
	m.resetHQViewport()
	m.setToast("Fresh thread ready · /topics history to search")
	return cmd
}

type topicsRefreshDoneMsg struct {
	hostSeq int
	updated int
	err     error
}

func (m *Model) topicsCommand(snap manager.TaskSnapshot, args string) tea.Cmd {
	fields := strings.Fields(args)
	if len(fields) == 0 {
		m.selectHQTab(hqTabTopics)
		return nil
	}
	project := snap.ProjectRoot
	if project == "" {
		project = hq.ProjectRoot(snap.Task.Cwd)
	}
	action, arg := fields[0], strings.Join(fields[1:], " ")
	switch action {
	case "history":
		m.openHQHistory(m.threadRootID(snap.Task.ID), arg)
	case "add":
		if len(fields) < 2 || core.NormalizeHQTopicSlug(fields[1]) == "" {
			m.setToast("Usage · /topics add <slug> [title]")
			return nil
		}
		active := core.HQTopicActive
		patch := core.HQTopicPatch{ProjectRoot: project, Slug: fields[1], Status: &active, LinkTaskIDs: []string{snap.Task.ID}}
		if len(fields) > 2 {
			title := strings.Join(fields[2:], " ")
			patch.Title = &title
		}
		topic, err := m.mgr.UpsertHQTopic(patch)
		if err != nil {
			m.setErrorToast(hqErrorMessage(err))
			return nil
		}
		m.selectHQTab(hqTabTopics)
		m.hqSelectionKey = "topic:" + topic.Slug
	case "refresh":
		return m.startTopicsRefreshCmd(project)
	case "auto":
		sub := "status"
		if len(fields) >= 2 {
			sub = strings.ToLower(fields[1])
		}
		switch sub {
		case "status":
			state := "on"
			if strings.EqualFold(strings.TrimSpace(m.mgr.Setting(manager.TopicsAutoMonitorSetting)), "off") {
				state = "off"
			}
			m.setToast("Background Topic Monitor: " + state + " · /topics auto on|off|now")
		case "on", "off":
			if err := m.mgr.SaveSetting(manager.TopicsAutoMonitorSetting, sub); err != nil {
				m.setErrorToast(err.Error())
				return nil
			}
			m.setToast("Background Topic Monitor turned " + sub)
		case "now", "run", "refresh":
			return m.startTopicsRefreshCmd(project)
		default:
			m.setToast("Usage · /topics auto [on|off|now]")
		}
	case "clear", "restore":
		return m.threadViewCommand(snap, action, arg)
	default:
		m.setToast("Usage · /topics [history [query] | add <slug> [title] | auto [on|off|now]]")
	}
	return nil
}

func (m *Model) startTopicsRefreshCmd(project string) tea.Cmd {
	m.setToast("◈ Summarizing project topics in background…")
	mgr := m.mgr
	seq := m.hostSwitchSeq
	return func() tea.Msg {
		n, err := mgr.RefreshHQTopics(project)
		return topicsRefreshDoneMsg{hostSeq: seq, updated: n, err: err}
	}
}

func (m *Model) openHQHistory(root, query string) {
	snap, ok := m.mgr.SnapshotMeta(root)
	if !ok {
		m.setErrorToast("Main thread unavailable")
		return
	}
	records, err := hq.History(m.mgr, root)
	lineageTasks := map[string]bool{root: true}
	for _, record := range records {
		lineageTasks[record.ID] = true
	}
	project := snap.ProjectRoot
	if project == "" {
		project = hq.ProjectRoot(snap.Task.Cwd)
	}
	m.hqSearch = hqSearch{rootID: root, lineageTasks: lineageTasks, project: project, query: []rune(query), records: records}
	m.refreshHQHistory()
	m.blurHQSide()
	m.toast = ""
	m.prevMode, m.mode = modeChat, modeHQHistory
	if err != nil {
		m.setErrorToast("Could not load saved summaries")
	}
}

func (m *Model) refreshHQHistory() {
	h := &m.hqSearch
	query := strings.TrimSpace(string(h.query))
	var groups []core.HQSearchHit
	if query == "" {
		for _, topic := range m.mgr.ListHQTopics(h.project) {
			groups = append(groups, core.HQSearchHit{Topic: topic})
		}
		groups = append(groups, core.HQSearchHit{Entries: m.mgr.ListHQEntries(h.project, "", hqHistoryLimit)})
	} else {
		groups = m.mgr.SearchHQ(h.project, query, hqHistoryLimit)
		// A slug opens its ledger even when individual entries do not contain the slug.
		for i, hit := range groups {
			if hit.Topic.Slug != "" && strings.EqualFold(hit.Topic.Slug, query) {
				hit.Entries = m.mgr.ListHQEntries(h.project, hit.Topic.Slug, hqHistoryLimit)
				copy(groups[1:i+1], groups[:i])
				groups[0] = hit
				break
			}
		}
	}

	type outcome struct{ task, summary, request string }
	seen := make(map[outcome]bool)
	h.hits = nil
	for _, group := range groups {
		entries := m.hqHistoryLineage(group.Entries)
		var topic *core.HQTopic
		if group.Topic.Slug != "" {
			topic = &group.Topic
			h.hits = append(h.hits, hqHistoryMatch{topic: topic, entries: entries})
		}
		for i := range entries {
			entry := &entries[i]
			h.hits = append(h.hits, hqHistoryMatch{topic: topic, entry: entry, entries: entries})
			seen[outcome{entry.TaskID, hqOneLine(entry.Summary), hqOneLine(entry.Details)}] = true
		}
	}
	for _, r := range hq.Search(h.records, query) {
		summary, request := hqOneLine(r.Result), hqOneLine(r.Request)
		if summary == "" {
			summary, request = request, ""
		}
		if !seen[outcome{r.ID, summary, request}] {
			h.hits = append(h.hits, hqHistoryMatch{legacy: &r})
		}
	}
	h.cursor, h.detailScroll = 0, 0
}

func (m *Model) updateHQHistory(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	h := &m.hqSearch
	switch msg.String() {
	case "esc", "ctrl+c":
		m.mode = modeChat
	case "up":
		h.cursor, h.detailScroll = max(0, h.cursor-1), 0
	case "down":
		h.cursor, h.detailScroll = min(h.cursor+1, max(0, len(h.hits)-1)), 0
	case "pgup":
		h.detailScroll = max(0, h.detailScroll-max(1, h.detailRows-1))
	case "pgdown":
		h.detailScroll += max(1, h.detailRows-1)
	case "enter":
		if h.cursor < len(h.hits) {
			return m, m.openHQHistoryMatch(h.hits[h.cursor])
		}
	case "ctrl+d":
		if h.cursor < len(h.hits) && h.hits[h.cursor].topic != nil {
			t := h.hits[h.cursor].topic
			next := core.HQTopicDone
			if t.Status == core.HQTopicDone {
				next = core.HQTopicActive
			}
			if _, err := m.mgr.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: t.ProjectRoot, Slug: t.Slug, Status: &next}); err != nil {
				m.setErrorToast(hqErrorMessage(err))
			} else {
				m.setToast(fmt.Sprintf("%s · %s", hqOneLine(t.Title), next))
				m.refreshHQHistory()
			}
		}
	default:
		before := string(h.query)
		h.query = editLineBuf(h.query, msg)
		if string(h.query) != before {
			m.refreshHQHistory()
		}
	}
	return m, nil
}

// The project shares its topic ledger. Standalone clear records belong to
// the thread that saved them.
func (m *Model) hqHistoryLineage(entries []core.HQTopicEntry) []core.HQTopicEntry {
	var visible []core.HQTopicEntry
	for _, entry := range entries {
		if entry.TopicSlug == "" && entry.TaskID != "" && (entry.Kind == "clear" || entry.Kind == "worker") {
			if !m.hqSearch.lineageTasks[entry.TaskID] && m.threadRootID(entry.TaskID) != m.hqSearch.rootID {
				continue
			}
		}
		visible = append(visible, entry)
	}
	return visible
}

func (m *Model) hqHistoryEntries(hit hqHistoryMatch) []core.HQTopicEntry {
	if hit.topic != nil && len(hit.entries) == 0 && hit.topic.EntryCount > 0 {
		return m.hqHistoryLineage(m.mgr.ListHQEntries(m.hqSearch.project, hit.topic.Slug, hqHistoryLimit))
	}
	return hit.entries
}

func (m *Model) openHQHistoryMatch(hit hqHistoryMatch) tea.Cmd {
	var preferred string
	switch {
	case hit.entry != nil:
		preferred = hit.entry.TaskID
	case hit.legacy != nil:
		preferred = hit.legacy.ID
	}
	id := ""
	archivedID := preferred
	if preferred != "" {
		if s, ok := m.mgr.SnapshotMeta(preferred); ok && !s.Task.Archived {
			id = preferred
		}
	}
	if id == "" && hit.topic != nil {
		metaFor, now := m.sessionMetaLookup(), m.currentNow()
		var agents []*hqSessionItem
		seen := make(map[string]bool)
		add := func(taskID string) {
			if taskID == "" || seen[taskID] {
				return
			}
			seen[taskID] = true
			if s, ok := m.mgr.SnapshotMeta(taskID); ok && !s.Task.Archived {
				it := m.hqSessionItem(s, false, metaFor, now)
				agents = append(agents, &it)
			} else if archivedID == "" {
				archivedID = taskID
			}
		}
		for _, entry := range m.hqHistoryEntries(hit) {
			add(entry.TaskID)
		}
		if len(agents) == 0 {
			for _, taskID := range hit.topic.TaskIDs {
				add(taskID)
			}
		}
		if agent := urgentHQAgent(agents); agent != nil {
			id = agent.snap.Task.ID
		}
	}
	if id == "" {
		if archivedID != "" {
			m.setToast("Session archived · " + archivedID)
		} else {
			m.setToast("No sessions linked")
		}
		return nil
	}
	delete(m.hqCleared, id)
	cmd := m.jumpToThreadTask(id)
	m.resetHQViewport()
	return cmd
}

func (hit hqHistoryMatch) label() (title, summary string, at time.Time) {
	switch {
	case hit.entry != nil:
		e := hit.entry
		title = e.Actor
		if hit.topic != nil {
			title = hit.topic.Slug
		} else if title == "" {
			title = e.Kind
		}
		return title, e.Summary, e.CreatedAt
	case hit.legacy != nil:
		r := hit.legacy
		summary = r.Request
		if summary == "" {
			summary = r.Result
		}
		return r.Name, summary, r.At
	default:
		t := hit.topic
		title = t.Title
		if !strings.EqualFold(t.Title, t.Slug) {
			title += " / " + t.Slug
		}
		return title, buildHQTopicItem(*t, nil).summary, t.UpdatedAt
	}
}

func (m *Model) viewHQHistory() string {
	h := &m.hqSearch
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	width := max(1, m.width-4)
	lines := []string{
		"  " + styleBrand.Render(fmt.Sprintf("◈ TOPICS & HISTORY (%d)", len(h.hits))),
		"  / " + truncateLeft(hqOneLine(string(h.query)), max(1, m.width-5)) + "_",
		styleDivider.Render(strings.Repeat("─", m.width)),
	}
	if len(h.hits) == 0 {
		lines = append(lines, "  No topics or entries match.")
	} else {
		rows := min(8, max(1, (m.height-6)/2), len(h.hits))
		start := max(0, h.cursor-rows+1)
		for i, hit := range h.hits[start : start+rows] {
			title, summary, at := hit.label()
			icon := styleDim.Render("· ")
			if hit.topic != nil {
				icon = stateIcon(hqTopicSpinState(hqTopicState(hit.topic.Status)), nil)
			}
			if hit.entry != nil {
				icon = styleDim.Render("↳ ")
			}
			bar, textStyle := "  ", styleText
			if start+i == h.cursor {
				bar, textStyle = stylePromptCaret.Render("▸")+" ", styleSelectName
			}
			row := bar + icon + " "
			stamp := ""
			if !at.IsZero() && width >= 28 {
				stamp = "  " + at.Local().Format("Jan 02 15:04")
			}
			row += textStyle.Render(truncateDisplay(hqOneLine(title+" · "+summary), max(1, width-1-lipgloss.Width(stamp))))
			lines = append(lines, padStyledWidth(row, m.width-lipgloss.Width(stamp))+styleDim.Render(stamp))
		}
		lines = append(lines, styleDivider.Render(strings.Repeat("─", m.width)))
		detail := m.hqHistoryDetail(h.hits[h.cursor], width)
		h.detailRows = max(0, m.height-len(lines)-1)
		h.detailScroll = min(h.detailScroll, max(0, len(detail)-h.detailRows))
		end := min(len(detail), h.detailScroll+h.detailRows)
		lines = append(lines, detail[h.detailScroll:end]...)
	}
	for len(lines) < m.height-1 {
		lines = append(lines, "")
	}
	hint := "  ↑↓ select · Enter open session · PgUp/PgDn details · Esc back"
	if h.cursor < len(h.hits) && h.hits[h.cursor].topic != nil {
		if h.hits[h.cursor].topic.Status == core.HQTopicDone {
			hint = "  ↑↓ select · Enter open · Ctrl+D reopen · PgUp/PgDn details · Esc back"
		} else {
			hint = "  ↑↓ select · Enter open · Ctrl+D done · PgUp/PgDn details · Esc back"
		}
	}
	if m.toast != "" {
		hint = "  " + m.toast
	}
	lines = append(lines[:m.height-1], styleDim.Render(hint))
	for i, line := range lines {
		lines[i] = clipANSIWidth(line, m.width)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) hqHistoryDetail(hit hqHistoryMatch, width int) []string {
	var lines []string
	add := func(label, text string) {
		if text == "" {
			return
		}
		if label != "" {
			text = label + ": " + text
		}
		for _, paragraph := range strings.Split(text, "\n") {
			for _, line := range wrapPlain(stripTerminalControl(paragraph), width) {
				lines = append(lines, "  "+styleMuted.Render(line))
			}
		}
	}
	addEntry := func(entry core.HQTopicEntry) {
		label := entry.Kind
		if entry.Actor != "" {
			label = entry.Actor + " · " + label
		}
		if !entry.CreatedAt.IsZero() {
			label += " · " + entry.CreatedAt.Local().Format("Jan 02 15:04")
		}
		if entry.TaskID != "" {
			label += " · " + entry.TaskID
		}
		add(label, entry.Summary)
		add("", entry.Details)
	}
	if hit.legacy != nil {
		add("Summary", hit.legacy.Result)
		add("Request", hit.legacy.Request)
		return lines
	}
	if hit.entry != nil {
		addEntry(*hit.entry)
	}
	if t := hit.topic; t != nil {
		state := hqTopicSpinState(hqTopicState(t.Status))
		lines = append(lines, "  "+stateIcon(state, nil)+state.style().Render(" "+string(t.Status))+" · "+styleBold.Render(hqOneLine(t.Title))+" · "+t.Slug)
		add("Summary", t.Summary)
		add("Next", t.NextStep)
		for _, question := range t.OpenQuestions {
			add("Open question", question)
		}
		for _, decision := range t.Decisions {
			add("Decision", decision)
		}
		for _, ref := range t.Refs {
			add("Ref", ref)
		}
		entries := m.hqHistoryEntries(hit)
		entryCount := len(entries)
		if hit.entry != nil {
			entryCount--
		}
		if entryCount > 0 {
			lines = append(lines, "", "  "+styleSectionHead.Render(pluralize(entryCount, "ledger entry", "ledger entries")))
			for _, entry := range entries {
				if hit.entry == nil || entry.ID != hit.entry.ID {
					addEntry(entry)
				}
			}
		}
	}
	return lines
}

func (m *Model) visibleHQTimeline(snap manager.TaskSnapshot) manager.TaskSnapshot {
	// Hide only the rendered prefix. /find still searches the full session.
	if cutoff, ok := m.hqCleared[snap.Task.ID]; ok && snap.Task.ParentTaskID == "" {
		for len(snap.Timeline) > 0 && !snap.Timeline[0].Timestamp.After(cutoff) {
			snap.Timeline = snap.Timeline[1:]
		}
		snap.HasOlderHistory = false
		if len(snap.Timeline) == 0 && snap.Task.State == core.StateIdle {
			snap.Timeline = []manager.TimelineItem{{Kind: "system", Text: "View cleared · /topics history to search · /restore to show earlier work", Timestamp: cutoff}}
		}
	}
	return snap
}
