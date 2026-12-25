package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

// renderHQChat adapts HQ dialog and the tabbed HQ | Notes panel to the available width.
// - Wide (>=92 cols): Center (dialog) | Right (tabbed HQ | Notes panel) + floating detail card
// - Narrow (<92 cols): Full-width dialog + persistent top strip + toggleable overlay drawer
func (m *Model) renderHQChat(snap manager.TaskSnapshot) string {
	spin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	rootID := m.activeHQRootID()
	m.clearHQHitboxes()
	m.sidebarRows, m.notesFloatRows = nil, nil
	m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = 0, -1, 0, -1
	m.tipX, m.tipEndX, m.tipTopY, m.tipEndY = 0, -1, 0, -1
	m.noteDelPopX, m.noteDelPopEndX, m.noteDelPopTopY, m.noteDelPopEndY = 0, -1, 0, -1
	m.noteDelYesY, m.noteDelNoY = -1, -1

	chatW, sideW := m.chatPaneWidth(), m.hqSideWidth()
	chat := m.renderChatMainPane(snap, chatW, spin)

	if sideW > 0 {
		m.hqDrawerOpen = false
		nodes, notes := m.hqSideNodes(rootID), m.hqProjectNotes(snap.Task.Cwd)
		m.hqSideX, m.hqSideEndX = chatW+1, chatW+sideW
		m.hqSideTopY, m.hqSideEndY = 0, m.height-1
		floating := chatW >= 34
		side := m.renderHQSidePane(rootID, snap, nodes, notes, sideW, m.height, m.hqSideX, 0, spin, floating)
		if floating {
			m.overlayHQDetailCard(chat, nodes, notes, chatW, spin)
		}

		divider := styleDivider
		if m.hqSideFocused {
			divider = stylePromptCaret
		}
		out := make([]string, m.height)
		for y := range out {
			var line string
			if y < len(chat) {
				line = chat[y]
			}
			sep := "│"
			if y == 1 {
				sep = "┼"
			}
			out[y] = padStyledWidth(clipANSIWidth(line, chatW), chatW) + divider.Render(sep) + side[y]
		}
		return strings.Join(out, "\n")
	}

	if len(chat) > 1 {
		line, x0, x1 := m.renderHQNarrowDivider(rootID, snap, m.width, spin)
		chat[1] = line
		if x1 >= x0 {
			m.hqBadgeX, m.hqBadgeEndX, m.hqBadgeY = x0, x1, 1
		}
	}
	if !m.showSidebar || (!m.hqDrawerOpen && !m.hqSideFocused) {
		return strings.Join(chat, "\n")
	}

	const top = 2
	end := min(m.chatComposerTopY-1, len(chat)-3)
	if m.chatProseEndY >= top {
		end = min(end, m.chatProseEndY)
	}
	height := end - top + 1
	width := min(m.width-2, 76)
	if height >= 5 && width >= 22 {
		m.hqDrawerOpen = true
		x := m.width - width - 1
		m.hqSideX, m.hqSideEndX = x, x+width-1
		m.hqSideTopY, m.hqSideEndY = top, end
		nodes, notes := m.hqSideNodes(rootID), m.hqProjectNotes(snap.Task.Cwd)
		rows := m.renderHQSidePane(rootID, snap, nodes, notes, width-2, height-2, x+1, top+1, spin, false)
		border := stylePromptCaret
		rule := strings.Repeat("─", width-2)
		chat[top] = overlayCenteredBox(chat[top], x, border.Render("╭"+rule+"╮"), m.width)
		for i, row := range rows {
			y := top + 1 + i
			bar := border.Render("│")
			chat[y] = overlayCenteredBox(chat[y], x, bar+row+bar, m.width)
		}
		chat[end] = overlayCenteredBox(chat[end], x, border.Render("╰"+rule+"╯"), m.width)
	} else {
		m.blurHQSide()
	}
	return strings.Join(chat, "\n")
}

