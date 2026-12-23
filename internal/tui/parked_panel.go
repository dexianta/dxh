package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
)

const (
	parkSubList       = 0
	parkSubPreview    = 1
	parkSubParkChat   = 2
	parkSubQuickAdd   = 3
	parkSubNoteEditor = 4
)

func (m *Model) activeTaskCwd() string {
	if snap, ok := m.mgr.SnapshotMeta(m.activeTaskID); ok {
		return snap.Task.Cwd
	}
	return ""
}

func isSameProjectCwd(itemCwd, currentCwd string) bool {
	root := projectRootForTab(currentCwd)
	if root == "" {
		return true
	}
	return itemCwd != "" && projectRootForTab(itemCwd) == root
}

func parkedProjectLabel(cwd string) string {
	root := projectRootForTab(cwd)
	if root == "" {
		return ""
	}
	short := shortenPath(root)
	if short == "~" || short == "/" {
		return short
	}
	return filepath.Base(short)
}

func otherProjectTag(itemCwd, currentCwd string) string {
	if itemCwd == "" || isSameProjectCwd(itemCwd, currentCwd) {
		return ""
	}
	return parkedProjectLabel(itemCwd)
}

// rankParkedByProject returns all items with current-project items ranked first
// (preserving newest-first order within each group), plus the count in the current project.
func rankParkedByProject(items []core.ParkedItem, currentCwd string) ([]core.ParkedItem, int) {
	if len(items) == 0 {
		return nil, 0
	}
	root := projectRootForTab(currentCwd)
	if root == "" {
		out := make([]core.ParkedItem, len(items))
		copy(out, items)
		return out, len(out)
	}
	same := make([]core.ParkedItem, 0, len(items))
	other := make([]core.ParkedItem, 0, len(items))
	for _, p := range items {
		if isSameProjectCwd(p.Cwd, currentCwd) {
			same = append(same, p)
		} else {
			other = append(other, p)
		}
	}
	projCount := len(same)
	return append(same, other...), projCount
}

// itemsForKindAndCwd returns ALL items of kind ("park" or "note") across every project,
// ranked with current-project items at the top, along with current-project and total counts.
func (m *Model) itemsForKindAndCwd(kind, cwd string) (items []core.ParkedItem, projectCount int, totalCount int) {
	raw := m.chatParkedItems()
	var filtered []core.ParkedItem
	for _, p := range raw {
		isNote := p.Kind == "note"
		if kind == "note" && !isNote {
			continue
		}
		if kind != "note" && isNote {
			continue
		}
		filtered = append(filtered, p)
	}
	totalCount = len(filtered)
	if totalCount == 0 {
		return nil, 0, 0
	}
	ranked, projCount := rankParkedByProject(filtered, cwd)
	return ranked, projCount, totalCount
}

// parkedForCwd returns all parked discussions (excluding /note items), ranked with cwd's project first.
func (m *Model) parkedForCwd(cwd string) (items []core.ParkedItem, projectCount int, totalCount int) {
	return m.itemsForKindAndCwd("park", cwd)
}

// notesForCwd returns all /note items, ranked with cwd's project first.
func (m *Model) notesForCwd(cwd string) (items []core.ParkedItem, projectCount int, totalCount int) {
	return m.itemsForKindAndCwd("note", cwd)
}

func parkedItemGlyph(p core.ParkedItem) string {
	if p.Kind == "note" {
		return "✎"
	}
	return "❖"
}

func (m *Model) openParkedDrawer(cwd string) {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	m.mode = modeParked
	m.parkKindFilter = "park"
	m.parkSubMode = parkSubList
	m.parkCursor = 0
	m.parkPreviewScroll = 0
	m.parkInput = nil
}

func (m *Model) openNoteDrawer(cwd string) {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	m.mode = modeParked
	m.parkKindFilter = "note"
	m.parkCursor = 0
	m.parkPreviewScroll = 0
	m.parkInput = nil
	_, _, totalCount := m.itemsForKindAndCwd("note", cwd)
	if totalCount == 0 {
		m.openNoteEditor(core.ParkedItem{})
	} else {
		m.parkSubMode = parkSubList
	}
}

func parkedBriefSummary(p core.ParkedItem) string {
	if note := strings.TrimSpace(p.Note); note != "" && !strings.EqualFold(note, strings.TrimSpace(p.Title)) {
		return strings.Join(strings.Fields(note), " ")
	}
	for _, rawLine := range strings.Split(p.Content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "<!--") {
			continue
		}
		line = strings.TrimLeft(line, "-*• ")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "`", "")
		line = strings.Join(strings.Fields(line), " ")
		if line != "" && !strings.EqualFold(line, strings.TrimSpace(p.Title)) {
			return line
		}
	}
	return ""
}

