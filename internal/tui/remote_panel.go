package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/remote"
)

type remoteStatusMsg struct {
	seq    uint64
	status remote.AgentStatus
}

type relayPeersUpdatedMsg struct {
	seq   uint64
	peers []remote.RelayPeerInfo
}

// remoteRelayMovedMsg: the old relay agent has told its phones the new address and stopped.
type remoteRelayMovedMsg struct {
	serverURL, token string
	told             int
}

// handleRemoteRelayMoved starts remote control on the new relay with the same link.
func (m *Model) handleRemoteRelayMoved(msg remoteRelayMovedMsg) tea.Cmd {
	if m.remoteAgent != nil {
		return nil // remote control was restarted meanwhile
	}
	note := "📱 Phone link moved to " + msg.serverURL + " — same link"
	if msg.told > 0 {
		note += fmt.Sprintf(" · told %d phone(s)", msg.told)
	}
	cmd := m.startRemoteAgent(msg.serverURL, msg.token, "")
	if m.remoteAgent != nil {
		m.setToastFor(note, 6*time.Second)
	}
	return cmd
}

type remoteServerProbeMsg struct {
	serverURL     string
	token         string
	allowInsecure bool
	saveOnSuccess bool
	res           remote.ProbeResult
	err           error
}

// remoteServerProber, remoteBrowserLoginStarter, remoteBrowserLoginPoller, and remoteBrowserOpener
// are overridable in tests.
var (
	remoteServerProber        = remote.ProbeServer
	remoteBrowserLoginStarter = remote.StartBrowserLogin
	remoteBrowserLoginPoller  = remote.PollBrowserLogin
	remoteBrowserOpener       = func(u string) error { _, err := openLinkTarget(u); return err }
)

type remoteLoginState struct {
	seq           uint64
	serverURL     string
	allowInsecure bool
	session       remote.BrowserLoginSession
	errCount      int
}

type remoteBrowserLoginStartedMsg struct {
	seq           uint64
	serverURL     string
	allowInsecure bool
	session       remote.BrowserLoginSession
	err           error
}

type remoteBrowserLoginPollMsg struct {
	seq uint64
	res remote.BrowserLoginPollResult
	err error
}

func (m *Model) waitForRemoteStatusCmd(seq uint64, ch chan remote.AgentStatus) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		st, ok := <-ch
		if !ok {
			return nil
		}
		return remoteStatusMsg{seq: seq, status: st}
	}
}

func (m *Model) waitForRelayPeersCmd(seq uint64, ch chan []remote.RelayPeerInfo) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		peers, ok := <-ch
		if !ok {
			return nil
		}
		return relayPeersUpdatedMsg{seq: seq, peers: peers}
	}
}

func pushRemoteStatusTo(ch chan remote.AgentStatus, st remote.AgentStatus) {
	if ch == nil {
		return
	}
	select {
	case ch <- st:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- st:
		default:
		}
	}
}

func pushRelayPeersTo(ch chan []remote.RelayPeerInfo, peers []remote.RelayPeerInfo) {
	if ch == nil {
		return
	}
	select {
	case ch <- peers:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- peers:
		default:
		}
	}
}

// Remote-control persistence: the tunnel identity per relay (so the phone's saved link / QR
// survives restarts) and whether remote control should come back on at startup.
const (
	remoteAutostartKey   = "remote_autostart" // "relay" | "local" | "local:<addr>" | "" (off)
	remoteIdentityPrefix = "remote_identity:"
	// remoteInsecureKey holds the relay URL the user explicitly allowed over plain HTTP
	// (`/remote-server <url> insecure`); any other plain-HTTP relay is refused.
	remoteInsecureKey = "remote_insecure_relay"
)

// remoteInsecureLegacyKey marks that the one-time upgrade check below has run.
const remoteInsecureLegacyKey = "remote_insecure_legacy_checked"

// grandfatherPlainHTTPRelay keeps a relay that was saved as plain http:// before dxh started
// refusing those working after the upgrade: it records the opt-in the user would otherwise
// have to rediscover (`/remote-server <url> insecure`), once, and says so. Relays saved
// afterwards still need the explicit keyword.
func (m *Model) grandfatherPlainHTTPRelay() {
	if m.mgr == nil || m.mgr.Setting(remoteInsecureLegacyKey) != "" {
		return
	}
	_ = m.mgr.SaveSetting(remoteInsecureLegacyKey, "1")
	srv, _ := m.mgr.RemoteConfig()
	srv = strings.TrimRight(strings.TrimSpace(srv), "/")
	if srv == "" || strings.TrimSpace(m.mgr.Setting(remoteInsecureKey)) != "" {
		return
	}
	if remote.CheckRelayURL(srv, false) == nil {
		return // https, loopback or tailnet: nothing to keep
	}
	_ = m.mgr.SaveSetting(remoteInsecureKey, srv)
	m.setToastFor("Your saved relay "+srv+" is plain http:// — still allowed, but prefer https:// or Tailscale", 8*time.Second)
}