func overlayCenteredBox(baseLine string, boxX int, boxLine string, totalWidth int) string {
	left := ""
	if boxX > 0 {
		left = clipANSIWidth(baseLine, max(0, boxX-1))
		if lw := lipgloss.Width(left); lw < boxX {
			left += strings.Repeat(" ", boxX-lw)
		}
	}
	combined := left + boxLine
	if rem := totalWidth - lipgloss.Width(combined); rem > 0 {
		combined += strings.Repeat(" ", rem)
	}
	return clipANSIWidth(combined, totalWidth)
}

func (m *Model) renderHQNarrowDivider(rootID string, snap manager.TaskSnapshot, width int, spin string) (string, int, int) {
	blocked, working, unread, workers := hqWorkerCounts(m.hqItems(rootID))
	parts := []string{stylePromptCaret.Render("◈ HQ")}
	if m.inHQWorker() {
		parts = append(parts, styleBold.Render(truncateDisplay(hqOneLine(snap.Task.Name), max(8, width/4))))
	} else {
		parts = append(parts, styleMuted.Render(pluralize(workers, "agent", "agents")))
	}
	if blocked > 0 {
		parts = append(parts, styleWarnBadge.Render(fmt.Sprintf("▲%d", blocked)))
	}
	if working > 0 {
		parts = append(parts, brailleSpinStyle(spin).Render(fmt.Sprintf("%s%d", spin, working)))
	} else if unread > 0 {
		parts = append(parts, styleUnreadBadge.Render(fmt.Sprintf("●%d", unread)))
	}
	parts = append(parts, styleDim.Render("→ panel"))
	label := " " + strings.Join(parts, styleDim.Render(" · ")) + " "
	if lipgloss.Width(label)+2 > width {
		label = " " + stylePromptCaret.Render("◈ HQ") + styleDim.Render(" → ")
	}
	if lipgloss.Width(label)+2 > width {
		return styleDivider.Render(strings.Repeat("─", width)), 0, -1
	}
	start := width - lipgloss.Width(label) - 1
	return styleDivider.Render(strings.Repeat("─", start)) + label + styleDivider.Render("─"), start, width - 2
}

func (m *Model) renderHQSideMetadata(rootID string, active manager.TaskSnapshot, nodes []hqSideNode, width int) []string {
	if width < 22 || len(nodes) == 0 {
		return nil
	}
	innerW := width - 2
	cwd := active.Task.Cwd
	project := hq.ProjectRoot(nodes[0].session.snap.Task.Cwd)
	if cwd == "" {
		cwd = project
	}
	path := shortenPath(cwd)
	if gs, ok := m.gitCache[cwd]; ok && gs.Branch != "" {
		branch := hqOneLine(gs.Branch)
		st := styleToolOK
		if gs.Dirty {
			branch += "*"
			st = styleWarnBadge
		}
		branch = truncateLeft(branch, innerW/2)
		path = styleDim.Render(truncateLeft(path, innerW-lipgloss.Width(branch)-3)) + styleDim.Render(" · ") + st.Render(branch)
	} else {
		path = styleDim.Render(truncateLeft(path, innerW))
	}
	lines := []string{" " + path, " " + renderHQSessionMetadata(active.Task, innerW)}

	var open, done, cleared int
	for _, node := range nodes {
		switch node.kind {
		case hqNodeTopic:
			if node.topic.Status == core.HQTopicDone {
				done++
			} else {
				open++
			}
		case hqNodeHistory:
			done += node.doneTopics
		}
	}
	for id := range m.hqCleared {
		if m.hqRootID(id) == rootID {
			cleared++
		}
	}
	var badges, compact []string
	add := func(n int, label, icon string, st lipgloss.Style) {
		if n > 0 {
			badges = append(badges, st.Render(fmt.Sprintf("%d %s", n, label)))
			compact = append(compact, st.Render(fmt.Sprintf("%s%d", icon, n)))
		}
	}
	add(open, "open", "◈", styleMuted)
	add(done, "done", "✓", styleMuted)
	add(cleared, "cleared", "↺", styleDim)
	if len(badges) > 0 {
		rollup := strings.Join(badges, styleDim.Render(" · "))
		if lipgloss.Width(rollup) > innerW {
			rollup = strings.Join(compact, " ")
		}
		lines = append(lines, " "+clipANSIWidth(rollup, innerW))
	}
	return append(lines, " "+styleDivider.Render(strings.Repeat("─", innerW)))
}

