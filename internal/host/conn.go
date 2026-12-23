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
	seq    int    // order of connecting: the newest window alerts until one reports focus
	remote bool   // the window is another process, attached over the server's socket
	isPeer bool   // remote peer window: excluded from local alerting & phone default session
	gone   bool   // closed; guarded by l.connMu, so a call still running can't leave state behind
	open   string // the session this window has open; guarded by l.connMu

	watchOnce sync.Once
	closeOnce sync.Once
	updates   *backend.UpdateQueue // changes this window hasn't been told about yet

	mu         sync.Mutex // innermost: never held while calling the manager or the network
	closed     bool
	stopWatch  func()
	views      map[string]bool // peer views this window opened
	gcSeen     int             // sub-agent sweep total this window has reported
	reloadSeen uint64          // peer reload generation this window has taken

	sentMu    sync.Mutex // held across the manager call, so patches go out in order
	sent      map[string]sentTimeline
	sentToken uint64
}

// sentTimeline is the snapshot TimelineSince last sent this window for a session.
type sentTimeline struct {
	token uint64
	snap  manager.TaskSnapshot // with its whole timeline
	used  uint64               // sentToken when last used, to forget the least recently used
}

// maxSentTimelines bounds how many sessions' timelines a window's connection remembers.
const maxSentTimelines = 8

var (
	_ backend.Backend      = (*Conn)(nil)
	_ backend.LocalOwner   = (*Conn)(nil)
	_ backend.UpdateSource = (*Conn)(nil)
)

// Connect opens a connection for a window in this process. It starts with nothing to report:
// sweeps and reloads from before it existed aren't its news.
func (l *Local) Connect() *Conn { return l.connect(false, false, nil) }

// ConnectRemote opens a connection for a window in another process, attached over the server's
// socket. Such a window restarts on its own (/reload re-execs the window, not the server), so
// it never drives the server's restart journal. env is the window's environment, which the
// harnesses it drives start from (launchEnv); the caller has already dropped what a window's
// env must not pass on. nil leaves them the server's.
func (l *Local) ConnectRemote(env []string) *Conn { return l.connect(true, false, env) }

// ConnectPeer opens a connection for an authenticated remote peer window. It runs with the
// server's own environment (never a remote peer's env) and is excluded from local alerting
// and the phone link's default session.
func (l *Local) ConnectPeer() *Conn { return l.connect(true, true, nil) }

func (l *Local) connect(remote, isPeer bool, env []string) *Conn {
	_, _, gcTotal := l.Manager.SubagentGCNoticeSince(-1)
	c := &Conn{
		Reads:      l,
		Commands:   launchEnv{Commands: l, m: l.Manager, env: env},
		Services:   l,
		Network:    l,
		l:          l,
		remote:     remote,
		isPeer:     isPeer,
		updates:    backend.NewUpdateQueue(),
		views:      map[string]bool{},
		gcSeen:     gcTotal,
		reloadSeen: l.network.reloadGen(),
	}
	l.connMu.Lock()
	l.nextConn++
	c.seq = l.nextConn
	c.key = "window-" + strconv.Itoa(l.nextConn)
	if l.conns == nil {
		l.conns = map[*Conn]bool{}
	}
	l.conns[c] = true
	l.connMu.Unlock()
	return c
}

// alerterLocked is the window that alerts (bell, desktop notification) and whose open session
// is the phone's default: the one most recently focused, or the newest until one reports focus
// (docs/server.md §6). Remote peer connections are excluded. nil with no local window.
func (l *Local) alerterLocked() *Conn {
	if l.focused != nil && !l.focused.gone && !l.focused.isPeer {
		return l.focused
	}
	var newest *Conn
	for c := range l.conns {
		if c.isPeer {
			continue
		}
		if newest == nil || c.seq > newest.seq {
			newest = c
		}
	}
	return newest
}

// SetFocused records that this window's terminal gained (or lost) focus. The window most
// recently focused is the one that alerts, and its open session is the phone's default.
func (c *Conn) SetFocused(focused bool) {
	if !focused || c.isPeer {
		return // the last focused local window keeps alerting while the user is elsewhere
	}
	c.l.connMu.Lock()
	if c.gone {
		c.l.connMu.Unlock()
		return
	}
	c.l.focused = c
	open := c.open
	c.l.connMu.Unlock()
	if open != "" {
		c.l.network.setOpenTask(open)
	}
}

// AlertsHere reports whether this window is the one that alerts.
func (c *Conn) AlertsHere() bool {
	c.l.connMu.Lock()
	defer c.l.connMu.Unlock()
	return !c.gone && c.l.alerterLocked() == c
}

// LocalManager is the in-process manager, for tests that set it up directly.
func (c *Conn) LocalManager() *manager.Manager { return c.l.Manager }

// DialPeerBackend connects to a paired peer's /api/peer/window endpoint using this host's
// stored credentials and relay tunnel (used by in-process tests and direct host callers).
func (c *Conn) DialPeerBackend(ctx context.Context, target backend.PeerRef, hello backend.Hello) (*backend.Client, backend.Welcome, error) {
	return c.l.DialPeerBackend(ctx, target, hello)
}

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
		c.sentMu.Lock()
		c.sent = nil
		c.sentMu.Unlock()
		c.l.connMu.Lock()
		wasAlerter := c.l.alerterLocked() == c
		c.gone = true
		c.l.releaseHoldsLocked(c)
		c.l.Manager.SetOpenTaskFor(c.key, "")
		delete(c.l.conns, c)
		if c.l.focused == c {
			c.l.focused = nil
		}
		next := ""
		if a := c.l.alerterLocked(); wasAlerter && a != nil {
			next = a.open
		}
		c.l.connMu.Unlock()
		if next != "" {
			c.l.network.setOpenTask(next) // the phone follows the window that alerts now
		}
	})
}