// remoteRelayInsecureOK reports whether the user opted in to serverURL being plain HTTP.
func (m *Model) remoteRelayInsecureOK(serverURL string) bool {
	srv := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	return srv != "" && strings.TrimRight(strings.TrimSpace(m.mgr.Setting(remoteInsecureKey)), "/") == srv
}

// remoteIdentityKey is where the phone-link identity is saved: one for every relay (so moving
// to a new relay address keeps the same link) and one for local mode.
func remoteIdentityKey(serverURL string) string {
	if strings.TrimSpace(serverURL) != "" {
		return remoteIdentityPrefix + "relay"
	}
	return remoteIdentityPrefix + "local"
}

// legacyRemoteIdentityKeys are identities older versions saved per relay URL
// ("remote_identity:<url>"), the most recently saved first.
func (m *Model) legacyRemoteIdentityKeys() []string {
	var keys []string
	for _, k := range m.mgr.SettingKeysWithPrefix(remoteIdentityPrefix) {
		if k != remoteIdentityKey("relay") && k != remoteIdentityKey("") {
			keys = append(keys, k)
		}
	}
	return keys
}

// loadRemoteIdentity is the saved phone-link identity for remote control on serverURL, and the
// key it's saved under. A relay identity saved per URL by an older version is adopted: the one
// for this URL first, otherwise the most recent, so upgrading or moving keeps the link.
func (m *Model) loadRemoteIdentity(serverURL string) (remote.Identity, string) {
	key := remoteIdentityKey(serverURL)
	raw := m.mgr.Setting(key)
	if raw == "" && strings.TrimSpace(serverURL) != "" {
		legacy := m.legacyRemoteIdentityKeys()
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
			raw = m.mgr.Setting(pick)
			_ = m.mgr.SaveSetting(key, raw)
		}
	}
	var ident remote.Identity
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &ident)
	}
	return ident, key
}

// forgetRemoteIdentity revokes the saved link for local mode or for relays (including any
// identities older versions saved per relay URL, which would otherwise be adopted again).
func (m *Model) forgetRemoteIdentity(local bool) {
	if local {
		_ = m.mgr.SaveSetting(remoteIdentityKey(""), "")
		return
	}
	_ = m.mgr.SaveSetting(remoteIdentityKey("relay"), "")
	for _, k := range m.legacyRemoteIdentityKeys() {
		_ = m.mgr.SaveSetting(k, "")
	}
}

func (m *Model) startRemoteAgent(serverURL, hostToken, localListen string) tea.Cmd {
	m.stopRemoteAgent(false)
	m.remoteAgentSeq++
	seq := m.remoteAgentSeq
	statusCh := make(chan remote.AgentStatus, 16)
	peersCh := make(chan []remote.RelayPeerInfo, 8)

	ident, idKey := m.loadRemoteIdentity(serverURL)
	// Never carry a single-host capability across workspace boundaries.
	if remote.IsWorkspaceKey(hostToken) {
		idKey = "workspace_identity:" + remote.DeriveRelayAuthToken(hostToken)
		ident = remote.Identity{}
		_ = json.Unmarshal([]byte(m.mgr.Setting(idKey)), &ident)
	}
	mgr := m.mgr
	defCwd := m.activeTaskCwd()
	peerID, peerName := m.localPeerIdentity()
	var onPeerBridge func(ctx context.Context, conn net.Conn, fromID, fromName string)
	if strings.TrimSpace(serverURL) != "" && strings.TrimSpace(hostToken) != "" {
		onPeerBridge = func(ctx context.Context, conn net.Conn, fromID, fromName string) {
			srv := m.activePeerHandlerForRelay()
			if srv == nil {
				_ = conn.Close()
				return
			}
			srv.ServeRelayConn(ctx, conn, fromID, fromName)
		}
	}
	agent, err := remote.StartAgent(m.mgr, remote.AgentConfig{
		ServerURL:       serverURL,
		HostToken:       hostToken,
		AllowInsecure:   m.remoteRelayInsecureOK(serverURL),
		LocalListenAddr: localListen,
		DefaultTaskID:   m.activeTaskID,
		DefaultCwd:      defCwd,
		PeerName:        peerName,
		PeerID:          peerID,
		OnStatus: func(st remote.AgentStatus) {
			pushRemoteStatusTo(statusCh, st)
		},
		OnPeersChanged: func(peers []remote.RelayPeerInfo) {
			pushRelayPeersTo(peersCh, peers)
		},
		OnPeerBridge: onPeerBridge,
		Identity:     ident,
		OnIdentity: func(id remote.Identity) {
			if b, err := json.Marshal(id); err == nil {
				_ = mgr.SaveSetting(idKey, string(b))
			}
		},
	})
	if err != nil {
		close(statusCh)
		close(peersCh)
		m.setErrorToast("Remote error: " + err.Error())
		return nil
	}
	// Remember that remote control is on, so a /reload or restart brings it back.
	autostart := "local"
	switch {
	case strings.TrimSpace(serverURL) != "":
		autostart = "relay"
	case strings.TrimSpace(localListen) != "":
		autostart = "local:" + strings.TrimSpace(localListen)
	}
	_ = m.mgr.SaveSetting(remoteAutostartKey, autostart)
	m.remoteStatusCh = statusCh
	m.relayPeersCh = peersCh
	m.remoteAgent = agent
	m.remoteStatus = agent.Status()
	if !m.remoteStatus.LocalMode && strings.TrimSpace(hostToken) != "" {
		peer.SetRelayDialer(agent.DialPeerConn)
	} else {
		peer.SetRelayDialer(nil)
	}
	m.refreshCachedPeers()
	return tea.Batch(m.waitForRemoteStatusCmd(seq, statusCh), m.waitForRelayPeersCmd(seq, peersCh))
}

