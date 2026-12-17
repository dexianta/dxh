package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

const (
	// maxPendingPeerBridges caps simultaneous in-flight rendezvous dials waiting for a target host.
	maxPendingPeerBridges = 64
	// peerBridgeTimeout is how long /ws/peer-tunnel waits for the target host to connect /ws/peer-bridge.
	peerBridgeTimeout = 15 * time.Second
	// maxPeerBridgeFrameBytes caps individual WebSocket frames on /ws/peer-tunnel and /ws/peer-bridge.
	maxPeerBridgeFrameBytes = 1 << 20
	// maxPeerBridgeConnsPerAgent caps concurrent inbound tunneled peer requests handled by one host.
	maxPeerBridgeConnsPerAgent = 16
)

type pendingPeerBridge struct {
	streamID       string
	targetTunnelID string
	fromTunnelID   string
	readyCh        chan *websocket.Conn // buffered 1; nil signals accept failure
	doneCh         chan struct{}        // closed when splice completes
}

// peerHubEnabled reports whether this relay server acts as an authenticated peer hub.
// Open/unauthenticated relays (HostToken == "") never broadcast peer rosters or bridge peer traffic.
func (s *Server) peerHubEnabled() bool {
	return s.cfg.HostToken != ""
}

// sanitizeRelayPeerName turns a host-supplied peer name or hostname into a clean peer alias.
func sanitizeRelayPeerName(raw, fallbackHost string) string {
	cand := strings.ToLower(strings.TrimSpace(raw))
	if cand == "" {
		cand = strings.ToLower(strings.TrimSpace(fallbackHost))
		if idx := strings.IndexByte(cand, '.'); idx > 0 {
			cand = cand[:idx]
		}
	}
	var b strings.Builder
	for _, r := range cand {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
		if b.Len() >= 36 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_.")
	if out == "" || out == "local" || out == "all" || out == "self" {
		return "dxh-node"
	}
	if !((out[0] >= 'a' && out[0] <= 'z') || (out[0] >= '0' && out[0] <= '9')) {
		return "dxh-node"
	}
	return out
}

func sanitizeRelayHarnesses(in []core.Harness) []core.Harness {
	if len(in) == 0 {
		return nil
	}
	if len(in) > 8 {
		in = in[:8]
	}
	out := make([]core.Harness, 0, len(in))
	seen := make(map[core.Harness]bool, len(in))
	for _, h := range in {
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	return out
}

// buildPeerRosterLocked returns the deduplicated online peer roster sorted deterministically.
// Caller must hold s.mu.
func (s *Server) buildPeerRosterLocked() (byTunnel map[string]RelayPeerInfo, ordered []RelayPeerInfo) {
	type onlineEntry struct {
		t        *tunnel
		baseName string
	}
	entries := make([]onlineEntry, 0, len(s.tunnels))
	for _, t := range s.tunnels {
		if !t.hostOnline || t.hostSendQ == nil {
			continue
		}
		entries = append(entries, onlineEntry{
			t:        t,
			baseName: sanitizeRelayPeerName(t.peerName, t.hostName),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].baseName != entries[j].baseName {
			return entries[i].baseName < entries[j].baseName
		}
		return entries[i].t.id < entries[j].t.id
	})

	used := make(map[string]bool, len(entries))
	byTunnel = make(map[string]RelayPeerInfo, len(entries))
	ordered = make([]RelayPeerInfo, 0, len(entries))
	for _, e := range entries {
		name := e.baseName
		if used[name] {
			for suffix := 2; ; suffix++ {
				cand := e.baseName + "-" + strconv.Itoa(suffix)
				if !used[cand] {
					name = cand
					break
				}
			}
		}
		used[name] = true
		pid := strings.TrimSpace(e.t.peerID)
		if pid == "" {
			pid = "relay:" + e.t.id
		}
		var harnesses []core.Harness
		if len(e.t.harnesses) > 0 {
			harnesses = append([]core.Harness(nil), e.t.harnesses...)
		}
		info := RelayPeerInfo{
			TunnelID:   e.t.id,
			PeerID:     pid,
			Name:       name,
			DXHVersion: e.t.dxhVersion,
			Harnesses:  harnesses,
		}
		byTunnel[e.t.id] = info
		ordered = append(ordered, info)
	}
	return byTunnel, ordered
}

// broadcastPeers pushes an updated peer roster to every online host on an authenticated relay.
func (s *Server) broadcastPeers() {
	if !s.peerHubEnabled() {
		return
	}
	type targetHost struct {
		id    string
		sendQ *boundedQueue
	}
	s.mu.Lock()
	_, ordered := s.buildPeerRosterLocked()
	hosts := make([]targetHost, 0, len(ordered))
	for _, info := range ordered {
		if t, ok := s.tunnels[info.TunnelID]; ok && t.hostOnline && t.hostSendQ != nil {
			hosts = append(hosts, targetHost{id: t.id, sendQ: t.hostSendQ})
		}
	}
	s.mu.Unlock()

	for _, h := range hosts {
		others := make([]RelayPeerInfo, 0, max(0, len(ordered)-1))
		for _, info := range ordered {
			if info.TunnelID == h.id {
				continue
			}
			others = append(others, info)
		}
		h.sendQ.PushJSON(HostEnvelope{
			Type:  "peers_update",
			Peers: others,
		}, "peers_update")
	}
}

// handlePeerTunnel accepts an outbound tunnel request from a calling host, asks the target host
// to open a matching /ws/peer-bridge WebSocket, and splices the two binary WebSocket streams.
func (s *Server) handlePeerTunnel(w http.ResponseWriter, r *http.Request) {
	if !s.peerHubEnabled() {
		http.Error(w, "peer hub requires server --host-token", http.StatusForbidden)
		return
	}
	if !s.checkHostAuth(r) {
		http.Error(w, "unauthorized host token", http.StatusUnauthorized)
		return
	}
	targetID := strings.TrimSpace(r.URL.Query().Get("target"))
	fromID := strings.TrimSpace(r.URL.Query().Get("from"))
	if !ValidTunnelID(targetID) || !ValidTunnelID(fromID) {
		http.Error(w, "invalid target or from tunnel_id", http.StatusBadRequest)
		return
	}
	if targetID == fromID {
		http.Error(w, "cannot dial self", http.StatusBadRequest)
		return
	}

	streamID, err := core.RandomToken(24)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	pb := &pendingPeerBridge{
		streamID:       streamID,
		targetTunnelID: targetID,
		fromTunnelID:   fromID,
		readyCh:        make(chan *websocket.Conn, 1),
		doneCh:         make(chan struct{}),
	}

	s.mu.Lock()
	fromT, fromOK := s.tunnels[fromID]
	if !fromOK || !fromT.hostOnline || fromT.hostSendQ == nil {
		s.mu.Unlock()
		http.Error(w, "caller host is not online on this relay", http.StatusForbidden)
		return
	}
	targetT, targetOK := s.tunnels[targetID]
	if !targetOK || !targetT.hostOnline || targetT.hostSendQ == nil {
		s.mu.Unlock()
		http.Error(w, "target peer is offline", http.StatusNotFound)
		return
	}
	if len(s.pendingBridges) >= maxPendingPeerBridges {
		s.mu.Unlock()
		http.Error(w, "too many pending peer bridges", http.StatusServiceUnavailable)
		return
	}
	roster, _ := s.buildPeerRosterLocked()
	fromInfo := roster[fromID]
	targetQ := targetT.hostSendQ
	s.pendingBridges[streamID] = pb
	s.mu.Unlock()

	cleanupPending := func() {
		s.mu.Lock()
		delete(s.pendingBridges, streamID)
		s.mu.Unlock()
		// If handlePeerBridge raced and delivered a conn, tear it down cleanly.
		select {
		case c := <-pb.readyCh:
			if c != nil {
				_ = c.CloseNow()
			}
			close(pb.doneCh)
		default:
		}
	}

	if !targetQ.PushJSON(HostEnvelope{
		Type:     "peer_dial",
		StreamID: streamID,
		FromID:   fromInfo.PeerID,
		FromName: fromInfo.Name,
	}, "") {
		cleanupPending()
		http.Error(w, "target peer control channel closed", http.StatusBadGateway)
		return
	}

	timer := time.NewTimer(peerBridgeTimeout)
	defer timer.Stop()

	var targetConn *websocket.Conn
	select {
	case targetConn = <-pb.readyCh:
		if targetConn == nil {
			close(pb.doneCh)
			http.Error(w, "target peer bridge failed", http.StatusBadGateway)
			return
		}
	case <-timer.C:
		cleanupPending()
		http.Error(w, "timed out waiting for target peer to bridge", http.StatusGatewayTimeout)
		return
	case <-r.Context().Done():
		cleanupPending()
		return
	case <-s.stopCh:
		cleanupPending()
		http.Error(w, "relay server shutting down", http.StatusServiceUnavailable)
		return
	}

	defer close(pb.doneCh)
	defer targetConn.CloseNow()

	callerConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Non-browser CLI host authenticated with HostToken.
	})
	if err != nil {
		return
	}
	callerConn.SetReadLimit(maxPeerBridgeFrameBytes)
	defer callerConn.CloseNow()

	splicePeerConns(r.Context(), s.stopCh, callerConn, targetConn)
}

