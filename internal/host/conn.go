package host

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
)

// Conn is one window's connection to the host, and the backend.Backend that window uses. The
// shared groups (reads, commands, services, the network) go straight to the host. Every
// PerWindow method is declared here rather than inherited, so a per-window method added to
// backend.Backend doesn't compile until it has a per-connection answer.
type Conn struct {
	backend.Reads
	backend.Commands
	backend.Services
	backend.Network

	l      *Local
	key    string // names this window to the manager, for the sessions windows have open
	remote bool   // the window is another process, attached over the server's socket

	watchOnce sync.Once
	closeOnce sync.Once
	updates   *backend.UpdateQueue // changes this window hasn't been told about yet

	mu         sync.Mutex // innermost: never held while calling the manager or the network
	closed     bool
	stopWatch  func()
	views      map[string]bool // peer views this window opened
	gcSeen     int             // sub-agent sweep total this window has reported
	reloadSeen uint64          // peer reload generation this window has taken
}

var (
	_ backend.Backend    = (*Conn)(nil)
	_ backend.LocalOwner = (*Conn)(nil)
)

// Connect opens a connection for a window in this process. It starts with nothing to report:
// sweeps and reloads from before it existed aren't its news.
func (l *Local) Connect() *Conn { return l.connect(false) }

// ConnectRemote opens a connection for a window in another process, attached over the server's
// socket. Such a window restarts on its own (/reload re-execs the window, not the server), so
// it never drives the server's restart journal.
func (l *Local) ConnectRemote() *Conn { return l.connect(true) }

func (l *Local) connect(remote bool) *Conn {
	l.connMu.Lock()
	l.nextConn++
	key := "window-" + strconv.Itoa(l.nextConn)
	l.connMu.Unlock()
	_, _, gcTotal := l.Manager.SubagentGCNoticeSince(-1)
	return &Conn{
		Reads:      l,
		Commands:   l,
		Services:   l,
		Network:    l,
		l:          l,
		key:        key,
		remote:     remote,
		updates:    backend.NewUpdateQueue(),
		views:      map[string]bool{},
		gcSeen:     gcTotal,
		reloadSeen: l.network.reloadGen(),
	}
}

// LocalManager is the in-process manager, for tests that set it up directly.
func (c *Conn) LocalManager() *manager.Manager { return c.l.Manager }

// Close ends the connection: the window's open session, older-turn holds, peer views and update
// subscription all go with it.
func (c *Conn) Close() {
	c.closeOnce.Do(func() {
		c.updates.Close()
		c.mu.Lock()
		c.closed = true
		stop := c.stopWatch
		views := c.views
		c.views = map[string]bool{}
		c.mu.Unlock()
		if stop != nil {
			stop()
		}
		for id := range views {
			c.l.network.viewClose(id)
		}
		c.l.releaseHolds(c)
		c.l.Manager.SetOpenTaskFor(c.key, "")
	})
}

// ---- updates ----

// Updates delivers this window's change notifications. They are kept as a set of (session,
// kind) until the window takes them, so a slow window gets every change, coalesced, and never
// loses one. The subscription starts with the first call.
func (c *Conn) Updates() <-chan manager.Update {
	c.watchOnce.Do(func() {
		stop := c.l.Manager.Watch(c.updates.Add) // not under c.mu: Watch takes the manager's lock
		c.mu.Lock()
		closed := c.closed
		if !closed {
			c.stopWatch = stop
		}
		c.mu.Unlock()
		if closed {
			stop()
		}
	})
	return c.updates.C()
}

// ---- restart journal ----

// OwnsJournal, SetResumeAfterRestart and ResumeAfterReload drive the restart journal: which
// work a restart of the session owner interrupts and picks back up. A remote window's /reload
// restarts only that window, so for it they are answered here and the journal is left alone.
func (c *Conn) OwnsJournal() bool { return !c.remote && c.l.OwnsJournal() }

func (c *Conn) SetResumeAfterRestart(on bool) {
	if !c.remote {
		c.l.SetResumeAfterRestart(on)
	}
}

func (c *Conn) ResumeAfterReload() (resumed, waiting int, err error) {
	if c.remote {
		return 0, 0, nil
	}
	return c.l.ResumeAfterReload()
}

// ---- open session ----

// SetOpenTask records the session this window has open. The sub-agent sweep spares every
// window's, and the phone link opens on the last one any window reported (until windows report
// focus; docs/server.md §11.1).
func (c *Conn) SetOpenTask(taskID string) {
	c.l.Manager.SetOpenTaskFor(c.key, taskID)
	if taskID != "" {
		c.l.network.setOpenTask(taskID)
	}
}

// ---- timeline window ----

