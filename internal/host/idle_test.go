package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHostIdleCountsTheNetwork: an owner with nothing going on drains in one step; one whose
// peer listener is on stays, since a peer can only reach a running server.
func TestHostIdleCountsTheNetwork(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dxhi")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	h, err := Open(Options{DBPath: filepath.Join(dir, "dxh.db"), Isolated: true, OwnsLock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)

	if why := h.BusyReason(); why != "" {
		t.Fatalf("a new host is busy: %q", why)
	}
	if _, err := h.local.PeerListen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if why := h.DrainIfIdle(); !strings.Contains(why, "peer listener") {
		t.Fatalf("DrainIfIdle with the peer listener on = %q", why)
	}
	if h.Mgr.Draining() != "" {
		t.Fatal("drained with the peer listener on")
	}
	if err := h.local.PeerStopListen(); err != nil {
		t.Fatal(err)
	}
	if why := h.DrainIfIdle(); why != "" || h.Mgr.Draining() == "" {
		t.Fatalf("an idle host didn't drain: %q", why)
	}
}
