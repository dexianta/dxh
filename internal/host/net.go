package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

// Settings the phone link and peers keep.
const (
	remoteAutostartKey   = "remote_autostart" // "relay" | "local" | "local:<addr>" | "" (off)
	remoteIdentityPrefix = "remote_identity:"
	// remoteInsecureKey holds the relay URL the user explicitly allowed over plain HTTP
	// (`/remote-server <url> insecure`); any other plain-HTTP relay is refused.
	remoteInsecureKey = "remote_insecure_relay"

	settingPeerListenEnabled = "peer_listen_enabled"
	settingPeerLocalID       = "peer_local_id"
	settingPeerName          = "peer_name"
)

// UpdateFunc updates the dxh binary in place, for a peer or paired phone that asks this host to update.
type UpdateFunc func(ctx context.Context, checkOnly bool, targetVersion string) (UpdateOutcome, error)

// RestartServerFunc restarts the hosting dxh server (now=true interrupts & auto-resumes work
// in flight; now=false restarts once work in flight finishes).
type RestartServerFunc func(now bool) error

// UpdateOutcome is what an UpdateFunc did.
type UpdateOutcome struct {
	CurrentVersion string
	LatestVersion  string
	ExecutablePath string
	Updated        bool
	UpToDate       bool
}

// network is the phone link and the peer connections. It implements backend.Network.
type network struct {
	mgr           *manager.Manager
	st            *store.Store
	ownsLock      bool // confirmed sole owner of the database: may run the peer listener
	update        UpdateFunc
	restartServer RestartServerFunc
	workReason    func() string
	onWindow      func(http.ResponseWriter, *http.Request, store.PeerRecord)

	lifecycle  sync.Mutex // serializes phone and peer listener transitions without blocking status callbacks
	closed     bool       // guarded by lifecycle
	mu         sync.Mutex
	agent      *remote.Agent
	agentGen   uint64 // bumped whenever the agent changes, so a stopped agent's callbacks are ignored
	status     remote.AgentStatus
	relayPeers []remote.RelayPeerInfo
	openTask   string // the session a window has open: the phone's default session

	peerMu          sync.Mutex
	peerServer      *peer.Server
	relayPeerServer *peer.Server

	viewMu   sync.Mutex
	views    map[string]*peer.StreamClient
	nextView int

	reloadMu sync.Mutex
	reload   *pendingReload // the latest reload a peer asked for, for every window
}

type pendingReload struct {
	req     backend.ReloadRequest
	readyAt time.Time
	gen     uint64 // counts reloads, so each window takes each one once
}

func newNetwork(mgr *manager.Manager, ownsLock bool, update UpdateFunc, restartServer RestartServerFunc, workReason func() string, onWindow func(http.ResponseWriter, *http.Request, store.PeerRecord)) *network {
	return &network{
		mgr:           mgr,
		st:            mgr.Store(),
		ownsLock:      ownsLock,
		update:        update,
		restartServer: restartServer,
		workReason:    workReason,
		onWindow:      onWindow,
		views:         map[string]*peer.StreamClient{},
	}
}

func (n *network) notify(kind string) { n.mgr.Notify("", kind) }

// autostart brings back what was running when this host last stopped: the peer listener, and
// the phone link (reusing its saved identity, so the phone reconnects on its own). It reports
// whether the phone link came back.
func (n *network) autostart() bool {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()

	if n.closed || !n.ownsLock {
		return false
	}
	if n.mgr.Setting(settingPeerListenEnabled) == "1" {
		_, _ = n.ensurePeerServer("")
	}
	// No window has reported its open session yet: the phone opens on the newest one, as the
	// window would (and takes its folder for new sessions).
	n.mu.Lock()
	seed := n.openTask == ""
	n.mu.Unlock()
	if seed {
		if snaps := n.mgr.SortedSnapshots(); len(snaps) > 0 {
			n.mu.Lock()
			if n.openTask == "" {
				n.openTask = snaps[0].Task.ID
			}
			n.mu.Unlock()
		}
	}
	var err error
	switch mode := strings.TrimSpace(n.mgr.Setting(remoteAutostartKey)); {
	case mode == "relay":
		srv, tok := n.mgr.RemoteConfig()
		if strings.TrimSpace(srv) == "" {
			return false
		}
		err = n.startAgent(srv, tok, "")
	case mode == "local":
		err = n.startAgent("", "", "")
	case strings.HasPrefix(mode, "local:"):
		err = n.startAgent("", "", strings.TrimPrefix(mode, "local:"))
	default:
		return false
	}
	return err == nil
}

