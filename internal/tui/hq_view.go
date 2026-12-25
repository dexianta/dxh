package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

// renderHQChat adapts HQ folders, dialog, and the topic pane to the available width.
// - Wide (>=124 cols): Left (folders only) | Center (dialog) | Right (metadata & agents)
// - Medium (92-123 cols): Center (dialog) | Right (metadata & agents) + toggleable Left folders drawer
// - Narrow (<92 cols): Full-width dialog + persistent top strip + toggleable folders / agents drawers
func (m *Model) renderHQChat(snap manager.TaskSnapshot) string {
	spin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	rootID := m.activeHQRootID()
	m.clearHQHitboxes()
	m.sidebarRows = nil
	m.sidebarX, m.sidebarEndX, m.sidebarTopY, m.sidebarEndY = 0, -1, 0, -1
	m.notesFloatRows = nil
	m.tipX, m.tipEndX, m.tipTopY, m.tipEndY = 0, -1, 0, -1
	m.noteDelPopX, m.noteDelPopEndX, m.noteDelPopTopY, m.noteDelPopEndY = 0, -1, 0, -1
	m.noteDelYesY, m.noteDelNoY = -1, -1

	leftW := m.hqFoldersWidth()
	sideW := m.hqSideWidth()
	if sideW > 0 {
		m.hqDrawerOpen = false
		if leftW > 0 {
			m.hqFoldersDrawerOpen = false
		}
		chatW := m.chatPaneWidth()
		chatLines := m.renderChatMainPane(snap, chatW, spin)

		// In 2-pane mode (92..123 cols), place a compact clickable folders chip on the center divider.
		if leftW == 0 && len(chatLines) > 1 {
			line, x0, x1 := m.renderHQMediumFolderDivider(rootID, chatW, spin)
			chatLines[1] = line
			if x1 >= x0 {
				m.hqFolderBadgeX, m.hqFolderBadgeEndX, m.hqFolderBadgeY = x0, x1, 1
			}
		}

		// If the user opened the Folders drawer in 2-pane mode, overlay it over the center chat pane.
		if leftW == 0 && (m.hqFoldersDrawerOpen || m.hqFoldersFocused) {
			m.overlayHQFoldersDrawer(chatLines, rootID, chatW, 0, spin)
		}

		var leftLines []string
		if leftW > 0 {
			leftLines = m.renderHQFoldersPane(rootID, leftW, m.height, spin)
			m.hqFoldersX = 0
			m.hqFoldersEndX = leftW - 1
			m.hqFoldersTopY = 0
			m.hqFoldersEndY = m.height - 1
		}

		sideX := chatW + 1
		if leftW > 0 {
			sideX = leftW + 1 + chatW + 1
		}
		sideLines := m.renderHQSidePane(rootID, snap, sideW, m.height, spin)
		m.hqSideX = sideX
		m.hqSideEndX = sideX + sideW - 1
		m.hqSideTopY = 0
		m.hqSideEndY = m.height - 1

		// When hovering a row in the right HQ pane, float an untruncated peek card
		// beside the right divider without shifting any rows under the pointer.
		if m.hqHoverKey != "" && !m.hqFoldersDrawerOpen && !m.hqFoldersFocused {
			m.overlayHQHoverCard(chatLines, rootID, chatW, spin)
		}

		leftStyle := styleDivider
		if m.hqFoldersFocused {
			leftStyle = stylePromptCaret
		}
		rightStyle := styleDivider
		if m.hqSideFocused {
			rightStyle = stylePromptCaret
		}
		lBar, lCross := leftStyle.Render("│"), leftStyle.Render("┼")
		rBar, rCross := rightStyle.Render("│"), rightStyle.Render("┼")

		out := make([]string, m.height)
		for y := 0; y < m.height; y++ {
			mid := ""
			if y < len(chatLines) {
				mid = clipANSIWidth(chatLines[y], chatW)
			}
			right := ""
			if y < len(sideLines) {
				right = clipANSIWidth(sideLines[y], sideW)
			}
			rSep := rBar
			if y == 1 {
				rSep = rCross
			}
			if leftW > 0 {
				left := ""
				if y < len(leftLines) {
					left = clipANSIWidth(leftLines[y], leftW)
				}
				lSep := lBar
				if y == 1 {
					lSep = lCross
				}
				out[y] = padStyledWidth(left, leftW) + lSep + padStyledWidth(mid, chatW) + rSep + padStyledWidth(right, sideW)
			} else {
				out[y] = padStyledWidth(mid, chatW) + rSep + padStyledWidth(right, sideW)
			}
		}
		return strings.Join(out, "\n")
	}

	// Narrow fallback (or user hid side panes via Ctrl+\): full-width chat + persistent HQ strip in row 1.
	mainLines := m.renderChatMainPane(snap, m.width, spin)
	if len(mainLines) > 1 {
		line, fx0, fx1, ax0, ax1 := m.renderHQNarrowDivider(rootID, snap, m.width, spin)
		mainLines[1] = line
		if fx1 >= fx0 {
			m.hqFolderBadgeX, m.hqFolderBadgeEndX, m.hqFolderBadgeY = fx0, fx1, 1
		}
		if ax1 >= ax0 {
			m.hqBadgeX, m.hqBadgeEndX, m.hqBadgeY = ax0, ax1, 1
		}
	}

	if m.hqFoldersDrawerOpen || m.hqFoldersFocused {
		m.overlayHQFoldersDrawer(mainLines, rootID, m.width, 0, spin)
	} else if m.hqDrawerOpen || m.hqSideFocused {
		const topY = 2
		overlayLimitY := m.chatComposerTopY - 1
		if overlayLimitY <= 0 || overlayLimitY > len(mainLines)-3 {
			overlayLimitY = len(mainLines) - 3
		}
		if m.chatProseEndY >= topY && m.chatProseEndY < overlayLimitY {
			overlayLimitY = m.chatProseEndY
		}
		availH := overlayLimitY - topY + 1
		if availH >= 4 {
			drawerW := min(m.width-2, 76)
			if drawerW < 28 {
				drawerW = max(16, m.width)
			}
			drawerX := max(0, (m.width-drawerW)/2)
			drawerLines := m.renderHQNarrowDrawer(rootID, snap, drawerW, availH, spin, topY)
			if len(drawerLines) > 0 {
				m.hqSideX = drawerX
				m.hqSideEndX = drawerX + drawerW - 1
				m.hqSideTopY = topY
				rendered := 0
				for i, dLine := range drawerLines {
					y := topY + i
					if y > overlayLimitY || y >= len(mainLines) {
						break
					}
					if drawerX == 0 {
						mainLines[y] = padStyledWidth(clipANSIWidth(dLine, m.width), m.width)
					} else {
						mainLines[y] = overlayCenteredBox(mainLines[y], drawerX, dLine, m.width)
					}
					rendered++
				}
				m.hqSideEndY = topY + rendered - 1
			}
		} else {
			m.hqSideFocused = false
			m.hqDrawerOpen = false
		}
	}

	return strings.Join(mainLines, "\n")
}

