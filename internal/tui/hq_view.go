package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

const (
	hqBoxMinExpandedWidth = 110
	minChatSideWidth      = 36
	chatSideTopY          = 2
)

func chatSideWidth(width int) int {
	return min(44, max(32, width/3), width-2)
}

func (m *Model) chatSideExpanded(width, proseRows int) bool {
	return width >= minChatSideWidth && proseRows >= 3 &&
		(m.hqSideFocused || width >= hqBoxMinExpandedWidth)
}

func (m *Model) chooseChatSideTab(side chatSidePanel) {
	if m.hqSideFocused {
		return
	}
	if !side.hasTopicsOrAgents() && len(side.notes) > 0 {
		m.hqSideTab = hqTabNotes
	} else if !m.hqShowTabs {
		m.hqSideTab = hqTabTopics
	}
}

func (m *Model) prepareChatSide(snap manager.TaskSnapshot) bool {
	side := m.chatSidePanel(snap)
	m.chooseChatSideTab(side)
	return side.visible()
}

func (m *Model) overlayChatSide(chat []string, snap manager.TaskSnapshot, side chatSidePanel, width int, spin string) {
	if len(chat) < 2 {
		m.blurHQSide()
		return
	}
	endY := min(m.chatComposerTopY-1, m.chatProseEndY, len(chat)-1)
	proseRows := endY - chatSideTopY + 1
	show := m.showSidebar && (side.visible() || m.hqSideFocused)
	expanded := show && m.chatSideExpanded(width, proseRows)
	if show && !expanded {
		m.blurHQSide()
		if side.visible() {
			line, x0, x1 := renderHQBadgeDivider(side, width, spin)
			chat[1] = line
			if x1 >= x0 {
				m.hqBadgeX, m.hqBadgeEndX, m.hqBadgeY = x0, x1, 1
			}
		}
	}
	boxW := chatSideWidth(width)
	floatX := width - boxW - 1
	tipY := chatSideTopY
	var original []string
	var nodes []hqSideNode
	rightBoxByY := make(map[int]string)
	overlay := func(y int, rows []string) {
		for _, row := range rows {
			chat[y] = overlayRightBox(chat[y], floatX, row, width)
			rightBoxByY[y] = row
			y++
		}
	}
	if expanded {
		original = append([]string(nil), chat...)
		nodes = m.hqSideNodesForPanel(side)
		box := m.renderHQFloatingBox(nodes, side, boxW, min(18, proseRows-2), floatX, chatSideTopY, spin)
		overlay(chatSideTopY, box)
		m.hqSideX, m.hqSideEndX = floatX, floatX+boxW-1
		m.hqSideTopY, m.hqSideEndY = chatSideTopY, chatSideTopY+len(box)-1
		tipY = m.hqSideEndY + 2
	}
	if m.showSidebar && width >= hqBoxMinExpandedWidth && m.tipCardAllowed(snap) {
		tip := renderFloatingTipBox(m.currentTip(), boxW)
		if len(tip) > 0 && tipY+len(tip)-1 < endY {
			overlay(tipY, tip)
			m.tipX, m.tipEndX = floatX, floatX+boxW-1
			m.tipTopY, m.tipEndY = tipY, tipY+len(tip)-1
		}
	}
	if expanded {
		if m.noteDelConfirmID != "" && floatX >= 29 && proseRows >= 4 {
			m.overlayNoteDeleteConfirm(chat, original, rightBoxByY, floatX, endY)
		} else {
			m.overlayHQDetailCard(chat, original, rightBoxByY, nodes, side.notes, floatX, chatSideTopY, endY, spin)
		}
	}
}

func renderHQBadgeDivider(side chatSidePanel, width int, spin string) (string, int, int) {
	blocked, working, unread := hqWorkerCounts(side.items)
	working += countRunningSubagents(side.native)
	label := stylePromptCaret.Render("◈ ") + styleMuted.Render(pluralize(len(side.topics), "topic", "topics"))
	switch {
	case side.agentCount() > 0:
		label = stylePromptCaret.Render("◈ ") + styleMuted.Render(pluralize(side.agentCount(), "sub-agent", "sub-agents"))
	case !side.hasTopicsOrAgents():
		label = styleWarnBadge.Render("✎ ") + styleMuted.Render(fmt.Sprintf("Notes (%d)", len(side.notes)))
	}
	hint := styleDim.Render(" · →")
	for _, badge := range hqStatusBadges(blocked, working, unread, spin) {
		if lipgloss.Width(label+hint+badge)+7 <= width {
			label += styleDim.Render(" · ") + badge
		}
	}
	label = " " + label + hint + " "
	start := width - lipgloss.Width(label) - 1
	if start < 1 {
		return styleDivider.Render(strings.Repeat("─", width)), 0, -1
	}
	return styleDivider.Render(strings.Repeat("─", start)) + label + styleDivider.Render("─"), start, width - 2
}

