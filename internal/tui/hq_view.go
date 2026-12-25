package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// renderHQChat renders the HQ 3-pane layout:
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
			parts = append(parts, styleMuted.Render("Esc coord · → list"))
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

func (m *Model) renderHQSideMetadata(rootID string, activeSnap manager.TaskSnapshot, width int) []string {
	if width < 22 {
		return nil
	}
	innerW := max(10, width-2)
	cwd := activeSnap.Task.Cwd
	if cwd == "" && rootID != "" {
		if s, ok := m.mgr.SnapshotMeta(rootID); ok {
			cwd = s.Task.Cwd
		}
	}

	var lines []string
	// Line 1: shortened folder path + cached git branch/dirty marker.
	pathPart := shortenPath(cwd)
	gitPart := ""
	if cwd != "" && m.gitCache != nil {
		if gs, ok := m.gitCache[cwd]; ok && gs.Branch != "" {
			br := gs.Branch
			if gs.Dirty {
				gitPart = styleWarnBadge.Render(br + "*")
			} else {
				gitPart = styleToolOK.Render(br)
			}
		}
	}
	if gitPart != "" {
		gitW := lipgloss.Width(gitPart)
		pathMax := innerW - gitW - 3
		if pathMax >= 8 && pathPart != "" {
			lines = append(lines, " "+styleDim.Render(truncateLeft(pathPart, pathMax))+styleDim.Render(" · ")+gitPart)
		} else {
			lines = append(lines, " "+gitPart)
		}
	} else if pathPart != "" {
		lines = append(lines, " "+styleDim.Render(truncateLeft(pathPart, innerW)))
	}

	// Line 2: active session harness + model (effort) + permission mode.
	var meta []string
	if activeSnap.Task.ActiveHarness != "" {
		meta = append(meta, harnessStyle(activeSnap.Task.ActiveHarness).Render(string(activeSnap.Task.ActiveHarness)))
	}
	baseModel, effortLabel := displayModelEffort(activeSnap.Task.ActiveHarness, activeSnap.Task.Model, activeSnap.Task.Effort)
	if baseModel != "" {
		mTxt := truncateDisplay(baseModel, max(8, innerW-18))
		if effortLabel != "" && innerW >= 28 {
			mTxt += " (" + effortLabel + ")"
		}
		meta = append(meta, styleMuted.Render(mTxt))
	}
	if activeSnap.Task.PermissionMode == core.PermAsk {
		meta = append(meta, styleErrBadge.Render("ask"))
	} else if activeSnap.Task.PermissionMode != "" {
		meta = append(meta, styleDim.Render("auto"))
	}
	if len(meta) > 0 {
		lines = append(lines, " "+clipANSIWidth(strings.Join(meta, styleDim.Render(" · ")), innerW))
	}

	// Line 3 (optional): folder notes/parked count and cleared HQ count.
	var notesCnt, clearedCnt int
	if m.mgr != nil && cwd != "" {
		projRoot := projectRootForTab(cwd)
		cleanCwd := filepath.Clean(cwd)
		for _, p := range m.mgr.ListParked() {
			if p.Cwd == "" {
				continue
			}
			pc := filepath.Clean(p.Cwd)
			if pc == cleanCwd || projectRootForTab(pc) == projRoot {
				notesCnt++
			}
		}
	}
	if rootID != "" {
		for id := range m.hqCleared {
			if m.hqRootID(id) == rootID {
				clearedCnt++
			}
		}
	}
	var extras []string
	if notesCnt > 0 {
		extras = append(extras, styleMuted.Render(pluralize(notesCnt, "note", "notes")))
	}
	if clearedCnt > 0 {
		extras = append(extras, styleDim.Render(fmt.Sprintf("%d in history", clearedCnt)))
	}
	if len(extras) > 0 {
		lines = append(lines, " "+clipANSIWidth(strings.Join(extras, styleDim.Render(" · ")), innerW))
	}

	if len(lines) == 0 {
		return nil
	}
	lines = append(lines, " "+styleDivider.Render(strings.Repeat("─", innerW)))
	return lines
}