// handlePeerBridge accepts the target host's outbound rendezvous WebSocket for a pending stream_id
// and hands it to the waiting handlePeerTunnel handler.
func (s *Server) handlePeerBridge(w http.ResponseWriter, r *http.Request) {
	if !s.peerHubEnabled() {
		http.Error(w, "peer hub requires server --host-token", http.StatusForbidden)
		return
	}
	if !s.checkHostAuth(r) {
		http.Error(w, "unauthorized host token", http.StatusUnauthorized)
		return
	}
	streamID := strings.TrimSpace(r.URL.Query().Get("stream_id"))
	tunnelID := strings.TrimSpace(r.URL.Query().Get("tunnel_id"))
	if streamID == "" || !ValidTunnelID(tunnelID) {
		http.Error(w, "missing stream_id or tunnel_id", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	pb, ok := s.pendingBridges[streamID]
	if !ok || pb.targetTunnelID != tunnelID {
		s.mu.Unlock()
		http.Error(w, "unknown or expired peer bridge stream", http.StatusNotFound)
		return
	}
	delete(s.pendingBridges, streamID)
	s.mu.Unlock()

	targetConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Non-browser CLI host authenticated with HostToken.
	})
	if err != nil {
		pb.readyCh <- nil
		return
	}
	targetConn.SetReadLimit(maxPeerBridgeFrameBytes)
	defer targetConn.CloseNow()

	pb.readyCh <- targetConn

	select {
	case <-pb.doneCh:
	case <-r.Context().Done():
	case <-s.stopCh:
	}
}

