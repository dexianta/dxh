package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/remote"
)

// remoteRelayMovedMsg: the phone link moved to a new relay (or failed to restart there).
type remoteRelayMovedMsg struct {
	serverURL string
	told      int
	err       error
}

// handleRemoteRelayMoved reports a finished relay move.
func (m *Model) handleRemoteRelayMoved(msg remoteRelayMovedMsg) tea.Cmd {
	m.refreshRemote()
	if msg.err != nil {
		m.setErrorToast("Remote error: " + msg.err.Error())
		return nil
	}
	note := "📱 Phone link moved to " + msg.serverURL + " — same link"
	if msg.told > 0 {
		note += fmt.Sprintf(" · told %d phone(s)", msg.told)
	}
	m.setToastFor(note, 6*time.Second)
	return nil
}

// refreshRemote re-reads the phone link's state from the session owner.
func (m *Model) refreshRemote() {
	if m.mgr == nil {
		return
	}
	m.applyRemoteState(m.mgr.RemoteState())
}

// remotePollEvery is how often (in ticks, about a second) the window re-reads the phone link's
// state while it runs or its panel is open. Changes also arrive as "remote" updates; this heals a
// dropped one, which would otherwise leave the panel and badge stale.
const remotePollEvery = 8

func (m *Model) pollRemote() {
	if m.mgr == nil || (!m.remoteRunning && m.mode != modeRemote) {
		return
	}
	if m.remotePollTicks++; m.remotePollTicks >= remotePollEvery {
		m.remotePollTicks = 0
		m.refreshRemote()
	}
}

// relayPeersKey identifies a relay roster, to tell whether it changed.
func relayPeersKey(peers []remote.RelayPeerInfo) string {
	var b strings.Builder
	for _, p := range peers {
		b.WriteString(p.TunnelID + "\x00" + p.PeerID + "\x00" + p.Name + "\x00" + p.DXHVersion + "\x00")
		for _, h := range p.Harnesses {
			b.WriteString(string(h) + ",")
		}
		b.WriteString("\x01")
	}
	return b.String()
}

// applyRemoteState takes the phone link's new state, with a toast when a phone comes or goes.
func (m *Model) applyRemoteState(rs backend.RemoteState) {
	prev := m.remoteStatus
	next := rs.Status
	peersChanged := relayPeersKey(rs.Peers) != relayPeersKey(m.relayPeers)
	m.remoteRunning = rs.Running
	m.remoteStatus = next
	m.relayPeers = rs.Peers
	if prev.Active && next.Active && next.Connected && next.ClientCount != prev.ClientCount {
		if next.ClientCount > prev.ClientCount {
			m.setToastFor(fmt.Sprintf("Remote phone connected (%d) · /remote to inspect or revoke", next.ClientCount), 5*time.Second)
		} else if next.ClientCount == 0 {
			m.setToastFor("Remote phone disconnected", 4*time.Second)
		} else {
			m.setToastFor(fmt.Sprintf("Remote phone disconnected (%d connected)", next.ClientCount), 4*time.Second)
		}
	}
	if peersChanged {
		m.refreshCachedPeers()
	}
}

type remoteServerProbeMsg struct {
	serverURL     string
	token         string
	allowInsecure bool
	saveOnSuccess bool
	res           remote.ProbeResult
	err           error
}

// remoteServerProber is overridable in tests.
var remoteServerProber = remote.ProbeServer

// remoteInsecureKey holds the relay URL the user explicitly allowed over plain HTTP
// (`/remote-server <url> insecure`); any other plain-HTTP relay is refused. The session owner
// reads it when it starts the phone link (internal/host).
const remoteInsecureKey = "remote_insecure_relay"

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

// NoteRemoteResumed says the phone link came back on its own at start, with the same link.
func (m *Model) NoteRemoteResumed() {
	m.refreshRemote()
	note := "📱 Remote control resumed — same phone link"
	if m.toast != "" && time.Now().Before(m.toastUntil) {
		note = m.toast + " · " + note
	}
	m.setToastFor(note, 6*time.Second)
}

// startRemoteAgent turns the phone link on (or moves it to another relay or local mode).
func (m *Model) startRemoteAgent(serverURL, hostToken, localListen string) tea.Cmd {
	m.reportOpenSession() // the phone opens on the session this window has open
	err := m.mgr.RemoteStart(serverURL, hostToken, localListen)
	m.refreshRemote()
	if err != nil {
		m.setErrorToast("Remote error: " + err.Error())
	}
	return nil
}

// Close releases what the window itself runs: assistant requests, a peer view, shell commands.
// The phone link and peers belong to the session owner and outlive the window.
func (m *Model) Close() {
	m.catalogAssistant.cancelRequest()
	m.catalogAsk.cancelRequest()
	m.catalogTopics.cancelRequest()
	m.closePeerStream()
	m.cancelAllShellCmds()
}

