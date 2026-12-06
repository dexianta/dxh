package bridge

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// shortSockDir returns a temp dir short enough for a unix socket path (macOS caps
// sun_path at ~104 bytes; t.TempDir() often exceeds that).
func shortSockDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "dxhb")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestStartDoesNotStealLiveBridge(t *testing.T) {
	mgr := newTestManager(t)
	sock := filepath.Join(shortSockDir(t), "bridge.sock")

	first, err := Start(mgr, sock)
	if err != nil {
		t.Fatalf("first Start: %v", err)
	}
	defer first.Close()

	second, err := Start(mgr, sock)
	if err == nil {
		second.Close()
		t.Fatalf("second Start on a live socket must fail, it took over the path")
	}
	if !errors.Is(err, ErrBridgeInUse) {
		t.Fatalf("expected ErrBridgeInUse, got %v", err)
	}

	// The first bridge must still answer.
	if _, err := NewClient(sock).ListSessions(context.Background()); err != nil {
		t.Fatalf("first bridge no longer reachable: %v", err)
	}
}

func TestCloseLeavesForeignSocketAlone(t *testing.T) {
	mgr := newTestManager(t)
	sock := filepath.Join(shortSockDir(t), "bridge.sock")

	old, err := Start(mgr, sock)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Simulate another dxh replacing the path after we started (e.g. an older dxh build
	// that removes the file unconditionally before listening).
	if err := os.Remove(sock); err != nil {
		t.Fatalf("remove: %v", err)
	}
	other, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen replacement: %v", err)
	}
	defer other.Close()

	_ = old.Close()
	if _, err := os.Lstat(sock); err != nil {
		t.Fatalf("Close unlinked a socket it does not own: %v", err)
	}
}

func TestStartReplacesStaleSocketAndCloseUnlinksOwn(t *testing.T) {
	mgr := newTestManager(t)
	sock := filepath.Join(shortSockDir(t), "bridge.sock")

	// A stale socket file nobody is accepting on.
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()

	s, err := Start(mgr, sock)
	if err != nil {
		t.Fatalf("Start over stale socket: %v", err)
	}
	if fi, err := os.Stat(sock); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 socket, got %v err %v", fi, err)
	}
	_ = s.Close()
	if _, err := os.Lstat(sock); !os.IsNotExist(err) {
		t.Fatalf("Close should unlink its own socket, stat err=%v", err)
	}
}
