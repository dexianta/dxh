package hq

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

type FreshSessions interface {
	Sessions
	TopicStore
	Snapshot(taskID string) (manager.TaskSnapshot, bool)
	KillTask(taskID string) error
	ArchiveHQTask(taskID string, timelineRev uint64, root bool) (bool, error)
	ArchiveHQRoot(taskID, newRootID string, timelineRev uint64) (bool, error)
	HoldHQReplies(rootID string) (release func())
	ReparentTask(taskID, newParentTaskID string) error
}

// ClearFresh saves completed work and replaces the active HQ with an empty session.
// A nil workers slice selects all current workers under the HQ.
func ClearFresh(m FreshSessions, rootID string, workers []manager.TaskSnapshot, previous map[string]time.Time) (newRootID string, err error) {
	openMu.Lock()
	defer openMu.Unlock()
	releaseReplies := m.HoldHQReplies(rootID)
	defer releaseReplies()
	root, ok := m.Snapshot(rootID)
	if !ok || !IsRoot(m, rootID) {
		return "", fmt.Errorf("open HQ first")
	}
	if !root.HQTurnComplete() {
		return "", fmt.Errorf("finish the current HQ turn before clearing the session")
	}
	current := m.SortedSnapshots()
	roots := Roots(RootKeys(m), current, nil)
	// Include workers added since the caller took its snapshot and keep rollover
	// confined to this HQ's tree.
	var captured []manager.TaskSnapshot
	complete := make(map[string]bool)
	parents := make(map[string]string)
	for _, worker := range append(append([]manager.TaskSnapshot(nil), workers...), current...) {
		id := worker.Task.ID
		if _, seen := parents[id]; seen || id == rootID || roots[id] != rootID {
			continue
		}
		if snap, ok := m.Snapshot(id); ok && !snap.Task.Archived {
			captured = append(captured, snap)
			complete[id] = CanClear(snap)
			parents[id] = snap.Task.ParentTaskID
		}
	}
	if _, err := Clear(m, root, captured, previous); err != nil {
		return "", err
	}

	dir := ProjectRoot(root.Task.Cwd)
	base := filepath.Base(dir)
	name := "HQ · " + base
	if root.Task.CustomName || (root.Task.Name != "" && root.Task.Name != name && root.Task.Name != "Desk · "+base) {
		name = root.Task.Name
	}
	task, err := m.SpawnSession(manager.SpawnRequest{
		Name: name, Cwd: root.Task.Cwd, Harness: root.Task.ActiveHarness,
		Model: root.Task.Model, Effort: root.Task.Effort, PermissionMode: root.Task.PermissionMode,
	})
	if err != nil {
		return "", fmt.Errorf("create fresh HQ: %w", err)
	}
	var moved []core.Task
	oldMarker := m.Setting(HQRootPrefix + rootID)
	retired := false
	defer func() {
		if err == nil {
			return
		}
		if retired {
			err = errors.Join(err, m.SaveSetting(HQRootPrefix+rootID, oldMarker),
				m.SaveSetting(core.HQRetiredPrefix+rootID, ""))
		}
		err = errors.Join(err, m.SaveSetting(historyPreviousPrefix+task.ID, ""))
		var rollbackErr error
		for _, worker := range moved {
			parent := worker.ParentTaskID
			if _, ok := m.Snapshot(parent); !ok {
				parent = rootID
			}
			rollbackErr = errors.Join(rollbackErr, m.ReparentTask(worker.ID, parent))
		}
		if rollbackErr != nil {
			err = errors.Join(err, rollbackErr, m.SaveSetting(HQRootPrefix+task.ID, "1"))
			return
		}
		err = errors.Join(err, m.SaveSetting(HQRootPrefix+task.ID, ""),
			m.SaveSetting(core.HQNeedsPromptPrefix+task.ID, ""), m.KillTask(task.ID))
	}()

	// Move surviving branches before archiving their completed parents.
	for _, worker := range captured {
		t := worker.Task
		if !complete[t.ID] && (t.ParentTaskID == rootID || complete[t.ParentTaskID]) {
			if err := m.ReparentTask(t.ID, task.ID); err != nil {
				return "", err
			}
			moved = append(moved, t)
		}
	}
	// Archive completed branches from the leaves up.
	depth := func(id string) int {
		level := 0
		for id != "" && id != rootID && level < len(parents) {
			id = parents[id]
			level++
		}
		return level
	}
	sort.SliceStable(captured, func(i, j int) bool {
		return depth(captured[i].Task.ID) > depth(captured[j].Task.ID)
	})
	for _, worker := range captured {
		id := worker.Task.ID
		if !complete[id] {
			continue
		}
		archived, err := m.ArchiveHQTask(id, worker.TimelineRev, false)
		if err != nil {
			return "", err
		}
		if !archived {
			return "", fmt.Errorf("worker %q changed during HQ clear, retry after reviewing its state", id)
		}
	}

	if err := m.SaveSetting(historyPreviousPrefix+task.ID, rootID); err != nil {
		return "", err
	}
	if err := saveMarkers(m, marker{core.HQNeedsPromptPrefix + task.ID, "1"}, marker{HQRootPrefix + task.ID, "1"}); err != nil {
		return "", err
	}
	// Retire an original marker without writing to the legacy key namespace.
	if err := m.SaveSetting(core.HQRetiredPrefix+rootID, "1"); err != nil {
		return "", err
	}
	retired = true
	if err := m.SaveSetting(HQRootPrefix+rootID, ""); err != nil {
		return "", err
	}
	archived, err := m.ArchiveHQRoot(rootID, task.ID, root.TimelineRev)
	if err != nil {
		return "", err
	}
	if !archived {
		return "", fmt.Errorf("HQ changed during clear, retry after reviewing its state")
	}
	return task.ID, nil
}
