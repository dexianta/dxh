package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/bridge"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestStartBridgeFallsBackToPrivateSocketWhenOwned(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "dxhm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "bridge.sock")

	newMgr := func() *manager.Manager {
		st, err := store.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		m, err := manager.New(st, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		return m
	}

	first, notice := startBridge(newMgr(), sock)
	if first == nil || notice != "" || first.SocketPath() != sock {
		t.Fatalf("first bridge: srv=%v notice=%q", first, notice)
	}
	defer first.Close()

	second, notice := startBridge(newMgr(), sock)
	if second == nil {
		t.Fatalf("expected private fallback bridge, notice=%q", notice)
	}
	defer second.Close()
	if second.SocketPath() != bridge.PrivateSocketPath(sock, os.Getpid()) {
		t.Fatalf("unexpected fallback path %q", second.SocketPath())
	}
	if !strings.Contains(notice, "Another dxh owns") {
		t.Fatalf("expected a notice about the owned socket, got %q", notice)
	}
	_ = second.Close()
	if _, err := os.Lstat(sock); err != nil {
		t.Fatalf("shared socket must survive the second instance: %v", err)
	}
}
