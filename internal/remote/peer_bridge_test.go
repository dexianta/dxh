package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func newTestManagerForRelay(t *testing.T) *manager.Manager {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/dxh.db")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	return mgr
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestPeerHubRosterBroadcastAndDisconnect(t *testing.T) {
	srv := NewServer(ServerConfig{HostToken: "hub-secret-123", EnablePeerHub: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	mgrA := newTestManagerForRelay(t)
	mgrB := newTestManagerForRelay(t)
	mgrC := newTestManagerForRelay(t)

	agentA, err := StartAgent(mgrA, AgentConfig{
		ServerURL: ts.URL,
		HostToken: "hub-secret-123",
		PeerName:  "macbook",
		PeerID:    "p_macbook",
	})
	if err != nil {
		t.Fatalf("start agentA: %v", err)
	}
	defer agentA.Stop()

	agentB, err := StartAgent(mgrB, AgentConfig{
		ServerURL: ts.URL,
		HostToken: "hub-secret-123",
		PeerName:  "mac-mini",
		PeerID:    "p_mini_1",
	})
	if err != nil {
		t.Fatalf("start agentB: %v", err)
	}
	defer agentB.Stop()

	// Both hosts should discover each other via peers_update with relay-scoped principals.
	waitForCondition(t, 5*time.Second, "agentA sees mac-mini", func() bool {
		ps := agentA.RelayPeers()
		return len(ps) == 1 && ps[0].Name == "mac-mini" && ps[0].PeerID == "relay:"+agentB.Status().TunnelID && ps[0].TunnelID != ""
	})
	waitForCondition(t, 5*time.Second, "agentB sees macbook", func() bool {
		ps := agentB.RelayPeers()
		return len(ps) == 1 && ps[0].Name == "macbook" && ps[0].PeerID == "relay:"+agentA.Status().TunnelID
	})

	// Third host with colliding name "mac-mini" gets deterministic disambiguation ("mac-mini-2").
	agentC, err := StartAgent(mgrC, AgentConfig{
		ServerURL: ts.URL,
		HostToken: "hub-secret-123",
		PeerName:  "mac-mini",
		PeerID:    "p_mini_2",
	})
	if err != nil {
		t.Fatalf("start agentC: %v", err)
	}
	defer agentC.Stop()

	waitForCondition(t, 5*time.Second, "agentA sees both disambiguated mac-mini hosts", func() bool {
		ps := agentA.RelayPeers()
		if len(ps) != 2 {
			return false
		}
		names := map[string]bool{}
		for _, p := range ps {
			names[p.Name] = true
		}
		return names["mac-mini"] && names["mac-mini-2"]
	})

	// Stopping agentB broadcasts updated roster to agentA.
	agentB.Stop()
	waitForCondition(t, 5*time.Second, "agentA roster drops stopped agentB", func() bool {
		ps := agentA.RelayPeers()
		return len(ps) == 1 && ps[0].PeerID == "relay:"+agentC.Status().TunnelID
	})
}

func TestPeerHubDisabledWithoutHostToken(t *testing.T) {
	srv := NewServer(ServerConfig{}) // Open relay: NO HostToken
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	mgrA := newTestManagerForRelay(t)
	mgrB := newTestManagerForRelay(t)

	agentA, err := StartAgent(mgrA, AgentConfig{ServerURL: ts.URL, PeerName: "a"})
	if err != nil {
		t.Fatalf("start agentA: %v", err)
	}
	defer agentA.Stop()
	agentB, err := StartAgent(mgrB, AgentConfig{ServerURL: ts.URL, PeerName: "b"})
	if err != nil {
		t.Fatalf("start agentB: %v", err)
	}
	defer agentB.Stop()

	waitForCondition(t, 5*time.Second, "both agents connected", func() bool {
		return agentA.Status().Connected && agentB.Status().Connected
	})
	time.Sleep(150 * time.Millisecond)
	if len(agentA.RelayPeers()) != 0 || len(agentB.RelayPeers()) != 0 {
		t.Fatalf("open relay must not broadcast peers: A=%+v B=%+v", agentA.RelayPeers(), agentB.RelayPeers())
	}

	// Peer tunnel & bridge endpoints must return 403 on open relay.
	resp, err := http.Get(ts.URL + "/ws/peer-tunnel?target=abcdef12&from=12345678")
	if err != nil {
		t.Fatalf("GET /ws/peer-tunnel: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on open relay /ws/peer-tunnel, got %d", resp.StatusCode)
	}
	resp2, err := http.Get(ts.URL + "/ws/peer-bridge?stream_id=abc&tunnel_id=abcdef12")
	if err != nil {
		t.Fatalf("GET /ws/peer-bridge: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on open relay /ws/peer-bridge, got %d", resp2.StatusCode)
	}
}

func TestPeerBridgeAuthAndValidation(t *testing.T) {
	srv := NewServer(ServerConfig{HostToken: "tok-xyz", EnablePeerHub: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	mgrA := newTestManagerForRelay(t)
	agentA, err := StartAgent(mgrA, AgentConfig{ServerURL: ts.URL, HostToken: "tok-xyz", PeerName: "alpha"})
	if err != nil {
		t.Fatalf("start agentA: %v", err)
	}
	defer agentA.Stop()
	mgrB := newTestManagerForRelay(t)
	agentB, err := StartAgent(mgrB, AgentConfig{ServerURL: ts.URL, HostToken: "tok-xyz", PeerName: "beta"})
	if err != nil {
		t.Fatalf("start agentB: %v", err)
	}
	defer agentB.Stop()
	waitForCondition(t, 5*time.Second, "agents connected", func() bool {
		return agentA.Status().Connected && agentB.Status().Connected
	})
	tidA := agentA.Status().TunnelID
	tidB := agentB.Status().TunnelID

	agentA.mu.RLock()
	secA := agentA.bridgeSecret
	agentA.mu.RUnlock()
	agentB.mu.RLock()
	secB := agentB.bridgeSecret
	agentB.mu.RUnlock()

	doReq := func(path, auth, bridgeSec string) int {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if bridgeSec != "" {
			req.Header.Set(bridgeSecretHeader, bridgeSec)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("request %s: %v", path, err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	if code := doReq("/ws/peer-tunnel?target=offline1&from="+tidA, "", ""); code != http.StatusUnauthorized {
		t.Fatalf("missing token: want 401, got %d", code)
	}
	if code := doReq("/ws/peer-tunnel?target=offline1&from="+tidA, "wrong", ""); code != http.StatusUnauthorized {
		t.Fatalf("wrong token: want 401, got %d", code)
	}
	if code := doReq("/ws/peer-tunnel?target="+tidA+"&from="+tidA, "tok-xyz", secA); code != http.StatusBadRequest {
		t.Fatalf("self-dial: want 400, got %d", code)
	}
	// Impersonation: claiming from=tidA with missing or agentB's bridgeSecret must be 403.
	if code := doReq("/ws/peer-tunnel?target="+tidB+"&from="+tidA, "tok-xyz", ""); code != http.StatusForbidden {
		t.Fatalf("missing bridge secret: want 403, got %d", code)
	}
	if code := doReq("/ws/peer-tunnel?target="+tidB+"&from="+tidA, "tok-xyz", secB); code != http.StatusForbidden {
		t.Fatalf("forged caller bridge secret: want 403, got %d", code)
	}
	if code := doReq("/ws/peer-tunnel?target=offline99&from="+tidA, "tok-xyz", secA); code != http.StatusNotFound {
		t.Fatalf("offline target: want 404, got %d", code)
	}
	if code := doReq("/ws/peer-bridge?stream_id=nonexistent&tunnel_id="+tidA, "tok-xyz", ""); code != http.StatusForbidden {
		t.Fatalf("missing target bridge secret: want 403, got %d", code)
	}
	if code := doReq("/ws/peer-bridge?stream_id=nonexistent&tunnel_id="+tidA, "tok-xyz", secA); code != http.StatusNotFound {
		t.Fatalf("unknown stream_id: want 404, got %d", code)
	}
	// Target with no OnPeerBridge handler rejects immediately (503) instead of waiting 15s.
	start := time.Now()
	if code := doReq("/ws/peer-tunnel?target="+tidB+"&from="+tidA, "tok-xyz", secA); code != http.StatusServiceUnavailable {
		t.Fatalf("target without bridge handler: want 503, got %d", code)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("expected fast rejection on peer_dial_reject, took %v", time.Since(start))
	}
}

func TestPeerBridgeLargeBidirectionalStream(t *testing.T) {
	srv := NewServer(ServerConfig{HostToken: "bridge-tok", EnablePeerHub: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	mgrA := newTestManagerForRelay(t)
	mgrB := newTestManagerForRelay(t)

	var (
		gotFromMu   sync.Mutex
		gotFromID   string
		gotFromName string
	)

	agentA, err := StartAgent(mgrA, AgentConfig{
		ServerURL: ts.URL,
		HostToken: "bridge-tok",
		PeerName:  "laptop",
		PeerID:    "p_laptop",
	})
	if err != nil {
		t.Fatalf("start agentA: %v", err)
	}
	defer agentA.Stop()

	agentB, err := StartAgent(mgrB, AgentConfig{
		ServerURL: ts.URL,
		HostToken: "bridge-tok",
		PeerName:  "mini",
		PeerID:    "p_mini",
		OnPeerBridge: func(_ context.Context, conn net.Conn, fromID, fromName string) {
			defer conn.Close()
			gotFromMu.Lock()
			gotFromID = fromID
			gotFromName = fromName
			gotFromMu.Unlock()

			// Read length-prefixed payload (here fixed 1.5 MiB), hash it, and write hex digest back.
			buf := make([]byte, 1536*1024)
			if _, err := io.ReadFull(conn, buf); err != nil {
				return
			}
			sum := sha256.Sum256(buf)
			_, _ = conn.Write([]byte(hex.EncodeToString(sum[:])))
		},
	})
	if err != nil {
		t.Fatalf("start agentB: %v", err)
	}
	defer agentB.Stop()

	waitForCondition(t, 5*time.Second, "agentA sees mini", func() bool {
		return len(agentA.RelayPeers()) == 1
	})
	targetTunnel := agentA.RelayPeers()[0].TunnelID

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := agentA.DialPeerConn(ctx, targetTunnel)
	if err != nil {
		t.Fatalf("DialPeerConn: %v", err)
	}
	defer conn.Close()

	payload := bytes.Repeat([]byte("dxh-relay-stream-chunk-0123456789abcdef"), (1536*1024)/39+1)[:1536*1024]
	wantSum := sha256.Sum256(payload)
	wantHex := hex.EncodeToString(wantSum[:])

	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if string(got) != wantHex {
		t.Fatalf("digest mismatch: got %q, want %q", string(got), wantHex)
	}

	gotFromMu.Lock()
	defer gotFromMu.Unlock()
	wantFromID := "relay:" + agentA.Status().TunnelID
	if gotFromID != wantFromID || gotFromName != "laptop" {
		t.Fatalf("unexpected caller identity on target: id=%q (want %q) name=%q", gotFromID, wantFromID, gotFromName)
	}
}

func TestHostsStatusEndpoint(t *testing.T) {
	srv := NewServer(ServerConfig{
		HostToken:       "status-tok",
		DisconnectGrace: time.Minute,
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	mgrA := newTestManagerForRelay(t)
	agentA, err := StartAgent(mgrA, AgentConfig{
		ServerURL: ts.URL,
		HostToken: "status-tok",
		PeerName:  "macbook",
		PeerID:    "p_mb",
	})
	if err != nil {
		t.Fatalf("start agentA: %v", err)
	}
	defer agentA.Stop()

	mgrB := newTestManagerForRelay(t)
	agentB, err := StartAgent(mgrB, AgentConfig{
		ServerURL: ts.URL,
		HostToken: "status-tok",
		PeerName:  "mac-mini",
		PeerID:    "p_mm",
	})
	if err != nil {
		t.Fatalf("start agentB: %v", err)
	}

	waitForCondition(t, 5*time.Second, "both online", func() bool {
		return agentA.Status().Connected && agentB.Status().Connected
	})
	idA := agentA.CurrentIdentity()
	idB := agentB.CurrentIdentity()

	// Disconnect B without revoking so it enters offline grace state.
	agentB.StopKeepingLink()
	waitForCondition(t, 5*time.Second, "agentB marked offline", func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		tb := srv.tunnels[idB.TunnelID]
		return tb != nil && !tb.hostOnline
	})

	reqPayload := map[string]any{
		"hosts": []map[string]string{
			{"tunnel_id": idA.TunnelID, "token": DeriveRelayAuthToken(idA.ClientSecret)},
			{"tunnel_id": idB.TunnelID, "token": DeriveRelayAuthToken(idB.ClientSecret)},
			{"tunnel_id": idA.TunnelID, "token": "wrong-secret"},
			{"tunnel_id": "unknown99", "token": "anything"},
		},
	}
	rawReq, _ := json.Marshal(reqPayload)
	resp, err := http.Post(ts.URL+"/api/hosts/status", "application/json", bytes.NewReader(rawReq))
	if err != nil {
		t.Fatalf("POST /api/hosts/status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var out struct {
		Hosts []HostStatusView `json:"hosts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Hosts) != 4 {
		t.Fatalf("want 4 results, got %d: %+v", len(out.Hosts), out.Hosts)
	}
	if out.Hosts[0].Status != "online" || !out.Hosts[0].Online || out.Hosts[0].PeerName != "macbook" {
		t.Fatalf("host A mismatch: %+v", out.Hosts[0])
	}
	if out.Hosts[1].Status != "offline" || out.Hosts[1].Online || out.Hosts[1].PeerName != "mac-mini" {
		t.Fatalf("host B mismatch: %+v", out.Hosts[1])
	}
	// Wrong secret and unknown tunnel must return identical metadata-free "offline" (no existence oracle).
	if out.Hosts[2].Status != "offline" || out.Hosts[2].Online || out.Hosts[2].HostName != "" || out.Hosts[2].PeerName != "" {
		t.Fatalf("wrong secret leaked metadata or status: %+v", out.Hosts[2])
	}
	if out.Hosts[3].Status != "offline" || out.Hosts[3].Online || out.Hosts[3].HostName != "" {
		t.Fatalf("unknown tunnel mismatch: %+v", out.Hosts[3])
	}

	// Ensure unused imports stay clean if refactored.
	_ = strings.TrimSpace
	_ = url.Values{}
	_ = websocket.StatusNormalClosure
}
