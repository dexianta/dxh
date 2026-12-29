package tui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	quickSwitchDefaultRecent = 10
	quickSwitchMaxVisible    = 10
)

type quickSwitchState struct {
	open       bool
	inputRunes []rune
	inputPos   int
	cursor     int
	scroll     int
	allEntries []catalogEntry
	results    []catalogEntry
	usedFallback bool

	// Screen hitboxes from the latest rendered frame (for mouse click/close).
	boxX      int
	boxY      int
	boxW      int
	boxH      int
	rowStartY int
}

func (q *quickSwitchState) close() {
	q.open = false
	q.inputRunes = nil
	q.inputPos = 0
	q.cursor = 0
	q.scroll = 0
	q.allEntries = nil
	q.results = nil
	q.usedFallback = false
}

// isQuickSwitchKey matches Ctrl+/ across both modern CSI-u/Kitty ("ctrl+/") and
// legacy terminal/tmux ASCII 0x1F ("ctrl+_") key encodings.
func isQuickSwitchKey(msg tea.KeyMsg) bool {
	k := msg.String()
	return k == "ctrl+/" || k == "ctrl+_"
}

func (m *Model) openQuickSwitch() {
	all := m.catalogEntries()
	sessions := make([]catalogEntry, 0, len(all))
	for _, e := range all {
		if e.Parked != nil || e.isToggleRow() {
			continue
		}
		sessions = append(sessions, e)
	}
	m.quickSwitch = quickSwitchState{
		open:       true,
		allEntries: sessions,
	}
	m.refreshQuickSwitchResults()
}

func (m *Model) refreshQuickSwitchResults() {
	var archived map[string]time.Time
	if m.mgr != nil {
		archived = m.mgr.ArchivedFolders()
	}
	res, fallback := filterQuickSwitchEntries(m.quickSwitch.allEntries, string(m.quickSwitch.inputRunes), archived, m.activeTaskID)
	m.quickSwitch.results = res
	m.quickSwitch.usedFallback = fallback
	if len(res) == 0 {
		m.quickSwitch.cursor = 0
		m.quickSwitch.scroll = 0
		return
	}
	if m.quickSwitch.cursor >= len(res) {
		m.quickSwitch.cursor = len(res) - 1
	}
	if m.quickSwitch.cursor < 0 {
		m.quickSwitch.cursor = 0
	}
	m.clampQuickSwitchScroll()
}

func (m *Model) clampQuickSwitchScroll() {
	vis := m.quickSwitchVisibleRows()
	if m.quickSwitch.cursor < m.quickSwitch.scroll {
		m.quickSwitch.scroll = m.quickSwitch.cursor
	}
	if m.quickSwitch.cursor >= m.quickSwitch.scroll+vis {
		m.quickSwitch.scroll = m.quickSwitch.cursor - vis + 1
	}
	maxScroll := max(0, len(m.quickSwitch.results)-vis)
	if m.quickSwitch.scroll > maxScroll {
		m.quickSwitch.scroll = maxScroll
	}
	if m.quickSwitch.scroll < 0 {
		m.quickSwitch.scroll = 0
	}
}

func (m *Model) quickSwitchVisibleRows() int {
	if m.height <= 0 {
		return quickSwitchMaxVisible
	}
	// Reserve 2 border + 1 header + 1 input + 1 divider + 1 divider + 1 footer + 4 outer margin.
	avail := m.height - 11
	if avail < 3 {
		avail = 3
	}
	if avail > quickSwitchMaxVisible {
		avail = quickSwitchMaxVisible
	}
	return avail
}

func quickSwitchFolderInfo(e catalogEntry) (label, compact string) {
	dir := strings.TrimSpace(catalogProjectDir(e))
	if dir == "" {
		return "(no folder)", ""
	}
	compact = shortenPath(dir)
	if compact == "~" || compact == "/" {
		return compact, compact
	}
	lbl := filepath.Base(compact)
	if lbl == "" || lbl == "." {
		lbl = compact
	}
	return lbl, compact
}

