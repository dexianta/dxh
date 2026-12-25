package tui

import (
	"path/filepath"
	"strings"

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
		m.setErrorToast("Open Topics & sub-agents on a local project")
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
		m.setErrorToast(hqErrorMessage(err))
		return nil
	}
	m.indexHQSessions(m.mgr.SortedSnapshots())
	if m.hqRoots == nil {
		m.hqRoots = map[string]string{}
	}
	m.hqRoots[id] = id
	return m.jumpToHQTask(id)
}

func (m *Model) promoteHQ(taskID string) bool {
	if err := m.mgr.PromoteToHQ(taskID); err != nil {
		m.setErrorToast(hqErrorMessage(err))
		return false
	}
	m.indexHQSessions(m.mgr.SortedSnapshots())
	return true
}

func (m *Model) openHQFromCatalog(flat []catalogEntry) tea.Cmd {
	if m.browsingPeerHost() || isPeerCatalogFolder(m.catalogFolder) {
		m.setToast("Choose This host to open a local main thread")
		return nil
	}
	if m.catalogCursor >= 0 && m.catalogCursor < len(flat) {
		sel := flat[m.catalogCursor]
		if sel.RemoteTaskID != "" {
			m.setToast("Select a local session to open Topics & sub-agents")
			return nil
		}
		if root := m.hqRootID(sel.TaskID); root != "" {
			return m.jumpToHQTask(root)
		}
		if sel.TaskID != "" {
			if !m.promoteHQ(sel.TaskID) {
				return nil
			}
			cmd := m.jumpToHQTask(sel.TaskID)
			m.setToast("Topics & sub-agents enabled")
			return cmd
		}
		if !sel.isToggleRow() && sel.Cwd != "" {
			return m.openHQ(sel.Cwd)
		}
	}
	if !isVirtualFolderTab(m.catalogFolder) {
		return m.openHQ(m.catalogFolder)
	}
	return m.openHQ("")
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

func hqDisplayName(name, cwd string) string {
	name = hq.DisplayName(name, cwd)
	if base := filepath.Base(cwd); name == "HQ · "+base {
		return "Main · " + base
	}
	return name
}

// The shared backend still uses HQ in its errors. Translate the diagnostic
// phrases here so the terminal uses the same labels throughout.
var hqErrorLabels = strings.NewReplacer(
	"already an agent under an HQ", "already a sub-agent under a main thread",
	"open HQ first", "open Main first",
	"install agy, codex or claude to use HQ", "install agy, codex or claude to use Topics & sub-agents",
	"HQ folder", "Project folder",
	"current HQ turn", "current turn",
	"fresh HQ", "fresh thread",
	"create HQ", "create main thread",
	"replacement HQ", "replacement main thread",
	" during HQ clear", " during clear",
	"HQ changed", "Main thread changed",
	"HQ ledger", "topic ledger",
	"HQ history", "topic history",
	"HQ topic", "topic",
	"HQ entry", "topic entry",
	"save HQ", "save Topics & sub-agents",
)

func hqErrorMessage(err error) string {
	return hqErrorLabels.Replace(err.Error())
}

func (m *Model) hqTitle(task core.Task) string {
	if task.ID != "" && m.hqRootID(task.ID) == task.ID {
		return hqDisplayName(task.Name, task.Cwd)
	}
	return task.Name
}
