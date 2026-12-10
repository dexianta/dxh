package tui

import (
	"fmt"
	"strings"
	"testing"
)

// TestToastDoesNotMoveTheConversation: a toast rides on the rule above the composer instead
// of taking a row, so the conversation stays exactly where it was.
func TestToastDoesNotMoveTheConversation(t *testing.T) {
	var reply []string
	for i := range 40 {
		reply = append(reply, fmt.Sprintf("Line %d of the answer.", i))
	}
	m := selectChatModel(t, 120, 30, "status?", strings.Join(reply, "\n\n"))
	m.pixelArtOff = true
	before := strings.Split(m.viewChat(), "\n")
	rule := m.chatComposerTopY

	m.setToast("Copied 3 lines")
	after := strings.Split(m.viewChat(), "\n")
	if len(after) != len(before) || m.chatComposerTopY != rule {
		t.Fatalf("the toast changed the layout: %d→%d lines, rule row %d→%d", len(before), len(after), rule, m.chatComposerTopY)
	}
	for y := 2; y < rule; y++ {
		if stripANSI(after[y]) != stripANSI(before[y]) {
			t.Fatalf("row %d moved:\nbefore %q\nafter  %q", y, stripANSI(before[y]), stripANSI(after[y]))
		}
	}
	if got := stripANSI(after[rule]); !strings.Contains(got, "Copied 3 lines") || !strings.HasPrefix(got, "── ") {
		t.Fatalf("the toast should sit on the composer's rule, got %q", got)
	}

	// Scrolled up, the rule keeps saying where you are beside the toast.
	m.scrollFromBottom = 5
	scrolled := strings.Split(m.viewChat(), "\n")
	if got := stripANSI(scrolled[m.chatComposerTopY]); !strings.Contains(got, "Copied 3 lines") || !strings.Contains(got, "lines above") {
		t.Fatalf("expected the toast and the scroll position on the rule, got %q", got)
	}
	for _, ln := range scrolled {
		if w := len([]rune(stripANSI(ln))); w > m.width {
			t.Fatalf("a line is %d wide: %q", w, stripANSI(ln))
		}
	}
}