// scoreQuickSwitchText ranks how well needle matches primary (and optional secondary path).
// Lower scores are better: 0 exact, 1 prefix, 2 word-prefix, 3 substring, 4 secondary substring,
// 5 fuzzy subsequence, -1 no match.
func scoreQuickSwitchText(primary, secondary, needle string) int {
	if needle == "" {
		return 0
	}
	p := strings.ToLower(strings.TrimSpace(primary))
	clean := strings.TrimLeftFunc(p, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if clean == "" {
		clean = p
	}
	if p == needle || clean == needle {
		return 0
	}
	if strings.HasPrefix(p, needle) || strings.HasPrefix(clean, needle) {
		return 1
	}
	words := strings.FieldsFunc(clean, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, w := range words {
		if strings.HasPrefix(w, needle) {
			return 2
		}
	}
	if strings.Contains(p, needle) {
		return 3
	}
	if secondary != "" && strings.Contains(strings.ToLower(secondary), needle) {
		return 4
	}
	if len(needle) >= 2 && fuzzySubseqMatch(clean, needle) {
		return 5
	}
	return -1
}

// filterQuickSwitchEntries implements space-separated folder-first session search:
//   - empty query: top 10 most recent non-archived sessions
//   - 1 word: matches folder name or session name (or harness/host)
//   - 2+ words: word 1 matches folder, remaining words match session name; if no
//     folder+session matches exist, falls back to matching all words against folder + title.
func filterQuickSwitchEntries(entries []catalogEntry, rawQuery string, archived map[string]time.Time, activeTaskID string) ([]catalogEntry, bool) {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(rawQuery)))

	if len(tokens) == 0 {
		out := make([]catalogEntry, 0, len(entries))
		for _, e := range entries {
			if e.ParentTaskID != "" && !e.YourTurn && (activeTaskID == "" || e.TaskID != activeTaskID) {
				continue
			}
			if inArchivedFolder(e.Cwd, archived) {
				continue
			}
			out = append(out, e)
		}
		sort.SliceStable(out, func(i, j int) bool {
			if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
				return out[i].UpdatedAt.After(out[j].UpdatedAt)
			}
			return out[i].SessionKey < out[j].SessionKey
		})
		if len(out) > quickSwitchDefaultRecent {
			out = out[:quickSwitchDefaultRecent]
		}
		return out, false
	}

	type scored struct {
		entry    catalogEntry
		primary  int
		second   int
		archived bool
	}

	sortScored := func(list []scored) []catalogEntry {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].archived != list[j].archived {
				return !list[i].archived
			}
			if list[i].primary != list[j].primary {
				return list[i].primary < list[j].primary
			}
			if list[i].second != list[j].second {
				return list[i].second < list[j].second
			}
			if !list[i].entry.UpdatedAt.Equal(list[j].entry.UpdatedAt) {
				return list[i].entry.UpdatedAt.After(list[j].entry.UpdatedAt)
			}
			return list[i].entry.SessionKey < list[j].entry.SessionKey
		})
		out := make([]catalogEntry, len(list))
		for i, s := range list {
			out[i] = s.entry
		}
		return out
	}

	if len(tokens) == 1 {
		tok := tokens[0]
		var matches []scored
		for _, e := range entries {
			fLabel, fCompact := quickSwitchFolderInfo(e)
			fScore := scoreQuickSwitchText(fLabel, fCompact, tok)
			tScore := scoreQuickSwitchText(e.Title, "", tok)
			best := -1
			if fScore >= 0 && (best < 0 || fScore < best) {
				best = fScore
			}
			if tScore >= 0 && (best < 0 || tScore < best) {
				best = tScore
			}
			if best < 0 {
				if strings.Contains(strings.ToLower(string(e.Harness)), tok) ||
					(e.Host.Name != "" && strings.Contains(strings.ToLower(e.Host.Name), tok)) {
					best = 6
				}
			}
			if best >= 0 {
				matches = append(matches, scored{
					entry:    e,
					primary:  best,
					archived: inArchivedFolder(e.Cwd, archived),
				})
			}
		}
		return sortScored(matches), false
	}

	// 2+ tokens: first token filters folder, remaining tokens filter session title.
	folderTok := tokens[0]
	nameToks := tokens[1:]
	var primaryMatches []scored
	for _, e := range entries {
		fLabel, fCompact := quickSwitchFolderInfo(e)
		fScore := scoreQuickSwitchText(fLabel, fCompact, folderTok)
		if fScore < 0 {
			continue
		}
		nameSum := 0
		ok := true
		for _, nt := range nameToks {
			ns := scoreQuickSwitchText(e.Title, "", nt)
			if ns < 0 {
				// Also allow matching harness name on a subsequent token (e.g. "dxh claude").
				if strings.HasPrefix(strings.ToLower(string(e.Harness)), nt) {
					ns = 4
				} else {
					ok = false
					break
				}
			}
			nameSum += ns
		}
		if ok {
			primaryMatches = append(primaryMatches, scored{
				entry:    e,
				primary:  fScore,
				second:   nameSum,
				archived: inArchivedFolder(e.Cwd, archived),
			})
		}
	}
	if len(primaryMatches) > 0 {
		return sortScored(primaryMatches), false
	}

	// Smart fallback: match every token against folder, title, or harness.
	var fallbackMatches []scored
	for _, e := range entries {
		fLabel, fCompact := quickSwitchFolderInfo(e)
		total := 0
		ok := true
		for _, tok := range tokens {
			best := -1
			if ts := scoreQuickSwitchText(e.Title, "", tok); ts >= 0 {
				best = ts
			}
			if fs := scoreQuickSwitchText(fLabel, fCompact, tok); fs >= 0 && (best < 0 || fs < best) {
				best = fs
			}
			if best < 0 && strings.Contains(strings.ToLower(string(e.Harness)), tok) {
				best = 6
			}
			if best < 0 {
				ok = false
				break
			}
			total += best
		}
		if ok {
			fallbackMatches = append(fallbackMatches, scored{
				entry:    e,
				primary:  total,
				archived: inArchivedFolder(e.Cwd, archived),
			})
		}
	}
	return sortScored(fallbackMatches), len(fallbackMatches) > 0
}