func (n *network) close() {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()
	if n.closed {
		return
	}
	n.closed = true

	n.stopAgent(false)
	n.peerMu.Lock()
	srvs := []*peer.Server{n.peerServer, n.relayPeerServer}
	n.peerServer, n.relayPeerServer = nil, nil
	n.peerMu.Unlock()
	for _, s := range srvs {
		if s != nil {
			_ = s.Close()
		}
	}
	n.viewMu.Lock()
	views := n.views
	n.views = map[string]*peer.StreamClient{}
	n.viewMu.Unlock()
	for _, sc := range views {
		_ = sc.Close()
	}
}

// setOpenTask makes taskID the phone's default session.
func (n *network) setOpenTask(taskID string) {
	n.mu.Lock()
	n.openTask = taskID
	agent := n.agent
	n.mu.Unlock()
	if agent != nil && taskID != "" {
		agent.SetDefaultTaskID(taskID)
	}
}

// ---- phone link ----

func (n *network) RemoteState() backend.RemoteState {
	n.mu.Lock()
	agent, st := n.agent, backend.RemoteState{Status: n.status, Peers: append([]remote.RelayPeerInfo(nil), n.relayPeers...)}
	n.mu.Unlock()
	if agent != nil {
		st.Running = true
		st.Status = agent.Status()
		st.Peers = agent.RelayPeers()
		st.HubActive = agent.RelayPeerHubActive()
	}
	return st
}

func (n *network) RemoteStart(serverURL, hostToken, localListen string) error {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()
	return n.startAgent(serverURL, hostToken, localListen)
}

func (n *network) startAgent(serverURL, hostToken, localListen string) error {
	if n.closed {
		return errors.New("host is closed")
	}
	n.stopAgent(false)

	// Scope the saved mode to the enrollment. Switching back to a personal
	// relay or workspace must not reuse gateway settings or identities.
	gatewayMode := serverURL != "" && n.mgr.Setting("remote_gateway_mode") == "1" && !remote.IsWorkspaceKey(hostToken)
	if gatewayMode {
		if saved := n.mgr.Setting("remote_server"); saved != "" {
			gatewayMode = saved == serverURL && n.mgr.Setting("remote_token") == hostToken
		}
	}
	var ident remote.Identity
	var idKey string
	if remote.IsWorkspaceKey(hostToken) {
		idKey = "workspace_identity:" + remote.DeriveRelayAuthToken(hostToken)
		ident = remote.Identity{}
		_ = json.Unmarshal([]byte(n.mgr.Setting(idKey)), &ident)
	} else if !gatewayMode && !strings.HasPrefix(strings.TrimSpace(hostToken), "dxgh_") {
		ident, idKey = n.loadRemoteIdentity(serverURL)
	}
	n.mu.Lock()
	n.agentGen++
	gen := n.agentGen
	openTask := n.openTask
	n.mu.Unlock()
	defCwd := ""
	if snap, ok := n.mgr.SnapshotMeta(openTask); ok {
		defCwd = snap.Task.Cwd
	}
	peerID, peerName := n.localPeerIdentity()
	var onPeerBridge func(ctx context.Context, conn net.Conn, fromID, fromName string)
	if strings.TrimSpace(serverURL) != "" {
		onPeerBridge = func(ctx context.Context, conn net.Conn, fromID, fromName string) {
			srv := n.peerHandlerForRelay()
			if srv == nil {
				_ = conn.Close()
				return
			}
			srv.ServeRelayConn(ctx, conn, fromID, fromName)
		}
	}
	var onRemoteUpdate func(ctx context.Context, checkOnly bool, targetVersion string) (remote.UpdateOutcome, error)
	if n.update != nil {
		onRemoteUpdate = func(ctx context.Context, checkOnly bool, targetVersion string) (remote.UpdateOutcome, error) {
			res, err := n.update(ctx, checkOnly, strings.TrimSpace(targetVersion))
			if err != nil {
				return remote.UpdateOutcome{}, err
			}
			if res.Updated && !checkOnly {
				n.stageWindowReload(res.ExecutablePath, res.LatestVersion)
			}
			return remote.UpdateOutcome{
				CurrentVersion: res.CurrentVersion,
				LatestVersion:  res.LatestVersion,
				ExecutablePath: res.ExecutablePath,
				Updated:        res.Updated,
				UpToDate:       res.UpToDate,
			}, nil
		}
	}
	mgr := n.mgr
	agent, err := remote.StartAgent(mgr, remote.AgentConfig{
		ServerURL:       serverURL,
		GatewayMode:     gatewayMode,
		HostToken:       hostToken,
		AllowInsecure:   n.remoteRelayInsecureOK(serverURL),
		LocalListenAddr: localListen,
		DefaultTaskID:   openTask,
		DefaultCwd:      defCwd,
		PeerName:        peerName,
		PeerID:          peerID,
		OnUpdate:        onRemoteUpdate,
		OnRestartServer: n.restartServer,
		WorkReason:      n.workReason,
		OnStatus: func(st remote.AgentStatus) {
			n.mu.Lock()
			current := n.agentGen == gen
			if current {
				n.status = st
			}
			n.mu.Unlock()
			if current {
				n.notify(manager.UpdateRemote)
			}
		},
		OnPeersChanged: func(peers []remote.RelayPeerInfo) {
			n.mu.Lock()
			current := n.agentGen == gen
			if current {
				n.relayPeers = peers
			}
			n.mu.Unlock()
			if current {
				n.notify(manager.UpdateRemote)
				n.notify(manager.UpdatePeers)
			}
		},
		OnPeerBridge: onPeerBridge,
		Identity:     ident,
		OnIdentity: func(id remote.Identity) error {
			b, err := json.Marshal(id)
			if err != nil {
				return err
			}
			return mgr.SaveSetting(idKey, string(b))
		},
	})
	if err != nil {
		return err
	}
	// Remember that remote control is on, so a restart brings it back.
	autostart := "local"
	switch {
	case strings.TrimSpace(serverURL) != "":
		autostart = "relay"
	case strings.TrimSpace(localListen) != "":
		autostart = "local:" + strings.TrimSpace(localListen)
	}
	_ = n.mgr.SaveSetting(remoteAutostartKey, autostart)
	st := agent.Status()
	n.mu.Lock()
	n.agent = agent
	n.status = st
	local := st.LocalMode
	n.mu.Unlock()
	if !local && st.GatewayURL == "" {
		peer.SetRelayDialer(agent.DialPeerConn)
	} else {
		peer.SetRelayDialer(nil)
	}
	n.notify(manager.UpdateRemote)
	n.notify(manager.UpdatePeers)
	return nil
}

