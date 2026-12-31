package tui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

type usageLoadedMsg struct {
	hostSeq int
	usage   map[core.Harness]core.ProviderUsage
}

func (m *Model) fetchUsageCmd() tea.Cmd {
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return usageLoadedMsg{hostSeq: hostSeq, usage: mgr.RefreshUsage(ctx)}
	}
}

func (m *Model) openUsagePanel() tea.Cmd {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.blurHQSide()
	m.mode = modeUsage
	if m.providerUsage == nil {
		m.providerUsage = m.mgr.ProviderUsageSnapshot()
	}
	if !m.usageLoading && (m.lastUsageRefresh.IsZero() || time.Since(m.lastUsageRefresh) > 20*time.Second) {
		m.usageLoading = true
		return m.fetchUsageCmd()
	}
	return nil
}

func (m *Model) updateUsage(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "u", "q":
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
		} else {
			m.mode = modeCatalog
		}
		return m, nil
	case "r":
		m.usageLoading = true
		return m, m.fetchUsageCmd()
	case "tab", "f":
		switch m.usageFilter {
		case "":
			m.usageFilter = core.HarnessCodex
		case core.HarnessCodex:
			m.usageFilter = core.HarnessClaude
		case core.HarnessClaude:
			m.usageFilter = core.HarnessAgy
		default:
			m.usageFilter = ""
		}
		return m, nil
	case "c":
		m.usageDirectOnly = !m.usageDirectOnly
		return m, nil
	case "ctrl+o":
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
			return m, m.launchNativeCLI(m.activeTaskID)
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) usageSnapshotMap() map[core.Harness]core.ProviderUsage {
	if len(m.providerUsage) > 0 {
		return m.providerUsage
	}
	if m.onRemoteHost() && m.usageLoading {
		return nil
	}
	return m.mgr.ProviderUsageSnapshot()
}

func remainingPercent(w core.UsageWindow) float64 {
	if w.Status == "rejected" {
		return 0
	}
	rem := 100.0 - w.UsedPercent
	if rem < 0 {
		return 0
	}
	if rem > 100 {
		return 100
	}
	return rem
}

func remainingStyle(remPct float64, rejected bool) lipgloss.Style {
	switch {
	case rejected || remPct <= 10:
		return styleErrBadge
	case remPct <= 35:
		return styleWarnBadge
	default:
		return styleToolOK
	}
}