// renderParkedDock renders the narrow-terminal fallback Parked shelf below the Chat composer
// when the terminal is too narrow for the unified top-right floating window.
func renderParkedDock(items []core.ParkedItem, cwd string, width int, compact bool, maxRows int) []string {
	if len(items) == 0 || width < 20 {
		return nil
	}

	// Single-line compact strip (used alongside active subagents or on short terminals).
	if compact || maxRows <= 0 {
		prefix := "  " + styleRunBadge.Render("❖") + " " + styleMuted.Render(fmt.Sprintf("%d parked", len(items)))
		suffix := styleDim.Render("  (/park)")
		avail := width - lipgloss.Width(prefix) - lipgloss.Width(suffix) - 1
		if avail < 12 {
			out := prefix
			if lipgloss.Width(out)+lipgloss.Width(suffix) <= width {
				out += suffix
			}
			return []string{out}
		}
		var titles []string
		used := 0
		for _, p := range items {
			t := truncateDisplay(strings.Join(strings.Fields(p.Title), " "), min(28, max(10, avail-3)))
			add := 3 + lipgloss.Width(t)
			if used+add > avail {
				break
			}
			titles = append(titles, t)
			used += add
		}
		line := prefix
		for _, t := range titles {
			line += styleDim.Render(" · ") + styleText.Render(t)
		}
		if lipgloss.Width(line)+lipgloss.Width(suffix) <= width {
			line += suffix
		}
		return []string{line}
	}

	// Multi-row passive shelf matching the subagents tree directly beneath the composer.
	showN := min(len(items), min(3, maxRows))
	headTitle := fmt.Sprintf("%d parked", len(items))
	if len(items) > showN {
		headTitle += fmt.Sprintf(" (+%d more)", len(items)-showN)
	}
	hint := styleDim.Render("  (/park or Alt+P to pick up)")
	head := "  " + styleRunBadge.Render("❖") + " " + styleMuted.Render(truncateDisplay(headTitle, max(8, width-5)))
	if lipgloss.Width(head)+lipgloss.Width(hint) <= width {
		head += hint
	}

	out := []string{head}
	titleMax := max(12, width/3)
	if limit := max(6, width-9); titleMax > limit {
		titleMax = limit
	}
	for i := 0; i < showN; i++ {
		p := items[i]
		branch := "    "
		if i == 0 {
			branch = "  " + styleDim.Render("└ ")
		}
		title := truncateDisplay(strings.Join(strings.Fields(p.Title), " "), titleMax)
		row := branch + styleRunBadge.Render(parkedItemGlyph(p)) + " " + styleText.Render(title)

		var meta []string
		if proj := otherProjectTag(p.Cwd, cwd); proj != "" {
			meta = append(meta, proj)
		}
		if sum := parkedBriefSummary(p); sum != "" {
			meta = append(meta, sum)
		}
		if age := relativeAge(p.UpdatedAt); age != "" {
			meta = append(meta, age)
		}
		if len(meta) > 0 {
			joined := strings.Join(meta, " · ")
			avail := width - lipgloss.Width(row) - 4
			if avail >= 8 {
				row += styleDim.Render(" · ") + styleDim.Render(truncateDisplay(joined, avail))
			}
		}
		out = append(out, row)
	}
	return out
}

// renderNotesDock renders a compact 1-line narrow-terminal fallback reminder for /note items in Chat.
func renderNotesDock(notes []core.ParkedItem, cwd string, width int) string {
	if len(notes) == 0 || width < 20 {
		return ""
	}
	noun := "notes"
	if len(notes) == 1 {
		noun = "note"
	}
	prefix := "  " + styleWarnBadge.Render("✎") + " " + styleMuted.Render(fmt.Sprintf("%d %s", len(notes), noun))
	suffix := styleDim.Render("  (/note)")
	avail := width - lipgloss.Width(prefix) - lipgloss.Width(suffix) - 1
	if avail < 12 {
		if lipgloss.Width(prefix)+lipgloss.Width(suffix) <= width {
			return prefix + suffix
		}
		return prefix
	}
	var titles []string
	used := 0
	for _, n := range notes {
		rawTitle := strings.Join(strings.Fields(n.Title), " ")
		if proj := otherProjectTag(n.Cwd, cwd); proj != "" {
			rawTitle += " (" + proj + ")"
		}
		t := truncateDisplay(rawTitle, min(28, max(10, avail-3)))
		add := 3 + lipgloss.Width(t)
		if used+add > avail {
			break
		}
		titles = append(titles, t)
		used += add
	}
	if len(titles) == 0 {
		return prefix + suffix
	}
	return prefix + styleDim.Render(" · ") + styleMuted.Render(strings.Join(titles, " · ")) + suffix
}

