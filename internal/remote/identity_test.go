package remote

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestRemoteLinkSurvivesHostRestart(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	defer mgr.Close()

	srv := NewServer(ServerConfig{})
	defer srv.Close()
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	var mu sync.Mutex
	var saved Identity
	start := func(id Identity) *Agent {
		t.Helper()
		a, err := StartAgent(mgr, AgentConfig{ServerURL: httpSrv.URL, Identity: id, OnIdentity: func(i Identity) error {
			mu.Lock()
			saved = i
			mu.Unlock()
			return nil
		}})
		if err != nil {
			t.Fatalf("StartAgent: %v", err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for !(a.Status().Connected && a.Status().ShareURL != "") {
			if time.Now().After(deadline) {
				t.Fatalf("agent never registered: %+v", a.Status())
			}
			time.Sleep(20 * time.Millisecond)
		}
		return a
	}

	a1 := start(Identity{})
	url1 := a1.Status().ShareURL
	a1.Stop() // /reload: the process goes away

	mu.Lock()
	id := saved
	mu.Unlock()
	if id.TunnelID == "" || id.ClientSecret == "" || id.ReconnectSecret == "" {
		t.Fatalf("identity not persisted: %+v", id)
	}
	a2 := start(id)
	defer a2.Stop()
	if url2 := a2.Status().ShareURL; url2 != url1 {
		t.Fatalf("share link changed across restart:\n before %s\n after  %s", url1, url2)
	}

	// The phone's saved link from before the restart works.
	tunnelID, secret := parseShareURL(t, url1)
	clientWS := strings.Replace(httpSrv.URL, "http://", "ws://", 1) + "/ws/client?tunnel="
	auth := func(tid, tok string) ClientEnvelope {
		t.Helper()
		c, _, err := websocket.Dial(context.Background(), clientWS+tid, nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer c.CloseNow()
		_ = writeWSJSON(context.Background(), c, ClientEnvelope{Type: "auth", Token: tok})
		return readClientEnvelope(t, c, 3*time.Second)
	}
	if env := auth(tunnelID, DeriveRelayAuthToken(secret)); env.Type != "auth_ok" || !env.Online {
		t.Fatalf("old link should reconnect after restart, got %+v", env)
	}
	// Cached pre-upgrade PWA sending raw secret stays compatible during rolling upgrades,
	// while the relay itself only ever stores the HMAC-derived token (never the raw secret).
	if env := auth(tunnelID, secret); env.Type != "auth_ok" || !env.Online {
		t.Fatalf("cached PWA raw secret should remain backward-compatible, got %+v", env)
	}
	srv.mu.Lock()
	stored := srv.tunnels[tunnelID].clientSecret
	srv.mu.Unlock()
	if stored == secret || stored != DeriveRelayAuthToken(secret) {
		t.Fatalf("relay must store HMAC-derived token, not raw secret")
	}
	// Wrong secret on a live tunnel = revoked (final); unknown tunnel = host offline (retry).
	if env := auth(tunnelID, "wrong-secret"); env.Type != "auth_err" || !strings.Contains(env.Error, "revoked") {
		t.Fatalf("expected a 'revoked' auth error for a bad secret, got %+v", env)
	}
	if env := auth("no-such-tunnel", secret); env.Type != "auth_err" || !strings.Contains(env.Error, "offline") {
		t.Fatalf("expected an 'offline' auth error for an unknown tunnel, got %+v", env)
	}
}

func TestTunnelConflictNeverSilentlyRekeys(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	defer mgr.Close()
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	holder, err := StartAgent(mgr, AgentConfig{ServerURL: httpSrv.URL})
	if err != nil {
		t.Fatalf("StartAgent holder: %v", err)
	}
	defer holder.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for !holder.Status().Connected {
		if time.Now().After(deadline) {
			t.Fatalf("holder never registered")
		}
		time.Sleep(20 * time.Millisecond)
	}
	held := holder.CurrentIdentity()

	// A host whose saved identity names the same tunnel but has a different reconnect secret.
	var rekeyed []Identity
	var mu sync.Mutex
	b, err := StartAgent(mgr, AgentConfig{ServerURL: httpSrv.URL,
		Identity: Identity{TunnelID: held.TunnelID, ClientSecret: "phone-secret-b", ReconnectSecret: "other-reconnect-secret"},
		OnIdentity: func(i Identity) error {
			mu.Lock()
			rekeyed = append(rekeyed, i)
			mu.Unlock()
			return nil
		}})
	if err != nil {
		t.Fatalf("StartAgent b: %v", err)
	}
	defer b.Stop()
	deadline = time.Now().Add(3 * time.Second)
	for !strings.Contains(b.Status().LastError, "held by another host") {
		if time.Now().After(deadline) {
			t.Fatalf("conflict should be surfaced, status=%+v", b.Status())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := b.CurrentIdentity(); got.TunnelID != held.TunnelID || got.ReconnectSecret != "other-reconnect-secret" {
		t.Fatalf("identity must not change behind the user's back: %+v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, i := range rekeyed {
		if i.TunnelID != held.TunnelID {
			t.Fatalf("a different tunnel ID was persisted without the user asking: %+v", i)
		}
	}
}
