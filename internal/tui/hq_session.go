package tui

import (
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

func (m *Model) indexHQSessions(snaps []manager.TaskSnapshot) {
	m.indexHQParents(snaps, nil)
}

func (m *Model) indexHQParents(snaps []manager.TaskSnapshot, parents map[string]manager.SubagentParent) {
	if !m.onRemoteHost() {
		m.hqRoots = hq.Roots(hq.RootKeys(m.mgr), snaps, parents)
	}
}

func (m *Model) hqRootID(taskID string) string {
	if m.onRemoteHost() {
		return ""
	}
	return m.hqRoots[taskID]
}

func (m *Model) openHQ(cwd string) tea.Cmd {
	if m.onRemoteHost() || isPeerCatalogFolder(cwd) {
		m.setErrorToast("Open HQ on a local project")
		return nil
	}
	if cwd == "" {
		cwd = m.scopeDir
	}
	if cwd == "" {
		cwd = "."
	}
	dir, err := filepath.Abs(core.ExpandHome(cwd))
	if err != nil || !m.matchesScopeDir(dir) {
		m.setErrorToast("Choose a folder in this window")
		return nil
	}
	// Resolve worktrees to their project root unless this window is scoped to a
	// narrower subfolder that wouldn't contain the parent root.
	target := hq.ProjectRoot(dir)
	if m.scopeDir == "" || m.matchesScopeDir(target) {
		dir = target
	}
	id, err := hq.Open(m.mgr, dir, m.mgr.InstalledHarnesses)
	if err != nil {
		m.setErrorToast(err.Error())
		return nil
	}
	m.indexHQSessions(m.mgr.SortedSnapshots())
	if m.hqRoots == nil {
		m.hqRoots = map[string]string{}
	}
	m.hqRoots[id] = id
	return m.jumpToHQTask(id)
}

func (m *Model) hqPrompt(s manager.TaskSnapshot, text string) string {
	if s.Task.ID == "" || m.hqRootID(s.Task.ID) != s.Task.ID {
		return text
	}
	// Migrated workers can be running before HQ has a turn of its own.
	s.RunningSubagents = 0
	if s.IsEmpty() {
		return hq.BuildPromptPrefix(m.mgr, hq.ProjectRoot(s.Task.Cwd)) + text
	}
	return text
}

func hqDisplayName(name, cwd string) string { return hq.DisplayName(name, cwd) }

func (m *Model) hqTitle(task core.Task) string {
	if task.ID != "" && m.hqRootID(task.ID) == task.ID {
		return hqDisplayName(task.Name, task.Cwd)
	}
	return task.Name
}
