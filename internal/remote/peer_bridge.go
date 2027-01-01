package remote

import (
	"context"
	"crypto/subtle"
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
	// maxActivePeerBridges caps simultaneous spliced peer streams relay-wide.
	maxActivePeerBridges = 256
	// maxActivePeerBridgesPerHost caps simultaneous spliced peer streams involving a single host.
	maxActivePeerBridgesPerHost = 32
	// peerBridgeTimeout is how long /ws/peer-tunnel waits for the target host to connect /ws/peer-bridge.
	peerBridgeTimeout = 15 * time.Second
	// maxPeerBridgeFrameBytes caps individual WebSocket frames on /ws/peer-tunnel and /ws/peer-bridge.
	maxPeerBridgeFrameBytes = 1 << 20
	// peerBridgeWriteChunkBytes bounds each outbound binary WebSocket frame well below maxPeerBridgeFrameBytes.
	peerBridgeWriteChunkBytes = 64 * 1024
	// maxPeerBridgeConnsPerAgent caps concurrent inbound tunneled peer requests handled by one host.
	maxPeerBridgeConnsPerAgent = 16
	// maxConcurrentStatusQueries caps simultaneous POST /api/hosts/status requests.
	maxConcurrentStatusQueries = 32
	// bridgeSecretHeader authenticates /ws/peer-tunnel and /ws/peer-bridge to the live /ws/host session.
	bridgeSecretHeader = "X-DXH-Bridge-Secret"
)

type bridgeHandoffState int

const (
	bridgeWaiting bridgeHandoffState = iota
	bridgeDelivered
	bridgeCanceled
	bridgeRejected
)

type pendingPeerBridge struct {
	mu             sync.Mutex
	state          bridgeHandoffState
	streamID       string
	targetTunnelID string
	targetGen      uint64
	fromTunnelID   string
	fromGen        uint64
	deadline       time.Time
	readyCh        chan *websocket.Conn // buffered 1; nil signals rejection/accept failure
	doneCh         chan struct{}        // closed once when terminal
	doneOnce       sync.Once
}

func (pb *pendingPeerBridge) closeDone() {
	pb.doneOnce.Do(func() { close(pb.doneCh) })
}

// hostAuthRequired reports whether hosts must present a valid HostToken or workspace key.
func (s *Server) hostAuthRequired() bool {
	return s.cfg.HostToken != "" || len(s.cfg.WorkspaceAuth) > 0
}

// peerAllowedForScope reports whether hosts in the given workspace scope may discover and
// bridge to other hosts in that same scope. Shared HostToken (scope == "") is isolated by
// default unless EnablePeerHub is explicitly set; per-user WorkspaceAuth scopes may peer
// within their own namespace unless IsolateHosts is set.
func (s *Server) peerAllowedForScope(scope string) bool {
	if s.cfg.IsolateHosts {
		return false
	}
	if scope != "" {
		return true
	}
	return s.cfg.EnablePeerHub && s.cfg.HostToken != ""
}

// sanitizePrintableASCII strips control characters and non-printable bytes and bounds length.
func sanitizePrintableASCII(raw string, maxLen int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c >= 0x20 && c <= 0x7e {
			b.WriteByte(c)
			if maxLen > 0 && b.Len() >= maxLen {
				break
			}
		}
	}
	return strings.TrimSpace(b.String())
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
	out := make([]core.Harness, 0, 3)
	seen := make(map[core.Harness]bool, 3)
	for _, h := range in {
		switch h {
		case core.HarnessAgy, core.HarnessCodex, core.HarnessClaude:
			if !seen[h] {
				seen[h] = true
				out = append(out, h)
			}
		}
	}
	return out
}

