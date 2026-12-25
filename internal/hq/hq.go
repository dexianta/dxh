// Package hq shares project sessions, worker relationships, and saved history
// across clients.
package hq

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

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

type PromoteSessions interface {
	Sessions
	Snapshot(taskID string) (manager.TaskSnapshot, bool)
}

func RootKeys(m Store) []string {
	var keys []string
	retired := make(map[string]bool)
	for _, key := range m.SettingKeysWithPrefix(core.HQRetiredPrefix) {
		retired[strings.TrimPrefix(key, core.HQRetiredPrefix)] = true
	}
	seen := make(map[string]bool)
	for _, prefix := range []string{HQRootPrefix, RootPrefix} {
		for _, key := range m.SettingKeysWithPrefix(prefix) {
			id := rootIDFromKey(key)
			if id != "" && !seen[key] && !retired[id] {
				keys = append(keys, key)
				seen[key] = true
			}
		}
	}
	return keys
}

func IsRoot(m Store, taskID string) bool {
	return taskID != "" && m.Setting(core.HQRetiredPrefix+taskID) == "" &&
		(m.Setting(HQRootPrefix+taskID) != "" || m.Setting(RootPrefix+taskID) != "")
}

func rootIDFromKey(key string) string {
	for _, prefix := range []string{HQRootPrefix, RootPrefix} {
		if id, ok := strings.CutPrefix(key, prefix); ok {
			return id
		}
	}
	return ""
}

func Roots(keys []string, snaps []manager.TaskSnapshot, parents map[string]manager.SubagentParent) map[string]string {
	if len(keys) == 0 {
		return nil
	}
	marked := make(map[string]bool, len(keys))
	for _, key := range keys {
		marked[rootIDFromKey(key)] = true
	}
	roots := make(map[string]string)
	for _, s := range snaps {
		if !s.Task.Archived && marked[s.Task.ID] {
			roots[s.Task.ID] = s.Task.ID
		}
	}
	if parents == nil {
		parents = manager.SubagentParents(snaps)
	}
	for id, p := range parents {
		if roots[p.RootID] == p.RootID && p.RootID != "" {
			roots[id] = p.RootID
		}
	}
	return roots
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

// Promote records the legacy UI designation for a top-level session.
// Deprecated: removed in Stage 2/3.
func Promote(m PromoteSessions, taskID string) error {
	openMu.Lock()
	defer openMu.Unlock()
	snap, ok := m.Snapshot(taskID)
	if !ok || snap.Task.Archived {
		return fmt.Errorf("session %q is unavailable", taskID)
	}
	if snap.Task.ParentTaskID != "" {
		return errors.New("this session is already an agent under an HQ; promote a top-level session instead")
	}
	if IsRoot(m, taskID) {
		return nil
	}
	return saveMarkers(m,
		marker{core.HQRetiredPrefix + taskID, ""},
		marker{HQRootPrefix + taskID, "1"},
	)
}

// ProjectHQs returns a project's active HQ threads, most recently active first.
func ProjectHQs(m Sessions, dir string) []manager.TaskSnapshot {
	target := ProjectRoot(dir)
	marked := make(map[string]bool)
	for _, key := range RootKeys(m) {
		marked[rootIDFromKey(key)] = true
	}
	var threads []manager.TaskSnapshot
	for _, s := range m.SortedSnapshots() {
		if !s.Task.Archived && marked[s.Task.ID] && ProjectRoot(s.Task.Cwd) == target {
			threads = append(threads, s)
		}
	}
	lastActive := func(s manager.TaskSnapshot) time.Time {
		if s.LastMessageAt.IsZero() {
			return s.Task.UpdatedAt
		}
		return s.LastMessageAt
	}
	sort.SliceStable(threads, func(i, j int) bool {
		return lastActive(threads[i]).After(lastActive(threads[j]))
	})
	return threads
}

func Open(m Sessions, dir string, installed func() []core.Harness) (string, error) {
	openMu.Lock()
	defer openMu.Unlock()
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("HQ folder unavailable: %s", dir)
	}
	target := ProjectRoot(dir)
	threads := ProjectHQs(m, target)
	// Prefer a session anchored at the project root, then one from a worktree.
	for _, s := range threads {
		if filepath.Clean(s.Task.Cwd) == target {
			return s.Task.ID, nil
		}
	}
	if len(threads) > 0 {
		return threads[0].Task.ID, nil
	}
	return create(m, target, "", installed)
}

// Create opens a new HQ thread in dir even when its project already has an HQ.
// Deprecated: removed in Stage 2/3.
func Create(m Sessions, dir, name string, installed func() []core.Harness) (string, error) {
	openMu.Lock()
	defer openMu.Unlock()
	return create(m, dir, name, installed)
}

func create(m Sessions, dir, name string, installed func() []core.Harness) (string, error) {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("HQ folder unavailable: %s", dir)
	}
	hs := installed()
	if len(hs) == 0 {
		return "", fmt.Errorf("install agy, codex or claude to use HQ")
	}
	if strings.TrimSpace(name) == "" {
		name = "HQ · " + filepath.Base(ProjectRoot(dir))
	}
	task, err := m.SpawnSession(manager.SpawnRequest{Name: name, Harness: hs[0], Cwd: dir})
	if err != nil {
		return "", fmt.Errorf("create HQ: %w", err)
	}
	if err := m.SaveSetting(HQRootPrefix+task.ID, "1"); err != nil {
		return "", fmt.Errorf("created a session but could not save HQ: %w", err)
	}
	return task.ID, nil
}

type marker struct{ key, value string }

func saveMarkers(m Store, markers ...marker) error {
	var undo []marker
	for _, change := range markers {
		old := m.Setting(change.key)
		if old == change.value {
			continue
		}
		if err := m.SaveSetting(change.key, change.value); err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				err = errors.Join(err, m.SaveSetting(undo[i].key, undo[i].value))
			}
			return err
		}
		undo = append(undo, marker{change.key, old})
	}
	return nil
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

// Translate only the original generated title, leaving session names on disk intact.
func DisplayName(name, cwd string) string {
	if name == "Desk · "+filepath.Base(cwd) {
		return "HQ · " + filepath.Base(cwd)
	}
	return name
}
