// Package hq shares project sessions, worker relationships, and saved history
// across clients.
package hq

import (
	"sync"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

const (
	HQRootPrefix = core.HQRootPrefix
	RootPrefix   = core.LegacyHQRootPrefix // Read compatibility for existing roots.
)

type Store interface {
	Setting(string) string
	SettingKeysWithPrefix(string) []string
	SaveSetting(string, string) error
}

type Sessions interface {
	Store
	SortedSnapshots() []manager.TaskSnapshot
	SpawnSession(manager.SpawnRequest) (core.Task, error)
}

func IsRoot(m Store, taskID string) bool {
	return taskID != "" && m.Setting(core.HQRetiredPrefix+taskID) == "" &&
		(m.Setting(HQRootPrefix+taskID) != "" || m.Setting(RootPrefix+taskID) != "")
}

// ThreadRoot resolves the top-level ancestor of a task in the current thread tree.
func ThreadRoot(taskID string, snaps []manager.TaskSnapshot, parents map[string]manager.SubagentParent) string {
	if parents == nil {
		parents = manager.SubagentParents(snaps)
	}
	if root := parents[taskID].RootID; root != "" {
		return root
	}
	return taskID
}

// ChildWorkers returns the active descendants, including workers below nested parents.
func ChildWorkers(rootID string, snaps []manager.TaskSnapshot, parents map[string]manager.SubagentParent) []manager.TaskSnapshot {
	if rootID == "" {
		return nil
	}
	if parents == nil {
		parents = manager.SubagentParents(snaps)
	}
	threadID := ThreadRoot(rootID, snaps, parents)
	var byID map[string]string
	if threadID != rootID {
		byID = make(map[string]string, len(snaps))
		for _, s := range snaps {
			byID[s.Task.ID] = s.Task.ParentTaskID
		}
	}
	var workers []manager.TaskSnapshot
	for _, s := range snaps {
		if s.Task.Archived || s.Task.ID == rootID || parents[s.Task.ID].RootID != threadID {
			continue
		}
		if threadID != rootID {
			ancestor := s.Task.ParentTaskID
			for hops := 0; ancestor != "" && ancestor != rootID && hops < len(byID); hops++ {
				ancestor = byID[ancestor]
			}
			if ancestor != rootID {
				continue
			}
		}
		workers = append(workers, s)
	}
	return workers
}

// Serialize thread lifecycle changes from devices sharing this host.
var openMu sync.Mutex

// ProjectRoot maps worktrees and scratch folders to their logical project root
// when that root exists on disk, so a repo and its worktrees share project memory.
func ProjectRoot(dir string) string {
	return manager.HQProjectRoot(dir)
}

// The normal harness metadata envelope keeps these instructions out of the
// displayed user message. Opening an HQ never starts a paid turn.
const Instructions = core.TopicsInstructions

type TopicIndexStore interface {
	BuildHQIndex(projectRoot string) string
}

func BuildPromptPrefix(m TopicIndexStore, projectRoot string) string {
	return core.TopicsPromptPrefix(m.BuildHQIndex(projectRoot))
}
