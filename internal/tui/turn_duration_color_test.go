package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// TestFinishedTurnDurationIsAmber: a finished turn's duration in the gutter is drawn in the
// theme's amber (yellow on a dark background), both at the turn's end and when that end is
// scrolled out of view and the duration slides up to the last visible row.
func TestFinishedTurnDurationIsAmber(t *testing.T) {
	profile, dark := lipgloss.ColorProfile(), lipgloss.HasDarkBackground()
	lipgloss.SetColorProfile(termenv.TrueColor)
	lipgloss.SetHasDarkBackground(true)
	t.Cleanup(func() {
		lipgloss.SetColorProfile(profile)
		lipgloss.SetHasDarkBackground(dark)
	})
	rebuildStyles()
	t.Cleanup(rebuildStyles)
	amber := strings.TrimSuffix(lipgloss.NewStyle().Foreground(colorAmber).Render("x"), "x\x1b[0m")
	if !strings.Contains(amber, "38;2;") {
		t.Fatalf("expected a true-colour amber, got %q", amber)
	}

	now := time.Date(2026, 12, 10, 16, 24, 0, 0, time.Local)
	var items []manager.TimelineItem
	items = append(items, manager.TimelineItem{Kind: "user", Text: "what's the status?", Timestamp: now.Add(-40 * time.Second)})
	for i := range 30 {
		items = append(items, manager.TimelineItem{Kind: "assistant", Harness: core.HarnessClaude, Text: fmt.Sprintf("Line %d of the answer.", i), Timestamp: now.Add(-33 * time.Second)})
	}
	snap := manager.TaskSnapshot{
		Task:     core.Task{ID: "t-dur", Name: "status", Cwd: "/work", ActiveHarness: core.HarnessClaude, State: core.StateIdle},
		Timeline: items,
	}
	m := &Model{}
	prose := m.renderTimelineCached(snap, 180, "", now)

	gutterW := timelineLeftGutter(180)
	// durationLine is the line whose gutter holds the duration; inAmber says whether the
	// duration is drawn in amber, i.e. amber is the last colour set before it.
	durationLine := func(lines []string) string {
		for _, ln := range lines {
			if plain := stripANSI(ln); len(plain) >= gutterW && strings.TrimSpace(plain[:gutterW]) == "7s" {
				return ln
			}
		}
		return ""
	}
	inAmber := func(ln string) bool {
		pre := ln[:strings.Index(ln, "7s")]
		i := strings.LastIndex(pre, "\x1b[")
		return i >= 0 && strings.HasPrefix(pre[i:], amber)
	}
	end := durationLine(applyTurnGutter(prose, m.tlCache.spans, 0, 180, false))
	if !strings.Contains(stripANSI(end), "7s  ╰─") || !inAmber(end) {
		t.Fatalf("the turn's end should show 7s in amber, got %q", end)
	}
	// A turn closed by the next prompt draws its end on a different path.
	next := snap
	next.Timeline = append(append([]manager.TimelineItem(nil), items...), manager.TimelineItem{Kind: "user", Text: "and now?", Timestamp: now.Add(-5 * time.Second)})
	next.Task.ID = "t-dur-next"
	m2 := &Model{}
	followed := durationLine(applyTurnGutter(m2.renderTimelineCached(next, 180, "", now), m2.tlCache.spans, 0, 180, false))
	if !strings.Contains(stripANSI(followed), "7s  ╰─") || !inAmber(followed) {
		t.Fatalf("a turn followed by another should show 7s in amber, got %q", followed)
	}

	// The turn's end is below the view: the duration slides up into the last visible row.
	clipped := durationLine(applyTurnGutter(prose[:12], m.tlCache.spans, 0, 180, false))
	if clipped == "" || strings.Contains(stripANSI(clipped), "╰─") || !inAmber(clipped) {
		t.Fatalf("the clipped turn's duration should be amber, got %q", clipped)
	}
}
