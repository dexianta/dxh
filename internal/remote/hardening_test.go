package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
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

	for range maxPendingConns {
		srv.pending <- struct{}{}
	}
	_, resp, err := websocket.Dial(context.Background(), wsURLFor(ts, "/ws/client?tunnel=some-tunnel"), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when too many unauthenticated connections are pending, got resp=%v err=%v", resp, err)
	}
	<-srv.pending
	c, _, err := websocket.Dial(context.Background(), wsURLFor(ts, "/ws/client?tunnel=some-tunnel"), nil)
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