func (m *Model) openRemotePanel() tea.Cmd {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	m.mode = modeRemote
	if rs := m.mgr.RemoteState(); rs.Running {
		m.applyRemoteState(rs)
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
		if !m.mgr.RemoteState().Running {
			m.refreshRemote()
			m.setToast("Remote control is not running")
			return nil
		}
		// Explicitly off: it doesn't come back on restart, and the link is really revoked (turning
		// it on again issues a new link and QR).
		err := m.mgr.RemoteStop(true)
		m.refreshRemote()
		if err != nil {
			m.setErrorToast("Remote error: " + err.Error())
			return nil
		}
		if m.mode == modeRemote {
			m.closeRemotePanel()
		}
		m.setToast("Remote control stopped & link revoked")
		return nil

	case "rotate", "refresh", "new":
		if !m.mgr.RemoteState().Running {
			return m.openRemotePanel()
		}
		newURL, err := m.mgr.RemoteRotate()
		if err != nil {
			m.setErrorToast("Rotate failed: " + err.Error())
			return nil
		}
		m.refreshRemote()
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
		if m.mgr != nil {
			if rs := m.mgr.RemoteState(); rs.Running {
				st = rs.Status
			}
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

	case "clear":
		return m.executeServerCommand("clear")

	case "server", "relay":
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(args), fields[0]))
		return m.executeServerCommand(rest)

	default:
		// Shorthand: `/remote dxh.fdry.dev[:code]` or `/remote https://...` connects & opens QR in one step.
		first := fields[0]
		if looksLikeRemoteHostArg(first) {
			return m.executeServerCommand(args)
		}
		m.setToast("Usage: /remote [<host>[:code] | off | rotate | copy | local | clear]")
		return nil
	}
}

func looksLikeRemoteHostArg(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "ws://") || strings.HasPrefix(low, "wss://") ||
		strings.HasPrefix(low, "localhost") {
		return true
	}
	return strings.Contains(s, ".") || strings.Contains(s, ":")
}

// executeServerCommand handles `/remote <host>[:code]` (and legacy `/remote-server ...`).
// Before saving, it probes the server's /api/host/check endpoint so typos, unreachable hosts,
// or rejected host codes surface immediately with clear feedback.
func (m *Model) executeServerCommand(args string) tea.Cmd {
	raw := strings.TrimSpace(args)
	if raw == "" {
		srv, tok := m.mgr.RemoteConfig()
		if srv == "" {
			m.setToast("No remote server set (local mode) · connect with /remote <host>[:code]")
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
		if m.mgr.RemoteState().Running {
			m.setToast("Cleared remote server — switching to local mode")
			return m.startRemoteAgent("", "", "")
		}
		m.setToast("Cleared remote server — /remote will use local LAN/Tailscale mode")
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
		m.setErrorToast("Rejected: expected /remote <host>[:code] (or <host> <code>) [insecure]")
		return nil
	}

	serverURL, token := parseServerSpec(strings.Join(specFields, " "))
	if serverURL == "" {
		m.setErrorToast("Rejected: invalid server URL — use /remote <host>[:code]")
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
		m.setToastFor("✓ Remote server "+targetURL+detail+" · run /remote", 6*time.Second)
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
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	m.mode = modeRemote
	if rs := m.mgr.RemoteState(); rs.Running {
		if !rs.Status.LocalMode && !remote.IsWorkspaceKey(prevToken) && !remote.IsWorkspaceKey(msg.token) && strings.TrimRight(prevServer, "/") != strings.TrimRight(targetURL, "/") {
			// A relay move: the same link carries on at the new address. The session owner tells
			// connected phones where it is, keeps the tunnel (doesn't revoke it), then reconnects.
			m.setToastFor("✓ Remote server saved: "+targetURL+detail+" — moving the phone link…", 6*time.Second)
			serverURL, token, mgr := targetURL, msg.token, m.mgr
			return func() tea.Msg {
				told, err := mgr.RemoteMoveRelay(serverURL, token)
				return remoteRelayMovedMsg{serverURL: serverURL, told: told, err: err}
			}
		}
		m.setToastFor("✓ Remote server saved: "+targetURL+detail+" — reconnecting…", 6*time.Second)
		return m.startRemoteAgent(targetURL, msg.token, "")
	}
	m.setToastFor("✓ Remote server saved: "+targetURL+detail+" — connecting…", 6*time.Second)
	return m.startRemoteAgent(targetURL, msg.token, "")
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

func (m *Model) updateRemoteServer(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "q":
		m.closeRemotePanel()
	case "c":
		if link := m.savedRemoteServerLink(); link != "" {
			if err := clipboardWriter(link); err != nil {
				m.setErrorToast("Copy failed: " + err.Error())
			} else {
				m.setToast("Copied relay link to clipboard")
			}
		}
	}
	return m, nil
}

func (m *Model) renderInlineRemoteServerPanel(width int) []string {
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
		lines = append(lines, "  "+styleMuted.Render("Mode: local LAN / Tailscale")+"  "+styleDim.Render("(hosted relay: /remote <host>[:code])"))
	} else if st.ServerURL != "" {
		lines = append(lines, "  "+styleMuted.Render("Server: "+truncateDisplay(st.ServerURL, max(20, width-12))))
	}
	if st.DirectURL != "" {
		lines = append(lines, "  "+styleToolOK.Render("●")+" "+styleMuted.Render("Direct (Tailscale): ")+styleText.Render(truncateDisplay(st.DirectURL, max(20, width-26))))
	}
	if rpeers := m.relayPeers; len(rpeers) > 0 {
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
	rotateLabel := "r rotate link"
	if st.ClientCount > 0 {
		rotateLabel = "r rotate & kick"
	}
	hint := "c copy URL · " + rotateLabel + " · x stop & revoke · t toggle QR · l local mode · Esc hide (stays live)"
	if st.WorkspaceURL != "" {
		hint = "c workspace · /remote single copies this host only · " + rotateLabel + " · x stop this host"
	}
	lines = append(lines, "  "+styleDim.Render(truncateDisplay(hint, max(20, width-4))))
	return lines
}