func (n *network) RemoteStop(revoke bool) error {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()

	n.mu.Lock()
	agent := n.agent
	n.mu.Unlock()
	if agent == nil {
		return errors.New("remote control is not running")
	}
	status := agent.Status()
	local := status.LocalMode
	confirmed := false
	if revoke {
		var err error
		confirmed, err = agent.RevokeWorkspaceLink()
		if err != nil {
			return err
		}
	}
	n.stopAgent(revoke && !confirmed)
	if revoke {
		// Explicitly off: don't come back on restart, and really revoke the link (forget the saved
		// identity, so turning it on again issues a new link and QR).
		_ = n.mgr.SaveSetting(remoteAutostartKey, "")
		if status.GatewayURL != "" {
			return nil
		}
		if _, tok := n.mgr.RemoteConfig(); !local && remote.IsWorkspaceKey(tok) {
			_ = n.mgr.SaveSetting("workspace_identity:"+remote.DeriveRelayAuthToken(tok), "")
		} else {
			n.forgetRemoteIdentity(local)
		}
	}
	return nil
}

func (n *network) RemoteRotate() (string, error) {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()

	n.mu.Lock()
	agent := n.agent
	n.mu.Unlock()
	if agent == nil {
		return "", errors.New("remote control is not running")
	}
	url, err := agent.Rotate()
	if err == nil {
		n.notify(manager.UpdateRemote)
	}
	return url, err
}

func (n *network) RemoteMoveRelay(serverURL, hostToken string) (int, error) {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()
	if n.closed {
		return 0, errors.New("host is closed")
	}

	n.mu.Lock()
	old := n.agent
	n.agent = nil
	n.agentGen++
	n.status = remote.AgentStatus{}
	n.relayPeers = nil
	n.mu.Unlock()
	peer.SetRelayDialer(nil)
	told := 0
	if old != nil {
		// The same link carries on at the new address: tell connected phones where it is, and
		// leave the tunnel to the next agent rather than revoking it.
		told = old.AnnounceRelayMove(serverURL)
		old.StopKeepingLink()
	}
	n.notify(manager.UpdateRemote)
	return told, n.startAgent(serverURL, hostToken, "")
}

