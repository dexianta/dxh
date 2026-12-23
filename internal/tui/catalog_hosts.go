package tui

import (
	"context"
	"fmt"
	"hash/fnv"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
)

const (
	localCatalogHost    = "local"
	remoteFolderPrefix  = "peer-folder:"
	hostPickerActionSeq = -1
)

type hostPickerActionKind int

const (
	hostActionNone hostPickerActionKind = iota
	hostActionAdd
	hostActionRemove
	hostActionShare
)

type hostPickerState struct {
	explicit    bool // opened explicitly via M: stay open even when 0 remote hosts remain
	kind        hostPickerActionKind
	input       []rune
	targetName  string
	storageName string
	shareURI    string
	shareCopied bool
	busyMsg     string
	notice      string
	errMsg      string
}

func (s *hostPickerState) clearSubPanel() {
	s.kind = hostActionNone
	s.input = nil
	s.targetName = ""
	s.storageName = ""
	s.shareURI = ""
	s.shareCopied = false
}

func (s *hostPickerState) reset() {
	*s = hostPickerState{}
}

type catalogHost struct {
	ref           backend.PeerRef
	online        bool
	failed        bool
	viaRelay      bool
	shadowsDirect bool
	storageName   string
	version       string
	tasks         []backend.PeerCatalogSession
}

type catalogHostResult struct {
	ref     backend.PeerRef
	tasks   []backend.PeerCatalogSession
	version string
	err     error
}

type catalogHostsLoadedMsg struct {
	generation     uint64
	localServerVer string
	results        []catalogHostResult
}

func catalogPeerKey(ref backend.PeerRef) string {
	if ref.ID != "" {
		return ref.ID
	}
	return ref.URL
}

// Keep a host's color stable across catalog refreshes and sorting.
func catalogHostColor(id string) lipgloss.AdaptiveColor {
	palette := [...]lipgloss.AdaptiveColor{colorAccent, colorCmd, colorAgy, colorGreen, colorAmber}
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return palette[h.Sum32()%uint32(len(palette))]
}

// Keep offline workspace members in the list. An identity that leaves the
// workspace (or a saved peer that is forgotten) loses its cached rows.
func (m *Model) refreshCatalogHosts(force bool) tea.Cmd {
	if m.local() == nil || m.scopeDir != "" {
		return nil
	}
	if !force && (m.catalogHostsLoading || time.Since(m.catalogHostsChecked) < 15*time.Second) {
		return nil
	}
	before := m.selectedCatalogKey()
	remote := m.local().RemoteState()
	if remote.Status.ServerURL != m.catalogRelay {
		clear(m.catalogHosts)
		m.catalogRelay = remote.Status.ServerURL
	}
	next := make(map[string]catalogHost)
	if remote.HubActive && remote.Status.DeviceRevision > 0 {
		for _, member := range remote.Status.Members {
			if member.ID == remote.Status.TunnelID {
				continue
			}
			ref := backend.PeerRef{ID: "relay:" + member.ID, Name: stripTerminalControl(member.Name)}
			key := catalogPeerKey(ref)
			old := m.catalogHosts[key]
			ref.URL = old.ref.URL
			next[key] = catalogHost{ref: ref, viaRelay: true, tasks: old.tasks}
		}
	}
	if force {
		m.refreshLocalHostSummary()
	}
	var targets []backend.PeerRef
	var targetVersions []string
	for _, entry := range m.peerEntries() {
		if entry.URL == "" {
			continue
		}
		ref := entry.Ref()
		key := catalogPeerKey(ref)
		old := m.catalogHosts[key]
		host := catalogHost{
			ref:           ref,
			online:        true,
			viaRelay:      entry.ViaRelay,
			shadowsDirect: entry.ShadowsDirect,
			storageName:   entry.StorageName,
			version:       entry.Version,
		}
		if !force && old.ref.URL == ref.URL {
			host.tasks, host.failed = old.tasks, old.failed
			if host.version == "" {
				host.version = old.version
			}
		}
		next[key] = host
		targets = append(targets, ref)
		targetVersions = append(targetVersions, host.version)
	}
	highlight := ""
	if m.catalogHostPicker {
		choices := m.catalogHostChoices()
		highlight = choices[min(m.catalogHostCursor, len(choices)-1)]
	}
	m.catalogHosts = next
	if m.catalogHostFilter != "" && m.catalogHostFilter != localCatalogHost {
		if _, ok := next[m.catalogHostFilter]; !ok {
			m.catalogHostFilter = ""
			m.catalogHostChosen = false
			m.catalogFolder = ""
		}
	}
	if len(next) == 0 {
		if !m.hostPicker.explicit {
			m.catalogHostPicker = false
		} else if m.catalogHostPicker {
			m.catalogHostCursor = 0
		}
		m.catalogHostChosen = false
		m.catalogHostFilter = ""
	} else if m.catalogHostPicker {
		m.catalogHostCursor = max(0, slices.Index(m.catalogHostChoices(), highlight))
	} else if !m.catalogHostChosen && m.mode == modeCatalog {
		m.openCatalogHostPicker()
	}
	m.restoreCatalogKey(before)
	m.catalogHostsChecked = time.Now()
	m.catalogHostsGeneration++
	gen := m.catalogHostsGeneration
	m.catalogHostsLoading = len(targets) > 0
	if m.catalogHostsCancel != nil {
		m.catalogHostsCancel()
		m.catalogHostsCancel = nil
	}
	if len(targets) == 0 {
		return nil
	}
	mgr := m.local()
	srvCtrl := m.serverCtrl
	ctx, cancel := context.WithCancel(context.Background())
	m.catalogHostsCancel = cancel
	return func() tea.Msg {
		defer cancel()
		localServerVer := ""
		if srvCtrl != nil && srvCtrl.Status != nil {
			sCtx, sStop := context.WithTimeout(ctx, 500*time.Millisecond)
			if st, err := srvCtrl.Status(sCtx); err == nil && strings.TrimSpace(st.Version) != "" {
				localServerVer = strings.TrimPrefix(strings.TrimSpace(st.Version), "v")
			}
			sStop()
		}
		results := make([]catalogHostResult, len(targets))
		work := make(chan int, len(targets))
		for i := range targets {
			work <- i
		}
		close(work)
		var workers sync.WaitGroup
		for range min(len(targets), 4) {
			workers.Go(func() {
				for i := range work {
					timeout, stop := context.WithTimeout(ctx, 4*time.Second)
					tasks, err := mgr.PeerCatalog(timeout, targets[i])
					stop()
					ver := targetVersions[i]
					if err == nil && ver == "" && targets[i].Name != "" {
						// Direct peers don't advertise a relay roster version; fetch it via PeerPing.
						if pings, pErr := mgr.PeerPing(targets[i].Name); pErr == nil {
							for _, pr := range pings {
								if pr.Err == "" && strings.TrimSpace(pr.Version) != "" {
									ver = strings.TrimPrefix(strings.TrimSpace(pr.Version), "v")
									break
								}
							}
						}
					}
					results[i] = catalogHostResult{ref: targets[i], tasks: tasks, version: ver, err: err}
				}
			})
		}
		workers.Wait()
		return catalogHostsLoadedMsg{generation: gen, localServerVer: localServerVer, results: results}
	}
}

