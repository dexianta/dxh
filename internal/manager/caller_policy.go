package manager

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// Bridge caller identity and privilege policy.
//
// Every harness subprocess gets a random per-task DXH_TASK_TOKEN in its environment;
// bridge clients send it back so the bridge can tell which session is calling. When a
// session (rather than the human user) spawns or messages another session, the target
// may never end up with looser permissions than the caller.

// effectivePermsLocked returns the native permission policy mt's harness subprocess runs
// with: the provider policy, tightened by the task's PermCap (if any). Caller holds m.mu.
func (m *Manager) effectivePermsLocked(mt *managedTask) core.ProviderPermissions {
	return m.capPermsLocked(mt.task.ActiveHarness, mt.task.PermCap)
}

func (m *Manager) capPermsLocked(h core.Harness, pc core.PermCap) core.ProviderPermissions {
	p := m.providerPermissionsLocked(h)
	if tier, ok := pc.Tier(); ok {
		p = discover.ClampPermissions(h, p, tier)
		if pc.Guard() {
			p.SideEffectGuard = true
		}
	}
	return p
}

// TaskPermissions returns the effective native permission policy for taskID (provider
// settings tightened by any spawn-time cap).
func (m *Manager) TaskPermissions(taskID string) (core.ProviderPermissions, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mt, ok := m.tasks[taskID]
	if !ok {
		return core.ProviderPermissions{}, false
	}
	return m.effectivePermsLocked(mt), true
}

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

// privilege is what a session may do without the user approving it.
type privilege struct {
	mode  core.PermissionMode
	tier  core.PermTier
	guard bool
}

func (p privilege) String() string {
	s := fmt.Sprintf("%s mode, %s", p.mode, p.tier)
	if p.mode == core.PermAuto && p.guard {
		s += ", side-effect guard on"
	}
	return s
}

func (m *Manager) privilegeLocked(mt *managedTask) privilege {
	perms := m.effectivePermsLocked(mt)
	mode := mt.task.PermissionMode
	if mode != core.PermAsk {
		mode = core.PermAuto
	}
	return privilege{mode: mode, tier: discover.PermissionTier(mt.task.ActiveHarness, perms), guard: perms.SideEffectGuard}
}

// looserThan reports whether p lets an agent do something without the user's approval
// that q would have stopped.
func (p privilege) looserThan(q privilege) bool {
	if p.mode == core.PermAuto && q.mode == core.PermAsk {
		return true
	}
	if p.tier > q.tier {
		return true
	}
	return p.mode == core.PermAuto && q.mode == core.PermAuto && q.guard && !p.guard
}

// CheckSendAllowed rejects a bridge message from session callerID into targetID when the
// target runs with looser permissions than the caller: otherwise a session the user
// keeps in "ask" mode could be prompt-injected into driving an auto-mode session.
func (m *Manager) CheckSendAllowed(callerID, targetID string) error {
	if callerID == "" || callerID == targetID {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	caller, ok := m.tasks[callerID]
	if !ok {
		return fmt.Errorf("calling session %q no longer exists", callerID)
	}
	target, ok := m.tasks[targetID]
	if !ok {
		return fmt.Errorf("session %q not found", targetID)
	}
	cp, tp := m.privilegeLocked(caller), m.privilegeLocked(target)
	if tp.looserThan(cp) {
		return fmt.Errorf("permission denied: session %q (%s) cannot send to %q (%s) because the target runs with looser permissions; ask the user to send it, or tighten the target's permissions first",
			caller.task.Name, cp, target.task.Name, tp)
	}
	return nil
}

// SpawnRequest describes a bridge spawn. CallerTaskID is the identified calling session
// ("" for the human user); ParentTaskID optionally links the child under a session.
type SpawnRequest struct {
	CallerTaskID string
	ParentTaskID string
	Name         string
	Harness      core.Harness
	Cwd          string
	Model        string
	Effort       string
}

// SpawnSession creates a session for the bridge. When a session is the caller, the child
// never gets a looser permission mode, native mode, sandbox, or side-effect guard than
// the caller, whether or not a parent was given.
func (m *Manager) SpawnSession(req SpawnRequest) (core.Task, error) {
	cwd := strings.TrimSpace(req.Cwd)
	name := strings.TrimSpace(req.Name)
	var (
		permMode core.PermissionMode
		permCap  core.PermCap
	)
	m.mu.RLock()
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
		cp := m.privilegeLocked(caller)
		permCap = core.NewPermCap(cp.tier, cp.guard)
		if cp.mode == core.PermAsk {
			permMode = core.PermAsk
		}
	}
	m.mu.RUnlock()
	return m.createTaskWithCap(req.ParentTaskID, name, req.Harness, cwd, req.Model, req.Effort, permMode, permCap)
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
