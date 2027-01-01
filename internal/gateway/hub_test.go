package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func waitFor(t *testing.T, fn func() bool) {
	t.Helper()
	until := time.Now().Add(6 * time.Second)
	for !fn() {
		if time.Now().After(until) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (p *portal) dial(c *http.Cookie, host, origin string, status int) *websocket.Conn {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.t.Context(), 4*time.Second)
	defer cancel()
	h := http.Header{"Origin": {origin}}
	if c != nil {
		h.Set("Cookie", c.String())
	}
	conn, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(p.url, "http")+"/ws/gateway/client?host="+host, &websocket.DialOptions{HTTPHeader: h})
	if status != 101 {
		if conn != nil {
			conn.CloseNow()
		}
		if err == nil || res == nil || res.StatusCode != status {
			p.t.Fatalf("expected HTTP %d: %v", status, err)
		}
		return nil
	}
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { conn.CloseNow() })
	conn.SetReadLimit(remote.MaxHostFrameBytes)
	var first remote.ClientEnvelope
	if err := wsjson.Read(ctx, conn, &first); err != nil || first.Type != "authed" || first.TunnelID != host || !first.HostOnline || !first.Online || first.HostName != "Laptop" {
		p.t.Fatalf("expected authed before any state, got %q for %q (%v)", first.Type, first.HostName, err)
	}
	return conn
}

func readType(t *testing.T, c *websocket.Conn, typ string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		var env remote.ClientEnvelope
		if err := wsjson.Read(ctx, c, &env); err != nil {
			t.Fatal(typ, err)
		}
		if env.Type == typ {
			return
		}
	}
}

func revoked(t *testing.T, c *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	for {
		var env remote.ClientEnvelope
		if err := wsjson.Read(ctx, c, &env); err != nil {
			t.Fatal("missing revoked frame", err)
		}
		if env.Type != "revoked" {
			continue
		}
		if env.Reason == "" {
			t.Fatal("missing revocation reason")
		}
		if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
			t.Fatal("expected normal close after revoked", err)
		}
		return
	}
}

func kicked(t *testing.T, c *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	for {
		var env remote.ClientEnvelope
		if err := wsjson.Read(ctx, c, &env); err != nil {
			if ctx.Err() != nil {
				t.Fatal("socket still open")
			}
			return
		}
		if env.Type == "revoked" {
			t.Fatal("unexpected revocation on transient disconnect")
		}
	}
}

func (p *portal) enroll(email string) Enrollment {
	p.t.Helper()
	raw, err := p.store.EnrollToken(email, "Laptop", time.Hour)
	if err != nil {
		p.t.Fatal(err)
	}
	body := fmt.Sprintf(`{"token":%q,"host_name":"local","dxh_version":"v1"}`, raw)
	w := p.check(hostsPath+"/join", body, nil, 200)
	var e Enrollment
	if err = json.Unmarshal(w.Body.Bytes(), &e); err != nil || !regexp.MustCompile(`^gw_[a-f0-9]{12}$`).MatchString(e.HostID) || e.UserEmail != email || e.HostName != "Laptop" || !strings.HasPrefix(e.HostSecret, "dxgh_") {
		p.t.Fatal("invalid enrollment")
	}
	p.check(hostsPath+"/join", body, nil, 401)
	return e
}

