package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

func agentMsgSnap(text string) manager.TaskSnapshot {
	now := time.Now()
	return manager.TaskSnapshot{
		Task: core.Task{ID: "t1", Name: "audit", ActiveHarness: core.HarnessClaude, State: core.StateIdle},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Harness: core.HarnessClaude, Text: text, Timestamp: now},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: "On it.", Timestamp: now},
		},
	}
}

// A message from another session is a card: "✉ sender" instead of "You", the body as
// markdown (no "[Message from …]" envelope), and long bodies folded until Ctrl+E.
func TestAgentMessageRendersAsCard(t *testing.T) {
	var body strings.Builder
	body.WriteString("Second-pass audit against the supplied facts.\n\n## Promoted / new P0s\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&body, "- finding %d\n", i)
	}
	msg := core.FormatAgentMessage("rssb pipeline", body.String())

	folded := stripANSI(strings.Join(renderTimeline(agentMsgSnap(msg), 120, false, false, ""), "\n"))
	if !strings.Contains(folded, "✉ rssb pipeline") || strings.Contains(folded, "[Message from") {
		t.Fatalf("expected a ✉ sender header and no raw envelope:\n%s", folded)
	}
	if strings.Contains(folded, "You\n") || strings.Contains(folded, "─ You") {
		t.Fatalf("an agent message must not be labelled You:\n%s", folded)
	}
	if !strings.Contains(folded, "Promoted / new P0s") || strings.Contains(folded, "## Promoted") {
		t.Fatalf("the body should be rendered as markdown:\n%s", folded)
	}
	if !strings.Contains(folded, "more lines · Ctrl+E to expand") || strings.Contains(folded, "finding 29") {
		t.Fatalf("a long message should be folded:\n%s", folded)
	}
	expanded := stripANSI(strings.Join(renderTimeline(agentMsgSnap(msg), 120, false, true, ""), "\n"))
	if !strings.Contains(expanded, "finding 29") || strings.Contains(expanded, "Ctrl+E to expand") {
		t.Fatalf("Ctrl+E (expand) should show the whole message:\n%s", expanded)
	}

	// An older nested sender label is cleaned.
	nested := "[Message from [Message from rssb pipeline]: You are performing an audit]: hi"
	out := stripANSI(strings.Join(renderTimeline(agentMsgSnap(nested), 120, false, false, ""), "\n"))
	if !strings.Contains(out, "✉ You are performing an audit") || strings.Contains(out, "[Message from") {
		t.Fatalf("nested sender label should be cleaned:\n%s", out)
	}

	// Ordinary prompts are unchanged.
	plain := stripANSI(strings.Join(renderTimeline(agentMsgSnap("fix the bug"), 120, false, false, ""), "\n"))
	if !strings.Contains(plain, "You") || strings.Contains(plain, "✉") {
		t.Fatalf("a normal prompt should still be You:\n%s", plain)
	}
}