func (m *Model) receiveCatalogHosts(msg catalogHostsLoadedMsg) {
	if msg.generation != m.catalogHostsGeneration {
		return
	}
	key := m.selectedCatalogKey()
	m.catalogHostsLoading = false
	m.catalogHostsCancel = nil
	if msg.localServerVer != "" {
		m.catalogLocalServerVer = msg.localServerVer
	}
	if m.catalogHostPicker {
		m.refreshLocalHostSummary()
	}
	for _, result := range msg.results {
		id := catalogPeerKey(result.ref)
		host, ok := m.catalogHosts[id]
		if !ok || host.ref != result.ref {
			continue
		}
		host.failed = result.err != nil
		if result.err == nil {
			host.tasks = result.tasks
			if result.version != "" {
				host.version = result.version
			}
		}
		m.catalogHosts[id] = host
	}
	m.restoreCatalogKey(key)
}

func (m *Model) selectedCatalogKey() string {
	if m.mode != modeCatalog || m.catalogHostPicker || len(m.catalogHosts) == 0 {
		return ""
	}
	_, _, rows := m.buildCatalog()
	if m.catalogCursor >= 0 && m.catalogCursor < len(rows) {
		return rows[m.catalogCursor].SessionKey
	}
	return ""
}

func (m *Model) restoreCatalogKey(key string) {
	if key == "" || m.mode != modeCatalog {
		return
	}
	_, _, rows := m.buildCatalog()
	for i, entry := range rows {
		if entry.SessionKey == key {
			m.catalogCursor = i
			return
		}
	}
	m.catalogCursor = min(m.catalogCursor, max(0, len(rows)-1))
}

func (m *Model) remoteCatalogEntries() []catalogEntry {
	var rows []catalogEntry
	for _, host := range m.catalogHosts {
		for _, task := range host.tasks {
			if task.TaskID == "" {
				continue
			}
			offline := !host.online || host.failed
			title := stripTerminalControl(task.Name)
			if title == "" {
				title = "Untitled session"
			}
			cwd := stripTerminalControl(task.Cwd)
			entry := catalogEntry{
				SessionKey: "peer:" + catalogPeerKey(host.ref) + ":" + task.TaskID,
				Title:      title, Harness: task.Harness, Cwd: cwd, UpdatedAt: task.UpdatedAt,
				Host: host.ref, RemoteTaskID: task.TaskID, HostOffline: offline,
			}
			if project := stripTerminalControl(task.Project); path.IsAbs(project) {
				entry.Project = path.Clean(project)
			}
			if !offline {
				entry.Status = task.State
				entry.Working = task.State == core.StateRunning
				entry.YourTurn = task.NeedsInput
				entry.Summary = stripTerminalControl(task.AttentionNote)
			}
			rows = append(rows, entry)
		}
	}
	return rows
}

