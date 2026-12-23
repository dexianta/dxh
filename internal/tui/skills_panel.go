package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

type skillsLoadedMsg struct {
	hostSeq int
	Cwd     string
	Skills  []discover.Skill
}

func (m *Model) openSkillsPanel(cwd, rawArgs string) tea.Cmd {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	m.mode = modeSkills
	m.skillsCwd = cwd
	m.skillsCursor = 0
	m.skillsLoading = true

	arg := strings.TrimSpace(rawArgs)
	switch strings.ToLower(arg) {
	case "all", "":
		m.skillsFilter = "all"
		m.skillsQuery = nil
	case "project", "local":
		m.skillsFilter = "project"
		m.skillsQuery = nil
	case "agy", "codex", "claude":
		m.skillsFilter = strings.ToLower(arg)
		m.skillsQuery = nil
	default:
		m.skillsFilter = "all"
		m.skillsQuery = []rune(arg)
	}

	return m.loadSkillsCmd(cwd)
}

func (m *Model) loadSkillsCmd(cwd string) tea.Cmd {
	loader := m.skillsLoader
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		if loader != nil {
			return skillsLoadedMsg{hostSeq: hostSeq, Cwd: cwd, Skills: loader(cwd)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return skillsLoadedMsg{
			hostSeq: hostSeq,
			Cwd:     cwd,
			Skills:  mgr.ListSkills(ctx, cwd),
		}
	}
}

func (m *Model) skillsFilterTabs() []string {
	hasProject := m.skillsFilter == "project"
	if !hasProject {
		for _, s := range m.skillsList {
			if s.Scope == discover.SkillScopeProject {
				hasProject = true
				break
			}
		}
	}
	tabs := []string{"all"}
	if hasProject {
		tabs = append(tabs, "project")
	}
	tabs = append(tabs, string(core.HarnessAgy), string(core.HarnessCodex), string(core.HarnessClaude))
	return tabs
}

func (m *Model) skillsMatchFilter(s discover.Skill, filter string) bool {
	switch filter {
	case "", "all":
		return true
	case "project":
		return s.Scope == discover.SkillScopeProject
	case string(core.HarnessAgy):
		return s.HasHarness(core.HarnessAgy)
	case string(core.HarnessCodex):
		return s.HasHarness(core.HarnessCodex)
	case string(core.HarnessClaude):
		return s.HasHarness(core.HarnessClaude)
	default:
		return true
	}
}

func (m *Model) filteredSkills() []discover.Skill {
	q := strings.ToLower(strings.TrimSpace(string(m.skillsQuery)))
	tokens := strings.Fields(q)

	type ranked struct {
		skill discover.Skill
		rank  int
		idx   int
	}
	var matches []ranked
	for i, s := range m.skillsList {
		if !m.skillsMatchFilter(s, m.skillsFilter) {
			continue
		}
		if len(tokens) == 0 {
			matches = append(matches, ranked{skill: s, rank: 0, idx: i})
			continue
		}
		nameLow := strings.ToLower(s.Name)
		descLow := strings.ToLower(s.Description)
		pathLow := strings.ToLower(s.Path)
		var srcLabels []string
		for _, src := range s.Sources {
			srcLabels = append(srcLabels, src.Label, string(src.Scope))
		}
		haystack := nameLow + " " + descLow + " " + pathLow + " " + strings.Join(srcLabels, " ")

		matched := true
		for _, tok := range tokens {
			if !strings.Contains(haystack, tok) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}

		rank := 3
		if strings.HasPrefix(nameLow, q) {
			rank = 0
		} else if strings.Contains(nameLow, q) {
			rank = 1
		} else if strings.Contains(descLow, q) {
			rank = 2
		}
		matches = append(matches, ranked{skill: s, rank: rank, idx: i})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].rank != matches[j].rank {
			return matches[i].rank < matches[j].rank
		}
		return matches[i].idx < matches[j].idx
	})

	out := make([]discover.Skill, len(matches))
	for i, r := range matches {
		out[i] = r.skill
	}
	return out
}