// remoteAutostartCmd restarts remote control at startup if it was on when dxh last exited
// (including /reload), reusing the saved identity so the phone reconnects on its own.
// Only the confirmed exclusive lock holder may auto-start remote control so a secondary
// instance never steals the host's relay tunnel or direct Tailscale port.
func (m *Model) remoteAutostartCmd() tea.Cmd {
	if m.remoteAgent != nil || m.mgr == nil || !m.hasExclusiveLock {
		return nil
	}
	mode := strings.TrimSpace(m.mgr.Setting(remoteAutostartKey))
	var cmd tea.Cmd
	switch {
	case mode == "relay":
		srv, tok := m.mgr.RemoteConfig()
		if strings.TrimSpace(srv) == "" {
			return nil
		}
		cmd = m.startRemoteAgent(srv, tok, "")
	case mode == "local":
		cmd = m.startRemoteAgent("", "", "")
	case strings.HasPrefix(mode, "local:"):
		cmd = m.startRemoteAgent("", "", strings.TrimPrefix(mode, "local:"))
	}
	if m.remoteAgent != nil {
		note := "📱 Remote control resumed — same phone link"
		if m.toast != "" && time.Now().Before(m.toastUntil) {
			note = m.toast + " · " + note
		}
		m.setToastFor(note, 6*time.Second)
	}
	return cmd
}

// stopRemoteAgent tears down the active remote agent.
// Pass revoke=true ONLY when the user explicitly turns remote control off (/remote-control off);
// reloads, updates, and normal exits pass revoke=false so the relay keeps the tunnel in
// DisconnectGrace and connected phones stay attached without getting kicked or revoked.
func (m *Model) stopRemoteAgent(revoke bool) {
	peer.SetRelayDialer(nil)
	m.remoteAgentSeq++
	if m.remoteAgent != nil {
		if revoke {
			m.remoteAgent.Stop()
		} else {
			m.remoteAgent.StopKeepingLink()
		}
		m.remoteAgent = nil
	}
	// Safe to close now: Agent.Stop() waited for all agent goroutines and final callbacks to finish.
	if m.remoteStatusCh != nil {
		close(m.remoteStatusCh)
		m.remoteStatusCh = nil
	}
	if m.relayPeersCh != nil {
		close(m.relayPeersCh)
		m.relayPeersCh = nil
	}
	m.remoteStatus = remote.AgentStatus{}
	m.relayPeers = nil
	m.refreshCachedPeers()
}

// Close releases background resources owned by the TUI model (e.g. active remote control tunnel and shell commands).
func (m *Model) Close() {
	m.catalogAssistant.cancelRequest()
	m.catalogAsk.cancelRequest()
	m.catalogTopics.cancelRequest()
	m.stopRemoteAgent(false)
	m.closePeerStream()
	m.stopPeerServer()
	m.stopRelayPeerServer()
	m.cancelAllShellCmds()
}

func (m *Model) openRemotePanel() tea.Cmd {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	m.mode = modeRemote
	if m.remoteAgent != nil {
		m.remoteAgent.SetDefaultTaskID(m.activeTaskID)
		m.remoteStatus = m.remoteAgent.Status()
		return nil
	}
	serverURL, hostToken := m.mgr.RemoteConfig()
	return m.startRemoteAgent(serverURL, hostToken, "")
}