// stopAgent tears down the phone link. revoke is only for turning remote control off on purpose;
// otherwise the relay keeps the tunnel in its disconnect grace and phones stay attached.
func (n *network) stopAgent(revoke bool) {
	n.mu.Lock()
	agent := n.agent
	n.agent = nil
	n.agentGen++
	n.status = remote.AgentStatus{}
	n.relayPeers = nil
	n.mu.Unlock()
	if agent == nil {
		return
	}
	peer.SetRelayDialer(nil)
	if revoke {
		agent.Stop()
	} else {
		agent.StopKeepingLink()
	}
	n.notify(manager.UpdateRemote)
	n.notify(manager.UpdatePeers)
}

// remoteRelayInsecureOK reports whether the user opted in to serverURL being plain HTTP.
func (n *network) remoteRelayInsecureOK(serverURL string) bool {
	srv := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	return srv != "" && strings.TrimRight(strings.TrimSpace(n.mgr.Setting(remoteInsecureKey)), "/") == srv
}

// remoteIdentityKey is where the phone-link identity is saved: one for every relay (so moving to a
// new relay address keeps the same link) and one for local mode.
func remoteIdentityKey(serverURL string) string {
	if strings.TrimSpace(serverURL) != "" {
		return remoteIdentityPrefix + "relay"
	}
	return remoteIdentityPrefix + "local"
}

// legacyRemoteIdentityKeys are identities older versions saved per relay URL
// ("remote_identity:<url>"), the most recently saved first.
func (n *network) legacyRemoteIdentityKeys() []string {
	var keys []string
	for _, k := range n.mgr.SettingKeysWithPrefix(remoteIdentityPrefix) {
		if k != remoteIdentityKey("relay") && k != remoteIdentityKey("") {
			keys = append(keys, k)
		}
	}
	return keys
}

// loadRemoteIdentity is the saved phone-link identity for serverURL, and the key it's saved
// under. A relay identity an older version saved per URL is adopted: the one for this URL first,
// otherwise the most recent, so upgrading or moving keeps the link.
func (n *network) loadRemoteIdentity(serverURL string) (remote.Identity, string) {
	key := remoteIdentityKey(serverURL)
	raw := n.mgr.Setting(key)
	if raw == "" && strings.TrimSpace(serverURL) != "" {
		legacy := n.legacyRemoteIdentityKeys()
		pick := ""
		if len(legacy) > 0 {
			pick = legacy[0]
		}
		cur := remoteIdentityPrefix + strings.TrimRight(strings.TrimSpace(serverURL), "/")
		for _, k := range legacy {
			if k == cur {
				pick = k
			}
		}
		if pick != "" {
			raw = n.mgr.Setting(pick)
			_ = n.mgr.SaveSetting(key, raw)
		}
	}
	var ident remote.Identity
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &ident)
	}
	return ident, key
}

// forgetRemoteIdentity revokes the saved link for local mode or for relays (including identities
// older versions saved per relay URL, which would otherwise be adopted again).
func (n *network) forgetRemoteIdentity(local bool) {
	if local {
		_ = n.mgr.SaveSetting(remoteIdentityKey(""), "")
		return
	}
	_ = n.mgr.SaveSetting(remoteIdentityKey("relay"), "")
	for _, k := range n.legacyRemoteIdentityKeys() {
		_ = n.mgr.SaveSetting(k, "")
	}
}

// ---- peers ----

func (n *network) localPeerIdentity() (peerID, peerName string) {
	if n.st != nil {
		if savedID, err := n.st.GetSetting(settingPeerLocalID); err == nil && strings.TrimSpace(savedID) != "" {
			peerID = strings.TrimSpace(savedID)
		} else if genID, err := peer.NewPeerID(); err == nil {
			peerID = genID
			_ = n.st.SetSetting(settingPeerLocalID, peerID)
		}
	}
	if host, err := os.Hostname(); err == nil {
		if sanitized := peer.SanitizePeerName(host); peer.ValidPeerName(sanitized) {
			peerName = sanitized
		}
	}
	if peerName == "" && n.st != nil {
		if savedName, err := n.st.GetSetting(settingPeerName); err == nil && peer.ValidPeerName(savedName) {
			peerName = savedName
		}
	}
	if peerName == "" {
		peerName = peer.SanitizePeerName("")
	}
	if n.mgr != nil && n.mgr.Setting(settingPeerName) != peerName {
		_ = n.mgr.SaveSetting(settingPeerName, peerName)
	}
	return peerID, peerName
}

