package hq

import (
	"errors"
	"fmt"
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

// ClearFresh replaces a top-level thread with an empty session and carries its
// unfinished workers forward. It reads the current tree on the host.
func ClearFresh(m FreshSessions, rootID string, _ []manager.TaskSnapshot, previous map[string]time.Time) (_ string, err error) {
	openMu.Lock()
	defer openMu.Unlock()
	releaseReplies := m.HoldHQReplies(rootID)
	defer releaseReplies()
	root, ok := m.Snapshot(rootID)
	if !ok || root.Task.Archived {
		return "", fmt.Errorf("thread %q is unavailable", rootID)
	}
	if root.Task.ParentTaskID != "" {
		return "", fmt.Errorf("clear from the top-level thread")
	}
	if root.HasRunningNativeSubagents() {
		return "", fmt.Errorf("wait for native sub-agents to finish before clearing the session")
	}
	if !root.CanReplaceThread() {
		return "", fmt.Errorf("finish the current turn before clearing the session")
	}
	var captured []manager.TaskSnapshot
	complete := make(map[string]bool)
	parents := make(map[string]string)
	for _, worker := range ChildWorkers(rootID, m.SortedSnapshots(), nil) {
		id := worker.Task.ID
		if snap, ok := m.Snapshot(id); ok && !snap.Task.Archived {
			captured = append(captured, snap)
			complete[id] = CanClear(snap)
			parents[id] = snap.Task.ParentTaskID
		}
	}
	if _, err := saveClear(m, root, captured, previous, true); err != nil {
		return "", err
	}

	var name string
	if root.Task.CustomName {
		name = root.Task.Name
	}
	var forkedFrom *core.ForkedFrom
	if root.Task.ForkedFrom != nil && root.Task.ForkedFrom.SourcePeerID != "" {
		forkedFrom = &core.ForkedFrom{
			SourcePeerID: root.Task.ForkedFrom.SourcePeerID,
			SourcePeer:   root.Task.ForkedFrom.SourcePeer,
		}
	}
	task, err := m.SpawnSession(manager.SpawnRequest{
		Name: name, Cwd: root.Task.Cwd, Harness: root.Task.ActiveHarness,
		Model: root.Task.Model, Effort: root.Task.Effort, PermissionMode: root.Task.PermissionMode,
		ForkedFrom: forkedFrom,
	})
	if err != nil {
		return "", fmt.Errorf("create fresh thread: %w", err)
	}
	var moved []core.Task
	defer func() {
		if err == nil {
			return
		}
		var rollbackErr error
		for _, worker := range moved {
			parent := worker.ParentTaskID
			if _, ok := m.Snapshot(parent); !ok {
				parent = rootID
			}
			rollbackErr = errors.Join(rollbackErr, m.ReparentTask(worker.ID, parent))
		}
		if rollbackErr != nil {
			err = errors.Join(err, rollbackErr)
			return
		}
		err = errors.Join(err, m.SaveSetting(historyPreviousPrefix+task.ID, ""), m.KillTask(task.ID))
	}()
	if err := m.SaveSetting(historyPreviousPrefix+task.ID, rootID); err != nil {
		return "", err
	}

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
			return "", fmt.Errorf("worker %q changed during clear, retry after reviewing its state", id)
		}
	}

	archived, err := m.ArchiveHQRoot(rootID, task.ID, root.TimelineRev)
	if err != nil {
		return "", err
	}
	if !archived {
		return "", fmt.Errorf("thread changed during clear, retry after reviewing its state")
	}
	return task.ID, nil
}