func (m *Model) executeRemoteCommand(args string) tea.Cmd {
	fields := strings.Fields(strings.TrimSpace(args))
	if len(fields) == 0 {
		return m.openRemotePanel()
	}
	sub := strings.ToLower(fields[0])
	switch sub {
	case "on", "start", "open", "status":
		return m.openRemotePanel()

	case "off", "stop", "revoke", "close":
		if m.remoteAgent == nil {
			m.setToast("Remote control is not running")
			return nil
		}
		local := m.remoteAgent.Status().LocalMode
		m.stopRemoteAgent(true)
		// Explicitly off: don't come back on restart, and really revoke the link (forget the
		// saved identity, so turning it on again issues a new link/QR).
		_ = m.mgr.SaveSetting(remoteAutostartKey, "")
		if _, tok := m.mgr.RemoteConfig(); !local && remote.IsWorkspaceKey(tok) {
			_ = m.mgr.SaveSetting("workspace_identity:"+remote.DeriveRelayAuthToken(tok), "")
		} else {
			m.forgetRemoteIdentity(local)
		}
		if m.mode == modeRemote {
			m.closeRemotePanel()
		}
		m.setToast("Remote control stopped & link revoked")
		return nil

	case "rotate", "refresh", "new":
		if m.remoteAgent == nil {
			return m.openRemotePanel()
		}
		newURL, err := m.remoteAgent.Rotate()
		if err != nil {
			m.setErrorToast("Rotate failed: " + err.Error())
			return nil
		}
		m.remoteStatus = m.remoteAgent.Status()
		if m.remoteStatus.WorkspaceURL != "" {
			m.setToast("Rotated this host’s single link. Workspace access stays active.")
		} else if newURL != "" && clipboardWriter(newURL) == nil {
			m.setToast("Rotated remote link (copied new URL, old links revoked)")
		} else {
			m.setToast("Rotated remote link (old links revoked)")
		}
		return nil

	case "copy", "single":
		st := m.remoteStatus
		if m.remoteAgent != nil {
			st = m.remoteAgent.Status()
		}
		url := st.ShareURL
		if sub == "copy" && st.WorkspaceURL != "" {
			url = st.WorkspaceURL
		}
		if url == "" {
			m.setToast("No active remote URL yet — run /remote first")
			return nil
		}
		if err := clipboardWriter(url); err != nil {
			m.setErrorToast("Copy failed: " + err.Error())
			return nil
		}
		if sub == "copy" && st.WorkspaceURL != "" {
			m.setToast("Copied workspace link for all machines")
		} else {
			m.setToast("Copied single-host remote URL to clipboard")
		}
		return nil

	case "local":
		listenAddr := ""
		if len(fields) > 1 {
			listenAddr = fields[1]
		}
		if m.mode == modeChat || m.mode == modeCatalog {
			m.prevMode = m.mode
		}
		m.sidebarFocused = false
		m.mode = modeRemote
		m.setToast("Starting local LAN/Tailscale remote server…")
		return m.startRemoteAgent("", "", listenAddr)

	case "server", "relay":
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(args), fields[0]))
		return m.executeServerCommand(rest)

	default:
		// Shorthand: `/remote-control https://dxh.example.com[:code]` validates via `/remote-server` first.
		if strings.HasPrefix(fields[0], "http://") || strings.HasPrefix(fields[0], "https://") || strings.HasPrefix(fields[0], "ws://") || strings.HasPrefix(fields[0], "wss://") {
			return m.executeServerCommand(args)
		}
		m.setToast("Usage: /remote-control [on|off|rotate|copy|single|local] · set relay via /remote-server <url>[:code]")
		return nil
	}
}

// executeServerCommand handles `/remote-server [<url> [code] | <url>:<code> | <url>#<code> | clear]`.
// Before saving, it probes the server's /api/host/check endpoint so typos, unreachable hosts,
// or rejected host codes surface immediately with clear feedback.
func (m *Model) executeServerCommand(args string) tea.Cmd {
	raw := strings.TrimSpace(args)
	if raw == "" {
		srv, tok := m.mgr.RemoteConfig()
		if srv == "" {
			m.setToast("No remote server set (local mode) · set with /remote-server <url>[:code]")
			return nil
		}
		if m.mode == modeChat || m.mode == modeCatalog {
			m.prevMode = m.mode
		}
		m.sidebarFocused = false
		m.mode = modeRemoteServer
		m.setToastFor("Checking saved remote server "+srv+"…", 4*time.Second)
		return m.probeRemoteServerCmd(srv, tok, m.remoteRelayInsecureOK(srv), false)
	}

	if strings.EqualFold(raw, "clear") || strings.EqualFold(raw, "none") || strings.EqualFold(raw, "local") || strings.EqualFold(raw, "off") {
		if err := m.mgr.SetRemoteConfig("", ""); err != nil {
			m.setErrorToast("Failed to clear server: " + err.Error())
			return nil
		}
		_ = m.mgr.SaveSetting(remoteInsecureKey, "")
		if m.remoteAgent != nil {
			m.setToast("Cleared remote server — switching to local mode")
			return m.startRemoteAgent("", "", "")
		}
		m.setToast("Cleared remote server — /remote-control will use local LAN/Tailscale mode")
		return nil
	}

	// A trailing `insecure` keyword explicitly accepts a plain-HTTP relay on another machine.
	allowInsecure := false
	var specFields []string
	for _, f := range strings.Fields(raw) {
		if strings.EqualFold(f, "insecure") {
			allowInsecure = true
			continue
		}
		specFields = append(specFields, f)
	}
	if len(specFields) == 0 || len(specFields) > 2 {
		m.setErrorToast("Rejected: expected /remote-server <url>[:code] (or <url> <code>) [insecure]")
		return nil
	}

	serverURL, token := parseServerSpec(strings.Join(specFields, " "))
	if serverURL == "" {
		m.setErrorToast("Rejected: invalid server URL — use /remote-server <url>[:code]")
		return nil
	}
	if err := remote.CheckRelayURL(serverURL, allowInsecure); err != nil {
		m.setErrorToast("Rejected: " + err.Error())
		return nil
	}
	m.setToastFor("Checking remote server "+serverURL+"…", 6*time.Second)
	return m.probeRemoteServerCmd(serverURL, token, allowInsecure, true)
}