func (m *Model) browsingPeerHost() bool {
	if m.onRemoteHost() {
		return false // attached directly to the host's live Backend!
	}
	return m.catalogHostFilter != "" && m.catalogHostFilter != localCatalogHost
}

func (m *Model) catalogHostLabel() string {
	if m.onRemoteHost() {
		return m.activeHost.Name
	}
	if m.catalogHostFilter == localCatalogHost {
		if m.catalogLocalName != "" {
			return m.catalogLocalName
		}
		return "This host"
	}
	if h, ok := m.catalogHosts[m.catalogHostFilter]; ok {
		return h.ref.Name
	}
	return "All hosts"
}

func (m *Model) catalogHostChoices() []string {
	if len(m.catalogHosts) == 0 {
		return []string{localCatalogHost}
	}
	ids := make([]string, 0, len(m.catalogHosts)+2)
	for id := range m.catalogHosts {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		left, right := m.catalogHosts[ids[i]].ref.Name, m.catalogHosts[ids[j]].ref.Name
		if left != right {
			return left < right
		}
		return ids[i] < ids[j]
	})
	return append(append([]string{localCatalogHost}, ids...), "")
}

func (m *Model) refreshLocalHostSummary() {
	if m.onRemoteHost() {
		_, _, total := m.local().Counts()
		m.catalogLocalSessions = total
	} else {
		m.catalogLocalSessions = 0
		for _, e := range m.catalogEntries() {
			if e.Parked == nil {
				m.catalogLocalSessions++
			}
		}
	}
	if name, err := os.Hostname(); err == nil && strings.TrimSpace(name) != "" {
		m.catalogLocalName = stripTerminalControl(name)
	}
	if m.serverCtrl != nil && m.serverCtrl.Status != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		if st, err := m.serverCtrl.Status(ctx); err == nil && strings.TrimSpace(st.Version) != "" {
			m.catalogLocalServerVer = strings.TrimPrefix(strings.TrimSpace(st.Version), "v")
		}
		cancel()
	}
}

func formatHostVersion(raw string) string {
	v := strings.TrimPrefix(stripTerminalControl(raw), "v")
	if v == "" {
		return ""
	}
	if v[0] >= '0' && v[0] <= '9' {
		return "v" + v
	}
	return v
}

func (m *Model) openCatalogHostPicker() {
	if len(m.catalogHosts) == 0 {
		return
	}
	m.openCatalogHostPickerInternal(false)
}

func (m *Model) openCatalogHostPickerExplicit() {
	m.openCatalogHostPickerInternal(true)
}

func (m *Model) openCatalogHostPickerInternal(explicit bool) {
	m.catalogHostPicker = true
	m.hostPicker.reset()
	m.hostPicker.explicit = explicit
	m.catalogHostCursor = 0
	m.refreshLocalHostSummary()
	wantID := m.catalogHostFilter
	if m.onRemoteHost() {
		wantID = catalogPeerKey(m.activeHost)
	}
	if !m.catalogHostChosen && !m.onRemoteHost() {
		return
	}
	for i, id := range m.catalogHostChoices() {
		if id == wantID {
			m.catalogHostCursor = i
			return
		}
	}
}

func (m *Model) closeCatalogHostPicker() {
	m.catalogHostPicker = false
	m.hostPicker.reset()
}