func (m *Model) overlayHQFoldersDrawer(mainLines []string, rootID string, paneW, paneX int, spin string) {
	const topY = 2
	overlayLimitY := m.chatComposerTopY - 1
	if overlayLimitY <= 0 || overlayLimitY > len(mainLines)-3 {
		overlayLimitY = len(mainLines) - 3
	}
	if m.chatProseEndY >= topY && m.chatProseEndY < overlayLimitY {
		overlayLimitY = m.chatProseEndY
	}
	availH := overlayLimitY - topY + 1
	if availH < 4 {
		m.closeHQFolders()
		return
	}
	drawerW := min(paneW-2, 52)
	if drawerW < 26 {
		drawerW = max(16, paneW)
	}
	drawerX := max(0, (paneW-drawerW)/2)
	drawerLines := m.renderHQFoldersDrawer(rootID, drawerW, availH, spin, topY)
	if len(drawerLines) == 0 {
		return
	}
	m.hqFoldersX = paneX + drawerX
	m.hqFoldersEndX = paneX + drawerX + drawerW - 1
	m.hqFoldersTopY = topY
	rendered := 0
	for i, dLine := range drawerLines {
		y := topY + i
		if y > overlayLimitY || y >= len(mainLines) {
			break
		}
		if drawerX == 0 {
			mainLines[y] = padStyledWidth(clipANSIWidth(dLine, paneW), paneW)
		} else {
			mainLines[y] = overlayCenteredBox(mainLines[y], drawerX, dLine, paneW)
		}
		rendered++
	}
	m.hqFoldersEndY = topY + rendered - 1
}

