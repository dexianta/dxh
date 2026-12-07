package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// sessionsBoxExpandMinWidth is the narrowest Chat width at which the floating sessions box is
// drawn expanded. Below it the timeline's prose column (up to ~100 cols) would run under the
// box, so the box collapses to a one-line badge in the top divider and only expands while
// focused (→ on an empty composer, or a click on the badge).
const sessionsBoxExpandMinWidth = 140

func (m *Model) sessionsBoxCollapsed() bool {
	return m.sidebarActive() && m.width < sessionsBoxExpandMinWidth && !m.sidebarFocused
}

// renderSessionsBadgeDivider returns the Chat top divider with a right-aligned sessions badge
// embedded in it (e.g. "──── ≡ dxh 3 ▲1 ✦1 ❖2 · → ─"), plus the badge's x-range for clicks.
func (m *Model) renderSessionsBadgeDivider(snap manager.TaskSnapshot, width int, spin string) (string, int, int) {
	ordered := m.orderedSidebarSnapshots()
	// Same signals the expanded box shows per row: ▲ blocked, ✗ failed, ? question, ● unread.
	var needs, failed, running, asks, unread int
	for _, it := range ordered {
		switch it.snap.Task.State {
		case core.StateNeedsInput:
			needs++
		case core.StateRunning:
			running++
		case core.StateError:
			failed++
		default:
			if countRunningSubagents(it.snap.Subagents) > 0 || len(it.snap.BgTasks) > 0 {
				running++
			} else if u, q := m.sessionUnreadOrQuestion(it.snap); q {
				asks++
			} else if u {
				unread++
			}
		}
	}
	name := "sessions"
	if root := projectRootForTab(snap.Task.Cwd); root != "" {
		if short := shortenPath(root); short == "~" || short == "/" {
			name = short
		} else {
			name = filepath.Base(short)
		}
	}
	notes, _, _, _ := m.floatingNotesParkedItems(snap.Task.Cwd)

	parts := []string{styleMuted.Render(fmt.Sprintf("≡ %s (%d)", truncateMiddle(name, 16), len(ordered)))}
	if needs > 0 {
		parts = append(parts, styleWarnBadge.Render(fmt.Sprintf("▲%d", needs)))
	}
	if failed > 0 {
		parts = append(parts, styleErrBadge.Render(fmt.Sprintf("✗%d", failed)))
	}
	if asks > 0 {
		parts = append(parts, styleAskBadge.Render(fmt.Sprintf("?%d", asks)))
	}
	if running > 0 {
		parts = append(parts, styleRunBadge.Render(fmt.Sprintf("%s%d", spin, running)))
	}
	if unread > 0 {
		parts = append(parts, styleUnreadBadge.Render(fmt.Sprintf("•%d", unread)))
	}
	if len(notes) > 0 {
		parts = append(parts, styleDim.Render(fmt.Sprintf("❖%d", len(notes))))
	}
	label := " " + strings.Join(parts, " ") + styleDim.Render(" · →") + " "
	labelW := lipgloss.Width(label)
	if labelW+4 > width {
		return styleDivider.Render(strings.Repeat("─", width)), 0, -1
	}
	leftW := width - labelW - 1
	line := styleDivider.Render(strings.Repeat("─", leftW)) + label + styleDivider.Render("─")
	return line, leftW, leftW + labelW - 1
}
