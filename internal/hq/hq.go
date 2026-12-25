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

// Serialize HQ lifecycle changes from devices sharing this host.
var openMu sync.Mutex

// ProjectRoot maps worktrees and scratch folders to their logical project root
// when that root exists on disk, so a repo and its worktrees share project memory.
func ProjectRoot(dir string) string {
	return manager.HQProjectRoot(dir)
}

func Promote(m PromoteSessions, taskID string) error {
	openMu.Lock()
	defer openMu.Unlock()
	snap, ok := m.Snapshot(taskID)
	if !ok || snap.Task.Archived {
		return fmt.Errorf("session %q is unavailable", taskID)
	}
	roots := Roots(RootKeys(m), m.SortedSnapshots(), nil)
	switch roots[taskID] {
	case taskID:
		return nil
	case "":
	default:
		return errors.New("this session is already an agent under an HQ; promote a top-level session instead")
	}

	hasHistory := snap.HasOlderHistory || snap.LastUser != "" || snap.LastAssistant != ""
	for _, item := range snap.Timeline {
		if item.Kind == "user" || item.Kind == "assistant" {
			hasHistory = true
			break
		}
	}
	var promotedAt string
	if hasHistory {
		at := snap.LastMessageAt
		if at.IsZero() {
			at = time.Now()
		}
		promotedAt = at.UTC().Format(time.RFC3339Nano)
	}
	return saveMarkers(m,
		marker{core.HQPromotedAtPrefix + taskID, promotedAt},
		marker{core.HQNeedsPromptPrefix + taskID, "1"},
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
	if err := saveMarkers(m, marker{core.HQNeedsPromptPrefix + task.ID, "1"}, marker{HQRootPrefix + task.ID, "1"}); err != nil {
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