// buildPeerRosterLocked computes the deduplicated online peer roster sorted deterministically,
// updating each online tunnel's resolvedPeerName. Caller must hold s.mu.
func (s *Server) buildPeerRosterLocked(scope string) []RelayPeerInfo {
	type onlineEntry struct {
		t        *tunnel
		baseName string
	}
	entries := make([]onlineEntry, 0, len(s.tunnels))
	for _, t := range s.tunnels {
		if t.workspace != scope || !t.hostOnline || t.hostSendQ == nil {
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
	ordered := make([]RelayPeerInfo, 0, len(entries))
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
		e.t.resolvedPeerName = name
		var harnesses []core.Harness
		if len(e.t.harnesses) > 0 {
			harnesses = append([]core.Harness(nil), e.t.harnesses...)
		}
		// Principal is always relay-scoped to the verified tunnel ID (never caller-chosen).
		ordered = append(ordered, RelayPeerInfo{
			TunnelID:   e.t.id,
			PeerID:     "relay:" + e.t.id,
			Name:       name,
			DXHVersion: sanitizePrintableASCII(e.t.dxhVersion, 32),
			Harnesses:  harnesses,
		})
	}
	return ordered
}

// broadcastPeersLocked enqueues an ordered peers_update snapshot to online hosts in one workspace while
// holding s.mu so concurrent connects/disconnects can never deliver an older roster after a newer one.
// boundedQueue.PushJSON is non-blocking and never acquires s.mu.
func (s *Server) broadcastPeersLocked(scope string) {
	if !s.peerAllowedForScope(scope) {
		return
	}
	ordered := s.buildPeerRosterLocked(scope)
	members := s.membersLocked(scope)
	var revision uint64
	if members != nil {
		revision = s.cfg.Devices.Revisions[strings.TrimPrefix(scope, devicePrefix)]
	}
	for _, info := range ordered {
		t := s.tunnels[info.TunnelID]
		others := make([]RelayPeerInfo, 0, max(0, len(ordered)-1))
		for _, other := range ordered {
			if other.TunnelID == t.id {
				continue
			}
			others = append(others, other)
		}
		update := HostEnvelope{Type: "peers_update", Peers: others}
		if t.deviceCapable {
			update.DeviceRevision = revision
			update.Members = members
		}
		t.hostSendQ.PushJSON(update, "peers_update")
	}
}

func checkBridgeSecret(expected, got string) bool {
	if expected == "" || len(got) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(got)) == 1
}

func (s *Server) rejectPendingBridge(targetTunnelID, streamID string) {
	s.mu.Lock()
	pb, ok := s.pendingBridges[streamID]
	if !ok || pb.targetTunnelID != targetTunnelID {
		s.mu.Unlock()
		return
	}
	delete(s.pendingBridges, streamID)
	s.mu.Unlock()

	pb.mu.Lock()
	if pb.state == bridgeWaiting {
		pb.state = bridgeRejected
		pb.readyCh <- nil
	}
	pb.closeDone()
	pb.mu.Unlock()
}

// An open host has no peer access. A phone-approved host must also prove its
// per-connection bridge secret below, just like a static workspace member.
func (s *Server) bridgeScopeOK(t *tunnel, r *http.Request) bool {
	if !s.peerAllowedForScope(t.workspace) {
		return false
	}
	if t.deviceCapable {
		return s.devicesEnabled() && strings.HasPrefix(t.workspace, devicePrefix) && bearerToken(r) == ""
	}
	return t.workspace == s.cfg.WorkspaceAuth[bearerToken(r)]
}