// peerHandlerForRelay is the peer.Server that answers peer connections tunnelled through the
// relay: the direct listener when it runs, otherwise a relay-only server (no TCP port).
func (n *network) peerHandlerForRelay() *peer.Server {
	n.peerMu.Lock()
	defer n.peerMu.Unlock()
	if !n.ownsLock || n.st == nil {
		return nil
	}
	if n.peerServer != nil {
		return n.peerServer
	}
	if n.relayPeerServer != nil {
		return n.relayPeerServer
	}
	srv, err := peer.NewRelayServer(peer.ServerConfig{Store: n.st, Manager: n.mgr, OnUpdate: n.handleInboundUpdate, OnWindow: n.onWindow})
	if err != nil {
		return nil
	}
	n.relayPeerServer = srv
	return srv
}

func (n *network) ensurePeerServer(listenAddr string) (*peer.Server, error) {
	if n.closed {
		return nil, errors.New("host is closed")
	}
	n.peerMu.Lock()
	if n.peerServer != nil {
		srv := n.peerServer
		n.peerMu.Unlock()
		return srv, nil
	}
	n.peerMu.Unlock()
	if !n.ownsLock {
		return nil, fmt.Errorf("cannot start peer listener: another dxh instance holds the database lock")
	}
	srv, err := peer.StartServer(peer.ServerConfig{Store: n.st, Manager: n.mgr, ListenAddr: listenAddr, OnUpdate: n.handleInboundUpdate, OnWindow: n.onWindow})
	if err != nil {
		return nil, err
	}
	n.peerMu.Lock()
	if n.peerServer != nil {
		existing := n.peerServer
		n.peerMu.Unlock()
		_ = srv.Close()
		return existing, nil
	}
	n.peerServer = srv
	n.peerMu.Unlock()
	n.notify(manager.UpdatePeers)
	return srv, nil
}

func listenerState(srv *peer.Server) backend.PeerListenerState {
	if srv == nil {
		return backend.PeerListenerState{}
	}
	return backend.PeerListenerState{Running: true, Name: srv.PeerName(), URL: srv.AdvertisedBaseURL()}
}

func (n *network) PeerListener() backend.PeerListenerState {
	n.peerMu.Lock()
	defer n.peerMu.Unlock()
	return listenerState(n.peerServer)
}

func (n *network) PeerListen(listenAddr string) (backend.PeerListenerState, error) {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()

	srv, err := n.ensurePeerServer(listenAddr)
	if err != nil {
		return backend.PeerListenerState{}, err
	}
	_ = n.mgr.SaveSetting(settingPeerListenEnabled, "1")
	return listenerState(srv), nil
}

func (n *network) PeerStopListen() error {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()
	if n.closed {
		return errors.New("host is closed")
	}

	if !n.ownsLock {
		return fmt.Errorf("cannot stop peer listener: another dxh instance holds the database lock")
	}
	n.peerMu.Lock()
	srv := n.peerServer
	n.peerServer = nil
	n.peerMu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	_ = n.mgr.SaveSetting(settingPeerListenEnabled, "0")
	n.notify(manager.UpdatePeers)
	return nil
}

func (n *network) PeerInvite() (string, time.Time, error) {
	n.lifecycle.Lock()
	defer n.lifecycle.Unlock()

	srv, err := n.ensurePeerServer("")
	if err != nil {
		return "", time.Time{}, err
	}
	_ = n.mgr.SaveSetting(settingPeerListenEnabled, "1")
	return srv.MintInvite(peer.DefaultInviteTTL)
}

func stripTerminalControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}

type resolvedPeer struct {
	entry  backend.PeerEntry
	record store.PeerRecord // with credentials; never leaves the host
}

// mergedPeers combines live relay peers with saved direct peers. When a live relay peer and a
// saved direct peer share a name both stay selectable: the relay peer keeps "@name" and the saved
// one becomes "@name-direct", so older direct-paired tasks stay reachable and removing a peer
// never deletes a hidden row.
func (n *network) mergedPeers() []resolvedPeer {
	var out []resolvedPeer
	used := map[string]bool{}
	var saved []store.PeerRecord
	if n.st != nil {
		saved, _ = n.st.ListPeers()
	}

	for _, rp := range n.RemoteState().Peers {
		name := strings.ToLower(stripTerminalControl(rp.Name))
		if name == "" || used[name] {
			continue
		}
		used[name] = true
		id := strings.TrimSpace(rp.PeerID)
		if id == "" {
			id = "relay:" + rp.TunnelID
		}
		rec := store.PeerRecord{ID: id, Name: name, URL: peer.FormatRelayPeerURL(rp.TunnelID)}
		var hs []core.Harness
		for _, h := range rp.Harnesses {
			if s := stripTerminalControl(string(h)); s != "" {
				hs = append(hs, core.Harness(s))
			}
		}
		out = append(out, resolvedPeer{record: rec, entry: backend.PeerEntry{
			ID: id, Name: name, URL: rec.URL, ViaRelay: true,
			ShadowsDirect: n.hasSavedPeer(name),
			Version:       strings.TrimPrefix(stripTerminalControl(rp.DXHVersion), "v"),
			Harnesses:     hs,
		}})
	}
	for _, p := range saved {
		base := strings.ToLower(stripTerminalControl(p.Name))
		if base == "" {
			continue
		}
		disp := base
		if used[disp] {
			cand := base + "-direct"
			for i := 2; used[cand]; i++ {
				cand = fmt.Sprintf("%s-direct-%d", base, i)
			}
			disp = cand
		}
		used[disp] = true
		rec := p
		rec.Name = disp
		out = append(out, resolvedPeer{record: rec, entry: backend.PeerEntry{
			ID: p.ID, Name: disp, URL: p.URL, StorageName: p.Name, LastSeenAt: p.LastSeenAt,
		}})
	}
	return out
}

