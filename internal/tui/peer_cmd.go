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

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
)

type peerPairDoneMsg struct {
	peerName     string
	peerURL      string
	mutualPaired bool
	dxhVersion   string
	err          error
}

type peerPingDoneMsg struct {
	summary string
	err     error
}

type peerUpdateDoneMsg struct {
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
	st := m.mgr.Store()
	return func() tea.Msg {
		p, err := st.GetPeerByName(peerName)
		if err != nil {
			return peerResolveDoneMsg{seq: seq, peerName: peerName, err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		pf, err := manager.PreflightFork(ctx, cwd)
		if err != nil || !pf.IsGitRepo {
			return peerResolveDoneMsg{seq: seq, peerName: peerName, err: err}
		}
		repoName := filepath.Base(pf.MainRepoRoot)
		resp, err := peer.NewClient().ResolveRepo(ctx, *p, peer.ResolveRepoRequest{
			RepoName:   repoName,
			OriginURL:  pf.OriginURL,
			RootCommit: pf.RootCommit,
			BaseCommit: pf.BaseCommit,
		})
		return peerResolveDoneMsg{seq: seq, peerName: peerName, resp: resp, err: err}
	}
}

type cachedPeer struct {
	Name string
	URL  string
}

func (m *Model) refreshCachedPeers() {
	if m.mgr == nil || m.mgr.Store() == nil {
		return
	}
	peers, err := m.mgr.Store().ListPeers()
	if err != nil {
		return
	}
	out := make([]cachedPeer, 0, len(peers))
	for _, p := range peers {
		out = append(out, cachedPeer{Name: p.Name, URL: p.URL})
	}
	m.cachedPeers = out
}

// slashArgDropdown wraps slashArgDropdownState and dynamically injects registered peers
// for /fork (@peer, pull @peer) and /peer (ping/tasks/remove <peer>).
func (m *Model) slashArgDropdown(input string) (active bool, cmd slashCommand, argQuery string, opts []slashArgOption) {
	active, cmd, argQuery, opts = slashArgDropdownState(input)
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
							Desc:  fmt.Sprintf("Fork session to peer (%s)", p.URL),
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
							Desc:  fmt.Sprintf("Pull commits/WIP from %s (%s)", tok, p.URL),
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
					desc := p.URL
					if desc == "" {
						desc = "inbound only"
					}
					subOpts = append(subOpts, slashArgOption{
						Value: subCmd + " " + p.Name,
						Desc:  desc,
					})
				}
			}
			return true, cmd, argQuery, subOpts
		}
	}

	return active, cmd, argQuery, opts
}

const settingPeerListenEnabled = "peer_listen_enabled"

// SetExclusiveLock records whether this process holds confirmed exclusive ownership of the SQLite lock.
// Only a confirmed lock holder may start (or auto-resume) the dedicated peer HTTP listener.
func (m *Model) SetExclusiveLock(confirmed bool) {
	m.hasExclusiveLock = confirmed
	if confirmed && m.peerServer == nil && m.mgr != nil && m.mgr.Store() != nil {
		if enabled, err := m.mgr.Store().GetSetting(settingPeerListenEnabled); err == nil && enabled == "1" {
			_, _ = m.ensurePeerServer("")
		}
	}
}

func (m *Model) ensurePeerServer(listenAddr string) (*peer.Server, error) {
	if m.peerServer != nil {
		return m.peerServer, nil
	}
	if !m.hasExclusiveLock {
		return nil, fmt.Errorf("cannot start peer listener: another dxh instance holds the database lock")
	}
	srv, err := peer.StartServer(peer.ServerConfig{
		Store:      m.mgr.Store(),
		Manager:    m.mgr,
		ListenAddr: listenAddr,
		OnUpdate:   m.handleInboundPeerUpdate,
	})
	if err != nil {
		return nil, err
	}
	m.peerServer = srv
	return srv, nil
}

