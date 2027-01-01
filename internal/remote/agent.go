package remote

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/uploads"
	"github.com/dexianta/dxh/internal/work"
)

// UpdateOutcome describes the result of a host-side self-update triggered from a paired phone.
type UpdateOutcome struct {
	CurrentVersion string
	LatestVersion  string
	ExecutablePath string
	Updated        bool
	UpToDate       bool
}

// AgentConfig configures a local dxh remote-control agent attached to a Manager.
type AgentConfig struct {
	// ServerURL is the base URL of a remote `dxh relay` (e.g. "https://dxh.example.com").
	// When empty, Agent starts an embedded local relay server reachable over LAN/Tailscale.
	ServerURL string
	// HostToken is the optional bearer token for authenticating against a hosted `dxh relay`.
	HostToken string
	// GatewayMode uses account authorization exclusively, without personal links or peers.
	GatewayMode bool
	// DirectOnly skips local HTTP relay listeners and outbound relay connections; authenticated
	// WebSockets are attached directly via ServeDirectConn (used by single-process `dxh work`).
	DirectOnly bool
	// HostName overrides os.Hostname() in state_sync snapshots when non-empty.
	HostName string
	// AllowInsecure permits a plain http:// / ws:// relay on a non-loopback host (see
	// CheckRelayURL). Without it StartAgent refuses such relays.
	AllowInsecure bool
	// LocalListenAddr is used only when ServerURL is empty. By default the local relay listens
	// on every interface and links to the detected reachable address (Tailscale preferred,
	// else LAN); set this to bind one address instead (e.g. "100.64.1.2:8787").
	LocalListenAddr string
	// DefaultTaskID is the task initially displayed when a phone connects.
	DefaultTaskID string
	// DefaultCwd is used as fallback cwd when creating a new session from the phone.
	DefaultCwd string
	// OnStatus is invoked whenever connection status, share URL, or connected client count changes.
	OnStatus func(AgentStatus)
	// Identity, when set, reuses a previously registered tunnel (ID + secrets, and the local
	// port in local mode) so the phone's saved link / QR keeps working across dxh restarts
	// and /reload. OnIdentity is called whenever the identity is established or rotated so
	// the caller can persist it.
	Identity   Identity
	OnIdentity func(Identity) error
	// DirectTLS optionally overrides automatic Tailscale HTTPS direct listener setup (used by tests).
	DirectTLS *DirectTLSConfig
	// PeerName is the sanitized peer alias advertised to other hosts on an authenticated relay.
	PeerName string
	// PeerID is this host's stable peer identifier advertised on an authenticated relay.
	PeerID string
	// OnPeersChanged is invoked whenever the live peer roster on an authenticated relay changes.
	OnPeersChanged func([]RelayPeerInfo)
	// OnPeerBridge handles an incoming tunneled peer connection from another host on the relay.
	// The callback owns conn and should close it when finished.
	OnPeerBridge func(ctx context.Context, conn net.Conn, fromID, fromName string)
	// OnUpdate checks for or installs a newer dxh binary when requested by a paired phone (/update).
	OnUpdate func(ctx context.Context, checkOnly bool, targetVersion string) (UpdateOutcome, error)
	// OnRestartServer restarts the hosting dxh server (now=true interrupts & auto-resumes work
	// in flight; now=false queues a restart once work in flight finishes).
	OnRestartServer func(now bool) error
	// WorkReason reports in-flight server work outside the manager (e.g. bridge calls), if any.
	WorkReason func() string
	// WorkMode enables the DXH Work lens (company/admin workspace with built-in agent loop,
	// server-managed project folders, and configured integrations/skills).
	WorkMode                  func() *WorkModeView
	WorkProjectsRoot          string
	WorkListProjects          func() []string
	WorkCreateProject         func(name string) (string, error)
	WorkConnectIntegration     func(ctx context.Context, name, redirectURI string) (authURL, userCode, authType string, err error)
	WorkCompleteOAuth          func(ctx context.Context, name, code, state string) (integration, account string, err error)
	WorkDisconnectIntegration  func(ctx context.Context, name string) error
	WorkAdminSaveIntegration   func(ctx context.Context, integrationJSON json.RawMessage, setupScript string, runSetup *bool, oauthClientID, oauthClientSecret string) (output string, err error)
	WorkAdminDetectSkill       func(ctx context.Context, setupScript string) (integrationJSON json.RawMessage, source, summary, output string, err error)
	WorkAdminDiscoverMCP       func(ctx context.Context, rawURL, authHeader, authEnv string) (integrationJSON json.RawMessage, note string, err error)
	WorkAdminDeleteIntegration func(ctx context.Context, name string) error
	WorkGetMemory              func(ctx context.Context) (string, error)
	WorkSaveMemory             func(ctx context.Context, content string) error
	WorkListTodos              func(ctx context.Context) ([]core.WorkTodo, error)
	WorkCreateTodo             func(ctx context.Context, title, detail, priority, dueAt string) (core.WorkTodo, error)
	WorkUpdateTodo             func(ctx context.Context, id, status, taskID string) (core.WorkTodo, error)
	WorkScanTodos              func(ctx context.Context) (taskID string, err error)
	WorkDoTodo                 func(ctx context.Context, id, cwd string) (taskID string, todo core.WorkTodo, err error)
	WorkModels                 []discover.ModelOption
}

// Identity is what makes a share link stable: the tunnel ID and secrets the relay knows this
// host by (plus the port in local mode and optional Tailscale direct listener port).
type Identity struct {
	DeviceKey       string `json:"device_key,omitempty"`
	DeviceRelay     string `json:"device_relay,omitempty"`
	TunnelID        string `json:"tunnel_id,omitempty"`
	ClientSecret    string `json:"client_secret,omitempty"`
	ReconnectSecret string `json:"reconnect_secret,omitempty"`
	LocalPort       int    `json:"local_port,omitempty"`
	DirectPort      int    `json:"direct_port,omitempty"`
	// HMACRelayURL remembers the relay URL that confirmed HMAC auth so /reload and /update
	// reconnect without paying a redundant /api/host/check HTTP round-trip first.
	HMACRelayURL string `json:"hmac_relay_url,omitempty"`
}

// AgentStatus is an immutable snapshot of the live remote tunnel for TUI rendering.
type AgentStatus struct {
	DeviceRevision uint64
	Members        []DeviceSummary
	Active         bool
	Connected      bool
	LocalMode      bool
	ServerURL      string
	GatewayURL     string
	DirectURL      string
	TunnelID       string
	ShareURL       string
	WorkspaceURL   string
	ClientCount    int
	LastError      string
	// Warning is a standing security note (e.g. local mode serving plain HTTP on a LAN).
	Warning string
}

// ConnectedDevice describes a currently attached mobile client.
type ConnectedDevice struct {
	ClientID    string
	Route       string // "relay" or "direct"
	E2E         bool
	ConnectedAt time.Time
	LastSeenAt  time.Time
}

// Agent bridges a local manager.Manager to a remote relay Server over an outbound WebSocket,
// and optionally serves a direct Tailscale HTTPS WebSocket for low-latency peer connections.
type Agent struct {
	mgr             *manager.Manager
	cfg             AgentConfig
	workspacePhone  string
	identityMu      sync.Mutex // serialize identity writes, including enrollment
	folderArchiveMu sync.Mutex

	mu                sync.RWMutex
	status            AgentStatus
	defaultTaskID     string
	tunnelID          string
	clientSecret      string
	reconnectSecret   string
	localPort         int    // local-mode listen port (persisted so local links survive restarts)
	directPort        int    // Tailscale direct TLS listen port (persisted across restarts)
	directURL         string // e.g. "https://macbook-pro.tail3bebb9.ts.net:18789"
	activeCert        *atomic.Pointer[tls.Certificate]
	directListenIP    string
	directPublicHost  string
	relayClientCount  int
	relaySupportsHMAC bool
	relayPeerHub      bool
	deviceKey         string
	deviceChallenge   string
	deviceJoined      bool
	bridgeSecret      string
	connCtx           context.Context
	hostName          string
	peerName          string
	peerID            string
	relayPeers        []RelayPeerInfo
	peerBridgeSem     chan struct{}

	// Per-client state & active outbound channel.
	connMu            sync.Mutex
	wsSendQ           *boundedQueue
	sentPrompts       sentPrompts // msg_ids of prompts phones already sent
	wsRevokeCh        chan struct{}
	wsRevokeResult    chan HostEnvelope
	clientTasks       map[string]string          // clientID -> selected taskID
	e2eClients        map[string]bool            // clientID -> E2E AES-256-GCM enabled
	devices           map[string]ConnectedDevice // clientID -> connected device metadata
	directClients     map[string]*directClient   // "ts:<id>" -> direct Tailscale WS client
	directClientCount atomic.Int32
	directHTTP        *http.Server
	readFileSem       chan struct{}
	fileUploads       fileUploads
	voice             *voiceJob // at most one decoder per host, guarded by connMu
	lastUsageRefresh  time.Time
	usageRefreshing   bool
	providerModels    map[core.Harness]discover.ProviderModels
	modelsFetchedAt   map[core.Harness]time.Time
	modelsFetching    map[core.Harness]bool
	fetchModelsFn     func(context.Context, core.Harness) discover.ProviderModels
	lastHostCounts    hostSessionCounts
	hasSentHostCounts bool
	discovered        []discover.Session
	discoveredAt      time.Time

	localServer     *Server
	localHTTP       *http.Server
	localAddrs      []string // addresses the local-mode relay listens on
	localListenIP   string
	localPublicHost string
	previews        *previewManager

	ctx      context.Context
	cancel   context.CancelFunc
	stopOnce sync.Once
	stopping bool
	// keepLink: Stop leaves the tunnel to the next agent (a relay move) instead of revoking it.
	keepLink bool
	wg       sync.WaitGroup
}

// StartAgent launches a remote-control Agent attached to mgr.
// In local mode (cfg.ServerURL == ""), it binds a local HTTP/WS relay immediately before returning.
func StartAgent(mgr *manager.Manager, cfg AgentConfig) (*Agent, error) {
	if mgr == nil {
		return nil, errors.New("manager is required")
	}
	host, phone, err := splitWorkspaceKey(cfg.HostToken, cfg.ServerURL)
	if err != nil {
		return nil, err
	}
	cfg.HostToken = host
	if strings.HasPrefix(host, "dxgs_") {
		return nil, errors.New("shared dxgs_ credentials can only be used by `dxh work`")
	}
	if cfg.GatewayMode || strings.HasPrefix(host, "dxgh_") {
		if err := CheckGatewayURL(cfg.ServerURL, cfg.AllowInsecure); err != nil {
			return nil, err
		}
		if phone != "" || host == "" {
			return nil, errors.New("gateway requires a host credential")
		}
		if !cfg.GatewayMode {
			// A prefixed credential must never fall back to personal sharing on a failed probe.
			if _, err := probeGateway(context.Background(), cfg.ServerURL, host); err != nil {
				return nil, err
			}
			cfg.GatewayMode = true
		}
		cfg.Identity = Identity{}
		cfg.OnIdentity = nil
		cfg.OnPeerBridge = nil
	}
	clientSec := strings.TrimSpace(cfg.Identity.ClientSecret)
	reconnSec := strings.TrimSpace(cfg.Identity.ReconnectSecret)
	tunnelID := strings.TrimSpace(cfg.Identity.TunnelID)
	if clientSec == "" || reconnSec == "" {
		// No saved identity: mint one (a new link).
		var err error
		if clientSec, err = core.RandomToken(24); err != nil {
			return nil, err
		}
		if reconnSec, err = core.RandomToken(24); err != nil {
			return nil, err
		}
		tunnelID = ""
	}
	if tunnelID != "" && !ValidTunnelID(tunnelID) {
		tunnelID = "" // relays reject malformed IDs; let the relay assign a fresh one
	}
	hostName := strings.TrimSpace(cfg.HostName)
	if hostName == "" {
		hostName, _ = os.Hostname()
	}
	if hostName == "" {
		hostName = "dxh-host"
	}

	ctx, cancel := context.WithCancel(context.Background())
	a := &Agent{
		mgr:             mgr,
		workspacePhone:  phone,
		cfg:             cfg,
		defaultTaskID:   strings.TrimSpace(cfg.DefaultTaskID),
		clientSecret:    clientSec,
		reconnectSecret: reconnSec,
		tunnelID:        tunnelID,
		hostName:        hostName,
		peerName:        sanitizeRelayPeerName(cfg.PeerName, hostName),
		peerID:          strings.TrimSpace(cfg.PeerID),
		peerBridgeSem:   make(chan struct{}, maxPeerBridgeConnsPerAgent),
		directPort:      cfg.Identity.DirectPort,
		clientTasks:     make(map[string]string),
		e2eClients:      make(map[string]bool),
		devices:         make(map[string]ConnectedDevice),
		directClients:   make(map[string]*directClient),
		readFileSem:     make(chan struct{}, 4),
		providerModels:  make(map[core.Harness]discover.ProviderModels),
		modelsFetchedAt: make(map[core.Harness]time.Time),
		modelsFetching:  make(map[core.Harness]bool),
		fetchModelsFn:   discover.FetchModels,
		ctx:             ctx,
		cancel:          cancel,
		previews:        newPreviewManager(ctx),
	}

	serverURL := strings.TrimSpace(cfg.ServerURL)
	if cfg.DirectOnly {
		a.status = AgentStatus{
			Active:    true,
			Connected: true,
		}
	} else if serverURL == "" {
		lns, pubHost, selfHost, warning, err := listenLocalRelay(strings.TrimSpace(cfg.LocalListenAddr), cfg.Identity.LocalPort)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("listen local remote server: %w", err)
		}
		port := lns[0].Addr().(*net.TCPAddr).Port
		a.localPort = port
		a.localListenIP = lns[0].Addr().(*net.TCPAddr).IP.String()
		a.localPublicHost = pubHost
		publicURL := "http://" + net.JoinHostPort(pubHost, strconv.Itoa(port))
		srv := NewServer(ServerConfig{PublicURL: publicURL, ServePWA: true})
		httpSrv := NewHTTPServer(srv.Handler())
		a.localServer = srv
		a.localHTTP = httpSrv
		a.cfg.ServerURL = "http://" + net.JoinHostPort(selfHost, strconv.Itoa(port))
		a.status = AgentStatus{
			Active:    true,
			LocalMode: true,
			ServerURL: publicURL,
			Warning:   warning,
		}
		for _, ln := range lns {
			a.localAddrs = append(a.localAddrs, ln.Addr().String())
			a.wg.Add(1)
			go func(ln net.Listener) {
				defer a.wg.Done()
				_ = httpSrv.Serve(ln)
			}(ln)
		}
	} else {
		if err := CheckRelayURL(serverURL, cfg.AllowInsecure); err != nil {
			cancel()
			return nil, err
		}
		a.cfg.ServerURL = normalizeServerURL(serverURL)
		if cfg.Identity.DeviceRelay == a.cfg.ServerURL && cfg.HostToken == "" && validDeviceToken(cfg.Identity.DeviceKey) && tunnelID != "" {
			a.deviceKey = cfg.Identity.DeviceKey
		}
		if prev := strings.TrimRight(strings.TrimSpace(cfg.Identity.HMACRelayURL), "/"); prev != "" && strings.EqualFold(prev, a.cfg.ServerURL) {
			a.relaySupportsHMAC = true
		}
		a.status = AgentStatus{
			Active:    true,
			LocalMode: false,
			ServerURL: a.cfg.ServerURL,
		}
		if cfg.GatewayMode {
			a.status.GatewayURL = a.cfg.ServerURL
		}
	}

	if len(cfg.WorkModels) > 0 {
		a.providerModels[core.HarnessWork] = discover.ProviderModels{
			Harness: core.HarnessWork,
			Models:  append([]discover.ModelOption(nil), cfg.WorkModels...),
			Live:    true,
		}
	}

	// Kick off initial background discovery so the phone gets recent sessions immediately.
	// Skip coding-harness disk discovery in DXH Work mode.
	if !a.isWorkMode() {
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			a.refreshDiscovered()
		}()
	}

	if cfg.DirectOnly {
		a.wg.Add(1)
		go a.updateLoop()
		a.spawn(a.reapPreviews)
	} else {
		a.wg.Add(2)
		go a.connectLoop()
		go a.updateLoop()
		a.spawn(a.reapPreviews)

		// Start a direct Tailscale HTTPS listener in the background whenever running against a
		// non-loopback relay (or when explicitly configured via DirectTLS in tests).
		if !cfg.GatewayMode && (cfg.DirectTLS != nil || (serverURL != "" && !isLoopbackServerURL(serverURL))) {
			a.wg.Add(1)
			go func() {
				defer a.wg.Done()
				a.startDirectTailscaleListener()
			}()
		}
	}

	a.emitStatus()
	a.persistIdentity()
	return a, nil
}

// CurrentIdentity returns the tunnel identity in use (see AgentConfig.Identity).
func (a *Agent) CurrentIdentity() Identity {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.currentIdentityLocked()
}

func (a *Agent) currentIdentityLocked() Identity {
	hmacURL := ""
	if a.relaySupportsHMAC && !a.status.LocalMode {
		hmacURL = a.cfg.ServerURL
	}
	deviceRelay := ""
	if a.deviceKey != "" {
		deviceRelay = a.cfg.ServerURL
	}
	return Identity{
		DeviceKey:       a.deviceKey,
		DeviceRelay:     deviceRelay,
		TunnelID:        a.tunnelID,
		ClientSecret:    a.clientSecret,
		ReconnectSecret: a.reconnectSecret,
		LocalPort:       a.localPort,
		DirectPort:      a.directPort,
		HMACRelayURL:    hmacURL,
	}
}

func (a *Agent) persistIdentity() {
	a.identityMu.Lock()
	defer a.identityMu.Unlock()
	if a.cfg.OnIdentity != nil {
		_ = a.cfg.OnIdentity(a.CurrentIdentity())
	}
}

// Status returns the current immutable remote status.
func (a *Agent) Status() AgentStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status
}

// SetDefaultTaskID updates which task newly connecting phones open by default.
func (a *Agent) SetDefaultTaskID(taskID string) {
	a.mu.Lock()
	a.defaultTaskID = strings.TrimSpace(taskID)
	a.mu.Unlock()
}