func (m *Model) renderHQSidePane(rootID string, activeSnap manager.TaskSnapshot, width, height int, spin string) []string {
	items := m.hqItems(rootID)
	blocked, working, unread, _ := hqWorkerCounts(items)

	// Row 0: Header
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

	// Row 1: Top divider
	divStyle := styleDivider
	if m.hqSideFocused {
		divStyle = stylePromptCaret
	}
	topDiv := divStyle.Render(strings.Repeat("─", width))

	botDiv := styleDivider.Render(strings.Repeat("─", width))
	hint := " " + styleKeyHint.Render("→") + styleDim.Render(" agents · ") + styleKeyHint.Render("Ctrl+\\") + styleDim.Render(" hide")
	if m.hqSideFocused {
		hint = " " + styleKeyHint.Render("↑↓") + styleDim.Render(" pick · ") + styleKeyHint.Render("↵") + styleDim.Render(" open · ") + styleKeyHint.Render("←") + styleDim.Render(" chat")
	} else if m.inHQWorker() {
		hint = " " + styleKeyHint.Render("Esc") + styleDim.Render(" coordinator · ") + styleKeyHint.Render("→") + styleDim.Render(" list")
	}
	bodyBudget := max(1, height-4)
	var metaLines []string
	if bodyBudget >= 16 {
		metaLines = m.renderHQSideMetadata(rootID, activeSnap, width)
	}
	listBudget := max(1, bodyBudget-len(metaLines))
	bodyLines, hits := m.renderHQListBody(items, activeSnap.Task.ID, width, listBudget, 2+len(metaLines), spin, true)
	m.hqSideRows = hits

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

func (m *Model) renderHQNarrowDrawer(rootID string, activeSnap manager.TaskSnapshot, boxW, maxHeight int, spin string, topY int) []string {
	items := m.hqItems(rootID)
	innerW := max(14, boxW-2)
	maxInner := max(2, maxHeight-2)

	blocked, working, _, workers := hqWorkerCounts(items)
	bStyle := stylePromptCaret
	title := fmt.Sprintf("◈ HQ (%d %s)", workers, pluralizeWord(workers, "agent", "agents"))
	var extra []string
	if blocked > 0 {
		extra = append(extra, styleWarnBadge.Render(fmt.Sprintf("▲%d", blocked)))
	}
	if working > 0 {
		extra = append(extra, styleRunBadge.Render(fmt.Sprintf("%s%d", spin, working)))
	}
	topLabel := " " + styleUserLabel.Render(truncateDisplay(title, max(8, innerW-12)))
	if len(extra) > 0 {
		topLabel += " " + strings.Join(extra, " ")
	}
	topLabel += " "
	topFill := max(0, innerW-1-lipgloss.Width(topLabel))
	topBorder := bStyle.Render("╭─") + topLabel + bStyle.Render(strings.Repeat("─", topFill)+"╮")

	hintText := "↵ open · ↑↓ pick · c coord · Esc close"
	if innerW < 42 {
		hintText = "↵ open · c coord · Esc"
	}
	botLabel := " " + styleDim.Render(truncateDisplay(hintText, max(6, innerW-3))) + " "
	botFill := max(0, innerW-1-lipgloss.Width(botLabel))
	botBorder := bStyle.Render("╰─") + botLabel + bStyle.Render(strings.Repeat("─", botFill)+"╯")

	bodyLines, hits := m.renderHQListBody(items, activeSnap.Task.ID, innerW, maxInner, topY+1, spin, maxInner >= 10)
	m.hqSideRows = hits

	vBar := bStyle.Render("│")
	out := make([]string, 0, len(bodyLines)+2)
	out = append(out, topBorder)
	for _, row := range bodyLines {
		out = append(out, vBar+padStyledWidth(clipANSIWidth(row, innerW), innerW)+vBar)
	}
	out = append(out, botBorder)
	return out
}

func (m *Model) renderHQListBody(items []hqSessionItem, activeTaskID string, width, budget, startY int, spin string, allowInspect bool) ([]string, []hqHitRow) {
	var lines []string
	var hits []hqHitRow
	if len(items) == 0 {
		lines = append(lines, " "+styleDim.Render("No HQ sessions"))
		return lines, nil
	}

	m.syncHQCursor(items)
	// Optional inspect preview at bottom when focused and enough vertical space exists.
	var inspectLines []string
	if allowInspect && m.hqSideFocused && budget >= 12 && m.hqSideCursor >= 0 && m.hqSideCursor < len(items) {
		inspectLines = renderHQInspectPreview(items[m.hqSideCursor], width, min(6, budget/3))
	}
	listBudget := budget - len(inspectLines)
	if listBudget < 4 {
		inspectLines = nil
		listBudget = budget
	}

	var coord *hqSessionItem
	var workers []hqSessionItem
	workerOffset := 0
	if items[0].isCoordinator {
		c := items[0]
		coord = &c
		workers = items[1:]
		workerOffset = 1
	} else {
		workers = items
	}

	twoLineRows := listBudget >= 10

	// 1. Coordinator section (always pinned at top).
	if coord != nil {
		coordHead := " " + styleSectionHead.Render("COORDINATOR")
		if activeTaskID != coord.snap.Task.ID && width >= 30 {
			coordHead += " " + styleDim.Render("· Esc return")
		}
		// In a short drawer keep the coordinator and selected agent visible
		// before spending rows on headings, spacing or scroll indicators.
		if listBudget >= 4 {
			lines = append(lines, coordHead)
		}
		y0 := startY + len(lines)
		rowLines := renderHQSessionRows(*coord, 0, m.hqSideFocused && m.hqSideCursor == 0, coord.snap.Task.ID == activeTaskID, twoLineRows, width, spin)
		lines = append(lines, rowLines...)
		hits = append(hits, hqHitRow{yStart: y0, yEnd: y0 + len(rowLines) - 1, taskID: coord.snap.Task.ID})
		if listBudget >= 5 {
			lines = append(lines, "")
		}
	}

	// 2. Workers section.
	blocked, working, _, _ := hqWorkerCounts(items)
	wHead := " " + styleSectionHead.Render(fmt.Sprintf("HQ AGENTS (%d)", len(workers)))
	if blocked > 0 && width >= 30 {
		wHead += " " + styleWarnBadge.Render(fmt.Sprintf("▲%d", blocked))
	}
	if working > 0 && width >= 34 {
		wHead += " " + styleRunBadge.Render(fmt.Sprintf("%s%d", spin, working))
	}
	if listBudget >= 3 && len(lines) < listBudget {
		lines = append(lines, wHead)
	}

	rem := listBudget - len(lines)
	if len(workers) == 0 {
		if rem >= 1 {
			lines = append(lines, "  "+styleDim.Render(truncateDisplay("No HQ agents yet", max(8, width-3))))
		}
		if rem >= 2 {
			lines = append(lines, "  "+styleDim.Render(truncateDisplay("Ask HQ to split up a task.", max(8, width-3))))
		}
	} else if rem >= 1 {
		rowsPerWorker := 1
		if twoLineRows {
			rowsPerWorker = 2
		}
		// Compute scroll window around focused worker.
		maxVisible := max(1, rem/rowsPerWorker)
		if maxVisible < len(workers) && rem >= 3 {
			// Reserve space for potential up/down scroll cues.
			maxVisible = max(1, (rem-2)/rowsPerWorker)
		}
		selWorkerIdx := m.hqSideCursor - workerOffset
		if selWorkerIdx >= 0 && selWorkerIdx < len(workers) {
			if selWorkerIdx < m.hqSideScroll {
				m.hqSideScroll = selWorkerIdx
			}
			if selWorkerIdx >= m.hqSideScroll+maxVisible {
				m.hqSideScroll = selWorkerIdx - maxVisible + 1
			}
		}
		if m.hqSideScroll > max(0, len(workers)-maxVisible) {
			m.hqSideScroll = max(0, len(workers)-maxVisible)
		}
		if m.hqSideScroll < 0 {
			m.hqSideScroll = 0
		}

		start := m.hqSideScroll
		if start > 0 && rem >= 3 {
			lines = append(lines, "  "+styleDim.Render(fmt.Sprintf("↑ %d more", start)))
		}
		renderedWorkers := 0
		for i := start; i < len(workers); i++ {
			need := rowsPerWorker
			moreAfter := i < len(workers)-1
			reserve := 0
			if moreAfter && rem >= 3 {
				reserve = 1
			}
			if len(lines)+need+reserve > listBudget {
				if renderedWorkers == 0 && len(lines)+1 <= listBudget {
					need = 1
				} else {
					break
				}
			}
			itemIdx := workerOffset + i
			w := workers[i]
			y0 := startY + len(lines)
			rowLines := renderHQSessionRows(w, itemIdx, m.hqSideFocused && m.hqSideCursor == itemIdx, w.snap.Task.ID == activeTaskID, need >= 2, width, spin)
			lines = append(lines, rowLines...)
			hits = append(hits, hqHitRow{yStart: y0, yEnd: y0 + len(rowLines) - 1, taskID: w.snap.Task.ID})
			renderedWorkers++
		}
		if hiddenBelow := len(workers) - (start + renderedWorkers); hiddenBelow > 0 && len(lines) < listBudget {
			lines = append(lines, "  "+styleDim.Render(fmt.Sprintf("↓ %d more", hiddenBelow)))
		}
	}

	if len(inspectLines) > 0 {
		for len(lines) < budget-len(inspectLines) {
			lines = append(lines, "")
		}
		lines = append(lines, inspectLines...)
	}
	if len(lines) > budget {
		lines = lines[:budget]
	}
	return lines, hits
}

func renderHQSessionRows(it hqSessionItem, idx int, selected, isOpen, twoLine bool, width int, spin string) []string {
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
	} else if isOpen {
		bar = stylePromptCaret.Render("▸")
	}

	// Live state glyph: error > approval > question > working > unread > idle.
	var glyph string
	switch {
	case it.attn > attnUnread:
		g, st := attentionGlyph(it.attn)
		glyph = bg(st).Render(g)
	case it.working:
		glyph = bg(styleRunBadge).Render(spin)
	case it.attn == attnUnread:
		g, st := attentionGlyph(it.attn)
		glyph = bg(st).Render(g)
	default:
		if selected {
			glyph = bg(styleMuted).Render("○")
		} else {
			glyph = styleIdleBadge.Render("○")
		}
	}

	provLabel := shortHarnessTag(it.provider)
	if width >= 38 {
		provLabel = string(it.provider)
	}
	provStr := ""
	if provLabel != "" {
		provStr = bg(harnessStyle(it.provider)).Render(provLabel)
	}

	rightParts := ""
	if provStr != "" {
		rightParts = provStr
	}
	if it.elapsed != "" && width >= 30 {
		elSt := styleDim
		if it.working {
			elSt = styleRunBadge
		} else if it.blocked() {
			elSt = styleWarnBadge
		} else if selected {
			elSt = styleMuted
		}
		if rightParts != "" {
			rightParts += sp(1)
		}
		rightParts += bg(elSt).Render(it.elapsed)
	}
	if isOpen && !selected && width >= 36 {
		rightParts = bg(styleRunBadge).Render("open") + sp(1) + rightParts
	}
	right := ""
	if rightParts != "" {
		right = sp(1) + rightParts + sp(1)
	}
	rightW := lipgloss.Width(right)

	// Optional numeric index cue (1..9) on workers when focused for fast keyboard jumping.
	idxPrefix := ""
	if !it.isCoordinator && idx >= 1 && idx <= 9 && width >= 34 {
		idxPrefix = bg(styleDim).Render(fmt.Sprintf("%d", idx)) + sp(1)
	}

	lead := bar + sp(1) + idxPrefix + glyph + sp(1)
	titleAvail := width - lipgloss.Width(lead) - rightW
	if titleAvail < 6 && rightW > 0 {
		right = ""
		rightW = 0
		titleAvail = max(4, width-lipgloss.Width(lead)-1)
	}
	titleSt := styleText
	if selected {
		titleSt = styleSelectName
	} else if isOpen {
		titleSt = styleBold
	}
	row1 := lead + bg(titleSt).Render(truncateDisplay(it.title, max(4, titleAvail)))
	if gap := width - lipgloss.Width(row1) - rightW; gap > 0 {
		row1 += sp(gap)
	}
	row1 += right
	if rem := width - lipgloss.Width(row1); rem > 0 {
		row1 += sp(rem)
	}
	row1 = clipANSIWidth(row1, width)

	if !twoLine {
		return []string{row1}
	}

	subPrefix := ""
	subStyle := styleDim
	switch {
	case it.snap.Task.State == core.StateNeedsInput:
		subPrefix = "▲ "
		subStyle = styleWarnBadge
	case it.snap.Task.State == core.StateError:
		subPrefix = "✗ "
		subStyle = styleErrBadge
	case it.needsReply:
		subPrefix = "? "
		subStyle = styleAskBadge
	case it.working:
		subStyle = styleRunBadge
	case it.unread:
		subPrefix = "● "
		subStyle = styleUnreadBadge
	case selected:
		subStyle = styleMuted
	}
	subText := strings.TrimSpace(it.summary)
	if subText == "" {
		if it.isCoordinator {
			subText = "coordinator"
		} else {
			subText = "idle"
		}
	}
	subLead := bar + sp(3)
	subAvail := max(6, width-lipgloss.Width(subLead)-1)
	row2 := subLead + bg(subStyle).Render(truncateDisplay(subPrefix+subText, subAvail))
	if rem := width - lipgloss.Width(row2); rem > 0 {
		row2 += sp(rem)
	}
	row2 = clipANSIWidth(row2, width)
	return []string{row1, row2}
}