// formatFooterUsagePill returns a compact, remaining-first limit summary
// (e.g. "7d 100% left" or "5h 88% · 7d 76% left") for the active harness.
func (m *Model) formatFooterUsagePill(h core.Harness) string {
	u, ok := m.usageSnapshotMap()[h]
	if !ok || len(u.Windows) == 0 {
		return ""
	}
	now := time.Now()
	wins := discover.MergeUsageWindows(u.Windows, nil, now)
	type pillItem struct {
		lbl      string
		rem      int
		hasPct   bool
		rejected bool
		warn     bool
	}
	var items []pillItem
	for _, w := range wins {
		if !w.HasPercent && w.Status != "rejected" && w.Status != "allowed_warning" {
			continue
		}
		items = append(items, pillItem{
			lbl:      shortUsageWindowLabel(w.Label),
			rem:      int(math.Round(remainingPercent(w))),
			hasPct:   w.HasPercent,
			rejected: w.Status == "rejected",
			warn:     w.Status == "allowed_warning",
		})
		if len(items) >= 2 {
			break
		}
	}
	if len(items) == 0 {
		return ""
	}

	var parts []string
	for i, it := range items {
		isLast := i == len(items)-1
		if it.rejected {
			parts = append(parts, styleErrBadge.Render(it.lbl+" 0% left"))
			continue
		}
		if it.hasPct {
			txt := fmt.Sprintf("%s %d%%", it.lbl, it.rem)
			if isLast {
				txt += " left"
			}
			st := styleMuted
			if it.rem <= 10 {
				st = styleErrBadge
			} else if it.rem <= 35 {
				st = styleWarnBadge
			}
			parts = append(parts, st.Render(txt))
			continue
		}
		if it.warn {
			parts = append(parts, styleWarnBadge.Render(it.lbl+" low"))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, styleDim.Render(" · "))
}

func shortUsageWindowLabel(lbl string) string {
	low := strings.ToLower(strings.TrimSpace(lbl))
	switch {
	case low == "weekly" || low == "7d":
		return "7d"
	case strings.HasPrefix(low, "weekly "):
		return "7d"
	case low == "daily" || low == "24h":
		return "24h"
	default:
		return truncateDisplay(lbl, 8)
	}
}

// renderRemainingBar draws a remaining-capacity progress bar where a full green bar
// means 100% remaining and an emptying amber/red bar signals approaching the cap.
func renderRemainingBar(remPct float64, width int, rejected bool) string {
	if width < 4 {
		width = 4
	}
	clamped := remPct
	if rejected || clamped < 0 {
		clamped = 0
	}
	if clamped > 100 {
		clamped = 100
	}
	filled := int(math.Round(clamped / 100.0 * float64(width)))
	if clamped > 0 && filled == 0 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	fillStyle := remainingStyle(clamped, rejected)
	return fillStyle.Render(strings.Repeat("█", filled)) + styleDivider.Render(strings.Repeat("░", width-filled))
}

func formatUsageReset(resetsAt time.Time, now time.Time) string {
	if resetsAt.IsZero() {
		return ""
	}
	d := resetsAt.Sub(now)
	if d <= 0 {
		return "resets soon"
	}
	if d < time.Hour {
		mins := max(1, int(d.Minutes()))
		return fmt.Sprintf("resets in %dm", mins)
	}
	if d < 24*time.Hour {
		h := int(d / time.Hour)
		mins := int((d % time.Hour) / time.Minute)
		if mins > 0 {
			return fmt.Sprintf("resets in %dh %dm", h, mins)
		}
		return fmt.Sprintf("resets in %dh", h)
	}
	days := int(d / (24 * time.Hour))
	hours := int((d % (24 * time.Hour)) / time.Hour)
	return fmt.Sprintf("resets in %dd %dh (%s)", days, hours, resetsAt.Local().Format("Mon Jan 02"))
}

func formatBucketBrief(b core.LocalUsageBucket) string {
	tok := b.InputTokens + b.OutputTokens + b.CacheTokens
	if tok == 0 && b.Sessions == 0 && b.CostUSD < 0.01 {
		return ""
	}
	s := fmt.Sprintf("%s tok · %d sess", core.CompactTokens(tok), b.Sessions)
	if b.CostUSD >= 0.01 {
		s += fmt.Sprintf(" · $%.2f", b.CostUSD)
	}
	return s
}

func renderUsageWindowRow(label string, w *core.UsageWindow, fallbackMsg, localBrief string, lblW, barW, width int, now time.Time) string {
	lbl := padRightDisplay(truncateDisplay(label, lblW), lblW)
	row := "    " + styleMuted.Render(lbl) + " "

	if w != nil {
		if w.HasPercent {
			rem := remainingPercent(*w)
			remInt := int(math.Round(rem))
			pctStyle := remainingStyle(rem, w.Status == "rejected")
			pctStr := fmt.Sprintf("%3d%% left", remInt)
			if w.Status == "rejected" {
				pctStr = "  0% left (LIMIT)"
			}
			row += renderRemainingBar(rem, barW, w.Status == "rejected") + " " + pctStyle.Render(pctStr)
		} else if w.Status != "" {
			stStyle := styleMuted
			if w.Status == "rejected" {
				stStyle = styleErrBadge
			} else if w.Status == "allowed_warning" {
				stStyle = styleWarnBadge
			}
			row += stStyle.Render(w.Status)
		}
		if rst := formatUsageReset(w.ResetsAt, now); rst != "" {
			remCols := width - lipgloss.Width(row) - 3
			if remCols >= 10 {
				row += "  " + styleDim.Render(truncateDisplay(rst, remCols))
			}
		}
		if localBrief != "" {
			extra := "  ·  " + localBrief
			if lipgloss.Width(row)+lipgloss.Width(extra) <= width-1 {
				row += styleDim.Render(extra)
			}
		}
		return row
	}

	// No provider-reported % for this window: show crisp status + local rolling activity.
	var parts []string
	if fallbackMsg != "" {
		parts = append(parts, styleDim.Render(fallbackMsg))
	}
	if localBrief != "" {
		parts = append(parts, styleMuted.Render(localBrief))
	}
	if len(parts) == 0 {
		parts = append(parts, styleDim.Render("—"))
	}
	sep := styleDim.Render("  ·  ")
	joined := strings.Join(parts, sep)
	avail := max(8, width-lipgloss.Width(row)-1)
	if lipgloss.Width(joined) > avail {
		// Fall back cleanly to plain truncated text when narrow.
		plain := fallbackMsg
		if localBrief != "" {
			if plain != "" {
				plain += " · " + localBrief
			} else {
				plain = localBrief
			}
		}
		if plain == "" {
			plain = "—"
		}
		return row + styleDim.Render(truncateDisplay(plain, avail))
	}
	return row + joined
}

func (m *Model) renderInlineUsagePanel(width int) []string {
	now := time.Now()
	usageMap := m.usageSnapshotMap()

	statusNote := ""
	if m.usageLoading {
		statusNote = "  " + renderSpinner(m.spinTick(), "usage") + styleRunBadge.Render(" refreshing…")
	} else if !m.lastUsageRefresh.IsZero() {
		age := relativeAge(m.lastUsageRefresh)
		if age == "" || age == "now" {
			age = "just now"
		} else {
			age += " ago"
		}
		statusNote = styleDim.Render("  (updated " + age + " · remaining quota)")
	}

	head := "  " + styleRunBadge.Render("◔") + " " + styleDrawerTitle.Render("Usage & Limits")
	if statusNote != "" && lipgloss.Width(head)+lipgloss.Width(statusNote) <= width {
		head += statusNote
	}

	// Show active session's harness first when opened from Chat, followed by the remaining providers.
	order := []core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy}
	if m.prevMode == modeChat && m.activeTaskID != "" {
		if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok && snap.Task.ActiveHarness != "" {
			ordered := []core.Harness{snap.Task.ActiveHarness}
			for _, h := range order {
				if h != snap.Task.ActiveHarness {
					ordered = append(ordered, h)
				}
			}
			order = ordered
		}
	}

	sideBySide := width >= 164
	leftW := width
	rightW := width
	if sideBySide {
		leftW = min(94, max(78, width/2-1))
		rightW = min(96, width-leftW-2)
	}

	barW := 14
	if leftW < 92 {
		barW = 10
	}

	limitsLines := []string{head}
	for _, h := range order {
		u, ok := usageMap[h]
		if !ok {
			u = core.ProviderUsage{Harness: h}
		}
		wins := discover.MergeUsageWindows(u.Windows, nil, now)

		var win5h, winWeekly *core.UsageWindow
		var extraWins []core.UsageWindow
		for i := range wins {
			w := wins[i]
			switch {
			case win5h == nil && w.IsFiveHour():
				wCopy := w
				win5h = &wCopy
			case winWeekly == nil && w.IsWeekly():
				wCopy := w
				winWeekly = &wCopy
			default:
				extraWins = append(extraWins, w)
			}
		}

		// Provider header row: "  codex  prolite · 2 reset credits" or "  agy  (5h/weekly % via Ctrl+O → /usage)"
		pLine := "  " + harnessStyle(h).Render(string(h))
		var meta []string
		if u.Plan != "" {
			meta = append(meta, u.Plan)
		}
		if u.ResetCredits > 0 {
			noun := "reset credits"
			if u.ResetCredits == 1 {
				noun = "reset credit"
			}
			meta = append(meta, fmt.Sprintf("%d %s", u.ResetCredits, noun))
		}
		if u.ExtraCredits != "" {
			meta = append(meta, "credits: "+u.ExtraCredits)
		}
		if len(wins) == 0 {
			switch h {
			case core.HarnessAgy:
				meta = append(meta, "5h/weekly % via Ctrl+O → /usage")
			case core.HarnessClaude:
				meta = append(meta, "5h/weekly % updates on turns · Ctrl+O → /usage")
			default:
				if u.Note != "" {
					meta = append(meta, u.Note)
				}
			}
		}
		if len(meta) > 0 {
			mStr := "  " + styleDim.Render(truncateDisplay(strings.Join(meta, " · "), max(10, leftW-lipgloss.Width(pLine)-3)))
			if lipgloss.Width(pLine)+lipgloss.Width(mStr) <= leftW {
				pLine += mStr
			}
		}
		limitsLines = append(limitsLines, pLine)

		brief5h := formatBucketBrief(u.Local5h)
		brief7d := formatBucketBrief(u.Local7d)

		fallback5h := "—"
		if h == core.HarnessCodex && winWeekly != nil && win5h == nil {
			if u.Plan != "" {
				fallback5h = "no 5h cap on " + u.Plan
			} else {
				fallback5h = "no 5h cap"
			}
		}
		fallbackWeekly := "—"

		lblW := 9
		if leftW >= 92 {
			for _, ew := range extraWins {
				if w := lipgloss.Width(ew.Label); w > lblW {
					lblW = min(12, w)
				}
			}
		}

		limitsLines = append(limitsLines, renderUsageWindowRow("5h", win5h, fallback5h, brief5h, lblW, barW, leftW, now))
		limitsLines = append(limitsLines, renderUsageWindowRow("Weekly", winWeekly, fallbackWeekly, brief7d, lblW, barW, leftW, now))

		for i := range extraWins {
			ew := extraWins[i]
			limitsLines = append(limitsLines, renderUsageWindowRow(ew.Label, &ew, "", "", lblW, barW, leftW, now))
		}
	}

	stats := aggregateDailyTokenStats(usageMap, m.usageFilter, m.usageDirectOnly, now)

	// Determine total row budget so we never overflow short terminals (e.g. 80x24 or 120x28).
	maxTotalRows := m.inlinePanelMaxRows
	if maxTotalRows <= 0 && m.height > 0 {
		maxTotalRows = max(12, m.height-8)
	}

	var out []string
	if sideBySide {
		rightBudget := max(11, len(limitsLines))
		if maxTotalRows > 0 && rightBudget > maxTotalRows-1 {
			rightBudget = max(4, maxTotalRows-1)
		}
		statsLines := renderPersonalTokenStatsPanel(stats, m.usageFilter, m.usageDirectOnly, rightW, rightBudget, now)
		rows := max(len(limitsLines), len(statsLines))
		sep := " " + styleDivider.Render("│")
		for i := 0; i < rows; i++ {
			left := ""
			if i < len(limitsLines) {
				left = limitsLines[i]
			}
			right := ""
			if i < len(statsLines) {
				right = statsLines[i]
			}
			line := padRightDisplay(truncateDisplay(left, leftW), leftW) + sep + truncateDisplay(right, rightW)
			out = append(out, line)
		}
	} else {
		out = append(out, limitsLines...)
		// Remaining rows for divider + personal stats + 1 hint row.
		statsBudget := 11
		if maxTotalRows > 0 {
			statsBudget = maxTotalRows - len(limitsLines) - 2 // -1 divider, -1 hint
		}
		if statsBudget >= 2 {
			ruleW := max(12, width-4)
			out = append(out, "  "+styleDivider.Render(strings.Repeat("─", ruleW)))
			statsLines := renderPersonalTokenStatsPanel(stats, m.usageFilter, m.usageDirectOnly, width, statsBudget, now)
			out = append(out, statsLines...)
		} else if maxTotalRows-len(limitsLines)-1 >= 1 {
			// Tight terminal (e.g. 80x24 with extra windows): omit divider to preserve a compact 1-line sparkline.
			statsLines := renderPersonalTokenStatsPanel(stats, m.usageFilter, m.usageDirectOnly, width, 1, now)
			out = append(out, statsLines...)
		}
	}

	filterLbl := "all"
	if m.usageFilter != "" {
		filterLbl = string(m.usageFilter)
	}
	modeLbl := "in+out"
	if m.usageDirectOnly {
		modeLbl = "all tok"
	}
	hint := fmt.Sprintf("r refresh · Tab filter (%s) · c %s · Ctrl+O native /usage · Esc close", filterLbl, modeLbl)
	if m.prevMode != modeChat || m.activeTaskID == "" {
		hint = fmt.Sprintf("r refresh · Tab filter (%s) · c %s · Esc close", filterLbl, modeLbl)
	}
	out = append(out, "  "+styleDim.Render(truncateDisplay(hint, max(12, width-4))))
	return out
}