// Rotate mints a fresh capability secret, revoking all previously issued share links and connected phones.
func (a *Agent) Rotate() (string, error) {
	if a.cfg.GatewayMode {
		return "", errors.New("gateway hosts have no personal link")
	}
	newSec, err := core.RandomToken(24)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	a.clientSecret = newSec
	if a.deviceChallenge != "" {
		a.deviceChallenge, _ = core.RandomToken(32)
	}
	if !a.status.Connected {
		// Not registered right now (e.g. our tunnel ID is held by another registration):
		// a deliberate rotate also takes a fresh tunnel so the new link can connect.
		if reconn, err := core.RandomToken(24); err == nil {
			a.tunnelID = ""
			a.deviceKey = ""
			a.reconnectSecret = reconn
			a.status.ShareURL = ""
		}
	}
	tid := a.tunnelID
	baseURL := a.status.ServerURL
	a.relayClientCount = 0
	a.status.ClientCount = 0
	if tid != "" && baseURL != "" {
		a.status.ShareURL = fmt.Sprintf("%s/r/%s#%s", strings.TrimRight(baseURL, "/"), tid, newSec)
	}
	shareURL := a.status.ShareURL

	useHMAC := a.relaySupportsHMAC
	a.connMu.Lock()
	revokedDirect := a.drainDirectClientsLocked()
	if a.voice != nil {
		a.voice.cancel()
	}
	a.fileUploads.cancelAll()
	a.clientTasks = make(map[string]string)
	a.e2eClients = make(map[string]bool)
	a.devices = make(map[string]ConnectedDevice)
	q := a.wsSendQ
	a.connMu.Unlock()
	a.mu.Unlock()

	revokeDirectClients(revokedDirect, "Remote link rotated by host")

	if q != nil {
		wireSecret := newSec
		if useHMAC {
			wireSecret = DeriveRelayAuthToken(newSec)
		}
		q.PushJSON(HostEnvelope{
			Type:         "rotate",
			ClientSecret: wireSecret,
		}, "")
		a.publishWorkspace(q, nil)
	}
	a.emitStatus()
	a.persistIdentity() // a rotated link must stay rotated after a restart
	return shareURL, nil
}

// ConnectedDevices returns a snapshot of currently connected mobile devices.
func (a *Agent) ConnectedDevices() []ConnectedDevice {
	a.connMu.Lock()
	out := make([]ConnectedDevice, 0, len(a.devices))
	for _, d := range a.devices {
		out = append(out, d)
	}
	a.connMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].ConnectedAt.Before(out[j].ConnectedAt)
	})
	return out
}

// RevokeClient disconnects a single connected mobile device without rotating the link for others.
func (a *Agent) RevokeClient(clientID string) bool {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return false
	}
	a.connMu.Lock()
	if dc, ok := a.directClients[clientID]; ok {
		delete(a.directClients, clientID)
		a.forgetClientLocked(clientID)
		rem := a.directClientCount.Add(-1)
		a.connMu.Unlock()
		revokeDirectClients([]*directClient{dc}, "Device disconnected by host")
		a.updateClientCount(int(rem), false, 0)
		return true
	}
	_, known := a.devices[clientID]
	q := a.wsSendQ
	if known {
		a.forgetClientLocked(clientID)
	}
	a.connMu.Unlock()
	if !known || q == nil {
		return false
	}
	return q.PushJSON(HostEnvelope{
		Type:     "revoke_client",
		ClientID: clientID,
	}, "")
}

// Stop revokes the active tunnel, disconnects all phones, and releases all resources.
// AnnounceRelayMove tells every connected phone this host's link on newServerURL (the same
// tunnel and secret), so a phone opened from the old relay address can follow, and waits
// briefly for the notices to go out. It returns how many phones were told.
func (a *Agent) AnnounceRelayMove(newServerURL string) int {
	base := relayHTTPBase(newServerURL)
	a.mu.RLock()
	tid, sec, local := a.tunnelID, a.clientSecret, a.status.LocalMode
	a.mu.RUnlock()
	if base == "" || tid == "" || sec == "" || local {
		return 0
	}
	share := fmt.Sprintf("%s/r/%s#%s", base, tid, sec)
	a.connMu.Lock()
	ids := make([]string, 0, len(a.devices))
	for id := range a.devices {
		ids = append(ids, id)
	}
	a.connMu.Unlock()
	told := 0
	for _, id := range ids {
		if a.sendToClient(id, ClientEnvelope{Type: "relay_moved", ShareURL: share}) {
			told++
		}
	}
	if told > 0 {
		a.flushSends(1500 * time.Millisecond)
	}
	return told
}

// flushSends waits up to max for queued frames to phones to be written.
func (a *Agent) flushSends(max time.Duration) {
	for deadline := time.Now().Add(max); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		a.connMu.Lock()
		pending := a.wsSendQ.Len()
		for _, dc := range a.directClients {
			pending += dc.sendQ.Len()
		}
		a.connMu.Unlock()
		if pending == 0 {
			time.Sleep(150 * time.Millisecond) // the writer may still be sending the last frame
			return
		}
	}
}

// StopKeepingLink stops this agent without revoking its tunnel, for a move to another relay
// that carries on with the same tunnel and secret: phones still on this relay see the host
// go offline, not their link revoked.
func (a *Agent) StopKeepingLink() {
	a.connMu.Lock()
	a.keepLink = true
	a.connMu.Unlock()
	a.Stop()
}

// RevokeWorkspaceLink waits for the relay to durably revoke an enrolled link
// before the caller discards the local credentials. Other links use legacy Stop.
func (a *Agent) RevokeWorkspaceLink() (bool, error) {
	a.identityMu.Lock()
	a.mu.RLock()
	a.connMu.Lock()
	phoneWorkspace := a.deviceKey != "" || a.deviceChallenge != ""
	q, result, connCtx := a.wsSendQ, a.wsRevokeResult, a.connCtx
	a.connMu.Unlock()
	a.mu.RUnlock()
	a.identityMu.Unlock()
	if !phoneWorkspace {
		return false, nil
	}
	if q == nil || result == nil || connCtx == nil || connCtx.Err() != nil {
		return false, errors.New("workspace link is offline; reconnect before revoking it")
	}
	reqID, err := core.RandomToken(12)
	if err != nil {
		return false, err
	}
	if !q.PushJSON(HostEnvelope{Type: "revoke", ReqID: reqID}, "") {
		return false, errors.New("could not send workspace revocation; try again")
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		var reply HostEnvelope
		select {
		case reply = <-result:
		case <-connCtx.Done():
			// A successful reply can already be queued when the socket closes.
			select {
			case reply = <-result:
			default:
				return false, errors.New("relay disconnected before confirming workspace revocation")
			}
		case <-timer.C:
			return false, errors.New("relay did not confirm workspace revocation; try again")
		}
		if reply.ReqID != reqID {
			continue
		}
		if reply.Error != "" {
			return false, errors.New(reply.Error)
		}
		a.cancel()
		a.previews.close()
		return true, nil
	}
}

// relayBaseLocked is the relay this host is registered on, without the secret ("" in local
// mode). The caller holds a.mu.
func (a *Agent) relayBaseLocked() string {
	if a.status.LocalMode {
		return ""
	}
	if i := strings.Index(a.status.ShareURL, "/r/"); i > 0 {
		return a.status.ShareURL[:i]
	}
	return ""
}

func (a *Agent) Stop() {
	a.stopOnce.Do(func() {
		a.connMu.Lock()
		a.stopping = true
		revokeCh := a.wsRevokeCh
		if a.keepLink {
			revokeCh = nil // just disconnect: the same tunnel and secret carry on elsewhere
		}
		directHTTP := a.directHTTP
		revokedDirect := a.drainDirectClientsLocked()
		a.connMu.Unlock()
		revokeDirectClients(revokedDirect, "Host disconnected")
		if revokeCh != nil {
			select {
			case revokeCh <- struct{}{}:
			default:
			}
			// Give the writer goroutine a brief window to flush the revoke frame over WAN.
			select {
			case <-a.ctx.Done():
			case <-time.After(120 * time.Millisecond):
			}
		}
		a.cancel()
		a.previews.close()
		if directHTTP != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = directHTTP.Shutdown(ctx)
			cancel()
		}
		if a.localHTTP != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = a.localHTTP.Shutdown(ctx)
			cancel()
		}
		if a.localServer != nil {
			a.localServer.Close()
		}
		a.wg.Wait()
		a.fileUploads.cancelAll()
		a.mu.Lock()
		a.status.Active = false
		a.status.Connected = false
		a.status.ClientCount = 0
		hadPeers := len(a.relayPeers) > 0
		a.relayPeers = nil
		a.mu.Unlock()
		a.emitStatus()
		if hadPeers {
			a.emitPeersChanged()
		}
	})
}

func (a *Agent) spawn(fn func()) {
	a.connMu.Lock()
	if a.stopping {
		a.connMu.Unlock()
		return
	}
	a.wg.Add(1)
	a.connMu.Unlock()
	go func() {
		defer a.wg.Done()
		defer core.RecoverPanic("remote.agent")
		fn()
	}()
}

func (a *Agent) emitStatus() {
	if a.cfg.OnStatus == nil {
		return
	}
	a.cfg.OnStatus(a.Status())
}

func (a *Agent) connectLoop() {
	defer a.wg.Done()
	defer core.RecoverPanic("remote.connectLoop")
	const minBackoff = 600 * time.Millisecond
	backoff := minBackoff
	for {
		if a.ctx.Err() != nil {
			return
		}
		wasConnected, err := a.runOneConnection()
		if a.ctx.Err() != nil {
			return
		}
		if wasConnected {
			backoff = minBackoff
		}
		a.mu.Lock()
		a.status.Connected = false
		if err != nil {
			a.status.LastError = err.Error()
		}
		a.mu.Unlock()
		a.emitStatus()

		timer := time.NewTimer(backoff)
		select {
		case <-a.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(8*time.Second, backoff*2)
	}
}

func (a *Agent) runOneConnection() (bool, error) {
	wsURL, err := buildHostWSURL(a.cfg.ServerURL)
	if err != nil {
		return false, err
	}
	opts := &websocket.DialOptions{HTTPClient: &http.Client{CheckRedirect: relayRedirectGuard(a.cfg.AllowInsecure)}}
	if a.cfg.GatewayMode {
		opts.HTTPClient.CheckRedirect = noGatewayRedirect
	}
	// Never put the host token on a cleartext link to another machine unless opted in.
	if tok := strings.TrimSpace(a.cfg.HostToken); tok != "" && CheckRelayURL(a.cfg.ServerURL, a.cfg.AllowInsecure) == nil {
		opts.HTTPHeader = http.Header{
			"Authorization": []string{"Bearer " + tok},
		}
	}

	dialCtx, dialCancel := context.WithTimeout(a.ctx, 10*time.Second)
	conn, resp, err := websocket.Dial(dialCtx, wsURL, opts)
	dialCancel()
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return false, errors.New("server rejected host token (401 unauthorized)")
		}
		return false, err
	}
	conn.SetReadLimit(MaxHostFrameBytes)
	defer conn.CloseNow()

	connCtx, connCancel := context.WithCancel(a.ctx)
	defer connCancel()

	sendQ := newBoundedQueue(defaultQueueMaxFrames, defaultQueueMaxBytes)
	revokeCh := make(chan struct{}, 1)
	revokeResult := make(chan HostEnvelope, 1)
	a.connMu.Lock()
	a.wsSendQ = sendQ
	a.wsRevokeCh = revokeCh
	a.wsRevokeResult = revokeResult
	a.connMu.Unlock()
	defer func() {
		connCancel()
		previewChanged := a.previews.clearRelay(connCtx)
		a.connMu.Lock()
		if a.wsSendQ == sendQ {
			a.wsSendQ = nil
			a.wsRevokeCh = nil
			a.wsRevokeResult = nil
			for cid := range a.clientTasks {
				if _, isDirect := a.directClients[cid]; !isDirect {
					a.forgetClientLocked(cid)
				}
			}
		}
		directCount := int(a.directClientCount.Load())
		a.connMu.Unlock()
		a.updateClientCount(directCount, true, 0)
		a.mu.Lock()
		hadPeers := len(a.relayPeers) > 0
		a.relayPeers = nil
		a.deviceChallenge = ""
		a.deviceJoined = false
		a.status.Members = nil
		a.status.DeviceRevision = 0
		a.relayPeerHub = false
		a.bridgeSecret = ""
		a.connCtx = nil
		a.mu.Unlock()
		if hadPeers {
			a.emitPeersChanged()
		}
		if previewChanged {
			a.broadcastPreviews()
		}
	}()

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer sendQ.Close()
		pingTicker := time.NewTicker(30 * time.Second)
		defer pingTicker.Stop()
		for {
			select {
			case <-revokeCh:
				wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = writeWSJSON(wctx, conn, HostEnvelope{Type: "revoke"})
				_ = conn.Close(websocket.StatusNormalClosure, "revoked")
				wcancel()
				connCancel()
				return
			default:
			}
			if msg, ok := sendQ.Pop(); ok {
				wctx, wcancel := context.WithTimeout(connCtx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, msg)
				wcancel()
				if err != nil {
					connCancel()
					return
				}
				continue
			}
			select {
			case <-connCtx.Done():
				return
			case <-revokeCh:
				wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = writeWSJSON(wctx, conn, HostEnvelope{Type: "revoke"})
				_ = conn.Close(websocket.StatusNormalClosure, "revoked")
				wcancel()
				connCancel()
				return
			case <-sendQ.Notify():
			case <-pingTicker.C:
				pctx, pcancel := context.WithTimeout(connCtx, 10*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					connCancel()
					return
				}
			}
		}
	}()

	useHMAC := !a.cfg.GatewayMode && a.relayUsesHMAC()
	initSessions, _ := a.buildSessionList()
	initCounts := computeHostCounts(initSessions)
	a.connMu.Lock()
	a.lastHostCounts = initCounts
	a.hasSentHostCounts = true
	a.connMu.Unlock()
	a.mu.Lock()
	a.relaySupportsHMAC = useHMAC
	eligible := useHMAC && !a.status.LocalMode && a.cfg.HostToken == "" && (strings.HasPrefix(a.cfg.ServerURL, "https://") || isLoopbackServerURL(a.cfg.ServerURL))
	wireSecret := a.clientSecret
	if useHMAC {
		wireSecret = DeriveRelayAuthToken(a.clientSecret)
	}
	reg := HostEnvelope{
		Type:            "register",
		Protocol:        ProtocolVersion,
		TunnelID:        a.tunnelID,
		ClientSecret:    wireSecret,
		ReconnectSecret: a.reconnectSecret,
		HostName:        a.hostName,
		PeerName:        a.peerName,
		PeerID:          a.peerID,
		Harnesses:       installedRelayHarnesses(),
		DXHVersion:      core.Version,
		SessionCount:    initCounts.sessions,
		RunningCount:    initCounts.running,
		NeedsInputCount: initCounts.needsInput,
	}
	if a.cfg.GatewayMode {
		reg.ClientSecret, reg.ReconnectSecret, reg.PeerName, reg.PeerID = "", "", "", ""
	}
	if eligible {
		reg.DeviceCapable = true
		reg.DeviceKey = a.deviceKey
	}
	a.mu.Unlock()
	sendQ.PushJSON(reg, "")

	var (
		readErr      error
		wasConnected bool
		lastSnapshot [32]byte
	)
	for {
		_, data, err := conn.Read(connCtx)
		if err != nil {
			if readErr == nil { // keep a server-reported error (e.g. a tunnel conflict) over the follow-up "context canceled"
				readErr = err
			}
			break
		}
		var env HostEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		switch env.Type {
		case "revoke_result":
			// Replace any unread result from an earlier timed-out attempt.
			select {
			case <-revokeResult:
			default:
			}
			select {
			case revokeResult <- env:
			default:
			}
		case "registered":
			wasRegistered := wasConnected
			wasConnected = true
			directCount := int(a.directClientCount.Load())
			a.mu.Lock()
			if env.TunnelID != "" {
				a.tunnelID = env.TunnelID
			}
			if !wasRegistered {
				a.deviceJoined = eligible && env.DeviceCapable && env.PeerHub && a.deviceKey != ""
				if eligible && env.DeviceCapable && !env.PeerHub {
					a.deviceChallenge, _ = core.RandomToken(32)
					a.deviceKey = ""
				}
				a.relayPeerHub = env.PeerHub && a.peerAuthorizedLocked()
				a.bridgeSecret = strings.TrimSpace(env.BridgeSecret)
			}
			a.connCtx = connCtx
			a.status.Connected = true
			a.status.TunnelID = a.tunnelID
			baseURL := strings.TrimRight(a.status.ServerURL, "/")
			if env.ShareURL != "" {
				if a.cfg.GatewayMode {
					baseURL = strings.TrimRight(env.ShareURL, "/")
				} else if idx := strings.Index(env.ShareURL, "/r/"); idx > 0 {
					baseURL = strings.TrimRight(env.ShareURL[:idx], "/")
				}
			}
			if !a.cfg.GatewayMode && a.tunnelID != "" && baseURL != "" {
				a.status.ShareURL = fmt.Sprintf("%s/r/%s#%s", baseURL, a.tunnelID, a.clientSecret)
				if a.workspacePhone != "" && env.WorkspaceEnabled {
					a.status.WorkspaceURL = strings.TrimRight(relayHTTPBase(a.cfg.ServerURL), "/") + "/#workspace=" + a.workspacePhone
				}
			}
			a.relayClientCount = env.ClientCount
			a.status.ClientCount = env.ClientCount + directCount
			a.status.LastError = ""
			a.mu.Unlock()
			if a.previews.setRelay(connCtx, connCancel, sendQ, env.PreviewDomain, baseURL) {
				a.broadcastPreviews()
			}
			a.emitStatus()
			a.persistIdentity() // the relay confirmed (or assigned) our tunnel ID

			if !wasRegistered && env.DeviceCapable && directCount > 0 {
				// Direct phone connections survive relay reconnects. Refresh their
				// enrollment state too, including a new challenge after removal.
				a.connMu.Lock()
				ids := make(map[string]string, len(a.directClients))
				for id := range a.directClients {
					ids[id] = a.clientTasks[id]
				}
				a.connMu.Unlock()
				for id, task := range ids {
					a.sendFullState(id, task)
				}
			}
			if env.WorkspaceEnabled {
				a.publishWorkspace(sendQ, &lastSnapshot)
			}
		case "workspace_refresh":
			a.publishWorkspace(sendQ, &lastSnapshot)
		case "preview_connect":
			a.startPreviewBridge(connCtx, env)
		case "client_joined":
			if a.workspacePhone != "" && !env.E2E {
				continue
			}
			directCount := int(a.directClientCount.Load())
			a.mu.Lock()
			a.relayClientCount = env.ClientCount
			a.status.ClientCount = env.ClientCount + directCount
			defTask := a.defaultTaskID
			a.mu.Unlock()
			a.emitStatus()

			if env.ClientID != "" {
				now := time.Now()
				a.connMu.Lock()
				if _, exists := a.clientTasks[env.ClientID]; !exists {
					a.clientTasks[env.ClientID] = defTask
				}
				if env.E2E {
					a.e2eClients[env.ClientID] = true
				} else {
					delete(a.e2eClients, env.ClientID)
				}
				a.devices[env.ClientID] = ConnectedDevice{
					ClientID:    env.ClientID,
					Route:       "relay",
					E2E:         env.E2E,
					ConnectedAt: now,
					LastSeenAt:  now,
				}
				sel := a.clientTasks[env.ClientID]
				a.connMu.Unlock()
				a.sendFullState(env.ClientID, sel)
			}

		case "client_left":
			a.connMu.Lock()
			a.forgetClientLocked(env.ClientID)
			a.connMu.Unlock()

			directCount := int(a.directClientCount.Load())
			a.mu.Lock()
			a.relayClientCount = env.ClientCount
			a.status.ClientCount = env.ClientCount + directCount
			a.mu.Unlock()
			a.emitStatus()

		case "relay":
			if a.workspacePhone != "" {
				a.connMu.Lock()
				authorized := a.e2eClients[env.ClientID]
				a.connMu.Unlock()
				if !authorized {
					continue
				}
			}
			if env.ClientID != "" && len(env.Payload) > 0 {
				a.handleClientPayload(env.ClientID, env.Payload)
			}

		case "peers_update":
			a.mu.Lock()
			if !a.peerAuthorizedLocked() {
				a.mu.Unlock()
				continue
			}
			a.relayPeerHub = true
			a.status.DeviceRevision = env.DeviceRevision
			a.status.Members = env.Members
			a.relayPeers = cloneRelayPeers(env.Peers)
			a.mu.Unlock()
			a.emitPeersChanged()

		case "peer_dial":
			if a.cfg.OnPeerBridge != nil && a.RelayPeerHubActive() && strings.TrimSpace(env.StreamID) != "" {
				select {
				case a.peerBridgeSem <- struct{}{}:
					sid, fid, fname := env.StreamID, env.FromID, env.FromName
					sessionCtx := connCtx
					a.spawn(func() {
						defer func() { <-a.peerBridgeSem }()
						a.handleIncomingPeerDial(sessionCtx, sid, fid, fname)
					})
				default:
					// Target host is saturated: tell the relay immediately instead of making the caller wait 15s.
					sendQ.PushJSON(HostEnvelope{
						Type:     "peer_dial_reject",
						StreamID: env.StreamID,
					}, "")
				}
			} else if strings.TrimSpace(env.StreamID) != "" {
				sendQ.PushJSON(HostEnvelope{
					Type:     "peer_dial_reject",
					StreamID: env.StreamID,
				}, "")
			}

		case "error":
			readErr = errors.New(env.Error)
			if strings.Contains(env.Error, "already in use") {
				// Our saved tunnel ID is currently held by another registration. Never re-key
				// silently — that would break the phone's link without the user knowing. Keep
				// the identity and keep retrying (the holder expires once it disconnects); the
				// user can run /remote-control rotate to get a new link deliberately.
				readErr = errors.New("this link's tunnel is held by another host on the relay; retrying (use /remote rotate for a new link)")
			}
			connCancel()
		}
	}

	connCancel()
	<-writerDone
	return wasConnected, readErr
}