func (m *Model) probeRemoteServerCmd(serverURL, token string, allowInsecure, saveOnSuccess bool) tea.Cmd {
	prober := remoteServerProber
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		res, err := prober(ctx, serverURL, token, allowInsecure)
		return remoteServerProbeMsg{
			serverURL:     serverURL,
			token:         token,
			allowInsecure: allowInsecure,
			saveOnSuccess: saveOnSuccess,
			res:           res,
			err:           err,
		}
	}
}

func (m *Model) handleRemoteServerProbe(msg remoteServerProbeMsg) tea.Cmd {
	if msg.err != nil {
		if msg.saveOnSuccess {
			m.setErrorToast("Rejected " + msg.serverURL + ": " + msg.err.Error())
		} else {
			m.setErrorToast("Saved remote server " + msg.serverURL + " unreachable: " + msg.err.Error())
		}
		return nil
	}

	targetURL := msg.res.ServerURL
	if targetURL == "" {
		targetURL = msg.serverURL
	}

	if msg.saveOnSuccess && msg.token == "" && msg.res.BrowserLogin {
		return m.startBrowserLoginCmd(targetURL, msg.allowInsecure)
	}

	var meta []string
	if msg.res.Version != "" {
		v := msg.res.Version
		if !strings.HasPrefix(v, "v") {
			v = "v" + v
		}
		meta = append(meta, v)
	}
	if msg.res.Latency > 0 {
		ms := msg.res.Latency.Milliseconds()
		if ms < 1 {
			ms = 1
		}
		meta = append(meta, fmt.Sprintf("%dms", ms))
	}
	if msg.res.AuthRequired {
		meta = append(meta, "auth ok")
	}
	detail := ""
	if len(meta) > 0 {
		detail = " (" + strings.Join(meta, " · ") + ")"
	}

	if !msg.saveOnSuccess {
		m.setToastFor("✓ Remote server "+targetURL+detail+" · run /remote-control", 6*time.Second)
		return nil
	}

	prevServer, prevToken := m.mgr.RemoteConfig()
	if err := m.mgr.SetRemoteConfig(targetURL, msg.token); err != nil {
		m.setErrorToast("Connected, but failed to save config: " + err.Error())
		return nil
	}
	insecureURL := ""
	if msg.allowInsecure {
		insecureURL = targetURL
		detail += " · ⚠ plain HTTP (insecure)"
	}
	_ = m.mgr.SaveSetting(remoteInsecureKey, insecureURL)
	if old := m.remoteAgent; old != nil {
		if !old.Status().LocalMode && !remote.IsWorkspaceKey(prevToken) && !remote.IsWorkspaceKey(msg.token) && strings.TrimRight(prevServer, "/") != strings.TrimRight(targetURL, "/") {
			// A relay move: the same link carries on at the new address. Tell connected phones
			// where it is, leave the tunnel to the next agent (don't revoke it), then start.
			peer.SetRelayDialer(nil)
			m.remoteAgentSeq++
			oldStatusCh := m.remoteStatusCh
			oldPeersCh := m.relayPeersCh
			m.remoteStatusCh = nil
			m.relayPeersCh = nil
			m.remoteAgent = nil
			m.remoteStatus = remote.AgentStatus{}
			m.relayPeers = nil
			m.refreshCachedPeers()
			m.setToastFor("✓ Remote server saved: "+targetURL+detail+" — moving the phone link…", 6*time.Second)
			serverURL, token := targetURL, msg.token
			return func() tea.Msg {
				told := old.AnnounceRelayMove(serverURL)
				old.StopKeepingLink()
				if oldStatusCh != nil {
					close(oldStatusCh)
				}
				if oldPeersCh != nil {
					close(oldPeersCh)
				}
				return remoteRelayMovedMsg{serverURL: serverURL, token: token, told: told}
			}
		}
		m.setToastFor("✓ Remote server saved: "+targetURL+detail+" — reconnecting…", 6*time.Second)
		return m.startRemoteAgent(targetURL, msg.token, "")
	}
	m.setToastFor("✓ Remote server saved: "+targetURL+detail+" · run /remote-control", 6*time.Second)
	return nil
}

