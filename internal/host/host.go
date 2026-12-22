// Package host owns the sessions: the database, the manager with its harness connections, and
// the bridge socket that CLI commands and agents use. Today dxh runs it inside the TUI process;
// with `dxh server` (docs/server.md) the server process runs it and windows attach over a
// socket. Both paths open it the same way.
//
// The caller takes the database lock first (cmd/dxh's acquireExclusiveTUILock) and hands Open a
// database only it owns.
package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dexianta/dxh/internal/bridge"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// Options says which database to open.
type Options struct {
	// DBPath is the absolute path of the database.
	DBPath string
	// Isolated is set for any database other than the default one (tests, --db): it then
	// writes no shared status file and keeps its bridge socket next to the database.
	Isolated bool
}

// Host is an open session owner.
type Host struct {
	DBPath string
	Store  *store.Store
	Mgr    *manager.Manager

	// BridgeNotice explains, when non-empty, why the bridge isn't on its usual socket.
	BridgeNotice string

	bridge   *bridge.Server
	stopOnce sync.Once
	closed   bool
}

// Open opens the database and starts the manager and the bridge.
func Open(opts Options) (*Host, error) {
	st, err := store.Open(opts.DBPath)
	if err != nil {
		return nil, err
	}
	statusPath := manager.DefaultStatusPath()
	sockPath := bridge.DefaultSocketPath()
	if opts.Isolated {
		statusPath = ""
		sockPath = filepath.Join(filepath.Dir(opts.DBPath), "bridge.sock")
	}
	mgr, err := manager.New(st, statusPath)
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	h := &Host{DBPath: opts.DBPath, Store: st, Mgr: mgr}
	// The cross-harness bridge socket (~/.dxh/bridge.sock) serves both `dxh
	// sessions/read/send/spawn` and `dxh mcp`.
	h.bridge, h.BridgeNotice = startBridge(mgr, sockPath)
	return h, nil
}

// StartOwnerWork picks up whatever the previous owner was doing when it died without shutting
// down (crash, kill, closed terminal), and starts the sub-agent sweep. Only the process that
// owns the database may: anything else would mistake the live owner's in-flight journal for a
// crash.
func (h *Host) StartOwnerWork() {
	h.Mgr.RecoverInFlightWork()
	h.Mgr.StartSubagentGC()
}

// StopSessions closes the bridge and the manager's harness connections, once. The database stays
// open, so a /reload can still flush through it.
func (h *Host) StopSessions() {
	h.stopOnce.Do(func() {
		if h.bridge != nil {
			_ = h.bridge.Close()
		}
		h.Mgr.Close()
	})
}

// Close stops the sessions and closes the database.
func (h *Host) Close() {
	if h.closed {
		return
	}
	h.closed = true
	h.StopSessions()
	_ = h.Store.Close()
}

// startBridge starts the bridge on sockPath. When another live dxh already owns that path (a
// second TUI, or dxh run inside a dxh session, which inherits DXH_BRIDGE_SOCK), it never steals
// it: it falls back to a per-process socket so this instance's own sessions can still use the
// bridge, and returns a notice for the TUI.
func startBridge(mgr *manager.Manager, sockPath string) (*bridge.Server, string) {
	s, err := bridge.Start(mgr, sockPath)
	if err == nil {
		mgr.SetBridgeSocketPath(s.SocketPath())
		return s, ""
	}
	if errors.Is(err, bridge.ErrBridgeInUse) {
		private := bridge.PrivateSocketPath(sockPath, os.Getpid())
		if ps, perr := bridge.Start(mgr, private); perr == nil {
			mgr.SetBridgeSocketPath(ps.SocketPath())
			return ps, "Another dxh owns " + shortHomeDir(sockPath) + "; this instance's bridge is " + shortHomeDir(private)
		}
		return nil, "Another dxh owns " + shortHomeDir(sockPath) + "; cross-session bridge disabled here"
	}
	return nil, "Cross-session bridge disabled: " + err.Error()
}

func shortHomeDir(p string) string {
	if p == "" {
		return "-"
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
