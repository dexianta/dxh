package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func wsURLFor(ts *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(ts.URL, "http") + path
}

// dialRawHost registers a hand-rolled host on the relay and returns the conn plus the first reply.
func dialRawHost(t *testing.T, ts *httptest.Server, reg HostEnvelope) (*websocket.Conn, HostEnvelope) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURLFor(ts, "/ws/host"), nil)
	if err != nil {
		t.Fatalf("dial host: %v", err)
	}
	conn.SetReadLimit(MaxHostFrameBytes)
	reg.Type = "register"
	if err := writeWSJSON(ctx, conn, reg); err != nil {
		return conn, HostEnvelope{Type: "write_error", Error: err.Error()}
	}
	_, raw, err := conn.Read(ctx)
	if err != nil {
		return conn, HostEnvelope{Type: "read_error", Error: err.Error()}
	}
	var env HostEnvelope
	_ = json.Unmarshal(raw, &env)
	return conn, env
}

func readHostType(t *testing.T, conn *websocket.Conn, want string) HostEnvelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for host frame %q: %v", want, err)
		}
		var env HostEnvelope
		if json.Unmarshal(raw, &env) == nil && env.Type == want {
			return env
		}
	}
}

func TestRelayRejectsMalformedTunnelIDs(t *testing.T) {
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	for name, tid := range map[string]string{
		"huge":     strings.Repeat("a", 200<<10),
		"short":    "abc",
		"badchars": "has space/../x",
		"long":     strings.Repeat("x", 65),
	} {
		conn, env := dialRawHost(t, ts, HostEnvelope{TunnelID: tid, ClientSecret: "client-secret-123456", ReconnectSecret: "reconnect-secret-123456"})
		conn.CloseNow()
		if name == "huge" && env.Type != "registered" && env.Type != "error" {
			continue // dropped by the register-frame size cap before it was even parsed
		}
		if env.Type != "error" || !strings.Contains(env.Error, "invalid tunnel_id") {
			t.Fatalf("%s tunnel id: expected invalid tunnel_id error, got %+v", name, env)
		}
	}
	srv.mu.Lock()
	n := len(srv.tunnels)
	srv.mu.Unlock()
	if n != 0 {
		t.Fatalf("malformed tunnel IDs must not be registered, have %d tunnels", n)
	}

	// A well-formed host-chosen ID still works (saved identities re-claim their tunnel).
	conn, env := dialRawHost(t, ts, HostEnvelope{TunnelID: "Saved_Tunnel-01", ClientSecret: "client-secret-123456", ReconnectSecret: "reconnect-secret-123456"})
	defer conn.CloseNow()
	if env.Type != "registered" || env.TunnelID != "Saved_Tunnel-01" {
		t.Fatalf("expected valid custom tunnel id to register, got %+v", env)
	}

	// Phones asking for a malformed tunnel are refused before the WebSocket upgrade.
	_, resp, err := websocket.Dial(context.Background(), wsURLFor(ts, "/ws/client?tunnel="+strings.Repeat("z", 100)), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed client tunnel param, got resp=%v err=%v", resp, err)
	}
}

func TestRelayCapsPreAuthClientFrame(t *testing.T) {
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURLFor(ts, "/ws/client?tunnel=some-tunnel"), nil)
	if err != nil {
		t.Fatalf("dial client: %v", err)
	}
	defer conn.CloseNow()
	big, _ := json.Marshal(ClientEnvelope{Type: "auth", Token: "x", Text: strings.Repeat("A", 64<<10)})
	_ = conn.Write(ctx, websocket.MessageText, big)
	_, raw, err := conn.Read(ctx)
	if err == nil {
		t.Fatalf("expected relay to drop an oversized pre-auth frame, got reply %s", raw)
	}
	if st := websocket.CloseStatus(err); st != websocket.StatusMessageTooBig {
		t.Fatalf("expected close status %v, got %v (%v)", websocket.StatusMessageTooBig, st, err)
	}
}

