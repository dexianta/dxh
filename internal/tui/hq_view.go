package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

const hqBoxMinExpandedWidth = 110

func (m *Model) renderHQChat(snap manager.TaskSnapshot) string {
	spin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	rootID := m.activeHQRootID()
	m.clearHQHitboxes()
	m.sidebarRows, m.notesFloatRows = nil, nil
	m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = 0, -1, 0, -1
	m.tipX, m.tipEndX, m.tipTopY, m.tipEndY = 0, -1, 0, -1
	m.noteDelPopX, m.noteDelPopEndX, m.noteDelPopTopY, m.noteDelPopEndY = 0, -1, 0, -1
	m.noteDelYesY, m.noteDelNoY = -1, -1
	chat := m.renderChatMainPane(snap, m.width, spin)
	if !m.showSidebar {
		return strings.Join(chat, "\n")
	}

	const topY = 2
	boxW := min(44, max(32, m.width/3), m.width-2)
	floatX := m.width - boxW - 1
	overlayLimitY := min(m.chatComposerTopY-1, m.chatProseEndY, len(chat)-1)
	maxInner := min(18, overlayLimitY-topY-1)
	if maxInner < 1 || boxW < 28 {
		m.blurHQSide()
	}
	if !m.hqSideFocused && (m.width < hqBoxMinExpandedWidth || maxInner < 1) {
		if len(chat) > 1 {
			line, x0, x1 := renderHQBadgeDivider(m.hqItems(rootID), m.width, spin)
			chat[1] = line
			if x1 >= x0 {
				m.hqBadgeX, m.hqBadgeEndX, m.hqBadgeY = x0, x1, 1
			}
		}
		return strings.Join(chat, "\n")
	}

	items := m.hqItems(rootID)
	nodes, notes := m.hqSideNodesForItems(rootID, items), m.hqProjectNotes(snap.Task.Cwd)
	origMainLines := append([]string(nil), chat...)
	rightBoxByY := make(map[int]string)
	overlay := func(y int, rows []string) {
		for _, row := range rows {
			chat[y] = overlayRightBox(chat[y], floatX, row, m.width)
			rightBoxByY[y] = row
			y++
		}
	}
	box := m.renderHQFloatingBox(nodes, notes, items, boxW, maxInner, floatX, topY, spin)
	overlay(topY, box)
	m.hqSideX, m.hqSideEndX = floatX, floatX+boxW-1
	m.hqSideTopY, m.hqSideEndY = topY, topY+len(box)-1
	if !m.hqSideFocused && m.tipCardAllowed(snap) {
		tipY := m.hqSideEndY + 2
		tip := renderFloatingTipBox(m.currentTip(), boxW)
		if len(tip) > 0 && tipY+len(tip)-1 < overlayLimitY {
			overlay(tipY, tip)
			m.tipX, m.tipEndX = floatX, floatX+boxW-1
			m.tipTopY, m.tipEndY = tipY, tipY+len(tip)-1
		}
	}
	m.overlayHQDetailCard(chat, origMainLines, rightBoxByY, nodes, notes, floatX, topY, overlayLimitY, spin)
	return strings.Join(chat, "\n")
}

func renderHQBadgeDivider(items []hqSessionItem, width int, spin string) (string, int, int) {
	blocked, working, unread, workers := hqWorkerCounts(items)
	label := stylePromptCaret.Render("◈ ") + styleMuted.Render(pluralize(workers, "sub-agent", "sub-agents"))
	hint := styleDim.Render(" · →")
	for _, badge := range hqStatusBadges(blocked, working, unread, spin) {
		if lipgloss.Width(label+hint+badge)+7 <= width {
			label += styleDim.Render(" · ") + badge
		}
	}
	label = " " + label + hint + " "
	if lipgloss.Width(label)+2 > width {
		label = " " + stylePromptCaret.Render("◈ →") + " "
	}
	start := width - lipgloss.Width(label) - 1
	if start < 1 {
		return styleDivider.Render(strings.Repeat("─", width)), 0, -1
	}
	return styleDivider.Render(strings.Repeat("─", start)) + label + styleDivider.Render("─"), start, width - 2
}

func hqStatusBadges(blocked, working, unread int, spin string) []string {
	var badges []string
	if blocked > 0 {
		badges = append(badges, styleWarnBadge.Render(fmt.Sprintf("▲%d", blocked)))
	}
	if working > 0 {
		badges = append(badges, brailleSpinStyle(spin).Render(fmt.Sprintf("%s%d", spin, working)))
	} else if unread > 0 {
		badges = append(badges, styleUnreadBadge.Render(fmt.Sprintf("●%d", unread)))
	}
	return badges
}

func renderHQBoxBorder(left, label, right string, width int, border lipgloss.Style) string {
	fill := width - lipgloss.Width(label) - 3
	return border.Render(left+"─") + label + border.Render(strings.Repeat("─", max(0, fill))+right)
}