// handlePeerTunnel accepts an outbound tunnel request from a calling host, verifies its
// per-session bridge secret, asks the target host to open a matching /ws/peer-bridge socket,
// and splices the two binary WebSocket streams.
func (s *Server) handlePeerTunnel(w http.ResponseWriter, r *http.Request) {
	if !s.checkHostAuth(r) {
		http.Error(w, "unauthorized host token", http.StatusUnauthorized)
		return
	}
	callerScope := s.cfg.WorkspaceAuth[bearerToken(r)]
	if !s.peerAllowedForScope(callerScope) && !s.devicesEnabled() {
		http.Error(w, "peer hub disabled (hosts are isolated; pass --peer-hub to enable)", http.StatusForbidden)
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
	gotBridgeSec := strings.TrimSpace(r.Header.Get(bridgeSecretHeader))

	streamID, err := core.RandomToken(24)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	s.mu.Lock()
	fromT, fromOK := s.tunnels[fromID]
	if !fromOK || !s.bridgeScopeOK(fromT, r) || !fromT.hostOnline || fromT.hostSendQ == nil || fromT.hostCtx == nil {
		s.mu.Unlock()
		http.Error(w, "caller host is not online on this relay", http.StatusForbidden)
		return
	}
	if !checkBridgeSecret(fromT.bridgeSecret, gotBridgeSec) {
		s.mu.Unlock()
		http.Error(w, "unauthorized caller bridge session", http.StatusForbidden)
		return
	}
	targetT, targetOK := s.tunnels[targetID]
	if !targetOK || targetT.workspace != fromT.workspace || !targetT.hostOnline || targetT.hostSendQ == nil || targetT.hostCtx == nil {
		s.mu.Unlock()
		http.Error(w, "target peer is offline", http.StatusNotFound)
		return
	}
	if len(s.pendingBridges) >= maxPendingPeerBridges ||
		s.activeBridges >= maxActivePeerBridges ||
		s.activeByHost[fromID] >= maxActivePeerBridgesPerHost ||
		s.activeByHost[targetID] >= maxActivePeerBridgesPerHost {
		s.mu.Unlock()
		http.Error(w, "peer bridge capacity reached", http.StatusServiceUnavailable)
		return
	}

	fromName := fromT.resolvedPeerName
	if fromName == "" {
		fromName = sanitizeRelayPeerName(fromT.peerName, fromT.hostName)
	}
	fromPrincipal := "relay:" + fromT.id
	fromCtx := fromT.hostCtx
	targetCtx := targetT.hostCtx
	targetQ := targetT.hostSendQ

	pb := &pendingPeerBridge{
		streamID:       streamID,
		targetTunnelID: targetID,
		targetGen:      targetT.hostGen,
		fromTunnelID:   fromID,
		fromGen:        fromT.hostGen,
		deadline:       time.Now().Add(peerBridgeTimeout),
		readyCh:        make(chan *websocket.Conn, 1),
		doneCh:         make(chan struct{}),
	}
	s.pendingBridges[streamID] = pb
	s.activeBridges++
	s.activeByHost[fromID]++
	s.activeByHost[targetID]++
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.activeBridges--
		if s.activeByHost[fromID] <= 1 {
			delete(s.activeByHost, fromID)
		} else {
			s.activeByHost[fromID]--
		}
		if s.activeByHost[targetID] <= 1 {
			delete(s.activeByHost, targetID)
		} else {
			s.activeByHost[targetID]--
		}
		s.mu.Unlock()
	}()

	cancelPending := func() {
		s.mu.Lock()
		delete(s.pendingBridges, streamID)
		s.mu.Unlock()

		pb.mu.Lock()
		if pb.state == bridgeWaiting {
			pb.state = bridgeCanceled
		}
		pb.closeDone()
		pb.mu.Unlock()

		select {
		case c := <-pb.readyCh:
			if c != nil {
				_ = c.CloseNow()
			}
		default:
		}
	}

	if !targetQ.PushJSON(HostEnvelope{
		Type:     "peer_dial",
		StreamID: streamID,
		FromID:   fromPrincipal,
		FromName: fromName,
	}, "") {
		cancelPending()
		http.Error(w, "target peer control channel closed", http.StatusBadGateway)
		return
	}

	timer := time.NewTimer(peerBridgeTimeout)
	defer timer.Stop()

	var targetConn *websocket.Conn
	select {
	case targetConn = <-pb.readyCh:
		if targetConn == nil {
			pb.mu.Lock()
			rejected := pb.state == bridgeRejected
			pb.closeDone()
			pb.mu.Unlock()
			if rejected {
				http.Error(w, "target peer is busy", http.StatusServiceUnavailable)
			} else {
				http.Error(w, "target peer bridge failed", http.StatusBadGateway)
			}
			return
		}
	case <-timer.C:
		cancelPending()
		http.Error(w, "timed out waiting for target peer to bridge", http.StatusGatewayTimeout)
		return
	case <-r.Context().Done():
		cancelPending()
		return
	case <-fromCtx.Done():
		cancelPending()
		http.Error(w, "caller host disconnected", http.StatusBadGateway)
		return
	case <-targetCtx.Done():
		cancelPending()
		http.Error(w, "target peer disconnected", http.StatusBadGateway)
		return
	case <-s.stopCh:
		cancelPending()
		http.Error(w, "relay server shutting down", http.StatusServiceUnavailable)
		return
	}

	defer pb.closeDone()
	defer targetConn.CloseNow()

	callerConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Non-browser CLI host authenticated with HostToken + BridgeSecret.
	})
	if err != nil {
		return
	}
	defer callerConn.CloseNow()

	// Bind spliced bridge lifetime to both control sessions as well as the HTTP request & server stop.
	spliceCtx, spliceCancel := context.WithCancel(r.Context())
	defer spliceCancel()
	go func() {
		select {
		case <-fromCtx.Done():
			spliceCancel()
		case <-targetCtx.Done():
			spliceCancel()
		case <-s.stopCh:
			spliceCancel()
		case <-spliceCtx.Done():
		}
	}()

	splicePeerConns(spliceCtx, callerConn, targetConn)
}