func (m *Model) updateCatalogHostPicker(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return m.requestQuit("Ctrl+C")
	}
	if m.reloadConfirmPending {
		if mdl, cmd, handled := m.handleReloadConfirmKey(key); handled {
			return mdl, cmd
		}
	}
	switch m.hostPicker.kind {
	case hostActionAdd:
		return m.updateHostPickerAddKey(msg)
	case hostActionRemove:
		return m.updateHostPickerRemoveKey(key)
	case hostActionShare:
		if key == "esc" || key == "enter" || key == "s" {
			m.hostPicker.clearSubPanel()
			return m, nil
		}
		return m, nil
	}

	choices := m.catalogHostChoices()
	m.catalogHostCursor = min(m.catalogHostCursor, len(choices)-1)
	selectedID := choices[m.catalogHostCursor]
	switch key {
	case "esc", "left":
		if m.activeTaskID != "" {
			if _, ok := m.mgr.Snapshot(m.activeTaskID); ok {
				m.closeCatalogHostPicker()
				m.mode = modeChat
				m.scrollFromBottom = 0
				return m, nil
			}
		}
		if m.hostPicker.explicit || m.catalogHostChosen || len(m.catalogHosts) == 0 {
			m.closeCatalogHostPicker()
		}
	case "M":
		if m.catalogHostChosen || m.hostPicker.explicit || len(m.catalogHosts) == 0 {
			m.closeCatalogHostPicker()
		}
	case "r", "ctrl+r":
		m.hostPicker.notice = ""
		m.hostPicker.errMsg = ""
		m.setToast("Refreshing hosts…")
		return m, tea.Batch(m.refreshCatalogHosts(true), m.startCatalogScanCmd())
	case "a":
		m.hostPicker.clearSubPanel()
		m.hostPicker.notice = ""
		m.hostPicker.errMsg = ""
		m.hostPicker.kind = hostActionAdd
		return m, nil
	case "s":
		return m.startHostPickerShare()
	case "u":
		return m.startHostPickerUpdate(selectedID)
	case "x", "d":
		return m.startHostPickerRemove(selectedID)
	case "up", "k":
		m.catalogHostCursor = max(0, m.catalogHostCursor-1)
	case "down", "j":
		m.catalogHostCursor = min(len(choices)-1, m.catalogHostCursor+1)
	case "enter", "right":
		m.closeCatalogHostPicker()
		if len(m.catalogHosts) == 0 && selectedID == localCatalogHost {
			return m, m.ensureSelectedPeekCmd()
		}
		return m, m.selectCatalogHost(selectedID)
	}
	return m, nil
}

func (m *Model) updateHostPickerAddKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.hostPicker.clearSubPanel()
		return m, nil
	case tea.KeyEnter:
		raw := strings.TrimSpace(string(m.hostPicker.input))
		if raw == "" {
			m.hostPicker.clearSubPanel()
			return m, nil
		}
		peerName, cmd, err := m.pairPeerInviteURI(hostPickerActionSeq, raw)
		if err != nil {
			m.hostPicker.errMsg = "Invalid invite URI: " + err.Error()
			return m, nil
		}
		if m.mgr == nil {
			m.hostPicker.errMsg = "No session owner to pair peers"
			return m, nil
		}
		m.hostPicker.clearSubPanel()
		m.hostPicker.errMsg = ""
		m.hostPicker.notice = ""
		m.hostPicker.busyMsg = fmt.Sprintf("Pairing with @%s…", peerName)
		return m, cmd
	case tea.KeyBackspace:
		if len(m.hostPicker.input) > 0 {
			m.hostPicker.input = m.hostPicker.input[:len(m.hostPicker.input)-1]
		}
		return m, nil
	case tea.KeyCtrlU:
		m.hostPicker.input = nil
		return m, nil
	case tea.KeyRunes, tea.KeySpace:
		for _, r := range msg.Runes {
			if r == '\r' || r == '\n' {
				continue
			}
			m.hostPicker.input = append(m.hostPicker.input, r)
		}
		if msg.Type == tea.KeySpace {
			m.hostPicker.input = append(m.hostPicker.input, ' ')
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) updateHostPickerRemoveKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "y", "Y", "enter":
		target := m.hostPicker.targetName
		storageName := m.hostPicker.storageName
		m.hostPicker.clearSubPanel()
		if m.mgr == nil {
			m.hostPicker.errMsg = "No session owner to remove peer"
			return m, nil
		}
		ok, err := m.local().PeerDelete(storageName)
		if err != nil {
			m.hostPicker.errMsg = err.Error()
			return m, nil
		}
		if !ok {
			m.hostPicker.errMsg = fmt.Sprintf("Direct peer @%s not found", target)
			return m, nil
		}
		m.refreshCachedPeers()
		m.hostPicker.errMsg = ""
		m.hostPicker.notice = fmt.Sprintf("Removed direct peer @%s", target)
		m.setToast("✓ " + m.hostPicker.notice)
		return m, m.refreshCatalogHosts(true)
	case "n", "N", "esc":
		m.hostPicker.clearSubPanel()
		return m, nil
	}
	return m, nil
}

func (m *Model) startHostPickerShare() (tea.Model, tea.Cmd) {
	m.hostPicker.clearSubPanel()
	m.hostPicker.notice = ""
	m.hostPicker.errMsg = ""
	if m.mgr == nil {
		m.hostPicker.errMsg = "No session owner to share"
		return m, nil
	}
	uri, _, err := m.local().PeerInvite()
	if err != nil {
		m.hostPicker.errMsg = upperFirst(err.Error())
		return m, nil
	}
	copied := clipboardWriter(uri) == nil
	m.hostPicker.kind = hostActionShare
	m.hostPicker.shareURI = uri
	m.hostPicker.shareCopied = copied
	if copied {
		m.setToast("Copied 10m host invite to clipboard")
	}
	return m, nil
}

