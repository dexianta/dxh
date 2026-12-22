package main

import (
	"errors"
	"path/filepath"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/store"
)

// windowBackend is what a window runs on: a host in its own process (today's default), or a
// dxh server it attached to (DXH_SERVER=1).
type windowBackend struct {
	backend backend.Backend
	// notice is shown once the window is up.
	notice string
	// start begins the owner's work and reports whether the phone link came back.
	start func() (phoneResumed bool)
	// stopSessions runs before a /reload re-execs the window.
	stopSessions func()
	// markUncleanExit flags the shutdown as unplanned, so stopped work resumes next start.
	markUncleanExit func()
	close           func()
	// lost is closed if the server goes away (nil in process); lostErr says why.
	lost    <-chan struct{}
	lostErr func() error
	// done is closed when the window's program ends.
	done chan struct{}
}

// errAttachedToRunning: the window switched to the dxh that already owns the database instead.
var errAttachedToRunning = errors.New("attached to the running dxh")

// openInProcess opens the database in this process, after taking its lock.
func openInProcess(opts tuiOptions, inheritedAltScreen bool) (windowBackend, error) {
	defaultDBPath, err := store.DefaultDBPath()
	if err != nil {
		return windowBackend{}, err
	}
	dbPath := defaultDBPath
	isolatedInstance := false
	if opts.dbPath != "" {
		dbPath, err = filepath.Abs(opts.dbPath)
		if err != nil {
			return windowBackend{}, err
		}
		isolatedInstance = filepath.Clean(dbPath) != filepath.Clean(defaultDBPath)
	} else if opts.scopeDir != "" {
		dbPath = scopedDBPath(defaultDBPath, opts.scopeDir)
		isolatedInstance = true
	}

	releaseLock, sole, confirmedLock, lockOwner := acquireExclusiveTUILock(dbPath)
	if !sole && inheritedAltScreen {
		// Brief grace window right after /reload in case the exec'd predecessor's fd is still closing.
		deadline := time.Now().Add(500 * time.Millisecond)
		for !sole && time.Now().Before(deadline) {
			time.Sleep(25 * time.Millisecond)
			releaseLock, sole, confirmedLock, lockOwner = acquireExclusiveTUILock(dbPath)
		}
	}
	if !sole {
		if !opts.noAttach && tryAttachExistingTmux(lockOwner) {
			return windowBackend{}, errAttachedToRunning
		}
		return windowBackend{}, errors.New(formatAlreadyRunningMessage(dbPath, lockOwner))
	}

	h, err := host.Open(host.Options{
		DBPath:   dbPath,
		Isolated: isolatedInstance,
		OwnsLock: confirmedLock,
		Scoped:   opts.scopeDir != "",
		Update:   hostUpdate,
	})
	if err != nil {
		releaseLock()
		return windowBackend{}, err
	}
	return windowBackend{
		backend: h.Connect(),
		notice:  h.BridgeNotice,
		start: func() bool {
			// Recover the previous run's interrupted work and start the sub-agent sweep; only
			// the process that owns the database may (see host.StartOwnerWork).
			h.StartOwnerWork()
			// The peer listener and the phone link come back as they were (only for the
			// confirmed owner).
			return h.StartNetwork()
		},
		stopSessions:    h.StopSessions,
		markUncleanExit: h.Mgr.MarkUncleanExit,
		close: func() {
			h.Close()
			releaseLock()
		},
		done: make(chan struct{}),
	}, nil
}

// attachToServer attaches the window to the dxh server for its database. A `dxh .` window
// attaches to the same server as any other and filters to its folder.
func attachToServer(opts tuiOptions) (windowBackend, error) {
	dbPath, _, err := resolveDBPath(opts.dbPath)
	if err != nil {
		return windowBackend{}, err
	}
	c, err := dialServer(dbPath, opts.scopeDir)
	if err != nil {
		return windowBackend{}, err
	}
	return windowBackend{
		backend:         c,
		start:           func() bool { return false }, // the server runs the owner's work
		stopSessions:    func() {},                    // a /reload restarts only this window
		markUncleanExit: func() {},                    // the server's sessions keep running
		close:           func() { _ = c.Close() },
		lost:            c.Done(),
		lostErr:         c.Err,
		done:            make(chan struct{}),
	}, nil
}