func renderHQSessionMetadata(task core.Task, width int) string {
	var parts []string
	sep := styleDim.Render(" · ")
	model, effort := displayModelEffort(task.ActiveHarness, task.Model, task.Effort)
	perm := styleDim.Render("auto")
	if task.PermissionMode == core.PermAsk {
		perm = styleWarnBadge.Render("ask")
	}
	if task.ActiveHarness != "" {
		parts = append(parts, harnessStyle(task.ActiveHarness).Render(string(task.ActiveHarness)))
	}
	if model != "" {
		suffix := ""
		if effort != "" {
			suffix = " (" + effort + ")"
		}
		modelW := width - lipgloss.Width(strings.Join(append(append([]string(nil), parts...), perm), sep)) - lipgloss.Width(sep+suffix)
		parts = append(parts, styleMuted.Render(truncateDisplay(hqOneLine(model), max(1, modelW))+suffix))
	}
	parts = append(parts, perm)
	return clipANSIWidth(strings.Join(parts, sep), width)
}

func (m *Model) renderHQSidePane(rootID string, active manager.TaskSnapshot, nodes []hqSideNode, notes []core.ParkedItem, width, height, x, y int, spin string, floating bool) []string {
	tabs := [2]string{"◈ HQ", fmt.Sprintf("Notes (%d)", len(notes))}
	header := " "
	m.hqTabY = y
	for i, label := range tabs {
		if i > 0 {
			header += styleDim.Render(" │ ")
		}
		m.hqTabStart[i] = x + lipgloss.Width(header)
		st := styleMuted
		if hqSideTab(i) == m.hqSideTab {
			st = styleUserLabel.Underline(true)
		}
		header += st.Render(label)
		m.hqTabEnd[i] = min(x+width, x+lipgloss.Width(header)) - 1
	}
	var blocked, running int
	for _, node := range nodes {
		if node.kind == hqNodeAgent && !node.session.linked {
			if node.session.blocked() {
				blocked++
			} else if node.session.working {
				running++
			}
		}
	}
	var badges []string
	if blocked > 0 {
		badges = append(badges, styleWarnBadge.Render(fmt.Sprintf("▲%d", blocked)))
	}
	if running > 0 {
		badges = append(badges, brailleSpinStyle(spin).Render(fmt.Sprintf("%s%d", spin, running)))
	}
	status := strings.Join(badges, " ")
	if status != "" && lipgloss.Width(header)+lipgloss.Width(status)+2 <= width {
		header = padStyledWidth(header, width-lipgloss.Width(status)-1) + status
	}

	divider := styleDivider
	if m.hqSideFocused {
		divider = stylePromptCaret
	}
	out := []string{header}
	if height > 1 {
		out = append(out, divider.Render(strings.Repeat("─", width)))
	}
	footerRows := 0
	if height >= 5 || (height == 4 && m.noteDelConfirmID != "") {
		footerRows = 2
	}
	bodyBudget := height - len(out) - footerRows
	var body []string
	hint := "→ focus · Ctrl+\\"
	if m.hqSideTab == hqTabHQ {
		if bodyBudget >= 14 {
			out = append(out, m.renderHQSideMetadata(rootID, active, nodes, width)...)
		}
		body, m.hqSideRows = m.renderHQListBody(nodes, active.Task.ID, width, height-footerRows-len(out), y+len(out), spin, !floating)
		if m.hqSideFocused {
			hint = "↑↓ · ↵ open · / hist · Tab"
			if m.hqSideCursor < len(nodes) && nodes[m.hqSideCursor].kind == hqNodeTopic {
				hint = "↵ open · s status · / · Tab"
			}
		} else if m.inHQWorker() {
			hint = "Esc HQ · → focus"
		}
	} else {
		body = m.renderHQNotesBody(notes, width, bodyBudget, x, y+len(out), floating)
		if m.hqSideFocused {
			hint = "↵ use · v view · e edit · d del"
			if len(notes) == 0 {
				hint = "n new note · Tab HQ · ← chat"
			}
		}
		if footerRows > 0 && m.noteDelConfirmID != "" {
			hint = "Delete?  y / n"
			m.noteDelYesY, m.noteDelNoY = y+height-1, y+height-1
			m.noteDelYesXStart = x + 1 + strings.Index(hint, "y /")
			m.noteDelYesXEnd = m.noteDelYesXStart
			m.noteDelNoXStart = m.noteDelYesXStart + 4
			m.noteDelNoXEnd = m.noteDelNoXStart
		}
	}
	out = append(out, body...)
	for len(out) < height-footerRows {
		out = append(out, "")
	}
	if footerRows > 0 {
		out = append(out, styleDivider.Render(strings.Repeat("─", width)), " "+styleDim.Render(truncateDisplay(hint, width-1)))
	}
	for i := range out {
		out[i] = padStyledWidth(clipANSIWidth(out[i], width), width)
	}
	return out
}

