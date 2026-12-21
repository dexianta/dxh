package manager

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

func TestBuildHandoffTextPreservesTurnsAcrossToolBursts(t *testing.T) {
	cwd := "/Users/dexian/code/dxh"
	var timeline []TimelineItem

	// 12 user/assistant turns; the latest turn has 20 tool calls (which previously evicted all earlier turns).
	for i := 1; i <= 12; i++ {
		timeline = append(timeline, TimelineItem{
			Kind:    "user",
			Harness: core.HarnessAgy,
			Text:    fmt.Sprintf("Turn %d goal: refactor module %d cleanly", i, i),
		})
		if i == 12 {
			for j := 0; j < 15; j++ {
				timeline = append(timeline, TimelineItem{
					Kind:    "tool",
					Harness: core.HarnessAgy,
					Tool:    &ToolEntry{Name: "read_file", Info: fmt.Sprintf("%s/internal/pkg/file%d.go", cwd, j), Status: core.ToolCompleted},
				})
			}
			timeline = append(timeline,
				TimelineItem{Kind: "tool", Harness: core.HarnessAgy, Tool: &ToolEntry{Name: "edit_file", Info: cwd + "/internal/manager/handoff.go", Status: core.ToolCompleted}},
				TimelineItem{Kind: "tool", Harness: core.HarnessAgy, Tool: &ToolEntry{Name: "run_command", Info: "go test -race ./internal/manager", Status: core.ToolCompleted}},
				TimelineItem{Kind: "tool", Harness: core.HarnessAgy, Tool: &ToolEntry{Name: "run_command", Info: "go vet ./bad", Status: core.ToolFailed}},
			)
			timeline = append(timeline, TimelineItem{
				Kind:    "side",
				Harness: core.HarnessClaude,
				Side: &core.SideSubagentUpdate{
					ChildTaskID: "c1",
					Harness:     core.HarnessClaude,
					Status:      "done",
					Prompt:      "check edge cases",
					Result:      "all edge cases covered",
				},
			})
		}
		timeline = append(timeline, TimelineItem{
			Kind:    "assistant",
			Harness: core.HarnessAgy,
			Text:    fmt.Sprintf("Turn %d completed successfully.\nDetails for module %d.", i, i),
		})
	}

	got := buildHandoffTextWithMeta("handoff-upgrade", core.HarnessAgy, cwd, timeline, handoffMeta{
		steps: []core.StepItem{
			{Title: "Audit old handoff", Status: "done"},
			{Title: "Ship turn-aware handoff", Status: "in_progress"},
		},
		transcriptPath: "/tmp/transcript-agy.jsonl",
	})

	for _, want := range []string{
		`Handoff context from previous agy session for task "handoff-upgrade"`,
		"## Current steps",
		"- [done] Audit old handoff",
		"- [in_progress] Ship turn-aware handoff",
		"## Initial goal",
		"Turn 1 goal: refactor module 1 cleanly",
		"4 earlier turns omitted",
		"Turn 5 goal: refactor module 5 cleanly",
		"Turn 12 goal: refactor module 12 cleanly",
		"Turn 12 completed successfully.\nDetails for module 12.",
		"Tools (18):",
		"edited internal/manager/handoff.go",
		"ran go test -race ./internal/manager",
		"failed run_command go vet ./bad",
		"read 15 file(s)",
		"Side sub-agent (claude · done): check edge cases → all edge cases covered",
		"## Earlier transcript",
		"/tmp/transcript-agy.jsonl",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected handoff to contain %q, got:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Turn 3 goal:") {
		t.Fatalf("expected turn 3 to be omitted outside the 8-turn window, got:\n%s", got)
	}
}

func TestTruncateHandoffTextKeepsHeadAndTail(t *testing.T) {
	long := "START_PLAN: " + strings.Repeat("middle details ", 300) + " FINAL_CONCLUSION: tests passed!"
	got := truncateHandoffText(long, 300)
	if !strings.Contains(got, "START_PLAN:") || !strings.Contains(got, "FINAL_CONCLUSION: tests passed!") || !strings.Contains(got, "... [truncated] ...") {
		t.Fatalf("expected head + truncation marker + tail, got:\n%s", got)
	}
	if len([]rune(got)) > 320 {
		t.Fatalf("expected bounded rune length, got %d", len([]rune(got)))
	}
}