// LoadOlderHistory loads older turns of taskID and holds them for this window: no other window's
// trim takes them away until this window trims the session itself (or closes).
func (c *Conn) LoadOlderHistory(ctx context.Context, taskID string) (int, bool, error) {
	already := c.l.hold(c, taskID) // before loading, so a trim meanwhile can't undo the load
	added, more, err := c.l.Manager.LoadOlderHistory(ctx, taskID)
	if !already && (err != nil || added == 0) {
		c.l.release(c, taskID)
	}
	return added, more, err
}

// TrimTimelineWindow trims taskID's in-memory timeline back to recent turns when this window
// is done with older ones, unless another window still holds them.
func (c *Conn) TrimTimelineWindow(taskID string) bool {
	return c.l.trimUnlessHeld(c, taskID)
}

func (c *Conn) HasOlderHistory(taskID string) bool { return c.l.Manager.HasOlderHistory(taskID) }

// ---- notices ----

// TakeSubagentGCNotice returns what the sweep archived since this window last asked.
//
// c.mu is the innermost lock (mark takes it inside the manager's notify), so it is never held
// while calling out; a cursor only moves forward, so two concurrent takes can't report twice.
func (c *Conn) TakeSubagentGCNotice() (archived, hours int) {
	c.mu.Lock()
	seen := c.gcSeen
	c.mu.Unlock()
	archived, hours, total := c.l.Manager.SubagentGCNoticeSince(seen)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gcSeen != seen { // another take reported these meanwhile
		return 0, hours
	}
	c.gcSeen = total
	return archived, hours
}

// TakeReloadRequest returns a reload a peer asked for, once for this window.
func (c *Conn) TakeReloadRequest() (backend.ReloadRequest, bool) {
	c.mu.Lock()
	seen := c.reloadSeen
	c.mu.Unlock()
	req, gen, ok := c.l.network.reloadSince(seen)
	if !ok {
		return backend.ReloadRequest{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reloadSeen != seen {
		return backend.ReloadRequest{}, false
	}
	c.reloadSeen = gen
	return req, true
}

// ---- peer views ----

var errViewClosed = errors.New("peer view is closed")

func (c *Conn) owns(viewID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.views[viewID]
}

func (c *Conn) PeerViewOpen(peerName, taskID string) (string, error) {
	id, err := c.l.network.viewOpen(peerName, taskID)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	closed := c.closed
	if !closed {
		c.views[id] = true
	}
	c.mu.Unlock()
	if closed {
		c.l.network.viewClose(id)
		return "", errViewClosed
	}
	return id, nil
}

// PeerViewNext reports a view this window doesn't own as closed.
func (c *Conn) PeerViewNext(ctx context.Context, viewID string) (peer.StreamEnvelope, bool, error) {
	if !c.owns(viewID) {
		return peer.StreamEnvelope{}, true, nil
	}
	return c.l.network.viewNext(ctx, viewID)
}

func (c *Conn) PeerViewSend(viewID string, act peer.StreamAction) error {
	if !c.owns(viewID) {
		return errViewClosed
	}
	return c.l.network.viewSend(viewID, act)
}

func (c *Conn) PeerViewClose(viewID string) {
	c.mu.Lock()
	owned := c.views[viewID]
	delete(c.views, viewID)
	c.mu.Unlock()
	if owned {
		c.l.network.viewClose(viewID)
	}
}

// ---- holds on older turns (shared by all windows) ----

// hold records that c holds taskID's older turns, and reports whether it already did.
func (l *Local) hold(c *Conn, taskID string) bool {
	l.connMu.Lock()
	defer l.connMu.Unlock()
	if l.holds == nil {
		l.holds = map[string]map[*Conn]bool{}
	}
	if l.holds[taskID] == nil {
		l.holds[taskID] = map[*Conn]bool{}
	}
	already := l.holds[taskID][c]
	l.holds[taskID][c] = true
	return already
}

func (l *Local) release(c *Conn, taskID string) {
	l.connMu.Lock()
	defer l.connMu.Unlock()
	l.releaseLocked(c, taskID)
}

func (l *Local) releaseLocked(c *Conn, taskID string) {
	delete(l.holds[taskID], c)
	if len(l.holds[taskID]) == 0 {
		delete(l.holds, taskID)
	}
}

func (l *Local) releaseHolds(c *Conn) {
	l.connMu.Lock()
	defer l.connMu.Unlock()
	for taskID := range l.holds {
		l.releaseLocked(c, taskID)
	}
}

// trimUnlessHeld releases c's hold on taskID and trims it if no other window holds it. The trim
// runs under connMu so no window takes a hold halfway through.
func (l *Local) trimUnlessHeld(c *Conn, taskID string) bool {
	l.connMu.Lock()
	defer l.connMu.Unlock()
	l.releaseLocked(c, taskID)
	if len(l.holds[taskID]) > 0 {
		return false
	}
	return l.Manager.TrimTimelineWindow(taskID)
}