func (m *Model) startHostPickerUpdate(selectedID string) (tea.Model, tea.Cmd) {
	m.hostPicker.clearSubPanel()
	m.hostPicker.notice = ""
	m.hostPicker.errMsg = ""
	if selectedID == localCatalogHost {
		if m.updating {
			m.hostPicker.notice = "Update already in progress…"
			return m, nil
		}
		if m.updateRunner == nil {
			m.hostPicker.errMsg = "Self-update is not configured in this build"
			return m, nil
		}
		m.hostPicker.busyMsg = "Checking & updating this host…"
		return m, m.runUpdateCmd(UpdateOptions{})
	}
	host, ok := m.catalogHosts[selectedID]
	if !ok {
		m.hostPicker.errMsg = "Select a specific online host to update"
		return m, nil
	}
	if !host.online || host.failed {
		m.hostPicker.errMsg = fmt.Sprintf("@%s is offline", host.ref.Name)
		return m, nil
	}
	if m.mgr == nil {
		m.hostPicker.errMsg = "No session owner to update peer"
		return m, nil
	}
	m.hostPicker.busyMsg = fmt.Sprintf("Updating @%s…", host.ref.Name)
	return m, m.updatePeerLatestCmd(hostPickerActionSeq, host.ref.Name)
}

func (m *Model) startHostPickerRemove(selectedID string) (tea.Model, tea.Cmd) {
	m.hostPicker.clearSubPanel()
	m.hostPicker.notice = ""
	m.hostPicker.errMsg = ""
	host, ok := m.catalogHosts[selectedID]
	if !ok {
		m.hostPicker.errMsg = "Select a direct peer to remove"
		return m, nil
	}
	if host.viaRelay {
		if host.shadowsDirect {
			m.hostPicker.errMsg = fmt.Sprintf("@%s is on your relay — select %s-direct to remove the saved direct pairing", host.ref.Name, host.ref.Name)
		} else {
			m.hostPicker.errMsg = fmt.Sprintf("@%s is synced via your relay (not a direct pairing)", host.ref.Name)
		}
		return m, nil
	}
	storageName := host.storageName
	if storageName == "" {
		storageName = host.ref.Name
	}
	m.hostPicker.kind = hostActionRemove
	m.hostPicker.targetName = host.ref.Name
	m.hostPicker.storageName = storageName
	return m, nil
}

func (m *Model) selectCatalogHost(id string) tea.Cmd {
	// Selecting a remote host attaches m.mgr directly to that host's live Backend when reachable.
	if id != "" && id != localCatalogHost {
		if host, ok := m.catalogHosts[id]; ok && host.online && !host.failed {
			m.catalogHostChosen = true
			m.catalogHostFilter = id
			m.catalogGroupIdx = slices.Index(catalogGroupOrder, "folder")
			m.catalogQuery = nil
			m.catalogFilterH = ""
			m.catalogSearchMode = false
			m.catalogFolder, m.catalogCursor = "", 0
			m.catalogFolderChosen = true
			m.catalogFolderFocus = false
			m.catalogFolderQuery = nil
			return tea.Batch(m.exitCatalogSearch(), m.attachRemoteHost(host.ref, "", "", false, false))
		}
	}
	// Selecting "this host" or "All hosts" detaches back to the local backend.
	var detachCmd tea.Cmd
	if id == "" || id == localCatalogHost {
		m.cancelPendingHostSwitch(false)
		if m.onRemoteHost() {
			detachCmd = m.detachRemoteHost("", true)
		}
	}
	if m.catalogHostChosen && id == m.catalogHostFilter && detachCmd == nil {
		return nil
	}
	m.catalogHostChosen = true
	m.catalogHostFilter = id
	mode := "folder"
	if id == "" {
		mode = "inbox"
	}
	m.catalogGroupIdx = slices.Index(catalogGroupOrder, mode)
	m.catalogQuery = nil
	m.catalogFilterH = ""
	m.catalogSearchMode = false
	m.catalogFolder, m.catalogCursor = "", 0
	m.catalogFolderChosen = true
	m.catalogFolderFocus = false
	m.catalogFolderQuery = nil
	return tea.Batch(detachCmd, m.exitCatalogSearch(), m.ensureSelectedPeekCmd())
}

func (m *Model) catalogHostStart(total int) int {
	rows := max(1, m.height-4)
	return max(0, min(m.catalogHostCursor-rows/2, total-rows))
}

func (m *Model) updateHostPickerMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	choices := m.catalogHostChoices()
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.catalogHostCursor = max(0, m.catalogHostCursor-1)
	case tea.MouseButtonWheelDown:
		m.catalogHostCursor = min(len(choices)-1, m.catalogHostCursor+1)
	case tea.MouseButtonLeft:
		if m.hostPicker.kind != hostActionNone {
			return m, nil
		}
		idx := m.catalogHostStart(len(choices)) + msg.Y - 2
		if msg.Action == tea.MouseActionPress && msg.Y >= 2 && msg.Y < 2+max(1, m.height-4) && idx < len(choices) {
			m.catalogHostCursor = idx
			m.closeCatalogHostPicker()
			if len(m.catalogHosts) == 0 && choices[idx] == localCatalogHost {
				return m, m.ensureSelectedPeekCmd()
			}
			return m, m.selectCatalogHost(choices[idx])
		}
	}
	return m, nil
}

