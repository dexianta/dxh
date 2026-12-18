package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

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

// TestReloadKeepsConnectedPhoneAttachedAndSkipsHMACProbe verifies that /update and /reload
// (Model.Close() followed by remoteAutostartCmd()) keep the relay tunnel in DisconnectGrace
// so connected phones stay attached (host_status offline -> online without a revoked disconnect),
// skip the redundant /api/host/check probe on restart, and still revoke on explicit /remote off.
func TestReloadKeepsConnectedPhoneAttachedAndSkipsHMACProbe(t *testing.T) {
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

	var hostCheckHits atomic.Int32
	relay := remote.NewServer(remote.ServerConfig{})
	defer relay.Close()
	relayHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/host/check" {
			hostCheckHits.Add(1)
		}
		relay.Handler().ServeHTTP(w, r)
	}))
	defer relayHTTP.Close()
	if err := mgr.SetRemoteConfig(relayHTTP.URL, ""); err != nil {
		t.Fatalf("SetRemoteConfig: %v", err)
	}

	m1 := NewModel(mgr)
	m1.SetExclusiveLock(true)
	m1.executeRemoteCommand("on")
	waitRemoteShare(t, m1)
	id1 := m1.remoteAgent.CurrentIdentity()
	if id1.HMACRelayURL != relayHTTP.URL {
		t.Fatalf("expected persisted HMACRelayURL=%q, got %q", relayHTTP.URL, id1.HMACRelayURL)
	}

	// Connect a phone client WebSocket to the relay.
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/ws/client?tunnel=" + id1.TunnelID
	phoneConn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial phone WS: %v", err)
	}
	defer phoneConn.CloseNow()

	authFrame, _ := json.Marshal(remote.ClientEnvelope{
		Type:  "auth",
		Token: remote.DeriveRelayAuthToken(id1.ClientSecret),
	})
	if err := phoneConn.Write(ctx, websocket.MessageText, authFrame); err != nil {
		t.Fatalf("write auth: %v", err)
	}
	readPhone := func(wantType string, wantOnline *bool) remote.ClientEnvelope {
		t.Helper()
		for {
			_, data, err := phoneConn.Read(ctx)
			if err != nil {
				t.Fatalf("phone read while waiting for %s: %v", wantType, err)
			}
			var env remote.ClientEnvelope
			if err := json.Unmarshal(data, &env); err != nil {
				continue
			}
			if env.Type == "revoked" && wantType != "revoked" {
				t.Fatalf("phone was unexpectedly revoked during reload: reason=%q", env.Reason)
			}
			if env.Type == wantType && (wantOnline == nil || env.Online == *wantOnline) {
				return env
			}
		}
	}
	readPhone("auth_ok", nil)
	readPhone("state_sync", nil)

	hitsBeforeReload := hostCheckHits.Load()

	// Simulate /update or /reload: Close() must NOT revoke the tunnel or drop the phone socket.
	m1.Close()
	offline := false
	readPhone("host_status", &offline)

	// New dxh instance resumes immediately on the same tunnel without re-probing /api/host/check.
	m2 := NewModel(mgr)
	m2.SetExclusiveLock(true)
	if m2.remoteAutostartCmd() == nil {
		t.Fatalf("expected remoteAutostartCmd to resume remote control")
	}
	waitRemoteShare(t, m2)
	online := true
	readPhone("host_status", &online)
	readPhone("state_sync", nil)

	if got := hostCheckHits.Load(); got != hitsBeforeReload {
		t.Fatalf("expected reload to skip /api/host/check probe (before=%d after=%d)", hitsBeforeReload, got)
	}

	// Explicit /remote-control off MUST still revoke and notify the phone.
	m2.executeRemoteCommand("off")
	rev := readPhone("revoked", nil)
	if !strings.Contains(strings.ToLower(rev.Reason), "stopped") {
		t.Fatalf("expected stopped reason on /remote off, got %q", rev.Reason)
	}
}
