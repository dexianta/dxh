package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

type peerPairDoneMsg struct {
	seq          int
	peerName     string
	peerURL      string
	mutualPaired bool
	dxhVersion   string
	err          error
}

type peerPingDoneMsg struct {
	seq     int
	summary string
	lines   []string
	err     error
}

type peerCardState struct {
	Title   string
	Lines   []string
	Err     string
	Loading bool
	Visible bool
	Scroll  int
}

// hidePeerCard hides the /peer card for something else (/btw) to use the slot. The card's
// pending result, if any, no longer owns it: a late result toasts instead of reappearing.
func (m *Model) hidePeerCard() {
	if m.peerCard != nil && m.peerCard.Visible {
		m.peerCard.Visible = false
		m.peerCardSeq++
	}
}

func (m *Model) showPeerCard(title string, lines []string) int {
	if st := m.activeBtw(); st != nil {
		st.Visible = false
	}
	m.peerCardSeq++
	m.peerCard = &peerCardState{
		Title:   title,
		Lines:   lines,
		Visible: true,
	}
	return m.peerCardSeq
}

func (m *Model) showPeerCardLoading(title, status string) int {
	if st := m.activeBtw(); st != nil {
		st.Visible = false
	}
	m.peerCardSeq++
	m.peerCard = &peerCardState{
		Title:   title,
		Lines:   []string{status},
		Loading: true,
		Visible: true,
	}
	return m.peerCardSeq
}

func (m *Model) showPeerCardErr(title, errMsg string) int {
	if st := m.activeBtw(); st != nil {
		st.Visible = false
	}
	m.peerCardSeq++
	m.peerCard = &peerCardState{
		Title:   title,
		Err:     errMsg,
		Visible: true,
	}
	return m.peerCardSeq
}

func renderPeerCard(st *peerCardState, width, maxBodyLines int, spin string) []string {
	if st == nil || !st.Visible {
		return nil
	}
	innerW := max(16, width-4)
	if maxBodyLines < 2 {
		maxBodyLines = 2
	}

	var wrapped []string
	switch {
	case st.Loading:
		msg := "Working…"
		if len(st.Lines) > 0 && strings.TrimSpace(st.Lines[0]) != "" {
			msg = st.Lines[0]
		}
		wrapped = []string{styleRunBadge.Render(spin) + " " + styleMuted.Render(truncateDisplay(msg, max(8, innerW-2)))}
	case st.Err != "":
		for _, ln := range wrapPlain("✗ "+st.Err, innerW) {
			wrapped = append(wrapped, styleError.Render(ln))
		}
	default:
		for _, raw := range st.Lines {
			if raw == "" {
				wrapped = append(wrapped, "")
				continue
			}
			// Preserve already-styled lines (ANSI escapes), wrap plain text cleanly.
			if strings.Contains(raw, "\x1b[") {
				wrapped = append(wrapped, truncateDisplay(raw, innerW))
				continue
			}
			for _, wl := range wrapPlain(raw, innerW) {
				wrapped = append(wrapped, styleText.Render(wl))
			}
		}
		if len(wrapped) == 0 {
			wrapped = []string{styleMuted.Render("(no output)")}
		}
	}

	var bodyLines []string
	var scrollable bool
	var scrollNote string
	total := len(wrapped)
	if total > maxBodyLines {
		scrollable = true
		maxScroll := total - maxBodyLines
		if st.Scroll < 0 {
			st.Scroll = 0
		}
		if st.Scroll > maxScroll {
			st.Scroll = maxScroll
		}
		end := min(total, st.Scroll+maxBodyLines)
		bodyLines = wrapped[st.Scroll:end]
		scrollNote = fmt.Sprintf("lines %d–%d/%d · Ctrl+↑/↓ or wheel", st.Scroll+1, end, total)
	} else {
		st.Scroll = 0
		bodyLines = wrapped
	}

	titleLeft := styleBrand.Render("⑂ /peer")
	if st.Title != "" {
		titleLeft += styleDim.Render(" · ") + styleDrawerTitle.Render(st.Title)
	}
	if lipgloss.Width(titleLeft) > innerW {
		titleLeft = truncateDisplay(titleLeft, innerW)
	}
	var titleHint string
	if st.Loading {
		titleHint = styleRunBadge.Render(spin + " working…")
	} else if scrollable {
		titleHint = styleDim.Render("Esc dismiss · Ctrl+↑/↓")
	} else {
		titleHint = styleDim.Render("Esc dismiss")
	}

	headerRow := "  " + titleLeft
	if gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleHint); gap >= 2 {
		headerRow = "  " + titleLeft + strings.Repeat(" ", gap) + titleHint
	} else if shortHint := styleDim.Render("Esc"); innerW-lipgloss.Width(titleLeft)-lipgloss.Width(shortHint) >= 2 {
		gap2 := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(shortHint)
		headerRow = "  " + titleLeft + strings.Repeat(" ", gap2) + shortHint
	}

	out := make([]string, 0, len(bodyLines)+3)
	out = append(out, headerRow)
	for _, bl := range bodyLines {
		if bl == "" {
			out = append(out, "")
		} else {
			out = append(out, "  "+bl)
		}
	}
	if scrollNote != "" {
		out = append(out, "  "+styleDim.Render(truncateDisplay(scrollNote, innerW)))
	}
	return out
}

