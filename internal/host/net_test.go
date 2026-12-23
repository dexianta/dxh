package host

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func newTestManager(t *testing.T) *manager.Manager {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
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

// TestRemoteIdentityAdoptsLegacyAndRevokesAll: an identity an older version saved per relay URL
// is adopted (this URL's first, else the most recent), and an explicit off forgets every one,
// so a revoked link can't come back.
func TestRemoteIdentityAdoptsLegacyAndRevokesAll(t *testing.T) {
	mgr := newTestManager(t)
	n := newNetwork(mgr, true, nil, nil, nil, nil)
	save := func(key, tunnel string) {
		b, _ := json.Marshal(remote.Identity{TunnelID: tunnel, ClientSecret: "secret-" + tunnel, ReconnectSecret: "re-" + tunnel})
		if err := mgr.SaveSetting(key, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	save(remoteIdentityPrefix+"https://old.example", "tunnel-old")
	time.Sleep(2 * time.Millisecond)
	save(remoteIdentityPrefix+"https://newest.example", "tunnel-newest")

	if id, key := n.loadRemoteIdentity("https://old.example"); id.TunnelID != "tunnel-old" || key != remoteIdentityPrefix+"relay" {
		t.Fatalf("this URL's own legacy identity should be adopted under the shared key, got %+v %s", id, key)
	}
	if id, _ := n.loadRemoteIdentity("https://elsewhere.example"); id.TunnelID != "tunnel-old" {
		t.Fatalf("once adopted, every relay shares the identity, got %+v", id)
	}

	_ = mgr.SaveSetting(remoteIdentityPrefix+"relay", "")
	if id, _ := n.loadRemoteIdentity("https://elsewhere.example"); id.TunnelID != "tunnel-newest" {
		t.Fatalf("with no identity for this URL, the most recent legacy one should be adopted, got %+v", id)
	}

	n.forgetRemoteIdentity(false)
	if id, _ := n.loadRemoteIdentity("https://old.example"); id.TunnelID != "" {
		t.Fatalf("after an explicit off no identity should come back, got %+v", id)
	}
	save(remoteIdentityPrefix+"local", "tunnel-local")
	if id, key := n.loadRemoteIdentity(""); id.TunnelID != "tunnel-local" || key != remoteIdentityPrefix+"local" {
		t.Fatalf("local mode keeps its own identity, got %+v %s", id, key)
	}
}

// TestPeerEntriesAndPinnedRefs: a live relay peer and a saved direct peer with the same name both
// stay reachable ("mini" and "mini-direct"), entries carry no credentials, and a ref pinned to the
// relay peer never lands on the direct one after the relay peer leaves and the name frees up.
func TestPeerEntriesAndPinnedRefs(t *testing.T) {
	mgr := newTestManager(t)
	l := Wrap(mgr, WrapOptions{OwnsLock: true})
	defer l.StopNetwork()
	if err := mgr.Store().CreatePeer(store.PeerRecord{ID: "p_direct", Name: "mini", URL: "http://100.64.1.2:8790", OutboundToken: "tok-direct"}); err != nil {
		t.Fatal(err)
	}
	l.SetRelayPeersForTest([]remote.RelayPeerInfo{{TunnelID: "tun1", PeerID: "p_relay", Name: "Mini", DXHVersion: "v0.3.0"}})

	entries := l.PeerEntries()
	if len(entries) != 2 {
		t.Fatalf("want relay + direct entries, got %+v", entries)
	}
	relay, direct := entries[0], entries[1]
	if relay.Name != "mini" || !relay.ViaRelay || relay.URL != peer.FormatRelayPeerURL("tun1") || !relay.ShadowsDirect || relay.Version != "0.3.0" {
		t.Fatalf("relay entry: %+v", relay)
	}
	if direct.Name != "mini-direct" || direct.ViaRelay || direct.StorageName != "mini" || direct.ID != "p_direct" {
		t.Fatalf("direct entry: %+v", direct)
	}
	if raw, _ := json.Marshal(entries); strings.Contains(string(raw), "tok-direct") {
		t.Fatal("peer entries must not carry credentials")
	}

	pinned := relay.Ref()
	if p, err := l.resolveRef(pinned); err != nil || p.ID != "p_relay" {
		t.Fatalf("pinned relay ref should resolve to the relay peer, got %+v %v", p, err)
	}
	// The relay peer leaves: "mini" now names the saved direct peer.
	l.SetRelayPeersForTest(nil)
	if p, err := l.resolveRef(backend.PeerRef{Name: "mini"}); err != nil || p.ID != "p_direct" {
		t.Fatalf("by name, mini should now be the direct peer, got %+v %v", p, err)
	}
	if p, err := l.resolveRef(pinned); err == nil {
		t.Fatalf("a pinned ref must not divert to another peer, got %+v", p)
	}
}

// TestAutostartNeedsTheLock: the phone link comes back only for the database's
// confirmed owner.
func TestAutostartNeedsTheLock(t *testing.T) {
	mgr := newTestManager(t)
	if err := mgr.SaveSetting(remoteAutostartKey, "local:127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	noLock := Wrap(mgr, WrapOptions{})
	defer noLock.StopNetwork()
	if noLock.Autostart() || noLock.RemoteState().Running {
		t.Fatal("a host without the lock must not resume the phone link")
	}
	task, err := mgr.CreateTask("newest", "claude", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner := Wrap(mgr, WrapOptions{OwnsLock: true})
	defer owner.StopNetwork()
	if !owner.Autostart() || !owner.RemoteState().Running {
		t.Fatal("the owner should resume the phone link")
	}
	// No window has said which session it has open yet: the phone opens on the newest.
	owner.network.mu.Lock()
	open := owner.network.openTask
	owner.network.mu.Unlock()
	if open != task.ID {
		t.Fatalf("phone's default session = %q, want the newest %q", open, task.ID)
	}
}

// TestSetOpenTaskReachesThePhone: the session a window has open is where the phone link opens.
func TestSetOpenTaskReachesThePhone(t *testing.T) {
	mgr := newTestManager(t)
	l := Wrap(mgr, WrapOptions{OwnsLock: true})
	defer l.StopNetwork()
	l.Connect().SetOpenTask("task-1")
	l.network.mu.Lock()
	got := l.network.openTask
	l.network.mu.Unlock()
	if got != "task-1" {
		t.Fatalf("open task = %q", got)
	}
}

// Two windows replacing a phone link must leave only one listener, and closing
// the host must also prevent delayed calls from bringing it back.
func TestConcurrentPhoneReplacement(t *testing.T) {
	l := Wrap(newTestManager(t), WrapOptions{OwnsLock: true})
	defer l.StopNetwork()
	dial := envServer(t, l)
	a, b := dial(nil), dial(nil)
	var addrs []string
	var listeners []net.Listener
	for range 2 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listeners = append(listeners, ln)
		addrs = append(addrs, ln.Addr().String())
	}
	for _, ln := range listeners {
		ln.Close()
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	for i, c := range []*backend.Client{a, b} {
		go func() { <-start; done <- c.RemoteStart("", "", addrs[i]) }()
	}
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if err := a.RemoteStop(false); err != nil {
		t.Fatal(err)
	}
	for _, addr := range addrs {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatalf("listener left behind at %s: %v", addr, err)
		}
		ln.Close()
	}
	l.StopNetwork()
	if err := b.RemoteStart("", "", "127.0.0.1:0"); err == nil {
		t.Fatal("started a phone link after shutdown")
	}
}

func TestLocalPeerIdentityTracksOSHostname(t *testing.T) {
	mgr := newTestManager(t)
	if err := mgr.Store().SetSetting(settingPeerName, "stale-old-hostname"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	n := newNetwork(mgr, true, nil, nil, nil, nil)
	_, got := n.localPeerIdentity()
	host, err := os.Hostname()
	if err != nil || host == "" {
		t.Skip("os.Hostname unavailable")
	}
	want := peer.SanitizePeerName(host)
	if got != want {
		t.Fatalf("localPeerIdentity() = %q, want live hostname %q (must not stay frozen on stale saved name)", got, want)
	}
	if saved := mgr.Setting(settingPeerName); saved != want {
		t.Fatalf("saved peer_name = %q, want %q", saved, want)
	}
}