type dailyTokenDay struct {
	date      string
	total     int64
	codex     int64
	claude    int64
	agy       int64
	in        int64
	out       int64
	cache     int64
	sessions  int
	messages  int
	costUSD   float64
}

type personalTokenStats struct {
	days        []dailyTokenDay
	today       int64
	sum7        int64
	sum14       int64
	avg14       int64
	maxDay      int64
	peakDate    string
	activeDays  int
	streak      int
	totalIn     int64
	totalOut    int64
	totalCache  int64
	totalCost   float64
	byHarness   map[core.Harness]int64
	allHarnessesTotal int64
}

func aggregateDailyTokenStats(usageMap map[core.Harness]core.ProviderUsage, filter core.Harness, directOnly bool, now time.Time) personalTokenStats {
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	firstDay := todayStart.AddDate(0, 0, -(discover.UsageDailyDays - 1))

	st := personalTokenStats{
		days:      make([]dailyTokenDay, discover.UsageDailyDays),
		byHarness: make(map[core.Harness]int64, 3),
	}
	idxByDate := make(map[string]int, discover.UsageDailyDays)
	for i := range st.days {
		k := firstDay.AddDate(0, 0, i).Format("2006-01-02")
		st.days[i].date = k
		idxByDate[k] = i
	}

	valOf := func(d core.DailyTokenUsage) int64 {
		if directOnly {
			return d.DirectTokens()
		}
		return d.TotalTokens()
	}

	for _, h := range []core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy} {
		u := usageMap[h]
		for _, d := range u.Daily {
			i, ok := idxByDate[d.Date]
			if !ok {
				continue
			}
			v := valOf(d)
			st.byHarness[h] += v
			st.allHarnessesTotal += v
			if filter != "" && filter != h {
				continue
			}
			day := &st.days[i]
			day.total += v
			day.in += d.InputTokens
			day.out += d.OutputTokens
			day.cache += d.CacheTokens
			day.sessions += d.Sessions
			day.messages += d.Messages
			day.costUSD += d.CostUSD
			switch h {
			case core.HarnessCodex:
				day.codex += v
			case core.HarnessClaude:
				day.claude += v
			case core.HarnessAgy:
				day.agy += v
			}
		}
	}

	for i, d := range st.days {
		st.sum14 += d.total
		st.totalIn += d.in
		st.totalOut += d.out
		st.totalCache += d.cache
		st.totalCost += d.costUSD
		if i >= len(st.days)-7 {
			st.sum7 += d.total
		}
		if d.total > 0 {
			st.activeDays++
		}
		if d.total > st.maxDay {
			st.maxDay = d.total
			st.peakDate = d.date
		}
	}
	if len(st.days) > 0 {
		st.today = st.days[len(st.days)-1].total
		st.avg14 = st.sum14 / int64(len(st.days))
		// Streak counts consecutive active days up to today (or yesterday if today is still 0).
		end := len(st.days) - 1
		if st.days[end].total == 0 && end > 0 && st.days[end-1].total > 0 {
			end--
		}
		for i := end; i >= 0 && st.days[i].total > 0; i-- {
			st.streak++
		}
	}
	return st
}