// parseServerSpec parses any of:
//   - "https://dxh.example.com mycode"
//   - "https://dxh.example.com#mycode"
//   - "https://dxh.example.com::mycode"
//   - "https://dxh.example.com:mycode" (non-numeric suffix after ':' treated as host code)
//   - "https://dxh.example.com:8787:mycode" (port + host code)
//   - "dxh.example.com" (auto-prefixed with https://, or http:// for IP/localhost)
func parseServerSpec(raw string) (serverURL, token string) {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return "", ""
	}
	urlPart := fields[0]
	if len(fields) >= 2 {
		token = strings.TrimSpace(fields[1])
	}

	if token == "" {
		if idx := strings.Index(urlPart, "#"); idx > 0 {
			token = strings.TrimSpace(urlPart[idx+1:])
			urlPart = urlPart[:idx]
		} else if idx := strings.Index(urlPart, "::"); idx > 0 {
			token = strings.TrimSpace(urlPart[idx+2:])
			urlPart = urlPart[:idx]
		} else {
			// Support `<url>:<code>` when the trailing `:suffix` is not a numeric port
			// (e.g. "https://dxh.example.com:mycode" or "http://1.2.3.4:8787:mycode").
			afterScheme := urlPart
			schemeOffset := 0
			if si := strings.Index(urlPart, "://"); si >= 0 {
				schemeOffset = si + 3
				afterScheme = urlPart[schemeOffset:]
			}
			if colon := strings.LastIndex(afterScheme, ":"); colon > 0 {
				tail := afterScheme[colon+1:]
				if tail != "" && !strings.Contains(tail, "/") && !isDigitsOnly(tail) {
					token = strings.TrimSpace(tail)
					urlPart = urlPart[:schemeOffset+colon]
				}
			}
		}
	}

	serverURL = remote.NormalizeServerURL(urlPart)
	return serverURL, token
}

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (m *Model) closeRemotePanel() {
	if m.prevMode == modeChat && m.activeTaskID != "" {
		m.mode = modeChat
	} else {
		m.mode = modeCatalog
	}
}

func (m *Model) updateRemote(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "q":
		m.closeRemotePanel()
		return m, nil
	case "c":
		return m, m.executeRemoteCommand("copy")
	case "r":
		return m, m.executeRemoteCommand("rotate")
	case "x":
		return m, m.executeRemoteCommand("off")
	case "t":
		m.remoteHideQR = !m.remoteHideQR
		return m, nil
	case "l":
		return m, m.executeRemoteCommand("local")
	}
	return m, nil
}

func (m *Model) savedRemoteServerLink() string {
	serverURL, token := m.mgr.RemoteConfig()
	if serverURL == "" || token == "" {
		return serverURL
	}
	return serverURL + "#" + token
}

func (m *Model) startBrowserLoginCmd(serverURL string, allowInsecure bool) tea.Cmd {
	m.remoteLoginSeq++
	seq := m.remoteLoginSeq
	starter := remoteBrowserLoginStarter
	m.setToastFor("Starting browser sign-in for "+serverURL+"…", 6*time.Second)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		sess, err := starter(ctx, serverURL, allowInsecure)
		return remoteBrowserLoginStartedMsg{
			seq:           seq,
			serverURL:     serverURL,
			allowInsecure: allowInsecure,
			session:       sess,
			err:           err,
		}
	}
}

func (m *Model) scheduleBrowserLoginPollCmd(st *remoteLoginState) tea.Cmd {
	if st == nil {
		return nil
	}
	seq := st.seq
	serverURL := st.serverURL
	devCode := st.session.DeviceCode
	allowInsecure := st.allowInsecure
	interval := time.Duration(max(1, st.session.Interval)) * time.Second
	poller := remoteBrowserLoginPoller
	return tea.Tick(interval, func(time.Time) tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		res, err := poller(ctx, serverURL, devCode, allowInsecure)
		return remoteBrowserLoginPollMsg{seq: seq, res: res, err: err}
	})
}

func (m *Model) handleRemoteBrowserLoginStarted(msg remoteBrowserLoginStartedMsg) tea.Cmd {
	if msg.seq != m.remoteLoginSeq {
		return nil
	}
	if msg.err != nil {
		m.setErrorToast("Sign-in failed for " + msg.serverURL + ": " + msg.err.Error())
		return nil
	}
	st := &remoteLoginState{
		seq:           msg.seq,
		serverURL:     msg.serverURL,
		allowInsecure: msg.allowInsecure,
		session:       msg.session,
	}
	m.remoteLogin = st
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	m.mode = modeRemoteServer

	opener := remoteBrowserOpener
	verifyURL := msg.session.VerifyURL
	openCmd := func() tea.Msg {
		if opener != nil && verifyURL != "" {
			_ = opener(verifyURL)
		}
		return nil
	}
	m.setToastFor("Opened browser sign-in · confirm code "+msg.session.UserCode, 8*time.Second)
	return tea.Batch(openCmd, m.scheduleBrowserLoginPollCmd(st))
}