// TimelineSince returns taskID's snapshot with its timeline as a patch from the one this window
// last got (base), or whole when this connection no longer has that one.
func (c *Conn) TimelineSince(taskID string, base uint64) (manager.TaskSnapshot, backend.TimelinePatch, bool) {
	c.sentMu.Lock()
	defer c.sentMu.Unlock()
	snap, ok := c.l.Manager.Snapshot(taskID)
	if !ok {
		delete(c.sent, taskID)
		return manager.TaskSnapshot{}, backend.TimelinePatch{}, false
	}
	whole := snap
	var patch backend.TimelinePatch
	if prev, had := c.sent[taskID]; had && base != 0 && prev.token == base {
		patch = backend.DiffSnapshot(base, prev.snap, &snap)
	} else {
		patch = backend.TimelinePatch{Items: snap.Timeline}
	}
	c.sentToken++
	patch.Token = c.sentToken
	if c.sent == nil {
		c.sent = map[string]sentTimeline{}
	}
	c.sent[taskID] = sentTimeline{token: patch.Token, snap: whole, used: c.sentToken}
	if len(c.sent) > maxSentTimelines {
		oldest, at := "", c.sentToken
		for id, st := range c.sent {
			if st.used < at {
				oldest, at = id, st.used
			}
		}
		delete(c.sent, oldest)
	}
	snap.Timeline = nil
	return snap, patch, true
}

// ---- updates ----

// Updates delivers this window's change notifications. They are kept as a set of (session,
// kind) until the window takes them, so a slow window gets every change, coalesced, and never
// loses one. The subscription starts with the first call.
func (c *Conn) Updates() <-chan manager.Update {
	c.subscribe()
	return c.updates.C()
}

// PendingUpdates is this window's update queue, for the server to take from synchronously: it
// sends what a call changed before the call's result (backend.UpdateSource).
func (c *Conn) PendingUpdates() *backend.UpdateQueue {
	c.subscribe()
	return c.updates
}

func (c *Conn) subscribe() {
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
}

// ---- restart journal ----

// The reload hooks exist because /reload restarts the session owner along with the window. A
// remote window's /reload restarts only that window: nothing it does pauses a turn, so it
// never claims the restart journal or flags the owner's next shutdown. What it keeps is the
// promise its hints make ("work stopped by restart · /reload"): its /reload asks the server to
// pick stopped work back up, which the server does at once.
func (c *Conn) OwnsJournal() bool { return !c.remote && c.l.OwnsJournal() }

func (c *Conn) SetResumeAfterRestart(on bool) {
	if !c.remote {
		c.l.SetResumeAfterRestart(on)
		return
	}
	if on {
		c.l.MarkStoppedWorkForResume()
		c.l.ResumePausedWork(nil)
	}
}

func (c *Conn) ResumeAfterReload() (resumed, waiting int, err error) {
	if c.remote {
		return 0, 0, nil // the server picks the work up itself
	}
	return c.l.ResumeAfterReload()
}

// ReloadBlockingSessions and ReloadBlockingSessionNames are the sessions a /reload would pause:
// none, for a remote window.
func (c *Conn) ReloadBlockingSessions() int {
	if c.remote {
		return 0
	}
	return c.l.ReloadBlockingSessions()
}

func (c *Conn) ReloadBlockingSessionNames() []string {
	if c.remote {
		return nil
	}
	return c.l.ReloadBlockingSessionNames()
}

// ---- open session ----

// SetOpenTask records the session this window has open. The sub-agent sweep spares every
// window's, and the phone link opens on the last one any window reported (until windows report
// focus; docs/server.md §11.1).
func (c *Conn) SetOpenTask(taskID string) {
	c.l.connMu.Lock()
	gone := c.gone
	alerts := false
	if !gone {
		c.l.Manager.SetOpenTaskFor(c.key, taskID)
		c.open = taskID
		alerts = c.l.alerterLocked() == c
	}
	c.l.connMu.Unlock()
	// The phone's default session follows the window that alerts, not whichever moved last.
	if alerts && taskID != "" {
		c.l.network.setOpenTask(taskID)
	}
}

// ---- timeline window ----

// LoadOlderHistory loads older turns of taskID and holds them for this window: no other window's
// trim takes them away until this window trims the session itself (or closes).
func (c *Conn) LoadOlderHistory(ctx context.Context, taskID string) (int, bool, error) {
	already, ok := c.l.hold(c, taskID) // before loading, so a trim meanwhile can't undo the load
	if !ok {
		return 0, false, errConnClosed
	}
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

var (
	errViewClosed = errors.New("peer view is closed")
	errConnClosed = errors.New("window connection is closed")
)

func (c *Conn) owns(viewID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.views[viewID]
}

func (c *Conn) PeerViewOpen(peerName, taskID string) (string, error) {
	return c.PeerViewOpenRef(backend.PeerRef{Name: peerName}, taskID)
}

func (c *Conn) PeerViewOpenRef(target backend.PeerRef, taskID string) (string, error) {
	id, err := c.l.network.viewOpen(target, taskID)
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

// hold records that c holds taskID's older turns, and reports whether it already did. ok is
// false once c has closed.
func (l *Local) hold(c *Conn, taskID string) (already, ok bool) {
	l.connMu.Lock()
	defer l.connMu.Unlock()
	if c.gone {
		return false, false
	}
	if l.holds == nil {
		l.holds = map[string]map[*Conn]bool{}
	}
	if l.holds[taskID] == nil {
		l.holds[taskID] = map[*Conn]bool{}
	}
	already = l.holds[taskID][c]
	l.holds[taskID][c] = true
	return already, true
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

func (l *Local) releaseHoldsLocked(c *Conn) {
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
