package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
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
		wrapped = []string{renderSpinner(spin, "peer") + " " + styleMuted.Render(truncateDisplay(msg, max(8, innerW-pixelSpinWidth-1)))}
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
		titleHint = renderSpinner(spin, "peer") + styleRunBadge.Render(" working…")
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
	peerID   string
	peerURL  string
	resp     peer.ResolveRepoResponse
	err      error
}

func (m *Model) peerResolveRepoCmd(seq int, target backend.PeerRef, cwd string) tea.Cmd {
	mgr := m.local()
	return func() tea.Msg {
		res, err := mgr.PeerResolveRepo(target, cwd)
		if res.PeerName == "" {
			res.PeerName, res.PeerID, res.PeerURL = target.Name, target.ID, target.URL
		}
		return peerResolveDoneMsg{seq: seq, peerName: res.PeerName, peerID: res.PeerID, peerURL: res.PeerURL, resp: res.Repo, err: err}
	}
}

func stripTerminalControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}

type cachedPeer struct {
	Name     string
	URL      string
	ViaRelay bool
	Version  string
}

// peerEntries is the peer list as the session owner sees it.
func (m *Model) peerEntries() []backend.PeerEntry {
	if m.local() == nil {
		return nil
	}
	return m.local().PeerEntries()
}

func (m *Model) resolvePeerEntry(name string) (backend.PeerEntry, bool) {
	want := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if want == "" {
		return backend.PeerEntry{}, false
	}
	for _, e := range m.peerEntries() {
		if strings.ToLower(strings.TrimSpace(e.Name)) == want {
			return e, true
		}
	}
	return backend.PeerEntry{}, false
}

