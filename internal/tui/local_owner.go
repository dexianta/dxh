package tui

import (
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// localManager returns the in-process manager when this window owns the sessions itself, or nil
// when it talks to a session owner elsewhere (the dxh server, docs/server.md).
//
// It is the only way internal/tui reaches the concrete manager. Its callers are the features that
// still have to run next to the manager — the peer listener and peer records, fork-to-peer, and
// the phone link — and they move into the server in a later slice (§11.1, "server-owned
// services"). TestTUIReachesManagerOnlyThroughLocalOwner keeps the list from growing.
func (m *Model) localManager() *manager.Manager {
	switch b := m.mgr.(type) {
	case *manager.Manager:
		return b
	case backend.LocalOwner:
		return b.LocalManager() // the JSON loopback still wraps an in-process manager
	}
	return nil
}

// localStore is localManager's database, or nil.
func (m *Model) localStore() *store.Store {
	if mgr := m.localManager(); mgr != nil {
		return mgr.Store()
	}
	return nil
}
