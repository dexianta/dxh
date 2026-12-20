package manager

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestSnapshotIfTimelineChangedOmitsUnchangedTimeline(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("perf-rev", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	mgr.mu.Lock()
	mt := mgr.tasks[task.ID]
	mt.appendTimelineLocked(TimelineItem{Kind: "user", Harness: core.HarnessClaude, Text: "hello", Timestamp: now})
	mt.appendTimelineLocked(TimelineItem{Kind: "assistant", Harness: core.HarnessClaude, Text: "world", Timestamp: now.Add(time.Second)})
	mgr.mu.Unlock()

	full, ok := mgr.Snapshot(task.ID)
	if !ok {
		t.Fatalf("Snapshot missing task")
	}
	if full.TimelineRev == 0 || full.TimelineLen != 2 || len(full.Timeline) != 2 || full.TimelineOmitted {
		t.Fatalf("unexpected initial full snapshot: rev=%d len=%d slice=%d omitted=%v",
			full.TimelineRev, full.TimelineLen, len(full.Timeline), full.TimelineOmitted)
	}
	if !full.LastMessageAt.Equal(now.Add(time.Second)) {
		t.Fatalf("LastMessageAt = %v, want %v", full.LastMessageAt, now.Add(time.Second))
	}

	// Same revision -> timeline copy omitted, metadata intact.
	fast, ok := mgr.SnapshotIfTimelineChanged(task.ID, full.TimelineRev)
	if !ok {
		t.Fatalf("SnapshotIfTimelineChanged missing task")
	}
	if !fast.TimelineOmitted || len(fast.Timeline) != 0 || fast.TimelineLen != 2 || fast.TimelineRev != full.TimelineRev {
		t.Fatalf("expected omitted timeline on matching rev: rev=%d len=%d slice=%d omitted=%v",
			fast.TimelineRev, fast.TimelineLen, len(fast.Timeline), fast.TimelineOmitted)
	}
	if fast.LastUser != "hello" || fast.LastAssistant != "world" {
		t.Fatalf("expected metadata preserved on fast snapshot, got user=%q assistant=%q", fast.LastUser, fast.LastAssistant)
	}

	// Mutation increments revision -> SnapshotIfTimelineChanged returns updated full timeline.
	mgr.mu.Lock()
	mt.appendTimelineLocked(TimelineItem{Kind: "user", Harness: core.HarnessClaude, Text: "second", Timestamp: now.Add(2 * time.Second)})
	mgr.mu.Unlock()

	updated, ok := mgr.SnapshotIfTimelineChanged(task.ID, full.TimelineRev)
	if !ok {
		t.Fatalf("SnapshotIfTimelineChanged after mutation missing task")
	}
	if updated.TimelineOmitted || len(updated.Timeline) != 3 || updated.TimelineRev <= full.TimelineRev {
		t.Fatalf("expected full timeline after rev change: rev=%d oldRev=%d slice=%d omitted=%v",
			updated.TimelineRev, full.TimelineRev, len(updated.Timeline), updated.TimelineOmitted)
	}
}

func TestTrimTimelineWindowBoundsRAMAndReloadsFromSQLite(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("long-convo", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	const totalTurns = 110
	for i := 0; i < totalTurns; i++ {
		ts := base.Add(time.Duration(i*2) * time.Second)
		uEv := core.Event{
			TaskID:    task.ID,
			RunID:     task.ActiveRunID,
			Harness:   core.HarnessClaude,
			Type:      core.EventUserMessage,
			Text:      fmt.Sprintf("turn %d question", i+1),
			Timestamp: ts,
		}
		aEv := core.Event{
			TaskID:    task.ID,
			RunID:     task.ActiveRunID,
			Harness:   core.HarnessClaude,
			Type:      core.EventTextDelta,
			Text:      fmt.Sprintf("turn %d answer", i+1),
			Timestamp: ts.Add(time.Second),
		}
		if _, err := st.AppendEvent(uEv); err != nil {
			t.Fatalf("AppendEvent user %d: %v", i, err)
		}
		if _, err := st.AppendEvent(aEv); err != nil {
			t.Fatalf("AppendEvent assistant %d: %v", i, err)
		}
		mgr.mu.Lock()
		mt := mgr.tasks[task.ID]
		mt.applyHistoricalEvent(uEv)
		mt.applyHistoricalEvent(aEv)
		mt.streamTextIdx = -1
		mgr.mu.Unlock()
	}

	// Refuse to trim while actively running.
	mgr.mu.Lock()
	mgr.tasks[task.ID].task.State = core.StateRunning
	mgr.mu.Unlock()
	if mgr.TrimTimelineWindow(task.ID) {
		t.Fatalf("must not trim timeline while task is running")
	}

	// Idle task exceeding trimTriggerTurns trims cleanly to trimKeepTurns on a user-turn boundary.
	mgr.mu.Lock()
	mgr.tasks[task.ID].task.State = core.StateIdle
	mgr.mu.Unlock()
	if !mgr.TrimTimelineWindow(task.ID) {
		t.Fatalf("expected TrimTimelineWindow to trim 110-turn idle task")
	}

	trimmed, ok := mgr.Snapshot(task.ID)
	if !ok {
		t.Fatalf("Snapshot after trim failed")
	}
	if !trimmed.HasOlderHistory || !mgr.HasOlderHistory(task.ID) {
		t.Fatalf("expected HasOlderHistory=true after trimming")
	}
	if gotTurns := countTimelineUserTurns(trimmed.Timeline); gotTurns != trimKeepTurns {
		t.Fatalf("kept user turns = %d, want %d", gotTurns, trimKeepTurns)
	}
	if trimmed.Timeline[0].Kind != "user" {
		t.Fatalf("expected trimmed timeline to start on a user turn, got %q", trimmed.Timeline[0].Kind)
	}

	// Second trim is a no-op since we are already within the working window.
	if mgr.TrimTimelineWindow(task.ID) {
		t.Fatalf("expected second TrimTimelineWindow to be a no-op")
	}

	// Scrolling back up and calling LoadOlderHistory restores all 110 turns from SQLite.
	added, _, err := mgr.LoadOlderHistory(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("LoadOlderHistory: %v", err)
	}
	if added <= 0 {
		t.Fatalf("expected LoadOlderHistory to restore trimmed items, added=%d", added)
	}
	restored, _ := mgr.Snapshot(task.ID)
	if gotTurns := countTimelineUserTurns(restored.Timeline); gotTurns != totalTurns {
		t.Fatalf("restored turns = %d, want %d", gotTurns, totalTurns)
	}
}
