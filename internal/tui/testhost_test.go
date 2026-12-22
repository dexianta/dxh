package tui

import (
	"context"
	"os"
	"path/filepath"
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

// testManager is the in-process manager under m, for tests that set it up directly. It is
// found through the test's host first, since a window on a socket has no manager of its own.
func (m *Model) testManager() *manager.Manager {
	if l, ok := testHosts.Load(m); ok {
		return l.(*host.Local).Manager
	}
	if lo, ok := m.mgr.(backend.LocalOwner); ok {
		return lo.LocalManager()
	}
	return nil
}

// windowOn opens another window on l, as a second `dxh` attached to the same server.
func windowOn(l *host.Local) *Model {
	m := NewModel(l.Connect())
	testHosts.Store(m, l)
	return m
}

// testSockets are the servers socketBackendForTest started, closed when the run ends.
var (
	testSocketsMu sync.Mutex
	testSockets   []func()
)

// socketBackendForTest serves b from a dxh server on a fresh Unix socket and returns a window's
// client for it, so the test drives the window exactly as a separate `dxh` process would.
func socketBackendForTest(b backend.Backend) backend.Backend {
	dir, err := os.MkdirTemp("", "dxs") // short: t.TempDir paths overflow a Unix socket path on macOS
	if err != nil {
		panic(err)
	}
	path := filepath.Join(dir, "s.sock")
	ln, err := backend.ListenUnix(path)
	if err != nil {
		panic(err)
	}
	srv := backend.NewServer(backend.ServerOptions{
		DxhVersion: "test",
		Open:       func(backend.Hello) (backend.Backend, func(), error) { return b, func() {}, nil },
	})
	go func() { _ = srv.Serve(ln) }()
	c, _, err := backend.Dial(context.Background(), path, backend.Hello{DxhVersion: "test"})
	if err != nil {
		panic(err)
	}
	testSocketsMu.Lock()
	testSockets = append(testSockets, func() {
		_ = c.Close()
		_ = srv.Close()
		_ = os.RemoveAll(dir)
	})
	testSocketsMu.Unlock()
	return c
}

func closeTestSockets() {
	testSocketsMu.Lock()
	defer testSocketsMu.Unlock()
	for _, closeFn := range testSockets {
		closeFn()
	}
	testSockets = nil
}