func (m *Model) handleRemoteBrowserLoginPoll(msg remoteBrowserLoginPollMsg) tea.Cmd {
	st := m.remoteLogin
	if st == nil || st.seq != msg.seq {
		return nil
	}
	if msg.err != nil {
		st.errCount++
		if st.errCount >= 6 {
			m.remoteLogin = nil
			m.remoteLoginSeq++
			if m.mode == modeRemoteServer {
				m.closeRemotePanel()
			}
			m.setErrorToast("Sign-in lost connection: " + msg.err.Error())
			return nil
		}
		return m.scheduleBrowserLoginPollCmd(st)
	}
	st.errCount = 0

	switch msg.res.Status {
	case "pending":
		return m.scheduleBrowserLoginPollCmd(st)
	case "expired":
		m.remoteLogin = nil
		m.remoteLoginSeq++
		if m.mode == modeRemoteServer {
			m.closeRemotePanel()
		}
		m.setErrorToast("Sign-in expired — run /remote-server " + st.serverURL + " again")
		return nil
	case "approved":
		key := strings.TrimSpace(msg.res.WorkspaceKey)
		email := strings.TrimSpace(msg.res.Email)
		serverURL := st.serverURL
		allowInsecure := st.allowInsecure
		m.remoteLogin = nil
		m.remoteLoginSeq++
		if m.mode == modeRemoteServer {
			m.closeRemotePanel()
		}
		if key == "" {
			m.setErrorToast("Sign-in approved but relay returned no workspace key")
			return nil
		}
		if err := m.mgr.SetRemoteConfig(serverURL, key); err != nil {
			m.setErrorToast("Signed in, but failed to save config: " + err.Error())
			return nil
		}
		insecureURL := ""
		if allowInsecure {
			insecureURL = serverURL
		}
		_ = m.mgr.SaveSetting(remoteInsecureKey, insecureURL)
		who := serverURL
		if email != "" {
			who = email + " · " + serverURL
		}
		m.setToastFor("✓ Signed in as "+who+" — connecting…", 6*time.Second)
		return m.startRemoteAgent(serverURL, key, "")
	default:
		return m.scheduleBrowserLoginPollCmd(st)
	}
}

func (m *Model) updateRemoteServer(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "q":
		if m.remoteLogin != nil {
			m.remoteLogin = nil
			m.remoteLoginSeq++
			m.setToast("Cancelled browser sign-in")
		}
		m.closeRemotePanel()
	case "o":
		if m.remoteLogin != nil && m.remoteLogin.session.VerifyURL != "" {
			u := m.remoteLogin.session.VerifyURL
			opener := remoteBrowserOpener
			m.setToast("Opening sign-in page in browser…")
			return m, func() tea.Msg {
				if opener != nil {
					_ = opener(u)
				}
				return nil
			}
		}
	case "c":
		link := m.savedRemoteServerLink()
		toastMsg := "Copied relay link to clipboard"
		if m.remoteLogin != nil && m.remoteLogin.session.VerifyURL != "" {
			link = m.remoteLogin.session.VerifyURL
			toastMsg = "Copied sign-in URL to clipboard"
		}
		if link != "" {
			if err := clipboardWriter(link); err != nil {
				m.setErrorToast("Copy failed: " + err.Error())
			} else {
				m.setToast(toastMsg)
			}
		}
	}
	return m, nil
}

func (m *Model) renderInlineRemoteServerPanel(width int) []string {
	if st := m.remoteLogin; st != nil {
		spin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
		lines := []string{
			"  " + styleDrawerTitle.Render("Sign in to "+st.serverURL),
			"  " + styleMuted.Render("Code: ") + styleBold.Render(st.session.UserCode) + "  " + styleRunBadge.Render(spin+" Waiting for browser approval…"),
		}
		for _, line := range wrapPlain(st.session.VerifyURL, max(5, width-4)) {
			lines = append(lines, "  "+styleLink.Render(line))
		}
		return append(lines, "  "+styleDim.Render("o open browser · c copy URL · Esc cancel"))
	}
	lines := []string{"  " + styleDrawerTitle.Render("Saved Relay Link")}
	for _, line := range wrapPlain(m.savedRemoteServerLink(), max(5, width-4)) {
		lines = append(lines, "  "+styleCodeText.Render(line))
	}
	return append(lines, "  "+styleDim.Render("c copy link · Esc close"))
}

func (m *Model) remoteHeaderBadge() string {
	st := m.remoteStatus
	if !st.Active {
		return ""
	}
	if !st.Connected {
		return styleWarnBadge.Render("◌ remote")
	}
	if st.ClientCount > 0 {
		return styleToolOK.Render(fmt.Sprintf("◉ remote·%d", st.ClientCount))
	}
	return styleRunBadge.Render("◉ remote")
}