// compactBarTokens formats a compact 1..4 char token count for above a narrow chart bar.
func compactBarTokens(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n >= 9_950_000_000:
		return fmt.Sprintf("%.0fB", float64(n)/1_000_000_000)
	case n >= 999_500_000:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000)
	case n >= 9_950_000:
		return fmt.Sprintf("%.0fM", float64(n)/1_000_000)
	case n >= 999_500:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.0fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

var usageBlockLevels = []string{" ", "▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}

// splitStackedSteps distributes totalSteps across (codex, claude, agy) proportionally
// using largest-remainder allocation so the segment heights sum exactly to totalSteps.
func splitStackedSteps(totalSteps int, codex, claude, agy int64) [3]int {
	var out [3]int
	vals := [3]int64{codex, claude, agy}
	sum := codex + claude + agy
	if totalSteps <= 0 || sum <= 0 {
		return out
	}
	var frac [3]float64
	assigned := 0
	for i, v := range vals {
		if v <= 0 {
			continue
		}
		exact := float64(v) / float64(sum) * float64(totalSteps)
		f := int(math.Floor(exact))
		out[i] = f
		frac[i] = exact - float64(f)
		assigned += f
	}
	for assigned < totalSteps {
		best := -1
		for i := 0; i < 3; i++ {
			if vals[i] <= 0 {
				continue
			}
			if best == -1 || frac[i] > frac[best] {
				best = i
			}
		}
		if best == -1 {
			break
		}
		out[best]++
		frac[best] = -1
		assigned++
	}
	return out
}

func renderStackedBarCell(row, barW, totalSteps int, segs [3]int) string {
	lo := row * 8
	fill := totalSteps - lo
	if fill <= 0 {
		return strings.Repeat(" ", barW)
	}
	if fill > 8 {
		fill = 8
	}
	harnesses := [3]core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy}
	var (
		overlaps []struct {
			h     core.Harness
			start int
			end   int
		}
		cursor int
	)
	for i, s := range segs {
		if s <= 0 {
			continue
		}
		segStart, segEnd := cursor, cursor+s
		cursor = segEnd
		ovStart := max(lo, segStart)
		ovEnd := min(lo+fill, segEnd)
		if ovEnd > ovStart {
			overlaps = append(overlaps, struct {
				h     core.Harness
				start int
				end   int
			}{h: harnesses[i], start: ovStart, end: ovEnd})
		}
	}
	if len(overlaps) == 0 {
		return strings.Repeat(" ", barW)
	}
	if len(overlaps) == 1 {
		glyph := strings.Repeat(usageBlockLevels[fill], barW)
		return lipgloss.NewStyle().Foreground(harnessColor(overlaps[0].h)).Render(glyph)
	}
	// When a full row transitions between two stacked harness colors, render the exact
	// lower block in the lower harness's fg over the upper harness's bg for a crisp split.
	if fill == 8 {
		bot := overlaps[0]
		top := overlaps[len(overlaps)-1]
		split := bot.end - lo
		if split < 1 {
			split = 1
		}
		if split > 7 {
			split = 7
		}
		glyph := strings.Repeat(usageBlockLevels[split], barW)
		return lipgloss.NewStyle().
			Foreground(harnessColor(bot.h)).
			Background(harnessColor(top.h)).
			Render(glyph)
	}
	// Partial top row: keep terminal background transparent and use dominant overlapping color.
	best := overlaps[0]
	for _, ov := range overlaps[1:] {
		if ov.end-ov.start > best.end-best.start {
			best = ov
		}
	}
	glyph := strings.Repeat(usageBlockLevels[fill], barW)
	return lipgloss.NewStyle().Foreground(harnessColor(best.h)).Render(glyph)
}