func renderHQInspectPreview(it hqSessionItem, width, maxRows int) []string {
	if maxRows < 3 || width < 16 {
		return nil
	}
	innerW := max(10, width-2)
	var out []string
	out = append(out, " "+styleDivider.Render(strings.Repeat("─", innerW)))

	role := "HQ AGENT"
	if it.isCoordinator {
		role = "COORDINATOR"
	}
	head := " " + styleSectionHead.Render("INSPECT · "+role)
	if it.provider != "" {
		p := " " + harnessStyle(it.provider).Render(string(it.provider))
		if lipgloss.Width(head)+lipgloss.Width(p) <= width {
			head += p
		}
	}
	out = append(out, clipANSIWidth(head, width))

	if it.blocked() {
		blkSt := styleWarnBadge
		blkGlyph := "▲ "
		if it.failed {
			blkSt = styleErrBadge
			blkGlyph = "✗ "
		} else if it.needsReply {
			blkSt = styleAskBadge
			blkGlyph = "? "
		}
		out = append(out, " "+blkSt.Render(truncateDisplay(blkGlyph+it.summary, innerW)))
	}

	preview := childTaskPreviewLines(it.snap)
	if len(preview) > 0 {
		rem := maxRows - len(out)
		if rem > 0 {
			if len(preview) > rem {
				preview = preview[len(preview)-rem:]
			}
			for _, ln := range preview {
				out = append(out, " "+styleMuted.Render(truncateDisplay(ln, innerW)))
			}
		}
	} else if !it.blocked() && len(out) < maxRows {
		out = append(out, " "+styleDim.Render(truncateDisplay(it.summary, innerW)))
	}
	if len(out) > maxRows {
		out = out[:maxRows]
	}
	return out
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
		detail = "You’re talking directly to this HQ agent. Press Esc to return to the coordinator."
	}
	lines := []string{"", "  " + styleBold.Render(truncateDisplay(heading, maxW)), "  " + styleDim.Render(truncateLeft(shortenPath(task.Cwd), maxW)), ""}
	for _, line := range wrapPlain(detail, min(maxW, 70)) {
		lines = append(lines, "  "+styleMuted.Render(line))
	}
	return lines
}