func (m *Model) handleInboundPeerUpdate(ctx context.Context, req peer.UpdatePeerRequest) (peer.UpdatePeerResponse, error) {
	runner := m.updateRunner
	if runner == nil {
		return peer.UpdatePeerResponse{}, fmt.Errorf("self-update runner is not configured on this peer")
	}
	res, err := runner(ctx, UpdateOptions{
		CheckOnly:     req.CheckOnly,
		Force:         req.Force,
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

func (m *Model) updatePeerCmd(peerName string, req peer.UpdatePeerRequest) tea.Cmd {
	st := m.mgr.Store()
	return func() tea.Msg {
		p, err := st.GetPeerByName(peerName)
		if err != nil {
			return peerUpdateDoneMsg{peerName: peerName, err: fmt.Errorf("peer %q not found", peerName)}
		}
		if p.URL == "" {
			return peerUpdateDoneMsg{peerName: peerName, err: fmt.Errorf("peer %q has no outbound URL", peerName)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		resp, err := peer.NewClient().Update(ctx, *p, req)
		return peerUpdateDoneMsg{peerName: peerName, resp: resp, err: err}
	}
}

var _ sync.Mutex

func (m *Model) stopPeerServer() {
	if m.peerServer != nil {
		_ = m.peerServer.Close()
		m.peerServer = nil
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
		peers, err := m.mgr.Store().ListPeers()
		if err != nil {
			m.setErrorToast("Peer list error: " + err.Error())
			return m, nil
		}
		listenerInfo := "listener: off (/peer listen)"
		if m.peerServer != nil {
			listenerInfo = fmt.Sprintf("listening as %s at %s", m.peerServer.PeerName(), m.peerServer.AdvertisedBaseURL())
		}
		if len(peers) == 0 {
			m.setToast("⑂ No peers registered · " + listenerInfo)
			return m, nil
		}
		var names []string
		for _, p := range peers {
			names = append(names, "@"+p.Name)
		}
		m.setToast(fmt.Sprintf("⑂ Peers (%d): %s · %s", len(peers), strings.Join(names, ", "), listenerInfo))
		return m, nil

	case "listen":
		if len(fields) > 1 && strings.EqualFold(fields[1], "off") {
			if !m.hasExclusiveLock {
				m.setErrorToast("Cannot stop peer listener: another dxh instance holds the database lock")
				return m, nil
			}
			m.stopPeerServer()
			_ = m.mgr.Store().SetSetting(settingPeerListenEnabled, "0")
			m.setToast("⑂ Peer listener stopped (auto-start disabled)")
			return m, nil
		}
		addr := ""
		if len(fields) > 1 {
			addr = fields[1]
		}
		srv, err := m.ensurePeerServer(addr)
		if err != nil {
			m.setErrorToast("Peer listen error: " + err.Error())
			return m, nil
		}
		_ = m.mgr.Store().SetSetting(settingPeerListenEnabled, "1")
		m.setToast(fmt.Sprintf("⑂ Peer listener active: %s (%s)", srv.PeerName(), srv.AdvertisedBaseURL()))
		return m, nil

	case "share":
		srv, err := m.ensurePeerServer("")
		if err != nil {
			m.setErrorToast("Peer share error: " + err.Error())
			return m, nil
		}
		_ = m.mgr.Store().SetSetting(settingPeerListenEnabled, "1")
		uri, _, err := srv.MintInvite(peer.DefaultInviteTTL)
		if err != nil {
			m.setErrorToast("Mint invite error: " + err.Error())
			return m, nil
		}
		copied := ""
		if clipboardWriter(uri) == nil {
			copied = " (copied)"
		}
		// Display only in user's TUI toast/log — never injected into any agent session transcript.
		m.setToast(fmt.Sprintf("⑂ 10m one-time invite%s: %s", copied, uri))
		return m, nil

	case "add":
		if len(fields) < 2 {
			m.setErrorToast("Usage: /peer add dxh-peer://<name>@<host>:<port>#<token>")
			return m, nil
		}
		rawURI := fields[1]
		inv, err := peer.ParseInviteURI(rawURI)
		if err != nil {
			m.setErrorToast("Invalid invite URI: " + err.Error())
			return m, nil
		}
		m.setToast(fmt.Sprintf("⑂ Pairing with @%s…", inv.Name))
		return m, m.pairPeerCmd(inv)

	case "ping":
		name := ""
		if len(fields) > 1 {
			name = strings.TrimPrefix(fields[1], "@")
		}
		m.setToast("⑂ Pinging peer(s)…")
		return m, m.pingPeersCmd(name)

	case "view", "attach":
		if len(fields) < 2 {
			m.setErrorToast("Usage: /peer view <peer-name> [task-id]")
			return m, nil
		}
		name := strings.TrimPrefix(fields[1], "@")
		taskID := ""
		if len(fields) > 2 {
			taskID = fields[2]
		}
		return m, m.enterPeerView(name, taskID)

	case "tasks":
		if len(fields) < 2 {
			m.setErrorToast("Usage: /peer tasks <peer-name>")
			return m, nil
		}
		name := strings.TrimPrefix(fields[1], "@")
		m.setToast(fmt.Sprintf("⑂ Fetching tasks on @%s…", name))
		return m, m.listPeerTasksCmd(name)

	case "update":
		if len(fields) < 2 {
			m.setErrorToast("Usage: /peer update <peer-name> [vX.Y.Z|check|force]")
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
		m.setToast(fmt.Sprintf("⑂ Updating @%s…", name))
		return m, m.updatePeerCmd(name, req)

	case "remove", "rm", "delete":
		if len(fields) < 2 {
			m.setErrorToast("Usage: /peer remove <peer-name>")
			return m, nil
		}
		name := strings.TrimPrefix(fields[1], "@")
		ok, err := m.mgr.Store().DeletePeerByName(name)
		if err != nil {
			m.setErrorToast("Remove peer error: " + err.Error())
			return m, nil
		}
		if !ok {
			m.setErrorToast(fmt.Sprintf("Peer %q not found", name))
			return m, nil
		}
		m.refreshCachedPeers()
		m.setToast(fmt.Sprintf("⑂ Removed & revoked @%s", name))
		return m, nil

	default:
		m.setErrorToast("Usage: /peer [view <name> [id]|list|listen [addr|off]|share|add <uri>|ping [name]|tasks <name>|update <name>|remove <name>]")
		return m, nil
	}
}

func (m *Model) pairPeerCmd(inv peer.InviteURI) tea.Cmd {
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
			if tok, err := peer.RandomToken(32); err == nil {
				req.CallerURL = srv.AdvertisedBaseURL()
				req.CallerToken = tok
				localInboundHash = peer.TokenHash(tok)
			}
		}

		cl := peer.NewClient()
		resp, err := cl.Pair(ctx, inv, req)
		if err != nil {
			return peerPairDoneMsg{err: err}
		}

		peerID, err := peer.NewPeerID()
		if err != nil {
			return peerPairDoneMsg{err: err}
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
			return peerPairDoneMsg{err: err}
		}
		return peerPairDoneMsg{
			peerName:     rec.Name,
			peerURL:      rec.URL,
			mutualPaired: resp.MutualPaired,
			dxhVersion:   resp.DXHVersion,
		}
	}
}

func (m *Model) pingPeersCmd(targetName string) tea.Cmd {
	st := m.mgr.Store()
	return func() tea.Msg {
		var peers []store.PeerRecord
		if targetName != "" {
			p, err := st.GetPeerByName(targetName)
			if err != nil {
				return peerPingDoneMsg{err: fmt.Errorf("peer %q not found", targetName)}
			}
			peers = append(peers, *p)
		} else {
			var err error
			peers, err = st.ListPeers()
			if err != nil {
				return peerPingDoneMsg{err: err}
			}
		}
		if len(peers) == 0 {
			return peerPingDoneMsg{summary: "No registered peers to ping"}
		}
		cl := peer.NewClient()
		var parts []string
		for _, p := range peers {
			if p.URL == "" {
				parts = append(parts, "@"+p.Name+" (inbound-only)")
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			t0 := time.Now()
			info, err := cl.Info(ctx, p)
			cancel()
			if err != nil {
				parts = append(parts, fmt.Sprintf("✗ @%s (%v)", p.Name, err))
			} else {
				_ = st.TouchPeerLastSeen(p.ID, time.Now())
				parts = append(parts, fmt.Sprintf("✓ @%s v%s (%v)", p.Name, strings.TrimPrefix(info.DXHVersion, "v"), time.Since(t0).Round(time.Millisecond)))
			}
		}
		return peerPingDoneMsg{summary: strings.Join(parts, " · ")}
	}
}

func (m *Model) listPeerTasksCmd(peerName string) tea.Cmd {
	st := m.mgr.Store()
	return func() tea.Msg {
		p, err := st.GetPeerByName(peerName)
		if err != nil {
			return peerTasksDoneMsg{peerName: peerName, err: fmt.Errorf("peer %q not found", peerName)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := peer.NewClient().ListTasks(ctx, *p)
		if err != nil {
			return peerTasksDoneMsg{peerName: peerName, err: err}
		}
		return peerTasksDoneMsg{peerName: peerName, tasks: resp.Tasks}
	}
}

func (m *Model) remoteForkCmd(peerName, sourceTaskID string, sourceSession *discover.Session, cwd, name string, harness core.Harness, model, effort string, perm core.PermissionMode, carryContext bool, prompt, destMode, destPath string) tea.Cmd {
	mgr := m.mgr
	st := m.mgr.Store()
	return func() tea.Msg {
		p, err := st.GetPeerByName(peerName)
		if err != nil {
			return remoteForkDoneMsg{peerName: peerName, err: fmt.Errorf("peer %q not found — register it with /peer add", peerName)}
		}
		if p.URL == "" {
			return remoteForkDoneMsg{peerName: peerName, err: fmt.Errorf("peer %q has no outbound URL", peerName)}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		var (
			srcName, srcModel, srcEffort string
			srcHarness                   core.Harness
			srcPerm                      core.PermissionMode
			timeline                     []manager.TimelineItem
		)
		if sourceTaskID != "" {
			if snap, ok := mgr.Snapshot(sourceTaskID); ok {
				if snap.Task.State == core.StateRunning {
					return remoteForkDoneMsg{peerName: peerName, err: fmt.Errorf("source session is running — wait for the turn to finish before remote forking")}
				}
				srcName = snap.Task.Name
				srcHarness = snap.Task.ActiveHarness
				srcModel = snap.Task.Model
				srcEffort = snap.Task.Effort
				srcPerm = snap.Task.PermissionMode
				cwd = snap.Task.Cwd
				timeline = snap.Timeline
				if carryContext && snap.NativeID != "" {
					// Hydrate full native transcript when in-memory timeline has few turns.
					convTurns := 0
					for _, it := range timeline {
						if (it.Kind == "user" || it.Kind == "assistant") && strings.TrimSpace(it.Text) != "" {
							convTurns++
						}
					}
					if convTurns < 4 {
						s := discover.Session{
							Harness:    snap.Task.ActiveHarness,
							SessionID:  snap.NativeID,
							Cwd:        snap.Task.Cwd,
							Transcript: discover.LocateTranscript(snap.Task.ActiveHarness, snap.NativeID),
						}
						if hist := discover.HydrateHistory(ctx, s, 120); len(hist) > 0 {
							var hydrated []manager.TimelineItem
							for _, hm := range hist {
								if hm.Role == "user" || hm.Role == "assistant" {
									hydrated = append(hydrated, manager.TimelineItem{
										Kind:      hm.Role,
										Harness:   snap.Task.ActiveHarness,
										Text:      hm.Text,
										Timestamp: hm.Timestamp,
									})
								}
							}
							if len(hydrated) > convTurns {
								timeline = hydrated
							}
						}
					}
				}
			}
		} else if sourceSession != nil {
			s := *sourceSession
			srcName = strings.TrimSpace(s.Title)
			srcHarness = s.Harness
			srcModel = strings.TrimSpace(s.Model)
			srcEffort = strings.TrimSpace(s.Effort)
			if s.Cwd != "" {
				cwd = s.Cwd
			}
			if carryContext {
				if s.Transcript == "" {
					s.Transcript = discover.LocateTranscript(s.Harness, s.SessionID)
				}
				if hist := discover.HydrateHistory(ctx, s, 120); len(hist) > 0 {
					for _, hm := range hist {
						if hm.Role == "user" || hm.Role == "assistant" {
							timeline = append(timeline, manager.TimelineItem{
								Kind:      hm.Role,
								Harness:   s.Harness,
								Text:      hm.Text,
								Timestamp: hm.Timestamp,
							})
						}
					}
				}
			}
		}
		if harness == "" {
			harness = srcHarness
		}
		if harness == "" {
			harness = core.HarnessAgy
		}
		if model == "" && harness == srcHarness {
			model = srcModel
			if effort == "" {
				effort = srcEffort
			}
		}
		if perm == "" {
			perm = srcPerm
		}
		if perm == "" {
			perm = core.PermAuto
		}
		if name == "" {
			if srcName != "" {
				name = "fork: " + srcName
			} else {
				name = filepath.Base(cwd)
			}
		}

		// Exclude untracked likely-secret files (.env*, *.pem, *.key, etc.) from remote transfers by default.
		gitSnap, err := manager.SnapshotRepoState(ctx, cwd, manager.SnapshotOptions{ExcludeSecrets: true})
		if err != nil {
			return remoteForkDoneMsg{peerName: peerName, err: err}
		}

		repoName := filepath.Base(gitSnap.MainRepoRoot)
		cl := peer.NewClient()
		resolved, err := cl.ResolveRepo(ctx, *p, peer.ResolveRepoRequest{
			RepoName:   repoName,
			OriginURL:  gitSnap.OriginURL,
			RootCommit: gitSnap.RootCommit,
			BaseCommit: gitSnap.BaseCommit,
		})
		if err != nil {
			return remoteForkDoneMsg{peerName: peerName, err: fmt.Errorf("resolve repo on @%s: %w", peerName, err)}
		}

		if destMode == "" {
			destMode = "isolated"
		}
		peerHasBase := false
		switch destMode {
		case "isolated":
			peerHasBase = resolved.IsolatedHasBase
		case "existing":
			for _, m := range resolved.Matches {
				if m.Path == destPath {
					peerHasBase = m.HasBase
					break
				}
			}
		}

		forkTok, _ := peer.RandomToken(12)
		forkID := "fk_" + forkTok
		bundleRes, err := peer.CreateForkBundle(ctx, gitSnap, forkID, peerHasBase)
		if err != nil {
			return remoteForkDoneMsg{peerName: peerName, err: err}
		}
		if bundleRes.Path != "" {
			defer os.Remove(bundleRes.Path)
		}

		origin := core.ForkedFrom{
			SourceCwd:      cwd,
			SourceRelDir:   gitSnap.RelDir,
			SourceRepo:     repoName,
			OriginURL:      gitSnap.OriginURL,
			SourceBranch:   gitSnap.Branch,
			BaseCommit:     gitSnap.BaseCommit,
			WIPCommit:      gitSnap.WIPCommit,
			SourceTaskID:   sourceTaskID,
			SourceTaskName: srcName,
			ForkID:         forkID,
			ForkedAt:       time.Now(),
		}

		handoff := ""
		var history []core.ForkHistoryItem
		if carryContext {
			history = manager.ExtractForkHistory(timeline, gitSnap.WorktreeTop, ".", 30)
			handoff = manager.BuildForkHandoff(manager.ForkHandoffInput{
				TaskName:    srcName,
				From:        srcHarness,
				Origin:      &origin,
				SourceTop:   gitSnap.WorktreeTop,
				TargetTop:   ".", // relative on remote; receiver adds its own concrete boundary notice
				TargetCwd:   ".",
				DiffStat:    gitSnap.DiffStat,
				Timeline:    timeline,
				HasWorktree: true,
			})
		}

		fb := core.ForkBundle{
			Version:        core.ForkBundleVersion,
			ForkID:         forkID,
			RepoName:       repoName,
			OriginURL:      gitSnap.OriginURL,
			RootCommit:     gitSnap.RootCommit,
			BaseCommit:     gitSnap.BaseCommit,
			WIPCommit:      gitSnap.WIPCommit,
			HasDirtyWIP:    gitSnap.HasDirtyWIP,
			BundleMode:     bundleRes.Mode,
			Branch:         gitSnap.Branch,
			RelDir:         gitSnap.RelDir,
			TargetBranch:   "dxh/fork-" + name,
			DestMode:       destMode,
			DestPath:       destPath,
			Title:          name,
			HandoffContext: handoff,
			History:        history,
			Prompt:         prompt,
			Harness:        harness,
			Model:          model,
			Effort:         effort,
			PermissionMode: perm,
			Origin:         origin,
		}

		resp, err := cl.SendFork(ctx, *p, fb, bundleRes.Path)
		if err != nil {
			return remoteForkDoneMsg{peerName: peerName, err: err}
		}
		return remoteForkDoneMsg{peerName: peerName, resp: resp}
	}
}

func (m *Model) remotePullCmd(peerName, remoteTaskID, localRepoDir string) tea.Cmd {
	st := m.mgr.Store()
	return func() tea.Msg {
		p, err := st.GetPeerByName(peerName)
		if err != nil {
			return remotePullDoneMsg{peerName: peerName, err: fmt.Errorf("peer %q not found", peerName)}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		bundlePath, _, hasChanges, err := peer.NewClient().ExportDelta(ctx, *p, remoteTaskID, "")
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
