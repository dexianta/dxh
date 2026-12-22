package tui

import (
	"sync"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
)

// testHosts maps each Model newTestModel built to the host it runs on.
var testHosts sync.Map // *Model -> *host.Local

// newTestModel builds a Model the way runTUI does: a window over an in-process host on mgr,
// which owns the database (so it may run the phone link and the peer listener). The test still
// owns mgr. A test that starts the phone link or a peer listener stops it with testLocal(m).StopNetwork.
func newTestModel(mgr *manager.Manager) *Model {
	return newTestModelWith(mgr, host.WrapOptions{OwnsLock: true})
}

func newTestModelWith(mgr *manager.Manager, opts host.WrapOptions) *Model {
	if mgr == nil {
		return NewModel(nil)
	}
	l := host.Wrap(mgr, opts)
	m := NewModel(l.Connect())
	testHosts.Store(m, l)
	return m
}

// testLocal is the host under a Model newTestModel built.
func testLocal(m *Model) *host.Local {
	l, ok := testHosts.Load(m)
	if !ok {
		panic("testLocal: Model not built by newTestModel")
	}
	return l.(*host.Local)
}

// testManager is the in-process manager under m, for tests that set it up directly.
func (m *Model) testManager() *manager.Manager {
	if lo, ok := m.mgr.(backend.LocalOwner); ok {
		return lo.LocalManager()
	}
	return nil
}

// windowOn opens another window on l, as a second `dxh` attached to the same server.
func windowOn(l *host.Local) *Model { return NewModel(l.Connect()) }