func (m *Model) formatSkillInsertPath(s discover.Skill, activeHarness core.Harness, cwd string) string {
	p := s.PathForHarness(activeHarness)
	if cwd != "" && s.Scope == discover.SkillScopeProject {
		if rel, err := filepath.Rel(cwd, p); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return shortenPath(p)
}

func (m *Model) insertSkillIntoComposer(s discover.Skill) {
	var activeHarness core.Harness
	cwd := m.skillsCwd
	if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok {
		activeHarness = snap.Task.ActiveHarness
		if snap.Task.Cwd != "" {
			cwd = snap.Task.Cwd
		}
	}
	displayPath := m.formatSkillInsertPath(s, activeHarness, cwd)
	snippet := fmt.Sprintf("Use the %s skill (%s): ", s.Name, displayPath)

	if len(m.inputRunes) == 0 {
		m.inputRunes = []rune(snippet)
		m.inputPos = len(m.inputRunes)
	} else {
		pos := m.inputPos
		if pos < 0 {
			pos = 0
		}
		if pos > len(m.inputRunes) {
			pos = len(m.inputRunes)
		}
		ins := snippet
		if pos > 0 && m.inputRunes[pos-1] != ' ' && m.inputRunes[pos-1] != '\n' {
			ins = " " + ins
		}
		insRunes := []rune(ins)
		next := make([]rune, 0, len(m.inputRunes)+len(insRunes))
		next = append(next, m.inputRunes[:pos]...)
		next = append(next, insRunes...)
		next = append(next, m.inputRunes[pos:]...)
		m.inputRunes = next
		m.inputPos = pos + len(insRunes)
	}

	m.slashCursor = 0
	m.slashHidden = false
	m.mentionCursor = 0
	m.mentionHidden = false
	if m.prevMode == modeChat && m.activeTaskID != "" {
		m.mode = modeChat
	} else {
		m.mode = modeCatalog
	}
	m.setToast(fmt.Sprintf("Inserted skill %s — add your prompt and press Enter", s.Name))
}

func (m *Model) updateSkills(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	filtered := m.filteredSkills()
	if m.skillsCursor >= len(filtered) {
		m.skillsCursor = max(0, len(filtered)-1)
	}

	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc":
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
		} else {
			m.mode = modeCatalog
		}
		return m, nil
	case "tab":
		tabs := m.skillsFilterTabs()
		idx := 0
		for i, t := range tabs {
			if t == m.skillsFilter {
				idx = i
				break
			}
		}
		m.skillsFilter = tabs[(idx+1)%len(tabs)]
		m.skillsCursor = 0
		return m, nil
	case "shift+tab":
		tabs := m.skillsFilterTabs()
		idx := 0
		for i, t := range tabs {
			if t == m.skillsFilter {
				idx = i
				break
			}
		}
		m.skillsFilter = tabs[(idx-1+len(tabs))%len(tabs)]
		m.skillsCursor = 0
		return m, nil
	case "up", "ctrl+p":
		if m.skillsCursor > 0 {
			m.skillsCursor--
		} else if len(filtered) > 0 {
			m.skillsCursor = len(filtered) - 1
		}
		return m, nil
	case "down", "ctrl+n":
		if len(filtered) > 0 {
			m.skillsCursor = (m.skillsCursor + 1) % len(filtered)
		}
		return m, nil
	case "ctrl+r":
		m.skillsLoading = true
		return m, m.loadSkillsCmd(m.skillsCwd)
	case "enter":
		if len(filtered) > 0 && m.skillsCursor >= 0 && m.skillsCursor < len(filtered) {
			m.insertSkillIntoComposer(filtered[m.skillsCursor])
		}
		return m, nil
	default:
		prev := string(m.skillsQuery)
		m.skillsQuery = editLineBuf(m.skillsQuery, msg)
		if string(m.skillsQuery) != prev {
			m.skillsCursor = 0
		}
		return m, nil
	}
}

func renderSkillSourceBadges(s discover.Skill) string {
	var badges []string
	if s.Scope == discover.SkillScopeProject {
		badges = append(badges, styleToolOK.Render("project"))
	}
	seen := make(map[string]bool)
	for _, src := range s.Sources {
		if seen[src.Label] {
			continue
		}
		seen[src.Label] = true
		switch src.Label {
		case "agents":
			badges = append(badges, styleRunBadge.Render("agents"))
		case "agy":
			badges = append(badges, lipgloss.NewStyle().Foreground(harnessColor(core.HarnessAgy)).Render("agy"))
		case "codex":
			badges = append(badges, lipgloss.NewStyle().Foreground(harnessColor(core.HarnessCodex)).Render("codex"))
		case "claude":
			badges = append(badges, lipgloss.NewStyle().Foreground(harnessColor(core.HarnessClaude)).Render("claude"))
		default:
			badges = append(badges, styleDim.Render(src.Label))
		}
	}
	return strings.Join(badges, styleDim.Render("·"))
}