// refreshCachedPeers re-reads the peer list for the slash-command dropdown, which can't wait on
// the session owner while you type.
func (m *Model) refreshCachedPeers() {
	entries := m.peerEntries()
	out := make([]cachedPeer, 0, len(entries))
	for _, e := range entries {
		out = append(out, cachedPeer{Name: e.Name, URL: e.URL, ViaRelay: e.ViaRelay, Version: e.Version})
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

// maybeHandlePeerReload reloads onto a binary a peer just installed here (/peer update run on
// another machine), once the session owner has answered that peer.
func (m *Model) maybeHandlePeerReload() tea.Cmd {
	if m.mgr == nil {
		return nil
	}
	now := m.currentNow()
	if !m.lastReloadPoll.IsZero() && now.Sub(m.lastReloadPoll) < time.Second {
		return nil
	}
	m.lastReloadPoll = now
	req, ok := m.local().TakeReloadRequest()
	if !ok {
		return nil
	}
	m.pendingReloadPath = req.ExecPath
	m.pendingReloadVer = req.Version
	if len(m.ongoingReloadItems()) > 0 {
		m.reloadWhenIdle = true
		m.setToastFor(fmt.Sprintf("↻ Peer update to v%s staged — will reload once ongoing sessions finish", strings.TrimPrefix(req.Version, "v")), 8*time.Second)
		return nil
	}
	_, cmd := m.performReload()
	return cmd
}

func (m *Model) updatePeerCmd(seq int, peerName string, req peer.UpdatePeerRequest) tea.Cmd {
	mgr := m.local()
	return func() tea.Msg {
		resp, err := mgr.PeerUpdate(peerName, req)
		return peerUpdateDoneMsg{seq: seq, peerName: peerName, resp: resp, err: err}
	}
}

func (m *Model) updatePeerLatestCmd(seq int, peerName string) tea.Cmd {
	return m.updatePeerCmd(seq, peerName, peer.UpdatePeerRequest{})
}

func (m *Model) pairPeerInviteURI(seq int, rawURI string) (string, tea.Cmd, error) {
	inv, err := peer.ParseInviteURI(rawURI)
	if err != nil {
		return "", nil, err
	}
	return inv.Name, m.pairPeerCmd(seq, inv), nil
}

// upperFirst capitalises an error message for a card.
func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func (m *Model) handlePeerCommand(args string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(strings.TrimSpace(args))
	sub := "list"
	if len(fields) > 0 {
		sub = strings.ToLower(fields[0])
	}
	if m.mgr == nil {
		m.showPeerCardErr(sub, "No session owner to run peers")
		return m, nil
	}

	switch sub {
	case "list", "ls":
		merged := m.peerEntries()
		var lines []string
		rs := m.local().RemoteState()
		hubActive := rs.Running && rs.HubActive
		if hubActive {
			lines = append(lines, styleToolOK.Render("●")+" "+styleMuted.Render("Relay hub active: ")+styleText.Render(fmt.Sprintf("%d online peer(s)", len(rs.Peers))))
		}
		if ls := m.local().PeerListener(); ls.Running {
			lines = append(lines, styleToolOK.Render("●")+" "+styleMuted.Render("Direct listener active: ")+styleBold.Render(ls.Name)+styleDim.Render(" · ")+styleText.Render(ls.URL))
		} else if !hubActive {
			lines = append(lines, styleDim.Render("○ No relay hub or direct listener · connect /remote <host>:<token> or run /peer listen"))
		}
		if hubActive && rs.Status.DeviceRevision > 0 {
			lines = append(lines, styleMuted.Render(fmt.Sprintf("Linked from your phone · %d computers · revision %d", len(rs.Status.Members), rs.Status.DeviceRevision)))
			for _, member := range rs.Status.Members {
				if !member.Online {
					lines = append(lines, styleDim.Render("○ "+stripTerminalControl(member.Name)+" · offline"))
				}
			}
		}
		if len(merged) == 0 && rs.Status.DeviceRevision > 0 {
			lines = append(lines, styleMuted.Render("Add computers in Hosts on your phone"))
		} else if len(merged) == 0 {
			lines = append(lines, styleMuted.Render("No peers available yet · start dxh relay with --host-token --peer-hub or use /peer share"))
		} else {
			lines = append(lines, "")
			for _, p := range merged {
				if p.ViaRelay {
					meta := "via relay"
					if p.Version != "" {
						meta += " · v" + p.Version
					}
					if len(p.Harnesses) > 0 {
						hs := make([]string, 0, len(p.Harnesses))
						for _, h := range p.Harnesses {
							hs = append(hs, string(h))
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
				if p.StorageName != "" && !strings.EqualFold(p.StorageName, p.Name) {
					meta += " · direct (saved as @" + stripTerminalControl(p.StorageName) + ")"
				}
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
			if err := m.local().PeerStopListen(); err != nil {
				m.showPeerCardErr("listen", upperFirst(err.Error()))
				return m, nil
			}
			m.showPeerCard("listen", []string{styleDim.Render("○ Peer listener stopped (auto-start disabled)")})
			return m, nil
		}
		addr := ""
		if len(fields) > 1 {
			addr = fields[1]
		}
		ls, err := m.local().PeerListen(addr)
		if err != nil {
			m.showPeerCardErr("listen", upperFirst(err.Error()))
			return m, nil
		}
		m.showPeerCard("listen", []string{
			styleToolOK.Render("●") + " " + styleText.Render("Peer listener active: ") + styleBold.Render(ls.Name),
			styleMuted.Render("URL: ") + styleText.Render(ls.URL),
			styleDim.Render("Auto-start enabled · run /peer share to mint a 10m one-time invite"),
		})
		return m, nil

	case "share":
		uri, _, err := m.local().PeerInvite()
		if err != nil {
			m.showPeerCardErr("share", upperFirst(err.Error()))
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
		return m, m.attachRemoteHost(backend.PeerRef{Name: name}, taskID, "", false, m.mode == modeChat)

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
		if entry, found := m.resolvePeerEntry(name); found {
			if entry.ViaRelay {
				// Avoid silently deleting a shadowed direct SQLite row when the user named the live relay peer.
				if entry.ShadowsDirect {
					m.showPeerCardErr("remove", fmt.Sprintf("@%s is a live relay peer; to delete the saved direct pairing instead, run /peer remove %s-direct", entry.Name, entry.Name))
					return m, nil
				}
				m.showPeerCardErr("remove", fmt.Sprintf("@%s is a live relay peer (not stored locally) — it disappears automatically when it disconnects from the relay", entry.Name))
				return m, nil
			}
			if entry.StorageName != "" {
				name = entry.StorageName
			}
		}
		ok, err := m.local().PeerDelete(name)
		if err != nil {
			m.showPeerCardErr("remove", err.Error())
			return m, nil
		}
		if !ok {
			m.showPeerCardErr("remove", fmt.Sprintf("Peer %q not found", name))
			return m, nil
		}
		m.refreshCachedPeers()
		m.showPeerCard("remove", []string{styleToolOK.Render("✓") + " " + styleText.Render(fmt.Sprintf("Removed & revoked direct peer @%s", name))})
		return m, nil

	default:
		m.showPeerCardErr("usage", "/peer [list|listen [addr|off]|share|add <uri>|ping [name]|tasks <name>|view <name> [id]|update <name>|remove <name>]")
		return m, nil
	}
}

func (m *Model) pairPeerCmd(seq int, inv peer.InviteURI) tea.Cmd {
	mgr := m.local()
	return func() tea.Msg {
		res, err := mgr.PeerPair(inv)
		if err != nil {
			return peerPairDoneMsg{seq: seq, err: err}
		}
		return peerPairDoneMsg{
			seq:          seq,
			peerName:     res.PeerName,
			peerURL:      res.PeerURL,
			mutualPaired: res.MutualPaired,
			dxhVersion:   res.DXHVersion,
		}
	}
}

func (m *Model) pingPeersCmd(seq int, targetName string) tea.Cmd {
	mgr := m.local()
	return func() tea.Msg {
		results, err := mgr.PeerPing(targetName)
		if err != nil {
			return peerPingDoneMsg{seq: seq, err: err}
		}
		if len(results) == 0 {
			return peerPingDoneMsg{seq: seq, summary: "No peers available to ping"}
		}
		parts := make([]string, len(results))
		for i, r := range results {
			via := ""
			if r.ViaRelay {
				via = " via relay"
			}
			switch {
			case r.InboundOnly:
				parts[i] = "@" + r.Name + " (inbound-only)"
			case r.Err != "":
				parts[i] = fmt.Sprintf("✗ @%s%s (%s)", r.Name, via, r.Err)
			default:
				parts[i] = fmt.Sprintf("✓ @%s v%s%s (%v)", r.Name, r.Version, via, r.Latency)
			}
		}
		return peerPingDoneMsg{seq: seq, summary: strings.Join(parts, " · "), lines: parts}
	}
}

func (m *Model) listPeerTasksCmd(seq int, peerName string) tea.Cmd {
	mgr := m.local()
	return func() tea.Msg {
		tasks, err := mgr.PeerTasks(peerName)
		if err != nil {
			return peerTasksDoneMsg{seq: seq, peerName: peerName, err: err}
		}
		return peerTasksDoneMsg{seq: seq, peerName: peerName, tasks: tasks}
	}
}

// remoteForkCmd forks a session to a peer. target is a name typed in /fork @name, or the peer
// picked in the /fork modal (pinned, so the fork never lands on a peer that took its name since).
func (m *Model) remoteForkCmd(target backend.PeerRef, sourceTaskID string, sourceSession *discover.Session, cwd, name string, harness core.Harness, model, effort string, perm core.PermissionMode, carryContext bool, prompt, destMode, destPath string) tea.Cmd {
	mgr := m.local()
	return func() tea.Msg {
		resp, err := mgr.PeerFork(target, manager.ForkRequest{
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
			return remoteForkDoneMsg{peerName: target.Name, err: err}
		}
		return remoteForkDoneMsg{peerName: target.Name, resp: resp}
	}
}

func (m *Model) remotePullCmd(peerName, remoteTaskID, localRepoDir string) tea.Cmd {
	mgr := m.local()
	return func() tea.Msg {
		branch, hasChanges, err := mgr.PeerPull(peerName, remoteTaskID, localRepoDir)
		if err != nil {
			return remotePullDoneMsg{peerName: peerName, err: err}
		}
		return remotePullDoneMsg{peerName: peerName, localBranch: branch, hasChanges: hasChanges}
	}
}
