// Package host owns the sessions: the database, the manager with its harness connections, and
// the bridge socket that CLI commands and agents use. The dxh server (docs/server.md) runs it,
// and windows attach over a socket.
//
// The caller takes the database lock first (cmd/dxh's acquireServerLock) and hands Open a
// database only it owns.
package host

import (
	"errors"
	"fmt"
	"net/http"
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
	// OwnsLock: the caller holds the database lock and the lock is confirmed (a flock, not a
	// best guess), so this host may run the phone link and the peer listener.
	OwnsLock bool
	// Update installs a new dxh when a peer or paired phone asks; nil refuses.
	Update UpdateFunc
	// RestartServer restarts the owning dxh server (now=true interrupts and auto-resumes
	// work in flight; now=false restarts once work in flight finishes); nil refuses.
	RestartServer RestartServerFunc
}

// Host is an open session owner.
type Host struct {
	DBPath string
	Store  *store.Store
	Mgr    *manager.Manager

	// BridgeNotice explains, when non-empty, why the bridge isn't on its usual socket.
	BridgeNotice string

	local    *Local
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
	h.local = Wrap(mgr, WrapOptions{
		OwnsLock:      opts.OwnsLock,
		Update:        opts.Update,
		RestartServer: opts.RestartServer,
		WorkReason:    h.WorkReason,
	})
	// The cross-harness bridge socket (~/.dxh/bridge.sock) serves both `dxh
	// sessions/read/send/spawn` and `dxh mcp`.
	h.bridge, h.BridgeNotice = startBridge(mgr, sockPath)
	return h, nil
}

// StartOwnerWork picks up whatever the previous owner was doing when it died without shutting
// down (crash, kill, closed terminal), and starts the sub-agent sweep and the scheduled jobs. Only the process that
// owns the database may: anything else would mistake the live owner's in-flight journal for a
// crash.
func (h *Host) StartOwnerWork() {
	h.Mgr.RecoverInFlightWork()
	h.Mgr.StartSubagentGC()
	h.Mgr.StartCron()
	h.Mgr.StartTopicMonitor()
}

// ConnectRemote opens a connection for a window in another process, attached over the server's
// socket (see Local.ConnectRemote).
func (h *Host) ConnectRemote(env []string) *Conn { return h.local.ConnectRemote(env) }

// ResumePausedWork picks back up the work the last restart of this owner paused (see
// Local.ResumePausedWork).
func (h *Host) ResumePausedWork(report func(resumed, waiting int, err error)) {
	h.local.ResumePausedWork(report)
}

// StartNetwork brings back the peer listener and the phone link as they were when this
// database's owner last stopped. It reports whether the phone link came back.
func (h *Host) StartNetwork() bool { return h.local.Autostart() }

// WorkReason says what work is in flight: a session's (Manager.BusyReason), a pickup of paused
// work, a scheduled job being started, or a bridge call being served. "" means none. A stop or
// restart waits for it to end.
func (h *Host) WorkReason() string {
	outside := h.outsideWork() // first: a scheduled job it no longer sees starting shows in its session
	if why := h.Mgr.BusyReason(); why != "" {
		return why
	}
	return outside
}

// BusyReason says what keeps this owner from leaving when idle (docs/server.md §8.2): work in
// flight (WorkReason), the phone link or the peer listener being on, since a phone or a peer
// can only reach a running server, or scheduled jobs, which only run in one. "" means idle.
// Windows are the server's to count.
func (h *Host) BusyReason() string {
	if why := h.WorkReason(); why != "" {
		return why
	}
	return h.staysUp()
}

// staysUp says what keeps a server with no work in flight running. A stop, a restart or an
// upgrade doesn't wait for it.
func (h *Host) staysUp() string {
	if why := h.local.networkOn(); why != "" {
		return why
	}
	switch n, err := h.Mgr.CronEnabled(); {
	case err != nil:
		return "can't tell whether jobs are scheduled"
	case n == 1:
		return "1 scheduled job is on"
	case n > 1:
		return fmt.Sprintf("%d scheduled jobs are on", n)
	}
	return ""
}

// Drain stops new prompts from outside, for why (manager.DrainStopping, ...); WorkReason says
// when the work in flight is done. Undrain calls it off.
func (h *Host) Drain(why string) { h.Mgr.Drain(why) }

// Undrain lets new prompts in again.
func (h *Host) Undrain() { h.Mgr.Undrain() }

// Draining says why new prompts are refused, or "".
func (h *Host) Draining() string { return h.Mgr.Draining() }

// DrainIfIdle stops the manager from starting turns if this owner is idle, so it can exit with
// nothing starting meanwhile. It returns "" when it did; otherwise it leaves the manager as it
// was and says what is going on.
func (h *Host) DrainIfIdle() string {
	if why := h.outsideBusy(); why != "" {
		return why
	}
	if why := h.Mgr.DrainIfIdle(); why != "" {
		return why
	}
	// Again, now that no turn can start: a bridge call, a pickup or a scheduled job may have
	// begun meanwhile.
	if why := h.BusyReason(); why != "" {
		h.Mgr.Undrain()
		return why
	}
	return ""
}

// DrainIfNoWork is DrainIfIdle without the phone link, the peer listener and scheduled jobs yet
// to come: for leaving at the first moment with no work in flight (an upgrade), which those
// don't hold up.
func (h *Host) DrainIfNoWork() string {
	if why := h.outsideWork(); why != "" {
		return why
	}
	if why := h.Mgr.DrainIfIdle(); why != "" {
		return why
	}
	if why := h.WorkReason(); why != "" {
		h.Mgr.Undrain()
		return why
	}
	return ""
}

func (h *Host) outsideBusy() string {
	if why := h.outsideWork(); why != "" {
		return why
	}
	return h.staysUp()
}

func (h *Host) outsideWork() string {
	if h.local.resumeActive.Load() {
		return "picking up paused work"
	}
	if h.Mgr.CronStarting() {
		return "starting a scheduled job"
	}
	if n := h.bridge.InFlight(); n > 0 {
		return fmt.Sprintf("%d dxh command(s) in progress", n)
	}
	return ""
}

// StopSessions closes the bridge and the manager's harness connections, once. The database stays
// open, so a /reload can still flush through it.
func (h *Host) StopSessions() {
	h.stopOnce.Do(func() {
		h.local.StopNetwork()
		if h.bridge != nil {
			_ = h.bridge.Close()
		}
		h.Mgr.Close()
	})
}

// ProxyPeerWindow bridges an authenticated local window's /peer-window WebSocket to a paired
// peer's /api/peer/window endpoint using the host's stored peer credentials and relay tunnel.
func (h *Host) ProxyPeerWindow(w http.ResponseWriter, r *http.Request) {
	h.local.ProxyPeerWindow(w, r)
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