func (m *Model) renderHQFloatingBox(nodes []hqSideNode, notes []core.ParkedItem, items []hqSessionItem, width, budget, x, y int, spin string) []string {
	innerW := width - 2
	if m.hqSideTab == hqTabHQ {
		m.syncHQCursor(nodes)
	}
	border := styleDivider
	if m.hqSideFocused {
		border = stylePromptCaret
	}
	tabs := [2]string{"◈ Topics/Sub-agents", fmt.Sprintf("Notes (%d)", len(notes))}
	if lipgloss.Width(tabs[0]+" │ "+tabs[1])+5 > width {
		tabs[0] = "◈ Sub-agents"
	}
	header := " "
	m.hqTabY = y
	for i, label := range tabs {
		if i > 0 {
			header += styleDim.Render(" │ ")
		}
		m.hqTabStart[i] = x + 2 + lipgloss.Width(header)
		style := styleMuted
		if hqSideTab(i) == m.hqSideTab {
			style = styleUserLabel.Underline(true)
		}
		header += style.Render(label)
		m.hqTabEnd[i] = x + 1 + lipgloss.Width(header)
	}
	blocked, working, unread, count := hqWorkerCounts(items)
	for _, badge := range hqStatusBadges(blocked, working, unread, spin) {
		if lipgloss.Width(header+badge)+5 <= width {
			header += " " + badge
		}
	}

	var body, inspect []string
	const minInlineRows = 3
	if x < 34 && budget >= minInlineRows+2 && m.noteDelConfirmID == "" {
		detail, _ := m.hqSideDetail(nodes, notes, spin, false)
		if detail.title != "" {
			detailBudget := min(9, max(minInlineRows, budget/2))
			inspect = renderHQInlineDetail(detail, innerW, detailBudget)
			budget -= detailBudget
		}
	}
	hint := "→ focus · Tab notes · Ctrl+\\"
	if m.hqSideTab == hqTabNotes {
		hint = "→ focus · Tab topics · Ctrl+\\"
	}
	if m.inHQWorker() && len(nodes) > 0 {
		main := nodes[0]
		body = renderHQSideRow(main, innerW, spin, m.activeTaskID, m.hqSideFocused && m.hqSideTab == hqTabHQ && m.hqSelectionKey == main.key, m.hqHoverKey == main.key, 0)
		m.hqSideRows = append(m.hqSideRows, hqHitRow{yStart: y + 1, yEnd: y + 1, key: main.key})
		hint = "Esc main · → focus"
	}
	bodyY := y + 1 + len(body)
	listBudget := budget - len(body)
	if m.hqSideTab == hqTabHQ {
		rows, hits := m.renderHQListBody(nodes, count, innerW, listBudget, bodyY, spin)
		body = append(body, rows...)
		m.hqSideRows = append(m.hqSideRows, hits...)
		if m.hqSideFocused {
			hint = "↑↓ · ↵ open · / hist · Tab"
			if m.hqSideCursor < len(nodes) && nodes[m.hqSideCursor].kind == hqNodeTopic {
				hint = "↵ open · s status · / hist · Tab"
				if lipgloss.Width(hint) > width-5 {
					hint = "↵ open · s status · / · Tab"
				}
			}
		}
	} else {
		body = append(body, m.renderHQNotesBody(notes, innerW, listBudget, x+1, bodyY)...)
		if m.hqSideFocused {
			hint = "↵ use · v view · e edit · x del · Tab"
			if lipgloss.Width(hint) > width-5 {
				hint = "↵use v:view e:edit x:del Tab"
			}
			if len(notes) == 0 {
				hint = "n new note · Tab · ← chat"
			}
		}
	}
	if m.noteDelConfirmID != "" {
		hint = "Delete?  y / n"
		m.noteDelYesY, m.noteDelNoY = y+len(body)+1, y+len(body)+1
		m.noteDelYesXStart = x + 3 + strings.Index(hint, "y /")
		m.noteDelYesXEnd = m.noteDelYesXStart
		m.noteDelNoXStart = m.noteDelYesXStart + 4
		m.noteDelNoXEnd = m.noteDelNoXStart
	}

	out := []string{renderHQBoxBorder("╭", header+" ", "╮", width, border)}
	bar := border.Render("│")
	for _, row := range append(body, inspect...) {
		out = append(out, bar+padStyledWidth(clipANSIWidth(row, innerW), innerW)+bar)
	}
	hintLabel := " " + styleDim.Render(truncateDisplay(hint, width-5)) + " "
	return append(out, renderHQBoxBorder("╰", hintLabel, "╯", width, border))
}

