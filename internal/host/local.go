package host

import (
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
)

// Local is the Backend for a window that runs the session owner in its own process: the manager,
// plus the phone link and peers next to it.
type Local struct {
	*manager.Manager
	*network
}

var (
	_ backend.Backend    = (*Local)(nil)
	_ backend.LocalOwner = (*Local)(nil)
)

// WrapOptions configures Wrap.
type WrapOptions struct {
	// OwnsLock: this process is the database's confirmed sole owner, so it may run the phone link
	// and the peer listener (a second owner would steal the relay tunnel and the listener port).
	OwnsLock bool
	// Update installs a new dxh when a peer asks; nil refuses.
	Update UpdateFunc
}

// Wrap puts the phone link and peers next to mgr. The caller still owns mgr; StopNetwork stops
// only what Wrap added.
func Wrap(mgr *manager.Manager, opts WrapOptions) *Local {
	return &Local{Manager: mgr, network: newNetwork(mgr, opts.OwnsLock, opts.Update)}
}

// LocalManager is the in-process manager.
func (l *Local) LocalManager() *manager.Manager { return l.Manager }

// SetOpenTask records the session the window has open: the sub-agent clean-up never archives it,
// and the phone opens on it.
func (l *Local) SetOpenTask(taskID string) {
	l.Manager.SetOpenTask(taskID)
	l.network.setOpenTask(taskID)
}

// Autostart brings back the peer listener and, unless scoped, the phone link, as they were when
// this database's owner last stopped. It reports whether the phone link came back.
func (l *Local) Autostart(scoped bool) bool { return l.network.autostart(scoped) }

// StopNetwork stops the phone link (keeping the link, so phones reattach on the next start), the
// peer listener and any peer views. The manager keeps running.
func (l *Local) StopNetwork() { l.network.close() }

// SetRelayPeersForTest stands in for the relay reporting the other hosts online, for tests of a
// window's peer list without a relay. It has no effect while the phone link runs.
func (l *Local) SetRelayPeersForTest(peers []remote.RelayPeerInfo) {
	l.network.mu.Lock()
	l.network.relayPeers = peers
	l.network.mu.Unlock()
	l.network.notify(manager.UpdatePeers)
}