func (m *Model) updateParked(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return m.requestQuit("Ctrl+C")
	}
	if m.parkSubMode == parkSubNoteEditor {
		return m.updateNoteEditor(msg)
	}

	cwd := m.activeTaskCwd()
	kind := m.parkKindFilter
	if kind == "" {
		kind = "park"
	}
	items, _, _ := m.itemsForKindAndCwd(kind, cwd)
	if m.parkCursor >= len(items) {
		m.parkCursor = max(0, len(items)-1)
	}

	closeDrawer := func() {
		if m.prevMode == modeCatalog || m.activeTaskID == "" {
			m.mode = modeCatalog
		} else {
			m.mode = modeChat
		}
	}

	// Sub-mode: typing a topic to summarize the current chat or quick-park it.
	if m.parkSubMode == parkSubParkChat || m.parkSubMode == parkSubQuickAdd {
		switch key {
		case "up":
			m.parkInput = nil
			if len(items) == 0 {
				m.parkSubMode = parkSubList
				closeDrawer()
			} else {
				m.parkSubMode = parkSubList
			}
			return m, nil
		case "esc":
			m.parkSubMode = parkSubList
			m.parkInput = nil
			return m, nil
		case "enter":
			topic := strings.TrimSpace(string(m.parkInput))
			if m.parkSubMode == parkSubQuickAdd {
				if topic == "" {
					m.setToast("Enter a topic to quick-park")
					return m, nil
				}
				item, err := m.mgr.QuickPark(m.activeTaskID, topic)
				if err != nil {
					m.setErrorToast("Save error: " + err.Error())
					return m, nil
				}
				m.parkInput = nil
				m.parkSubMode = parkSubList
				m.parkCursor = 0
				m.setToast("❖ Parked topic: " + truncateDisplay(item.Title, 36))
				return m, nil
			}
			// parkSubParkChat: summarize current discussion with active agent
			if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok {
				if snap.Task.State == core.StateRunning {
					if topic != "" {
						item, err := m.mgr.QuickPark(m.activeTaskID, topic)
						if err != nil {
							m.setErrorToast("Park error: " + err.Error())
							return m, nil
						}
						m.parkInput = nil
						m.parkSubMode = parkSubList
						m.parkCursor = 0
						m.setToast("❖ Turn busy — quick-parked: " + truncateDisplay(item.Title, 34))
						return m, nil
					}
					m.setToast("Wait for current turn to finish, or type a topic to quick-park")
					return m, nil
				}
				if err := m.mgr.ParkTask(m.activeTaskID, topic); err != nil {
					m.setErrorToast("Park error: " + err.Error())
					return m, nil
				}
				m.parkInput = nil
				m.parkSubMode = parkSubList
				m.mode = modeChat
				m.scrollFromBottom = 0
				m.setToast(fmt.Sprintf("❖ Asking %s to summarize & park this discussion…", snap.Task.ActiveHarness))
				return m, nil
			}
			m.parkSubMode = parkSubList
			return m, nil
		default:
			m.parkInput = editLineBuf(m.parkInput, msg)
			return m, nil
		}
	}

	// Sub-mode: inline Markdown preview of selected parked item.
	if m.parkSubMode == parkSubPreview {
		if len(items) == 0 {
			m.parkSubMode = parkSubList
			return m, nil
		}
		sel := items[m.parkCursor]
		switch key {
		case "esc", "v", " ":
			m.parkSubMode = parkSubList
			m.parkPreviewScroll = 0
			return m, nil
		case "up", "k":
			if m.parkPreviewScroll > 0 {
				m.parkPreviewScroll--
				return m, nil
			}
			m.parkSubMode = parkSubList
			m.parkPreviewScroll = 0
			return m, nil
		case "down", "j":
			m.parkPreviewScroll++
			return m, nil
		case "pgup":
			m.parkPreviewScroll = max(0, m.parkPreviewScroll-5)
			return m, nil
		case "pgdown":
			m.parkPreviewScroll += 5
			return m, nil
		case "enter":
			return m.pickupParkedIntoActiveChat(sel)
		case "e":
			if sel.Kind == "note" {
				m.openNoteEditor(sel)
			}
			return m, nil
		case "d":
			m.parkSubMode = parkSubList
			m.openDelegateParked(sel)
			return m, nil
		case "x":
			m.prevMode = modeChat
			m.killParkedID = sel.ID
			m.killTaskID = ""
			m.killTaskName = sel.Title
			m.killReturnParked = true
			m.parkSubMode = parkSubList
			m.mode = modeConfirmKill
			return m, nil
		}
		return m, nil
	}

	// Sub-mode: parked/notes list browser.
	switch key {
	case "esc", "alt+p", "π":
		closeDrawer()
		return m, nil
	case "up", "k":
		if m.parkCursor > 0 {
			m.parkCursor--
			return m, nil
		}
		closeDrawer()
		return m, nil
	case "down", "j":
		if m.parkCursor < len(items)-1 {
			m.parkCursor++
		}
		return m, nil
	case "enter":
		if len(items) == 0 {
			if kind == "note" {
				m.openNoteEditor(core.ParkedItem{})
			} else {
				m.parkSubMode = parkSubQuickAdd
				m.parkInput = nil
			}
			return m, nil
		}
		return m.pickupParkedIntoActiveChat(items[m.parkCursor])
	case "e":
		if kind == "note" && len(items) > 0 {
			m.openNoteEditor(items[m.parkCursor])
		}
		return m, nil
	case "d":
		if len(items) > 0 {
			m.openDelegateParked(items[m.parkCursor])
		}
		return m, nil
	case "v", " ":
		if len(items) > 0 {
			m.parkSubMode = parkSubPreview
			m.parkPreviewScroll = 0
		}
		return m, nil
	case "p":
		m.parkSubMode = parkSubParkChat
		m.parkInput = nil
		return m, nil
	case "a", "n":
		if kind == "note" {
			m.openNoteEditor(core.ParkedItem{})
		} else {
			m.parkSubMode = parkSubQuickAdd
			m.parkInput = nil
		}
		return m, nil
	case "x", "backspace", "delete":
		if len(items) > 0 {
			sel := items[m.parkCursor]
			m.prevMode = modeChat
			m.killParkedID = sel.ID
			m.killTaskID = ""
			m.killTaskName = sel.Title
			m.killReturnParked = true
			m.mode = modeConfirmKill
		}
		return m, nil
	}

	if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
		idx := int(key[0] - '1')
		if idx < len(items) {
			m.parkCursor = idx
		}
	}
	return m, nil
}

func (m *Model) pickupParkedIntoActiveChat(item core.ParkedItem) (tea.Model, tea.Cmd) {
	if m.activeTaskID == "" {
		m.openDelegateParked(item)
		return m, nil
	}
	if item.Kind == "note" {
		return m.insertNoteIntoComposer(item)
	}
	if _, err := m.mgr.LoadParkedIntoTask(m.activeTaskID, item.ID); err != nil {
		m.setErrorToast("Pickup error: " + err.Error())
		return m, nil
	}
	m.parkSubMode = parkSubList
	m.mode = modeChat
	m.scrollFromBottom = 0
	m.setToast(fmt.Sprintf("❖ Picked up %q — type your message to discuss", truncateDisplay(item.Title, 32)))
	return m, nil
}