// splicePeerConns bidirectionally copies raw byte streams between two WebSocket connections
// using 32 KiB buffers (zero full-body buffering). When one direction hits clean EOF, the
// opposite WebSocket receives a graceful NormalClosure frame so all trailing bytes flush.
func splicePeerConns(parentCtx context.Context, stopCh <-chan struct{}, a, b *websocket.Conn) {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	go func() {
		select {
		case <-stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()

	na := websocket.NetConn(ctx, a, websocket.MessageBinary)
	nb := websocket.NetConn(ctx, b, websocket.MessageBinary)

	var wg sync.WaitGroup
	wg.Add(2)

	copyDir := func(dst io.Writer, dstWS *websocket.Conn, src io.Reader) {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		_, err := io.CopyBuffer(dst, src, buf)
		if err == nil {
			// Clean EOF from src: send WS close frame to dst after all buffered writes completed.
			_ = dstWS.Close(websocket.StatusNormalClosure, "")
		} else {
			_ = dstWS.CloseNow()
		}
		cancel()
	}

	go copyDir(nb, b, na)
	go copyDir(na, a, nb)
	wg.Wait()
}

// buildRelayWSURL constructs a ws:// or wss:// URL for a relay endpoint path with optional query params.
func buildRelayWSURL(serverURL, endpointPath string, query url.Values) (string, error) {
	u, err := url.Parse(normalizeServerURL(serverURL))
	if err != nil {
		return "", fmt.Errorf("invalid remote server URL: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + endpointPath
	if query != nil {
		u.RawQuery = query.Encode()
	} else {
		u.RawQuery = ""
	}
	u.Fragment = ""
	return u.String(), nil
}

// cancelOnCloseConn wraps a net.Conn so closing it cancels the underlying context.
type cancelOnCloseConn struct {
	net.Conn
	cancel context.CancelFunc
	once   sync.Once
}

func (c *cancelOnCloseConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		if c.cancel != nil {
			c.cancel()
		}
	})
	return err
}

func cloneRelayPeers(in []RelayPeerInfo) []RelayPeerInfo {
	if len(in) == 0 {
		return nil
	}
	out := make([]RelayPeerInfo, len(in))
	for i, p := range in {
		out[i] = p
		if len(p.Harnesses) > 0 {
			out[i].Harnesses = append([]core.Harness(nil), p.Harnesses...)
		}
	}
	return out
}

func installedRelayHarnesses() []core.Harness {
	var out []core.Harness
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		if discover.HarnessInstalled(h) {
			out = append(out, h)
		}
	}
	return out
}

// RelayPeers returns a snapshot of the other dxh hosts currently online on the same
// authenticated relay server. Always empty in local mode or on unauthenticated relays.
func (a *Agent) RelayPeers() []RelayPeerInfo {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return cloneRelayPeers(a.relayPeers)
}

// RelayPeerHubActive reports whether this agent is connected to a HostToken-authenticated
// relay server capable of brokering peer discovery and WSS peer bridges.
func (a *Agent) RelayPeerHubActive() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status.Connected && !a.status.LocalMode && strings.TrimSpace(a.cfg.HostToken) != ""
}