func (n *network) hasSavedPeer(name string) bool {
	if n.st == nil {
		return false
	}
	_, err := n.st.GetPeerByName(name)
	return err == nil
}

func (n *network) PeerEntries() []backend.PeerEntry {
	merged := n.mergedPeers()
	out := make([]backend.PeerEntry, len(merged))
	for i, rp := range merged {
		out[i] = rp.entry
	}
	return out
}

func (n *network) resolvePeer(name string) (store.PeerRecord, bool) {
	want := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if want == "" {
		return store.PeerRecord{}, false
	}
	for _, rp := range n.mergedPeers() {
		if strings.ToLower(strings.TrimSpace(rp.record.Name)) == want {
			return rp.record, true
		}
	}
	return store.PeerRecord{}, false
}

// errPeerNotFound indicates the requested peer does not exist (or was removed) in the local
// server's peer roster, so a proxied window should fail permanently instead of redialing.
var errPeerNotFound = errors.New("peer not found")

// resolveRef is the peer ref names: by name alone, or exactly the peer it pinned.
func (n *network) resolveRef(ref backend.PeerRef) (store.PeerRecord, error) {
	if ref.ID == "" && ref.URL == "" {
		if p, ok := n.resolvePeer(ref.Name); ok {
			return p, nil
		}
		return store.PeerRecord{}, fmt.Errorf("peer %q: %w", ref.Name, errPeerNotFound)
	}
	for _, rp := range n.mergedPeers() {
		if rp.record.ID == ref.ID && rp.record.URL == ref.URL {
			return rp.record, nil
		}
	}
	return store.PeerRecord{}, fmt.Errorf("peer %q is no longer available: %w", ref.Name, errPeerNotFound)
}

func (n *network) PeerDelete(storageName string) (bool, error) {
	if n.st == nil {
		return false, errors.New("no database")
	}
	ok, err := n.st.DeletePeerByName(storageName)
	if ok {
		n.notify(manager.UpdatePeers)
	}
	return ok, err
}

// relayDialer reaches relay peers through the phone link's relay connection.
func (n *network) relayDialer() peer.RelayDialFunc {
	n.mu.Lock()
	agent := n.agent
	n.mu.Unlock()
	if agent != nil && !agent.Status().LocalMode {
		return agent.DialPeerConn
	}
	return nil
}

func (n *network) peerClient() *peer.Client {
	if d := n.relayDialer(); d != nil {
		return peer.NewClientWithRelayDialer(d)
	}
	return peer.NewClient()
}

func (n *network) PeerPair(inv peer.InviteURI) (backend.PeerPairResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	n.peerMu.Lock()
	srv := n.peerServer
	n.peerMu.Unlock()

	callerName := ""
	if srv != nil {
		callerName = srv.PeerName()
	} else {
		_, callerName = n.localPeerIdentity()
	}
	req := peer.PairRequest{CallerName: callerName, CallerVersion: core.Version}
	var localInboundHash string
	if srv != nil {
		if tok, err := core.RandomToken(32); err == nil {
			req.CallerURL = srv.AdvertisedBaseURL()
			req.CallerToken = tok
			localInboundHash = peer.TokenHash(tok)
		}
	}
	resp, err := peer.NewClient().Pair(ctx, inv, req)
	if err != nil {
		return backend.PeerPairResult{}, err
	}
	peerID, err := peer.NewPeerID()
	if err != nil {
		return backend.PeerPairResult{}, err
	}
	rec := store.PeerRecord{
		ID:               peerID,
		Name:             inv.Name,
		URL:              inv.URL,
		OutboundToken:    resp.IssuedToken,
		InboundTokenHash: localInboundHash,
		LastSeenAt:       time.Now(),
		CreatedAt:        time.Now(),
	}
	if err := n.st.CreatePeer(rec); err != nil {
		return backend.PeerPairResult{}, err
	}
	n.notify(manager.UpdatePeers)
	return backend.PeerPairResult{PeerName: rec.Name, PeerURL: rec.URL, MutualPaired: resp.MutualPaired, DXHVersion: resp.DXHVersion}, nil
}