func (m *Model) renderInlineParkedPanel(width int) []string {
	if m.parkSubMode == parkSubNoteEditor {
		return m.renderNoteEditor(width)
	}
	cwd := m.activeTaskCwd()
	kind := m.parkKindFilter
	if kind == "" {
		kind = "park"
	}
	items, projCount, totalCount := m.itemsForKindAndCwd(kind, cwd)
	if m.parkCursor >= len(items) {
		m.parkCursor = max(0, len(items)-1)
	}

	// Sub-mode: inline input for parking the current chat or a topic.
	if m.parkSubMode == parkSubParkChat || m.parkSubMode == parkSubQuickAdd {
		glyph := "❖"
		glyphStyle := styleRunBadge
		label := "Quick-park topic to discuss later:"
		hint := "Enter save to parked list · Esc back"
		if m.parkSubMode == parkSubParkChat {
			label = "Park current chat · Topic/note (optional):"
			harnessName := "agent"
			if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok {
				harnessName = string(snap.Task.ActiveHarness)
				if snap.Task.State == core.StateRunning {
					hint = "Turn busy — type a topic & Enter to quick-park · Esc back"
				} else {
					hint = fmt.Sprintf("Enter ask %s to summarize & park · Esc back", harnessName)
				}
			}
		}
		prefix := "  " + glyphStyle.Render(glyph) + " " + styleDrawerTitle.Render(label) + " "
		maxBuf := max(10, width-lipgloss.Width(prefix)-2)
		buf := truncateLeft(string(m.parkInput), maxBuf)
		row1 := prefix + styleText.Render(buf) + m.endCursor()
		row2 := "  " + styleDim.Render(truncateDisplay(hint, max(12, width-4)))
		return []string{row1, row2}
	}

	// Sub-mode: scrollable inline Markdown preview of the selected brief/note.
	if m.parkSubMode == parkSubPreview && len(items) > 0 {
		sel := items[m.parkCursor]
		glyphStyle := styleRunBadge
		if sel.Kind == "note" {
			glyphStyle = styleWarnBadge
		}
		head := "  " + glyphStyle.Render(parkedItemGlyph(sel)) + " " + styleDrawerTitle.Render(truncateDisplay(sel.Title, max(12, width-28)))
		var meta []string
		if proj := otherProjectTag(sel.Cwd, cwd); proj != "" {
			meta = append(meta, proj)
		}
		if sel.SourceHarness != "" {
			meta = append(meta, string(sel.SourceHarness))
		}
		if sel.Branch != "" {
			meta = append(meta, truncateDisplay(sel.Branch, 16))
		}
		if age := relativeAge(sel.UpdatedAt); age != "" {
			meta = append(meta, age)
		}
		if len(meta) > 0 {
			mStr := styleDim.Render("  (" + strings.Join(meta, " · ") + ")")
			if lipgloss.Width(head)+lipgloss.Width(mStr) <= width {
				head += mStr
			}
		}

		previewContent := strings.TrimSpace(sel.Content)
		if nl := strings.IndexByte(previewContent, '\n'); nl >= 0 {
			first := strings.TrimSpace(strings.TrimLeft(previewContent[:nl], "# "))
			if strings.EqualFold(first, strings.TrimSpace(sel.Title)) {
				previewContent = strings.TrimSpace(previewContent[nl+1:])
			}
		}
		bodyLines := renderMarkdownProse(previewContent, max(16, width-6))
		if len(bodyLines) == 0 {
			bodyLines = []string{"  " + styleDim.Render("(empty brief)")}
		}
		maxBody := min(9, max(3, m.height/3))
		if len(bodyLines) > maxBody {
			maxScroll := len(bodyLines) - maxBody
			if m.parkPreviewScroll > maxScroll {
				m.parkPreviewScroll = maxScroll
			}
			if m.parkPreviewScroll < 0 {
				m.parkPreviewScroll = 0
			}
			bodyLines = bodyLines[m.parkPreviewScroll : m.parkPreviewScroll+maxBody]
		} else {
			m.parkPreviewScroll = 0
		}

		hintText := "↑/↓ scroll · Enter discuss here · d new session · x remove · Esc back"
		if sel.Kind == "note" {
			hintText = "↑/↓ scroll · Enter insert · e edit · x remove · Esc back"
		}
		hint := "  " + styleDim.Render(truncateDisplay(hintText, max(12, width-4)))
		out := make([]string, 0, len(bodyLines)+2)
		out = append(out, head)
		out = append(out, bodyLines...)
		out = append(out, hint)
		return out
	}

	// Sub-mode: parked/notes list (always cross-project, current project ranked on top).
	projLabel := parkedProjectLabel(cwd)
	scopeText := fmt.Sprintf("%d", totalCount)
	if projLabel != "" && totalCount > 0 {
		if projCount == totalCount {
			scopeText = fmt.Sprintf("%d in %s", totalCount, projLabel)
		} else if projCount > 0 {
			scopeText = fmt.Sprintf("%d · %d in %s", totalCount, projCount, projLabel)
		} else {
			scopeText = fmt.Sprintf("%d across projects", totalCount)
		}
	}

	drawerGlyph := "❖"
	drawerGlyphStyle := styleRunBadge
	drawerTitle := "Parked Discussions"
	if kind == "note" {
		drawerGlyph = "✎"
		drawerGlyphStyle = styleWarnBadge
		drawerTitle = "Notes"
	}
	head := "  " + drawerGlyphStyle.Render(drawerGlyph) + " " + styleDrawerTitle.Render(drawerTitle) + " " + styleMuted.Render("· "+truncateDisplay(scopeText, max(10, width-28)))

	if len(items) == 0 {
		emptyMsg := "    No parked discussions yet. Press p to summarize this chat, or a to quick-park a topic."
		hint := "  p park current chat · a quick-park topic · Esc close"
		if kind == "note" {
			emptyMsg = "    No notes yet. Press a to write a note."
			hint = "  a new note · Esc close"
		}
		return []string{
			head,
			styleMuted.Render(truncateDisplay(emptyMsg, max(12, width-2))),
			styleDim.Render(truncateDisplay(hint, max(12, width-2))),
		}
	}

	maxVisible := min(5, max(2, (m.height-10)/2))
	start := 0
	if m.parkCursor >= maxVisible {
		start = m.parkCursor - maxVisible + 1
	}
	if start+maxVisible > len(items) {
		start = max(0, len(items)-maxVisible)
	}
	end := min(len(items), start+maxVisible)

	out := []string{head}
	for i := start; i < end; i++ {
		p := items[i]
		selected := i == m.parkCursor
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
		titleStyle := styleText
		if selected {
			bar = bg(styleSelectBar).Render("▌")
			titleStyle = styleSelectName
		}

		num := fmt.Sprintf("%d", i+1)
		if i >= 9 {
			num = "·"
		}

		var rightMeta []string
		if proj := otherProjectTag(p.Cwd, cwd); proj != "" {
			rightMeta = append(rightMeta, bg(styleDim).Render(truncateDisplay(proj, 14)))
		}
		if p.SourceHarness != "" {
			rightMeta = append(rightMeta, bg(harnessStyle(p.SourceHarness)).Render(harnessDisplayName(p.SourceHarness)))
		}
		if p.Branch != "" && width >= 64 {
			rightMeta = append(rightMeta, bg(styleDim).Render(truncateDisplay(p.Branch, 16)))
		}
		if age := relativeAge(p.UpdatedAt); age != "" {
			ageStyle := styleMuted
			if selected {
				ageStyle = styleText
			}
			rightMeta = append(rightMeta, bg(ageStyle).Render(age))
		}
		rightStr := ""
		if len(rightMeta) > 0 {
			rightStr = strings.Join(rightMeta, bg(styleDim).Render(" · ")) + sp(1)
		}

		prefix := sp(1) + bar + sp(1) + bg(styleDim).Render(num) + sp(2)
		titleAvail := width - lipgloss.Width(prefix) - lipgloss.Width(rightStr) - 2
		if titleAvail < 10 {
			rightStr = ""
			titleAvail = max(8, width-lipgloss.Width(prefix)-1)
		}
		titleStr := truncateDisplay(strings.Join(strings.Fields(p.Title), " "), titleAvail)
		row := prefix + bg(titleStyle).Render(titleStr)
		if rightStr != "" {
			gap := width - lipgloss.Width(row) - lipgloss.Width(rightStr)
			if gap < 1 {
				gap = 1
			}
			row += sp(gap) + rightStr
		} else if rem := width - lipgloss.Width(row); rem > 0 {
			row += sp(rem)
		}
		out = append(out, row)

		// Show a crisp 1-line preview snippet right underneath the selected item.
		if selected {
			if sum := parkedBriefSummary(p); sum != "" {
				snip := truncateDisplay(sum, max(10, width-8))
				out = append(out, "      "+styleMuted.Render(snip))
			}
		}
	}

	hintText := "Enter discuss here · d new session · v preview · p park chat · a add topic · x remove · ↑/Esc back"
	if kind == "note" {
		hintText = "Enter insert · v preview · e edit · a add note · x remove · Esc back"
	}
	if len(items) > maxVisible {
		hintText = fmt.Sprintf("(%d/%d) %s", m.parkCursor+1, len(items), hintText)
	}
	out = append(out, "  "+styleDim.Render(truncateDisplay(hintText, max(12, width-4))))
	return out
}

