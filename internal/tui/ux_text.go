package tui

import (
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
