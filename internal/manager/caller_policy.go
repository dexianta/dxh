package manager

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
)

// Bridge caller identity.
//
// Every harness subprocess gets a random per-task DXH_TASK_TOKEN in its environment;
// bridge clients send it back so the bridge can tell which session is calling (for the
// sender's name on messages, and so a session in "ask" mode spawns "ask" children).
// Permissions are deliberately not capped beyond that: identity can't be enforced against
// a process that detaches from its harness or runs under Codex's shared daemon, and hard
// caps broke ordinary parent/child coordination.

// ensureBridgeTokenLocked returns mt's bridge token, minting one on first use. Tokens
// live only in memory: they are handed to the task's harness subprocess via env.
func ensureBridgeTokenLocked(mt *managedTask) string {
	if mt.bridgeToken == "" {
		var b [24]byte
		if _, err := rand.Read(b[:]); err != nil {
			panic(fmt.Sprintf("crypto/rand: %v", err))
		}
		mt.bridgeToken = hex.EncodeToString(b[:])
	}
	return mt.bridgeToken
}

// TaskForBridgeToken maps a DXH_TASK_TOKEN presented to the bridge back to its live task.
func (m *Manager) TaskForBridgeToken(token string) (core.Task, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return core.Task{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, mt := range m.tasks {
		if mt.bridgeToken != "" && subtle.ConstantTimeCompare([]byte(mt.bridgeToken), []byte(token)) == 1 {
			return mt.task, true
		}
	}
	return core.Task{}, false
}

// SpawnRequest describes a bridge spawn. CallerTaskID is the identified calling session
// ("" for the human user); ParentTaskID optionally links the child under a session.
type SpawnRequest struct {
	CallerTaskID   string
	ParentTaskID   string
	Name           string
	Harness        core.Harness
	Cwd            string
	Model          string
	Effort         string
	TopicSlug      string
	PermissionMode core.PermissionMode
	// ForkedFrom carries peer ownership provenance across fresh-thread replacement and
	// peer-owned child spawns; peerScopedBackend.SpawnSession always clears untrusted caller values.
	ForkedFrom *core.ForkedFrom `json:"forked_from,omitempty"`
}

// SpawnSession creates a session for the bridge. A child spawned by a session in "ask"
// mode starts in "ask" mode too (the user can switch it any time); otherwise it gets the
// provider's default mode.
func (m *Manager) SpawnSession(req SpawnRequest) (core.Task, error) {
	cwd := strings.TrimSpace(req.Cwd)
	name := strings.TrimSpace(req.Name)
	permMode := req.PermissionMode
	if permMode != "" && permMode != core.PermAuto && permMode != core.PermAsk {
		return core.Task{}, fmt.Errorf("invalid permission mode %q", permMode)
	}
	slug := core.NormalizeHQTopicSlug(req.TopicSlug)
	if req.TopicSlug != "" && slug == "" {
		return core.Task{}, fmt.Errorf("invalid HQ topic slug %q", req.TopicSlug)
	}
	m.mu.RLock()
	if m.drain != "" {
		m.mu.RUnlock()
		return core.Task{}, ErrDraining
	}
	if req.ParentTaskID != "" {
		parent, ok := m.tasks[req.ParentTaskID]
		if !ok {
			m.mu.RUnlock()
			return core.Task{}, fmt.Errorf("parent task %q not found", req.ParentTaskID)
		}
		if cwd == "" {
			cwd = parent.task.Cwd
		}
		if name == "" {
			name = fmt.Sprintf("%s/%s", parent.task.Name, string(req.Harness))
		}
	}
	if req.CallerTaskID != "" {
		caller, ok := m.tasks[req.CallerTaskID]
		if !ok {
			m.mu.RUnlock()
			return core.Task{}, fmt.Errorf("calling session %q no longer exists", req.CallerTaskID)
		}
		if caller.task.PermissionMode == core.PermAsk {
			permMode = core.PermAsk
		}
	}
	m.mu.RUnlock()
	if strings.TrimSpace(req.Name) == "" {
		return m.createTaskInternalWithTopic(req.ParentTaskID, name, req.Harness, cwd, req.Model, req.Effort, permMode, req.ForkedFrom, slug)
	}
	return m.createNamedTask(req.ParentTaskID, name, req.Harness, cwd, req.Model, req.Effort, permMode, req.ForkedFrom, slug)
}

// createNamedTask creates a session that keeps its name.
func (m *Manager) createNamedTask(parentTaskID, name string, harness core.Harness, cwd, model, effort string, permMode core.PermissionMode, forkedFrom *core.ForkedFrom, topicSlug string) (core.Task, error) {
	task, err := m.createTaskInternalWithTopic(parentTaskID, name, harness, cwd, model, effort, permMode, forkedFrom, topicSlug)
	if err != nil {
		return task, err
	}
	// The spawner chose this name: keep it instead of replacing it with the harness's own
	// title, which for a spawned session is just its first prompt ("[Message from …]: …").
	m.mu.Lock()
	if mt, ok := m.tasks[task.ID]; ok {
		mt.task.CustomName = true
		task = mt.task
		t := mt.task
		m.enqueuePersist(func() { m.saveLatestTask(t) })
	}
	m.mu.Unlock()
	m.notify(task.ID, "tasks")
	return task, nil
}

// TaskForProcessChain returns the task whose live harness subprocess appears first in
// chain (a PID followed by its ancestors, nearest first). It lets the bridge attribute a
// request to the session whose process tree made it, even without a token.
func (m *Manager) TaskForProcessChain(chain []int) (core.Task, bool) {
	if len(chain) == 0 {
		return core.Task{}, false
	}
	m.mu.RLock()
	byPID := make(map[int]*managedTask)
	var live []*managedTask
	for _, mt := range m.tasks {
		if mt.liveAdapter != nil {
			live = append(live, mt)
		}
	}
	m.mu.RUnlock()
	// ProcessID takes the adapter's own lock; never call it under m.mu.
	for _, mt := range live {
		m.mu.RLock()
		ad := mt.liveAdapter
		m.mu.RUnlock()
		if pi, ok := ad.(adapter.ProcessIdentifier); ok {
			if pid := pi.ProcessID(); pid > 1 {
				byPID[pid] = mt
			}
		}
	}
	for _, pid := range chain {
		if mt, ok := byPID[pid]; ok {
			m.mu.RLock()
			t := mt.task
			_, alive := m.tasks[t.ID]
			m.mu.RUnlock()
			if alive {
				return t, true
			}
		}
	}
	return core.Task{}, false
}
