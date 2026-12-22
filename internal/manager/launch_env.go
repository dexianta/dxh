package manager

// A dxh server starts harnesses for windows in other processes, each with its own environment
// (PATH, API keys, proxies). A harness runs with the environment of the window that last drove
// its session, as it did when each window ran its own harnesses (docs/server.md §8.5).

// maxLaunchEnvHops bounds the walk up parents and fork sources for an inherited environment.
const maxLaunchEnvHops = 16

// SetLaunchEnv records env as the environment taskID's next harness launches start from. It is
// kept in memory only, and an empty env changes nothing. The slice is shared, never modified.
func (m *Manager) SetLaunchEnv(taskID string, env []string) {
	if len(env) == 0 {
		return
	}
	m.mu.Lock()
	if mt, ok := m.tasks[taskID]; ok {
		mt.launchEnv = env
	}
	m.mu.Unlock()
}

// launchEnvLocked is the environment a launch of taskID starts from: its own, else the nearest
// parent's or local fork source's, so a sub-agent a session spawns runs like the session. nil
// means dxh's own environment.
func (m *Manager) launchEnvLocked(taskID string) []string {
	id := taskID
	for hop := 0; id != "" && hop < maxLaunchEnvHops; hop++ {
		mt, ok := m.tasks[id]
		if !ok {
			return nil
		}
		if mt.launchEnv != nil {
			return mt.launchEnv
		}
		id = mt.task.ParentTaskID
		if id == "" && mt.task.ForkedFrom != nil && mt.task.ForkedFrom.SourcePeerID == "" {
			id = mt.task.ForkedFrom.SourceTaskID
		}
	}
	return nil
}