func (m *Model) renderHQListBody(nodes []hqSideNode, activeTaskID string, width, budget, top int, spin string, inspectInline bool) ([]string, []hqHitRow) {
	if budget < 1 {
		return nil, nil
	}
	if len(nodes) == 0 {
		return []string{" " + styleDim.Render("HQ unavailable")}, nil
	}
	m.syncHQCursor(nodes)
	if budget == 1 {
		node := nodes[m.hqSideCursor]
		row := renderHQSideRow(node, width, spin, activeTaskID, m.hqSideFocused, m.hqHoverKey == node.key, 0)
		return row, []hqHitRow{{yStart: top, yEnd: top, key: node.key}}
	}

	var inspect []string
	if inspectInline && m.hqSideFocused && budget >= 6 {
		inspect = renderHQSideInspect(nodes[m.hqSideCursor], width, min(10, max(4, budget/2)), spin)
	}
	listBudget := budget - len(inspect)
	// Keep HQ pinned and give every visible node a header before spending rows on details.
	capacity := listBudget - 1
	if len(nodes)-1 > capacity && capacity >= 7 {
		capacity -= capacity / 3
	}
	visible := min(capacity, len(nodes)-1)
	start := min(m.hqSideScroll, len(nodes)-1-visible)
	if selected := m.hqSideCursor - 1; selected >= 0 && visible > 0 {
		start = min(start, selected)
		start = max(start, selected-visible+1)
	}
	if m.hqSideCursor == 0 {
		start = 0
	}
	m.hqSideScroll = start
	window := nodes[1+start : 1+start+visible]
	spare := listBudget - 1 - len(window)

	general := 0
	for _, node := range nodes {
		if node.kind == hqNodeAgent && node.topic == nil {
			general++
		}
	}
	hqHead := ""
	if spare > 0 {
		hqHead = " " + styleSectionHead.Render("HQ")
		if nodes[0].session != nil && activeTaskID != nodes[0].session.snap.Task.ID && width >= 28 {
			hqHead += " " + styleDim.Render("· Esc return")
		}
		spare--
	}
	sections := make(map[int]string)
	var hasTopics, hasGeneral, hasProject bool
	for i, node := range window {
		switch {
		case node.kind == hqNodeTopic && node.topic.projectOnly && !hasProject && spare > 0:
			sections[i], hasProject = "PROJECT TOPICS", true
			spare--
		case node.kind == hqNodeTopic && !node.topic.projectOnly && !hasTopics && spare > 0:
			sections[i], hasTopics = "TOPICS", true
			spare--
		case node.kind == hqNodeAgent && node.topic == nil && !hasGeneral && spare > 0:
			sections[i], hasGeneral = fmt.Sprintf("AGENTS (%d)", general), true
			spare--
		}
	}

	detailLines := make(map[string]int)
	addDetail := func(node hqSideNode, capLines int) {
		if (node.kind != hqNodeTopic && node.kind != hqNodeAgent) || spare <= 0 || detailLines[node.key] >= capLines {
			return
		}
		if capLines > 1 && !hqSideRowNeedsSecondLine(node, width) {
			return
		}
		detailLines[node.key]++
		spare--
	}
	for _, node := range window {
		addDetail(node, 1)
	}
	for _, node := range window {
		addDetail(node, 2)
	}

	var lines []string
	var hits []hqHitRow
	addRow := func(node hqSideNode) {
		y := top + len(lines)
		selected := m.hqSideFocused && node.key == m.hqSelectionKey
		hovered := m.hqHoverKey == node.key
		lines = append(lines, renderHQSideRow(node, width, spin, activeTaskID, selected, hovered, detailLines[node.key])...)
		hits = append(hits, hqHitRow{yStart: y, yEnd: top + len(lines) - 1, key: node.key})
	}
	if hqHead != "" {
		lines = append(lines, hqHead)
	}
	addRow(nodes[0])
	for i, node := range window {
		if head := sections[i]; head != "" {
			lines = append(lines, " "+styleSectionHead.Render(head))
		}
		addRow(node)
	}
	if len(inspect) > 0 {
		for len(lines) < listBudget {
			lines = append(lines, "")
		}
		lines = append(lines, inspect...)
	}
	return lines, hits
}