// floatingBoxWidth returns the outer width for the unified top-right floating window
// (Sessions + Parked & Notes), or 0 when the terminal is too small for floating cards.
func (m *Model) floatingBoxWidth() int {
	if m.width < 76 || m.height < 12 {
		return 0
	}
	w := 30
	if m.width >= 132 {
		w = 36
	}
	if maxW := m.width - 10; w > maxW {
		w = max(24, maxW)
	}
	return w
}

// floatingNotesParkedItems returns ALL parked ideas & notes across every project,
// ranked with current-project items at the top, along with per-kind counts.
func (m *Model) floatingNotesParkedItems(cwd string) (items []core.ParkedItem, projectCount, parkCount, noteCount int) {
	ranked, projCount := rankParkedByProject(m.chatParkedItems(), cwd)
	for _, p := range ranked {
		if p.Kind == "note" {
			noteCount++
		} else {
			parkCount++
		}
	}
	return ranked, projCount, parkCount, noteCount
}

func (m *Model) chatParkedItems() []core.ParkedItem {
	return m.chatSession().parkedItems()
}

func floatingNotesHeaderMeta(parkCount, noteCount int) (glyph string, title string) {
	glyph = styleRunBadge.Render("❖")
	title = "Parked & Notes"
	switch {
	case parkCount > 0 && noteCount == 0:
		title = "Parked"
	case noteCount > 0 && parkCount == 0:
		title = "Notes"
		glyph = styleWarnBadge.Render("✎")
	case parkCount == 0 && noteCount == 0:
		title = "Notes"
		glyph = styleWarnBadge.Render("✎")
	}
	return glyph, title
}