func (m *Model) updateQuickSwitchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if isQuickSwitchKey(msg) {
		m.quickSwitch.close()
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.quickSwitch.close()
		return m, nil
	case "up", "ctrl+p":
		if len(m.quickSwitch.results) > 0 {
			if m.quickSwitch.cursor > 0 {
				m.quickSwitch.cursor--
			} else {
				m.quickSwitch.cursor = len(m.quickSwitch.results) - 1
			}
			m.clampQuickSwitchScroll()
		}
		return m, nil
	case "down", "ctrl+n":
		if len(m.quickSwitch.results) > 0 {
			m.quickSwitch.cursor = (m.quickSwitch.cursor + 1) % len(m.quickSwitch.results)
			m.clampQuickSwitchScroll()
		}
		return m, nil
	case "enter":
		if len(m.quickSwitch.results) == 0 {
			return m, nil
		}
		idx := m.quickSwitch.cursor
		if idx < 0 || idx >= len(m.quickSwitch.results) {
			idx = 0
		}
		chosen := m.quickSwitch.results[idx]
		m.quickSwitch.close()
		return m, m.openCatalogSession(chosen)
	case "left":
		if m.quickSwitch.inputPos > 0 {
			m.quickSwitch.inputPos--
		}
		return m, nil
	case "right":
		if m.quickSwitch.inputPos < len(m.quickSwitch.inputRunes) {
			m.quickSwitch.inputPos++
		}
		return m, nil
	case "home", "ctrl+a":
		m.quickSwitch.inputPos = 0
		return m, nil
	case "end", "ctrl+e":
		m.quickSwitch.inputPos = len(m.quickSwitch.inputRunes)
		return m, nil
	case "ctrl+u":
		m.quickSwitch.inputRunes = nil
		m.quickSwitch.inputPos = 0
		m.quickSwitch.cursor = 0
		m.refreshQuickSwitchResults()
		return m, nil
	case "ctrl+w":
		if m.quickSwitch.inputPos > 0 {
			p := m.quickSwitch.inputPos
			for p > 0 && unicode.IsSpace(m.quickSwitch.inputRunes[p-1]) {
				p--
			}
			for p > 0 && !unicode.IsSpace(m.quickSwitch.inputRunes[p-1]) {
				p--
			}
			m.quickSwitch.inputRunes = append(m.quickSwitch.inputRunes[:p], m.quickSwitch.inputRunes[m.quickSwitch.inputPos:]...)
			m.quickSwitch.inputPos = p
			m.quickSwitch.cursor = 0
			m.refreshQuickSwitchResults()
		}
		return m, nil
	case "backspace":
		if m.quickSwitch.inputPos > 0 {
			p := m.quickSwitch.inputPos
			m.quickSwitch.inputRunes = append(m.quickSwitch.inputRunes[:p-1], m.quickSwitch.inputRunes[p:]...)
			m.quickSwitch.inputPos = p - 1
			m.quickSwitch.cursor = 0
			m.refreshQuickSwitchResults()
		}
		return m, nil
	case "delete":
		if m.quickSwitch.inputPos < len(m.quickSwitch.inputRunes) {
			p := m.quickSwitch.inputPos
			m.quickSwitch.inputRunes = append(m.quickSwitch.inputRunes[:p], m.quickSwitch.inputRunes[p+1:]...)
			m.quickSwitch.cursor = 0
			m.refreshQuickSwitchResults()
		}
		return m, nil
	}
	// Accept typed runes and pasted text (newlines normalized to spaces).
	if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
		var ins []rune
		if msg.Type == tea.KeySpace {
			ins = []rune{' '}
		} else {
			for _, r := range msg.Runes {
				if r == '\r' || r == '\n' || r == '\t' {
					ins = append(ins, ' ')
				} else if !unicode.IsControl(r) {
					ins = append(ins, r)
				}
			}
		}
		if len(ins) > 0 {
			p := m.quickSwitch.inputPos
			next := make([]rune, 0, len(m.quickSwitch.inputRunes)+len(ins))
			next = append(next, m.quickSwitch.inputRunes[:p]...)
			next = append(next, ins...)
			next = append(next, m.quickSwitch.inputRunes[p:]...)
			m.quickSwitch.inputRunes = next
			m.quickSwitch.inputPos = p + len(ins)
			m.quickSwitch.cursor = 0
			m.refreshQuickSwitchResults()
		}
	}
	return m, nil
}