type peerUpdateDoneMsg struct {
	seq      int
	peerName string
	resp     peer.UpdatePeerResponse
	err      error
}

type peerReloadIntent struct {
	execPath string
	version  string
	readyAt  time.Time
}

type peerTasksDoneMsg struct {
	seq      int
	peerName string
	tasks    []peer.PeerTaskSummary
	err      error
}

type remoteForkDoneMsg struct {
	peerName string
	resp     peer.ForkResponse
	err      error
}

type remotePullDoneMsg struct {
	peerName    string
	localBranch string
	hasChanges  bool
	err         error
}

type peerResolveDoneMsg struct {
	seq      int
	peerName string
	resp     peer.ResolveRepoResponse
	err      error
}

func (m *Model) peerResolveRepoCmd(seq int, peerName, cwd string) tea.Cmd {
	p, ok := m.resolvePeerRecord(peerName)
	return func() tea.Msg {
		if !ok {
			return peerResolveDoneMsg{seq: seq, peerName: peerName, err: fmt.Errorf("peer %q not found", peerName)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		pf, err := manager.PreflightFork(ctx, cwd)
		if err != nil || !pf.IsGitRepo {
			return peerResolveDoneMsg{seq: seq, peerName: peerName, err: err}
		}
		repoName := filepath.Base(pf.MainRepoRoot)
		resp, err := peer.NewClient().ResolveRepo(ctx, p, peer.ResolveRepoRequest{
			RepoName:   repoName,
			OriginURL:  pf.OriginURL,
			RootCommit: pf.RootCommit,
			BaseCommit: pf.BaseCommit,
		})
		return peerResolveDoneMsg{seq: seq, peerName: peerName, resp: resp, err: err}
	}
}

type cachedPeer struct {
	Name     string
	URL      string
	ViaRelay bool
	Version  string
}

type resolvedPeer struct {
	Record    store.PeerRecord
	ViaRelay  bool
	RelayInfo *remote.RelayPeerInfo
}

func (m *Model) liveRelayPeers() []remote.RelayPeerInfo {
	if m.remoteAgent != nil {
		return m.remoteAgent.RelayPeers()
	}
	return m.relayPeers
}

// mergedPeers combines live online relay peers (preferred when connected to an authenticated
// dxh server) with manually paired SQLite peers, deduplicated by lowercase peer name.
func (m *Model) mergedPeers() []resolvedPeer {
	var out []resolvedPeer
	seen := make(map[string]bool)

	for _, rp := range m.liveRelayPeers() {
		name := strings.ToLower(strings.TrimSpace(rp.Name))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		infoCopy := rp
		id := strings.TrimSpace(rp.PeerID)
		if id == "" {
			id = "relay:" + rp.TunnelID
		}
		out = append(out, resolvedPeer{
			Record: store.PeerRecord{
				ID:   id,
				Name: rp.Name,
				URL:  peer.FormatRelayPeerURL(rp.TunnelID),
			},
			ViaRelay:  true,
			RelayInfo: &infoCopy,
		})
	}

	if m.mgr != nil && m.mgr.Store() != nil {
		if peers, err := m.mgr.Store().ListPeers(); err == nil {
			for _, p := range peers {
				name := strings.ToLower(strings.TrimSpace(p.Name))
				if name == "" || seen[name] {
					continue
				}
				seen[name] = true
				out = append(out, resolvedPeer{
					Record:   p,
					ViaRelay: false,
				})
			}
		}
	}
	return out
}

func (m *Model) resolvePeerRecord(name string) (store.PeerRecord, bool) {
	want := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if want == "" {
		return store.PeerRecord{}, false
	}
	for _, rp := range m.mergedPeers() {
		if strings.ToLower(strings.TrimSpace(rp.Record.Name)) == want {
			return rp.Record, true
		}
	}
	return store.PeerRecord{}, false
}

func (m *Model) refreshCachedPeers() {
	merged := m.mergedPeers()
	out := make([]cachedPeer, 0, len(merged))
	for _, rp := range merged {
		ver := ""
		if rp.RelayInfo != nil {
			ver = strings.TrimPrefix(strings.TrimSpace(rp.RelayInfo.DXHVersion), "v")
		}
		out = append(out, cachedPeer{
			Name:     rp.Record.Name,
			URL:      rp.Record.URL,
			ViaRelay: rp.ViaRelay,
			Version:  ver,
		})
	}
	m.cachedPeers = out
}

func formatCachedPeerRoute(p cachedPeer) string {
	if p.ViaRelay {
		if p.Version != "" {
			return "via relay · v" + p.Version
		}
		return "via relay"
	}
	if p.URL == "" {
		return "inbound only"
	}
	return p.URL
}

// slashArgDropdown wraps slashArgDropdownState and dynamically injects registered peers
// for /fork (@peer, pull @peer) and /peer (ping/tasks/remove <peer>).
func (m *Model) slashArgDropdown(input string) (active bool, cmd slashCommand, argQuery string, opts []slashArgOption) {
	active, cmd, argQuery, opts = slashArgDropdownState(input)
	if active && cmd.Name == "subagents" {
		cmd.Details = m.subagentsHelpDetails(cmd.Details)
	}
	if !active || len(m.cachedPeers) == 0 {
		return active, cmd, argQuery, opts
	}

	switch cmd.Name {
	case "fork":
		if !strings.Contains(argQuery, " ") {
			q := strings.ToLower(strings.TrimSpace(argQuery))
			// Only show @peer suggestions when the first arg is empty or explicitly starts with "@",
			// so ordinary local prompt words (e.g. "/fork minimal") never hijack into a remote transfer.
			if q == "" || strings.HasPrefix(q, "@") {
				qNoAt := strings.TrimPrefix(q, "@")
				var peerOpts []slashArgOption
				for _, p := range m.cachedPeers {
					if p.URL == "" {
						continue
					}
					val := "@" + p.Name
					if qNoAt == "" || strings.HasPrefix(strings.ToLower(p.Name), qNoAt) || strings.Contains(strings.ToLower(p.Name), qNoAt) {
						peerOpts = append(peerOpts, slashArgOption{
							Value: val,
							Desc:  fmt.Sprintf("Fork session to peer (%s)", formatCachedPeerRoute(p)),
						})
					}
				}
				opts = append(peerOpts, opts...)
			}
			return true, cmd, argQuery, opts
		}
		// Second-token autocomplete for "/fork pull @<peer>"
		if strings.HasPrefix(strings.ToLower(argQuery), "pull ") {
			sub := argQuery[len("pull "):]
			if !strings.Contains(sub, " ") {
				q := strings.ToLower(strings.TrimSpace(sub))
				qNoAt := strings.TrimPrefix(q, "@")
				var pullOpts []slashArgOption
				for _, p := range m.cachedPeers {
					if p.URL == "" {
						continue
					}
					tok := "@" + p.Name
					if q == "" || strings.HasPrefix(strings.ToLower(tok), q) || strings.Contains(strings.ToLower(p.Name), qNoAt) {
						pullOpts = append(pullOpts, slashArgOption{
							Value: "pull " + tok,
							Desc:  fmt.Sprintf("Pull commits/WIP from %s (%s)", tok, formatCachedPeerRoute(p)),
						})
					}
				}
				return true, cmd, argQuery, pullOpts
			}
		}

	case "peer":
		lower := strings.ToLower(argQuery)
		for _, subCmd := range []string{"view", "ping", "tasks", "update", "remove"} {
			prefix := subCmd + " "
			if !strings.HasPrefix(lower, prefix) {
				continue
			}
			sub := argQuery[len(prefix):]
			if strings.Contains(sub, " ") {
				break
			}
			q := strings.ToLower(strings.TrimSpace(sub))
			var subOpts []slashArgOption
			for _, p := range m.cachedPeers {
				if (subCmd == "view" || subCmd == "ping" || subCmd == "tasks" || subCmd == "update") && p.URL == "" {
					continue
				}
				if q == "" || strings.HasPrefix(strings.ToLower(p.Name), q) || strings.Contains(strings.ToLower(p.Name), q) {
					subOpts = append(subOpts, slashArgOption{
						Value: subCmd + " " + p.Name,
						Desc:  formatCachedPeerRoute(p),
					})
				}
			}
			return true, cmd, argQuery, subOpts
		}
	}

	return active, cmd, argQuery, opts
}

const (
	settingPeerListenEnabled = "peer_listen_enabled"
	settingPeerLocalID       = "peer_local_id"
)

func (m *Model) localPeerIdentity() (peerID, peerName string) {
	if m.mgr != nil && m.mgr.Store() != nil {
		st := m.mgr.Store()
		if savedID, err := st.GetSetting(settingPeerLocalID); err == nil && strings.TrimSpace(savedID) != "" {
			peerID = strings.TrimSpace(savedID)
		} else if genID, err := peer.NewPeerID(); err == nil {
			peerID = genID
			_ = st.SetSetting(settingPeerLocalID, peerID)
		}
		if savedName, err := st.GetSetting("peer_name"); err == nil && peer.ValidPeerName(savedName) {
			peerName = savedName
		}
	}
	if peerName == "" {
		host, _ := os.Hostname()
		peerName = peer.SanitizePeerName(host)
		if m.mgr != nil && m.mgr.Store() != nil {
			_ = m.mgr.Store().SetSetting("peer_name", peerName)
		}
	}
	return peerID, peerName
}

// activePeerHandlerForRelay returns the peer.Server used to handle inbound relay-tunneled
// peer connections, reusing the direct TCP peerServer when running or lazily initializing
// an in-process relay-only peer.Server (no TCP port bound).
func (m *Model) activePeerHandlerForRelay() *peer.Server {
	m.peerServerMu.Lock()
	defer m.peerServerMu.Unlock()
	if m.peerServer != nil {
		return m.peerServer
	}
	if m.relayPeerServer != nil {
		return m.relayPeerServer
	}
	if !m.hasExclusiveLock || m.mgr == nil || m.mgr.Store() == nil {
		return nil
	}
	srv, err := peer.NewRelayServer(peer.ServerConfig{
		Store:    m.mgr.Store(),
		Manager:  m.mgr,
		OnUpdate: m.handleInboundPeerUpdate,
	})
	if err != nil {
		return nil
	}
	m.relayPeerServer = srv
	return srv
}

func (m *Model) stopRelayPeerServer() {
	m.peerServerMu.Lock()
	srv := m.relayPeerServer
	m.relayPeerServer = nil
	m.peerServerMu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// SetExclusiveLock records whether this process holds confirmed exclusive ownership of the SQLite lock.
// Only a confirmed lock holder may start (or auto-resume) the dedicated peer HTTP listener.
func (m *Model) SetExclusiveLock(confirmed bool) {
	m.peerServerMu.Lock()
	m.hasExclusiveLock = confirmed
	hasServer := m.peerServer != nil
	m.peerServerMu.Unlock()
	if confirmed && !hasServer && m.mgr != nil && m.mgr.Store() != nil {
		if enabled, err := m.mgr.Store().GetSetting(settingPeerListenEnabled); err == nil && enabled == "1" {
			_, _ = m.ensurePeerServer("")
		}
	}
}

func (m *Model) ensurePeerServer(listenAddr string) (*peer.Server, error) {
	m.peerServerMu.Lock()
	if m.peerServer != nil {
		srv := m.peerServer
		m.peerServerMu.Unlock()
		return srv, nil
	}
	if !m.hasExclusiveLock {
		m.peerServerMu.Unlock()
		return nil, fmt.Errorf("cannot start peer listener: another dxh instance holds the database lock")
	}
	m.peerServerMu.Unlock()

	srv, err := peer.StartServer(peer.ServerConfig{
		Store:      m.mgr.Store(),
		Manager:    m.mgr,
		ListenAddr: listenAddr,
		OnUpdate:   m.handleInboundPeerUpdate,
	})
	if err != nil {
		return nil, err
	}
	m.peerServerMu.Lock()
	if m.peerServer != nil {
		existing := m.peerServer
		m.peerServerMu.Unlock()
		_ = srv.Close()
		return existing, nil
	}
	m.peerServer = srv
	m.peerServerMu.Unlock()
	return srv, nil
}

func (m *Model) handleInboundPeerUpdate(ctx context.Context, req peer.UpdatePeerRequest) (peer.UpdatePeerResponse, error) {
	runner := m.updateRunner
	if runner == nil {
		return peer.UpdatePeerResponse{}, fmt.Errorf("self-update runner is not configured on this peer")
	}
	res, err := runner(ctx, UpdateOptions{
		Automatic:     true,
		CheckOnly:     req.CheckOnly,
		TargetVersion: strings.TrimSpace(req.TargetVersion),
	})
	if err != nil {
		return peer.UpdatePeerResponse{}, err
	}
	reloading := false
	if res.Updated && !req.CheckOnly {
		reloading = true
		m.peerReloadMu.Lock()
		m.pendingPeerReload = &peerReloadIntent{
			execPath: res.ExecutablePath,
			version:  res.LatestVersion,
			// Small grace period so the HTTP 200 JSON response flushes before reload closes the listener.
			readyAt: time.Now().Add(350 * time.Millisecond),
		}
		m.peerReloadMu.Unlock()
	}
	return peer.UpdatePeerResponse{
		PreviousVersion: res.CurrentVersion,
		LatestVersion:   res.LatestVersion,
		Updated:         res.Updated,
		UpToDate:        res.UpToDate,
		Reloading:       reloading,
	}, nil
}

func (m *Model) maybeHandlePeerReload(now time.Time) tea.Cmd {
	m.peerReloadMu.Lock()
	intent := m.pendingPeerReload
	if intent == nil || now.Before(intent.readyAt) {
		m.peerReloadMu.Unlock()
		return nil
	}
	m.pendingPeerReload = nil
	m.peerReloadMu.Unlock()

	m.pendingReloadPath = intent.execPath
	m.pendingReloadVer = intent.version
	if len(m.ongoingReloadItems()) > 0 {
		m.reloadWhenIdle = true
		m.setToastFor(fmt.Sprintf("↻ Peer update to v%s staged — will reload once ongoing sessions finish", strings.TrimPrefix(intent.version, "v")), 8*time.Second)
		return nil
	}
	_, cmd := m.performReload()
	return cmd
}

func (m *Model) updatePeerCmd(seq int, peerName string, req peer.UpdatePeerRequest) tea.Cmd {
	p, ok := m.resolvePeerRecord(peerName)
	return func() tea.Msg {
		if !ok {
			return peerUpdateDoneMsg{seq: seq, peerName: peerName, err: fmt.Errorf("peer %q not found", peerName)}
		}
		if p.URL == "" {
			return peerUpdateDoneMsg{seq: seq, peerName: peerName, err: fmt.Errorf("peer %q has no outbound URL", peerName)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		resp, err := peer.NewClient().Update(ctx, p, req)
		return peerUpdateDoneMsg{seq: seq, peerName: peerName, resp: resp, err: err}
	}
}

var _ sync.Mutex

func (m *Model) stopPeerServer() {
	m.peerServerMu.Lock()
	srv := m.peerServer
	m.peerServer = nil
	m.peerServerMu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

func (m *Model) handlePeerCommand(args string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(strings.TrimSpace(args))
	sub := "list"
	if len(fields) > 0 {
		sub = strings.ToLower(fields[0])
	}

	switch sub {
	case "list", "ls":
		merged := m.mergedPeers()
		var lines []string
		hubActive := m.remoteAgent != nil && m.remoteAgent.RelayPeerHubActive()
		if hubActive {
			liveCount := len(m.liveRelayPeers())
			lines = append(lines, styleToolOK.Render("●")+" "+styleMuted.Render("Relay hub active: ")+styleText.Render(fmt.Sprintf("%d online peer(s)", liveCount)))
		}
		if m.peerServer != nil {
			lines = append(lines, styleToolOK.Render("●")+" "+styleMuted.Render("Direct listener active: ")+styleBold.Render(m.peerServer.PeerName())+styleDim.Render(" · ")+styleText.Render(m.peerServer.AdvertisedBaseURL()))
		} else if !hubActive {
			lines = append(lines, styleDim.Render("○ No relay hub or direct listener · connect /remote-server <url>:<token> or run /peer listen"))
		}
		if len(merged) == 0 {
			lines = append(lines, styleMuted.Render("No peers available yet · connect hosts to the same dxh server (--host-token) or use /peer share"))
		} else {
			lines = append(lines, "")
			for _, rp := range merged {
				p := rp.Record
				if rp.ViaRelay {
					meta := "via relay"
					if rp.RelayInfo != nil && strings.TrimSpace(rp.RelayInfo.DXHVersion) != "" {
						meta += " · v" + strings.TrimPrefix(strings.TrimSpace(rp.RelayInfo.DXHVersion), "v")
					}
					if rp.RelayInfo != nil && len(rp.RelayInfo.Harnesses) > 0 {
						hs := make([]string, len(rp.RelayInfo.Harnesses))
						for i, h := range rp.RelayInfo.Harnesses {
							hs[i] = string(h)
						}
						meta += " · " + strings.Join(hs, ",")
					}
					lines = append(lines, styleToolOK.Render("●")+" "+styleBrand.Render("@"+p.Name)+"  "+styleMuted.Render(meta))
					continue
				}
				addr := p.URL
				if addr == "" {
					addr = "inbound-only"
				}
				meta := ""
				if !p.LastSeenAt.IsZero() {
					if age := relativeAge(p.LastSeenAt); age != "" {
						if age == "now" {
							meta = " · seen just now"
						} else {
							meta = " · seen " + age + " ago"
						}
					}
				}
				lines = append(lines, styleBrand.Render("@"+p.Name)+"  "+styleMuted.Render(addr)+styleDim.Render(meta))
			}
			lines = append(lines, styleDim.Render("Commands: /peer ping · /peer tasks <name> · /peer view <name> · /fork @<name>"))
		}
		m.showPeerCard(fmt.Sprintf("list (%d)", len(merged)), lines)
		return m, nil

	case "listen":
		if len(fields) > 1 && strings.EqualFold(fields[1], "off") {
			if !m.hasExclusiveLock {
				m.showPeerCardErr("listen", "Cannot stop peer listener: another dxh instance holds the database lock")
				return m, nil
			}
			m.stopPeerServer()
			_ = m.mgr.Store().SetSetting(settingPeerListenEnabled, "0")
			m.showPeerCard("listen", []string{styleDim.Render("○ Peer listener stopped (auto-start disabled)")})
			return m, nil
		}
		addr := ""
		if len(fields) > 1 {
			addr = fields[1]
		}
		srv, err := m.ensurePeerServer(addr)
		if err != nil {
			m.showPeerCardErr("listen", err.Error())
			return m, nil
		}
		_ = m.mgr.Store().SetSetting(settingPeerListenEnabled, "1")
		m.showPeerCard("listen", []string{
			styleToolOK.Render("●") + " " + styleText.Render("Peer listener active: ") + styleBold.Render(srv.PeerName()),
			styleMuted.Render("URL: ") + styleText.Render(srv.AdvertisedBaseURL()),
			styleDim.Render("Auto-start enabled · run /peer share to mint a 10m one-time invite"),
		})
		return m, nil

	case "share":
		srv, err := m.ensurePeerServer("")
		if err != nil {
			m.showPeerCardErr("share", err.Error())
			return m, nil
		}
		_ = m.mgr.Store().SetSetting(settingPeerListenEnabled, "1")
		uri, _, err := srv.MintInvite(peer.DefaultInviteTTL)
		if err != nil {
			m.showPeerCardErr("share", err.Error())
			return m, nil
		}
		copied := ""
		if clipboardWriter(uri) == nil {
			copied = " · copied to clipboard"
		}
		// Display only in user's TUI card — never injected into any agent session transcript.
		m.showPeerCard("share", []string{
			styleToolOK.Render("✓") + " " + styleText.Render("10m one-time invite") + styleDim.Render(copied),
			uri,
			styleDim.Render("On another machine run: /peer add <uri>"),
		})
		return m, nil

	case "add":
		if len(fields) < 2 {
			m.showPeerCardErr("add", "Usage: /peer add dxh-peer://<name>@<host>:<port>#<token>")
			return m, nil
		}
		rawURI := fields[1]
		inv, err := peer.ParseInviteURI(rawURI)
		if err != nil {
			m.showPeerCardErr("add", "Invalid invite URI: "+err.Error())
			return m, nil
		}
		seq := m.showPeerCardLoading("add", fmt.Sprintf("Pairing with @%s…", inv.Name))
		return m, m.pairPeerCmd(seq, inv)

	case "ping":
		name := ""
		if len(fields) > 1 {
			name = strings.TrimPrefix(fields[1], "@")
		}
		title := "ping"
		if name != "" {
			title = "ping · @" + name
		}
		seq := m.showPeerCardLoading(title, "Pinging peer(s)…")
		return m, m.pingPeersCmd(seq, name)

	case "view", "attach":
		if len(fields) < 2 {
			m.showPeerCardErr("view", "Usage: /peer view <peer-name> [task-id]")
			return m, nil
		}
		name := strings.TrimPrefix(fields[1], "@")
		taskID := ""
		if len(fields) > 2 {
			taskID = fields[2]
		}
		if m.peerCard != nil {
			m.peerCard.Visible = false
			m.peerCardSeq++
		}
		return m, m.enterPeerView(name, taskID)

	case "tasks":
		if len(fields) < 2 {
			m.showPeerCardErr("tasks", "Usage: /peer tasks <peer-name>")
			return m, nil
		}
		name := strings.TrimPrefix(fields[1], "@")
		seq := m.showPeerCardLoading("tasks · @"+name, fmt.Sprintf("Fetching tasks on @%s…", name))
		return m, m.listPeerTasksCmd(seq, name)

	case "update":
		if len(fields) < 2 {
			m.showPeerCardErr("update", "Usage: /peer update <peer-name> [vX.Y.Z|check|force]")
			return m, nil
		}
		name := strings.TrimPrefix(fields[1], "@")
		var req peer.UpdatePeerRequest
		for _, tok := range fields[2:] {
			switch strings.ToLower(tok) {
			case "check", "--check":
				req.CheckOnly = true
			case "force", "--force":
				req.Force = true
			default:
				req.TargetVersion = tok
			}
		}
		seq := m.showPeerCardLoading("update · @"+name, fmt.Sprintf("Updating @%s…", name))
		return m, m.updatePeerCmd(seq, name, req)

	case "remove", "rm", "delete":
		if len(fields) < 2 {
			m.showPeerCardErr("remove", "Usage: /peer remove <peer-name>")
			return m, nil
		}
		name := strings.TrimPrefix(fields[1], "@")
		ok, err := m.mgr.Store().DeletePeerByName(name)
		if err != nil {
			m.showPeerCardErr("remove", err.Error())
			return m, nil
		}
		if !ok {
			if rec, found := m.resolvePeerRecord(name); found && peer.IsRelayPeerURL(rec.URL) {
				m.showPeerCardErr("remove", fmt.Sprintf("@%s is a live relay peer (not stored locally) — it disappears automatically when it disconnects from the relay", rec.Name))
				return m, nil
			}
			m.showPeerCardErr("remove", fmt.Sprintf("Peer %q not found", name))
			return m, nil
		}
		m.refreshCachedPeers()
		m.showPeerCard("remove", []string{styleToolOK.Render("✓") + " " + styleText.Render(fmt.Sprintf("Removed & revoked @%s", name))})
		return m, nil

	default:
		m.showPeerCardErr("usage", "/peer [list|listen [addr|off]|share|add <uri>|ping [name]|tasks <name>|view <name> [id]|update <name>|remove <name>]")
		return m, nil
	}
}

func (m *Model) pairPeerCmd(seq int, inv peer.InviteURI) tea.Cmd {
	st := m.mgr.Store()
	srv := m.peerServer
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		callerName := ""
		if srv != nil {
			callerName = srv.PeerName()
		} else if saved, err := st.GetSetting("peer_name"); err == nil && peer.ValidPeerName(saved) {
			callerName = saved
		} else {
			h, _ := os.Hostname()
			callerName = peer.SanitizePeerName(h)
		}

		req := peer.PairRequest{
			CallerName:    callerName,
			CallerVersion: core.Version,
		}
		var localInboundHash string
		if srv != nil {
			if tok, err := core.RandomToken(32); err == nil {
				req.CallerURL = srv.AdvertisedBaseURL()
				req.CallerToken = tok
				localInboundHash = peer.TokenHash(tok)
			}
		}

		cl := peer.NewClient()
		resp, err := cl.Pair(ctx, inv, req)
		if err != nil {
			return peerPairDoneMsg{seq: seq, err: err}
		}

		peerID, err := peer.NewPeerID()
		if err != nil {
			return peerPairDoneMsg{seq: seq, err: err}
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
		if err := st.CreatePeer(rec); err != nil {
			return peerPairDoneMsg{seq: seq, err: err}
		}
		return peerPairDoneMsg{
			seq:          seq,
			peerName:     rec.Name,
			peerURL:      rec.URL,
			mutualPaired: resp.MutualPaired,
			dxhVersion:   resp.DXHVersion,
		}
	}
}

func (m *Model) pingPeersCmd(seq int, targetName string) tea.Cmd {
	st := m.mgr.Store()
	var targets []store.PeerRecord
	var notFoundErr error
	if targetName != "" {
		p, ok := m.resolvePeerRecord(targetName)
		if !ok {
			notFoundErr = fmt.Errorf("peer %q not found", targetName)
		} else {
			targets = append(targets, p)
		}
	} else {
		for _, rp := range m.mergedPeers() {
			targets = append(targets, rp.Record)
		}
	}
	return func() tea.Msg {
		if notFoundErr != nil {
			return peerPingDoneMsg{seq: seq, err: notFoundErr}
		}
		if len(targets) == 0 {
			return peerPingDoneMsg{seq: seq, summary: "No peers available to ping"}
		}
		results := peer.PingPeerList(st, targets, nil)
		parts := make([]string, len(results))
		for i, r := range results {
			via := ""
			if peer.IsRelayPeerURL(r.Peer.URL) {
				via = " via relay"
			}
			switch {
			case r.InboundOnly():
				parts[i] = "@" + r.Peer.Name + " (inbound-only)"
			case r.Err != nil:
				parts[i] = fmt.Sprintf("✗ @%s%s (%v)", r.Peer.Name, via, r.Err)
			default:
				parts[i] = fmt.Sprintf("✓ @%s v%s%s (%v)", r.Peer.Name, r.Version, via, r.Latency)
			}
		}
		return peerPingDoneMsg{seq: seq, summary: strings.Join(parts, " · "), lines: parts}
	}
}

func (m *Model) listPeerTasksCmd(seq int, peerName string) tea.Cmd {
	p, ok := m.resolvePeerRecord(peerName)
	return func() tea.Msg {
		if !ok {
			return peerTasksDoneMsg{seq: seq, peerName: peerName, err: fmt.Errorf("peer %q not found", peerName)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := peer.NewClient().ListTasks(ctx, p)
		if err != nil {
			return peerTasksDoneMsg{seq: seq, peerName: peerName, err: err}
		}
		return peerTasksDoneMsg{seq: seq, peerName: peerName, tasks: resp.Tasks}
	}
}

func (m *Model) remoteForkCmd(peerName, sourceTaskID string, sourceSession *discover.Session, cwd, name string, harness core.Harness, model, effort string, perm core.PermissionMode, carryContext bool, prompt, destMode, destPath string) tea.Cmd {
	mgr := m.mgr
	p, ok := m.resolvePeerRecord(peerName)
	return func() tea.Msg {
		if !ok {
			return remoteForkDoneMsg{peerName: peerName, err: fmt.Errorf("peer %q not found — connect both hosts to the same dxh server (--host-token) or register with /peer add", peerName)}
		}
		// Room for the peer's catch-up fetch (up to a minute) plus the upload.
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		resp, err := peer.ForkToPeer(ctx, mgr, p, manager.ForkRequest{
			SourceTaskID:   sourceTaskID,
			SourceSession:  sourceSession,
			Cwd:            cwd,
			Name:           name,
			Harness:        harness,
			Model:          model,
			Effort:         effort,
			PermissionMode: perm,
			CarryContext:   carryContext,
			Prompt:         prompt,
		}, destMode, destPath)
		if err != nil {
			return remoteForkDoneMsg{peerName: peerName, err: err}
		}
		return remoteForkDoneMsg{peerName: peerName, resp: resp}
	}
}

func (m *Model) remotePullCmd(peerName, remoteTaskID, localRepoDir string) tea.Cmd {
	p, ok := m.resolvePeerRecord(peerName)
	return func() tea.Msg {
		if !ok {
			return remotePullDoneMsg{peerName: peerName, err: fmt.Errorf("peer %q not found", peerName)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		bundlePath, _, hasChanges, err := peer.NewClient().ExportDelta(ctx, p, remoteTaskID, "")
		if err != nil {
			return remotePullDoneMsg{peerName: peerName, err: err}
		}
		if !hasChanges || bundlePath == "" {
			return remotePullDoneMsg{peerName: peerName, hasChanges: false}
		}
		defer os.Remove(bundlePath)
		branch, err := peer.FetchDeltaBundle(ctx, localRepoDir, bundlePath, peerName, remoteTaskID)
		if err != nil {
			return remotePullDoneMsg{peerName: peerName, err: err}
		}
		return remotePullDoneMsg{
			peerName:    peerName,
			localBranch: branch,
			hasChanges:  true,
		}
	}
}
