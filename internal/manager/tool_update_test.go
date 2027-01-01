package manager

import (
	"strconv"
	"strings"
	"testing"
	"time"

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

func TestAnswerRollbackPreservesLaterToolIndexes(t *testing.T) {
	mt := &managedTask{}
	mt.resetTimelineLocked()
	at := time.Now()
	mt.appendTimelineLocked(TimelineItem{Kind: "user", Text: "answer", Timestamp: at})
	for _, id := range []string{"a", "b"} {
		mt.upsertTool(core.Event{ToolID: id})
	}
	mt.dropTimelineUser("answer", at)
	mt.upsertTool(core.Event{ToolID: "a", ToolState: core.ToolCompleted})
	if len(mt.timeline) != 2 || mt.timeline[0].Tool.Status != core.ToolCompleted || mt.timeline[1].Tool.Status != core.ToolRunning {
		t.Fatal("late update landed on the wrong tool")
	}
}

func BenchmarkFlatCatalog(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			m := &Manager{tasks: make(map[string]*managedTask, n)}
			for i := range n {
				id := strconv.Itoa(i)
				m.tasks[id] = &managedTask{task: core.Task{ID: id}}
			}
			for b.Loop() {
				m.SortedSnapshots()
			}
		})
	}
}
