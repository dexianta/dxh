package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// queuedSendToast says what sending the next queued prompt now does to snap's session.
func queuedSendToast(snap manager.TaskSnapshot) string {
	switch h := snap.Task.ActiveHarness; {
	case !snap.Live || snap.Task.State != core.StateRunning:
		return "Sending queued message…"
	case snap.InterruptingQueue:
		return "Force-restarting agent to send queued message…"
	case h == core.HarnessAgy || h == core.HarnessCodex || h == core.HarnessClaude:
		return "Steering the current turn…"
	}
	return "Interrupting turn to send queued message…"
}

func formatQueuedCancelPreview(text string, atts []core.Attachment) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed == "" {
		switch len(atts) {
		case 0:
			return "empty"
		case 1:
			return "[1 image]"
		default:
			return fmt.Sprintf("[%d images]", len(atts))
		}
	}
	return truncateDisplay(collapsed, 36)
}

func queuedHintText(snap manager.TaskSnapshot, paneWidth int, multi bool) string {
	switch {
	case snap.InterruptingQueue:
		if paneWidth < 96 {
			return "  (Enter force-send · Ctrl+X cancel)"
		}
		if multi {
			return "  (interrupting · Enter force-send #1 · Ctrl+X cancel)"
		}
		return "  (interrupting · Enter again force-sends · Ctrl+X cancel)"
	case snap.QueuePaused:
		if paneWidth < 96 {
			return "  (paused · Enter send · Ctrl+X cancel)"
		}
		if multi {
			return "  (paused after error · Enter send #1 · Ctrl+X cancel)"
		}
		return "  (paused after error · Enter send · Ctrl+X cancel)"
	default:
		if paneWidth >= 104 {
			if multi {
				return "  (Enter send #1 · Ctrl+G sub-agent · Ctrl+X cancel)"
			}
			return "  (Enter send · Ctrl+G sub-agent · Ctrl+X cancel)"
		}
		if multi {
			return "  (Enter send #1 · Ctrl+X cancel)"
		}
		return "  (Enter send · Ctrl+X cancel)"
	}
}

// renderQueuedLines renders pending queued follow-up prompts stacked flush up-left right on top
// of the composer input box — matching the `▸ 📎` image attachment strip. Each queued item gets
// its own row (bounded by maxRows), always keeping #1 (next to send) at the top and #N (next
// Ctrl+X cancel target) at the bottom directly above the input box.
func renderQueuedLines(snap manager.TaskSnapshot, paneWidth, maxRows int) []string {
	n := len(snap.QueuedPrompts)
	if n == 0 || paneWidth <= 0 || maxRows <= 0 {
		return nil
	}

	multi := n > 1
	fullHint := styleDim.Render(queuedHintText(snap, paneWidth, multi))
	shortHint := styleDim.Render("  (Ctrl+X cancel)")

	renderRow := func(idx int, withHint bool) string {
		var lead string
		var bodyStyle lipgloss.Style
		if !multi {
			lead = " " + styleWarnBadge.Render("▸ ⏳") + " "
			bodyStyle = styleText
		} else if idx == 0 {
			lead = " " + styleWarnBadge.Render(fmt.Sprintf("▸ ⏳ #%d", idx+1)) + " "
			bodyStyle = styleText
		} else {
			lead = " " + styleDim.Render("▸") + " " + styleWarnBadge.Render("⏳") + " " + styleDim.Render(fmt.Sprintf("#%d", idx+1)) + " "
			bodyStyle = styleMuted
		}

		oneLine := strings.Join(strings.Fields(snap.QueuedPrompts[idx]), " ")
		leadW := lipgloss.Width(lead)

		if withHint {
			if avail := paneWidth - leadW - lipgloss.Width(fullHint) - 1; avail >= 12 {
				return lead + bodyStyle.Render(truncateDisplay(oneLine, avail)) + fullHint
			}
			if avail := paneWidth - leadW - lipgloss.Width(shortHint) - 1; avail >= 12 {
				return lead + bodyStyle.Render(truncateDisplay(oneLine, avail)) + shortHint
			}
		}

		avail := max(8, paneWidth-leadW-1)
		return lead + bodyStyle.Render(truncateDisplay(oneLine, avail))
	}

	// Ultra-short terminal: show #1 with count indicator.
	if maxRows == 1 {
		if n == 1 {
			return []string{renderRow(0, true)}
		}
		lead := " " + styleWarnBadge.Render(fmt.Sprintf("▸ ⏳ #1/%d", n)) + " "
		oneLine := strings.Join(strings.Fields(snap.QueuedPrompts[0]), " ")
		leadW := lipgloss.Width(lead)
		if avail := paneWidth - leadW - lipgloss.Width(shortHint) - 1; avail >= 12 {
			return []string{lead + styleText.Render(truncateDisplay(oneLine, avail)) + shortHint}
		}
		return []string{lead + styleText.Render(truncateDisplay(oneLine, max(8, paneWidth-leadW-1)))}
	}

	if n <= maxRows {
		lines := make([]string, 0, n)
		for i := 0; i < n; i++ {
			lines = append(lines, renderRow(i, i == n-1))
		}
		return lines
	}

	// Overflow: always show #1 at the top, an ellipsis row, and the tail ending at #N right above the input box.
	if maxRows == 2 {
		return []string{
			renderRow(0, false),
			renderRow(n-1, true),
		}
	}

	tailCount := maxRows - 2
	tailStart := n - tailCount
	omitted := tailStart - 1

	lines := make([]string, 0, maxRows)
	lines = append(lines, renderRow(0, false))
	ellipsisLead := "   "
	ellipsisText := truncateDisplay(fmt.Sprintf("… +%d more queued", omitted), max(8, paneWidth-lipgloss.Width(ellipsisLead)-1))
	lines = append(lines, ellipsisLead+styleDim.Render(ellipsisText))
	for i := tailStart; i < n; i++ {
		lines = append(lines, renderRow(i, i == n-1))
	}
	return lines
}
