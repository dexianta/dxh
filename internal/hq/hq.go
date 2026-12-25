// Package hq shares project sessions, worker relationships, and saved history
// across clients.
package hq

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

// Serialize concurrent opens from paired devices sharing this host.
var openMu sync.Mutex

// ProjectRoot maps worktrees and scratch folders to their logical project root
// when that root exists on disk, so a repo and its worktrees share one HQ.
func ProjectRoot(dir string) string {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." {
		return clean
	}
	root := manager.ResolveProjectRootForCwd(clean)
	if root != "" && root != manager.CatalogTabRemoteForks {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			return filepath.Clean(root)
		}
	}
	return clean
}

func Open(m Sessions, dir string, installed func() []core.Harness) (string, error) {
	openMu.Lock()
	defer openMu.Unlock()
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("HQ folder unavailable: %s", dir)
	}
	target := ProjectRoot(dir)
	marked := map[string]bool{}
	for _, key := range RootKeys(m) {
		marked[rootIDFromKey(key)] = true
	}
	snaps := m.SortedSnapshots()
	// Prefer a session anchored at the project root, then one from a worktree.
	var fallbackID string
	for _, s := range snaps {
		if s.Task.Archived || !marked[s.Task.ID] {
			continue
		}
		scwd := filepath.Clean(s.Task.Cwd)
		if scwd == target {
			return s.Task.ID, nil
		}
		if fallbackID == "" && ProjectRoot(scwd) == target {
			fallbackID = s.Task.ID
		}
	}
	if fallbackID != "" {
		return fallbackID, nil
	}
	hs := installed()
	if len(hs) == 0 {
		return "", fmt.Errorf("install agy, codex or claude to use HQ")
	}
	task, err := m.SpawnSession(manager.SpawnRequest{Name: "HQ · " + filepath.Base(target), Harness: hs[0], Cwd: target})
	if err != nil {
		return "", fmt.Errorf("create HQ: %w", err)
	}
	if err = m.SaveSetting(HQRootPrefix+task.ID, "1"); err != nil {
		return "", fmt.Errorf("created a session but could not save HQ: %w", err)
	}
	return task.ID, nil
}

// The normal harness metadata envelope keeps these instructions out of the
// displayed user message. Opening an HQ never starts a paid turn.
const Instructions = core.HQInstructions

type TopicIndexStore interface {
	BuildHQIndex(projectRoot string) string
}

func BuildPromptPrefix(m TopicIndexStore, projectRoot string) string {
	return core.HQPromptPrefix(m.BuildHQIndex(projectRoot))
}

// Translate only the original generated title, leaving session names on disk intact.
func DisplayName(name, cwd string) string {
	if name == "Desk · "+filepath.Base(cwd) {
		return "HQ · " + filepath.Base(cwd)
	}
	return name
}