func (a *Agent) emitPeersChanged() {
	if a.cfg.OnPeersChanged == nil {
		return
	}
	a.cfg.OnPeersChanged(a.RelayPeers())
}

// DialPeerConn opens an on-demand WSS rendezvous tunnel through the relay server to targetTunnelID
// and wraps it as a standard net.Conn for peer HTTP/WebSocket traffic.
func (a *Agent) DialPeerConn(ctx context.Context, targetTunnelID string) (net.Conn, error) {
	targetTunnelID = strings.TrimSpace(targetTunnelID)
	if !ValidTunnelID(targetTunnelID) {
		return nil, fmt.Errorf("invalid target peer tunnel id %q", targetTunnelID)
	}
	a.mu.RLock()
	localMode := a.status.LocalMode
	connected := a.status.Connected
	myTunnelID := a.tunnelID
	a.mu.RUnlock()

	if localMode {
		return nil, fmt.Errorf("relay peer tunnel unavailable in local mode")
	}
	tok := strings.TrimSpace(a.cfg.HostToken)
	if tok == "" {
		return nil, fmt.Errorf("relay peer tunnel requires a server --host-token")
	}
	if !connected || myTunnelID == "" {
		return nil, fmt.Errorf("not connected to remote relay server")
	}
	if err := CheckRelayURL(a.cfg.ServerURL, a.cfg.AllowInsecure); err != nil {
		return nil, err
	}

	q := url.Values{}
	q.Set("target", targetTunnelID)
	q.Set("from", myTunnelID)
	wsURL, err := buildRelayWSURL(a.cfg.ServerURL, "/ws/peer-tunnel", q)
	if err != nil {
		return nil, err
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, 20*time.Second)
	defer dialCancel()

	opts := &websocket.DialOptions{
		HTTPClient: &http.Client{CheckRedirect: relayRedirectGuard(a.cfg.AllowInsecure)},
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer " + tok},
		},
	}
	wsConn, resp, err := websocket.Dial(dialCtx, wsURL, opts)
	if err != nil {
		if resp != nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			_ = resp.Body.Close()
			msg := strings.TrimSpace(string(body))
			if msg != "" {
				return nil, fmt.Errorf("relay peer dial (%d): %s", resp.StatusCode, msg)
			}
			return nil, fmt.Errorf("relay peer dial failed (HTTP %d): %w", resp.StatusCode, err)
		}
		return nil, fmt.Errorf("relay peer dial: %w", err)
	}
	wsConn.SetReadLimit(maxPeerBridgeFrameBytes)

	connCtx, connCancel := context.WithCancel(a.ctx)
	nc := websocket.NetConn(connCtx, wsConn, websocket.MessageBinary)
	return &cancelOnCloseConn{Conn: nc, cancel: connCancel}, nil
}

