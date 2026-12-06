package tui

import (
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func newRemoteSecTestModel(t *testing.T) *Model {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })
	m := NewModel(mgr)
	t.Cleanup(m.Close)
	m.width = 120
	m.height = 42
	return m
}

func TestRemotePanelShowsPlainLANWarning(t *testing.T) {
	m := newRemoteSecTestModel(t)
	m.remoteStatus = remote.AgentStatus{
		Active: true, Connected: true, LocalMode: true,
		ServerURL: "http://192.168.1.5:4000",
		ShareURL:  "http://192.168.1.5:4000/r/abcdefgh#secret",
		Warning:   "Local mode is serving plain HTTP on LAN address 192.168.1.5 — prefer Tailscale",
	}
	view := stripANSI(strings.Join(m.renderInlineRemotePanel(120), "\n"))
	if !strings.Contains(view, "⚠ Local mode is serving plain HTTP") || !strings.Contains(view, "Tailscale") {
		t.Fatalf("expected the plain-LAN warning in the remote panel, got:\n%s", view)
	}
}