func hqTopicGlyph(state hqTopicState, spin string) (string, lipgloss.Style) {
	switch state {
	case hqTopicState(core.HQTopicBlocked):
		return "▲", styleWarnBadge
	case hqTopicWorking:
		return spin, brailleSpinStyle(spin)
	case hqTopicUnread:
		return "●", styleUnreadBadge
	case hqTopicState(core.HQTopicParked):
		return "◐", styleMuted
	case hqTopicState(core.HQTopicDone):
		return "✓", styleToolOK
	default:
		return "●", styleText
	}
}

func hqSideRowSubWidth(node hqSideNode, width int) int {
	subLen := 4 // "    "
	if node.topic != nil {
		subLen = 6 // "  │   "
	}
	return max(8, width-subLen)
}

func hqSideRowNeedsSecondLine(node hqSideNode, width int) bool {
	var summary string
	switch node.kind {
	case hqNodeTopic:
		summary = node.topic.summary
	case hqNodeAgent:
		summary = node.session.summary
	}
	clean := hqOneLine(summary)
	return clean != "" && lipgloss.Width(clean) > hqSideRowSubWidth(node, width)
}

func renderHQSideRow(node hqSideNode, width int, spin, activeTaskID string, selected, hovered bool, detailLines int) []string {
	bar := " "
	st := styleText
	if selected {
		bar, st = styleSelectBar.Render("▌"), styleSelectName
	} else if hovered {
		bar, st = stylePromptCaret.Render("▎"), styleBold
	} else if node.session != nil && node.session.snap.Task.ID == activeTaskID {
		bar, st = stylePromptCaret.Render("▸"), styleBold
	}
	lead, subLead := bar+" ", bar+"   "
	var title, summary, right string
	switch node.kind {
	case hqNodeHQ, hqNodeAgent:
		it := node.session
		glyph, glyphStyle := "○", styleIdleBadge
		switch {
		case it.blocked() || it.unread:
			glyph, glyphStyle = attentionGlyph(it.attn)
		case it.working:
			glyph, glyphStyle = spin, brailleSpinStyle(spin)
		case node.kind == hqNodeHQ:
			glyph, glyphStyle = "◈", styleBrand
		}
		title, summary = it.title, it.summary
		if node.kind == hqNodeHQ && !strings.HasPrefix(title, "HQ") {
			title = "HQ · " + title
		}
		if node.topic != nil {
			connector, thread := "├", "│"
			if node.lastChild {
				connector, thread = "└", " "
			}
			lead += styleDim.Render(connector) + " "
			subLead = bar + " " + styleDim.Render(thread) + "   "
		}
		if it.linked {
			lead += styleDim.Render("↗") + " "
		} else if node.number >= 1 && node.number <= 9 {
			lead += styleDim.Render(fmt.Sprintf("[%d]", node.number)) + " "
		}
		lead += glyphStyle.Render(glyph) + " "
		age := strings.TrimSpace(it.elapsed)
		buildRight := func(h string) string {
			r := harnessStyle(it.provider).Render(h)
			if age != "" {
				r += " " + styleDim.Render(age)
			}
			return r
		}
		fullRight := buildRight(string(it.provider))
		if width < 32 || lipgloss.Width(lead)+lipgloss.Width(hqOneLine(title))+1+lipgloss.Width(fullRight) > width {
			right = buildRight(shortHarnessTag(it.provider))
		} else {
			right = fullRight
		}
	case hqNodeTopic:
		it := node.topic
		glyph, glyphStyle := hqTopicGlyph(it.state, spin)
		lead += glyphStyle.Render(glyph) + " "
		title, summary = it.Title, it.summary
		var badges []string
		if it.blocked > 0 {
			badges = append(badges, styleWarnBadge.Render(fmt.Sprintf("▲%d", it.blocked)))
		}
		if it.working > 0 {
			badges = append(badges, brailleSpinStyle(spin).Render(fmt.Sprintf("%s%d", spin, it.working)))
		}
		if it.unread > 0 {
			badges = append(badges, styleUnreadBadge.Render(fmt.Sprintf("●%d", it.unread)))
		}
		if it.linkLabel != "" {
			badges = append(badges, styleDim.Render("↗"))
		}
		if owned := it.ownedCount; owned > 0 {
			label := pluralize(owned, "agent", "agents")
			if width < 42 {
				label = fmt.Sprintf("×%d", owned)
			}
			badges = append(badges, styleDim.Render(label))
		}
		if age := it.elapsed; age != "" {
			badges = append(badges, styleDim.Render(age))
		}
		right = strings.Join(badges, " ")
	case hqNodeHistory:
		title = "/ history"
		if node.doneTopics > 0 {
			title = "✓ " + pluralize(node.doneTopics, "done topic", "done topics") + " · " + title
		}
	}
	if lipgloss.Width(right) > width-lipgloss.Width(lead)-7 {
		right = clipANSIWidth(right, max(0, width-lipgloss.Width(lead)-7))
	}
	avail := width - lipgloss.Width(lead)
	if right != "" {
		avail -= lipgloss.Width(right) + 1
	}
	first := lead + st.Render(truncateDisplay(hqOneLine(title), max(1, avail)))
	if right != "" {
		first = padStyledWidth(first, width-lipgloss.Width(right)) + right
	}
	lines := []string{clipANSIWidth(first, width)}
	if detailLines > 0 && summary != "" {
		subW := max(1, width-lipgloss.Width(subLead))
		wrapped := wrapPlain(hqOneLine(summary), subW)
		if len(wrapped) > detailLines {
			wrapped = wrapped[:detailLines]
			wrapped[detailLines-1] = truncateDisplay(wrapped[detailLines-1]+"…", subW)
		}
		subStyle := styleDim
		if hovered {
			subStyle = styleMuted
		}
		for _, wl := range wrapped {
			lines = append(lines, subLead+subStyle.Render(truncateDisplay(wl, subW)))
		}
	}
	return lines
}

func (m *Model) chatPaneWidth() int {
	w := m.width
	if side := m.hqSideWidth(); side > 0 {
		w -= side + 1
	}
	return max(20, w)
}

func (m *Model) hqWelcome(task core.Task, width int) []string {
	maxW := max(1, width-4)
	heading := "What should we work on?"
	detail := "Give HQ a goal. It can split the work between agents and bring their results back here."
	if m.inHQWorker() {
		heading = task.Name
		detail = "You’re talking directly to this HQ agent. Press Esc to return to HQ."
	}
	lines := []string{"", "  " + styleBold.Render(truncateDisplay(heading, maxW)), "  " + styleDim.Render(truncateLeft(shortenPath(task.Cwd), maxW)), ""}
	for _, line := range wrapPlain(detail, min(maxW, 70)) {
		lines = append(lines, "  "+styleMuted.Render(line))
	}
	return lines
}