// renderFloatingNotesRows renders Parked & Notes item rows inside the top-right floating
// Notes box, placing a clickable `×` delete affordance on the selected row so short notes
// can be deleted directly without opening/expanding them.
func (m *Model) renderFloatingNotesRows(cwd string, items []core.ParkedItem, innerW, maxRows, startY, floatX int, sectionFocused bool) (rows []string, hits []notesFloatHitRow, hiddenAfter int) {
	if len(items) == 0 || maxRows < 1 {
		return nil, nil, 0
	}

	if m.notesFloatCursor >= len(items) {
		m.notesFloatCursor = len(items) - 1
	}
	if m.notesFloatCursor < 0 {
		m.notesFloatCursor = 0
	}

	type renderedNote struct {
		idx      int
		parkedID string
		lines    []string
		hasDel   bool
		delCol   int // 0-based column inside inner content (after left border)
	}
	rendered := make([]renderedNote, 0, len(items))
	for i, p := range items {
		selected := sectionFocused && i == m.notesFloatCursor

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
			t := strings.Repeat(" ", n)
			if selected {
				return bg(lipgloss.NewStyle()).Render(t)
			}
			return t
		}

		glyphStyle := styleRunBadge
		if p.Kind == "note" {
			glyphStyle = styleWarnBadge
		}

		if selected {
			// Give the highlighted note/parked item wrapped readable text plus an inline
			// right-aligned `×` delete button so even short notes can be deleted directly.
			bar := bg(styleSelectBar).Render("▌")
			glyph := bg(glyphStyle).Render(parkedItemGlyph(p))
			canDelete := m.chatSession().notesEditable()
			delGlyph := sp(1)
			if canDelete {
				delGlyph = bg(styleDim).Render("×")
			}
			// Row 1 reserves 3 cells on the right for " × " (" " + bar + " " + glyph + " " + text + " × ").
			row1TextW := max(8, innerW-8)
			textW := max(8, innerW-6)
			fullText := strings.Join(strings.Fields(p.Title), " ")
			if p.Kind == "note" && strings.TrimSpace(p.Note) != "" {
				fullText = strings.Join(strings.Fields(p.Note), " ")
			}
			wrapped := wrapPlain(fullText, row1TextW)
			if len(wrapped) == 0 {
				wrapped = []string{""}
			}
			if len(wrapped) > 2 {
				wrapped = []string{wrapped[0], truncateDisplay(strings.Join(wrapped[1:], " "), textW)}
			}

			var lines []string
			row1 := sp(1) + bar + sp(1) + glyph + sp(1) + bg(styleSelectName).Render(padRightDisplay(wrapped[0], row1TextW)) + sp(1) + delGlyph + sp(1)
			if rem := innerW - lipgloss.Width(row1); rem > 0 {
				row1 += sp(rem)
			}
			lines = append(lines, row1)

			if len(wrapped) >= 2 && maxRows >= 2 {
				row2 := sp(1) + bar + sp(3) + bg(styleSelectName).Render(padRightDisplay(wrapped[1], textW)) + sp(1)
				if rem := innerW - lipgloss.Width(row2); rem > 0 {
					row2 += sp(rem)
				}
				lines = append(lines, row2)
			}

			var meta []string
			if proj := otherProjectTag(p.Cwd, cwd); proj != "" {
				meta = append(meta, proj)
			}
			if p.Kind != "note" {
				if sum := parkedBriefSummary(p); sum != "" && len(wrapped) == 1 {
					meta = append(meta, sum)
				}
			}
			if age := relativeAge(p.UpdatedAt); age != "" {
				meta = append(meta, age)
			}
			if len(meta) > 0 && len(lines) < maxRows {
				sub := "     " + styleDim.Render(truncateDisplay(strings.Join(meta, " · "), max(8, innerW-6)))
				lines = append(lines, padStyledWidth(sub, innerW))
			}

			rendered = append(rendered, renderedNote{
				idx:      i,
				parkedID: p.ID,
				lines:    lines,
				hasDel:   canDelete,
				delCol:   innerW - 2, // right before trailing space and right border
			})
			continue
		}

		// Compact 1-line unselected row.
		glyph := glyphStyle.Render(parkedItemGlyph(p))
		var rightParts []string
		rightW := 0
		if proj := otherProjectTag(p.Cwd, cwd); proj != "" && innerW >= 28 {
			pShort := truncateDisplay(proj, 7)
			rightParts = append(rightParts, styleDim.Render(pShort))
			rightW += lipgloss.Width(pShort)
		}
		if age := relativeAge(p.UpdatedAt); age != "" {
			if len(rightParts) > 0 {
				rightW += 1
			}
			rightParts = append(rightParts, styleMuted.Render(age))
			rightW += lipgloss.Width(age)
		}
		rightStyled := ""
		if len(rightParts) > 0 {
			rightStyled = strings.Join(rightParts, " ")
			rightW += 1
		}

		fixedW := 6 + rightW
		if rightW == 0 {
			fixedW = 7
		}
		titleMax := max(6, innerW-fixedW)
		title := padRightDisplay(strings.Join(strings.Fields(p.Title), " "), titleMax)
		row := "   " + glyph + " " + styleText.Render(title)
		if rightStyled != "" {
			row += " " + rightStyled + " "
		} else {
			row += " "
		}
		if rem := innerW - lipgloss.Width(row); rem > 0 {
			row += strings.Repeat(" ", rem)
		}
		rendered = append(rendered, renderedNote{idx: i, parkedID: p.ID, lines: []string{row}})
	}

	// Window around m.notesFloatCursor so the selected expanded item always fits cleanly.
	startIdx := 0
	if sectionFocused && len(rendered) > 0 {
		used := 0
		for i := m.notesFloatCursor; i >= 0; i-- {
			if used+len(rendered[i].lines) > maxRows && i < m.notesFloatCursor {
				startIdx = i + 1
				break
			}
			used += len(rendered[i].lines)
		}
	}

	makeHit := func(rn renderedNote, yStart, yEnd int) notesFloatHitRow {
		h := notesFloatHitRow{
			yStart:   yStart,
			yEnd:     yEnd,
			parkedID: rn.parkedID,
			idx:      rn.idx,
			delY:     -1,
		}
		if rn.hasDel && floatX > 0 {
			delX := floatX + 1 + rn.delCol // +1 for left border '│'
			h.delY = yStart
			h.delXStart = delX - 1
			h.delXEnd = delX + 1
		}
		return h
	}

	for i := startIdx; i < len(rendered); i++ {
		rn := rendered[i]
		if len(rows)+len(rn.lines) > maxRows {
			if len(rows) == 0 {
				y := startY
				rows = append(rows, rn.lines[0])
				hits = append(hits, makeHit(rn, y, y))
				hiddenAfter = len(rendered) - i - 1
				break
			}
			hiddenAfter = len(rendered) - i
			break
		}
		yStart := startY + len(rows)
		rows = append(rows, rn.lines...)
		yEnd := startY + len(rows) - 1
		hits = append(hits, makeHit(rn, yStart, yEnd))
	}
	return rows, hits, hiddenAfter
}

