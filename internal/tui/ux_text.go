package tui

import (
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// truncateMiddle shortens s to at most maxCols display cells by eliding the middle with "…",
// keeping both the head and the tail. Similar names (project-with-a-long-name-alpha /
// project-with-a-long-name-beta) stay distinguishable, unlike right-truncation.
func truncateMiddle(s string, maxCols int) string {
	if lipgloss.Width(s) <= maxCols {
		return s
	}
	if maxCols <= 1 {
		return truncateDisplay(s, maxCols)
	}
	runes := []rune(s)
	budget := maxCols - 1 // room for "…"
	headW := (budget + 1) / 2
	tailW := budget - headW

	var head strings.Builder
	cols := 0
	for _, r := range runes {
		rw := lipgloss.Width(string(r))
		if cols+rw > headW {
			break
		}
		head.WriteRune(r)
		cols += rw
	}
	var tail []rune
	cols = 0
	for i := len(runes) - 1; i >= 0; i-- {
		rw := lipgloss.Width(string(runes[i]))
		if cols+rw > tailW {
			break
		}
		tail = append([]rune{runes[i]}, tail...)
		cols += rw
	}
	return head.String() + "…" + string(tail)
}

// onlyGenericLoadOlderRow reports whether the Catalog list is empty apart from the generic
// "Load older sessions (>3d)" row that the default 3-day scan always offers.
func onlyGenericLoadOlderRow(flat []catalogEntry) bool {
	for _, e := range flat {
		if e.LoadMoreOlder == 0 || !strings.HasPrefix(e.Title, "Load older sessions") {
			return false
		}
	}
	return true
}

// renderCatalogWelcome is the first-run empty state: nothing discovered and nothing started.
// canLoadOlder adds the hint for sessions older than the default 3-day scan.
func (m *Model) renderCatalogWelcome(width int, canLoadOlder bool) []string {
	w := max(20, width-4)
	lines := []string{"", "  " + styleHeaderTitle.Render("Welcome to dxh"), ""}
	for _, ln := range wrapPlain("No sessions yet. dxh lists the claude, codex and agy sessions it finds on this machine, plus the ones you start here.", w) {
		lines = append(lines, "  "+styleMuted.Render(ln))
	}
	lines = append(lines, "")
	where := ""
	cwd := m.activeTaskCwd()
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if cwd = shortenPath(cwd); cwd != "" {
		where = " in " + cwd
	}
	row := func(k, desc string) string {
		return "  " + styleKeyHint.Render(padRightDisplay(k, 7)) + styleMuted.Render(truncateDisplay(desc, max(8, w-8)))
	}
	lines = append(lines,
		row("n", "start a new session"+where),
		row("Ctrl+R", "rescan for sessions"),
	)
	if canLoadOlder {
		lines = append(lines, row("m", "look for sessions older than 3 days"))
	}
	lines = append(lines,
		row("?", "all keys"),
		row("Ctrl+C", "quit (press twice)"),
	)
	return lines
}