func (m *Model) renderHQListBody(nodes []hqSideNode, count, width, budget, top int, spin string) ([]string, []hqHitRow) {
	if budget < 1 {
		return nil, nil
	}
	if len(nodes) == 0 {
		return []string{" " + styleDim.Render("Main thread unavailable")}, nil
	}
	entries := nodes[1 : len(nodes)-1]
	history := nodes[len(nodes)-1]
	showHistory := budget > 1 || len(entries) == 0 || m.hqSelectionKey == history.key
	capacity := budget
	if showHistory {
		capacity--
	}
	if len(entries) > capacity && capacity >= 7 {
		capacity -= capacity / 3 // Leave room for section headings and summaries.
	}
	visible := min(capacity, len(entries))
	start := min(m.hqSideScroll, len(entries)-visible)
	selected := min(m.hqSideCursor-1, len(entries)-1)
	if selected >= 0 && visible > 0 {
		start = min(start, selected)
		start = max(start, selected-visible+1)
	} else if m.hqSideCursor == 0 {
		start = 0
	}
	m.hqSideScroll = start
	window := entries[start : start+visible]
	spare := budget - visible
	if showHistory {
		spare--
	}

	agentHeading := fmt.Sprintf("SUB-AGENTS (%d)", count)
	sections := make(map[int]string)
	var hasTopics, hasAgents, hasProject bool
	for i, node := range window {
		switch {
		case node.kind == hqNodeTopic && node.topic.projectOnly && !hasProject && spare > 0:
			sections[i], hasProject = "PROJECT TOPICS", true
			spare--
		case node.kind == hqNodeTopic && !node.topic.projectOnly && !hasTopics && spare > 0:
			sections[i], hasTopics = "TOPICS", true
			spare--
		case node.kind == hqNodeAgent && node.topic == nil && !hasAgents && spare > 0:
			sections[i], hasAgents = agentHeading, true
			spare--
		}
	}
	showAgentCount := !hasAgents && spare > 0
	if showAgentCount {
		spare--
	}
	detailLines := make(map[string]int)
	for _, capLines := range []int{1, 2} {
		for _, node := range window {
			if spare > 0 && (capLines == 1 || hqSideRowNeedsSecondLine(node, width)) {
				detailLines[node.key]++
				spare--
			}
		}
	}

	var lines []string
	var hits []hqHitRow
	addRow := func(node hqSideNode) {
		y := top + len(lines)
		selected := m.hqSideFocused && node.key == m.hqSelectionKey
		hovered := m.hqHoverKey == node.key
		lines = append(lines, renderHQSideRow(node, width, spin, m.activeTaskID, selected, hovered, detailLines[node.key])...)
		hits = append(hits, hqHitRow{yStart: y, yEnd: top + len(lines) - 1, key: node.key})
	}
	for i, node := range window {
		if head := sections[i]; head != "" {
			lines = append(lines, " "+styleSectionHead.Render(head))
		}
		addRow(node)
	}
	if showAgentCount {
		lines = append(lines, " "+styleSectionHead.Render(agentHeading))
	}
	if showHistory {
		addRow(history)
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
	case hqNodeHQ:
		title = "◈ Main · Esc return"
	case hqNodeAgent:
		it := node.session
		glyph, glyphStyle := "○", styleIdleBadge
		switch {
		case it.blocked() || it.unread:
			glyph, glyphStyle = attentionGlyph(it.attn)
		case it.working:
			glyph, glyphStyle = spin, brailleSpinStyle(spin)
		}
		title, summary = it.title, it.summary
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
			label := pluralize(owned, "sub-agent", "sub-agents")
			if width <= 42 {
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
			title = fmt.Sprintf("✓ %d done · %s", node.doneTopics, title)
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
		wrapped := wrapHQDetail(hqOneLine(summary), subW)
		if len(wrapped) > detailLines {
			wrapped = wrapped[:detailLines]
			last := wrapped[detailLines-1]
			if lipgloss.Width(last)+1 <= subW {
				wrapped[detailLines-1] = last + "…"
			} else if i := strings.LastIndexByte(last, ' '); i >= 0 {
				wrapped[detailLines-1] = last[:i] + "…"
			}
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
	return m.width
}

func (m *Model) hqWelcome(task core.Task, width int) []string {
	maxW := max(1, width-4)
	heading := "What should we work on?"
	detail := "Describe a goal. This thread can delegate work to sub-agents and bring their results back here."
	if m.inHQWorker() {
		heading = task.Name
		detail = "You’re talking directly to this sub-agent. Press Esc to return to Main."
	}
	lines := []string{"", "  " + styleBold.Render(truncateDisplay(heading, maxW)), "  " + styleDim.Render(truncateLeft(shortenPath(task.Cwd), maxW)), ""}
	for _, line := range wrapPlain(detail, min(maxW, 70)) {
		lines = append(lines, "  "+styleMuted.Render(line))
	}
	return lines
}