// updateSidebarNotesFocus handles keyboard navigation when focus is on the top-right
// floating Parked & Notes window for both local and remote sessions.
func (m *Model) updateSidebarNotesFocus(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	sess := m.chatSession()
	cwd := m.activeTaskCwd()
	if snap, ok := sess.snapshotMeta(); ok && snap.Task.Cwd != "" {
		cwd = snap.Task.Cwd
	}
	items, _, _, _ := m.floatingNotesParkedItems(cwd)
	key := msg.String()

	if len(items) == 0 {
		switch key {
		case "a", "n":
			if sess.isRemote() {
				m.sidebarFocused = false
				m.setToast("Type a note in the composer and press Ctrl+S to save on " + sess.hostLabel())
				return m, nil
			}
			m.openNoteEditor(core.ParkedItem{})
			return m, nil
		case "p":
			if sess.isRemote() {
				m.setToast("/park works on this computer's sessions, not on " + sess.hostLabel())
				return m, nil
			}
			m.sidebarFocused = false
			m.openParkedDrawer(cwd)
			m.parkSubMode = parkSubParkChat
			return m, nil
		case "c", "/":
			m.sidebarFocused = false
			return m, m.returnToCatalog()
		case "?":
			m.openHelp(m.mode)
			return m, nil
		}
		return m, nil
	}
	if m.notesFloatCursor >= len(items) {
		m.notesFloatCursor = len(items) - 1
	}

	switch key {
	case "up", "k":
		if m.notesFloatCursor > 0 {
			m.notesFloatCursor--
		}
		return m, nil

	case "down", "j":
		if m.notesFloatCursor < len(items)-1 {
			m.notesFloatCursor++
		}
		return m, nil

	case "enter":
		m.sidebarFocused = false
		return sess.pickupParked(items[m.notesFloatCursor])

	case "e":
		if !sess.notesEditable() {
			m.setErrorToast(m.peerOlderHostNote("edit or delete notes"))
			return m, nil
		}
		if sel := items[m.notesFloatCursor]; sel.Kind == "note" {
			sess.editNote(sel)
		}
		return m, nil

	case "d":
		if sess.isRemote() {
			m.setToast("Delegating a parked item works on this computer's sessions, not on " + sess.hostLabel())
			return m, nil
		}
		m.sidebarFocused = false
		m.openDelegateParked(items[m.notesFloatCursor])
		return m, nil

	case "v", " ":
		if sess.isRemote() {
			m.setToast("Preview drawer works on this computer's sessions · press Enter to insert or e to edit")
			return m, nil
		}
		m.sidebarFocused = false
		sel := items[m.notesFloatCursor]
		if sel.Kind == "note" {
			m.openNoteDrawer(cwd)
		} else {
			m.openParkedDrawer(cwd)
		}
		kindItems, _, _ := m.itemsForKindAndCwd(m.parkKindFilter, cwd)
		for i, it := range kindItems {
			if it.ID == sel.ID {
				m.parkCursor = i
				break
			}
		}
		m.parkSubMode = parkSubPreview
		m.parkPreviewScroll = 0
		return m, nil

	case "a", "n":
		if sess.isRemote() {
			m.sidebarFocused = false
			m.setToast("Type a note in the composer and press Ctrl+S to save on " + sess.hostLabel())
			return m, nil
		}
		m.openNoteEditor(core.ParkedItem{})
		return m, nil

	case "p":
		if sess.isRemote() {
			m.setToast("/park works on this computer's sessions, not on " + sess.hostLabel())
			return m, nil
		}
		m.sidebarFocused = false
		m.openParkedDrawer(cwd)
		m.parkSubMode = parkSubParkChat
		return m, nil

	case "c", "/":
		m.sidebarFocused = false
		return m, m.returnToCatalog()

	case "x", "backspace", "delete":
		if !sess.notesEditable() {
			m.setErrorToast(m.peerOlderHostNote("edit or delete notes"))
			return m, nil
		}
		m.startNoteFloatDeleteConfirm(items[m.notesFloatCursor])
		return m, nil

	case "?":
		m.openHelp(m.mode)
		return m, nil
	}

	if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
		idx := int(key[0] - '1')
		if idx < len(items) {
			m.notesFloatCursor = idx
		}
	}
	return m, nil
}

// shouldShowLeftNoteReview reports whether the focused Parked/Note item has content that
// is truncated or richer than the narrow 2-line floating sidebar row, warranting the
// spacious left-side review popover.
func shouldShowLeftNoteReview(item core.ParkedItem, floatW int) bool {
	innerW := max(20, floatW-2)
	textW := max(8, innerW-6)
	if item.Kind == "note" {
		body := strings.TrimSpace(item.Note)
		if body == "" {
			body = strings.TrimSpace(item.Title)
		}
		if body == "" {
			return false
		}
		if strings.Contains(body, "\n") {
			return true
		}
		return len(wrapPlain(strings.Join(strings.Fields(body), " "), textW)) > 2
	}
	// Parked discussion briefs have structured context worth previewing on the left.
	if strings.TrimSpace(item.Content) != "" {
		return true
	}
	return len(wrapPlain(strings.Join(strings.Fields(item.Title), " "), textW)) > 2
}