// handlePeerBridge accepts the target host's outbound rendezvous WebSocket for a pending stream_id
// and hands it to the waiting handlePeerTunnel handler.
func (s *Server) handlePeerBridge(w http.ResponseWriter, r *http.Request) {
	if !s.checkHostAuth(r) {
		http.Error(w, "unauthorized host token", http.StatusUnauthorized)
		return
	}
	callerScope := s.cfg.WorkspaceAuth[bearerToken(r)]
	if !s.peerAllowedForScope(callerScope) && !s.devicesEnabled() {
		http.Error(w, "peer hub disabled (hosts are isolated; pass --peer-hub to enable)", http.StatusForbidden)
		return
	}
	streamID := strings.TrimSpace(r.URL.Query().Get("stream_id"))
	tunnelID := strings.TrimSpace(r.URL.Query().Get("tunnel_id"))
	if streamID == "" || !ValidTunnelID(tunnelID) {
		http.Error(w, "missing stream_id or tunnel_id", http.StatusBadRequest)
		return
	}
	gotBridgeSec := strings.TrimSpace(r.Header.Get(bridgeSecretHeader))

	s.mu.Lock()
	targetT, targetOK := s.tunnels[tunnelID]
	targetOK = targetOK && s.bridgeScopeOK(targetT, r)
	if !targetOK || !targetT.hostOnline || !checkBridgeSecret(targetT.bridgeSecret, gotBridgeSec) {
		s.mu.Unlock()
		http.Error(w, "unauthorized target bridge session", http.StatusForbidden)
		return
	}
	pb, ok := s.pendingBridges[streamID]
	if !ok || pb.targetTunnelID != tunnelID || pb.targetGen != targetT.hostGen || time.Now().After(pb.deadline) {
		s.mu.Unlock()
		http.Error(w, "unknown or expired peer bridge stream", http.StatusNotFound)
		return
	}
	delete(s.pendingBridges, streamID)
	s.mu.Unlock()

	targetConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Non-browser CLI host authenticated with HostToken + BridgeSecret.
	})
	if err != nil {
		pb.mu.Lock()
		if pb.state == bridgeWaiting {
			pb.state = bridgeCanceled
			pb.readyCh <- nil
		}
		pb.closeDone()
		pb.mu.Unlock()
		return
	}
	defer targetConn.CloseNow()

	pb.mu.Lock()
	if pb.state != bridgeWaiting {
		pb.mu.Unlock()
		return
	}
	pb.state = bridgeDelivered
	pb.readyCh <- targetConn
	pb.mu.Unlock()

	select {
	case <-pb.doneCh:
	case <-r.Context().Done():
	case <-s.stopCh:
	}
}