func (a *Agent) handleIncomingPeerDial(streamID, fromID, fromName string) {
	a.mu.RLock()
	myTunnelID := a.tunnelID
	a.mu.RUnlock()
	tok := strings.TrimSpace(a.cfg.HostToken)
	if myTunnelID == "" || tok == "" {
		return
	}
	if err := CheckRelayURL(a.cfg.ServerURL, a.cfg.AllowInsecure); err != nil {
		return
	}
	q := url.Values{}
	q.Set("stream_id", streamID)
	q.Set("tunnel_id", myTunnelID)
	wsURL, err := buildRelayWSURL(a.cfg.ServerURL, "/ws/peer-bridge", q)
	if err != nil {
		return
	}

	dialCtx, dialCancel := context.WithTimeout(a.ctx, 10*time.Second)
	opts := &websocket.DialOptions{
		HTTPClient: &http.Client{CheckRedirect: relayRedirectGuard(a.cfg.AllowInsecure)},
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer " + tok},
		},
	}
	wsConn, _, err := websocket.Dial(dialCtx, wsURL, opts)
	dialCancel()
	if err != nil {
		return
	}
	wsConn.SetReadLimit(maxPeerBridgeFrameBytes)

	bridgeCtx, bridgeCancel := context.WithCancel(a.ctx)
	nc := &cancelOnCloseConn{
		Conn:   websocket.NetConn(bridgeCtx, wsConn, websocket.MessageBinary),
		cancel: bridgeCancel,
	}
	defer nc.Close()

	a.cfg.OnPeerBridge(bridgeCtx, nc, fromID, fromName)
}

const (
	maxHostStatusQueryItems = 16
	maxHostStatusBodyBytes  = 16 << 10
)

type hostStatusQueryItem struct {
	TunnelID string `json:"tunnel_id"`
	Token    string `json:"token"`
}

type hostStatusRequest struct {
	Hosts []hostStatusQueryItem `json:"hosts"`
}

// HostStatusView reports the live availability of a single saved host to a PWA that
// proved possession of that host's capability token.
type HostStatusView struct {
	TunnelID   string         `json:"tunnel_id"`
	Status     string         `json:"status"` // "online" | "offline" | "revoked"
	Online     bool           `json:"online"`
	HostName   string         `json:"host_name,omitempty"`
	PeerName   string         `json:"peer_name,omitempty"`
	DXHVersion string         `json:"dxh_version,omitempty"`
	Harnesses  []core.Harness `json:"harnesses,omitempty"`
	Clients    int            `json:"clients,omitempty"`
	OfflineSec int64          `json:"offline_sec,omitempty"`
}

type hostStatusResponse struct {
	Hosts []HostStatusView `json:"hosts"`
}

// handleHostsStatus lets the PWA batch-check live online/offline/revoked status of its
// saved hosts without exposing any unauthenticated host directory. Each entry must prove
// possession of that tunnel's capability token (HMAC-derived or raw).
func (s *Server) handleHostsStatus(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxHostStatusBodyBytes)
	var req hostStatusRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}
	if len(req.Hosts) > maxHostStatusQueryItems {
		req.Hosts = req.Hosts[:maxHostStatusQueryItems]
	}

	now := time.Now()
	out := make([]HostStatusView, 0, len(req.Hosts))
	s.mu.Lock()
	for _, item := range req.Hosts {
		tid := strings.TrimSpace(item.TunnelID)
		if !ValidTunnelID(tid) {
			continue
		}
		v := HostStatusView{
			TunnelID: tid,
			Status:   "offline",
			Online:   false,
		}
		t, exists := s.tunnels[tid]
		if exists {
			if !relaySecretMatches(t.clientSecret, item.Token) {
				v.Status = "revoked"
			} else {
				v.HostName = t.hostName
				v.PeerName = t.peerName
				v.DXHVersion = t.dxhVersion
				if len(t.harnesses) > 0 {
					v.Harnesses = append([]core.Harness(nil), t.harnesses...)
				}
				v.Clients = len(t.clients)
				if t.hostOnline {
					v.Status = "online"
					v.Online = true
				} else {
					v.Status = "offline"
					if !t.hostOfflineAt.IsZero() && now.After(t.hostOfflineAt) {
						v.OfflineSec = int64(now.Sub(t.hostOfflineAt).Seconds())
					}
				}
			}
		}
		out = append(out, v)
	}
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(hostStatusResponse{Hosts: out})
}
