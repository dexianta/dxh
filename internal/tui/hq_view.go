package tui

import (
	"fmt"
	"slices"
	"strconv"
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
	return min(46, max(33, width/3+1), width-2)
}

func (m *Model) chatSideExpanded(width, proseRows int) bool {
	return width >= minChatSideWidth && proseRows >= 3 &&
		(m.hqSideFocused || width >= hqBoxMinExpandedWidth)
}

func (m *Model) chooseChatSideTab(side chatSidePanel) {
	if m.hqSideFocused {
		return
	}
	if m.hqShowTabs && (side.has(m.hqSideTab) || side.has(hqTabTopics) || !side.visible()) {
		return // the tab they picked
	}
	m.hqSideTab = hqTabTopics
	for tab := range hqTabCount {
		if side.has(tab) {
			m.hqSideTab = tab
			return
		}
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
	var cronRows []cronRow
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
		if m.hqSideTab == hqTabCron {
			cronRows = m.cronRows(side.cron)
		}
		box := m.renderHQFloatingBox(nodes, cronRows, side, boxW, min(18, proseRows-2), floatX, chatSideTopY, spin)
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
			m.overlayHQDetailCard(chat, original, rightBoxByY, nodes, cronRows, side.notes, floatX, chatSideTopY, endY, spin)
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
		var parts []string
		if n := len(side.notes); n > 0 {
			parts = append(parts, styleWarnBadge.Render("✎ ")+styleMuted.Render(fmt.Sprintf("Notes (%d)", n)))
		}
		if n := len(side.cron); n > 0 {
			glyph := stylePromptCaret.Render("◷")
			if i := slices.IndexFunc(side.cron, cronRunning); i >= 0 {
				glyph = renderSpinner(spin, side.cron[i].ID)
			}
			parts = append(parts, glyph+" "+styleMuted.Render(fmt.Sprintf("Cron (%d)", n)))
		}
		label = strings.Join(parts, styleDim.Render(" · "))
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
		badges = append(badges, stateIcon(spinBlocked, nil)+styleWarnBadge.Render(" "+strconv.Itoa(blocked)))
	}
	if working > 0 {
		badges = append(badges, renderSpinner(spin, "agents")+styleRunBadge.Render(" "+strconv.Itoa(working)))
	} else if unread > 0 {
		badges = append(badges, stateIcon(spinUnread, nil)+styleUnreadBadge.Render(" "+strconv.Itoa(unread)))
	}
	return badges
}

func renderHQBoxBorder(left, label, right string, width int, border lipgloss.Style) string {
	fill := width - lipgloss.Width(label) - 3
	return border.Render(left+"─") + label + border.Render(strings.Repeat("─", max(0, fill))+right)
}