func TestAgentEndToEnd(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := setup(t, Config{})
	c := p.signIn(alice)
	if c.Name != "dxh-gw-session" || c.Secure {
		t.Fatal("incorrect dev cookie")
	}
	if s := strings.TrimSpace(p.check(hostsPath, "", c, 200).Body.String()); s != "[]" {
		t.Fatal(s)
	}
	p.check(hostsPath, "", nil, 401)
	a := p.enroll(alice)
	bob := "bob@example.org"
	b := p.enroll(bob)
	other := p.signIn(bob)
	admin, err := OpenStore(p.cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	st, err := store.Open(t.TempDir() + "/dxh.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	start := func(e Enrollment) *remote.Agent {
		agent, err := remote.StartAgent(mgr, remote.AgentConfig{ServerURL: p.url, HostToken: e.HostSecret, DirectTLS: &remote.DirectTLSConfig{}})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool { return agent.Status().Connected })
		status := agent.Status()
		if status.GatewayURL != p.url || status.ShareURL != "" || status.DirectURL != "" || status.WorkspaceURL != "" || agent.RelayPeerHubActive() {
			t.Fatal("personal sharing enabled")
		}
		return agent
	}
	hostA := start(a)
	defer hostA.Stop()
	hostB := start(b)
	defer hostB.Stop()
	var hosts []Host
	data := p.check(hostsPath, "", c, 200).Body.Bytes()
	if json.Unmarshal(data, &hosts) != nil || len(hosts) != 1 || hosts[0].ID != a.HostID || !hosts[0].Online || hosts[0].LastSeen == 0 || hosts[0].Version == "" || strings.Contains(string(data), "secret") {
		t.Fatalf("host list %s", data)
	}
	p.dial(c, b.HostID, p.url, 403)
	p.dial(other, a.HostID, p.url, 403)
	p.dial(c, a.HostID, "https://evil.example.org", 403)
	p.dial(nil, a.HostID, p.url, 401)
	client := p.dial(c, a.HostID, p.url, 101)
	readType(t, client, "state_sync")
	if err = wsjson.Write(t.Context(), client, remote.ClientEnvelope{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	readType(t, client, "pong")
	c2 := p.signIn(alice)
	keep := p.dial(c2, a.HostID, p.url, 101)
	readType(t, keep, "state_sync")
	p.check("/api/gateway/auth/logout", "{}", c, 200)
	revoked(t, client)
	p.dial(c, a.HostID, p.url, 401)
	waitFor(t, func() bool { return hostA.Status().ClientCount == 1 })
	if err = wsjson.Write(t.Context(), keep, remote.ClientEnvelope{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	readType(t, keep, "pong")
	bClient := p.dial(other, b.HostID, p.url, 101)
	readType(t, bClient, "state_sync")
	// No HTTP requests or explicit sync until both sockets are kicked.
	if err = admin.ChangeUser(alice, "disable"); err != nil {
		t.Fatal(err)
	}
	if err = admin.RevokeHost(b.HostID); err != nil {
		t.Fatal(err)
	}
	revoked(t, keep)
	revoked(t, bClient)
	waitFor(t, func() bool { return !hostA.Status().Connected && !hostB.Status().Connected })
	p.dial(c2, a.HostID, p.url, 401)
	p.dial(other, b.HostID, p.url, 403)
	for _, e := range []Enrollment{a, b} {
		_, res, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(p.url, "http")+"/ws/host", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + e.HostSecret}}})
		if err == nil || res == nil || res.StatusCode != 401 {
			t.Fatal("host reconnect accepted", err)
		}
	}
	if err = admin.ChangeUser(alice, "enable"); err != nil {
		t.Fatal(err)
	}
	p.check(hostsPath, "", c2, 401)
}

func TestGatewayURL(t *testing.T) {
	t.Setenv(remote.InsecureRelayEnv, "1")
	for _, u := range []string{"http://100.64.1.1", "http://host.ts.net", "http://other.example.org"} {
		if remote.CheckGatewayURL(u, false) == nil || remote.CheckGatewayURL(u, true) != nil {
			t.Fatal(u)
		}
	}
}

func TestHostReplacementAndRevocation(t *testing.T) {
	p := setup(t, Config{})
	e := p.enroll(alice)
	cookie := p.signIn(alice)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	connect := func() *websocket.Conn {
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(p.url, "http")+"/ws/host", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + e.HostSecret}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		if err = wsjson.Write(ctx, conn, remote.HostEnvelope{Type: "register", Protocol: remote.ProtocolVersion, TunnelID: "wrong_id"}); err != nil {
			t.Fatal(err)
		}
		var reg remote.HostEnvelope
		if err = wsjson.Read(ctx, conn, &reg); err != nil || reg.TunnelID != e.HostID || reg.Type != "registered" || reg.PeerHub || reg.ShareURL != "" {
			t.Fatal(reg, err)
		}
		return conn
	}
	old := connect()
	browser := p.dial(cookie, e.HostID, p.url, 101)
	readType(t, old, "client_joined")
	next := connect()
	kicked(t, old)
	kicked(t, browser)
	browser = p.dial(cookie, e.HostID, p.url, 101)
	var joined remote.HostEnvelope
	if err := wsjson.Read(ctx, next, &joined); err != nil || joined.Type != "client_joined" || joined.ClientCount != 1 || joined.ClientID == "" || joined.E2E {
		t.Fatal(joined, err)
	}
	users, err := p.store.Users()
	if err != nil || len(users) != 1 {
		t.Fatal(err)
	}
	if err = p.RevokeUser(users[0].ID); err != nil {
		t.Fatal(err)
	}
	kicked(t, next)
	revoked(t, browser)
	p.check(hostsPath, "", cookie, 401)
	next = connect()
	browser = p.dial(p.signIn(alice), e.HostID, p.url, 101)
	readType(t, next, "client_joined")
	if err = p.RevokeHost(e.HostID); err != nil {
		t.Fatal(err)
	}
	kicked(t, next)
	revoked(t, browser)
	if _, err = remote.ProbeServer(ctx, p.url, e.HostSecret, false); err == nil {
		t.Fatal("credential still valid")
	}
}

