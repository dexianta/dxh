package tui

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func waitRemoteShare(t *testing.T, m *Model) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if m.remoteAgent != nil {
			if st := m.remoteAgent.Status(); st.Connected && st.ShareURL != "" {
				return st.ShareURL
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("remote control never connected")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRemoteControlComesBackAfterReloadWithSameLink(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	relay := remote.NewServer(remote.ServerConfig{})
	defer relay.Close()
	relayHTTP := httptest.NewServer(relay.Handler())
	defer relayHTTP.Close()
	if err := mgr.SetRemoteConfig(relayHTTP.URL, ""); err != nil {
		t.Fatalf("SetRemoteConfig: %v", err)
	}

	m1 := NewModel(mgr)
	m1.SetExclusiveLock(true)
	m1.executeRemoteCommand("on")
	link := waitRemoteShare(t, m1)
	m1.Close() // /reload or quit: the TUI goes away with remote control on

	// A secondary instance without exclusive lock must NOT auto-start remote control.
	mNoLock := NewModel(mgr)
	mNoLock.SetExclusiveLock(false)
	if mNoLock.remoteAutostartCmd() != nil || mNoLock.remoteAgent != nil {
		t.Fatalf("instance without exclusive lock must not auto-start remote control")
	}

	m2 := NewModel(mgr)
	m2.SetExclusiveLock(true)
	if m2.remoteAutostartCmd() == nil {
		t.Fatalf("remote control should restart on its own after a reload")
	}
	if got := waitRemoteShare(t, m2); got != link {
		t.Fatalf("link changed across reload:\n before %s\n after  %s", link, got)
	}

	// An explicit off sticks and revokes the link.
	m2.executeRemoteCommand("off")
	m3 := NewModel(mgr)
	m3.SetExclusiveLock(true)
	if m3.remoteAutostartCmd() != nil || m3.remoteAgent != nil {
		t.Fatalf("after /remote-control off, remote control must not come back on restart")
	}
	m3.executeRemoteCommand("on")
	if got := waitRemoteShare(t, m3); got == link {
		t.Fatalf("turning it back on after an explicit off should issue a new link")
	}
	m3.Close()
}