func usageDateSpanLabel(days []dailyTokenDay, loc *time.Location) string {
	if len(days) == 0 {
		return ""
	}
	first, err1 := time.ParseInLocation("2006-01-02", days[0].date, loc)
	last, err2 := time.ParseInLocation("2006-01-02", days[len(days)-1].date, loc)
	if err1 != nil || err2 != nil {
		return ""
	}
	if first.Month() == last.Month() {
		return fmt.Sprintf("%s %d–%d", first.Format("Jan"), first.Day(), last.Day())
	}
	return fmt.Sprintf("%s %d–%s %d", first.Format("Jan"), first.Day(), last.Format("Jan"), last.Day())
}

func renderPersonalTokenStatsPanel(st personalTokenStats, filter core.Harness, directOnly bool, width, maxRows int, now time.Time) []string {
	if maxRows <= 0 {
		return nil
	}
	scopeParts := []string{fmt.Sprintf("%dd", len(st.days))}
	if span := usageDateSpanLabel(st.days, now.Location()); span != "" {
		scopeParts = append(scopeParts, span)
	}
	if filter != "" {
		scopeParts = append(scopeParts, string(filter))
	}
	if directOnly {
		scopeParts = append(scopeParts, "in+out")
	}
	head := "  " + styleRunBadge.Render("◔") + " " + styleDrawerTitle.Render("Personal Token Usage") +
		"  " + styleDim.Render(strings.Join(scopeParts, " · "))

	if st.sum14 == 0 {
		emptyMsg := "No local token activity recorded in the last 14 days."
		if filter != "" {
			emptyMsg = fmt.Sprintf("No local %s token activity in the last 14 days (Tab to switch).", filter)
		}
		if maxRows == 1 {
			return []string{truncateDisplay(head+"  "+styleDim.Render("none"), width)}
		}
		return []string{
			truncateDisplay(head, width),
			"    " + styleDim.Render(truncateDisplay(emptyMsg, max(10, width-5))),
		}
	}

	// Build KPI summary line (adapts cleanly to width).
	kpiParts := []string{
		styleDim.Render("today ") + styleBold.Render(core.CompactTokens(st.today)),
		styleDim.Render("7d ") + styleText.Render(core.CompactTokens(st.sum7)),
		styleDim.Render("14d ") + styleText.Render(core.CompactTokens(st.sum14)),
		styleDim.Render("avg ") + styleMuted.Render(core.CompactTokens(st.avg14)+"/d"),
	}
	if st.peakDate != "" && st.maxDay > 0 {
		peakLabel := st.peakDate
		if pt, err := time.ParseInLocation("2006-01-02", st.peakDate, now.Location()); err == nil {
			peakLabel = pt.Format("Jan 02")
		}
		kpiParts = append(kpiParts, styleDim.Render("peak ")+styleMuted.Render(core.CompactTokens(st.maxDay)+" ("+peakLabel+")"))
	}
	if st.streak > 1 {
		kpiParts = append(kpiParts, styleDim.Render(fmt.Sprintf("%dd streak", st.streak)))
	}
	kpiSep := styleDim.Render(" · ")
	kpiLine := "  "
	for i, part := range kpiParts {
		cand := part
		if i > 0 {
			cand = kpiSep + part
		}
		if lipgloss.Width(kpiLine)+lipgloss.Width(cand) <= width-1 {
			kpiLine += cand
		} else {
			break
		}
	}

	// Build harness legend + token mix breakdown line.
	var legParts []string
	for _, h := range []core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy} {
		v := st.byHarness[h]
		if v == 0 && filter != h {
			continue
		}
		swatch := lipgloss.NewStyle().Foreground(harnessColor(h)).Render("■")
		pct := 0
		if st.allHarnessesTotal > 0 {
			pct = int(math.Round(float64(v) / float64(st.allHarnessesTotal) * 100))
		}
		lbl := fmt.Sprintf("%s %s (%d%%)", h, core.CompactTokens(v), pct)
		if filter != "" && filter != h {
			legParts = append(legParts, styleDim.Render("□ "+lbl))
		} else {
			legParts = append(legParts, swatch+" "+styleMuted.Render(lbl))
		}
	}
	mix := fmt.Sprintf("in %s · out %s", core.CompactTokens(st.totalIn), core.CompactTokens(st.totalOut))
	if !directOnly && st.totalCache > 0 {
		mix += " · cache " + core.CompactTokens(st.totalCache)
	}
	if st.totalCost >= 0.01 && (filter == "" || filter == core.HarnessClaude) {
		mix += fmt.Sprintf(" · $%.2f", st.totalCost)
	}
	legendLine := "  " + strings.Join(legParts, "  ")
	mixInline := false
	if mixStr := "  " + styleDim.Render("·  "+mix); lipgloss.Width(legendLine)+lipgloss.Width(mixStr) <= width-1 {
		legendLine += mixStr
		mixInline = true
	}

	// Compact sparkline fallback when vertical room or horizontal room is tight (e.g. 80x24).
	const yAxisW = 6
	plotW := width - 2 - yAxisW
	barW, gap := 0, 0
	switch {
	case plotW >= len(st.days)*5:
		barW, gap = 3, 2
	case plotW >= len(st.days)*4:
		barW, gap = 2, 2
	case plotW >= len(st.days)*3:
		barW, gap = 2, 1
	case plotW >= len(st.days)*2:
		barW, gap = 1, 1
	}

	if maxRows < 6 || barW == 0 {
		var spark strings.Builder
		for _, d := range st.days {
			if d.total <= 0 || st.maxDay <= 0 {
				spark.WriteString(styleDim.Render("·"))
				continue
			}
			lvl := max(1, min(8, int(math.Round(float64(d.total)/float64(st.maxDay)*8))))
			dom := core.HarnessCodex
			domV := d.codex
			if d.claude > domV {
				dom, domV = core.HarnessClaude, d.claude
			}
			if d.agy > domV {
				dom = core.HarnessAgy
			}
			spark.WriteString(lipgloss.NewStyle().Foreground(harnessColor(dom)).Render(usageBlockLevels[lvl]))
		}
		if maxRows == 1 {
			compact := "  " + styleRunBadge.Render("◔") + " " + styleDrawerTitle.Render("Personal Token Usage") +
				"  " + spark.String() + "  " +
				styleDim.Render("today ") + styleBold.Render(core.CompactTokens(st.today)) +
				styleDim.Render(" · 14d ") + styleText.Render(core.CompactTokens(st.sum14))
			return []string{truncateDisplay(compact, width)}
		}
		firstLbl := st.days[0].date[8:]
		lastLbl := st.days[len(st.days)-1].date[8:]
		sparkLine := "  " + spark.String() + " " + styleDim.Render(firstLbl+".."+lastLbl)
		if lipgloss.Width(sparkLine)+2+lipgloss.Width(strings.TrimLeft(legendLine, " ")) <= width-1 {
			sparkLine += "  " + strings.TrimLeft(legendLine, " ")
		}
		out := []string{truncateDisplay(head, width)}
		if maxRows >= 2 {
			out = append(out, truncateDisplay(kpiLine, width))
		}
		if maxRows >= 3 {
			out = append(out, truncateDisplay(sparkLine, width))
		}
		return out
	}

	step := barW + gap
	showTopVals := step >= 5 && maxRows >= 9
	showWeekdays := maxRows >= 11
	showMixRow := !mixInline && maxRows >= 12
	overhead := 4 // head + kpi + dates + legend
	if showTopVals {
		overhead++
	}
	if showWeekdays {
		overhead++
	}
	if showMixRow {
		overhead++
	}
	chartH := min(6, max(3, maxRows-overhead))
	totalSteps := chartH * 8

	daySteps := make([]int, len(st.days))
	daySegs := make([][3]int, len(st.days))
	for i, d := range st.days {
		if d.total <= 0 || st.maxDay <= 0 {
			continue
		}
		s := max(1, min(totalSteps, int(math.Round(float64(d.total)/float64(st.maxDay)*float64(totalSteps)))))
		daySteps[i] = s
		daySegs[i] = splitStackedSteps(s, d.codex, d.claude, d.agy)
	}

	out := []string{
		truncateDisplay(head, width),
		truncateDisplay(kpiLine, width),
	}

	// Optional compact value labels right above each day column.
	if showTopVals {
		var valRow strings.Builder
		valRow.WriteString("  " + strings.Repeat(" ", yAxisW))
		maxLbl := max(1, step-1)
		for i, d := range st.days {
			lbl := compactBarTokens(d.total)
			if len(lbl) > maxLbl {
				lbl = lbl[:maxLbl]
			}
			cell := padRightDisplay(lbl, step)
			if i == len(st.days)-1 && lbl != "" {
				valRow.WriteString(styleBold.Render(cell))
			} else {
				valRow.WriteString(styleDim.Render(cell))
			}
		}
		out = append(out, truncateDisplay(valRow.String(), width))
	}

	// Render vertical stacked bar rows from top (chartH-1) down to bottom (0).
	topTick := compactBarTokens(st.maxDay)
	midTick := compactBarTokens(st.maxDay / 2)
	for r := chartH - 1; r >= 0; r-- {
		axis := ""
		switch {
		case r == chartH-1:
			axis = topTick
		case r == chartH/2 && chartH >= 5:
			axis = midTick
		case r == 0:
			axis = "0"
		}
		yLbl := fmt.Sprintf("%5s ", axis)
		var row strings.Builder
		row.WriteString("  " + styleDim.Render(yLbl))
		for i := range st.days {
			if r == 0 && daySteps[i] == 0 {
				row.WriteString(styleDim.Render(strings.Repeat("─", barW)))
			} else {
				row.WriteString(renderStackedBarCell(r, barW, daySteps[i], daySegs[i]))
			}
			if i < len(st.days)-1 {
				row.WriteString(strings.Repeat(" ", gap))
			}
		}
		out = append(out, truncateDisplay(row.String(), width))
	}

	// Date axis row (day of month, highlighting today).
	var dateRow strings.Builder
	dateRow.WriteString("  " + strings.Repeat(" ", yAxisW))
	for i, d := range st.days {
		lbl := d.date[8:]
		if i == len(st.days)-1 && step >= 5 {
			lbl = "Today"
		}
		cell := padRightDisplay(lbl, step)
		if i == len(st.days)-1 {
			dateRow.WriteString(styleBold.Render(cell))
		} else {
			dateRow.WriteString(styleDim.Render(cell))
		}
	}
	out = append(out, truncateDisplay(dateRow.String(), width))

	if showWeekdays {
		var wdRow strings.Builder
		wdRow.WriteString("  " + strings.Repeat(" ", yAxisW))
		for i, d := range st.days {
			wd := " "
			if pt, err := time.ParseInLocation("2006-01-02", d.date, now.Location()); err == nil {
				wd = pt.Format("Mon")[:1]
				if step >= 4 {
					wd = pt.Format("Mon")[:2]
				}
			}
			cell := padRightDisplay(wd, step)
			if i == len(st.days)-1 {
				wdRow.WriteString(styleMuted.Render(cell))
			} else {
				wdRow.WriteString(styleDim.Render(cell))
			}
		}
		out = append(out, truncateDisplay(wdRow.String(), width))
	}

	out = append(out, truncateDisplay(legendLine, width))
	if showMixRow && len(out) < maxRows {
		out = append(out, "  "+styleDim.Render(truncateDisplay(mix, max(10, width-3))))
	}
	return out
}
