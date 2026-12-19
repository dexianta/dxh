package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/manager"
)

// sessionsBoxExpandMinWidth is the narrowest Chat width at which the floating notes box is
// drawn expanded. Below it the timeline's prose column (up to ~100 cols) would run under the
// box, so the box collapses to a one-line badge in the top divider and only expands while
// focused (→ on an empty composer, or a click on the badge).
const sessionsBoxExpandMinWidth = 140

func (m *Model) sessionsBoxCollapsed() bool {
	return m.sidebarActive() && m.width < sessionsBoxExpandMinWidth && !m.sidebarFocused
}

// renderSessionsBadgeDivider returns the Chat top divider with a right-aligned Parked & Notes
// badge embedded in it (e.g. "──── ✎ Notes (5) · → ─"), plus the badge's x-range for clicks.
func (m *Model) renderSessionsBadgeDivider(snap manager.TaskSnapshot, width int, _ string) (string, int, int) {
	notes, _, parkCount, noteCount := m.floatingNotesParkedItems(snap.Task.Cwd)
	leadGlyph, baseTitle := floatingNotesHeaderMeta(parkCount, noteCount)
	title := baseTitle
	if len(notes) > 0 {
		title = fmt.Sprintf("%s (%d)", baseTitle, len(notes))
	}
	label := " " + leadGlyph + " " + styleMuted.Render(title) + styleDim.Render(" · →") + " "
	labelW := lipgloss.Width(label)
	if labelW+4 > width {
		return styleDivider.Render(strings.Repeat("─", width)), 0, -1
	}
	leftW := width - labelW - 1
	line := styleDivider.Render(strings.Repeat("─", leftW)) + label + styleDivider.Render("─")
	return line, leftW, leftW + labelW - 1
}
