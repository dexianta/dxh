package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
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
	m.SetPeerDialer(func(ctx context.Context, target backend.PeerRef) (backend.Backend, backend.Welcome, func(), error) {
		c, w, err := l.DialPeerBackend(ctx, target, backend.Hello{DxhVersion: core.Version})
		if err != nil {
			return nil, backend.Welcome{}, nil, err
		}
		return c, w, func() { _ = c.Close() }, nil
	})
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
	m.SetPeerDialer(func(ctx context.Context, target backend.PeerRef) (backend.Backend, backend.Welcome, func(), error) {
		c, w, err := l.DialPeerBackend(ctx, target, backend.Hello{DxhVersion: core.Version})
		if err != nil {
			return nil, backend.Welcome{}, nil, err
		}
		return c, w, func() { _ = c.Close() }, nil
	})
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
	c.VerifyCache(recordStaleRead)
	testSocketsMu.Lock()
	testSockets = append(testSockets, func() {
		_ = c.Close()
		_ = srv.Close()
		_ = os.RemoveAll(dir)
	})
	testSocketsMu.Unlock()
	return c
}

// staleReads are cache hits the server contradicted with no update to explain it: changes that
// don't notify, which other windows would show late. Any fails the run.
var (
	staleReadsMu sync.Mutex
	staleReads   []string
)

func recordStaleRead(method, detail string) {
	staleReadsMu.Lock()
	staleReads = append(staleReads, method+": "+detail)
	staleReadsMu.Unlock()
}

// reportStaleReads prints what recordStaleRead collected and says whether there was any.
func reportStaleReads() bool {
	staleReadsMu.Lock()
	defer staleReadsMu.Unlock()
	if len(staleReads) == 0 {
		return false
	}
	fmt.Fprintf(os.Stderr, "\n%d cached reads went stale without an update (a change that doesn't notify):\n", len(staleReads))
	for _, s := range staleReads {
		fmt.Fprintln(os.Stderr, "  "+s)
	}
	return true
}

func closeTestSockets() {
	testSocketsMu.Lock()
	defer testSocketsMu.Unlock()
	for _, closeFn := range testSockets {
		closeFn()
	}
	testSockets = nil
}