// relayHMACProbe is probeRelayHMAC; tests replace it.
var relayHMACProbe = probeRelayHMAC

// relayUsesHMAC decides whether to register the derived form of the client secret. Once this
// relay has said it supports derived tokens, keep using them: a probe that fails or is slow on
// a later reconnect (sleep, flaky Wi-Fi) must not downgrade the registration to the raw
// secret, which an older relay would take as a rotation.
func (a *Agent) relayUsesHMAC() bool {
	a.mu.Lock()
	sticky := a.relaySupportsHMAC
	a.mu.Unlock()
	return a.workspacePhone != "" || a.status.LocalMode || sticky || relayHMACProbe(a.ctx, a.cfg.ServerURL, a.cfg.HostToken, a.cfg.AllowInsecure)
}

func probeRelayHMAC(parent context.Context, serverURL, hostToken string, allowInsecure bool) bool {
	base := relayHTTPBase(serverURL)
	if base == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/host/check", nil)
	if err != nil {
		return false
	}
	if tok := strings.TrimSpace(hostToken); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	hc := &http.Client{Timeout: 2 * time.Second, CheckRedirect: relayRedirectGuard(allowInsecure)}
	resp, err := hc.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var body struct {
		HMACAuth bool `json:"hmac_auth"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return false
	}
	return body.HMACAuth
}

func (a *Agent) updateLoop() {
	defer a.wg.Done()
	ch, unsub := a.mgr.SubscribeUpdates()
	defer unsub()

	var debounce *time.Timer
	var debounceC <-chan time.Time
	dirtyTasks := make(map[string]struct{})
	dirtyAll := false
	discTicker := time.NewTicker(10 * time.Second)
	defer discTicker.Stop()

	for {
		select {
		case <-a.ctx.Done():
			if debounce != nil {
				debounce.Stop()
			}
			return
		case u := <-ch:
			switch {
			case u.Kind == manager.UpdateRemote || u.Kind == manager.UpdatePeers:
				continue
			case u.Kind == manager.UpdateCron:
				a.broadcastCron()
				continue
			case u.Kind == manager.UpdateSettings:
				// History markers and folder preferences live in settings.
				// Refresh the session list without resending full task views.
			case u.Kind == manager.UpdateHQTopics || u.TaskID == "" || u.Kind == "tasks" || u.Kind == "parked":
				dirtyAll = true
			default:
				dirtyTasks[u.TaskID] = struct{}{}
			}
			if debounce == nil {
				debounce = time.NewTimer(60 * time.Millisecond)
				debounceC = debounce.C
			}
		case <-discTicker.C:
			if a.refreshDiscoveredFromDisk() {
				dirtyAll = true
				if debounce == nil {
					debounce = time.NewTimer(60 * time.Millisecond)
					debounceC = debounce.C
				}
			}
		case <-debounceC:
			debounce = nil
			debounceC = nil
			a.pushUpdates(dirtyAll, dirtyTasks)
			dirtyAll = false
			clear(dirtyTasks)
		}
	}
}

func (a *Agent) refreshDiscoveredFromDisk() bool {
	if a.isWorkMode() {
		return false
	}
	a.connMu.Lock()
	hasClients := (a.wsSendQ != nil || len(a.directClients) > 0) && (len(a.clientTasks) > 0 || a.workspacePhone != "")
	disc := append([]discover.Session(nil), a.discovered...)
	a.connMu.Unlock()
	if !hasClients || len(disc) == 0 {
		return false
	}
	updated, changed := discover.RefreshSessionsFromDisk(disc)
	if !changed {
		return false
	}
	a.connMu.Lock()
	a.discovered = updated
	a.discoveredAt = time.Now()
	a.connMu.Unlock()
	return true
}

func remoteSessionKey(h core.Harness, nativeID, taskID string) string {
	if nativeID != "" {
		return string(h) + ":" + nativeID
	}
	if taskID != "" {
		return "task:" + taskID
	}
	return ""
}

func (a *Agent) classifyAttention(key string, state core.TaskState, running, rawNeedsReply, hasPendingInput bool, updatedAt time.Time) (needsInput bool, unread bool) {
	// Active mid-turn permission / structured question card stays pinned until answered.
	if hasPendingInput {
		return true, false
	}
	if running {
		return false, false
	}
	meta := a.mgr.SessionMeta(key)
	if rawNeedsReply && meta.PendingReply(updatedAt, time.Now()) {
		return true, false
	}
	if meta.MarkedUnread {
		return false, true
	}
	if !meta.LastSeenAt.IsZero() && !updatedAt.IsZero() && !updatedAt.After(meta.LastSeenAt.Add(time.Second)) {
		return false, false
	}
	isNewSinceSeen := false
	if !updatedAt.IsZero() {
		if !meta.LastSeenAt.IsZero() {
			isNewSinceSeen = updatedAt.After(meta.LastSeenAt.Add(time.Second))
		} else {
			isNewSinceSeen = time.Since(updatedAt) <= 2*time.Hour
		}
	}
	needsReply := state == core.StateNeedsInput
	if meta.LastSeenAt.IsZero() && !updatedAt.IsZero() && time.Since(updatedAt) > 24*time.Hour {
		needsReply = false
	}
	return needsReply, isNewSinceSeen && !needsReply
}

func (a *Agent) markTaskSeen(taskID string) {
	if taskID == "" {
		return
	}
	snap, ok := a.mgr.Snapshot(taskID)
	if !ok {
		return
	}
	key := remoteSessionKey(snap.Task.ActiveHarness, snap.NativeID, snap.Task.ID)
	upd := snap.Task.UpdatedAt
	if snap.LastMessageAt.After(upd) {
		upd = snap.LastMessageAt
	}
	seenAt := time.Now()
	if upd.After(seenAt) {
		seenAt = upd
	}
	a.mgr.MarkSessionSeen(key, seenAt)
	// Viewing a completed reply clears soft trailing-'?' NeedsReply while keeping
	// real blocking prompts (PendingInput / StateNeedsInput) pinned until answered.
	if snap.NeedsReply && snap.PendingInput == nil && snap.Task.State != core.StateNeedsInput {
		a.mgr.DismissSessionQuestion(key, upd)
	}
}

func (a *Agent) buildTaskView(snap manager.TaskSnapshot, snaps []manager.TaskSnapshot, parents map[string]manager.SubagentParent) TaskView {
	v := snapshotToTaskView(snap)
	for _, child := range hq.ChildWorkers(snap.Task.ID, snaps, parents) {
		if child.Task.State != core.StateRunning && child.RunningSubagents == 0 && len(child.BgTasks) == 0 {
			continue
		}
		activity := strings.TrimSpace(child.Summary)
		if activity == "" {
			activity = strings.TrimSpace(child.LastActivity)
		}
		updated := child.Task.UpdatedAt
		if child.LastMessageAt.After(updated) {
			updated = child.LastMessageAt
		}
		v.Subagents = append(v.Subagents, SubagentView{
			SubagentInfo: core.SubagentInfo{
				ID: child.Task.ID, Role: child.Task.Name, Type: string(child.Task.ActiveHarness),
				Status: "running", Activity: activity, UpdatedAt: updated,
			},
			Origin: "dxh",
			TaskID: child.Task.ID,
		})
	}
	upd := snap.Task.UpdatedAt
	if snap.LastMessageAt.After(upd) {
		upd = snap.LastMessageAt
	}
	running := snap.Task.State == core.StateRunning || snap.RunningSubagents > 0 || len(snap.BgTasks) > 0 || snap.Supervision.Busy()
	key := remoteSessionKey(snap.Task.ActiveHarness, snap.NativeID, snap.Task.ID)
	needsInput, _ := a.classifyAttention(key, snap.Task.State, running, snap.NeedsReply, snap.PendingInput != nil, upd)
	v.NeedsReply = needsInput && snap.Task.State != core.StateNeedsInput && snap.PendingInput == nil
	return v
}

func (a *Agent) pushHostCounts(sessions []SessionSummary) {
	counts := computeHostCounts(sessions)
	a.connMu.Lock()
	q := a.wsSendQ
	if q == nil || (a.hasSentHostCounts && a.lastHostCounts == counts) {
		a.connMu.Unlock()
		return
	}
	a.lastHostCounts = counts
	a.hasSentHostCounts = true
	a.connMu.Unlock()

	q.PushJSON(HostEnvelope{
		Type:            "host_counts",
		SessionCount:    counts.sessions,
		RunningCount:    counts.running,
		NeedsInputCount: counts.needsInput,
	}, "host_counts")
}

func (a *Agent) pushUpdates(all bool, dirtyTasks map[string]struct{}) {
	a.connMu.Lock()
	hasRelay := a.wsSendQ != nil
	hasDirect := len(a.directClients) > 0
	hasClients := len(a.clientTasks) > 0
	if (!hasRelay && !hasDirect) || (!hasClients && !hasRelay) {
		a.connMu.Unlock()
		return
	}
	var clients map[string]string
	if hasClients {
		clients = make(map[string]string, len(a.clientTasks))
		for cid, tid := range a.clientTasks {
			clients[cid] = tid
		}
	}
	a.connMu.Unlock()

	snaps := a.mgr.SortedSnapshots()
	parents := manager.SubagentParents(snaps)
	sessions, folders := a.sessionList(snaps, parents)
	if hasRelay {
		a.pushHostCounts(sessions)
	}
	if !hasClients {
		return
	}

	a.mu.RLock()
	directURL := a.directURL
	a.mu.RUnlock()

	pinnedFolders := a.orderedPinnedFolders()
	archivedFolders := a.orderedArchivedFolders()
	parked := a.buildParkedList()
	taskCache := make(map[string]*TaskView)
	hqStates := make(map[string]remoteHQState)

	// Propagate dirty child task notifications up to ancestor tasks so an open parent
	// session on mobile updates its expandable sub-agent dock immediately.
	if !all && len(dirtyTasks) > 0 {
		parentOf := make(map[string]string, len(snaps))
		for _, s := range snaps {
			if s.Task.ParentTaskID != "" {
				parentOf[s.Task.ID] = s.Task.ParentTaskID
			}
		}
		expanded := make(map[string]struct{}, len(dirtyTasks))
		for id := range dirtyTasks {
			expanded[id] = struct{}{}
			cur := id
			for hops := 0; hops < 16; hops++ {
				p := parentOf[cur]
				if p == "" {
					break
				}
				if _, seen := expanded[p]; seen {
					break
				}
				expanded[p] = struct{}{}
				cur = p
			}
		}
		dirtyTasks = expanded
	}

	var workMode *WorkModeView
	if all {
		workMode = a.workModeView()
	}
	for cid, tid := range clients {
		var tv *TaskView
		if tid != "" {
			if _, ok := dirtyTasks[tid]; ok || all {
				if cached, ok := taskCache[tid]; ok {
					tv = cached
				} else if snap, ok := a.mgr.Snapshot(tid); ok {
					v := a.buildTaskView(snap, snaps, parents)
					tv = &v
					taskCache[tid] = tv
				}
			}
		}
		root := hq.ThreadRoot(tid, snaps, parents)
		hqState, ok := hqStates[root]
		if root != "" && !ok {
			hqState = a.readHQState(root)
			hqStates[root] = hqState
		}
		a.sendToClient(cid, ClientEnvelope{
			Type:            "task_update",
			TaskID:          tid,
			HQRoot:          root,
			HQTopics:        hqState.topics,
			HQHasHistory:    hqState.hasHistory,
			DirectURL:       directURL,
			Sessions:        sessions,
			Folders:         folders,
			PinnedFolders:   pinnedFolders,
			ArchivedFolders: archivedFolders,
			Supervisors:     manager.Supervisors(),
			Parked:          parked,
			WorkMode:        workMode,
			Task:            tv,
		})
	}
}

func (a *Agent) sendFullState(clientID, selectedTaskID string) {
	a.mu.RLock()
	defTask := a.defaultTaskID
	hostName := a.hostName
	directURL := a.directURL
	relayURL := a.relayBaseLocked()
	challenge, joined := a.deviceChallenge, a.deviceJoined
	a.mu.RUnlock()
	a.connMu.Lock()
	if !a.e2eClients[clientID] && a.directClients[clientID] == nil {
		challenge, joined = "", false
	}
	a.connMu.Unlock()

	if selectedTaskID == "" {
		selectedTaskID = defTask
	}
	snaps := a.mgr.SortedSnapshots()
	parents := manager.SubagentParents(snaps)
	sessions, folders := a.sessionList(snaps, parents)
	pinnedFolders := a.orderedPinnedFolders()
	parked := a.buildParkedList()
	var tv *TaskView
	if selectedTaskID != "" {
		if snap, ok := a.mgr.Snapshot(selectedTaskID); ok {
			v := a.buildTaskView(snap, snaps, parents)
			tv = &v
		}
	}
	if tv == nil {
		// Fall back to the highest-priority live task if default task no longer exists.
		for _, s := range sessions {
			if s.TaskID != "" {
				if snap, ok := a.mgr.Snapshot(s.TaskID); ok {
					selectedTaskID = s.TaskID
					v := a.buildTaskView(snap, snaps, parents)
					tv = &v
					break
				}
			}
		}
	}
	if selectedTaskID != "" {
		a.setClientTaskIfConnected(clientID, selectedTaskID)
	}

	root := hq.ThreadRoot(selectedTaskID, snaps, parents)
	hqState := a.readHQState(root)
	previewDomain, previews := a.previews.state()
	a.sendToClient(clientID, ClientEnvelope{
		Type:            "state_sync",
		PreviewDomain:   previewDomain,
		Previews:        previews,
		CronJobs:        a.cronJobs(),
		HQRoot:          root,
		HQTopics:        hqState.topics,
		HQHasHistory:    hqState.hasHistory,
		FileLimit:       maxTransferBytes,
		DeviceChallenge: challenge, DeviceJoined: joined,
		Voice:           voiceStatus(),
		HostName:        hostName,
		DXHVersion:      core.Version,
		DefaultTaskID:   selectedTaskID,
		BootID:          a.sentPrompts.bootID(),
		DirectURL:       directURL,
		RelayURL:        relayURL,
		Folders:         folders,
		PinnedFolders:   pinnedFolders,
		ArchivedFolders: a.orderedArchivedFolders(),
		Supervisors:     manager.Supervisors(),
		Sessions:        sessions,
		Parked:          parked,
		Models:          a.buildRemoteModelsList(),
		WorkMode:        a.workModeView(),
		Task:            tv,
	})
}

func (a *Agent) handleClientPayload(clientID string, raw json.RawMessage) {
	a.handleClientFrame(clientID, raw, false)
}

func (a *Agent) handleClientFrame(clientID string, raw json.RawMessage, direct bool) {
	var msg ClientEnvelope
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}

	a.connMu.Lock()
	expectE2E := a.e2eClients[clientID]
	if dev, ok := a.devices[clientID]; ok {
		dev.LastSeenAt = time.Now()
		a.devices[clientID] = dev
	}
	a.connMu.Unlock()

	if msg.Type == "ping" {
		a.sendToClient(clientID, ClientEnvelope{Type: "pong"})
		return
	}

	encrypted := msg.Type == "e2e"
	if encrypted {
		a.mu.RLock()
		key := DeriveE2EKey(a.clientSecret)
		a.mu.RUnlock()
		plain, err := DecryptE2E(key, msg.IV, msg.CT)
		if err != nil {
			a.sendActionResult(clientID, "", false, "e2e decryption failed", "", "")
			return
		}
		var inner ClientEnvelope
		if err := json.Unmarshal(plain, &inner); err != nil {
			return
		}
		msg = inner
		raw = plain
		if msg.Type == "ping" {
			a.sendToClient(clientID, ClientEnvelope{Type: "pong"})
			return
		}
	} else if expectE2E {
		// An E2E-negotiated client must not downgrade to plaintext action frames.
		a.sendActionResult(clientID, msg.ReqID, false, "encrypted frame required", "", "")
		return
	}

	if a.isWorkMode() && !isAllowedWorkWSAction(msg.Type) {
		a.sendActionResult(clientID, msg.ReqID, false, fmt.Sprintf("action %q is disabled in DXH Work mode", msg.Type), strings.TrimSpace(msg.TaskID), "")
		return
	}

	switch msg.Type {
	case "device_offer":
		if (encrypted && expectE2E) || direct {
			a.prepareDevice(clientID, msg)
		}
	case "transcribe", "cancel_transcription":
		a.handleVoice(clientID, msg)
	case "preview_list", "preview_ports", "preview_open", "preview_close":
		if a.isWorkMode() {
			a.sendActionResult(clientID, msg.ReqID, false, "localhost preview is disabled in DXH Work mode", "", "")
			return
		}
		a.previewAction(clientID, msg)

	case "cron_list", "cron_runs", "cron_create", "cron_update", "cron_set_enabled", "cron_run_now", "cron_delete", "cron_draft":
		reply, err := a.cronAction(msg, raw)
		reply.OK = err == nil
		if err != nil {
			reply.Error = err.Error()
		}
		a.sendToClient(clientID, reply)

	case "hq":
		handleHQ := func() {
			reply, err := a.hqAction(msg)
			reply.Type, reply.ReqID, reply.Action = "hq_result", msg.ReqID, msg.Action
			if err != nil {
				reply.Error = remoteHQErrorCopy.Replace(err.Error())
			} else {
				reply.OK = true
			}
			a.sendToClient(clientID, reply)
		}
		if msg.Action == "topic_auto" {
			go handleHQ()
		} else {
			handleHQ()
		}
		// Selection is a separate select_task from the requesting window.
	case "select_task":
		tid := strings.TrimSpace(msg.TaskID)
		if !a.setClientTaskIfConnected(clientID, tid) {
			return
		}
		if tid != "" {
			a.markTaskSeen(tid)
			if snap, ok := a.mgr.Snapshot(tid); ok && len(snap.Timeline) == 0 && snap.NativeID != "" {
				a.spawn(func() {
					ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
					_, _ = a.mgr.SyncHistory(ctx, tid, false)
					cancel()
					a.markTaskSeen(tid)
					if a.isClientConnected(clientID) {
						a.sendFullState(clientID, tid)
					}
				})
				return
			}
		}
		a.sendFullState(clientID, tid)

	case "open_discovered":
		if a.isWorkMode() {
			a.sendActionResult(clientID, msg.ReqID, false, "external coding session import is disabled in DXH Work mode", "", "")
			return
		}
		h, ok := core.ParseHarness(string(msg.Harness))
		if !ok {
			a.sendActionResult(clientID, msg.ReqID, false, "invalid harness", "", "")
			return
		}
		a.spawn(func() {
			ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
			defer cancel()
			nid := strings.TrimSpace(msg.NativeID)
			s := discover.Session{
				Harness:   h,
				SessionID: nid,
				Cwd:       strings.TrimSpace(msg.Cwd),
				Title:     strings.TrimSpace(msg.Title),
			}
			task, err := a.mgr.ImportSession(ctx, s, "")
			if err != nil {
				a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
				return
			}
			_, _ = a.mgr.SyncHistory(ctx, task.ID, false)
			if nid != "" {
				a.mgr.MarkSessionSeen(string(h)+":"+nid, time.Now())
			}
			a.markTaskSeen(task.ID)
			if !a.setClientTaskIfConnected(clientID, task.ID) {
				return
			}
			a.sendActionResult(clientID, msg.ReqID, true, "", task.ID, "Opened "+task.Name)
			a.sendFullState(clientID, task.ID)
		})

	case "send_prompt":
		a.handleSendPrompt(clientID, msg)

	case "respond_input":
		tid := strings.TrimSpace(msg.TaskID)
		if tid == "" || msg.Decision == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "task_id and decision are required", tid, "")
			return
		}
		a.markTaskSeen(tid)
		if err := a.mgr.RespondInput(tid, *msg.Decision); err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Response sent")

	case "cancel_turn":
		tid := strings.TrimSpace(msg.TaskID)
		if err := a.mgr.CancelTurn(tid); err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Cancelled")

	case "send_queued_now":
		tid := strings.TrimSpace(msg.TaskID)
		if tid == "" {
			a.sendActionResult(clientID, msg.ReqID, false, "task_id is required", tid, "")
			return
		}
		if err := a.mgr.SendQueuedNow(tid); err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Sending queued message now…")

	case "cancel_queued":
		tid := strings.TrimSpace(msg.TaskID)
		if tid == "" {
			a.sendActionResult(clientID, msg.ReqID, false, "task_id is required", tid, "")
			return
		}
		if _, _, ok := a.mgr.PopQueuedPrompt(tid); !ok {
			a.sendActionResult(clientID, msg.ReqID, false, "no queued message to cancel", tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Removed queued message")

	case "save_note", "save_draft":
		tid := strings.TrimSpace(msg.TaskID)
		text := strings.TrimSpace(msg.Text)
		if text == "" {
			a.sendActionResult(clientID, msg.ReqID, false, "note text is required", tid, "")
			return
		}
		item, err := a.mgr.SaveNote(tid, text)
		if err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Saved note: "+truncateRunesSingleLine(item.Title, 32))

	case "update_note":
		item, err := a.mgr.UpdateNote(strings.TrimSpace(msg.ItemID), msg.Text)
		if err != nil && item.ID == "" {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
			return
		}
		message := "Saved note: " + truncateRunesSingleLine(item.Title, 32)
		if err != nil {
			message = err.Error()
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", "", message)

	case "quick_park":
		tid := strings.TrimSpace(msg.TaskID)
		text := strings.TrimSpace(msg.Text)
		if text == "" {
			a.sendActionResult(clientID, msg.ReqID, false, "topic is required", tid, "")
			return
		}
		item, err := a.mgr.QuickPark(tid, text)
		if err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Parked: "+truncateRunesSingleLine(item.Title, 32))

	case "load_parked":
		tid := strings.TrimSpace(msg.TaskID)
		itemID := strings.TrimSpace(msg.ItemID)
		if tid == "" || itemID == "" {
			a.sendActionResult(clientID, msg.ReqID, false, "task_id and item_id are required", tid, "")
			return
		}
		item, err := a.mgr.LoadParkedIntoTask(tid, itemID)
		if err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Loaded "+truncateRunesSingleLine(item.Title, 28)+" into chat")

	case "delete_parked":
		itemID := strings.TrimSpace(msg.ItemID)
		if itemID == "" {
			a.sendActionResult(clientID, msg.ReqID, false, "item_id is required", "", "")
			return
		}
		if err := a.mgr.DeleteParked(itemID); err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", "", "Deleted")

	case "create_project":
		if a.cfg.WorkCreateProject == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "project creation is only available in DXH Work mode", "", "")
			return
		}
		dir, err := a.cfg.WorkCreateProject(msg.Name)
		if err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
			return
		}
		a.connMu.Lock()
		sel := a.clientTasks[clientID]
		a.connMu.Unlock()
		a.sendToClient(clientID, ClientEnvelope{
			Type:    "action_result",
			ReqID:   msg.ReqID,
			OK:      true,
			Cwd:     dir,
			Message: "Created project " + filepath.Base(dir),
		})
		a.sendFullState(clientID, sel)

	case "work_connect_integration":
		if a.cfg.WorkConnectIntegration == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "integration sign-in is not available on this server", "", "")
			return
		}
		name := strings.TrimSpace(msg.Name)
		redirectURI := strings.TrimSpace(msg.RedirectURI)
		reqID := msg.ReqID
		a.spawn(func() {
			authURL, _, authType, err := a.cfg.WorkConnectIntegration(a.ctx, name, redirectURI)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:     "action_result",
				ReqID:    reqID,
				OK:       true,
				Name:     name,
				AuthType: authType,
				Message:  authURL,
			})
			a.BroadcastFullState()
		})

	case "work_oauth_complete":
		if a.cfg.WorkCompleteOAuth == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "OAuth sign-in is not available on this server", "", "")
			return
		}
		name := strings.TrimSpace(msg.Name)
		code := strings.TrimSpace(msg.OAuthCode)
		oauthState := strings.TrimSpace(msg.OAuthState)
		reqID := msg.ReqID
		a.spawn(func() {
			igName, account, err := a.cfg.WorkCompleteOAuth(a.ctx, name, code, oauthState)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			summary := "Connected"
			if igName != "" && account != "" {
				summary = "Connected " + igName + " (" + account + ")"
			} else if account != "" {
				summary = "Connected (" + account + ")"
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:    "action_result",
				ReqID:   reqID,
				OK:      true,
				Name:    igName,
				Message: summary,
			})
			a.BroadcastFullState()
		})

	case "work_disconnect_integration":
		if a.cfg.WorkDisconnectIntegration == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "integration disconnect is not available on this server", "", "")
			return
		}
		name := strings.TrimSpace(msg.Name)
		reqID := msg.ReqID
		a.spawn(func() {
			if err := a.cfg.WorkDisconnectIntegration(a.ctx, name); err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendActionResult(clientID, reqID, true, "", "", "Disconnected")
			a.BroadcastFullState()
		})

	case "work_admin_save_integration":
		if a.cfg.WorkAdminSaveIntegration == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "admin access required", "", "")
			return
		}
		rawIg := append(json.RawMessage(nil), msg.WorkIntegration...)
		setupScript := msg.SetupScript
		oauthClientID := msg.OAuthClientID
		oauthClientSecret := msg.OAuthClientSecret
		var runSetup *bool
		if msg.RunSetup != nil {
			v := *msg.RunSetup
			runSetup = &v
		}
		reqID := msg.ReqID
		a.spawn(func() {
			out, err := a.cfg.WorkAdminSaveIntegration(a.ctx, rawIg, setupScript, runSetup, oauthClientID, oauthClientSecret)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", out)
				return
			}
			a.sendActionResult(clientID, reqID, true, "", "", out)
		})

	case "work_admin_detect_skill":
		if a.cfg.WorkAdminDetectSkill == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "admin access required", "", "")
			return
		}
		setupScript := msg.SetupScript
		reqID := msg.ReqID
		a.spawn(func() {
			rawIg, source, summary, out, err := a.cfg.WorkAdminDetectSkill(a.ctx, setupScript)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", out)
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:             "action_result",
				ReqID:            reqID,
				OK:               true,
				Message:          out,
				WorkIntegration:  rawIg,
				WorkDetectSource: source,
				WorkDetectNote:   summary,
			})
		})

	case "work_admin_discover_mcp":
		if a.cfg.WorkAdminDiscoverMCP == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "admin access required", "", "")
			return
		}
		mcpURL := strings.TrimSpace(msg.MCPURL)
		authHeader := strings.TrimSpace(msg.AuthHeader)
		authEnv := strings.TrimSpace(msg.AuthEnv)
		reqID := msg.ReqID
		a.spawn(func() {
			rawIg, note, err := a.cfg.WorkAdminDiscoverMCP(a.ctx, mcpURL, authHeader, authEnv)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:             "action_result",
				ReqID:            reqID,
				OK:               true,
				WorkIntegration:  rawIg,
				WorkDetectSource: "mcp",
				WorkDetectNote:   note,
				Message:          note,
			})
		})

	case "work_get_memory":
		if a.cfg.WorkGetMemory == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "personal memory is not available on this server", "", "")
			return
		}
		reqID := msg.ReqID
		a.spawn(func() {
			content, err := a.cfg.WorkGetMemory(a.ctx)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:   "action_result",
				ReqID:  reqID,
				OK:     true,
				Memory: content,
			})
		})

	case "work_save_memory":
		if a.cfg.WorkSaveMemory == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "personal memory is not available on this server", "", "")
			return
		}
		content := msg.Memory
		reqID := msg.ReqID
		a.spawn(func() {
			if err := a.cfg.WorkSaveMemory(a.ctx, content); err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:    "action_result",
				ReqID:   reqID,
				OK:      true,
				Memory:  content,
				Message: "Saved personal memory",
			})
		})

	case "work_list_todos":
		if a.cfg.WorkListTodos == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "todos are not available on this server", "", "")
			return
		}
		reqID := msg.ReqID
		a.spawn(func() {
			todos, err := a.cfg.WorkListTodos(a.ctx)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:  "action_result",
				ReqID: reqID,
				OK:    true,
				Todos: todos,
			})
		})

	case "work_create_todo":
		if a.cfg.WorkCreateTodo == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "todos are not available on this server", "", "")
			return
		}
		title := strings.TrimSpace(msg.Title)
		detail := strings.TrimSpace(msg.TodoDetail)
		priority := strings.TrimSpace(msg.TodoPriority)
		dueAt := strings.TrimSpace(msg.TodoDueAt)
		reqID := msg.ReqID
		a.spawn(func() {
			td, err := a.cfg.WorkCreateTodo(a.ctx, title, detail, priority, dueAt)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:    "action_result",
				ReqID:   reqID,
				OK:      true,
				Todo:    &td,
				Message: "Added todo",
			})
			a.BroadcastFullState()
		})

	case "work_update_todo":
		if a.cfg.WorkUpdateTodo == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "todos are not available on this server", "", "")
			return
		}
		id := strings.TrimSpace(msg.TodoID)
		status := strings.TrimSpace(msg.TodoStatus)
		taskID := strings.TrimSpace(msg.TaskID)
		reqID := msg.ReqID
		a.spawn(func() {
			td, err := a.cfg.WorkUpdateTodo(a.ctx, id, status, taskID)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:  "action_result",
				ReqID: reqID,
				OK:    true,
				Todo:  &td,
			})
			a.BroadcastFullState()
		})

	case "work_scan_todos":
		if a.cfg.WorkScanTodos == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "todo scanning is not available on this server", "", "")
			return
		}
		reqID := msg.ReqID
		a.spawn(func() {
			taskID, err := a.cfg.WorkScanTodos(a.ctx)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:    "action_result",
				ReqID:   reqID,
				OK:      true,
				TaskID:  taskID,
				Message: "Scanning your connected tools…",
			})
			a.BroadcastFullState()
		})

	case "work_do_todo":
		if a.cfg.WorkDoTodo == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "todos are not available on this server", "", "")
			return
		}
		id := strings.TrimSpace(msg.TodoID)
		cwd := strings.TrimSpace(msg.Cwd)
		if a.isWorkMode() {
			if resolved, _, err := a.resolveWorkProjectCwd(cwd, false); err == nil {
				cwd = resolved
			} else {
				cwd = a.cfg.DefaultCwd
			}
		}
		reqID := msg.ReqID
		a.spawn(func() {
			taskID, td, err := a.cfg.WorkDoTodo(a.ctx, id, cwd)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.setClientTaskIfConnected(clientID, taskID)
			a.sendToClient(clientID, ClientEnvelope{
				Type:    "action_result",
				ReqID:   reqID,
				OK:      true,
				TaskID:  taskID,
				Todo:    &td,
				Message: "Started " + td.Title,
			})
			a.BroadcastFullState()
		})

	case "work_admin_delete_integration":
		if a.cfg.WorkAdminDeleteIntegration == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "admin access required", "", "")
			return
		}
		name := strings.TrimSpace(msg.Name)
		reqID := msg.ReqID
		a.spawn(func() {
			if err := a.cfg.WorkAdminDeleteIntegration(a.ctx, name); err != nil {
				a.sendActionResult(clientID, reqID, false, err.Error(), "", "")
				return
			}
			a.sendActionResult(clientID, reqID, true, "", "", "Removed "+name)
		})

	case "create_task":
		workMode := a.isWorkMode()
		h := core.HarnessAgy
		if workMode {
			h = core.HarnessWork
			if rawH := strings.TrimSpace(string(msg.Harness)); rawH != "" && core.Harness(strings.ToLower(rawH)) != core.HarnessWork {
				a.sendActionResult(clientID, msg.ReqID, false, "unsupported harness in DXH Work mode: "+rawH, "", "")
				return
			}
		} else if rawH := strings.TrimSpace(string(msg.Harness)); rawH != "" {
			parsed, ok := core.ParseHarness(rawH)
			if !ok {
				a.sendActionResult(clientID, msg.ReqID, false, "unsupported harness: "+rawH, "", "")
				return
			}
			h = parsed
		}
		var cwd string
		createdDir := false
		if workMode && a.cfg.WorkProjectsRoot != "" {
			var err error
			cwd, createdDir, err = a.resolveWorkProjectCwd(msg.Cwd, msg.CreateDir)
			if err != nil {
				a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
				return
			}
		} else {
			cwd = core.ExpandHome(strings.TrimSpace(msg.Cwd))
			if cwd == "" {
				cwd = a.cfg.DefaultCwd
			}
			if cwd == "" {
				cwd, _ = os.Getwd()
			}
			if cwd != "" && !filepath.IsAbs(cwd) {
				base := a.cfg.DefaultCwd
				if base == "" {
					base, _ = os.Getwd()
				}
				if base != "" {
					cwd = filepath.Join(base, cwd)
				}
			}
			if cwd != "" {
				cwd = filepath.Clean(cwd)
			}
			if info, err := os.Stat(cwd); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					if !msg.CreateDir {
						a.sendToClient(clientID, ClientEnvelope{
							Type:      "action_result",
							ReqID:     msg.ReqID,
							OK:        false,
							Error:     "folder does not exist: " + cwd,
							ErrorCode: ErrCodeFolderNotFound,
							Cwd:       cwd,
						})
						return
					}
					if mkErr := os.MkdirAll(cwd, 0o755); mkErr != nil {
						a.sendActionResult(clientID, msg.ReqID, false, "failed to create folder: "+mkErr.Error(), "", "")
						return
					}
					createdDir = true
				} else {
					a.sendActionResult(clientID, msg.ReqID, false, "cannot access folder: "+err.Error(), "", "")
					return
				}
			} else if !info.IsDir() {
				a.sendActionResult(clientID, msg.ReqID, false, "path is not a folder: "+cwd, "", "")
				return
			}
		}
		name := strings.TrimSpace(msg.Name)
		prompt := strings.TrimSpace(msg.Prompt)
		if name == "" && prompt != "" {
			name = truncateRunesSingleLine(prompt, 40)
		}
		if name == "" {
			if workMode {
				name = "New session"
			} else {
				name = fmt.Sprintf("%s-%s", h, filepath.Base(cwd))
			}
		}
		task, err := a.mgr.CreateTask(name, h, cwd)
		if err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
			return
		}
		if prompt != "" || len(msg.Attachments) > 0 {
			if len(msg.Attachments) > 0 {
				if atts, err := saveUploadedImages(msg.Attachments); err == nil {
					_ = a.mgr.SendPromptWithAttachments(task.ID, prompt, atts)
				}
			} else {
				_ = a.mgr.SendPrompt(task.ID, prompt)
			}
		}
		a.setClientTaskIfConnected(clientID, task.ID)
		createdMsg := "Created " + task.Name
		if createdDir {
			if workMode {
				createdMsg = "Created project & " + task.Name
			} else {
				createdMsg = "Created folder & " + task.Name
			}
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", task.ID, createdMsg)
		a.sendFullState(clientID, task.ID)

	case "switch_harness":
		if a.isWorkMode() {
			a.sendActionResult(clientID, msg.ReqID, false, "harness switching is not used in DXH Work mode", strings.TrimSpace(msg.TaskID), "")
			return
		}
		tid := strings.TrimSpace(msg.TaskID)
		h, ok := core.ParseHarness(string(msg.Harness))
		if !ok {
			a.sendActionResult(clientID, msg.ReqID, false, "unsupported harness", tid, "")
			return
		}
		if snap, ok := a.mgr.SnapshotMeta(tid); ok && snap.Task.ActiveHarness == h {
			a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Already on "+string(h))
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := a.mgr.ForkTask(ctx, manager.ContinueOnRequest(tid, h))
		if err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.setClientTaskIfConnected(clientID, res.Task.ID)
		a.sendActionResult(clientID, msg.ReqID, true, "", res.Task.ID, "New "+string(h)+" session: "+res.Task.Name)
		a.sendFullState(clientID, res.Task.ID)

	case "sub":
		tid := strings.TrimSpace(msg.TaskID)
		if tid == "" {
			a.sendActionResult(clientID, msg.ReqID, false, "task_id is required", "", "")
			return
		}
		rawPrompt := strings.TrimSpace(msg.Text)
		if rawPrompt == "" {
			rawPrompt = strings.TrimSpace(msg.Prompt)
		}
		var h core.Harness
		if rawH := strings.TrimSpace(string(msg.Harness)); rawH != "" {
			parsed, ok := core.ParseHarness(rawH)
			if !ok {
				a.sendActionResult(clientID, msg.ReqID, false, "unsupported harness: "+rawH, tid, "")
				return
			}
			h = parsed
		} else if fields := strings.Fields(rawPrompt); len(fields) >= 2 {
			if parsed, ok := core.ParseHarness(fields[0]); ok {
				h = parsed
				rawPrompt = strings.TrimSpace(strings.TrimPrefix(rawPrompt, fields[0]))
			}
		}
		var atts []core.Attachment
		if len(msg.Attachments) > 0 {
			saved, err := saveUploadedImages(msg.Attachments)
			if err != nil {
				a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
				return
			}
			atts = saved
		}
		if rawPrompt == "" && len(atts) == 0 {
			a.sendActionResult(clientID, msg.ReqID, false, "prompt is required for /sub", tid, "")
			return
		}
		child, err := a.mgr.SpawnSideSubagent(tid, h, rawPrompt, atts)
		if err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "⑂ Spawned "+child.Name+" ("+string(child.ActiveHarness)+")")
		a.sendFullState(clientID, tid)

	case "compact":
		tid := strings.TrimSpace(msg.TaskID)
		if tid == "" {
			a.sendActionResult(clientID, msg.ReqID, false, "task_id is required", "", "")
			return
		}
		focus := strings.TrimSpace(msg.Text)
		if err := a.mgr.CompactTask(tid, focus); err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Compacted session — fresh thread ready")
		a.sendFullState(clientID, tid)

	case "clear":
		tid := strings.TrimSpace(msg.TaskID)
		if tid == "" {
			a.sendActionResult(clientID, msg.ReqID, false, "task_id is required", "", "")
			return
		}
		task, err := a.mgr.CreateFreshTask(tid)
		if err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.setClientTaskIfConnected(clientID, task.ID)
		a.sendActionResult(clientID, msg.ReqID, true, "", task.ID, "Started fresh session: "+task.Name)
		a.sendFullState(clientID, task.ID)

	case "diff":
		reqID := msg.ReqID
		taskID := strings.TrimSpace(msg.TaskID)
		a.spawn(func() {
			select {
			case a.readFileSem <- struct{}{}:
				defer func() { <-a.readFileSem }()
			case <-a.ctx.Done():
				return
			}
			if taskID == "" {
				a.connMu.Lock()
				taskID = a.clientTasks[clientID]
				a.connMu.Unlock()
			}
			cwd := a.cfg.DefaultCwd
			if taskID != "" {
				if snap, ok := a.mgr.Snapshot(taskID); ok && strings.TrimSpace(snap.Task.Cwd) != "" {
					cwd = snap.Task.Cwd
				}
			}
			diffView, err := collectGitDiffForRemote(a.ctx, cwd)
			if err != nil {
				a.sendToClient(clientID, ClientEnvelope{
					Type:  "diff_result",
					ReqID: reqID,
					OK:    false,
					Error: err.Error(),
				})
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:  "diff_result",
				ReqID: reqID,
				OK:    true,
				Diff:  diffView,
			})
		})

	case "review":
		reqID := msg.ReqID
		tid := strings.TrimSpace(msg.TaskID)
		rawArgs := strings.TrimSpace(msg.Text)
		if tid == "" {
			a.sendActionResult(clientID, reqID, false, "task_id is required", "", "")
			return
		}
		snap, ok := a.mgr.Snapshot(tid)
		if !ok {
			a.sendActionResult(clientID, reqID, false, "session not found", tid, "")
			return
		}
		harnesses, focus, errMsg := parseRemoteReviewArgs(rawArgs)
		if errMsg != "" {
			a.sendActionResult(clientID, reqID, false, errMsg, tid, "")
			return
		}
		a.spawn(func() {
			existing := make(map[string]bool)
			for _, s := range a.mgr.SortedSnapshots() {
				if s.Task.ParentTaskID == tid {
					existing[s.Task.Name] = true
				}
			}
			prompt := buildRemoteReviewPrompt(a.ctx, snap, focus)
			var spawned []string
			var failed []string
			for _, h := range harnesses {
				name := remoteReviewChildName(snap.Task.Name, h, existing)
				existing[name] = true
				child, err := a.mgr.SpawnSession(manager.SpawnRequest{
					ParentTaskID: tid,
					Name:         name,
					Harness:      h,
					Cwd:          snap.Task.Cwd,
				})
				if err != nil {
					failed = append(failed, fmt.Sprintf("%s: %v", h, err))
					continue
				}
				if err := a.mgr.SendPrompt(child.ID, prompt); err != nil {
					failed = append(failed, fmt.Sprintf("%s: %v", h, err))
					continue
				}
				spawned = append(spawned, string(h))
			}
			if len(spawned) == 0 {
				a.sendActionResult(clientID, reqID, false, "review failed: "+strings.Join(failed, "; "), tid, "")
				return
			}
			note := fmt.Sprintf("⑂ Started %d-harness review (%s) — watch live in the sub-agent dock.", len(spawned), strings.Join(spawned, ", "))
			a.mgr.AddSystemNote(tid, note)
			a.sendActionResult(clientID, reqID, true, "", tid, fmt.Sprintf("⑂ Started %d reviewer%s (%s)", len(spawned), func() string {
				if len(spawned) == 1 {
					return ""
				}
				return "s"
			}(), strings.Join(spawned, ", ")))
			if a.isClientConnected(clientID) {
				a.sendFullState(clientID, tid)
			}
		})

	case "supervise":
		tid := strings.TrimSpace(msg.TaskID)
		var req core.SuperviseRequest
		if msg.Supervise != nil {
			req = *msg.Supervise
		}
		a.spawn(func() {
			var err error
			if msg.Action == "off" {
				err = a.mgr.StopSupervise(tid)
			} else {
				err = a.mgr.Supervise(tid, req)
			}
			if err != nil {
				a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
				return
			}
			a.sendActionResult(clientID, msg.ReqID, true, "", "", "") // naming the session would open it
			if a.isClientConnected(clientID) {
				a.sendFullState(clientID, tid)
			}
		})

	case "set_permission":
		tid := strings.TrimSpace(msg.TaskID)
		if msg.Mode != core.PermAuto && msg.Mode != core.PermAsk {
			a.sendActionResult(clientID, msg.ReqID, false, "invalid permission mode", tid, "")
			return
		}
		if err := a.mgr.SetPermissionMode(tid, msg.Mode); err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Permissions: "+string(msg.Mode))
		a.sendFullState(clientID, tid)

	case "set_model":
		tid := strings.TrimSpace(msg.TaskID)
		if err := a.mgr.SetTaskModelEffort(tid, strings.TrimSpace(msg.Model), strings.TrimSpace(msg.Effort)); err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		toast := "Model updated"
		if snap, ok := a.mgr.Snapshot(tid); ok {
			bm, ef := discover.ProfileFor(snap.Task.ActiveHarness).DisplayModelEffort(snap.Task.Model, snap.Task.Effort)
			switch {
			case bm != "" && ef != "":
				toast = "Model: " + bm + " · " + ef
			case bm != "":
				toast = "Model: " + bm
			default:
				toast = "Model: provider default"
			}
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, toast)
		a.sendFullState(clientID, tid)

	case "rename_task":
		tid := strings.TrimSpace(msg.TaskID)
		if err := a.mgr.RenameTask(tid, strings.TrimSpace(msg.Name)); err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Renamed")
		a.sendFullState(clientID, tid)

	case "kill_task":
		tid := strings.TrimSpace(msg.TaskID)
		if err := a.mgr.KillTask(tid); err != nil {
			a.sendActionResult(clientID, msg.ReqID, false, err.Error(), tid, "")
			return
		}
		a.connMu.Lock()
		if a.clientTasks[clientID] == tid {
			a.clientTasks[clientID] = ""
		}
		curTask := a.clientTasks[clientID]
		a.connMu.Unlock()
		a.sendActionResult(clientID, msg.ReqID, true, "", "", "Session archived")
		a.sendFullState(clientID, curTask)

	case "mark_seen":
		tid := strings.TrimSpace(msg.TaskID)
		if tid != "" {
			a.markTaskSeen(tid)
		} else if nid := strings.TrimSpace(msg.NativeID); nid != "" && msg.Harness != "" {
			a.mgr.MarkSessionSeen(string(msg.Harness)+":"+nid, time.Now())
		}
		if msg.ReqID != "" {
			a.sendActionResult(clientID, msg.ReqID, true, "", tid, "")
		}

	case "dismiss_question":
		tid := strings.TrimSpace(msg.TaskID)
		if tid == "" {
			nid := strings.TrimSpace(msg.NativeID)
			if nid == "" || msg.Harness == "" {
				a.sendActionResult(clientID, msg.ReqID, false, "No open question to dismiss", "", "")
				return
			}
			askedAt, err := time.Parse(time.RFC3339Nano, msg.QuestionAt)
			if err != nil {
				askedAt = time.Now()
			}
			a.mgr.DismissSessionQuestion(string(msg.Harness)+":"+nid, askedAt)
			a.sendActionResult(clientID, msg.ReqID, true, "", "", "Marked seen")
			return
		}
		snap, ok := a.mgr.Snapshot(tid)
		if !ok || !snap.NeedsReply || snap.Task.State != core.StateIdle || snap.PendingInput != nil {
			a.sendActionResult(clientID, msg.ReqID, false, "No open question to dismiss", tid, "")
			return
		}
		askedAt := snap.Task.UpdatedAt
		if snap.LastMessageAt.After(askedAt) {
			askedAt = snap.LastMessageAt
		}
		if shownAt, err := time.Parse(time.RFC3339Nano, msg.QuestionAt); err != nil || !shownAt.Equal(askedAt) {
			a.sendActionResult(clientID, msg.ReqID, false, "The question changed. Review it before dismissing.", tid, "")
			return
		}
		a.mgr.DismissSessionQuestion(remoteSessionKey(snap.Task.ActiveHarness, snap.NativeID, snap.Task.ID), askedAt)
		a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Question dismissed")

	case "mark_unread":
		tid := strings.TrimSpace(msg.TaskID)
		key := ""
		if tid != "" {
			if snap, ok := a.mgr.Snapshot(tid); ok {
				key = remoteSessionKey(snap.Task.ActiveHarness, snap.NativeID, snap.Task.ID)
			} else {
				key = "task:" + tid
			}
		} else if nid := strings.TrimSpace(msg.NativeID); nid != "" && msg.Harness != "" {
			key = string(msg.Harness) + ":" + nid
		}
		if key == "" {
			if msg.ReqID != "" {
				a.sendActionResult(clientID, msg.ReqID, false, "task_id is required", tid, "")
			}
			return
		}
		a.mgr.MarkSessionUnread(key)
		if msg.ReqID != "" {
			a.sendActionResult(clientID, msg.ReqID, true, "", tid, "Marked unread")
		}

	case "toggle_folder_archive":
		var cwd string
		if a.isWorkMode() && a.cfg.WorkProjectsRoot != "" {
			valid, _, err := a.resolveWorkProjectCwd(msg.Cwd, false)
			if err != nil {
				a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
				return
			}
			cwd = valid
		} else {
			cwd = projectRootForRemoteFolder(msg.Cwd)
			if !filepath.IsAbs(cwd) {
				a.sendActionResult(clientID, msg.ReqID, false, "choose a project folder on this host", "", "")
				return
			}
		}
		a.folderArchiveMu.Lock()
		archived := a.mgr.ToggleFolderArchive(cwd)
		a.folderArchiveMu.Unlock()
		toast := "Restored " + shortFolder(cwd)
		if archived {
			toast = "Archived " + shortFolder(cwd)
		}
		a.sendActionResult(clientID, msg.ReqID, true, "", "", toast)

	case "toggle_folder_pin":
		cwd := strings.TrimSpace(msg.Cwd)
		if cwd == "" {
			if msg.ReqID != "" {
				a.sendActionResult(clientID, msg.ReqID, false, "cwd is required", "", "")
			}
			return
		}
		if a.isWorkMode() && a.cfg.WorkProjectsRoot != "" {
			valid, _, err := a.resolveWorkProjectCwd(cwd, false)
			if err != nil {
				if msg.ReqID != "" {
					a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
				}
				return
			}
			cwd = valid
		} else {
			cwd = projectRootForRemoteFolder(cwd)
		}
		pinned := a.mgr.ToggleFolderPin(cwd)
		label := shortFolder(cwd)
		if label == "" {
			label = cwd
		}
		if msg.ReqID != "" {
			toast := "Unpinned " + label
			if pinned {
				toast = "📌 Pinned " + label
			}
			a.sendActionResult(clientID, msg.ReqID, true, "", "", toast)
		}

	case "get_models":
		reqID := msg.ReqID
		if a.isWorkMode() {
			a.sendToClient(clientID, ClientEnvelope{
				Type:    "models_data",
				ReqID:   reqID,
				Models:  a.buildRemoteModelsList(),
				Loading: false,
			})
			return
		}
		targets := []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude}
		switch msg.Harness {
		case core.HarnessAgy, core.HarnessCodex, core.HarnessClaude:
			targets = []core.Harness{msg.Harness}
		}
		now := time.Now()
		var toFetch []core.Harness
		loading := false
		a.connMu.Lock()
		fetchFn := a.fetchModelsFn
		if fetchFn == nil {
			fetchFn = discover.FetchModels
		}
		for _, h := range targets {
			pm := a.providerModels[h]
			lastAt := a.modelsFetchedAt[h]
			live := pm.Live && len(pm.Models) > 0
			stale := lastAt.IsZero() || (!live && now.Sub(lastAt) >= 30*time.Second)
			if (msg.Refresh || stale) && !a.modelsFetching[h] {
				a.modelsFetching[h] = true
				a.modelsFetchedAt[h] = now
				toFetch = append(toFetch, h)
			}
			if a.modelsFetching[h] {
				loading = true
			}
		}
		a.connMu.Unlock()

		a.sendToClient(clientID, ClientEnvelope{
			Type:    "models_data",
			ReqID:   reqID,
			Models:  a.buildRemoteModelsList(),
			Loading: loading,
		})
		if len(toFetch) > 0 {
			a.spawn(func() {
				var wg sync.WaitGroup
				for _, h := range toFetch {
					wg.Add(1)
					go func(h core.Harness) {
						defer wg.Done()
						defer func() {
							a.connMu.Lock()
							a.modelsFetching[h] = false
							a.modelsFetchedAt[h] = time.Now()
							a.connMu.Unlock()
						}()
						ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
						defer cancel()
						fresh := fetchFn(ctx, h)
						if len(fresh.Models) == 0 {
							return
						}
						fresh.Harness = h
						a.connMu.Lock()
						prev := a.providerModels[h]
						if !prev.Live || fresh.Live {
							a.providerModels[h] = fresh
						}
						a.connMu.Unlock()
					}(h)
				}
				wg.Wait()
				if a.isClientConnected(clientID) {
					a.sendToClient(clientID, ClientEnvelope{
						Type:    "models_data",
						ReqID:   reqID,
						Models:  a.buildRemoteModelsList(),
						Loading: false,
					})
				}
			})
		}

	case "get_usage":
		reqID := msg.ReqID
		cached := a.mgr.ProviderUsageSnapshot()
		now := time.Now()
		a.connMu.Lock()
		stale := a.lastUsageRefresh.IsZero() || now.Sub(a.lastUsageRefresh) > 20*time.Second || len(cached) == 0
		shouldRefresh := (msg.Refresh || stale) && !a.usageRefreshing
		if shouldRefresh {
			a.usageRefreshing = true
		}
		loading := a.usageRefreshing
		a.connMu.Unlock()

		a.sendToClient(clientID, ClientEnvelope{
			Type:    "usage_data",
			ReqID:   reqID,
			Usage:   buildRemoteUsageList(cached, now),
			Loading: loading,
		})
		if shouldRefresh {
			a.spawn(func() {
				defer func() {
					a.connMu.Lock()
					a.usageRefreshing = false
					a.connMu.Unlock()
				}()
				ctx, cancel := context.WithTimeout(a.ctx, 11*time.Second)
				defer cancel()
				fresh := a.mgr.RefreshUsage(ctx)
				doneAt := time.Now()
				a.connMu.Lock()
				a.lastUsageRefresh = doneAt
				a.connMu.Unlock()
				if a.isClientConnected(clientID) {
					a.sendToClient(clientID, ClientEnvelope{
						Type:    "usage_data",
						ReqID:   reqID,
						Usage:   buildRemoteUsageList(fresh, doneAt),
						Loading: false,
					})
				}
			})
		}

	case "upload_file":
		destDir := ""
		var projectRoot string
		if a.isWorkMode() && a.cfg.WorkProjectsRoot != "" {
			tid := strings.TrimSpace(msg.TaskID)
			if tid == "" {
				a.connMu.Lock()
				tid = a.clientTasks[clientID]
				a.connMu.Unlock()
			}
			rawCwd := a.cfg.DefaultCwd
			if tid != "" {
				if snap, ok := a.mgr.Snapshot(tid); ok && snap.Task.Cwd != "" {
					rawCwd = snap.Task.Cwd
				}
			}
			validDir, _, err := a.resolveWorkProjectCwd(rawCwd, false)
			if err != nil {
				a.replyTransfer(clientID, msg.ReqID, "", nil, err)
				return
			}
			root, err := os.OpenRoot(validDir)
			if err != nil {
				a.replyTransfer(clientID, msg.ReqID, "", nil, err)
				return
			}
			if st, err := root.Lstat("uploads"); err == nil {
				if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
					_ = root.Close()
					a.replyTransfer(clientID, msg.ReqID, "", nil, errors.New("project uploads path is not a regular directory"))
					return
				}
			} else if errors.Is(err, os.ErrNotExist) {
				if err := root.Mkdir("uploads", 0o755); err != nil {
					_ = root.Close()
					a.replyTransfer(clientID, msg.ReqID, "", nil, err)
					return
				}
			} else {
				_ = root.Close()
				a.replyTransfer(clientID, msg.ReqID, "", nil, err)
				return
			}
			_ = root.Close()
			projectRoot = validDir
			destDir = filepath.Join(validDir, "uploads")
		}
		path, err := a.fileUploads.writeTo(clientID, msg, destDir)
		if err == nil && projectRoot != "" && path != "" {
			if rel, rErr := filepath.Rel(projectRoot, path); rErr == nil && filepath.IsLocal(rel) {
				path = filepath.ToSlash(rel)
			}
		}
		a.replyTransfer(clientID, msg.ReqID, path, nil, err)

	case "read_file", "download_file", "list_files":
		reqPath := strings.TrimSpace(msg.Path)
		hintCwd := strings.TrimSpace(msg.Cwd)
		taskID := strings.TrimSpace(msg.TaskID)
		a.spawn(func() {
			select {
			case a.readFileSem <- struct{}{}:
				defer func() { <-a.readFileSem }()
			case <-a.ctx.Done():
				return
			}
			var taskCwd string
			var recentPaths []string
			if taskID == "" {
				a.connMu.Lock()
				taskID = a.clientTasks[clientID]
				a.connMu.Unlock()
			}
			if taskID != "" {
				if snap, ok := a.mgr.Snapshot(taskID); ok {
					taskCwd = snap.Task.Cwd
					if msg.Type == "read_file" {
						recentPaths = collectRecentTaskPaths(snap)
					}
				}
			}
			var allowedRoots []string
			var baseCwd string
			if a.isWorkMode() && a.cfg.WorkProjectsRoot != "" {
				// Strictly scope Work Mode file access to ONE authorized project directory,
				// never client-controlled pins and never sibling projects when a task is open.
				cand := taskCwd
				if cand == "" {
					cand = hintCwd
				}
				if cand == "" && reqPath != "" && filepath.IsAbs(reqPath) {
					cand = a.projectRootForFolder(reqPath)
				}
				if cand == "" {
					cand = a.cfg.DefaultCwd
				}
				validRoot, _, err := a.resolveWorkProjectCwd(cand, false)
				if err != nil {
					if msg.Type == "download_file" {
						a.replyTransfer(clientID, msg.ReqID, "", nil, err)
					} else if msg.Type == "list_files" {
						a.sendToClient(clientID, ClientEnvelope{Type: "file_list", ReqID: msg.ReqID, OK: false, Error: err.Error()})
					} else {
						a.sendToClient(clientID, ClientEnvelope{Type: "file_content", ReqID: msg.ReqID, OK: false, Error: err.Error()})
					}
					return
				}
				allowedRoots = []string{validRoot}
				baseCwd = validRoot
			} else {
				_, folders := a.buildSessionList()
				allowedRoots = make([]string, 0, len(folders)+2)
				if taskCwd != "" {
					allowedRoots = append(allowedRoots, taskCwd)
				}
				if a.cfg.DefaultCwd != "" {
					allowedRoots = append(allowedRoots, a.cfg.DefaultCwd)
				}
				allowedRoots = append(allowedRoots, folders...)
				// Base dir defaults to server-side taskCwd; hintCwd is only honored inside allowedRoots.
				baseCwd = taskCwd
				if hintCwd != "" && msg.Type != "list_files" {
					baseCwd = hintCwd
				}
				if baseCwd == "" {
					baseCwd = a.cfg.DefaultCwd
				}
			}
			if msg.Type == "download_file" {
				part, err := downloadChunk(reqPath, allowedRoots, msg.Chunk)
				a.replyTransfer(clientID, msg.ReqID, "", part, err)
				return
			}
			if msg.Type == "list_files" {
				list, err := listFilesForRemote(a.ctx, reqPath, baseCwd, allowedRoots)
				reply := ClientEnvelope{Type: "file_list", ReqID: msg.ReqID, OK: err == nil, FileListView: list}
				if err != nil {
					reply.Error = err.Error()
				}
				a.sendToClient(clientID, reply)
				return
			}
			if reqPath == "" {
				reqPath = baseCwd
			}
			var fv *FileContentView
			var err error
			if strings.HasPrefix(reqPath, core.ArtifactPrefix) {
				var art core.Artifact
				art, err = a.mgr.ReadArtifact(taskID, reqPath)
				if err == nil {
					fv = &FileContentView{Path: reqPath, Name: art.Name, MimeType: art.MIME, Size: int64(len(art.Data)), ImageData: base64.StdEncoding.EncodeToString(art.Data)}
				}
			} else {
				fv, err = readFileForRemote(a.ctx, reqPath, baseCwd, allowedRoots, recentPaths)
			}
			if err != nil {
				a.sendToClient(clientID, ClientEnvelope{
					Type:  "file_content",
					ReqID: msg.ReqID,
					OK:    false,
					Error: err.Error(),
				})
				return
			}
			if !a.sendToClient(clientID, ClientEnvelope{
				Type:  "file_content",
				ReqID: msg.ReqID,
				OK:    true,
				File:  fv,
			}) {
				a.sendToClient(clientID, ClientEnvelope{
					Type:  "file_content",
					ReqID: msg.ReqID,
					OK:    false,
					Error: "file preview is too large to send",
				})
			}
		})

	case "update_host":
		if a.cfg.OnUpdate == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "self-update is not configured on this host", "", "")
			return
		}
		rawArgs := strings.TrimSpace(msg.Text)
		reqID := msg.ReqID
		a.spawn(func() {
			var checkOnly bool
			var targetVersion string
			fields := strings.Fields(rawArgs)
			if len(fields) > 0 && strings.EqualFold(fields[0], "dxh") {
				fields = fields[1:]
			}
			for _, f := range fields {
				low := strings.ToLower(strings.TrimSpace(f))
				switch low {
				case "":
				case "check", "--check":
					checkOnly = true
				case "force", "--force", "-f":
					// hostUpdate installs latest unless checkOnly; keep UX forgiving
				default:
					if strings.HasPrefix(low, "-") || targetVersion != "" {
						a.sendActionResult(clientID, reqID, false, "Usage: /update [check|vX.Y.Z]", "", "")
						return
					}
					targetVersion = strings.TrimSpace(f)
				}
			}
			ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
			defer cancel()
			out, err := a.cfg.OnUpdate(ctx, checkOnly, targetVersion)
			if err != nil {
				a.sendActionResult(clientID, reqID, false, "Update failed: "+err.Error(), "", "")
				return
			}
			curVer := strings.TrimPrefix(strings.TrimSpace(out.CurrentVersion), "v")
			latestVer := strings.TrimPrefix(strings.TrimSpace(out.LatestVersion), "v")
			if checkOnly {
				if out.UpToDate || latestVer == "" {
					a.sendActionResult(clientID, reqID, true, "", "", fmt.Sprintf("dxh v%s is up to date", curVer))
				} else {
					a.sendActionResult(clientID, reqID, true, "", "", fmt.Sprintf("Update available: v%s → v%s · run /update to install", curVer, latestVer))
				}
				return
			}
			if !out.Updated {
				a.sendActionResult(clientID, reqID, true, "", "", fmt.Sprintf("dxh v%s is already up to date", curVer))
				return
			}
			label := fmt.Sprintf("Updated dxh v%s → v%s", curVer, latestVer)
			if curVer == "" || curVer == latestVer {
				label = fmt.Sprintf("Updated dxh v%s", latestVer)
			}
			ongoing := a.busyServerItems()
			if len(ongoing) > 0 {
				a.sendToClient(clientID, ClientEnvelope{
					Type:       "action_result",
					ReqID:      reqID,
					OK:         true,
					ServerBusy: true,
					Ongoing:    ongoing,
					Version:    latestVer,
					Message:    label,
				})
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:       "action_result",
				ReqID:      reqID,
				OK:         true,
				Restarting: true,
				Version:    latestVer,
				Message:    label + " · restarting server…",
			})
		})

	case "restart_server":
		if a.cfg.OnRestartServer == nil {
			a.sendActionResult(clientID, msg.ReqID, false, "server restart is not available on this host", "", "")
			return
		}
		action := strings.ToLower(strings.TrimSpace(msg.Action))
		switch action {
		case "now":
			if err := a.cfg.OnRestartServer(true); err != nil {
				a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:       "action_result",
				ReqID:      msg.ReqID,
				OK:         true,
				Restarting: true,
				Message:    "Restarting server now (pausing & resuming ongoing work)…",
			})
		case "when_idle":
			if err := a.cfg.OnRestartServer(false); err != nil {
				a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:    "action_result",
				ReqID:   msg.ReqID,
				OK:      true,
				Message: "Server will restart once ongoing sessions finish",
			})
		default: // "" or "prompt"
			ongoing := a.busyServerItems()
			if len(ongoing) > 0 {
				a.sendToClient(clientID, ClientEnvelope{
					Type:       "action_result",
					ReqID:      msg.ReqID,
					OK:         true,
					ServerBusy: true,
					Ongoing:    ongoing,
					Message:    "Server is busy",
				})
				return
			}
			if err := a.cfg.OnRestartServer(false); err != nil {
				a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", "")
				return
			}
			a.sendToClient(clientID, ClientEnvelope{
				Type:       "action_result",
				ReqID:      msg.ReqID,
				OK:         true,
				Restarting: true,
				Message:    "Restarting host server…",
			})
		}

	case "refresh":
		a.spawn(func() {
			a.refreshDiscovered()
			a.connMu.Lock()
			sel, ok := a.clientTasks[clientID]
			a.connMu.Unlock()
			if !ok {
				return
			}
			a.sendFullState(clientID, sel)
			a.sendActionResult(clientID, msg.ReqID, true, "", sel, "Sessions refreshed")
		})
	}
}

func (a *Agent) busyServerItems() []string {
	var out []string
	if a.mgr != nil {
		out = append(out, a.mgr.ReloadBlockingSessionNames()...)
	}
	if len(out) == 0 && a.cfg.WorkReason != nil {
		if why := strings.TrimSpace(a.cfg.WorkReason()); why != "" {
			out = append(out, why)
		}
	}
	return out
}

func (a *Agent) forgetClientLocked(clientID string) {
	a.fileUploads.cancel(clientID)
	if a.voice != nil && a.voice.clientID == clientID {
		a.voice.cancel()
	}
	delete(a.clientTasks, clientID)
	delete(a.e2eClients, clientID)
	delete(a.devices, clientID)
}

func (a *Agent) isClientConnected(clientID string) bool {
	a.connMu.Lock()
	defer a.connMu.Unlock()
	_, ok := a.clientTasks[clientID]
	return ok
}

func (a *Agent) setClientTaskIfConnected(clientID, taskID string) bool {
	a.connMu.Lock()
	defer a.connMu.Unlock()
	if _, ok := a.clientTasks[clientID]; !ok {
		return false
	}
	a.clientTasks[clientID] = taskID
	return true
}

func truncateRunesSingleLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}

func (a *Agent) buildRemoteModelsList() []ProviderModelsView {
	order := []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude}
	if a.isWorkMode() {
		order = []core.Harness{core.HarnessWork}
	}
	a.connMu.Lock()
	out := make([]ProviderModelsView, 0, len(order))
	for _, h := range order {
		pm, ok := a.providerModels[h]
		if !ok || len(pm.Models) == 0 {
			pm = discover.DefaultProviderModels(h)
		}
		models := make([]discover.ModelOption, len(pm.Models))
		for i, opt := range pm.Models {
			if len(opt.Efforts) > 0 {
				opt.Efforts = append([]string(nil), opt.Efforts...)
			}
			models[i] = opt
		}
		out = append(out, ProviderModelsView{
			Harness:     h,
			EffortLabel: discover.ProfileFor(h).EffortLabel(),
			Models:      models,
			Live:        pm.Live,
		})
	}
	a.connMu.Unlock()
	return out
}

func buildRemoteUsageList(usageMap map[core.Harness]core.ProviderUsage, now time.Time) []core.ProviderUsage {
	order := []core.Harness{core.HarnessCodex, core.HarnessClaude, core.HarnessAgy}
	out := make([]core.ProviderUsage, 0, len(order))
	for _, h := range order {
		u, ok := usageMap[h]
		if !ok {
			u = core.ProviderUsage{Harness: h}
		} else {
			u.Harness = h
		}
		u.Windows = discover.MergeUsageWindows(u.Windows, nil, now)
		out = append(out, u)
	}
	return out
}

func (a *Agent) sendActionResult(clientID, reqID string, ok bool, errMsg, taskID, message string) {
	a.sendToClient(clientID, ClientEnvelope{
		Type:    "action_result",
		ReqID:   reqID,
		OK:      ok,
		Error:   errMsg,
		TaskID:  taskID,
		Message: message,
	})
}

func (a *Agent) sendToClient(clientID string, payload ClientEnvelope) bool {
	isDirectID := strings.HasPrefix(clientID, "ts:")
	a.connMu.Lock()
	dc := a.directClients[clientID]
	q := a.wsSendQ
	useE2E := a.e2eClients[clientID]
	a.connMu.Unlock()

	replaceKey := ""
	urgent := payload.Type == "action_result" || payload.Type == "hq_result" // the phone's button is waiting for it
	if payload.Type == "task_update" {
		replaceKey = "tu:" + clientID
	} else if payload.Type == "cron_update" {
		replaceKey = "cron:" + clientID
	} else if payload.Type == "preview_update" {
		replaceKey = "preview:" + clientID
	}

	if isDirectID {
		// Never leak a disconnected direct Tailscale client's payload onto the public relay.
		if dc == nil {
			return false
		}
		raw, ok := fitClientPayload(payload, maxHostSendBytes-hostEnvelopeSlack)
		if !ok {
			return false
		}
		if urgent {
			return dc.sendQ.PushUrgent(raw)
		}
		return dc.sendQ.Push(raw, replaceKey)
	}
	if q == nil || (!useE2E && (a.workspacePhone != "" || payload.Type == "transcription_result")) {
		return false
	}
	// Reserve headroom for AES-GCM + base64 expansion (~34%) when E2E is enabled.
	budget := maxHostSendBytes - hostEnvelopeSlack
	if useE2E {
		budget = (budget * 3) / 4
	}
	raw, ok := fitClientPayload(payload, budget)
	if !ok {
		return false // still too large even after trimming; skipping beats a relay disconnect loop
	}
	if useE2E && payload.Type != "pong" {
		a.mu.RLock()
		key := DeriveE2EKey(a.clientSecret)
		a.mu.RUnlock()
		iv, ct, err := EncryptE2E(key, raw)
		if err != nil {
			return false
		}
		encBytes, err := json.Marshal(ClientEnvelope{
			Type: "e2e",
			IV:   iv,
			CT:   ct,
		})
		if err != nil {
			return false
		}
		raw = encBytes
	}
	frame, err := json.Marshal(HostEnvelope{
		Type:     "relay",
		ClientID: clientID,
		Payload:  raw,
	})
	if err != nil {
		return false
	}
	if urgent {
		return q.PushUrgent(frame)
	}
	return q.Push(frame, replaceKey)
}

// Per-field caps for state sent to phones. A single huge prompt / tool output must never make
// a frame exceed what the relay accepts (that kills the host link and, because every reconnect
// resends the same state, loops forever).
const (
	// Generous: fitClientPayload is the hard bound; this just keeps one item from eating it.
	maxTimelineTextBytes = 256 << 10
	maxToolInfoBytes     = 4 << 10
	maxQueuedPromptBytes = 8 << 10
	maxInputDetailBytes  = 64 << 10
	hostEnvelopeSlack    = 4 << 10 // room for the HostEnvelope wrapping a client payload
	truncatedMarker      = "\n…(truncated)"
)

// capText shortens s to at most maxBytes (on a UTF-8 boundary) plus a truncation marker.
func capText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + truncatedMarker
}

// fitClientPayload marshals payload, dropping the oldest timeline items (replaced by a note)
// and then the session/parked lists until it fits in budget bytes. It never mutates payload.
func fitClientPayload(payload ClientEnvelope, budget int) ([]byte, bool) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	if len(raw) <= budget {
		return raw, true
	}
	if payload.Type == "hq_result" && payload.Action == "history" {
		// Ledger text is user-sized. Keep the highest ranked groups and the
		// earlier session summaries if the complete result exceeds the frame cap.
		payload.Message = "Showing a partial history. Search to narrow the results."
		for len(raw) > budget && len(payload.HQHits) > 0 {
			if len(payload.HQHits) == 1 && len(payload.HQHits[0].Entries) > 0 {
				hit := payload.HQHits[0]
				hit.Entries = hit.Entries[:len(hit.Entries)/2]
				payload.HQHits = []core.HQSearchHit{hit}
			} else {
				payload.HQHits = payload.HQHits[:len(payload.HQHits)/2]
			}
			if raw, err = json.Marshal(payload); err != nil {
				return nil, false
			}
		}
		return raw, len(raw) <= budget
	}
	// Never truncate editable prompts or let a large job list prevent chat sync.
	if len(payload.CronJobs) > 0 {
		payload.CronJobs = nil
		payload.Error = "Scheduled jobs exceed the remote frame limit"
		payload.OK = false
		if raw, err = json.Marshal(payload); err != nil || len(raw) <= budget {
			return raw, err == nil
		}
	}
	// Shed the least important parts first: the parked list (the phone shows it empty until a
	// frame fits again; contents are never cut, since the phone's editor would save the cut
	// text back), then the session list (the phone keeps its previous one), and only then
	// the oldest timeline items of the conversation being looked at.
	if payload.Parked != nil {
		payload.Parked = nil
		if raw, err = json.Marshal(payload); err != nil {
			return nil, false
		}
	}
	if len(raw) > budget && payload.Sessions != nil {
		payload.Sessions = nil
		if raw, err = json.Marshal(payload); err != nil {
			return nil, false
		}
	}
	if len(raw) > budget && payload.Task != nil && len(payload.Task.Timeline) > 0 {
		orig := payload.Task.Timeline
		tv := *payload.Task
		payload.Task = &tv
		for omitted := 0; len(raw) > budget && omitted < len(orig); {
			omitted += max(1, (len(orig)-omitted)/2)
			omitted = min(omitted, len(orig))
			kept := orig[omitted:]
			note := TimelineItemView{
				Kind: "system",
				Text: fmt.Sprintf("… %d earlier timeline item(s) omitted — too large to sync to the phone", omitted),
			}
			if len(kept) > 0 {
				note.Timestamp = kept[0].Timestamp
			}
			tv.Timeline = append([]TimelineItemView{note}, kept...)
			if raw, err = json.Marshal(payload); err != nil {
				return nil, false
			}
		}
	}
	return raw, len(raw) <= budget
}

func (a *Agent) refreshDiscovered() {
	if a.isWorkMode() {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
	defer cancel()
	res := a.mgr.Discover(ctx, discover.Options{LimitPerProv: 25})
	a.connMu.Lock()
	a.discovered = res.Sessions
	a.discoveredAt = time.Now()
	a.connMu.Unlock()
}

func (a *Agent) buildSessionList() ([]SessionSummary, []string) {
	snaps := a.mgr.SortedSnapshots()
	return a.sessionList(snaps, manager.SubagentParents(snaps))
}

func (a *Agent) sessionList(snaps []manager.TaskSnapshot, parents map[string]manager.SubagentParent) ([]SessionSummary, []string) {
	roots := make(map[string]string)
	for _, s := range snaps {
		id := s.Task.ID
		if root := hq.ThreadRoot(id, snaps, parents); !s.Task.Archived && root != id {
			roots[id], roots[root] = root, root
		}
	}
	linkedNative := a.mgr.AllLinkedNativeKeys()
	seenNative := make(map[string]struct{}, len(snaps)+len(linkedNative))
	for k := range linkedNative {
		seenNative[k] = struct{}{}
	}
	folderSet := make(map[string]struct{})
	out := make([]SessionSummary, 0, len(snaps)+16)

	for _, s := range snaps {
		if s.NativeID != "" {
			seenNative[string(s.Task.ActiveHarness)+":"+s.NativeID] = struct{}{}
		}
		projRoot := a.projectRootForFolder(s.Task.Cwd)
		if projRoot != "" && projRoot != manager.CatalogTabRemoteForks {
			folderSet[projRoot] = struct{}{}
		}
		var runSince *time.Time
		if !s.RunningSince.IsZero() {
			t := s.RunningSince
			runSince = &t
		}
		upd := s.Task.UpdatedAt
		if s.LastMessageAt.After(upd) {
			upd = s.LastMessageAt
		}
		lastMsg, lastRole := snapshotPreview(s)
		running := s.Task.State == core.StateRunning || s.RunningSubagents > 0 || len(s.BgTasks) > 0 || s.Supervision.Busy()
		var supervisedBy core.Harness
		if s.Supervision.On() {
			supervisedBy = s.Supervision.Harness
		}
		sKey := remoteSessionKey(s.Task.ActiveHarness, s.NativeID, s.Task.ID)
		needsInput, unread := a.classifyAttention(sKey, s.Task.State, running, s.NeedsReply, s.PendingInput != nil, upd)
		root := roots[s.Task.ID]
		var at *time.Time
		if root != "" {
			stamp := s.LastMessageAt
			at = &stamp
		}
		out = append(out, SessionSummary{
			HQRoot:        root,
			HQMessageAt:   at,
			HQClearable:   root != "" && hq.CanClear(s),
			ID:            s.Task.ID,
			Kind:          "task",
			TaskID:        s.Task.ID,
			NativeID:      s.NativeID,
			Name:          s.Task.Name,
			Cwd:           s.Task.Cwd,
			ProjectRoot:   projRoot,
			Folder:        taskFolderLabel(s.Task.Cwd, s.Task.ForkedFrom),
			Harness:       s.Task.ActiveHarness,
			State:         s.Task.State,
			Working:       running,
			AttentionNote: s.Task.AttentionNote,
			LastActivity:  s.LastActivity,
			Summary:       s.Summary,
			LastMessage:   lastMsg,
			LastRole:      lastRole,
			NeedsInput:    needsInput,
			Unread:        unread,
			Live:          s.Live,
			UpdatedAt:     upd,
			RunningSince:  runSince,
			Model:         s.Task.Model,
			Effort:        s.Task.Effort,
			ForkedFrom:    s.Task.ForkedFrom,
			SupervisedBy:  supervisedBy,
		})
	}

	var disc []discover.Session
	if !a.isWorkMode() {
		a.connMu.Lock()
		disc = append([]discover.Session(nil), a.discovered...)
		a.connMu.Unlock()
	}

	for _, d := range disc {
		if d.SessionID == "" {
			continue
		}
		key := string(d.Harness) + ":" + d.SessionID
		if _, dup := seenNative[key]; dup {
			continue
		}
		if a.mgr.IsKilledNative(d.Harness, d.SessionID, d.UpdatedAt) {
			continue
		}
		projRoot := projectRootForRemoteFolder(d.Cwd)
		if projRoot != "" && projRoot != manager.CatalogTabRemoteForks {
			folderSet[projRoot] = struct{}{}
		}
		name := strings.TrimSpace(d.Title)
		if name == "" {
			name = shortFolder(d.Cwd)
		}
		lastMsg, lastRole := discoveredPreview(d)
		st := core.StateIdle
		switch d.Status {
		case "running":
			st = core.StateRunning
		case "needs_input":
			st = core.StateNeedsInput
		}
		running := st == core.StateRunning || d.RunningSubagents > 0
		needsInput, unread := a.classifyAttention(key, st, running, d.NeedsReply, false, d.UpdatedAt)
		out = append(out, SessionSummary{
			ID:          "disc:" + key,
			Kind:        "discovered",
			NativeID:    d.SessionID,
			Name:        name,
			Cwd:         d.Cwd,
			ProjectRoot: projRoot,
			Folder:      shortFolder(d.Cwd),
			Harness:     d.Harness,
			State:       st,
			Working:     running,
			Summary:     d.Summary,
			LastMessage: lastMsg,
			LastRole:    lastRole,
			NeedsInput:  needsInput,
			Unread:      unread,
			UpdatedAt:   d.UpdatedAt,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		pi := out[i].State.Priority()
		pj := out[j].State.Priority()
		if out[i].NeedsInput && pi > core.StateNeedsInput.Priority() {
			pi = core.StateNeedsInput.Priority()
		}
		if out[j].NeedsInput && pj > core.StateNeedsInput.Priority() {
			pj = core.StateNeedsInput.Priority()
		}
		if pi != pj {
			return pi < pj
		}
		if out[i].Unread != out[j].Unread {
			return out[i].Unread
		}
		// Prefer managed tasks over unimported discovered entries at equal priority when timestamps match.
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].Kind == "task" && out[j].Kind != "task"
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})

	if a.cfg.WorkListProjects != nil {
		for _, p := range a.cfg.WorkListProjects() {
			if p = filepath.Clean(strings.TrimSpace(p)); p != "" {
				folderSet[p] = struct{}{}
			}
		}
	}
	if a.cfg.DefaultCwd != "" {
		folderSet[a.cfg.DefaultCwd] = struct{}{}
	}
	if !a.isWorkMode() {
		for _, pf := range a.orderedPinnedFolders() {
			folderSet[pf] = struct{}{}
		}
	}
	folders := make([]string, 0, len(folderSet))
	for f := range folderSet {
		folders = append(folders, f)
	}
	sort.Strings(folders)
	return out, folders
}

// projectRootForRemoteFolder mirrors desktop's projectRootForTab so ephemeral git worktrees
// (including outside ~/.dxh/worktrees/<repo>-<root8>/<name>), isolated mirrors, and Codex
// scratch folders roll up cleanly into their logical project root on the phone PWA too.
func projectRootForRemoteFolder(cwd string) string {
	return manager.ResolveProjectRootForCwd(cwd)
}

func (a *Agent) workModeView() *WorkModeView {
	if a.cfg.WorkMode == nil {
		return nil
	}
	wm := a.cfg.WorkMode()
	if wm == nil || !wm.Enabled {
		return nil
	}
	return wm
}

func (a *Agent) isWorkMode() bool {
	return a.workModeView() != nil
}

// projectRootForFolder isolates each server-managed project directory in Work Mode so an
// enclosing git repo (if any) never merges separate projects together.
func (a *Agent) projectRootForFolder(cwd string) string {
	if root := strings.TrimSpace(a.cfg.WorkProjectsRoot); root != "" && strings.TrimSpace(cwd) != "" {
		cleanRoot := filepath.Clean(root)
		cleanCwd := filepath.Clean(cwd)
		if rel, err := filepath.Rel(cleanRoot, cleanCwd); err == nil && rel != "" && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			first := rel
			if idx := strings.IndexRune(first, filepath.Separator); idx >= 0 {
				first = first[:idx]
			}
			return filepath.Join(cleanRoot, first)
		}
	}
	return projectRootForRemoteFolder(cwd)
}

// BroadcastFullState sends a fresh state_sync snapshot to every connected client on this Agent.
func (a *Agent) BroadcastFullState() {
	a.connMu.Lock()
	if a.stopping {
		a.connMu.Unlock()
		return
	}
	targets := make(map[string]string, len(a.clientTasks))
	for cid, sel := range a.clientTasks {
		targets[cid] = sel
	}
	a.connMu.Unlock()
	for cid, sel := range targets {
		a.sendFullState(cid, sel)
	}
}

// isAllowedWorkWSAction enforces a strict server-side allowlist in DXH Work mode so
// coding-only endpoints (diff, usage, hq topic_auto, sub, preview, host update/restart)
// are unreachable even via crafted WebSocket frames.
func isAllowedWorkWSAction(action string) bool {
	switch action {
	case "device_offer", "transcribe", "cancel_transcription",
		"cron_list", "cron_runs", "cron_create", "cron_update", "cron_set_enabled", "cron_run_now", "cron_delete", "cron_draft",
		"hq", "select_task", "send_prompt", "respond_input", "cancel_turn", "send_queued_now", "cancel_queued",
		"save_note", "save_draft", "update_note", "quick_park", "load_parked", "delete_parked",
		"create_project", "work_connect_integration", "work_oauth_complete", "work_disconnect_integration",
		"work_get_memory", "work_save_memory",
		"work_list_todos", "work_create_todo", "work_update_todo", "work_scan_todos", "work_do_todo",
		"work_admin_save_integration", "work_admin_detect_skill", "work_admin_discover_mcp", "work_admin_delete_integration",
		"create_task", "set_permission", "set_model", "rename_task", "kill_task",
		"mark_seen", "dismiss_question", "mark_unread", "toggle_folder_archive", "toggle_folder_pin",
		"get_models", "upload_file", "read_file", "download_file", "list_files", "refresh":
		return true
	default:
		return false
	}
}

// resolveWorkProjectCwd ensures every Work Mode task, file request, upload, pin, and cron job
// stays strictly inside a real, non-symlink project directory within WorkProjectsRoot.
func (a *Agent) resolveWorkProjectCwd(raw string, createDir bool) (string, bool, error) {
	root := filepath.Clean(a.cfg.WorkProjectsRoot)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = a.cfg.DefaultCwd
	}
	if raw == "" && a.cfg.WorkListProjects != nil {
		if list := a.cfg.WorkListProjects(); len(list) > 0 {
			raw = list[0]
		}
	}
	if raw == "" {
		return "", false, errors.New("no project folder available")
	}
	if !filepath.IsAbs(raw) {
		if createDir && a.cfg.WorkCreateProject != nil {
			dir, err := a.cfg.WorkCreateProject(raw)
			return dir, err == nil, err
		}
		raw = filepath.Join(root, raw)
	}
	valid, err := work.ValidateExistingProjectDir(root, raw)
	if err == nil {
		return valid, false, nil
	}
	if createDir && a.cfg.WorkCreateProject != nil {
		clean := filepath.Clean(raw)
		rel, rErr := filepath.Rel(root, clean)
		if rErr != nil || !filepath.IsLocal(rel) || strings.ContainsRune(rel, filepath.Separator) {
			if realRoot, eErr := filepath.EvalSymlinks(root); eErr == nil {
				rel, rErr = filepath.Rel(realRoot, clean)
			}
		}
		if rErr == nil && rel != "" && rel != "." && filepath.IsLocal(rel) && !strings.ContainsRune(rel, filepath.Separator) {
			dir, mkErr := a.cfg.WorkCreateProject(rel)
			return dir, mkErr == nil, mkErr
		}
	}
	return "", false, err
}

func (a *Agent) orderedArchivedFolders() []string {
	archived := a.mgr.ArchivedFolders()
	paths := make([]string, 0, len(archived))
	for cwd := range archived {
		paths = append(paths, filepath.Clean(cwd))
	}
	sort.Strings(paths)
	return paths
}

// orderedPinnedFolders returns active (non-archived) pinned folder paths in the same
// stable pin-time order used by desktop Catalog folder tabs.
func (a *Agent) orderedPinnedFolders() []string {
	pinned := a.mgr.PinnedFolders()
	if len(pinned) == 0 {
		return nil
	}
	archived := a.mgr.ArchivedFolders()
	type entry struct {
		cwd string
		at  time.Time
	}
	list := make([]entry, 0, len(pinned))
	for raw, at := range pinned {
		cwd := strings.TrimSpace(raw)
		if cwd == "" {
			continue
		}
		cwd = filepath.Clean(cwd)
		if _, isArch := archived[cwd]; isArch {
			continue
		}
		if _, isArch := archived[raw]; isArch {
			continue
		}
		list = append(list, entry{cwd: cwd, at: at})
	}
	if len(list) == 0 {
		return nil
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].at.Equal(list[j].at) {
			return list[i].at.Before(list[j].at)
		}
		return list[i].cwd < list[j].cwd
	})
	out := make([]string, 0, len(list))
	seen := make(map[string]struct{}, len(list))
	for _, e := range list {
		if _, dup := seen[e.cwd]; dup {
			continue
		}
		seen[e.cwd] = struct{}{}
		out = append(out, e.cwd)
	}
	return out
}

func snapshotPreview(s manager.TaskSnapshot) (msg, role string) {
	if s.PendingInput != nil {
		title := strings.TrimSpace(s.PendingInput.Title)
		details := strings.TrimSpace(s.PendingInput.Details)
		combined := title
		if details != "" && details != title {
			if combined != "" {
				combined += " · " + details
			} else {
				combined = details
			}
		}
		if p := cleanPreviewText(combined, 160); p != "" {
			return p, "input"
		}
	}
	for i := len(s.Timeline) - 1; i >= 0; i-- {
		it := s.Timeline[i]
		switch it.Kind {
		case "assistant":
			if p := cleanPreviewText(it.Text, 160); p != "" {
				return p, "assistant"
			}
		case "user":
			if from, body, ok := core.ParseAgentMessage(it.Text); ok {
				if h, _, ok := core.ParseSupervisorLabel(from); ok {
					return cleanPreviewText(string(h)+": "+body, 160), "supervisor"
				}
			}
			if p := cleanPreviewText(discover.CleanUserPrompt(it.Text), 160); p != "" {
				return p, "user"
			}
		case "error":
			if p := cleanPreviewText(it.Text, 160); p != "" {
				return p, "assistant"
			}
		}
	}
	if p := cleanPreviewText(s.LastAssistant, 160); p != "" {
		return p, "assistant"
	}
	if p := cleanPreviewText(s.Summary, 160); p != "" {
		return p, "assistant"
	}
	if p := cleanPreviewText(discover.CleanUserPrompt(s.LastUser), 160); p != "" {
		return p, "user"
	}
	if p := cleanPreviewText(s.Task.AttentionNote, 160); p != "" {
		return p, "input"
	}
	return "", ""
}

func discoveredPreview(d discover.Session) (msg, role string) {
	if p := cleanPreviewText(d.Summary, 160); p != "" {
		return p, "assistant"
	}
	if p := cleanPreviewText(discover.CleanUserPrompt(d.PromptPreview), 160); p != "" {
		return p, "user"
	}
	return "", ""
}

func cleanPreviewText(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip fenced code block markers and markdown links [text](url) -> text.
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "```") {
			continue
		}
		t = strings.TrimLeft(t, "#>-*• ")
		t = strings.ReplaceAll(t, "**", "")
		t = strings.ReplaceAll(t, "__", "")
		t = strings.ReplaceAll(t, "`", "")
		t = stripMarkdownLinks(t)
		t = strings.TrimSpace(t)
		if t != "" {
			cleaned = append(cleaned, t)
		}
		if len(cleaned) >= 4 {
			break
		}
	}
	out := strings.Join(strings.Fields(strings.Join(cleaned, " ")), " ")
	if out == "" {
		return ""
	}
	runes := []rune(out)
	if maxRunes > 1 && len(runes) > maxRunes {
		return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
	}
	return out
}

