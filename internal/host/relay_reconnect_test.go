package host

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func TestPinnedWindowRetriesRelayRosterGap(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	wait := func(what string, ready func() bool) {
		t.Helper()
		for !ready() {
			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %s", what)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}

	// Control registration and roster delivery separately. Serve the actual
	// peer window protocol over each relay tunnel the agent opens.
	target := Wrap(newTestManager(t), WrapOptions{OwnsLock: true})
	defer target.StopNetwork()
	srv := target.peerHandlerForRelay()
	if srv == nil {
		t.Fatal("no peer server")
	}
	ref := backend.PeerRef{Name: "mini", ID: "relay:target1", URL: peer.FormatRelayPeerURL("target1")}
	registrations := make(chan *websocket.Conn)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/host", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var reg remote.HostEnvelope
		if wsjson.Read(ctx, conn, &reg) != nil || reg.Type != "register" {
			return
		}
		select {
		case registrations <- conn:
		case <-ctx.Done():
			return
		}
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/ws/peer-tunnel", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("target") != "target1" {
			t.Error("window changed relay target")
			http.Error(w, "wrong target", http.StatusForbidden)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		srv.ServeRelayConn(ctx, websocket.NetConn(ctx, conn, websocket.MessageBinary), "relay:source1", "laptop")
	})
	relay := httptest.NewServer(mux)
	defer relay.Close()
	local := Wrap(newTestManager(t), WrapOptions{OwnsLock: true})
	defer local.StopNetwork()
	if err := local.Store().CreatePeer(store.PeerRecord{ID: "direct", Name: ref.Name, URL: "http://127.0.0.1:1", OutboundToken: "unused"}); err != nil {
		t.Fatal(err)
	}
	if err := local.RemoteStart(relay.URL, "relay-token", ""); err != nil {
		t.Fatal(err)
	}
	register := func() *websocket.Conn {
		t.Helper()
		select {
		case c := <-registrations:
			if err := wsjson.Write(ctx, c, remote.HostEnvelope{Type: "registered", TunnelID: "source1", PeerHub: true, BridgeSecret: "bridge"}); err != nil {
				t.Fatal(err)
			}
			wait("registration", func() bool { return local.RemoteState().HubActive })
			return c
		case <-ctx.Done():
			t.Fatal("agent did not register")
			return nil
		}
	}
	roster := func(c *websocket.Conn, peers ...remote.RelayPeerInfo) {
		t.Helper()
		if err := wsjson.Write(ctx, c, remote.HostEnvelope{Type: "peers_update", Peers: peers}); err != nil {
			t.Fatal(err)
		}
		wait("roster", func() bool { return len(local.RemoteState().Peers) == len(peers) })
	}
	control := register()
	mini := remote.RelayPeerInfo{TunnelID: "target1", PeerID: ref.ID, Name: ref.Name}
	roster(control, mini)

	dir, err := os.MkdirTemp("/tmp", "dxh-rr-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "server.sock")
	ln, err := backend.ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	proxy := backend.NewServer(backend.ServerOptions{PeerWindow: func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("peer_id") != ref.ID || q.Get("peer_url") != ref.URL {
			t.Error("redial lost the original pin")
		}
		attempts.Add(1)
		local.ProxyPeerWindow(w, r)
	}})
	go func() { _ = proxy.Serve(ln) }()
	defer proxy.Close()
	hello := backend.Hello{DxhVersion: core.Version}
	window, _, err := backend.DialPeerProxy(ctx, path, ref, hello)
	if err != nil {
		t.Fatal(err)
	}
	defer window.Close()

	control.CloseNow()
	wait("offline retry", func() bool { return !local.RemoteState().Status.Connected && attempts.Load() >= 2 })
	checkStatus := func(want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/peer-window?peer_id="+ref.ID+"&peer_url="+ref.URL+"&peer_name=mini", nil)
		w := httptest.NewRecorder()
		local.ProxyPeerWindow(w, req)
		if w.Code != want {
			t.Fatalf("want HTTP %d, got %d: %s", want, w.Code, w.Body)
		}
	}
	checkStatus(http.StatusServiceUnavailable)
	control = register()
	checkStatus(http.StatusServiceUnavailable)
	before := attempts.Load()
	wait("retry before roster", func() bool { return attempts.Load() > before })
	mini.Name = "renamed"
	roster(control, mini)
	wait("window recovery", func() bool {
		_, cut := window.Reconnecting()
		if window.Err() != nil {
			t.Fatalf("window stopped retrying: %v", window.Err())
		}
		return !cut
	})

	// An authoritative empty roster really does remove the pinned peer.
	roster(control)
	checkStatus(http.StatusGone)
	_, _, err = backend.DialPeerProxy(ctx, path, ref, hello)
	var refused *backend.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("expected permanent refusal after removal, got %v", err)
	}
}