// renderNoteLeftReviewBox renders a floating rounded card (exact visual width boxW)
// designed to appear immediately to the left of the focused Notes & Parked section.
func renderNoteLeftReviewBox(item core.ParkedItem, cwd string, boxW, maxInnerRows int) []string {
	if boxW < 28 || maxInnerRows < 2 {
		return nil
	}
	innerW := boxW - 2
	contentW := max(14, innerW-2) // 1-space padding on left & right

	bStyle := stylePromptCaret
	glyph := parkedItemGlyph(item)
	glyphStyle := styleRunBadge
	kindLabel := "Parked"
	if item.Kind == "note" {
		glyphStyle = styleWarnBadge
		kindLabel = "Note"
	}

	// Build top border: ╭─ ✎ Note · microset · 20m ─────────────╮
	var metaParts []string
	if proj := otherProjectTag(item.Cwd, cwd); proj != "" {
		metaParts = append(metaParts, truncateDisplay(proj, 14))
	} else if root := projectRootForTab(item.Cwd); root != "" {
		metaParts = append(metaParts, truncateDisplay(filepath.Base(root), 14))
	}
	if item.Branch != "" {
		metaParts = append(metaParts, truncateDisplay(item.Branch, 16))
	}
	if age := relativeAge(item.UpdatedAt); age != "" {
		metaParts = append(metaParts, age)
	}
	topLabel := " " + glyphStyle.Render(glyph) + " " + styleUserLabel.Render(kindLabel)
	if len(metaParts) > 0 {
		metaStr := " · " + strings.Join(metaParts, " · ")
		availMeta := innerW - 3 - lipgloss.Width(topLabel)
		if availMeta >= 6 {
			topLabel += styleMuted.Render(truncateDisplay(metaStr, availMeta))
		}
	}
	topLabel += " "
	topFill := max(0, innerW-1-lipgloss.Width(topLabel))
	topBorder := bStyle.Render("╭─") + topLabel + bStyle.Render(strings.Repeat("─", topFill)+"╮")

	// Render body lines (full untruncated note text, or title + markdown brief for parked items).
	var rawBodyLines []string
	if item.Kind == "note" {
		body := strings.TrimSpace(item.Note)
		if body == "" {
			body = strings.TrimSpace(item.Title)
		}
		for _, ln := range renderMarkdownProse(body, contentW) {
			rawBodyLines = append(rawBodyLines, strings.TrimPrefix(ln, "  "))
		}
	} else {
		if title := strings.TrimSpace(item.Title); title != "" {
			for _, tln := range wrapPlain(title, contentW) {
				rawBodyLines = append(rawBodyLines, styleBold.Render(tln))
			}
		}
		content := strings.TrimSpace(item.Content)
		// Strip duplicate leading "# <title>" line if it repeats the title above.
		if nl := strings.IndexByte(content, '\n'); nl >= 0 && strings.HasPrefix(content, "# ") {
			content = strings.TrimSpace(content[nl+1:])
		}
		if content != "" {
			if len(rawBodyLines) > 0 {
				rawBodyLines = append(rawBodyLines, "")
			}
			for _, ln := range renderMarkdownProse(content, contentW) {
				rawBodyLines = append(rawBodyLines, strings.TrimPrefix(ln, "  "))
			}
		}
	}

	if len(rawBodyLines) == 0 {
		rawBodyLines = []string{styleDim.Render("(empty)")}
	}

	// Trim gracefully if taller than maxInnerRows, reserving the last row for a "+N more" hint.
	bodyLines := rawBodyLines
	if len(bodyLines) > maxInnerRows {
		more := len(bodyLines) - (maxInnerRows - 1)
		bodyLines = append([]string(nil), bodyLines[:maxInnerRows-1]...)
		moreMsg := fmt.Sprintf("… (+%d more lines · press v for full view)", more)
		bodyLines = append(bodyLines, styleDim.Render(truncateDisplay(moreMsg, contentW)))
	}

	vBar := bStyle.Render("│")
	out := make([]string, 0, len(bodyLines)+2)
	out = append(out, topBorder)
	for _, ln := range bodyLines {
		clipped := truncateANSIWidth(ln, contentW)
		row := " " + padStyledWidth(clipped, contentW) + " "
		out = append(out, vBar+padStyledWidth(row, innerW)+vBar)
	}

	// Bottom border with quick action hints.
	hintText := "↵ use · v full · d new · x del"
	if innerW < 36 {
		hintText = "↵use v:full d:new x:del"
	}
	hintStyled := " " + styleDim.Render(truncateDisplay(hintText, max(8, innerW-3))) + " "
	botFill := max(0, innerW-1-lipgloss.Width(hintStyled))
	botBorder := bStyle.Render("╰─") + hintStyled + bStyle.Render(strings.Repeat("─", botFill)+"╯")
	out = append(out, botBorder)
	return out
}

// renderNoteDeleteConfirmBox renders a compact rounded confirmation popover positioned
// right beside the top-right Notes box (immediately next to the selected item) with
// clickable Delete / Cancel controls.
func renderNoteDeleteConfirmBox(title, kind string, boxW int) (lines []string, yesStart, yesEnd, noStart, noEnd int) {
	if boxW < 26 {
		boxW = 26
	}
	innerW := boxW - 2
	contentW := max(14, innerW-2)

	bStyle := styleError
	heading := "Delete parked?"
	if kind == "note" {
		heading = "Delete note?"
	}
	topLabel := " " + styleErrBadge.Render("✗ "+heading) + " "
	topFill := max(0, innerW-1-lipgloss.Width(topLabel))
	topBorder := bStyle.Render("╭─") + topLabel + bStyle.Render(strings.Repeat("─", topFill)+"╮")

	cleanTitle := strings.Join(strings.Fields(strings.TrimSpace(title)), " ")
	if cleanTitle == "" {
		cleanTitle = "(untitled)"
	}
	titleRow := " " + padStyledWidth(styleBold.Render(truncateDisplay(cleanTitle, contentW)), contentW) + " "

	yesRaw := "[y / ↵] Delete"
	noRaw := "[n / Esc] Cancel"
	if contentW < lipgloss.Width(yesRaw)+lipgloss.Width(noRaw)+2 {
		yesRaw = "[y] Delete"
		noRaw = "[n] Cancel"
	}
	gap := 2
	if lipgloss.Width(yesRaw)+lipgloss.Width(noRaw)+gap > contentW {
		gap = 1
	}
	// Columns are relative to popX (left border '│' is col 0, leading space is col 1).
	yesStart = 2
	yesEnd = yesStart + lipgloss.Width(yesRaw) - 1
	noStart = yesEnd + 1 + gap
	noEnd = noStart + lipgloss.Width(noRaw) - 1

	btnContent := styleErrBadge.Render(yesRaw) + strings.Repeat(" ", gap) + styleMuted.Render(noRaw)
	btnRow := " " + padStyledWidth(btnContent, contentW) + " "

	botBorder := bStyle.Render("╰" + strings.Repeat("─", innerW) + "╯")
	vBar := bStyle.Render("│")
	lines = []string{
		topBorder,
		vBar + padStyledWidth(titleRow, innerW) + vBar,
		vBar + padStyledWidth(btnRow, innerW) + vBar,
		botBorder,
	}
	return lines, yesStart, yesEnd, noStart, noEnd
}