func stripMarkdownLinks(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '[' {
			closeBr := strings.IndexByte(s[i+1:], ']')
			if closeBr >= 0 {
				mid := i + 1 + closeBr
				if mid+1 < len(s) && s[mid+1] == '(' {
					closePar := strings.IndexByte(s[mid+2:], ')')
					if closePar >= 0 {
						b.WriteString(s[i+1 : mid])
						i = mid + 2 + closePar + 1
						continue
					}
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func snapshotToTaskView(s manager.TaskSnapshot) TaskView {
	items := make([]TimelineItemView, 0, len(s.Timeline))
	for _, it := range s.Timeline {
		kind := it.Kind
		txt := it.Text
		var attViews []AttachmentView
		if kind == "user" {
			txt = discover.CleanUserPrompt(txt)
			for _, att := range it.Attachments {
				if _, parsedName, ok := core.ParseArtifactLink(att.Ref); ok {
					name := strings.TrimSpace(att.Name)
					if name == "" {
						name = parsedName
					}
					attViews = append(attViews, AttachmentView{
						Ref:      att.Ref,
						Name:     name,
						MimeType: att.MimeType,
						Size:     att.Size,
					})
					if len(attViews) >= 8 {
						break
					}
				}
			}
			if txt == "" && len(attViews) == 0 {
				continue
			}
		} else if kind == "side" && it.Side != nil {
			kind = "system"
			status := it.Side.Status
			switch status {
			case "running":
				status = "running…"
			case "done":
				status = "✓ done"
			case "error":
				status = "✗ error"
			case "cancelled":
				status = "○ cancelled"
			}
			label := fmt.Sprintf("⑂ Side (%s · %s)", it.Side.Harness, status)
			if p := core.OneLine(it.Side.Prompt, 120); p != "" {
				label += " — " + p
			}
			if r := core.OneLine(it.Side.Result, 220); r != "" && it.Side.Status != "running" {
				label += " → " + r
			}
			txt = label
		}
		var tv *ToolView
		if it.Tool != nil {
			tv = &ToolView{
				ID:     it.Tool.ID,
				Name:   capText(it.Tool.Name, maxToolInfoBytes),
				Info:   capText(it.Tool.Info, maxToolInfoBytes),
				Status: it.Tool.Status,
			}
		}
		items = append(items, TimelineItemView{
			Kind:        kind,
			Harness:     it.Harness,
			Text:        capText(txt, maxTimelineTextBytes),
			Attachments: attViews,
			Tool:        tv,
			Timestamp:   it.Timestamp,
		})
	}
	var runSince *time.Time
	if !s.RunningSince.IsZero() {
		t := s.RunningSince
		runSince = &t
	}
	upd := s.Task.UpdatedAt
	if s.LastMessageAt.After(upd) {
		upd = s.LastMessageAt
	}
	var queued []string
	if len(s.QueuedPrompts) > 0 {
		queued = make([]string, len(s.QueuedPrompts))
		for i, q := range s.QueuedPrompts {
			queued[i] = capText(q, maxQueuedPromptBytes)
		}
	}
	var subagents []SubagentView
	for _, sub := range s.Subagents {
		subagents = append(subagents, SubagentView{SubagentInfo: sub, Origin: "native"})
	}
	return TaskView{
		ID:               s.Task.ID,
		Name:             s.Task.Name,
		Cwd:              s.Task.Cwd,
		ProjectRoot:      projectRootForRemoteFolder(s.Task.Cwd),
		Folder:           taskFolderLabel(s.Task.Cwd, s.Task.ForkedFrom),
		Harness:          s.Task.ActiveHarness,
		State:            s.Task.State,
		PermissionMode:   s.Task.PermissionMode,
		Model:            s.Task.Model,
		Effort:           s.Task.Effort,
		AttentionNote:    s.Task.AttentionNote,
		LastActivity:     s.LastActivity,
		LatestThought:    capText(s.LatestThought, maxTimelineTextBytes),
		Live:             s.Live,
		RunningSince:     runSince,
		UpdatedAt:        upd,
		PendingInput:     capInputRequest(s.PendingInput),
		NeedsReply:       s.NeedsReply,
		ForkedFrom:       s.Task.ForkedFrom,
		Steps:            s.Steps,
		Subagents:        subagents,
		BgTasks:          s.BgTasks,
		QueuedPrompts:    queued,
		ContextTokens:    s.ContextTokens,
		ContextWindow:    s.ContextWindow,
		ContextEstimated: s.ContextEstimated,
		Supervision:      s.Supervision,
		Supervises:       s.Supervises,
		Timeline:         items,
	}
}

// capInputRequest returns req with an oversized Details shortened (a copy; the original is shared).
// Without this a huge permission diff could make the task view unsendable and the phone would
// never see the approval prompt.
func capInputRequest(req *core.InputRequest) *core.InputRequest {
	if req == nil || len(req.Details) <= maxInputDetailBytes {
		return req
	}
	cp := *req
	cp.Details = capText(req.Details, maxInputDetailBytes)
	return &cp
}

func (a *Agent) buildParkedList() []ParkedItemView {
	items := a.mgr.ListParked()
	if len(items) == 0 {
		return nil
	}
	out := make([]ParkedItemView, 0, len(items))
	for _, p := range items {
		kind := p.Kind
		if kind != "note" {
			kind = "park"
		}
		out = append(out, ParkedItemView{
			ID:            p.ID,
			Kind:          kind,
			Title:         p.Title,
			Note:          p.Note, // editable on the phone: never send a clipped copy that could be saved back
			Cwd:           p.Cwd,
			ProjectRoot:   projectRootForRemoteFolder(p.Cwd),
			Folder:        shortFolder(p.Cwd),
			Branch:        p.Branch,
			SourceHarness: p.SourceHarness,
			SourceTitle:   p.SourceTitle,
			Content:       p.Content,
			UpdatedAt:     p.UpdatedAt,
		})
	}
	return out
}

func taskFolderLabel(cwd string, forkedFrom *core.ForkedFrom) string {
	if forkedFrom != nil {
		if forkedFrom.IsRemote() {
			repo := strings.TrimSpace(forkedFrom.SourceRepo)
			if repo == "" {
				repo = shortFolder(forkedFrom.SourceCwd)
			}
			if repo != "" {
				return "⑂ " + forkedFrom.SourcePeer + ":" + repo
			}
			return "⑂ " + forkedFrom.SourcePeer
		}
		if repo := strings.TrimSpace(forkedFrom.SourceRepo); repo != "" {
			return repo
		}
	}
	return shortFolder(cwd)
}

func shortFolder(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	return filepath.Base(cwd)
}

// ProbeResult summarizes a live connectivity + auth check against a `dxh relay`.
type ProbeResult struct {
	ServerURL    string
	Version      string
	Latency      time.Duration
	AuthRequired bool
}

// InsecureRelayEnv, when set to 1/true, allows plain-HTTP relays on non-loopback hosts globally.
const InsecureRelayEnv = "DXH_REMOTE_ALLOW_INSECURE"

func insecureRelayEnvSet() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(InsecureRelayEnv))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func isLoopbackHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isTailscaleHost reports a Tailscale address (100.64.0.0/10) or MagicDNS name (*.ts.net):
// the tailnet's WireGuard tunnel already encrypts plain HTTP to it.
func isTailscaleHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if strings.HasSuffix(host, ".ts.net") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && core.IsTailscaleIP(ip)
}

// CheckGatewayURL requires a bare HTTP(S) origin. Unlike the personal relay,
// gateway credentials never use the tailnet or environment HTTP exceptions.
func CheckGatewayURL(raw string, allowInsecure bool) error {
	u, err := url.Parse(raw)
	if err == nil && u.Hostname() != "" && safeHostPattern.MatchString(u.Host) && u.User == nil && (u.Path == "" || u.Path == "/") && !strings.ContainsAny(raw, "?#") &&
		(u.Scheme == "https" || u.Scheme == "http" && (allowInsecure || isLoopbackHost(u.Hostname()))) {
		return nil
	}
	return errors.New("gateway requires an HTTPS origin or loopback HTTP (use --allow-insecure to permit plain HTTP)")
}

func noGatewayRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func probeGateway(ctx context.Context, serverURL, hostToken string) (ProbeResult, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(serverURL, "/")+"/api/host/check", nil)
	if err != nil {
		return ProbeResult{}, err
	}
	req.Header.Set("Authorization", "Bearer "+hostToken)
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: noGatewayRedirect}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return ProbeResult{}, err
	}
	defer res.Body.Close()
	var result struct {
		Gateway bool
		Version string
	}
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&result) != nil || !result.Gateway {
		return ProbeResult{}, errors.New("server did not confirm gateway access")
	}
	return ProbeResult{ServerURL: serverURL, Version: result.Version, AuthRequired: true, Latency: time.Since(start)}, nil
}