func TestOutOfBandRevocationOnRequest(t *testing.T) {
	p := setup(t, Config{})
	e := p.enroll(alice)
	cookie := p.signIn(alice)
	admin, err := OpenStore(p.cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	conn, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(p.url, "http")+"/ws/host", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + e.HostSecret}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err = wsjson.Write(t.Context(), conn, remote.HostEnvelope{Type: "register", Protocol: remote.ProtocolVersion}); err != nil {
		t.Fatal(err)
	}
	readType(t, conn, "registered")
	client := p.dial(cookie, e.HostID, p.url, 101)
	readType(t, conn, "client_joined")
	if err = client.Close(websocket.StatusNormalClosure, "done"); err != nil {
		t.Fatal(err)
	}
	readType(t, conn, "client_left")
	client = p.dial(cookie, e.HostID, p.url, 101)
	readType(t, conn, "client_joined")
	if _, err = admin.db.Exec("UPDATE gateway_sessions SET expires_at=0 WHERE token_hash=?", hash(cookie.Value)); err != nil {
		t.Fatal(err)
	}
	p.Sync()
	revoked(t, client)
	readType(t, conn, "client_left")
	cookie = p.signIn(alice)
	client = p.dial(cookie, e.HostID, p.url, 101)
	readType(t, conn, "client_joined")
	if err = admin.ChangeUser(alice, "revoke"); err != nil {
		t.Fatal(err)
	}
	p.check(hostsPath, "", cookie, 401)
	p.mu.Lock()
	count := len(p.online[e.HostID].clients)
	p.mu.Unlock()
	if count != 0 {
		t.Fatal("request did not sync revocation")
	}
	revoked(t, client)
	readType(t, conn, "client_left")
	if err = admin.RevokeHost(e.HostID); err != nil {
		t.Fatal(err)
	}
	p.Sync()
	kicked(t, conn)
}

func TestHostWriterDepartureOrder(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(fmt.Sprintf("revoked=%t", revoke), func(t *testing.T) {
			p := setup(t, Config{})
			cookie := p.signIn(alice)
			raw, err := p.store.EnrollSharedToken("Laptop", time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			e, err := p.store.joinShared(raw, "", "")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			host, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(p.url, "http")+"/ws/host", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + e.HostSecret}}})
			if err != nil {
				t.Fatal(err)
			}
			defer host.CloseNow()
			if err := wsjson.Write(ctx, host, remote.HostEnvelope{Type: "register", Protocol: remote.ProtocolVersion, MultiUserWork: true, Harnesses: []core.Harness{core.HarnessWork}}); err != nil {
				t.Fatal(err)
			}
			readType(t, host, "registered")
			client := p.dial(cookie, e.HostID, p.url, 101)
			var joined remote.HostEnvelope
			if err := wsjson.Read(ctx, host, &joined); err != nil || joined.Type != "client_joined" {
				t.Fatal(joined, err)
			}

			// Block the real writer after a marker, before it can select either queue.
			resume := make(chan struct{})
			p.mu.Lock()
			h := p.online[e.HostID]
			c := h.clients[joined.ClientID]
			h.sendWithHook([]byte(`{"type":"marker"}`), func() {
				select {
				case <-resume:
				case <-ctx.Done():
				}
			})
			p.mu.Unlock()
			readType(t, host, "marker")
			const cmd = `{"type":"command","text":"hello"}`
			if err := client.Write(ctx, websocket.MessageText, []byte(cmd)); err != nil {
				t.Fatal(err)
			}
			waitFor(t, func() bool { return len(h.out) == 1 })
			first, second := "relay", "client_left"
			if revoke {
				if err := p.RevokeSession(c.sid); err != nil {
					t.Fatal(err)
				}
				first, second = second, first
			} else {
				client.CloseNow()
			}
			waitFor(t, func() bool {
				p.mu.Lock()
				defer p.mu.Unlock()
				return h.clients[joined.ClientID] == nil
			})
			close(resume)
			for _, want := range []string{first, second} {
				var got remote.HostEnvelope
				if err := wsjson.Read(ctx, host, &got); err != nil || got.Type != want || got.ClientID != joined.ClientID {
					t.Fatalf("want %s, got %+v (%v)", want, got, err)
				}
				if got.Type == "relay" && string(got.Payload) != cmd {
					t.Fatalf("unexpected payload %s", got.Payload)
				}
			}
		})
	}
}
