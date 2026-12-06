package manager

import (
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

// Partial tool updates (empty name / state) keep the tool's known values, and the activity
// line keeps naming the tool.
func TestPartialToolUpdateKeepsNameAndStatus(t *testing.T) {
	r := newPendingRig(t, core.PermAsk)
	tool := func(s TaskSnapshot) *ToolEntry {
		for _, it := range s.Timeline {
			if it.Tool != nil && it.Tool.ID == "t1" {
				return it.Tool
			}
		}
		return nil
	}
	r.emit(t, core.Event{Type: core.EventToolActivity, ToolID: "t1", ToolName: "execute", ToolInfo: "ls -la", ToolState: core.ToolRunning},
		func(s TaskSnapshot) bool { return tool(s) != nil })
	r.emit(t, core.Event{Type: core.EventToolActivity, ToolID: "t1", ToolState: core.ToolCompleted},
		func(s TaskSnapshot) bool { return tool(s).Status == core.ToolCompleted })
	snap := r.emit(t, core.Event{Type: core.EventToolActivity, ToolID: "t1", ToolInfo: "ls -la build"},
		func(s TaskSnapshot) bool { return tool(s).Info == "ls -la build" })
	got := tool(snap)
	if got.Name != "execute" || got.Status != core.ToolCompleted {
		t.Fatalf("partial updates clobbered the tool: %+v", got)
	}
	if !strings.Contains(snap.LastActivity, "execute: ls -la build") {
		t.Fatalf("activity line lost the tool name: %q", snap.LastActivity)
	}
}