// CheckRelayURL rejects relay URLs that would carry the host code and the phone's link secret
// in cleartext to another machine: http:// or ws:// on a host that is neither loopback nor on
// the tailnet is refused unless allowInsecure (the `/remote-server … insecure` keyword) or DXH_REMOTE_ALLOW_INSECURE=1.
func CheckRelayURL(serverURL string, allowInsecure bool) error {
	base := normalizeServerURL(serverURL)
	if base == "" {
		return errors.New("server URL is empty")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid server URL %q", serverURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		return nil
	case "http", "ws":
	default:
		return fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	if allowInsecure || isLoopbackHost(u.Hostname()) || isTailscaleHost(u.Hostname()) || insecureRelayEnvSet() {
		return nil
	}
	return fmt.Errorf("refusing plain %s:// relay %s — the host code and phone link secret would cross the network unencrypted; use https://, or add `insecure` (/remote <url> [code] insecure) to accept the risk", strings.ToLower(u.Scheme), u.Host)
}

// relayRedirectGuard refuses redirects that would downgrade the relay connection to cleartext
// on another host (and carry the host code there). Used for both HTTP probes and WS dials.
func relayRedirectGuard(allowInsecure bool) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return CheckRelayURL(req.URL.String(), allowInsecure)
	}
}