// splicePeerConns bidirectionally copies raw byte streams between two WebSocket connections
// using 32 KiB buffers (zero full-body buffering) while enforcing maxPeerBridgeFrameBytes.
func splicePeerConns(parentCtx context.Context, a, b *websocket.Conn) {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	na := websocket.NetConn(ctx, a, websocket.MessageBinary)
	nb := websocket.NetConn(ctx, b, websocket.MessageBinary)
	// Restore per-frame read limits AFTER websocket.NetConn (which resets SetReadLimit to -1).
	a.SetReadLimit(maxPeerBridgeFrameBytes)
	b.SetReadLimit(maxPeerBridgeFrameBytes)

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

// bridgeNetConn wraps a websocket.NetConn so outbound writes are chunked below maxPeerBridgeFrameBytes
// and closing the connection cancels its lifetime context.
type bridgeNetConn struct {
	net.Conn
	cancel context.CancelFunc
	once   sync.Once
}

func (c *bridgeNetConn) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > peerBridgeWriteChunkBytes {
			chunk = chunk[:peerBridgeWriteChunkBytes]
		}
		n, err := c.Conn.Write(chunk)
		total += n
		if err != nil {
			return total, err
		}
		p = p[n:]
	}
	return total, nil
}

func (c *bridgeNetConn) Close() error {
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

func (a *Agent) bridgeDialOptions(token, secret string) *websocket.DialOptions {
	headers := make(http.Header)
	headers.Set(bridgeSecretHeader, secret)
	if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	return &websocket.DialOptions{
		HTTPClient: &http.Client{CheckRedirect: relayRedirectGuard(a.cfg.AllowInsecure)},
		HTTPHeader: headers,
	}
}

// RelayPeers returns a snapshot of the other dxh hosts currently online on the same
// authenticated relay server. Always empty in local mode or on unauthenticated relays.
func (a *Agent) RelayPeers() []RelayPeerInfo {
	peers, _ := a.RelayPeerRoster()
	return peers
}

// RelayPeerRoster reads the live peers and refresh state together. An empty
// peers_update is authoritative, unlike the gap before the first update.
func (a *Agent) RelayPeerRoster() (peers []RelayPeerInfo, pending bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return cloneRelayPeers(a.relayPeers), a.relayPeersPending
}

// RelayPeerHubActive reports whether the relay confirmed peer access for
// this agent's configured credential or phone-approved membership.
func (a *Agent) RelayPeerHubActive() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status.Connected && !a.status.LocalMode && a.peerAuthorizedLocked() && a.relayPeerHub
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
	bridgeSec := a.bridgeSecret
	sessionCtx := a.connCtx
	allowed := a.peerAuthorizedLocked() && a.relayPeerHub
	a.mu.RUnlock()

	if localMode {
		return nil, fmt.Errorf("relay peer tunnel unavailable in local mode")
	}
	tok := strings.TrimSpace(a.cfg.HostToken)
	if !allowed {
		return nil, fmt.Errorf("relay peer tunnel requires workspace membership")
	}
	if !connected || myTunnelID == "" || bridgeSec == "" || sessionCtx == nil {
		return nil, fmt.Errorf("not connected to a peer-hub-enabled remote relay server")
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

	opts := a.bridgeDialOptions(tok, bridgeSec)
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

	connCtx, connCancel := context.WithCancel(sessionCtx)
	nc := websocket.NetConn(connCtx, wsConn, websocket.MessageBinary)
	wsConn.SetReadLimit(maxPeerBridgeFrameBytes)
	return &bridgeNetConn{Conn: nc, cancel: connCancel}, nil
}

func (a *Agent) handleIncomingPeerDial(sessionCtx context.Context, streamID, fromID, fromName string) {
	a.mu.RLock()
	myTunnelID := a.tunnelID
	bridgeSec := a.bridgeSecret
	a.mu.RUnlock()
	tok := strings.TrimSpace(a.cfg.HostToken)
	if myTunnelID == "" || bridgeSec == "" {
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

	dialCtx, dialCancel := context.WithTimeout(sessionCtx, 10*time.Second)
	opts := a.bridgeDialOptions(tok, bridgeSec)
	wsConn, _, err := websocket.Dial(dialCtx, wsURL, opts)
	dialCancel()
	if err != nil {
		return
	}

	bridgeCtx, bridgeCancel := context.WithCancel(sessionCtx)
	nc := &bridgeNetConn{
		Conn:   websocket.NetConn(bridgeCtx, wsConn, websocket.MessageBinary),
		cancel: bridgeCancel,
	}
	wsConn.SetReadLimit(maxPeerBridgeFrameBytes)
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
	TunnelID        string         `json:"tunnel_id"`
	Status          string         `json:"status"` // "online" | "offline"
	Online          bool           `json:"online"`
	HostName        string         `json:"host_name,omitempty"`
	PeerName        string         `json:"peer_name,omitempty"`
	DXHVersion      string         `json:"dxh_version,omitempty"`
	Harnesses       []core.Harness `json:"harnesses,omitempty"`
	Clients         int            `json:"clients,omitempty"`
	SessionCount    int            `json:"session_count,omitempty"`
	RunningCount    int            `json:"running_count,omitempty"`
	NeedsInputCount int            `json:"needs_input_count,omitempty"`
	OfflineSec      int64          `json:"offline_sec,omitempty"`
}

type hostStatusResponse struct {
	Results []HostStatusView `json:"results"`
	Hosts   []HostStatusView `json:"hosts"`
}

// handleHostsStatus lets the PWA batch-check live online/offline status of its saved hosts
// without exposing any unauthenticated host directory or tunnel-existence oracle. Each entry
// must prove possession of that tunnel's capability token (HMAC-derived or raw); unknown IDs
// and invalid tokens return the exact same metadata-free "offline" result.
func (s *Server) handleHostsStatus(w http.ResponseWriter, r *http.Request) {
	release, ok := acquirePending(s.statusSem)
	if !ok {
		http.Error(w, "too many concurrent status requests", http.StatusServiceUnavailable)
		return
	}
	defer release()

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()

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
			out = append(out, HostStatusView{
				TunnelID: tid,
				Status:   "invalid",
				Online:   false,
			})
			continue
		}
		v := HostStatusView{
			TunnelID: tid,
			Status:   "offline",
			Online:   false,
		}
		if t, exists := s.tunnels[tid]; exists && relaySecretMatches(t.clientSecret, strings.TrimSpace(item.Token)) {
			v.HostName = t.hostName
			v.PeerName = t.peerName
			v.DXHVersion = sanitizePrintableASCII(t.dxhVersion, 32)
			if len(t.harnesses) > 0 {
				v.Harnesses = append([]core.Harness(nil), t.harnesses...)
			}
			v.Clients = len(t.clients)
			if t.hostOnline {
				v.Status = "online"
				v.Online = true
				v.SessionCount = t.sessionCount
				v.RunningCount = t.runningCount
				v.NeedsInputCount = t.needsInputCount
			} else {
				v.Status = "offline"
				if !t.hostOfflineAt.IsZero() && now.After(t.hostOfflineAt) {
					v.OfflineSec = int64(now.Sub(t.hostOfflineAt).Seconds())
				}
			}
		}
		out = append(out, v)
	}
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(hostStatusResponse{Results: out, Hosts: out})
}