func (n *network) PeerPing(peerName string) ([]backend.PeerPingResult, error) {
	var targets []store.PeerRecord
	if peerName != "" {
		p, ok := n.resolvePeer(peerName)
		if !ok {
			return nil, fmt.Errorf("peer %q not found", peerName)
		}
		targets = append(targets, p)
	} else {
		for _, rp := range n.mergedPeers() {
			targets = append(targets, rp.record)
		}
	}
	results := peer.PingPeerList(n.st, targets, n.peerClient())
	out := make([]backend.PeerPingResult, len(results))
	for i, r := range results {
		out[i] = backend.PeerPingResult{
			Name:        r.Peer.Name,
			ViaRelay:    peer.IsRelayPeerURL(r.Peer.URL),
			InboundOnly: r.InboundOnly(),
			Version:     r.Version,
			Latency:     r.Latency,
		}
		if r.Err != nil {
			out[i].Err = r.Err.Error()
		}
	}
	n.notify(manager.UpdatePeers) // pinging records when each peer last answered
	return out, nil
}

func (n *network) PeerTasks(peerName string) ([]peer.PeerTaskSummary, error) {
	p, ok := n.resolvePeer(peerName)
	if !ok {
		return nil, fmt.Errorf("peer %q not found", peerName)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := n.peerClient().ListTasks(ctx, p)
	return resp.Tasks, err
}

func (n *network) PeerCatalog(ctx context.Context, target backend.PeerRef) ([]peer.PeerTaskSummary, error) {
	p, err := n.resolveRef(target)
	if err != nil {
		return nil, err
	}
	return n.peerClient().CatalogSessions(ctx, p)
}

func (n *network) PeerResolveRepo(target backend.PeerRef, cwd string) (backend.PeerRepoResult, error) {
	p, err := n.resolveRef(target)
	if err != nil {
		return backend.PeerRepoResult{PeerName: target.Name, PeerID: target.ID, PeerURL: target.URL}, err
	}
	res := backend.PeerRepoResult{PeerName: p.Name, PeerID: p.ID, PeerURL: p.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	pf, err := manager.PreflightFork(ctx, cwd)
	if err != nil || !pf.IsGitRepo {
		return res, err
	}
	res.IsGitRepo = true
	res.Repo, err = n.peerClient().ResolveRepo(ctx, p, peer.ResolveRepoRequest{
		RepoName:   filepath.Base(pf.MainRepoRoot),
		OriginURL:  pf.OriginURL,
		RootCommit: pf.RootCommit,
		BaseCommit: pf.BaseCommit,
	})
	return res, err
}

func (n *network) PeerFork(target backend.PeerRef, req manager.ForkRequest, destMode, destPath string) (peer.ForkResponse, error) {
	p, err := n.resolveRef(target)
	if err != nil {
		if target.ID == "" && target.URL == "" {
			err = fmt.Errorf("%w — connect both hosts to the same dxh server (--host-token) or register with /peer add", err)
		}
		return peer.ForkResponse{}, err
	}
	// Room for the peer's catch-up fetch (up to a minute) plus the upload.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	return peer.ForkToPeerWithClient(ctx, n.mgr, n.peerClient(), p, req, destMode, destPath)
}

func (n *network) PeerPull(peerName, remoteTaskID, localRepoDir string) (string, bool, error) {
	p, ok := n.resolvePeer(peerName)
	if !ok {
		return "", false, fmt.Errorf("peer %q not found", peerName)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	bundlePath, _, hasChanges, err := n.peerClient().ExportDelta(ctx, p, remoteTaskID, "")
	if err != nil {
		return "", false, err
	}
	if !hasChanges || bundlePath == "" {
		return "", false, nil
	}
	defer os.Remove(bundlePath)
	branch, err := peer.FetchDeltaBundle(ctx, localRepoDir, bundlePath, peerName, remoteTaskID)
	if err != nil {
		return "", false, err
	}
	return branch, true, nil
}

func (n *network) PeerUpdate(peerName string, req peer.UpdatePeerRequest) (peer.UpdatePeerResponse, error) {
	p, ok := n.resolvePeer(peerName)
	if !ok {
		return peer.UpdatePeerResponse{}, fmt.Errorf("peer %q not found", peerName)
	}
	if p.URL == "" {
		return peer.UpdatePeerResponse{}, fmt.Errorf("peer %q has no outbound URL", peerName)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return n.peerClient().Update(ctx, p, req)
}

// viewOpen opens a peer view; the window's connection records that it owns it.
func (n *network) viewOpen(target backend.PeerRef, taskID string) (string, error) {
	p, err := n.resolveRef(target)
	if err != nil {
		return "", err
	}
	if p.URL == "" {
		return "", fmt.Errorf("peer %q has no outbound URL", target.Name)
	}
	sc, err := n.peerClient().DialStream(context.Background(), p, taskID)
	if err != nil {
		return "", err
	}
	n.viewMu.Lock()
	n.nextView++
	id := "v" + strconv.Itoa(n.nextView)
	n.views[id] = sc
	n.viewMu.Unlock()
	return id, nil
}

func (n *network) view(id string) *peer.StreamClient {
	n.viewMu.Lock()
	defer n.viewMu.Unlock()
	return n.views[id]
}

func (n *network) viewNext(ctx context.Context, viewID string) (peer.StreamEnvelope, bool, error) {
	sc := n.view(viewID)
	if sc == nil {
		return peer.StreamEnvelope{}, true, nil
	}
	select {
	case frame, ok := <-sc.Frames():
		if !ok {
			return peer.StreamEnvelope{}, true, sc.Err()
		}
		return frame, false, nil
	case <-ctx.Done():
		return peer.StreamEnvelope{}, false, ctx.Err()
	}
}

func (n *network) viewSend(viewID string, act peer.StreamAction) error {
	sc := n.view(viewID)
	if sc == nil {
		return errors.New("peer view is closed")
	}
	return sc.Send(act)
}

func (n *network) viewClose(viewID string) {
	n.viewMu.Lock()
	sc := n.views[viewID]
	delete(n.views, viewID)
	n.viewMu.Unlock()
	if sc != nil {
		_ = sc.Close()
	}
}

// handleInboundUpdate runs when a peer asks this host to update dxh. After a real update it
// leaves a reload request for every window (reloadSince) a moment later, so the HTTP answer
// flushes before a reload closes the listener.
func (n *network) handleInboundUpdate(ctx context.Context, req peer.UpdatePeerRequest) (peer.UpdatePeerResponse, error) {
	if n.update == nil {
		return peer.UpdatePeerResponse{}, fmt.Errorf("self-update runner is not configured on this peer")
	}
	res, err := n.update(ctx, req.CheckOnly, strings.TrimSpace(req.TargetVersion))
	if err != nil {
		return peer.UpdatePeerResponse{}, err
	}
	reloading := false
	if res.Updated && !req.CheckOnly {
		reloading = true
		n.stageWindowReload(res.ExecutablePath, res.LatestVersion)
	}
	return peer.UpdatePeerResponse{
		PreviousVersion: res.CurrentVersion,
		LatestVersion:   res.LatestVersion,
		Updated:         res.Updated,
		UpToDate:        res.UpToDate,
		Reloading:       reloading,
	}, nil
}

func (n *network) stageWindowReload(execPath, version string) {
	n.reloadMu.Lock()
	var gen uint64 = 1
	if n.reload != nil {
		gen = n.reload.gen + 1
	}
	n.reload = &pendingReload{
		req:     backend.ReloadRequest{ExecPath: execPath, Version: version},
		readyAt: time.Now().Add(350 * time.Millisecond),
		gen:     gen,
	}
	n.reloadMu.Unlock()
}

// reloadGen is the latest reload's generation (0 for none); a new window starts there, so it
// never acts on a reload from before it existed.
func (n *network) reloadGen() uint64 {
	n.reloadMu.Lock()
	defer n.reloadMu.Unlock()
	if n.reload == nil {
		return 0
	}
	return n.reload.gen
}

// reloadSince returns the latest reload if it is newer than generation seen and due, with its
// generation for next time.
func (n *network) reloadSince(seen uint64) (backend.ReloadRequest, uint64, bool) {
	n.reloadMu.Lock()
	defer n.reloadMu.Unlock()
	if n.reload == nil || n.reload.gen <= seen || time.Now().Before(n.reload.readyAt) {
		return backend.ReloadRequest{}, seen, false
	}
	return n.reload.req, n.reload.gen, true
}