func (m *Model) renderHQFloatingBox(nodes []hqSideNode, cronRows []cronRow, side chatSidePanel, width, budget, x, y int, spin string) []string {
	notes := side.notes
	innerW := width - 2
	if m.hqSideTab == hqTabTopics {
		m.syncHQCursor(nodes)
	}
	border := styleDivider
	if m.hqSideFocused {
		border = stylePromptCaret
	}
	header := " "
	oneTab := side.has(m.hqSideTab) && (!m.hqSideFocused || !m.hqShowTabs)
	for tab := range hqTabCount {
		oneTab = oneTab && (tab == m.hqSideTab || !side.has(tab))
	}
	if oneTab && m.hqSideTab == hqTabNotes {
		header += styleWarnBadge.Render("✎ ") + styleUserLabel.Render(fmt.Sprintf("Notes (%d)", len(notes)))
	} else if oneTab && m.hqSideTab == hqTabCron {
		header += stylePromptCaret.Render("◷ ") + styleUserLabel.Render(fmt.Sprintf("Cron (%d)", len(side.cron)))
	} else {
		tabs := hqTabLabels(len(notes), len(side.cron), width-5)
		m.hqTabY = y
		for i, label := range tabs {
			if i > 0 {
				header += styleDim.Render(" │ ")
			}
			m.hqTabStart[i] = x + 2 + lipgloss.Width(header)
			style := styleMuted
			if hqSideTab(i) == m.hqSideTab {
				style = styleUserLabel
			}
			header += style.Render(label)
			m.hqTabEnd[i] = x + 1 + lipgloss.Width(header)
		}
	}
	blocked, working, unread := hqWorkerCounts(side.items)
	working += countRunningSubagents(side.native)
	if m.hqSideTab == hqTabCron {
		blocked, working, unread = 0, 0, 0 // they count sub-agents
	}
	for _, badge := range hqStatusBadges(blocked, working, unread, spin) {
		if lipgloss.Width(header+badge)+5 <= width {
			header += " " + badge
		}
	}

	var body, inspect []string
	const minInlineRows = 3
	if x < 34 && budget >= minInlineRows+2 && m.noteDelConfirmID == "" {
		detail, _ := m.hqSideDetail(nodes, cronRows, notes, spin, false)
		if detail.title != "" {
			detailBudget := min(9, max(minInlineRows, budget/2))
			inspect = renderHQInlineDetail(detail, innerW, detailBudget)
			budget -= detailBudget
		}
	}
	hint := "→ focus · Tab " + [hqTabCount]string{"notes", "cron", "topics"}[m.hqSideTab] + " · Ctrl+\\"
	if m.inChildWorker() && len(nodes) > 0 {
		main := nodes[0]
		body = renderHQSideRow(main, innerW, spin, m.activeTaskID, m.currentNow(), m.hqOtherTopicsExpanded, m.hqSideFocused && m.hqSideTab == hqTabTopics && m.hqSelectionKey == main.key, m.hqHoverKey == main.key, 0)
		m.hqSideRows = append(m.hqSideRows, hqHitRow{yStart: y + 1, yEnd: y + 1, key: main.key})
		hint = "Esc main · → focus"
	}
	bodyY := y + 1 + len(body)
	listBudget := budget - len(body)
	if m.hqSideTab == hqTabTopics {
		rows, hits := m.renderHQListBody(nodes, innerW, listBudget, bodyY, spin)
		body = append(body, rows...)
		m.hqSideRows = append(m.hqSideRows, hits...)
		if m.hqSideFocused {
			hint = "↑↓ · ↵ open · / hist · ←→"
			if m.hqSideCursor < len(nodes) {
				switch nodes[m.hqSideCursor].kind {
				case hqNodeTopic:
					hint = "↵ open · / · ←→"
					if width >= 38 {
						hint = "↵ open · / hist · ←→"
					}
				case hqNodeOtherTopics:
					hint = "↵ toggle · / history · ←→"
				case hqNodeNative:
					hint = "↵ inspect · / history · ←→"
				}
			}
		}
	} else if m.hqSideTab == hqTabCron {
		rows, hits := m.renderCronBody(cronRows, innerW, listBudget, bodyY, spin)
		body = append(body, rows...)
		m.hqSideRows = append(m.hqSideRows, hits...)
		if m.hqSideFocused {
			hint = m.cronHint(cronRows, width-5)
		}
	} else {
		body = append(body, m.renderHQNotesBody(notes, innerW, listBudget, x+1, bodyY)...)
		if m.hqSideFocused {
			hint = "↵ use · v view · e edit · x del · ←→"
			if lipgloss.Width(hint) > width-5 {
				hint = "↵use v:view e:edit x:del ←→"
			}
			if len(notes) == 0 {
				hint = "n new note · ←→ tabs"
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

// hqTabLabels are the labels of the three tabs, as full as fits in width with separators
// between them. The Cron count goes first, then the long name of the first tab.
func hqTabLabels(notes, jobs, width int) [hqTabCount]string {
	const topics, agents = "◈ Topics & Agents", "◈ Agents"
	notesN, cronN := fmt.Sprintf("Notes (%d)", notes), "Cron"
	if jobs > 0 {
		cronN = fmt.Sprintf("Cron (%d)", jobs)
	}
	ladder := [][hqTabCount]string{
		{topics, notesN, cronN}, {topics, notesN, "Cron"},
		{agents, notesN, cronN}, {agents, notesN, "Cron"}, {agents, "Notes", "Cron"},
	}
	for _, labels := range ladder {
		if lipgloss.Width(strings.Join(labels[:], " │ ")) <= width {
			return labels
		}
	}
	return ladder[len(ladder)-1]
}

func (m *Model) renderHQListBody(nodes []hqSideNode, width, budget, top int, spin string) ([]string, []hqHitRow) {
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

	totalAgents := 0
	for _, node := range entries {
		if node.kind == hqNodeAgent || node.kind == hqNodeNative {
			totalAgents++
		}
	}
	agentHeading := fmt.Sprintf("SUB-AGENTS (%d)", totalAgents)
	sections := make(map[int]string)
	var hasTopics, hasAgents bool
	for i, node := range window {
		switch {
		case node.kind == hqNodeTopic && !hasTopics && spare > 0:
			sections[i], hasTopics = "TOPICS", true
			spare--
		case node.kind == hqNodeOtherTopics && !hasTopics:
			// "▸/▾ Other topics (N)" already heads the topics group; don't insert a duplicate TOPICS heading below it.
			hasTopics = true
		case (node.kind == hqNodeAgent || node.kind == hqNodeNative) && !hasAgents && spare > 0:
			sections[i], hasAgents = agentHeading, true
			spare--
		}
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
	if showHistory {
		addRow(history)
	}
	return lines, hits
}

// hqTopicSpinState picks the icon of a topic nobody is working on; a working one shows the
// spinner.
func hqTopicSpinState(state hqTopicState) spinState {
	switch state {
	case hqTopicState(core.HQTopicBlocked):
		return spinBlocked
	case hqTopicUnread:
		return spinUnread
	case hqTopicState(core.HQTopicParked):
		return spinPaused
	case hqTopicState(core.HQTopicDone):
		return spinDone
	}
	return spinIdle
}

func hqSideRowSubWidth(_ hqSideNode, width int) int {
	return max(8, width-5) // under the title: "     "
}

func hqAgentTopicLabel(node hqSideNode) string {
	if node.topic == nil {
		return ""
	}
	lbl := "◈ " + hqOneLine(node.topic.Title)
	if len(node.topics) > 1 {
		lbl += fmt.Sprintf(" +%d", len(node.topics)-1)
	}
	return lbl
}

func hqSideRowNeedsSecondLine(node hqSideNode, width int) bool {
	var summary string
	switch node.kind {
	case hqNodeTopic:
		summary = node.topic.summary
	case hqNodeAgent:
		if node.topic != nil && strings.TrimSpace(node.session.summary) != "" && node.session.summary != "idle" {
			return true // 1st line for topic tag, 2nd line for live/recent summary
		}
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
	lead, subLead := bar+" ", bar+"    "
	var title, summary, right string
	switch node.kind {
	case hqNodeMain:
		title = "◈ Main · Esc return"
	case hqNodeAgent:
		it := node.session
		glyph := stateIcon(spinIdle, nil)
		switch {
		case it.blocked() || it.unread:
			glyph = attentionIcon(it.attn, nil)
		case it.working:
			glyph = renderSpinner(spin, it.snap.Task.ID)
		}
		title, summary = it.title, it.summary
		if node.number >= 1 && node.number <= 9 {
			lead += styleDim.Render(fmt.Sprintf("[%d]", node.number)) + " "
		}
		lead += glyph + " "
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
		if it.state == hqTopicWorking {
			lead += renderSpinner(spin, it.Slug) + " "
		} else {
			lead += stateIcon(hqTopicSpinState(it.state), nil) + " "
		}
		title, summary = it.Title, it.summary
		var badges []string
		if it.blocked > 0 {
			badges = append(badges, stateIcon(spinBlocked, nil)+styleWarnBadge.Render(" "+strconv.Itoa(it.blocked)))
		}
		if it.working > 0 {
			badges = append(badges, renderSpinner(spin, it.Slug)+styleRunBadge.Render(" "+strconv.Itoa(it.working)))
		}
		if it.unread > 0 {
			badges = append(badges, stateIcon(spinUnread, nil)+styleUnreadBadge.Render(" "+strconv.Itoa(it.unread)))
		}
		if owned := it.ownedCount; owned > 0 {
			label := pluralize(owned, "sub-agent", "sub-agents")
			// The badges leave the title what they can: the short form makes room for it.
			taken := lipgloss.Width(lead) + lipgloss.Width(hqOneLine(it.Title)) + lipgloss.Width(strings.Join(append(badges, label, it.elapsed), " ")) + 2
			if width <= 42 || taken > width {
				label = fmt.Sprintf("×%d", owned)
			}
			badges = append(badges, styleDim.Render(label))
		}
		if age := it.elapsed; age != "" {
			badges = append(badges, styleDim.Render(age))
		}
		right = strings.Join(badges, " ")
	case hqNodeSharedAgents:
		lead += styleDim.Render("└ ↪") + " "
		avail := max(1, width-lipgloss.Width(lead))
		rendered := formatSharedAgentsInline(node.shared, avail, selected)
		return []string{clipANSIWidth(lead+rendered, width)}
	case hqNodeNative:
		sub := node.native
		glyph := stateIcon(spinIdle, nil)
		switch sub.Status {
		case "running":
			glyph = renderSpinner(spin, node.key)
		case "error":
			glyph = stateIcon(spinError, nil)
		case "done":
			glyph = stateIcon(spinDone, nil)
		}
		lead += glyph + " "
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
	if detailLines > 0 && node.kind == hqNodeAgent {
		subW := max(1, width-lipgloss.Width(subLead))
		subStyle := styleDim
		topicStyle := styleMuted
		if hovered {
			subStyle = styleMuted
			topicStyle = styleText
		}
		cleanSum := hqOneLine(summary)
		topicLbl := hqAgentTopicLabel(node)
		if topicLbl != "" {
			if detailLines >= 2 && cleanSum != "" && cleanSum != "idle" {
				lines = append(lines, subLead+topicStyle.Render(truncateDisplay(topicLbl, subW)))
				lines = append(lines, subLead+subStyle.Render(truncateDisplay(cleanSum, subW)))
			} else if cleanSum != "" && cleanSum != "idle" && subW >= 22 {
				maxTopic := min(lipgloss.Width(topicLbl), max(10, subW/2))
				tPart := topicStyle.Render(truncateDisplay(topicLbl, maxTopic))
				sep := styleDim.Render(" · ")
				rem := subW - lipgloss.Width(tPart) - 3
				if rem >= 6 {
					lines = append(lines, subLead+tPart+sep+subStyle.Render(truncateDisplay(cleanSum, rem)))
				} else {
					lines = append(lines, subLead+topicStyle.Render(truncateDisplay(topicLbl, subW)))
				}
			} else {
				lines = append(lines, subLead+topicStyle.Render(truncateDisplay(topicLbl, subW)))
			}
		} else {
			orphanTxt := "no topic"
			if cleanSum != "" && cleanSum != "idle" {
				orphanTxt = "no topic · " + cleanSum
			}
			lines = append(lines, subLead+subStyle.Render(truncateDisplay(orphanTxt, subW)))
		}
		return lines
	}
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

func formatSharedAgentsInline(refs []hqSharedAgentRef, avail int, selected bool) string {
	if len(refs) == 0 || avail <= 0 {
		return ""
	}
	nameStyle := styleMuted
	if selected {
		nameStyle = styleSelectName
	}
	// Format each ref as "[1] name" (or bare "name" if >9), packing as many as fit cleanly
	// and appending a compact "+N" suffix when remaining refs don't fit on one line.
	labelFor := func(ref hqSharedAgentRef, maxName int) (styled string, plainW int) {
		prefix := ""
		if ref.number >= 1 && ref.number <= 9 {
			prefix = fmt.Sprintf("[%d] ", ref.number)
		}
		name := hqOneLine(ref.session.title)
		if maxName > 0 {
			name = truncateDisplay(name, maxName)
		}
		if prefix != "" {
			styled = styleDim.Render(strings.TrimSpace(prefix)) + " " + nameStyle.Render(name)
		} else {
			styled = nameStyle.Render(name)
		}
		return styled, lipgloss.Width(prefix) + lipgloss.Width(name)
	}
	sep := styleDim.Render(" · ")
	const sepW = 3
	var parts []string
	used := 0
	overflow := ""
	for i, ref := range refs {
		rem := len(refs) - i - 1
		tailReserve := 0
		if rem > 0 {
			tailReserve = len(fmt.Sprintf(" +%d", rem))
		}
		prefixW := 0
		if ref.number >= 1 && ref.number <= 9 {
			prefixW = 4
		}
		addSep := 0
		if i > 0 {
			addSep = sepW
		}
		spaceLeft := avail - used - addSep - tailReserve
		if i > 0 && spaceLeft < prefixW+5 {
			overflow = styleDim.Render(fmt.Sprintf("+%d", len(refs)-i))
			break
		}
		maxName := max(4, spaceLeft-prefixW)
		if len(refs) > 1 && i < len(refs)-1 {
			// Cap very long titles so the second shared agent also has room to appear.
			capPer := max(10, (avail-sepW)/min(len(refs), 2)-prefixW)
			if maxName > capPer {
				maxName = capPer
			}
		}
		st, w := labelFor(ref, maxName)
		if i > 0 {
			parts = append(parts, sep+st)
			used += sepW + w
		} else {
			parts = append(parts, st)
			used += w
		}
	}
	out := strings.Join(parts, "")
	if overflow != "" {
		out += " " + overflow
	}
	return out
}

func (m *Model) chatPaneWidth() int {
	return m.width
}