func (m *Model) renderHQMediumFolderDivider(rootID string, width int, spin string) (string, int, int) {
	folders := m.hqFolderItems(rootID)
	proj := m.hqProjectLabel(rootID)
	if proj == "" {
		proj = "folders"
	}
	otherBlocked := 0
	for _, f := range folders {
		if !f.archived && !f.active && f.blocked > 0 {
			otherBlocked += f.blocked
		}
	}
	parts := []string{styleDim.Render("←") + " " + styleMuted.Render(truncateDisplay(proj, max(8, width/3)))}
	if len(folders) > 1 {
		parts = append(parts, styleDim.Render(fmt.Sprintf("%d folders", len(folders))))
	}
	if otherBlocked > 0 {
		parts = append(parts, styleWarnBadge.Render(fmt.Sprintf("▲%d", otherBlocked)))
	}
	label := " " + strings.Join(parts, styleDim.Render(" · ")) + " "
	labelW := lipgloss.Width(label)
	if labelW+2 > width {
		return styleDivider.Render(strings.Repeat("─", width)), 0, -1
	}
	leftW := 1
	rightW := max(0, width-leftW-labelW)
	line := styleDivider.Render(strings.Repeat("─", leftW)) + label + styleDivider.Render(strings.Repeat("─", rightW))
	return line, leftW, leftW + labelW - 1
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

func (m *Model) renderHQNarrowDivider(rootID string, snap manager.TaskSnapshot, width int, spin string) (string, int, int, int, int) {
	items := m.hqItems(rootID)
	blocked, working, unread, workers := hqWorkerCounts(items)

	// Optional left folder-switcher chip in narrow mode when space allows.
	folderLabel := ""
	if proj := m.hqProjectLabel(rootID); proj != "" && !m.inHQWorker() {
		folderLabel = " " + styleDim.Render("←") + " " + styleMuted.Render(truncateDisplay(proj, max(6, width/4))) + " "
	}

	var parts []string
	if m.inHQWorker() {
		name := strings.Join(strings.Fields(snap.Task.Name), " ")
		if name == "" {
			name = snap.Task.ID
		}
		parts = append(parts, stylePromptCaret.Render("◈ HQ")+" "+styleDim.Render("›")+" "+styleBold.Render(truncateDisplay(name, max(8, width/4))))
		if blocked > 0 {
			parts = append(parts, styleWarnBadge.Render(fmt.Sprintf("▲%d", blocked)))
		}
		if working > 0 {
			parts = append(parts, styleRunBadge.Render(fmt.Sprintf("%s%d", spin, working)))
		}
		if width >= 58 {
			parts = append(parts, styleMuted.Render("Esc HQ · → list"))
		} else {
			parts = append(parts, styleMuted.Render("Esc · →"))
		}
	} else {
		parts = append(parts, stylePromptCaret.Render("◈ HQ"))
		if workers > 0 {
			parts = append(parts, styleMuted.Render(pluralize(workers, "agent", "agents")))
		} else {
			parts = append(parts, styleDim.Render("0 agents"))
		}
		if blocked > 0 {
			parts = append(parts, styleWarnBadge.Render(fmt.Sprintf("▲%d blocked", blocked)))
		}
		if working > 0 {
			parts = append(parts, styleRunBadge.Render(fmt.Sprintf("%s%d live", spin, working)))
		} else if unread > 0 {
			parts = append(parts, styleUnreadBadge.Render(fmt.Sprintf("●%d", unread)))
		}
		parts = append(parts, styleDim.Render("→ list"))
	}

	buildLabel := func(ps []string) string {
		return " " + strings.Join(ps, styleDim.Render(" · ")) + " "
	}
	label := buildLabel(parts)
	folderW := lipgloss.Width(folderLabel)
	if folderW > 0 && folderW+lipgloss.Width(label)+4 > width {
		folderLabel = ""
		folderW = 0
	}
	if lipgloss.Width(label)+4 > width {
		// Compact narrow fallback label that still preserves blockers and the → cue.
		var compact []string
		compact = append(compact, stylePromptCaret.Render("◈ HQ"))
		if blocked > 0 {
			compact = append(compact, styleWarnBadge.Render(fmt.Sprintf("▲%d", blocked)))
		} else if working > 0 {
			compact = append(compact, styleRunBadge.Render(fmt.Sprintf("%s%d", spin, working)))
		} else if workers > 0 {
			compact = append(compact, styleMuted.Render(fmt.Sprintf("%d agents", workers)))
		}
		if m.inHQWorker() {
			compact = append(compact, styleDim.Render("Esc·→"))
		} else {
			compact = append(compact, styleDim.Render("→"))
		}
		label = buildLabel(compact)
	}
	labelW := lipgloss.Width(label)
	if labelW+2 > width {
		return styleDivider.Render(strings.Repeat("─", width)), 0, -1, 0, -1
	}
	if folderW > 0 && folderW+labelW+3 <= width {
		fx0 := 1
		fx1 := fx0 + folderW - 1
		midW := max(1, width-1-folderW-labelW-1)
		ax0 := 1 + folderW + midW
		ax1 := ax0 + labelW - 1
		rightW := max(0, width-ax1-1)
		line := styleDivider.Render("─") + folderLabel + styleDivider.Render(strings.Repeat("─", midW)) + label + styleDivider.Render(strings.Repeat("─", rightW))
		return line, fx0, fx1, ax0, ax1
	}
	leftW := max(1, width-labelW-1)
	rightW := max(0, width-leftW-labelW)
	line := styleDivider.Render(strings.Repeat("─", leftW)) + label + styleDivider.Render(strings.Repeat("─", rightW))
	return line, 0, -1, leftW, leftW + labelW - 1
}

func (m *Model) renderHQFoldersPane(rootID string, width, height int, spin string) []string {
	folders := m.hqFolderItems(rootID)

	titleStyle := styleDrawerTitle
	if m.hqFoldersFocused {
		titleStyle = styleUserLabel
	}
	leftHead := " " + titleStyle.Render("FOLDERS")
	if m.hqFoldersFocused && width >= 22 {
		leftHead += stylePromptCaret.Render(" · focus")
	}
	rightHead := styleDim.Render(fmt.Sprintf("%d ", len(folders)))
	if lipgloss.Width(leftHead)+lipgloss.Width(rightHead)+1 > width {
		leftHead = clipANSIWidth(leftHead, max(6, width-lipgloss.Width(rightHead)-1))
	}
	header := leftHead + strings.Repeat(" ", max(1, width-lipgloss.Width(leftHead)-lipgloss.Width(rightHead))) + rightHead

	divStyle := styleDivider
	if m.hqFoldersFocused {
		divStyle = stylePromptCaret
	}
	topDiv := divStyle.Render(strings.Repeat("─", width))
	botDiv := styleDivider.Render(strings.Repeat("─", width))
	nav := "← pick · Ctrl+P cat"
	if m.hqFoldersFocused {
		nav = "↵ open · " + m.hqFolderArchivedHint()
	}
	footer := []string{botDiv}
	if !m.hqFolderNewMode {
		footer = append(footer, " "+styleDim.Render(nav))
	}
	footer = append(footer, " "+styleDim.Render(m.hqFolderFooterHint(width-1)))
	bodyBudget := max(1, height-2-len(footer))
	bodyLines, hits := m.renderHQFoldersBody(folders, width, bodyBudget, 2, spin)
	m.hqFoldersRows = hits

	out := make([]string, 0, height)
	out = append(out, padStyledWidth(clipANSIWidth(header, width), width))
	out = append(out, topDiv)
	for _, ln := range bodyLines {
		out = append(out, padStyledWidth(clipANSIWidth(ln, width), width))
	}
	for len(out) < height-len(footer) {
		out = append(out, strings.Repeat(" ", width))
	}
	for _, line := range footer {
		out = append(out, padStyledWidth(clipANSIWidth(line, width), width))
	}
	if len(out) > height {
		out = out[:height]
	}
	return out
}

func (m *Model) renderHQFoldersDrawer(rootID string, boxW, maxHeight int, spin string, topY int) []string {
	folders := m.hqFolderItems(rootID)
	innerW := max(14, boxW-2)
	maxInner := max(2, maxHeight-2)

	bStyle := stylePromptCaret
	title := fmt.Sprintf("◈ HQ FOLDERS (%d)", len(folders))
	topLabel := " " + styleUserLabel.Render(truncateDisplay(title, max(8, innerW-4))) + " "
	topFill := max(0, innerW-1-lipgloss.Width(topLabel))
	topBorder := bStyle.Render("╭─") + topLabel + bStyle.Render(strings.Repeat("─", topFill)+"╮")

	botLabel := " " + styleDim.Render(m.hqFolderFooterHint(innerW-3)) + " "
	botFill := max(0, innerW-1-lipgloss.Width(botLabel))
	botBorder := bStyle.Render("╰─") + botLabel + bStyle.Render(strings.Repeat("─", botFill)+"╯")

	bodyLines, hits := m.renderHQFoldersBody(folders, innerW, maxInner, topY+1, spin)
	m.hqFoldersRows = hits

	vBar := bStyle.Render("│")
	out := make([]string, 0, len(bodyLines)+2)
	out = append(out, topBorder)
	for _, row := range bodyLines {
		out = append(out, vBar+padStyledWidth(clipANSIWidth(row, innerW), innerW)+vBar)
	}
	out = append(out, botBorder)
	return out
}

func (m *Model) hqFolderArchivedHint() string {
	if m.hqFoldersShowArchived {
		return "a hide ⊘"
	}
	return "a archived"
}

func (m *Model) hqFolderFooterHint(width int) string {
	if m.hqFolderNewMode {
		for _, hint := range []string{"↵ create HQ · Esc cancel", "↵ HQ · Esc cancel", "↵ · Esc"} {
			if lipgloss.Width(hint) <= width {
				return hint
			}
		}
		return ""
	}
	const actions = "* pin · + new · - arch"
	archived := m.hqFolderArchivedHint()
	for _, hint := range []string{
		"↵ open · " + actions + " · " + archived,
		actions + " · " + archived,
		actions,
		"* pin + new - arch a⊘",
		"*pin +new -arch a⊘",
		"* + - a",
	} {
		if lipgloss.Width(hint) <= width {
			return hint
		}
	}
	return ""
}

func (m *Model) renderHQFoldersBody(folders []hqFolderItem, width, budget, startY int, spin string) ([]string, []hqFolderHitRow) {
	var lines []string
	if m.hqFolderNewMode {
		path := truncateLeft(stripTerminalControl(string(m.hqFolderNewBuf)), width-4)
		lines = append(lines, " "+stylePromptCaret.Render("+ ")+styleText.Render(path)+stylePromptCaret.Render("_"))
	}
	listBudget := budget - len(lines)
	if listBudget <= 0 {
		return lines, nil
	}
	if len(folders) == 0 {
		return append(lines, " "+styleDim.Render("No folders")), nil
	}
	m.syncHQFoldersCursor(folders)

	maxVisible := listBudget
	if maxVisible < len(folders) && listBudget >= 3 {
		maxVisible = listBudget - 2
	}
	if m.hqFoldersCursor < m.hqFoldersScroll {
		m.hqFoldersScroll = m.hqFoldersCursor
	}
	if m.hqFoldersCursor >= m.hqFoldersScroll+maxVisible {
		m.hqFoldersScroll = m.hqFoldersCursor - maxVisible + 1
	}
	if m.hqFoldersScroll > max(0, len(folders)-maxVisible) {
		m.hqFoldersScroll = max(0, len(folders)-maxVisible)
	}
	if m.hqFoldersScroll < 0 {
		m.hqFoldersScroll = 0
	}

	var hits []hqFolderHitRow
	start := m.hqFoldersScroll
	if start > 0 && listBudget >= 3 {
		lines = append(lines, " "+styleDim.Render(fmt.Sprintf("↑ %d more", start)))
	}
	rendered := 0
	for i := start; i < len(folders); i++ {
		moreAfter := i < len(folders)-1
		reserve := 0
		if moreAfter && listBudget >= 3 {
			reserve = 1
		}
		if len(lines)+1+reserve > budget {
			if rendered > 0 || len(lines)+1 > budget {
				break
			}
		}
		f := folders[i]
		y0 := startY + len(lines)
		lines = append(lines, renderHQFolderRow(f, m.hqFoldersFocused && m.hqFoldersCursor == i, width, spin))
		hits = append(hits, hqFolderHitRow{yStart: y0, yEnd: y0, cwd: f.cwd})
		rendered++
	}
	if hiddenBelow := len(folders) - (start + rendered); hiddenBelow > 0 && len(lines) < budget {
		lines = append(lines, " "+styleDim.Render(fmt.Sprintf("↓ %d more", hiddenBelow)))
	}
	if len(lines) > budget {
		lines = lines[:budget]
	}
	return lines, hits
}

func renderHQFolderRow(f hqFolderItem, selected bool, width int, spin string) string {
	bg := func(st lipgloss.Style) lipgloss.Style {
		if selected {
			return st.Background(colorSelectBg)
		}
		return st
	}
	sp := func(n int) string {
		if n <= 0 {
			return ""
		}
		s := strings.Repeat(" ", n)
		if selected {
			return bg(lipgloss.NewStyle()).Render(s)
		}
		return s
	}

	bar := sp(1)
	if selected {
		bar = bg(styleSelectBar).Render("▌")
	} else if f.active && !f.archived {
		bar = stylePromptCaret.Render("▸")
	}

	prefix := ""
	if f.archived {
		prefix = bg(styleDim).Render("⊘") + sp(1)
	}
	if f.pinned {
		pinStyle := styleWarnBadge
		if f.archived {
			pinStyle = styleDim
		}
		prefix += bg(pinStyle).Render("★") + sp(1)
	}

	// Rolled-up HQ status badge: blocked > working > unread.
	badge := ""
	switch {
	case f.archived:
	case f.blocked > 0:
		badge = bg(styleWarnBadge).Render(fmt.Sprintf("▲%d", f.blocked))
	case f.working > 0:
		badge = bg(styleRunBadge).Render(fmt.Sprintf("%s%d", spin, f.working))
	case f.unread > 0:
		badge = bg(styleUnreadBadge).Render("●")
	}
	right := ""
	if badge != "" {
		right = sp(1) + badge + sp(1)
	}
	rightW := lipgloss.Width(right)

	lead := bar + sp(1) + prefix
	labelAvail := width - lipgloss.Width(lead) - rightW
	if labelAvail < 4 && rightW > 0 {
		right = ""
		rightW = 0
		labelAvail = max(3, width-lipgloss.Width(lead)-1)
	}

	lblStyle := styleMuted
	if f.archived {
		lblStyle = styleDim
	} else if selected {
		lblStyle = styleSelectName
	} else if f.active {
		lblStyle = styleBold
	} else if f.rootID != "" {
		lblStyle = styleText
	}
	row := lead + bg(lblStyle).Render(truncateDisplay(f.label, max(3, labelAvail)))
	if gap := width - lipgloss.Width(row) - rightW; gap > 0 {
		row += sp(gap)
	}
	row += right
	if rem := width - lipgloss.Width(row); rem > 0 {
		row += sp(rem)
	}
	return clipANSIWidth(row, width)
}

func (m *Model) renderHQSideMetadata(rootID string, active manager.TaskSnapshot, nodes []hqSideNode, width int, spin string) []string {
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

	var open, done, live, blocked, notes, cleared int
	for _, node := range nodes {
		switch node.kind {
		case hqNodeTopic:
			if node.topic.Status == core.HQTopicDone {
				done++
			} else {
				open++
			}
		case hqNodeAgent:
			if node.session.blocked() {
				blocked++
			} else if node.session.working {
				live++
			}
		case hqNodeHistory:
			done += node.doneTopics
		}
	}
	for _, note := range m.mgr.ListParked() {
		if note.Cwd != "" && hq.ProjectRoot(note.Cwd) == project {
			notes++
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
	add(live, "live", spin, styleRunBadge)
	add(blocked, "blocked", "▲", styleWarnBadge)
	add(done, "done", "✓", styleMuted)
	add(notes, pluralizeWord(notes, "note", "notes"), "◇", styleMuted)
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

func (m *Model) renderHQSidePane(rootID string, active manager.TaskSnapshot, width, height int, spin string) []string {
	nodes := m.hqSideNodes(rootID)

	titleStyle := styleDrawerTitle
	if m.hqSideFocused {
		titleStyle = styleUserLabel
	}
	leftHead := " " + styleBrand.Render("◈") + " " + titleStyle.Render("HQ")
	if m.hqSideFocused {
		leftHead += stylePromptCaret.Render(" · focus")
	} else if proj := m.hqProjectLabel(rootID); proj != "" && width >= 34 {
		leftHead += styleDim.Render(" · ") + styleMuted.Render(truncateDisplay(proj, max(6, width-20)))
	}
	var blocked, working, unread int
	for _, node := range nodes {
		if node.kind != hqNodeAgent {
			continue
		}
		switch {
		case node.session.blocked():
			blocked++
		case node.session.working:
			working++
		case node.session.unread:
			unread++
		}
	}
	var badges []string
	if blocked > 0 {
		badges = append(badges, styleWarnBadge.Render(fmt.Sprintf("▲%d", blocked)))
	}
	if working > 0 {
		badges = append(badges, styleRunBadge.Render(fmt.Sprintf("%s%d", spin, working)))
	}
	if unread > 0 && blocked == 0 && working == 0 {
		badges = append(badges, styleUnreadBadge.Render(fmt.Sprintf("●%d", unread)))
	}
	rightHead := strings.Join(badges, " ") + " "
	if lipgloss.Width(leftHead)+lipgloss.Width(rightHead)+1 > width {
		leftHead = clipANSIWidth(leftHead, max(6, width-lipgloss.Width(rightHead)-1))
	}
	header := leftHead + strings.Repeat(" ", max(1, width-lipgloss.Width(leftHead)-lipgloss.Width(rightHead))) + rightHead

	divStyle := styleDivider
	if m.hqSideFocused {
		divStyle = stylePromptCaret
	}
	topDiv := divStyle.Render(strings.Repeat("─", width))
	botDiv := styleDivider.Render(strings.Repeat("─", width))

	bodyBudget := max(1, height-4)
	var metaLines []string
	if bodyBudget >= 14 {
		metaLines = m.renderHQSideMetadata(rootID, active, nodes, width, spin)
	}
	listBudget := max(1, bodyBudget-len(metaLines))
	bodyLines, hits := m.renderHQListBody(nodes, active.Task.ID, width, listBudget, 2+len(metaLines), spin)
	m.hqSideRows = hits

	hint := " " + styleKeyHint.Render("→") + styleDim.Render(" focus · ") + styleKeyHint.Render("Ctrl+\\") + styleDim.Render(" hide")
	if m.hqSideFocused {
		if m.hqSideCursor >= 0 && m.hqSideCursor < len(nodes) && nodes[m.hqSideCursor].kind == hqNodeTopic {
			hint = " " + styleKeyHint.Render("↵") + styleDim.Render(" open · ") + styleKeyHint.Render("s") + styleDim.Render(" status · ") + styleKeyHint.Render("/") + styleDim.Render(" hist")
		} else {
			hint = " " + styleKeyHint.Render("↑↓") + styleDim.Render(" pick · ") + styleKeyHint.Render("↵") + styleDim.Render(" open · ") + styleKeyHint.Render("/") + styleDim.Render(" hist")
		}
	} else if m.inHQWorker() {
		hint = " " + styleKeyHint.Render("Esc") + styleDim.Render(" HQ · ") + styleKeyHint.Render("→") + styleDim.Render(" focus")
	}

	out := make([]string, 0, height)
	out = append(out, padStyledWidth(clipANSIWidth(header, width), width))
	out = append(out, topDiv)
	for _, ln := range metaLines {
		out = append(out, padStyledWidth(clipANSIWidth(ln, width), width))
	}
	for _, ln := range bodyLines {
		out = append(out, padStyledWidth(clipANSIWidth(ln, width), width))
	}
	for len(out) < height-2 {
		out = append(out, strings.Repeat(" ", width))
	}
	if len(out) < height-1 {
		out = append(out, botDiv)
	}
	if len(out) < height {
		out = append(out, padStyledWidth(clipANSIWidth(hint, width), width))
	}
	if len(out) > height {
		out = out[:height]
	}
	return out
}

func (m *Model) renderHQNarrowDrawer(rootID string, active manager.TaskSnapshot, boxW, maxHeight int, spin string, topY int) []string {
	nodes := m.hqSideNodes(rootID)
	innerW := boxW - 2
	border := stylePromptCaret
	title := " " + styleUserLabel.Render("◈ HQ") + " "
	top := border.Render("╭─") + title + border.Render(strings.Repeat("─", max(0, innerW-1-lipgloss.Width(title)))+"╮")
	hint := " " + styleDim.Render(truncateDisplay("↑↓ pick · ↵ open · / history · Esc close", innerW-3)) + " "
	bottom := border.Render("╰─") + hint + border.Render(strings.Repeat("─", max(0, innerW-1-lipgloss.Width(hint)))+"╯")

	var rows []string
	if maxHeight >= 13 {
		rows = m.renderHQSideMetadata(rootID, active, nodes, innerW, spin)
	}
	body, hits := m.renderHQListBody(nodes, active.Task.ID, innerW, maxHeight-len(rows)-2, topY+1+len(rows), spin)
	m.hqSideRows = hits
	out := []string{top}
	bar := border.Render("│")
	for _, row := range append(rows, body...) {
		out = append(out, bar+padStyledWidth(clipANSIWidth(row, innerW), innerW)+bar)
	}
	return append(out, bottom)
}

func (m *Model) renderHQListBody(nodes []hqSideNode, activeTaskID string, width, budget, top int, spin string) ([]string, []hqHitRow) {
	if budget < 1 {
		return nil, nil
	}
	if len(nodes) == 0 {
		return []string{" " + styleDim.Render("HQ unavailable")}, nil
	}
	m.syncHQCursor(nodes)
	var inspect []string
	if m.hqSideFocused && budget >= 9 {
		inspect = renderHQSideInspect(nodes[m.hqSideCursor], width, min(10, max(4, budget/3)), spin)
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
	var hasTopics, hasGeneral bool
	for i, node := range window {
		switch {
		case node.kind == hqNodeTopic && !hasTopics && spare > 0:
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
	if m.hqSideFocused {
		addDetail(nodes[m.hqSideCursor], 1)
	}
	for _, node := range window {
		addDetail(node, 1)
	}
	if m.hqSideFocused {
		addDetail(nodes[m.hqSideCursor], 2)
	}
	for _, node := range window {
		addDetail(node, 2)
	}

	var lines []string
	var hits []hqHitRow
	addRow := func(node hqSideNode) {
		y := top + len(lines)
		selected := m.hqSideFocused && node.key == m.hqSelectionKey
		hovered := !m.hqSideFocused && m.hqHoverKey == node.key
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
		return spin, styleRunBadge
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
			glyph, glyphStyle = spin, styleRunBadge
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
			badges = append(badges, styleRunBadge.Render(fmt.Sprintf("%s%d", spin, it.working)))
		}
		if it.unread > 0 {
			badges = append(badges, styleUnreadBadge.Render(fmt.Sprintf("●%d", it.unread)))
		}
		if len(it.agents) > 0 {
			label := pluralize(len(it.agents), "agent", "agents")
			if width < 42 {
				label = fmt.Sprintf("×%d", len(it.agents))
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

func (m *Model) overlayHQHoverCard(chatLines []string, rootID string, chatW int, spin string) {
	if chatW < 34 || m.hqHoverKey == "" {
		return
	}
	nodes := m.hqSideNodes(rootID)
	var target *hqSideNode
	for i := range nodes {
		if nodes[i].key == m.hqHoverKey {
			target = &nodes[i]
			break
		}
	}
	if target == nil {
		return
	}
	const topY = 2
	overlayLimitY := m.chatComposerTopY - 1
	if overlayLimitY <= 0 || overlayLimitY > len(chatLines)-3 {
		overlayLimitY = len(chatLines) - 3
	}
	availH := overlayLimitY - topY + 1
	if availH < 5 {
		return
	}
	cardW := min(58, max(32, chatW-2))
	maxH := min(availH, 16)
	cardLines := m.renderHQHoverCard(*target, cardW, maxH, spin)
	if len(cardLines) == 0 {
		return
	}
	startY := m.hqHoverY
	if startY < topY {
		startY = topY
	}
	if startY+len(cardLines)-1 > overlayLimitY {
		startY = max(topY, overlayLimitY-len(cardLines)+1)
	}
	cardX := max(0, chatW-cardW-1)
	for i, cLine := range cardLines {
		y := startY + i
		if y > overlayLimitY || y >= len(chatLines) {
			break
		}
		chatLines[y] = overlayCenteredBox(chatLines[y], cardX, cLine, chatW)
	}
}

func (m *Model) renderHQHoverCard(node hqSideNode, boxW, maxHeight int, spin string) []string {
	innerW := max(20, boxW-2)
	contentW := max(16, innerW-2)
	maxBody := max(2, maxHeight-2)
	border := stylePromptCaret

	var titleBadge, footerHint string
	var body []string
	addWrapped := func(prefix, text string, st lipgloss.Style, maxLines int) {
		clean := hqOneLine(text)
		if clean == "" || len(body) >= maxBody {
			return
		}
		lines := wrapPlain(prefix+clean, contentW)
		if maxLines > 0 && len(lines) > maxLines {
			lines = lines[:maxLines]
			lines[maxLines-1] = truncateDisplay(lines[maxLines-1]+"…", contentW)
		}
		for _, ln := range lines {
			if len(body) >= maxBody {
				break
			}
			body = append(body, " "+st.Render(truncateDisplay(ln, contentW)))
		}
	}

	switch node.kind {
	case hqNodeHQ, hqNodeAgent:
		it := node.session
		role := "AGENT"
		if node.kind == hqNodeHQ {
			role = "HQ"
		}
		statusLabel := "idle"
		statusStyle := styleMuted
		switch {
		case it.snap.Task.State == core.StateError:
			statusLabel, statusStyle = "error", styleErrBadge
		case it.snap.Task.State == core.StateNeedsInput:
			statusLabel, statusStyle = "needs input", styleWarnBadge
		case it.needsReply:
			statusLabel, statusStyle = "needs reply", styleWarnBadge
		case it.working:
			statusLabel, statusStyle = spin+" working", styleRunBadge
		case it.unread:
			statusLabel, statusStyle = "● unread", styleUnreadBadge
		}
		titleBadge = styleUserLabel.Render("◈ "+role) + " " + statusStyle.Render(statusLabel)
		footerHint = "Click to open · Esc in agent returns to HQ"
		if node.kind == hqNodeHQ {
			footerHint = "Click to open HQ"
		}
		addWrapped("", it.title, styleBold, 2)
		if node.topic != nil {
			addWrapped("Topic: ", node.topic.Title, styleMuted, 1)
		}
		meta := renderHQSessionMetadata(it.snap.Task, contentW)
		if it.elapsed != "" {
			meta = clipANSIWidth(meta+styleDim.Render(" · "+it.elapsed), contentW)
		}
		if len(body) < maxBody {
			body = append(body, " "+meta)
		}
		if cwd := shortenPath(it.snap.Task.Cwd); cwd != "" && len(body) < maxBody {
			loc := cwd
			if gs, ok := m.gitCache[it.snap.Task.Cwd]; ok && gs.Branch != "" {
				br := gs.Branch
				if gs.Dirty {
					br += "*"
				}
				loc += " · " + br
			}
			addWrapped("", loc, styleDim, 1)
		}
		if req := hqOneLine(it.snap.LastUser); req != "" {
			addWrapped("Ask: ", req, styleDim, 2)
		}
		detail := ""
		switch {
		case it.snap.PendingInput != nil:
			parts := []string{}
			if t := hqOneLine(it.snap.PendingInput.Title); t != "" {
				parts = append(parts, t)
			}
			if d := hqOneLine(it.snap.PendingInput.Details); d != "" && d != hqOneLine(it.snap.PendingInput.Title) {
				parts = append(parts, d)
			}
			if len(it.snap.PendingInput.Questions) > 0 {
				if q := hqOneLine(it.snap.PendingInput.Questions[0].Question); q != "" {
					parts = append(parts, q)
				}
			}
			detail = strings.Join(parts, " — ")
		case it.snap.Task.State == core.StateError && it.snap.Task.AttentionNote != "":
			detail = it.snap.Task.AttentionNote
		case it.working:
			detail = it.summary
			if act := hqOneLine(it.snap.LastActivity); act != "" && act != detail {
				detail = act
			}
		case it.snap.LastAssistant != "":
			detail = it.snap.LastAssistant
		default:
			detail = it.summary
		}
		if detail != "" {
			if len(body) < maxBody {
				body = append(body, " "+styleDivider.Render(strings.Repeat("─", contentW)))
			}
			addWrapped("", detail, styleText, max(2, maxBody-len(body)))
		}
	case hqNodeTopic:
		it := node.topic
		glyph, st := hqTopicGlyph(it.state, spin)
		titleBadge = st.Render(glyph+" "+string(it.state)) + " " + styleDim.Render(it.Slug)
		footerHint = pluralize(it.EntryCount, "entry", "entries") + " · Click to open · → s status · / history"
		addWrapped("", it.Title, styleBold, 2)
		if it.Summary != "" {
			addWrapped("", it.Summary, styleText, 3)
		}
		if it.NextStep != "" {
			addWrapped("Next: ", it.NextStep, styleMuted, 2)
		}
		if len(it.OpenQuestions) > 0 {
			addWrapped("Open: ", strings.Join(it.OpenQuestions, " · "), styleWarnBadge, 2)
		}
		for i := len(it.Decisions) - 1; i >= max(0, len(it.Decisions)-2); i-- {
			addWrapped("Decision: ", it.Decisions[i], styleMuted, 1)
		}
		if len(it.Refs) > 0 {
			addWrapped("Refs: ", strings.Join(it.Refs, " · "), styleDim, 1)
		}
		if len(it.agents) > 0 {
			var names []string
			for _, a := range it.agents {
				names = append(names, a.title+" ("+shortHarnessTag(a.provider)+")")
			}
			addWrapped("Agents: ", strings.Join(names, ", "), styleDim, 1)
		}
	case hqNodeHistory:
		titleBadge = styleUserLabel.Render("◈ HQ HISTORY")
		footerHint = "Click or press / to search"
		if node.doneTopics > 0 {
			addWrapped("", pluralize(node.doneTopics, "done topic", "done topics")+" archived in SQLite.", styleText, 2)
		}
		addWrapped("", "Search all topics, decisions, and past work with FTS5.", styleMuted, 2)
	}

	topLabel := " " + clipANSIWidth(titleBadge, max(8, innerW-4)) + " "
	topFill := max(0, innerW-1-lipgloss.Width(topLabel))
	topBorder := border.Render("╭─") + topLabel + border.Render(strings.Repeat("─", topFill)+"╮")

	botLabel := " " + styleDim.Render(truncateDisplay(footerHint, max(6, innerW-3))) + " "
	botFill := max(0, innerW-1-lipgloss.Width(botLabel))
	botBorder := border.Render("╰─") + botLabel + border.Render(strings.Repeat("─", botFill)+"╯")

	vBar := border.Render("│")
	out := make([]string, 0, len(body)+2)
	out = append(out, topBorder)
	for _, row := range body {
		out = append(out, vBar+padStyledWidth(clipANSIWidth(row, innerW), innerW)+vBar)
	}
	out = append(out, botBorder)
	return out
}

func renderHQSideInspect(node hqSideNode, width, maxRows int, spin string) []string {
	if node.kind == hqNodeHistory || maxRows < 4 || width < 16 {
		return nil
	}
	innerW := width - 2
	divider := " " + styleDivider.Render(strings.Repeat("─", innerW))
	var fields []string
	var head, hint string
	if node.kind == hqNodeTopic {
		it := node.topic
		glyph, statusStyle := hqTopicGlyph(it.state, spin)
		head = statusStyle.Render(glyph+" "+string(it.state)) + " · " + styleBold.Render(hqOneLine(it.Title))
		if it.Summary != "" {
			fields = append(fields, it.Summary)
		}
		if it.NextStep != "" {
			fields = append(fields, "Next: "+it.NextStep)
		}
		if len(it.OpenQuestions) > 0 {
			fields = append(fields, "Open: "+strings.Join(it.OpenQuestions, " · "))
		} else if it.blocked > 0 {
			fields = append(fields, "Blocker: "+it.summary)
		}
		for i := len(it.Decisions) - 1; i >= max(0, len(it.Decisions)-2); i-- {
			fields = append(fields, "Decision: "+it.Decisions[i])
		}
		if len(it.Refs) > 0 {
			fields = append(fields, "Refs: "+strings.Join(it.Refs, " · "))
		}
		if len(fields) == 0 {
			fields = append(fields, it.summary)
		}
		hint = pluralize(it.EntryCount, "entry", "entries") + " · s status · / history"
	} else {
		role := "AGENT"
		if node.kind == hqNodeHQ {
			role = "HQ"
		} else if node.topic != nil {
			role += " · " + hqOneLine(node.topic.Title)
		}
		head = styleSectionHead.Render("INSPECT · " + role)
		it := node.session
		fields = append(fields, renderHQSessionMetadata(it.snap.Task, innerW), hqOneLine(it.summary))
		if it.snap.PendingInput != nil {
			if details := hqOneLine(it.snap.PendingInput.Details); details != "" && details != it.summary {
				fields = append(fields, details)
			}
		}
		hint = "↵ open · Esc HQ"
	}
	out := []string{divider, " " + clipANSIWidth(head, innerW)}
	for _, field := range fields[:min(len(fields), maxRows-3)] {
		out = append(out, " "+styleMuted.Render(clipANSIWidth(field, innerW)))
	}
	return append(out, " "+styleDim.Render(truncateDisplay(hint, innerW)))
}

func (m *Model) chatPaneWidth() int {
	w := m.width
	if left := m.hqFoldersWidth(); left > 0 {
		w -= left + 1
	}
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