func (m *Model) renderInlineSkillsPanel(width int) []string {
	filtered := m.filteredSkills()
	if m.skillsCursor >= len(filtered) {
		m.skillsCursor = max(0, len(filtered)-1)
	}
	if m.skillsCursor < 0 {
		m.skillsCursor = 0
	}

	// Header with filter tabs: Skills  [all]  project  agy  codex  claude
	tabs := m.skillsFilterTabs()
	var renderedTabs []string
	for _, tab := range tabs {
		active := tab == m.skillsFilter
		var pill string
		if active {
			st := stylePillActive
			switch tab {
			case string(core.HarnessAgy):
				st = st.Foreground(harnessColor(core.HarnessAgy))
			case string(core.HarnessCodex):
				st = st.Foreground(harnessColor(core.HarnessCodex))
			case string(core.HarnessClaude):
				st = st.Foreground(harnessColor(core.HarnessClaude))
			case "project":
				st = st.Foreground(colorGreen)
			default:
				st = st.Foreground(colorAccent)
			}
			pill = st.Render(tab)
		} else {
			pill = stylePillIdle.Render(tab)
		}
		renderedTabs = append(renderedTabs, pill)
	}
	head := "  " + styleDrawerTitle.Render("Skills") + "  " + strings.Join(renderedTabs, " ")
	if m.skillsLoading {
		head += "  " + styleDim.Render("scanning…")
	}
	lines := []string{truncateANSIWidth(head, width)}

	// Search input bar
	var status string
	if m.skillsLoading && len(m.skillsList) == 0 {
		status = styleDim.Render("loading…")
	} else if len(filtered) == 0 {
		status = styleErrBadge.Render("no matches")
	} else if len(filtered) == 1 {
		status = styleRunBadge.Render("1 skill")
	} else {
		status = styleRunBadge.Render(fmt.Sprintf("%d skills", len(filtered)))
	}
	prefix := "  " + styleSlashCmdBold.Render("/skills") + " "
	right := "  " + status + " "
	maxBuf := max(10, width-lipgloss.Width(prefix)-lipgloss.Width(right)-2)
	buf := truncateLeft(string(m.skillsQuery), maxBuf)
	left := prefix + styleText.Render(buf) + m.endCursor()
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	searchRow := left + right
	if gap >= 1 {
		searchRow = left + strings.Repeat(" ", gap) + right
	}
	lines = append(lines, truncateANSIWidth(searchRow, width))

	if len(filtered) == 0 {
		if m.skillsLoading {
			lines = append(lines, "  "+styleDim.Render("Scanning project & harness skill directories…"))
		} else if len(m.skillsList) == 0 {
			lines = append(lines, "  "+styleMuted.Render("No skills found in project or ~/.agents, ~/.claude, ~/.codex"))
		} else {
			lines = append(lines, "  "+styleMuted.Render("No skills match filter — press Tab to change scope or Backspace to clear"))
		}
		lines = append(lines, styleDim.Render(truncateDisplay("  type to filter · Tab scope · Ctrl+R refresh · Esc close", max(12, width-2))))
		return lines
	}

	const maxVisible = 8
	start := 0
	if m.skillsCursor >= maxVisible {
		start = m.skillsCursor - maxVisible + 1
	}
	if start+maxVisible > len(filtered) {
		start = max(0, len(filtered)-maxVisible)
	}
	end := min(len(filtered), start+maxVisible)

	// Measure max name width in visible slice for clean alignment.
	nameColW := 12
	for i := start; i < end; i++ {
		if w := len([]rune(filtered[i].Name)); w > nameColW {
			nameColW = w
		}
	}
	if nameColW > 26 {
		nameColW = 26
	}

	for i := start; i < end; i++ {
		s := filtered[i]
		isSel := i == m.skillsCursor
		rowPrefix := "   "
		if isSel {
			rowPrefix = " " + styleSelectBar.Render("▌") + " "
		}

		nameText := truncateDisplay(s.Name, nameColW)
		padName := nameText + strings.Repeat(" ", max(0, nameColW-lipgloss.Width(nameText)))
		nameStyled := styleText.Render(padName)
		if isSel {
			nameStyled = styleSelectName.Render(padName)
		}

		badges := renderSkillSourceBadges(s)
		badgeW := lipgloss.Width(badges)

		// Available width for inline description between name and right-aligned badges.
		descBudget := width - lipgloss.Width(rowPrefix) - nameColW - 2 - badgeW - 3
		descPart := ""
		if descBudget >= 10 && s.Description != "" {
			d := truncateDisplay(s.Description, descBudget)
			if isSel {
				descPart = "  " + styleMuted.Render(d)
			} else {
				descPart = "  " + styleDim.Render(d)
			}
		}

		row := rowPrefix + nameStyled + descPart
		if badgeW > 0 {
			rowGap := max(2, width-lipgloss.Width(row)-badgeW-2)
			row += strings.Repeat(" ", rowGap) + badges
		}
		lines = append(lines, truncateANSIWidth(row, width))
	}

	// Selected skill detail line (path + scroll indicator when list is long)
	sel := filtered[m.skillsCursor]
	var activeH core.Harness
	if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok {
		activeH = snap.Task.ActiveHarness
	}
	selPath := m.formatSkillInsertPath(sel, activeH, m.skillsCwd)
	detail := "  " + styleDim.Render("↳ "+truncateLeft(selPath, max(16, width-6)))
	lines = append(lines, truncateANSIWidth(detail, width))

	hint := "  type to filter · ↑/↓ select · Tab scope · Enter insert · Ctrl+R refresh · Esc close"
	if len(filtered) > maxVisible {
		hint = fmt.Sprintf("  %d/%d · type to filter · ↑/↓ select · Tab scope · Enter insert · Esc close", m.skillsCursor+1, len(filtered))
	}
	lines = append(lines, styleDim.Render(truncateDisplay(hint, max(12, width-2))))
	return lines
}