func (m *Model) renderInlineRemotePanel(width int) []string {
	st := m.remoteStatus
	if m.remoteAgent != nil {
		st = m.remoteAgent.Status()
	}

	var statusBadge string
	switch {
	case !st.Active:
		statusBadge = styleDim.Render("○ stopped")
	case !st.Connected:
		statusBadge = styleWarnBadge.Render("◌ connecting…")
	case st.ClientCount == 1:
		statusBadge = styleToolOK.Render("● live · 1 phone connected")
	case st.ClientCount > 1:
		statusBadge = styleToolOK.Render(fmt.Sprintf("● live · %d devices connected", st.ClientCount))
	default:
		statusBadge = styleRunBadge.Render("● live · ready for phone")
	}

	lines := []string{
		"  " + styleDrawerTitle.Render("Remote Control") + "  " + statusBadge,
	}

	if st.LocalMode {
		lines = append(lines, "  "+styleMuted.Render("Mode: local LAN / Tailscale")+"  "+styleDim.Render("(hosted relay: /remote-server <url>[:code])"))
	} else if st.ServerURL != "" {
		lines = append(lines, "  "+styleMuted.Render("Server: "+truncateDisplay(st.ServerURL, max(20, width-12))))
	}
	if st.DirectURL != "" {
		lines = append(lines, "  "+styleToolOK.Render("●")+" "+styleMuted.Render("Direct (Tailscale): ")+styleText.Render(truncateDisplay(st.DirectURL, max(20, width-26))))
	}
	if rpeers := m.liveRelayPeers(); len(rpeers) > 0 {
		names := make([]string, 0, len(rpeers))
		for _, rp := range rpeers {
			names = append(names, "@"+rp.Name)
		}
		lines = append(lines, "  "+styleToolOK.Render("●")+" "+styleMuted.Render(fmt.Sprintf("Peers on relay (%d): ", len(rpeers)))+styleText.Render(truncateDisplay(strings.Join(names, ", "), max(20, width-28))))
	}

	if st.LastError != "" && !st.Connected {
		lines = append(lines, "  "+styleError.Render("✕ "+truncateDisplay(st.LastError, max(20, width-6))))
	}
	if st.Warning != "" {
		for _, line := range wrapPlain("⚠ "+st.Warning, max(20, width-4)) {
			lines = append(lines, "  "+styleWarnBadge.Render(line))
		}
	}

	if st.WorkspaceURL != "" {
		st.ShareURL = st.WorkspaceURL
		lines = append(lines, "  "+styleBold.Render("Workspace · all machines including future hosts"))
	}
	if !st.LocalMode && st.ShareURL != "" {
		appURL := "https://dexianta.github.io/dxh/"
		appLink := "\x1b]8;;" + appURL + "\x1b\\" + styleLink.Render(appURL) + "\x1b]8;;\x1b\\"
		lines = append(lines, "  "+styleMuted.Render("App: ")+appLink+styleDim.Render(" · scan QR or paste URL inside the app"))
	}
	if st.ShareURL != "" {
		dispURL := st.ShareURL
		maxW := max(20, width-10)
		if lipgloss.Width(dispURL) > maxW {
			dispURL = truncateDisplay(dispURL, maxW)
		}
		link := "\x1b]8;;" + st.ShareURL + "\x1b\\" + styleLink.Render(dispURL) + "\x1b]8;;\x1b\\"
		lines = append(lines, "")
		lines = append(lines, "  "+styleBold.Render("URL: ")+link)

		// Render compact half-block QR code if height permits and user hasn't toggled it off.
		if !m.remoteHideQR && m.height >= 26 && width >= 48 {
			if qrRows, err := remote.RenderHalfBlockQR(st.ShareURL); err == nil {
				// Only display QR if it fits comfortably inside the inline panel height budget.
				if len(qrRows)+8 <= m.height-6 && len(qrRows) > 0 && lipgloss.Width(qrRows[0])+4 <= width {
					qrStyle := lipgloss.NewStyle().
						Foreground(lipgloss.Color("#FFFFFF")).
						Background(lipgloss.Color("#000000"))
					lines = append(lines, "")
					for _, row := range qrRows {
						lines = append(lines, "  "+qrStyle.Render(row))
					}
				}
			}
		}
	} else {
		lines = append(lines, "  "+styleMuted.Render("Waiting for relay share URL…"))
	}

	lines = append(lines, "")
	hint := "c copy URL · r rotate link · x stop & revoke · t toggle QR · l local mode · Esc hide (stays live)"
	if st.WorkspaceURL != "" {
		hint = "c workspace · /remote-control single copies this host only · r rotate single link · x stop this host"
	}
	lines = append(lines, "  "+styleDim.Render(truncateDisplay(hint, max(20, width-4))))
	return lines
}
