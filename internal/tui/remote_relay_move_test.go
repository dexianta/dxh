package tui

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func newRemoteMoveManager(t *testing.T) *manager.Manager {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	return mgr
}

func newTestRelay(t *testing.T) *httptest.Server {
	t.Helper()
	relay := remote.NewServer(remote.ServerConfig{})
	t.Cleanup(relay.Close)
	ts := httptest.NewServer(relay.Handler())
	t.Cleanup(ts.Close)
	return ts
}

// linkParts is a share link's tunnel and secret, and the address it's on.
func linkParts(t *testing.T, share string) (base, tunnel, secret string) {
	t.Helper()
	u, err := url.Parse(share)
	if err != nil {
		t.Fatal(err)
	}
	return u.Scheme + "://" + u.Host, strings.TrimPrefix(u.Path, "/r/"), u.Fragment
}

// TestRelayMoveKeepsThePhoneLink: moving remote control to another relay keeps the same tunnel
// and secret, so the phone's link stays valid, and a phone connected through the old relay is
// told the new address.
func TestRelayMoveKeepsThePhoneLink(t *testing.T) {
	mgr := newRemoteMoveManager(t)
	relayA, relayB := newTestRelay(t), newTestRelay(t)
	if err := mgr.SetRemoteConfig(relayA.URL, ""); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	defer m.Close()
	defer testLocal(m).StopNetwork()
	m.executeRemoteCommand("on")
	baseA, tunnel, secret := linkParts(t, waitRemoteShare(t, m))
	if baseA != relayA.URL {
		t.Fatalf("expected a link on relay A, got %s", baseA)
	}

	// A phone connected through relay A.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	phone, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(relayA.URL, "http")+"/ws/client?tunnel="+tunnel, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer phone.CloseNow()
	auth, _ := json.Marshal(map[string]any{"type": "auth", "token": remote.DeriveRelayAuthToken(secret)})
	if err := phone.Write(ctx, websocket.MessageText, auth); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]any {
		t.Helper()
		_, raw, err := phone.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var msg map[string]any
		_ = json.Unmarshal(raw, &msg)
		return msg
	}
	for msg := read(); msg["type"] != "state_sync"; msg = read() {
	}
	waitPhones(t, m, 1)

	// Move to relay B, as /remote-server B does once B checks out.
	cmd := m.handleRemoteServerProbe(remoteServerProbeMsg{serverURL: relayB.URL, saveOnSuccess: true, res: remote.ProbeResult{ServerURL: relayB.URL}})
	if cmd == nil {
		t.Fatal("moving to another relay should hand the link over")
	}
	moved := make(chan tea.Msg, 1)
	go func() { moved <- cmd() }()
	var got map[string]any
	for got = read(); got["type"] != "relay_moved"; got = read() {
	}
	if want := relayB.URL + "/r/" + tunnel + "#" + secret; got["share_url"] != want {
		t.Fatalf("phone told %v, want %s", got["share_url"], want)
	}
	m.Update(<-moved)
	baseB, tunnelB, secretB := linkParts(t, waitRemoteShare(t, m))
	if baseB != relayB.URL || tunnelB != tunnel || secretB != secret {
		t.Fatalf("after the move the link should be the same tunnel and secret on relay B, got %s %s", baseB, tunnelB)
	}
}

func waitPhones(t *testing.T, m *Model, n int) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if rs := m.mgr.RemoteState(); rs.Running && rs.Status.ClientCount >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("phone never showed as connected")
		}
	}
}