func (m *Model) updateQuickSwitchMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		if len(m.quickSwitch.results) > 0 && m.quickSwitch.cursor > 0 {
			m.quickSwitch.cursor--
			m.clampQuickSwitchScroll()
		}
		return m, nil
	case tea.MouseButtonWheelDown:
		if len(m.quickSwitch.results) > 0 && m.quickSwitch.cursor < len(m.quickSwitch.results)-1 {
			m.quickSwitch.cursor++
			m.clampQuickSwitchScroll()
		}
		return m, nil
	}
	if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
		inside := msg.X >= m.quickSwitch.boxX && msg.X < m.quickSwitch.boxX+m.quickSwitch.boxW &&
			msg.Y >= m.quickSwitch.boxY && msg.Y < m.quickSwitch.boxY+m.quickSwitch.boxH
		if !inside {
			m.quickSwitch.close()
			return m, nil
		}
		rowIdx := msg.Y - m.quickSwitch.rowStartY
		vis := m.quickSwitchVisibleRows()
		if rowIdx >= 0 && rowIdx < vis {
			absIdx := m.quickSwitch.scroll + rowIdx
			if absIdx >= 0 && absIdx < len(m.quickSwitch.results) {
				chosen := m.quickSwitch.results[absIdx]
				m.quickSwitch.close()
				return m, m.openCatalogSession(chosen)
			}
		}
	}
	return m, nil
}