// ProbeServer verifies that serverURL is reachable, running a `dxh relay`,
// and accepts hostToken (when host authentication is enabled on the server).
// Plain-HTTP relays on non-loopback hosts are refused unless allowInsecure (see CheckRelayURL).
func ProbeServer(ctx context.Context, serverURL, hostToken string, allowInsecure bool) (ProbeResult, error) {
	hostToken, phone, err := splitWorkspaceKey(hostToken, serverURL)
	if err != nil {
		return ProbeResult{}, err
	}
	base := normalizeServerURL(serverURL)
	if strings.HasPrefix(hostToken, "dxgh_") {
		if err := CheckGatewayURL(base, allowInsecure); err != nil {
			return ProbeResult{}, err
		}
		return probeGateway(ctx, base, hostToken)
	}
	if base == "" {
		return ProbeResult{}, errors.New("server URL is empty")
	}
	if err := CheckRelayURL(base, allowInsecure); err != nil {
		return ProbeResult{}, err
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		return ProbeResult{}, fmt.Errorf("invalid server URL %q", serverURL)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "ws":
		parsed.Scheme = "http"
	case "wss":
		parsed.Scheme = "https"
	case "http", "https":
	default:
		return ProbeResult{}, fmt.Errorf("unsupported URL scheme %q", parsed.Scheme)
	}
	base = strings.TrimRight(parsed.String(), "/")

	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: relayRedirectGuard(allowInsecure)}
	doCheck := func(path string) (*http.Response, time.Duration, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return nil, 0, err
		}
		if tok := strings.TrimSpace(hostToken); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		start := time.Now()
		resp, err := client.Do(req)
		return resp, time.Since(start), err
	}

	resp, lat, err := doCheck("/api/host/check")
	if err != nil {
		return ProbeResult{}, fmt.Errorf("cannot reach %s: %w", base, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		// An older relay without /api/host/check — fall back to /healthz.
		resp, lat, err = doCheck("/healthz")
		if err != nil {
			return ProbeResult{}, fmt.Errorf("cannot reach %s: %w", base, err)
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return ProbeResult{}, errors.New("host code rejected (401 unauthorized) — check your code")
	}
	if resp.StatusCode != http.StatusOK {
		return ProbeResult{}, fmt.Errorf("unexpected HTTP %d from %s (is `dxh relay` running there?)", resp.StatusCode, base)
	}

	var payload struct {
		Status       string `json:"status"`
		Version      string `json:"version"`
		AuthRequired bool   `json:"auth_required"`
		Workspace    bool   `json:"workspace"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || payload.Status != "ok" {
		return ProbeResult{}, fmt.Errorf("%s did not return a valid dxh relay response", base)
	}

	if phone != "" && !payload.Workspace {
		return ProbeResult{}, errors.New("relay did not accept the workspace key")
	}
	// Verify WebSocket upgrade on /ws/host also succeeds (catches reverse proxies missing Upgrade headers).
	wsURL, err := buildHostWSURL(base)
	if err != nil {
		return ProbeResult{}, err
	}
	dialOpts := &websocket.DialOptions{HTTPClient: &http.Client{CheckRedirect: relayRedirectGuard(allowInsecure)}}
	if tok := strings.TrimSpace(hostToken); tok != "" {
		dialOpts.HTTPHeader = http.Header{"Authorization": []string{"Bearer " + tok}}
	}
	wsConn, wsResp, wsErr := websocket.Dial(ctx, wsURL, dialOpts)
	if wsErr != nil {
		if wsResp != nil && wsResp.StatusCode == http.StatusUnauthorized {
			return ProbeResult{}, errors.New("host code rejected (401 unauthorized) — check your code")
		}
		return ProbeResult{}, fmt.Errorf("HTTP ok, but WebSocket upgrade failed on /ws/host (%v)", wsErr)
	}
	_ = wsConn.Close(websocket.StatusNormalClosure, "probe")

	return ProbeResult{
		ServerURL:    base,
		Version:      strings.TrimSpace(payload.Version),
		Latency:      lat,
		AuthRequired: payload.AuthRequired,
	}, nil
}

// NormalizeServerURL ensures raw has an http(s) scheme and no trailing slash.
func NormalizeServerURL(raw string) string {
	return normalizeServerURL(raw)
}

func normalizeServerURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		host := strings.SplitN(raw, "/", 2)[0]
		h := host
		if hh, _, err := net.SplitHostPort(host); err == nil {
			h = hh
		}
		if h == "localhost" || h == "127.0.0.1" || net.ParseIP(h) != nil {
			raw = "http://" + raw
		} else {
			raw = "https://" + raw
		}
	}
	return strings.TrimRight(raw, "/")
}

// relayHTTPBase is the relay's URL for plain HTTP requests: a ws:// or wss:// server URL
// becomes http:// or https://.
func relayHTTPBase(serverURL string) string {
	base := normalizeServerURL(serverURL)
	u, err := url.Parse(base)
	if err != nil || base == "" {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	}
	return strings.TrimRight(u.String(), "/")
}

func buildHostWSURL(serverURL string) (string, error) {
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
	u.Path = strings.TrimRight(u.Path, "/") + "/ws/host"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// reachKind classifies the address local mode serves phones on.
type reachKind int

const (
	reachLoopback  reachKind = iota // only this machine (no phone can reach it)
	reachTailscale                  // Tailscale 100.64.0.0/10: WireGuard-encrypted to the phone
	reachLAN                        // plain RFC1918 LAN: cleartext to anyone on the network
)

// reachableAddrFn is overridable in tests.
var reachableAddrFn = detectReachableAddr

// localPlainLANWarning is shown whenever local mode serves the link over unencrypted LAN HTTP.
func localPlainLANWarning(what string) string {
	return "Local mode is serving plain HTTP on " + what + " — anyone on this network can sniff the link secret and run code on this machine. Prefer Tailscale, or a TLS relay via /remote https://…"
}

// listenLocalRelay opens the local-mode listener. With no explicit addr it listens on every
// interface (reusing savedPort when it's free) and links to the detected reachable address.
// It returns the listeners, the host to put in share links, the host the agent itself should
// dial, and a security warning (empty when the transport is loopback/Tailscale only).
func listenLocalRelay(addr string, savedPort int) (lns []net.Listener, pubHost, selfHost, warning string, err error) {
	if addr != "" {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, "", "", "", err
		}
		bound := ln.Addr().(*net.TCPAddr).IP
		switch {
		case bound.IsUnspecified():
			ip, _ := reachableAddrFn()
			return []net.Listener{ln}, ip, "127.0.0.1", localPlainLANWarning("all interfaces (" + ln.Addr().String() + ")"), nil
		case bound.IsLoopback():
			return []net.Listener{ln}, bound.String(), bound.String(), "", nil
		default:
			if !core.IsTailscaleIP(bound) {
				warning = localPlainLANWarning(bound.String())
			}
			return []net.Listener{ln}, bound.String(), bound.String(), warning, nil
		}
	}

	// Listen on every interface, as before: a phone link must keep working when the network
	// changes under it (Wi-Fi or Tailscale coming up after dxh started, the link paired on
	// Tailscale while this start detected the LAN, …). Binding only the address detected at
	// startup broke those saved links. The link itself carries the detected address, and the
	// panel warns when that is a plain LAN address.
	ip, kind := reachableAddrFn()
	var ln net.Listener
	if savedPort > 0 {
		// Reuse the last port so the phone's saved local link still points here.
		ln, err = net.Listen("tcp", ":"+strconv.Itoa(savedPort))
	}
	if ln == nil {
		ln, err = net.Listen("tcp", ":0")
	}
	if err != nil {
		return nil, "", "", "", err
	}
	if kind == reachLAN {
		warning = localPlainLANWarning("LAN address " + ip)
	}
	return []net.Listener{ln}, ip, "127.0.0.1", warning, nil
}

// detectReachableAddr picks the best non-loopback IPv4 address for LAN/Tailscale phone access
// (preferring Tailscale CGNAT 100.64.0.0/10, then standard RFC1918 LAN addresses, then 127.0.0.1).
func detectReachableAddr() (string, reachKind) {
	var tailscaleIP, lanIP string
	for _, ip4 := range core.LocalIPv4s() {
		if ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
			continue
		}
		if core.IsTailscaleIP(ip4) && tailscaleIP == "" {
			tailscaleIP = ip4.String()
		} else if ip4.IsPrivate() && lanIP == "" {
			lanIP = ip4.String()
		}
	}
	if tailscaleIP != "" {
		return tailscaleIP, reachTailscale
	}
	if lanIP != "" {
		return lanIP, reachLAN
	}
	return "127.0.0.1", reachLoopback
}

const (
	maxUploadedImages     = 6
	maxUploadedImageBytes = 1500 * 1024 // ~1.5 MiB decoded total per message (fits comfortably inside MaxClientFrameBytes)
)

// saveUploadedImages decodes the phone's base64 images and saves them (uploads.Save).
func saveUploadedImages(ups []ImageUpload) ([]core.Attachment, error) {
	if len(ups) == 0 {
		return nil, nil
	}
	if len(ups) > maxUploadedImages {
		return nil, fmt.Errorf("too many images (max %d per message)", maxUploadedImages)
	}
	imgs := make([]uploads.Image, 0, len(ups))
	for i, up := range ups {
		rawB64 := strings.TrimSpace(up.Data)
		// Strip optional data URL prefix ("data:image/jpeg;base64,...").
		if idx := strings.Index(rawB64, ","); strings.HasPrefix(rawB64, "data:") && idx > 0 {
			rawB64 = rawB64[idx+1:]
		}
		data, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return nil, fmt.Errorf("invalid image #%d encoding", i+1)
		}
		imgs = append(imgs, uploads.Image{Name: up.Name, Data: data})
	}
	return uploads.Save(imgs, maxUploadedImages, maxUploadedImageBytes)
}

// Called under a.mu. A bare open-relay connection never enables peer actions.
func (a *Agent) peerAuthorizedLocked() bool {
	return !a.cfg.GatewayMode && (a.cfg.HostToken != "" || a.deviceJoined)
}