// hostRowKind is what a row of the hosts picker stands for, which picks its mark and colours.
type hostRowKind int

const (
	hostRowLocal hostRowKind = iota
	hostRowOnline
	hostRowChecking
	hostRowOffline
	hostRowAll
)

type hostRow struct {
	kind     hostRowKind
	name     string
	count    int // -1 when the row shows no count
	version  string
	verStale bool
}

// viewCatalogHostPicker draws Catalog · Hosts: this computer in green, other computers with
// whether they're reachable, then All hosts, each with its sessions and dxh server version in
// aligned columns beside it. The title is on line 0, a rule on line 1 and the hosts from line 2
// (updateHostPickerMouse).
func (m *Model) viewCatalogHostPicker() string {
	choices := m.catalogHostChoices()
	cursor := min(m.catalogHostCursor, len(choices)-1)
	budget := max(1, m.height-4)
	start := m.catalogHostStart(len(choices))

	localRawVer := strings.TrimPrefix(strings.TrimSpace(m.catalogLocalServerVer), "v")
	windowVer := strings.TrimPrefix(strings.TrimSpace(core.Version), "v")
	if localRawVer == "" {
		localRawVer = windowVer
	}
	localVerMismatch := m.catalogLocalServerVer != "" && windowVer != "" && localRawVer != windowVer

	rowFor := func(id string) hostRow {
		if id == localCatalogHost {
			name := m.catalogLocalName
			if name == "" {
				name = "This host"
			}
			return hostRow{
				kind:     hostRowLocal,
				name:     name,
				count:    m.catalogLocalSessions,
				version:  formatHostVersion(localRawVer),
				verStale: localVerMismatch,
			}
		}
		host, ok := m.catalogHosts[id]
		if !ok {
			return hostRow{kind: hostRowAll, name: "All hosts", count: -1}
		}
		switch {
		case !host.online || host.failed:
			return hostRow{kind: hostRowOffline, name: host.ref.Name, count: -1}
		case host.tasks == nil && m.catalogHostsLoading:
			return hostRow{kind: hostRowChecking, name: host.ref.Name, count: -1, version: formatHostVersion(host.version)}
		}
		stale := false
		if host.version != "" && localRawVer != "" {
			if cmp, ok := core.CompareVersions(host.version, localRawVer); ok && cmp < 0 {
				stale = true
			}
		}
		return hostRow{
			kind:     hostRowOnline,
			name:     host.ref.Name,
			count:    len(host.tasks),
			version:  formatHostVersion(host.version),
			verStale: stale,
		}
	}
	// All hosts counts every session it will list, once no computer is still being checked.
	computers, total, settled := 0, 0, true
	for _, id := range choices {
		r := rowFor(id)
		switch r.kind {
		case hostRowAll:
			continue
		case hostRowChecking:
			settled = false
		}
		computers++
		total += max(r.count, 0)
	}
	var rows []hostRow
	for i := start; i < min(len(choices), start+budget); i++ {
		r := rowFor(choices[i])
		if r.kind == hostRowAll && settled {
			r.count = total
		}
		rows = append(rows, r)
	}

	// Counts sit in a column just past the longest name, digits lined up, followed by the
	// dxh server version when the terminal has room.
	const tag, gap = "this host", 4
	labelW, digits, verW := 0, 1, 0
	for _, r := range rows {
		w := lipgloss.Width(r.name)
		if r.kind == hostRowLocal {
			w += 2 + len(tag)
		}
		labelW = max(labelW, w)
		if r.count >= 0 {
			digits = max(digits, len(strconv.Itoa(r.count)))
		}
		if r.version != "" {
			verW = max(verW, lipgloss.Width(r.version))
		}
	}
	detailW := max(digits+len(" sessions"), len("checking…"))
	verGap := 0
	if verW > 0 {
		verGap = 3
		// On narrow windows drop the version column first so names and counts stay legible.
		if 5+min(labelW, 10)+gap+detailW+verGap+verW+1 > m.width {
			verW, verGap = 0, 0
		}
	}
	col := min(labelW, max(1, m.width-5-gap-detailW-verGap-verW-1))
	rowW := 5 + col + gap + detailW + verGap + verW + 1

	title := " " + styleMuted.Render("Catalog") + styleDim.Render(" · ") + styleHeading.Render("Hosts")
	if computers > 1 {
		// The summary loses its sessions, then itself, rather than being cut mid-word.
		summaries := []string{fmt.Sprintf("%d computers", computers)}
		if settled {
			summaries = append([]string{summaries[0] + fmt.Sprintf(" · %d sessions", total)}, summaries...)
		}
		for _, summary := range summaries {
			if lipgloss.Width(title)+3+lipgloss.Width(summary) <= m.width {
				title += styleDim.Render("   " + summary)
				break
			}
		}
	}
	out := []string{
		clipANSIWidth(title, m.width),
		styleDivider.Render(" " + strings.Repeat("─", max(1, min(rowW, m.width)-1))),
	}
	for i, r := range rows {
		selected := start+i == cursor
		on := func(st lipgloss.Style) lipgloss.Style {
			if selected {
				return st.Background(colorSelectBg)
			}
			return st
		}
		pad := func(n int) string { return on(lipgloss.NewStyle()).Render(strings.Repeat(" ", max(0, n))) }

		var mark string
		nameSt := styleText
		switch r.kind {
		case hostRowLocal:
			mark, nameSt = on(styleToolOK).Render("●"), lipgloss.NewStyle().Foreground(colorGreen)
		case hostRowOnline:
			mark = on(styleToolRun).Render("●")
		case hostRowChecking:
			mark = on(styleDim).Render("◌")
		case hostRowOffline:
			mark, nameSt = on(styleDim).Render("○"), styleDim
		case hostRowAll:
			mark = on(styleMuted).Render("◇")
		}
		if selected {
			nameSt = nameSt.Bold(true)
		}
		name, tagText := r.name, ""
		if r.kind == hostRowLocal {
			tagText = "  " + tag
			if lipgloss.Width(name)+len(tagText) > col {
				tagText = "" // a narrow window keeps the name and loses the tag
			}
		}
		name = truncateDisplay(name, max(1, col-len(tagText)))
		label := on(nameSt).Render(name)
		if tagText != "" {
			label += on(styleDim).Render(tagText)
		}
		used := lipgloss.Width(name) + len(tagText)

		var detail string
		detailUsed := 0
		switch {
		case r.count >= 0:
			unit := " sessions"
			if r.count == 1 {
				unit = " session"
			}
			num := fmt.Sprintf("%*d", digits, r.count)
			detail = on(styleText).Render(num) + on(styleMuted).Render(unit)
			detailUsed = len(num) + len(unit)
		case r.kind == hostRowOffline:
			detail, detailUsed = on(styleDim).Render("offline"), len("offline")
		case r.kind == hostRowChecking:
			detail, detailUsed = on(styleMuted).Render("checking…"), lipgloss.Width("checking…")
		}

		bar := " "
		if selected {
			bar = on(styleSelectBar).Render("▌")
		}
		lead := 0 // counts line up by their digits; a word like offline ends where they end
		if r.count < 0 {
			lead = detailW - detailUsed
		}
		verSeg := ""
		if verW > 0 {
			if r.version != "" {
				vSt := styleDim
				if r.verStale {
					vSt = styleTurnDuration // subtle amber when server lags behind
				}
				vText := truncateDisplay(r.version, verW)
				verSeg = pad(verGap) + on(vSt).Render(vText) + pad(verW-lipgloss.Width(vText))
			} else {
				verSeg = pad(verGap + verW)
			}
		}
		row := " " + bar + pad(1) + mark + pad(1) + label + pad(col-used+gap+lead) + detail + pad(detailW-detailUsed-lead) + verSeg + pad(1)
		out = append(out, clipANSIWidth(row, m.width))
	}
	if len(m.catalogHosts) == 0 {
		out = append(out, "", clipANSIWidth("  "+styleMuted.Render("No other computers linked yet · press a to add an invite or s to share this host"), m.width))
	}
	if m.reloadConfirmPending {
		out = append(out, "")
		out = append(out, m.renderReloadConfirmBox(m.width)...)
	} else if panel := m.renderHostPickerSubPanel(); len(panel) > 0 {
		out = append(out, "")
		out = append(out, panel...)
	}
	if m.hostPicker.busyMsg != "" {
		spin := spinnerFrames[m.spinnerIdx]
		out = append(out, "", clipANSIWidth("  "+styleRunBadge.Render(spin)+" "+styleMuted.Render(m.hostPicker.busyMsg), m.width))
	} else if m.hostPicker.errMsg != "" {
		out = append(out, "", clipANSIWidth("  "+styleError.Render("✗ "+m.hostPicker.errMsg), m.width))
	} else if m.hostPicker.notice != "" {
		out = append(out, "", clipANSIWidth("  "+styleToolOK.Render("✓ ")+styleText.Render(m.hostPicker.notice), m.width))
	}

	hint := func(key, desc string) string { return styleKeyHint.Render(key) + styleMuted.Render(" "+desc) }
	dimHint := func(key, desc string) string { return styleDim.Render(key + " " + desc) }
	selectedID := choices[cursor]
	canUpdate := selectedID == localCatalogHost
	canRemove := false
	if h, ok := m.catalogHosts[selectedID]; ok {
		canUpdate = h.online && !h.failed
		canRemove = !h.viaRelay
	}
	var parts []string
	parts = append(parts, hint("↑↓", "Choose host"), hint("Enter", "Open"))
	if canUpdate {
		parts = append(parts, hint("u", "Update"))
	} else {
		parts = append(parts, dimHint("u", "Update"))
	}
	if canRemove {
		parts = append(parts, hint("x", "Remove"))
	} else {
		parts = append(parts, dimHint("x", "Remove"))
	}
	parts = append(parts, hint("a", "Add"), hint("s", "Share"), hint("r", "Refresh"))
	if m.activeTaskID != "" || m.hostPicker.explicit || m.catalogHostChosen || len(m.catalogHosts) == 0 {
		parts = append(parts, hint("Esc", "Close"))
	}
	out = append(out, "")
	out = append(out, wrapHostHintLines(parts, m.width)...)
	return strings.Join(out, "\n")
}

