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
	usage map[core.Harness]core.ProviderUsage
}

func (m *Model) fetchUsageCmd() tea.Cmd {
	mgr := m.mgr
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		defer cancel()
		return usageLoadedMsg{usage: mgr.RefreshUsage(ctx)}
	}
}

func (m *Model) openUsagePanel() tea.Cmd {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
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

func formatCompactTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.0fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func formatBucketBrief(b core.LocalUsageBucket) string {
	tok := b.InputTokens + b.OutputTokens + b.CacheTokens
	if tok == 0 && b.Sessions == 0 && b.CostUSD < 0.01 {
		return ""
	}
	s := fmt.Sprintf("%s tok · %d sess", formatCompactTokens(tok), b.Sessions)
	if b.CostUSD >= 0.01 {
		s += fmt.Sprintf(" · $%.2f", b.CostUSD)
	}
	return s
}

func isFiveHourWindow(w core.UsageWindow) bool {
	low := strings.ToLower(strings.TrimSpace(w.Label))
	return low == "5h" || (w.WindowMins > 0 && w.WindowMins <= 360 && !strings.Contains(low, " "))
}

func isWeeklyWindow(w core.UsageWindow) bool {
	low := strings.ToLower(strings.TrimSpace(w.Label))
	return low == "weekly" || low == "7d" || (w.WindowMins >= 9000 && w.WindowMins <= 11520 && !strings.Contains(low, " "))
}

func renderUsageWindowRow(label string, w *core.UsageWindow, fallbackMsg, localBrief string, barW, width int, now time.Time) string {
	lbl := padRightDisplay(truncateDisplay(label, 10), 8)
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
	spin := spinnerFrames[m.spinnerIdx]
	usageMap := m.usageSnapshotMap()

	statusNote := ""
	if m.usageLoading {
		statusNote = "  " + styleRunBadge.Render(spin+" refreshing…")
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

	barW := 14
	if width < 92 {
		barW = 10
	}

	out := []string{head}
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
			case win5h == nil && isFiveHourWindow(w):
				wCopy := w
				win5h = &wCopy
			case winWeekly == nil && isWeeklyWindow(w):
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
			mStr := "  " + styleDim.Render(truncateDisplay(strings.Join(meta, " · "), max(10, width-lipgloss.Width(pLine)-3)))
			if lipgloss.Width(pLine)+lipgloss.Width(mStr) <= width {
				pLine += mStr
			}
		}
		out = append(out, pLine)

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

		out = append(out, renderUsageWindowRow("5h", win5h, fallback5h, brief5h, barW, width, now))
		out = append(out, renderUsageWindowRow("Weekly", winWeekly, fallbackWeekly, brief7d, barW, width, now))

		for i := range extraWins {
			ew := extraWins[i]
			out = append(out, renderUsageWindowRow(ew.Label, &ew, "", "", barW, width, now))
		}
	}

	hint := "r refresh · Ctrl+O native /usage · Esc close"
	if m.prevMode != modeChat || m.activeTaskID == "" {
		hint = "r refresh · Esc close"
	}
	out = append(out, "  "+styleDim.Render(truncateDisplay(hint, max(12, width-4))))
	return out
}
