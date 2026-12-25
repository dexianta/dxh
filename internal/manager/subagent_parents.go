package manager

import "github.com/dexianta/dxh/internal/core"

// SubagentParent is who started a sub-agent: its parent's name, and its top-level
// ancestor's folder.
type SubagentParent struct {
	RootName string
	RootID   string
	Name     string
	RootCwd  string
}

// SubagentParents maps each sub-agent (a task whose parent is still a live task) to its
// parent. A task whose parent is gone is an ordinary session again.
func SubagentParents(snaps []TaskSnapshot) map[string]SubagentParent {
	byID := make(map[string]core.Task, len(snaps))
	for _, s := range snaps {
		byID[s.Task.ID] = s.Task
	}
	out := make(map[string]SubagentParent)
	for _, s := range snaps {
		parent, ok := byID[s.Task.ParentTaskID]
		if s.Task.ParentTaskID == "" || !ok {
			continue
		}
		root := parent
		for hops := 0; hops < len(byID) && root.ParentTaskID != ""; hops++ {
			up, ok := byID[root.ParentTaskID]
			if !ok || up.ID == s.Task.ID {
				break
			}
			root = up
		}
		out[s.Task.ID] = SubagentParent{Name: parent.Name, RootCwd: root.Cwd, RootID: root.ID, RootName: root.Name}
	}
	return out
}