// wrapHostHintLines lays out key hints across one or more lines without slicing a hint mid-word.
func wrapHostHintLines(parts []string, width int) []string {
	if len(parts) == 0 {
		return nil
	}
	var lines []string
	cur := " " + parts[0]
	curW := 1 + lipgloss.Width(parts[0])
	for _, p := range parts[1:] {
		pw := lipgloss.Width(p)
		if width > 0 && curW+2+pw > width {
			lines = append(lines, clipANSIWidth(cur, width))
			cur = " " + p
			curW = 1 + pw
			continue
		}
		cur += "  " + p
		curW += 2 + pw
	}
	lines = append(lines, clipANSIWidth(cur, width))
	return lines
}

func (m *Model) renderHostPickerSubPanel() []string {
	innerW := max(24, min(m.width-4, 78))
	switch m.hostPicker.kind {
	case hostActionAdd:
		var b strings.Builder
		b.WriteString(styleBold.Render("Add host") + " " + styleDim.Render("· paste invite URI (dxh-peer://…)"))
		b.WriteByte('\n')
		val := string(m.hostPicker.input)
		if val == "" {
			b.WriteString(stylePromptCaret.Render("› ") + styleDim.Render("dxh-peer://<name>@<host>:<port>#<token>"))
		} else {
			b.WriteString(stylePromptCaret.Render("› ") + styleText.Render(truncateLeft(val, max(12, innerW-4))) + m.endCursor())
		}
		b.WriteByte('\n')
		b.WriteString(styleKeyHint.Render("Enter") + " " + styleMuted.Render("Pair") + "   " + styleKeyHint.Render("Esc") + " " + styleMuted.Render("Cancel"))
		box := styleInputBox.Width(innerW).Render(b.String())
		lines := strings.Split(box, "\n")
		for i := range lines {
			lines[i] = clipANSIWidth(" "+lines[i], m.width)
		}
		return lines

	case hostActionRemove:
		var b strings.Builder
		b.WriteString(styleWarnBadge.Render(truncateDisplay(fmt.Sprintf("Remove direct peer @%s?", m.hostPicker.targetName), innerW)))
		b.WriteByte('\n')
		b.WriteString(styleKeyHint.Render("[y / Enter]") + " " + styleText.Render("Remove") + "   " + styleKeyHint.Render("[n / Esc]") + " " + styleMuted.Render("Cancel"))
		box := styleInputBox.Width(innerW).Render(b.String())
		lines := strings.Split(box, "\n")
		for i := range lines {
			lines[i] = clipANSIWidth(" "+lines[i], m.width)
		}
		return lines

	case hostActionShare:
		var b strings.Builder
		copied := ""
		if m.hostPicker.shareCopied {
			copied = " · copied to clipboard"
		}
		b.WriteString(styleToolOK.Render("✓") + " " + styleText.Render("10m one-time invite") + styleDim.Render(copied))
		b.WriteByte('\n')
		b.WriteString(styleText.Render(truncateDisplay(m.hostPicker.shareURI, innerW)))
		b.WriteByte('\n')
		b.WriteString(styleDim.Render("On another computer: press M → a and paste this link · Esc close"))
		box := styleInputBox.Width(innerW).Render(b.String())
		lines := strings.Split(box, "\n")
		for i := range lines {
			lines[i] = clipANSIWidth(" "+lines[i], m.width)
		}
		return lines
	}
	return nil
}

func isPeerCatalogFolder(dir string) bool { return strings.HasPrefix(dir, remoteFolderPrefix) }

func peerCatalogFolder(e catalogEntry) string {
	dir := catalogProjectDir(e)
	if dir == "" {
		return ""
	}
	return remoteFolderPrefix + catalogPeerKey(e.Host) + "/" + strings.TrimPrefix(path.Clean(dir), "/")
}