func (m *Model) overlayNoteDeleteConfirm(chat, original []string, rightBoxByY map[int]string, floatX, endY int) {
	anchorY := chatSideTopY + 1
	for _, hit := range m.notesFloatRows {
		if hit.parkedID == m.noteDelConfirmID {
			anchorY = hit.yStart
			break
		}
	}
	width := min(38, floatX-2)
	lines, yesStart, yesEnd, noStart, noEnd := renderNoteDeleteConfirmBox(m.noteDelConfirmTitle, m.noteDelConfirmKind, width)
	if len(lines) > endY-chatSideTopY+1 {
		return
	}
	x, y := floatX-width-1, max(chatSideTopY, min(anchorY-1, endY-len(lines)+1))
	for i, line := range lines {
		if right, ok := rightBoxByY[y+i]; ok {
			line += " " + right
		}
		chat[y+i] = overlayRightBox(original[y+i], x, line, m.width)
	}
	m.noteDelPopX, m.noteDelPopEndX = x, x+width-1
	m.noteDelPopTopY, m.noteDelPopEndY = y, y+len(lines)-1
	m.noteDelYesY, m.noteDelNoY = y+2, y+2
	m.noteDelYesXStart, m.noteDelYesXEnd = x+yesStart, x+yesEnd
	m.noteDelNoXStart, m.noteDelNoXEnd = x+noStart, x+noEnd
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

func (m *Model) renderHQFloatingBox(nodes []hqSideNode, side chatSidePanel, width, budget, x, y int, spin string) []string {
	notes := side.notes
	innerW := width - 2
	if m.hqSideTab == hqTabTopics {
		m.syncHQCursor(nodes)
	}
	border := styleDivider
	if m.hqSideFocused {
		border = stylePromptCaret
	}
	tabs := [2]string{"◈ Topics & Agents", fmt.Sprintf("Notes (%d)", len(notes))}
	if width < 35 || lipgloss.Width(tabs[0]+" │ "+tabs[1])+5 > width {
		tabs[0] = "◈ Agents"
	}
	header := " "
	if !side.hasTopicsOrAgents() && (!m.hqSideFocused || !m.hqShowTabs) && m.hqSideTab == hqTabNotes {
		header += styleWarnBadge.Render("✎ ") + styleUserLabel.Render(tabs[1])
	} else {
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
	}
	blocked, working, unread := hqWorkerCounts(side.items)
	working += countRunningSubagents(side.native)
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
	if m.inChildWorker() && len(nodes) > 0 {
		main := nodes[0]
		body = renderHQSideRow(main, innerW, spin, m.activeTaskID, m.currentNow(), m.hqOtherTopicsExpanded, m.hqSideFocused && m.hqSideTab == hqTabTopics && m.hqSelectionKey == main.key, m.hqHoverKey == main.key, 0)
		m.hqSideRows = append(m.hqSideRows, hqHitRow{yStart: y + 1, yEnd: y + 1, key: main.key})
		hint = "Esc main · → focus"
	}
	bodyY := y + 1 + len(body)
	listBudget := budget - len(body)
	if m.hqSideTab == hqTabTopics {
		rows, hits := m.renderHQListBody(nodes, side.agentCount(), innerW, listBudget, bodyY, spin)
		body = append(body, rows...)
		m.hqSideRows = append(m.hqSideRows, hits...)
		if m.hqSideFocused {
			hint = "↑↓ · ↵ open · / hist · Tab"
			if m.hqSideCursor < len(nodes) {
				switch nodes[m.hqSideCursor].kind {
				case hqNodeTopic:
					hint = "↵ open · s status · / · Tab"
					if width >= 38 {
						hint = "↵ open · s status · / hist · Tab"
					}
				case hqNodeOtherTopics:
					hint = "↵ toggle · / history · Tab"
				case hqNodeNative:
					hint = "↵ inspect · / history · Tab"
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
	var hasTopics, hasAgents bool
	for i, node := range window {
		switch {
		case node.kind == hqNodeTopic && !hasTopics && spare > 0:
			sections[i], hasTopics = "TOPICS", true
			spare--
		case (node.kind == hqNodeAgent && node.topic == nil || node.kind == hqNodeNative) && !hasAgents && spare > 0:
			sections[i], hasAgents = agentHeading, true
			spare--
		}
	}
	showAgentCount := count > 0 && !hasAgents && spare > 0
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
		lines = append(lines, renderHQSideRow(node, width, spin, m.activeTaskID, m.currentNow(), m.hqOtherTopicsExpanded, selected, hovered, detailLines[node.key])...)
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
	case hqNodeNative:
		summary = node.native.Activity
	}
	clean := hqOneLine(summary)
	return clean != "" && lipgloss.Width(clean) > hqSideRowSubWidth(node, width)
}

func renderHQSideRow(node hqSideNode, width int, spin, activeTaskID string, now time.Time, otherExpanded, selected, hovered bool, detailLines int) []string {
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
	case hqNodeMain:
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
		if node.number >= 1 && node.number <= 9 {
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
	case hqNodeNative:
		sub := node.native
		glyph, glyphStyle := "○", styleIdleBadge
		switch sub.Status {
		case "running":
			glyph, glyphStyle = spin, brailleSpinStyle(spin)
		case "error":
			glyph, glyphStyle = "✗", styleErrBadge
		case "done":
			glyph, glyphStyle = "✓", styleToolOK
		}
		lead += glyphStyle.Render(glyph) + " "
		title, summary = nativeAgentTitle(*sub), sub.Activity
		right = styleDim.Render("native")
		if age := hqCompactAge(sub.UpdatedAt, now); age != "" {
			right += " " + styleDim.Render(age)
		}
	case hqNodeOtherTopics:
		glyph := "▸"
		if otherExpanded {
			glyph = "▾"
		}
		title = fmt.Sprintf("%s Other topics (%d)", glyph, node.otherCount)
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
