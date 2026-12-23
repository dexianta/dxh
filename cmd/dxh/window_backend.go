package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/tui"
)

// windowBackend is what a window runs on: the dxh server it attached to.
type windowBackend struct {
	backend    backend.Backend
	peerDialer tui.PeerDialer
	close      func()
	// lost is closed if the server goes away for good; lostErr says why.
	lost    <-chan struct{}
	lostErr func() error
	// done is closed when the window's program ends.
	done chan struct{}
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
	started := time.Now()
	// A read that fails shows in the window as empty state; leave a trace of why. Being cut off
	// isn't logged per call: the window shows it, and polls would log it several times a tick.
	c.OnError(func(method string, err error) {
		if backend.IsConnectionError(err) {
			return
		}
		core.LogWarn("dxh server call failed", "method", method, "err", err)
	})
	sockPath := serverSocketPath(dbPath)
	return windowBackend{
		backend: c,
		peerDialer: func(ctx context.Context, target backend.PeerRef) (backend.Backend, backend.Welcome, func(), error) {
			rc, w, err := backend.DialPeerProxy(ctx, sockPath, target, backend.Hello{DxhVersion: core.Version})
			if err != nil {
				return nil, backend.Welcome{}, nil, err
			}
			rc.OnError(func(method string, err error) {
				if backend.IsConnectionError(err) {
					return
				}
				core.LogWarn("remote host call failed", "host", target.Name, "method", method, "err", err)
			})
			return rc, w, func() { _ = rc.Close() }, nil
		},
		close: func() {
			writeCallStats(c, started)
			_ = c.Close()
		},
		lost:    c.Done(), // only for good: a dropped connection reconnects by itself
		lostErr: c.Err,
		done:    make(chan struct{}),
	}, nil
}

// writeCallStats writes what the window's calls cost, by method, to the file DXH_SERVER_STATS
// names (for measuring reads over the socket, docs/server.md §7.3). Unset, it does nothing.
func writeCallStats(c *backend.Client, started time.Time) {
	path := os.Getenv("DXH_SERVER_STATS")
	if path == "" {
		return
	}
	secs := time.Since(started).Seconds()
	stats := c.Stats()
	names := make([]string, 0, len(stats))
	for name := range stats {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return stats[names[i]].Bytes > stats[names[j]].Bytes })
	var b strings.Builder
	fmt.Fprintf(&b, "window ran %.1fs\n%-34s %8s %8s %10s %12s %10s\n", secs, "method", "calls", "cached", "calls/s", "bytes", "KB/s")
	for _, name := range names {
		st := stats[name]
		fmt.Fprintf(&b, "%-34s %8d %8d %10.1f %12d %10.1f\n", name, st.Calls, st.Hits, float64(st.Calls)/secs, st.Bytes, float64(st.Bytes)/secs/1024)
	}
	_ = os.WriteFile(path, []byte(b.String()), 0o600)
}