func quickSwitchAge(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	d := now.Sub(at)
	if d < time.Minute {
		return "now"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	days := int(d.Hours() / 24)
	if days < 14 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dw", days/7)
}

func (m *Model) overlayQuickSwitch(base string) string {
	if !m.quickSwitch.open || m.width < 20 || m.height < 8 {
		return base
	}
	boxW := min(76, max(44, m.width-6))
	if boxW > m.width {
		boxW = m.width
	}
	innerW := max(16, boxW-4) // 2 border cols + 2 inner padding cols

	qStr := strings.TrimSpace(string(m.quickSwitch.inputRunes))
	metaRight := fmt.Sprintf("recent %d", len(m.quickSwitch.results))
	if qStr != "" {
		if len(m.quickSwitch.results) == 1 {
			metaRight = "1 match"
		} else {
			metaRight = fmt.Sprintf("%d matches", len(m.quickSwitch.results))
		}
		if len(strings.Fields(qStr)) >= 2 && !m.quickSwitch.usedFallback && len(m.quickSwitch.results) > 0 {
			metaRight = "folder → session · " + metaRight
		}
	}
	titleLeft := styleHeaderTitle.Render("❯ Jump to session")
	metaStyled := styleDim.Render(metaRight)
	gap := max(1, innerW-lipgloss.Width(titleLeft)-lipgloss.Width(metaStyled))
	headerLine := titleLeft + strings.Repeat(" ", gap) + metaStyled

	// Input bar with cursor.
	var inputLine string
	if len(m.quickSwitch.inputRunes) == 0 {
		inputLine = stylePromptCaret.Render("> ") + styleCursorBlock.Render(" ") + styleDim.Render("folder session  (e.g. micro agent)")
	} else {
		p := m.quickSwitch.inputPos
		if p < 0 {
			p = 0
		}
		if p > len(m.quickSwitch.inputRunes) {
			p = len(m.quickSwitch.inputRunes)
		}
		before := string(m.quickSwitch.inputRunes[:p])
		var curCh, after string
		if p < len(m.quickSwitch.inputRunes) {
			curCh = string(m.quickSwitch.inputRunes[p : p+1])
			after = string(m.quickSwitch.inputRunes[p+1:])
		} else {
			curCh = " "
		}
		inputLine = stylePromptCaret.Render("> ") + styleText.Render(before) + styleCursorBlock.Render(curCh) + styleText.Render(after)
	}
	inputLine = clipANSIWidth(inputLine, innerW)

	rule := styleDivider.Render(strings.Repeat("─", innerW))

	vis := m.quickSwitchVisibleRows()
	results := m.quickSwitch.results
	now := m.currentNow()
	if now.IsZero() {
		now = time.Now()
	}

	var rows []string
	if len(results) == 0 {
		empty := "No matching sessions"
		if qStr == "" {
			empty = "No recent sessions yet"
		}
		rows = append(rows, styleDim.Render("  "+empty))
	} else {
		end := min(len(results), m.quickSwitch.scroll+vis)
		// Compute a clean aligned folder column width (clamped 8..16).
		folderColW := 8
		for i := m.quickSwitch.scroll; i < end; i++ {
			lbl, _ := quickSwitchFolderInfo(results[i])
			if w := lipgloss.Width(lbl); w > folderColW {
				folderColW = w
			}
		}
		if folderColW > 16 {
			folderColW = 16
		}
		for i := m.quickSwitch.scroll; i < end; i++ {
			e := results[i]
			selected := i == m.quickSwitch.cursor
			fLabel, _ := quickSwitchFolderInfo(e)
			fDisp := truncateDisplay(fLabel, folderColW)
			fPad := max(0, folderColW-lipgloss.Width(fDisp))

			var dot string
			switch {
			case e.YourTurn:
				dot = styleWarnBadge.Render("▲")
			case e.Working:
				dot = styleRunBadge.Render("●")
			case e.Unread:
				dot = styleUnreadBadge.Render("●")
			case m.activeTaskID != "" && e.TaskID == m.activeTaskID:
				dot = styleSelectBar.Render("★")
			default:
				dot = styleIdleBadge.Render("·")
			}

			age := quickSwitchAge(e.UpdatedAt, now)
			hTag := string(e.Harness)
			rightPlain := hTag
			if age != "" {
				rightPlain += " " + age
			}
			rightW := lipgloss.Width(rightPlain)

			title := strings.TrimSpace(e.Title)
			if title == "" {
				title = "(untitled)"
			}
			if e.Host.Name != "" {
				title = "@" + e.Host.Name + " " + title
			}
			// Prefix: "▸ " (2) + dot (1) + " " (1) + folder (folderColW) + "  " (2) = folderColW + 6
			titleBudget := max(8, innerW-(folderColW+6)-rightW-2)
			titleDisp := truncateDisplay(title, titleBudget)
			titlePad := max(1, innerW-(folderColW+6)-lipgloss.Width(titleDisp)-rightW)

			if selected {
				bg := lipgloss.NewStyle().Background(colorSelectBg)
				rowStr := bg.Foreground(colorAccent).Bold(true).Render("▸ ") +
					bg.Render(dot) +
					bg.Render(" ") +
					bg.Foreground(colorAccent).Bold(true).Render(fDisp+strings.Repeat(" ", fPad)) +
					bg.Render("  ") +
					bg.Foreground(colorBright).Bold(true).Render(titleDisp+strings.Repeat(" ", titlePad)) +
					bg.Foreground(colorMuted).Render(hTag)
				if age != "" {
					rowStr += bg.Foreground(colorDim).Render(" " + age)
				}
				rows = append(rows, clipANSIWidth(rowStr, innerW))
			} else {
				rowStr := "  " + dot + " " +
					styleFooterFolder.Render(fDisp) + strings.Repeat(" ", fPad) +
					"  " +
					styleText.Render(titleDisp) + strings.Repeat(" ", titlePad) +
					harnessStyle(e.Harness).Render(hTag)
				if age != "" {
					rowStr += " " + styleDim.Render(age)
				}
				rows = append(rows, clipANSIWidth(rowStr, innerW))
			}
		}
	}

	footer := styleDim.Render(truncateDisplay("↑/↓ move · Enter open · Space: folder → session · Esc close", innerW))

	var bodyLines []string
	bodyLines = append(bodyLines, headerLine, inputLine, rule)
	bodyLines = append(bodyLines, rows...)
	bodyLines = append(bodyLines, rule, footer)

	boxStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorAccent).
		Padding(0, 1).
		Width(boxW - 2)
	renderedBox := boxStyle.Render(strings.Join(bodyLines, "\n"))
	boxLines := strings.Split(renderedBox, "\n")

	baseLines := strings.Split(base, "\n")
	for len(baseLines) < m.height {
		baseLines = append(baseLines, "")
	}

	actualBoxW := 0
	for _, bl := range boxLines {
		if w := lipgloss.Width(bl); w > actualBoxW {
			actualBoxW = w
		}
	}
	x0 := max(0, (m.width-actualBoxW)/2)
	y0 := max(1, (m.height-len(boxLines))/2)
	if y0+len(boxLines) > m.height {
		y0 = max(0, m.height-len(boxLines))
	}

	m.quickSwitch.boxX = x0
	m.quickSwitch.boxY = y0
	m.quickSwitch.boxW = actualBoxW
	m.quickSwitch.boxH = len(boxLines)
	// Row 0 of boxLines is top border; +1 header, +2 input, +3 divider -> rows start at y0 + 4.
	m.quickSwitch.rowStartY = y0 + 4

	for i, bl := range boxLines {
		y := y0 + i
		if y < 0 || y >= len(baseLines) {
			continue
		}
		baseLines[y] = overlayCenterLine(baseLines[y], x0, bl, actualBoxW, m.width)
	}
	return strings.Join(baseLines, "\n")
}

func overlayCenterLine(baseLine string, x0 int, boxLine string, boxW, totalWidth int) string {
	left := ansi.Truncate(baseLine, x0, "")
	if lw := lipgloss.Width(left); lw < x0 {
		left += strings.Repeat(" ", x0-lw)
	}
	right := ""
	if x0+boxW < totalWidth {
		right = ansi.TruncateLeft(baseLine, x0+boxW, "")
	}
	combined := left + "\x1b[0m" + boxLine + "\x1b[0m" + right
	if rem := totalWidth - lipgloss.Width(combined); rem > 0 {
		combined += strings.Repeat(" ", rem)
	}
	return combined
}