func TestRelayFrameLimitsLetLargeFramesThrough(t *testing.T) {
	if MaxHostFrameBytes < MaxClientFrameBytes+(64<<10) {
		t.Fatalf("host frame limit %d must comfortably exceed client limit %d + envelope", MaxHostFrameBytes, MaxClientFrameBytes)
	}

	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	host, env := dialRawHost(t, ts, HostEnvelope{ClientSecret: "client-secret-123456", ReconnectSecret: "reconnect-secret-123456"})
	defer host.CloseNow()
	if env.Type != "registered" {
		t.Fatalf("register: %+v", env)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	phone, _, err := websocket.Dial(ctx, wsURLFor(ts, "/ws/client?tunnel="+env.TunnelID), nil)
	if err != nil {
		t.Fatalf("dial phone: %v", err)
	}
	defer phone.CloseNow()
	phone.SetReadLimit(64 << 20)
	if err := writeWSJSON(ctx, phone, ClientEnvelope{Type: "auth", Token: "client-secret-123456"}); err != nil {
		t.Fatal(err)
	}
	_ = waitForClientType(t, phone, "auth_ok", nil)
	joined := readHostType(t, host, "client_joined")

	// A big pasted prompt (just under the client cap) reaches the host intact.
	bigPrompt := strings.Repeat("p", MaxClientFrameBytes-1024)
	if err := writeWSJSON(ctx, phone, ClientEnvelope{Type: "send_prompt", Text: bigPrompt}); err != nil {
		t.Fatal(err)
	}
	relayed := readHostType(t, host, "relay")
	var inner ClientEnvelope
	if err := json.Unmarshal(relayed.Payload, &inner); err != nil || len(inner.Text) != len(bigPrompt) {
		t.Fatalf("big prompt not relayed intact (err=%v, len=%d)", err, len(inner.Text))
	}

	// A host frame above the legacy 4 MiB cap no longer kills the host link.
	payload, _ := json.Marshal(ClientEnvelope{Type: "task_update", Message: strings.Repeat("m", 5<<20)})
	if err := writeWSJSON(ctx, host, HostEnvelope{Type: "relay", ClientID: joined.ClientID, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	got := waitForClientType(t, phone, "task_update", nil)
	if len(got.Message) != 5<<20 {
		t.Fatalf("large host frame not delivered, got %d bytes", len(got.Message))
	}
	if err := writeWSJSON(ctx, host, HostEnvelope{Type: "ping"}); err != nil {
		t.Fatalf("host link should still be up: %v", err)
	}
	readHostType(t, host, "pong")
}

func TestRelayCapsPendingConnections(t *testing.T) {
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	host, env := dialRawHost(t, ts, HostEnvelope{ClientSecret: "client-secret-123456", ReconnectSecret: "reconnect-secret-123456"})
	defer host.CloseNow()
	if env.Type != "registered" || env.TunnelID == "" {
		t.Fatalf("host registration failed: %+v", env)
	}
	live := "/ws/client?tunnel=" + env.TunnelID

	// A flood aimed at tunnels no host registered fills only its own small pool...
	for range maxPendingUnknownTunnel {
		srv.pendingUnknown <- struct{}{}
	}
	_, resp, err := websocket.Dial(context.Background(), wsURLFor(ts, "/ws/client?tunnel=no-such-tunnel"), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for an unknown tunnel once its pool is full, got resp=%v err=%v", resp, err)
	}
	// ...so phones of a live host still get in.
	c, _, err := websocket.Dial(context.Background(), wsURLFor(ts, live), nil)
	if err != nil {
		t.Fatalf("a phone of a live host must not be locked out by unknown-tunnel dials: %v", err)
	}
	c.CloseNow()

	// The live-tunnel pool is capped too.
	for range maxPendingConns {
		srv.pendingClients <- struct{}{}
	}
	_, resp, err = websocket.Dial(context.Background(), wsURLFor(ts, live), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when too many unauthenticated connections are pending, got resp=%v err=%v", resp, err)
	}
	// A flood of unauthenticated phones doesn't lock hosts out (separate pool).
	host2, env2 := dialRawHost(t, ts, HostEnvelope{ClientSecret: "client-secret-654321", ReconnectSecret: "reconnect-secret-654321"})
	host2.CloseNow()
	if env2.Type != "registered" {
		t.Fatalf("host registration should not share the phone pending pools, got %+v", env2)
	}
	<-srv.pendingClients
	c, _, err = websocket.Dial(context.Background(), wsURLFor(ts, live), nil)
	if err != nil {
		t.Fatalf("expected dial to succeed once a slot frees up: %v", err)
	}
	c.CloseNow()
}

func TestHTTPServersHaveTimeouts(t *testing.T) {
	hs := NewHTTPServer(http.NotFoundHandler())
	if hs.ReadHeaderTimeout <= 0 || hs.IdleTimeout <= 0 || hs.MaxHeaderBytes <= 0 {
		t.Fatalf("relay http.Server missing timeouts: %+v", hs)
	}

	// A slowloris client that never finishes its headers gets cut off.
	hs.ReadHeaderTimeout = 200 * time.Millisecond
	ts := httptest.NewUnstartedServer(http.NotFoundHandler())
	ts.Config = hs
	ts.Start()
	defer ts.Close()
	c, err := net.DialTimeout("tcp", ts.Listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n"))
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 512)
	for {
		if _, err := c.Read(buf); err != nil {
			var ne interface{ Timeout() bool }
			if errors.As(err, &ne) && ne.Timeout() {
				t.Fatalf("server kept a header-less connection open past ReadHeaderTimeout")
			}
			return // closed by server
		}
	}
}

func TestCapTextAndFitClientPayload(t *testing.T) {
	if got := capText("short", 10); got != "short" {
		t.Fatalf("short text changed: %q", got)
	}
	long := strings.Repeat("界", 100) // 3 bytes per rune
	got := capText(long, 10)
	if !strings.HasSuffix(got, "…(truncated)") || !utf8.ValidString(got) || len(got) > 10+len(truncatedMarker) {
		t.Fatalf("bad truncation: %q", got)
	}

	items := make([]TimelineItemView, 300)
	for i := range items {
		items[i] = TimelineItemView{Kind: "assistant", Text: strings.Repeat("x", 30<<10)}
	}
	items[len(items)-1].Text = "newest"
	task := &TaskView{ID: "t1", Timeline: items}
	raw, ok := fitClientPayload(ClientEnvelope{Type: "state_sync", Task: task}, maxHostSendBytes)
	if !ok || len(raw) > maxHostSendBytes {
		t.Fatalf("payload not fitted: ok=%v len=%d", ok, len(raw))
	}
	var env ClientEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	tl := env.Task.Timeline
	if len(tl) < 2 || !strings.Contains(tl[0].Text, "omitted") || tl[len(tl)-1].Text != "newest" {
		t.Fatalf("expected omitted-note + newest items, got %d items (first %q)", len(tl), tl[0].Text)
	}
	if len(task.Timeline) != 300 {
		t.Fatalf("fitClientPayload must not mutate the shared TaskView")
	}

	req := &core.InputRequest{ID: "perm", Title: "Apply patch", Details: strings.Repeat("d", 5<<20)}
	capped := capInputRequest(req)
	if len(capped.Details) > maxInputDetailBytes+len(truncatedMarker) || capped.ID != "perm" || len(req.Details) != 5<<20 {
		t.Fatalf("capInputRequest should shorten a copy's Details only")
	}
}

// A single huge prompt used to put the whole timeline in one oversized frame: the relay closed
// the host link, the host reconnected and resent the same state, forever.
func TestHostNeverSendsOversizedFrames(t *testing.T) {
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
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) { return newMockAdapter(h), nil })
	cwd := t.TempDir()
	task, err := mgr.CreateTask("big", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatal(err)
	}
	huge := strings.Repeat("Z", 10<<20) // echoed back by the mock: ~20 MiB of timeline
	if err := mgr.SendPrompt(task.ID, huge); err != nil {
		t.Fatalf("send prompt: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		snap, _ := mgr.Snapshot(task.ID)
		if n := len(snap.Timeline); n >= 2 && snap.Timeline[n-1].Kind == "assistant" && len(snap.Timeline[n-1].Text) >= len(huge) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("mock never echoed the prompt")
		}
		time.Sleep(20 * time.Millisecond)
	}

	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	agent, err := StartAgent(mgr, AgentConfig{ServerURL: ts.URL, DefaultTaskID: task.ID, DefaultCwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Stop()
	for !(agent.Status().Connected && agent.Status().ShareURL != "") {
		if time.Now().After(deadline.Add(5 * time.Second)) {
			t.Fatalf("agent did not register: %+v", agent.Status())
		}
		time.Sleep(20 * time.Millisecond)
	}
	tunnelID, secret := parseShareURL(t, agent.Status().ShareURL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	phone, _, err := websocket.Dial(ctx, wsURLFor(ts, "/ws/client?tunnel="+tunnelID), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer phone.CloseNow()
	phone.SetReadLimit(64 << 20)
	if err := writeWSJSON(ctx, phone, ClientEnvelope{Type: "auth", Token: secret}); err != nil {
		t.Fatal(err)
	}
	_ = waitForClientType(t, phone, "auth_ok", nil)
	syncEnv := waitForClientType(t, phone, "state_sync", nil)
	if syncEnv.Task == nil || len(syncEnv.Task.Timeline) == 0 {
		t.Fatalf("expected task timeline in state_sync")
	}
	for _, it := range syncEnv.Task.Timeline {
		if len(it.Text) > maxTimelineTextBytes+len(truncatedMarker) {
			t.Fatalf("timeline item not capped: %d bytes", len(it.Text))
		}
	}
	if last := syncEnv.Task.Timeline[len(syncEnv.Task.Timeline)-1]; !strings.HasSuffix(last.Text, "…(truncated)") {
		t.Fatalf("expected truncation marker on the huge reply")
	}
	// The host link stayed up (no reconnect loop): the phone is still served.
	if err := writeWSJSON(ctx, phone, ClientEnvelope{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	_ = waitForClientType(t, phone, "pong", nil)
	if st := agent.Status(); !st.Connected || st.LastError != "" {
		t.Fatalf("host link should be healthy, got %+v", st)
	}
}

func newTestManager(t *testing.T) *manager.Manager {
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
	return mgr
}

func withReachable(t *testing.T, ip string, kind reachKind) {
	t.Helper()
	orig := reachableAddrFn
	reachableAddrFn = func() (string, reachKind) { return ip, kind }
	t.Cleanup(func() { reachableAddrFn = orig })
}

func waitConnected(t *testing.T, a *Agent) AgentStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st := a.Status()
		if st.Connected && st.ShareURL != "" {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent never connected: %+v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Local mode listens on every interface, so a saved phone link keeps working when the
// network changes after dxh started (Wi-Fi/Tailscale coming up later, the link paired on a
// different interface than this start detected). The link uses the detected address.
func TestLocalModeListensOnEveryInterface(t *testing.T) {
	withReachable(t, "127.0.0.1", reachLoopback)
	a, err := StartAgent(newTestManager(t), AgentConfig{})
	if err != nil {
		t.Fatalf("start local agent: %v", err)
	}
	defer a.Stop()
	st := waitConnected(t, a)

	if len(a.localAddrs) != 1 {
		t.Fatalf("want one listener, got %v", a.localAddrs)
	}
	host, _, err := net.SplitHostPort(a.localAddrs[0])
	if err != nil {
		t.Fatal(err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsUnspecified() {
		t.Fatalf("local mode must listen on every interface, got %s", a.localAddrs[0])
	}
	if st.Warning != "" {
		t.Fatalf("a loopback link should not warn, got %q", st.Warning)
	}
	if a.localHTTP.ReadHeaderTimeout <= 0 {
		t.Fatalf("local-mode http.Server has no ReadHeaderTimeout")
	}
}

func TestLocalModeWarnsOnPlainLAN(t *testing.T) {
	for _, tc := range []struct {
		kind     reachKind
		wantWarn bool
	}{{reachLAN, true}, {reachTailscale, false}} {
		// The address is loopback so the test never exposes a port; only the kind matters.
		withReachable(t, "127.0.0.1", tc.kind)
		a, err := StartAgent(newTestManager(t), AgentConfig{})
		if err != nil {
			t.Fatalf("start local agent: %v", err)
		}
		st := waitConnected(t, a)
		a.Stop()
		if got := st.Warning != ""; got != tc.wantWarn {
			t.Fatalf("kind %v: warning=%q, want warning=%v", tc.kind, st.Warning, tc.wantWarn)
		}
		if tc.wantWarn && (!strings.Contains(st.Warning, "Tailscale") || !strings.Contains(st.Warning, "plain HTTP")) {
			t.Fatalf("warning should explain the risk and recommend Tailscale/TLS, got %q", st.Warning)
		}
	}
}

func TestLocalModeReusesSavedPort(t *testing.T) {
	withReachable(t, "127.0.0.1", reachLoopback)
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()

	a, err := StartAgent(newTestManager(t), AgentConfig{Identity: Identity{
		ClientSecret: "client-secret-123456", ReconnectSecret: "reconnect-secret-123456", LocalPort: port,
	}})
	if err != nil {
		t.Fatalf("start local agent: %v", err)
	}
	defer a.Stop()
	st := waitConnected(t, a)
	if got := a.CurrentIdentity().LocalPort; got != port {
		t.Fatalf("expected saved port %d to be reused, got %d", port, got)
	}
	if want := fmt.Sprintf(":%d/r/", port); !strings.Contains(st.ShareURL, want) {
		t.Fatalf("share URL %q should use saved port %d", st.ShareURL, port)
	}
}

func TestCheckRelayURL(t *testing.T) {
	t.Setenv(InsecureRelayEnv, "")
	for _, tc := range []struct {
		url    string
		wantOK bool
	}{
		{"https://dxh.example.com", true},
		{"wss://dxh.example.com", true},
		{"dxh.example.com", true}, // defaults to https
		{"http://127.0.0.1:8787", true},
		{"http://localhost:8787", true},
		{"http://[::1]:8787", true},
		{"http://dxh.example.com", false},
		{"ws://203.0.113.9:8787", false},
		{"100.64.0.5:8787", true}, // bare Tailscale IP: http over the tailnet is encrypted
		{"http://0.0.0.0:8787", false},
		{"ftp://dxh.example.com", false},
	} {
		err := CheckRelayURL(tc.url, false)
		if (err == nil) != tc.wantOK {
			t.Fatalf("CheckRelayURL(%q) = %v, want ok=%v", tc.url, err, tc.wantOK)
		}
		if !tc.wantOK && !strings.HasPrefix(tc.url, "ftp") && !strings.Contains(err.Error(), "insecure") {
			t.Fatalf("rejection should explain the insecure opt-in, got %v", err)
		}
	}
	if err := CheckRelayURL("http://dxh.example.com", true); err != nil {
		t.Fatalf("explicit opt-in should allow http relay: %v", err)
	}
	t.Setenv(InsecureRelayEnv, "1")
	if err := CheckRelayURL("http://dxh.example.com", false); err != nil {
		t.Fatalf("%s=1 should allow http relay: %v", InsecureRelayEnv, err)
	}
}

// tokenRecordingRelay serves a relay requiring a host token and records any Authorization seen.
func tokenRecordingRelay(t *testing.T) (port string, sawToken func() bool) {
	t.Helper()
	srv := NewServer(ServerConfig{HostToken: "host-secret-123"})
	t.Cleanup(srv.Close)
	var seen atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			seen.Store(true)
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	_, port, _ = net.SplitHostPort(ts.Listener.Addr().String())
	return port, seen.Load
}

func TestPlainHTTPRelayRefusedWithoutOptIn(t *testing.T) {
	t.Setenv(InsecureRelayEnv, "")
	port, sawToken := tokenRecordingRelay(t)
	// 0.0.0.0 reaches this machine but is not loopback, so it stands in for a LAN relay
	// without exposing anything to the network.
	relayURL := "http://0.0.0.0:" + port

	if _, err := ProbeServer(context.Background(), relayURL, "host-secret-123", false); err == nil || !strings.Contains(err.Error(), "insecure") {
		t.Fatalf("expected ProbeServer to refuse a plain-http relay, got %v", err)
	}
	if a, err := StartAgent(newTestManager(t), AgentConfig{ServerURL: relayURL, HostToken: "host-secret-123"}); err == nil {
		time.Sleep(300 * time.Millisecond)
		a.Stop()
		t.Fatalf("expected StartAgent to refuse a plain-http relay")
	}
	if sawToken() {
		t.Fatalf("host token was sent over plain HTTP without opt-in")
	}

	// With the explicit opt-in both work.
	if _, err := ProbeServer(context.Background(), relayURL, "host-secret-123", true); err != nil {
		t.Fatalf("probe with insecure opt-in: %v", err)
	}
	a, err := StartAgent(newTestManager(t), AgentConfig{ServerURL: relayURL, HostToken: "host-secret-123", AllowInsecure: true})
	if err != nil {
		t.Fatalf("StartAgent with insecure opt-in: %v", err)
	}
	defer a.Stop()
	waitConnected(t, a)
}

func TestProbeServerRefusesRedirectToPlainHTTP(t *testing.T) {
	t.Setenv(InsecureRelayEnv, "")
	port, sawToken := tokenRecordingRelay(t)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://0.0.0.0:"+port+r.URL.Path, http.StatusFound)
	}))
	defer redirector.Close()
	_, err := ProbeServer(context.Background(), redirector.URL, "host-secret-123", false)
	if err == nil || !strings.Contains(err.Error(), "insecure") {
		t.Fatalf("expected redirect to a plain-http host to be refused, got %v", err)
	}
	if sawToken() {
		t.Fatalf("host token followed a redirect onto plain HTTP")
	}
}

func TestRemotePageCSP(t *testing.T) {
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/r/demo-tunnel")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	csp := resp.Header.Get("Content-Security-Policy")
	if csp == "" {
		t.Fatalf("remote page must send a Content-Security-Policy")
	}
	directives := map[string]string{}
	for _, d := range strings.Split(csp, ";") {
		d = strings.TrimSpace(d)
		name, val, _ := strings.Cut(d, " ")
		directives[name] = val
	}
	for name, want := range map[string]string{
		"default-src":     "'none'",
		"frame-ancestors": "'none'",
		"base-uri":        "'none'",
	} {
		if directives[name] != want {
			t.Fatalf("%s = %q, want %q (csp: %s)", name, directives[name], want, csp)
		}
	}
	if strings.Contains(directives["script-src"], "unsafe-inline") || strings.Contains(directives["script-src"], "unsafe-eval") {
		t.Fatalf("script-src must not allow arbitrary inline/eval: %s", directives["script-src"])
	}
	if !strings.Contains(directives["style-src"], "https://fonts.googleapis.com") || !strings.Contains(directives["font-src"], "https://fonts.gstatic.com") {
		t.Fatalf("CSP must keep the page's Google Fonts working: %s", csp)
	}
	host := strings.TrimPrefix(ts.URL, "http://")
	if !strings.Contains(directives["connect-src"], "ws://"+host) || !strings.Contains(directives["connect-src"], "wss://"+host) {
		t.Fatalf("connect-src must allow the page's WebSocket to this origin: %s", directives["connect-src"])
	}

	// Resources the page loads itself must be allowed: the QR scanner's script file and
	// blob: images for a QR photo picked from the library.
	if bytes.Contains(body, []byte("'/jsqr.min.js'")) && !strings.Contains(directives["script-src"], "'self'") {
		t.Fatalf("script-src must allow the page's own /jsqr.min.js: %s", directives["script-src"])
	}
	if bytes.Contains(body, []byte("createObjectURL")) && !strings.Contains(directives["img-src"], "blob:") {
		t.Fatalf("img-src must allow blob: images the page creates: %s", directives["img-src"])
	}

	// Every inline script the page actually contains must be allowed by hash.
	scripts := regexp.MustCompile(`(?is)<script([^>]*)>(.*?)</script`).FindAllSubmatch(body, -1)
	if len(scripts) == 0 {
		t.Fatalf("expected inline scripts in the page")
	}
	for _, m := range scripts {
		if bytes.Contains(bytes.ToLower(m[1]), []byte("src=")) {
			continue
		}
		sum := sha256.Sum256(m[2])
		src := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		if !strings.Contains(directives["script-src"], src) {
			t.Fatalf("inline script (%d bytes) not allowed by script-src %s", len(m[2]), directives["script-src"])
		}
	}
	// No inline event-handler attributes in the markup (they'd be blocked by the CSP).
	if loc := regexp.MustCompile(`(?i)<[a-z][^>]*\son[a-z]+\s*=`).Find(body); loc != nil {
		t.Fatalf("inline event handler would be blocked by CSP: %s", loc)
	}

	// The #secret fragment stays in the address bar: "Add to Home Screen" on iOS can capture
	// the current URL for an app with its own storage, which then needs the secret in it.
	if bytes.Contains(body, []byte("history.replaceState(null, '', location.pathname + location.search)")) {
		t.Fatalf("the page must not strip the #secret fragment (breaks installed home-screen apps)")
	}

	// A hostile Host header can't inject CSP directives.
	req, _ := http.NewRequest("GET", ts.URL+"/r/demo-tunnel", nil)
	req.Host = "evil.example; script-src *"
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	if got := rr.Header().Get("Content-Security-Policy"); strings.Contains(got, "script-src *") {
		t.Fatalf("Host header leaked into CSP: %s", got)
	}
}

func TestAgentRefusesWSRedirectToPlainHTTP(t *testing.T) {
	t.Setenv(InsecureRelayEnv, "")
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "nope", http.StatusTeapot)
	}))
	defer target.Close()
	_, port, _ := net.SplitHostPort(target.Listener.Addr().String())
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://0.0.0.0:"+port+r.URL.Path, http.StatusFound)
	}))
	defer redirector.Close()

	a, err := StartAgent(newTestManager(t), AgentConfig{ServerURL: redirector.URL, HostToken: "host-secret-123"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for a.Status().LastError == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	lastErr := a.Status().LastError
	a.Stop()
	if !strings.Contains(lastErr, "insecure") {
		t.Fatalf("expected the redirect to be refused as insecure, got LastError %q", lastErr)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("host WebSocket dial followed a redirect onto plain HTTP (%d requests)", n)
	}
}

// Tailscale relays are already WireGuard-encrypted: plain HTTP to them is fine.
func TestTailnetRelayNeedsNoInsecureOptIn(t *testing.T) {
	for _, u := range []string{"http://100.73.12.5:8787", "http://box.tail1234.ts.net:8787", "ws://100.100.1.1"} {
		if err := CheckRelayURL(u, false); err != nil {
			t.Fatalf("%s: %v", u, err)
		}
	}
	if err := CheckRelayURL("http://192.168.1.20:8787", false); err == nil {
		t.Fatalf("a plain LAN relay must still need the opt-in")
	}
}

// An oversized parked list is shed before the conversation the user is looking at.
func TestFitPayloadShedsParkedBeforeTimeline(t *testing.T) {
	task := &TaskView{ID: "t1"}
	for i := 0; i < 50; i++ {
		task.Timeline = append(task.Timeline, TimelineItemView{Kind: "assistant", Text: strings.Repeat("a", 1000)})
	}
	var parked []ParkedItemView
	for i := 0; i < 40; i++ {
		parked = append(parked, ParkedItemView{ID: fmt.Sprintf("p%d", i), Content: strings.Repeat("p", 100_000)})
	}
	raw, ok := fitClientPayload(ClientEnvelope{Type: "state_sync", Task: task, Parked: parked}, maxHostSendBytes)
	if !ok {
		t.Fatalf("payload should fit once the parked list is dropped")
	}
	var got ClientEnvelope
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Task == nil || len(got.Task.Timeline) != 50 {
		t.Fatalf("the conversation must be kept whole when shedding parked items fits: %d items", len(got.Task.Timeline))
	}
	if got.Parked != nil {
		t.Fatalf("parked list should have been shed")
	}
}
