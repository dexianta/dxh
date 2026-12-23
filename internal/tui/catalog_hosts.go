package tui

import (
	"context"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
)

const (
	localCatalogHost   = "local"
	remoteFolderPrefix = "peer-folder:"
)

type catalogHost struct {
	ref    backend.PeerRef
	online bool
	failed bool
	tasks  []backend.PeerCatalogSession
}

type catalogHostResult struct {
	ref   backend.PeerRef
	tasks []backend.PeerCatalogSession
	err   error
}

type catalogHostsLoadedMsg struct {
	generation uint64
	results    []catalogHostResult
}

func catalogPeerKey(ref backend.PeerRef) string {
	if ref.ID != "" {
		return ref.ID
	}
	return ref.URL
}

// Keep offline workspace members in the list. An identity that leaves the
// workspace (or a saved peer that is forgotten) loses its cached rows.
func (m *Model) refreshCatalogHosts(force bool) tea.Cmd {
	if m.mgr == nil || m.scopeDir != "" {
		return nil
	}
	if !force && (m.catalogHostsLoading || time.Since(m.catalogHostsChecked) < 15*time.Second) {
		return nil
	}
	before := m.selectedCatalogKey()
	remote := m.mgr.RemoteState()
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
			next[key] = catalogHost{ref: ref, tasks: old.tasks}
		}
	}
	var targets []backend.PeerRef
	for _, entry := range m.peerEntries() {
		if entry.URL == "" {
			continue
		}
		ref := entry.Ref()
		key := catalogPeerKey(ref)
		old := m.catalogHosts[key]
		host := catalogHost{ref: ref, online: true}
		if old.ref.URL == ref.URL {
			host.tasks, host.failed = old.tasks, old.failed
		}
		next[key] = host
		targets = append(targets, ref)
	}
	m.catalogHosts = next
	if m.catalogHostFilter != localCatalogHost {
		if _, ok := next[m.catalogHostFilter]; !ok {
			m.catalogHostFilter = ""
		}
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
	mgr := m.mgr
	ctx, cancel := context.WithCancel(context.Background())
	m.catalogHostsCancel = cancel
	return func() tea.Msg {
		defer cancel()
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
					results[i] = catalogHostResult{ref: targets[i], tasks: tasks, err: err}
				}
			})
		}
		workers.Wait()
		return catalogHostsLoadedMsg{generation: gen, results: results}
	}
}

func (m *Model) receiveCatalogHosts(msg catalogHostsLoadedMsg) {
	if msg.generation != m.catalogHostsGeneration {
		return
	}
	key := m.selectedCatalogKey()
	m.catalogHostsLoading = false
	m.catalogHostsCancel = nil
	for _, result := range msg.results {
		id := catalogPeerKey(result.ref)
		host, ok := m.catalogHosts[id]
		if !ok || host.ref != result.ref {
			continue
		}
		host.failed = result.err != nil
		if result.err == nil {
			host.tasks = result.tasks
		}
		m.catalogHosts[id] = host
	}
	m.restoreCatalogKey(key)
}

func (m *Model) selectedCatalogKey() string {
	if m.mode != modeCatalog || len(m.catalogHosts) == 0 {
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

func (m *Model) catalogHostLabel() string {
	if m.catalogHostFilter == localCatalogHost {
		return "This host"
	}
	if h, ok := m.catalogHosts[m.catalogHostFilter]; ok {
		return h.ref.Name
	}
	return "All hosts"
}

func (m *Model) catalogHostChoices() []string {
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
	return append([]string{"", localCatalogHost}, ids...)
}

func (m *Model) openCatalogHostPicker() {
	if len(m.catalogHosts) == 0 {
		return
	}
	m.catalogHostPicker = true
	m.catalogHostCursor = 0
	for i, id := range m.catalogHostChoices() {
		if id == m.catalogHostFilter {
			m.catalogHostCursor = i
			return
		}
	}
}

func (m *Model) updateCatalogHostPicker(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	choices := m.catalogHostChoices()
	m.catalogHostCursor = min(m.catalogHostCursor, len(choices)-1)
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "M":
		m.catalogHostPicker = false
	case "up", "k":
		m.catalogHostCursor = max(0, m.catalogHostCursor-1)
	case "down", "j":
		m.catalogHostCursor = min(len(choices)-1, m.catalogHostCursor+1)
	case "enter":
		m.catalogHostPicker = false
		return m, m.selectCatalogHost(choices[m.catalogHostCursor])
	}
	return m, nil
}

func (m *Model) selectCatalogHost(id string) tea.Cmd {
	if id == m.catalogHostFilter {
		return nil
	}
	m.catalogHostFilter = id
	m.catalogFolder, m.catalogCursor = "", 0
	m.catalogFolderChosen = true
	m.catalogFolderFocus = false
	m.catalogFolderQuery = nil
	return m.ensureSelectedPeekCmd()
}

func (m *Model) viewCatalogHostPicker() string {
	choices := m.catalogHostChoices()
	cursor := min(m.catalogHostCursor, len(choices)-1)
	budget := max(1, m.height-4)
	start := max(0, min(cursor-budget/2, len(choices)-budget))
	var out []string
	out = append(out, " "+styleBold.Render("Catalog · Hosts"), "")
	for i := start; i < min(len(choices), start+budget); i++ {
		id := choices[i]
		label := "All hosts"
		if id == localCatalogHost {
			label = "This host"
		} else if host, ok := m.catalogHosts[id]; ok {
			label = host.ref.Name
			if !host.online || host.failed {
				label += " · offline"
			}
		}
		row := "   " + label
		if i == cursor {
			row = " › " + styleSelectName.Render(label)
		}
		out = append(out, clipANSIWidth(row, m.width))
	}
	out = append(out, "", styleDim.Render(truncateDisplay(" ↑↓ Select · Enter Apply · Esc Back", max(1, m.width))))
	return strings.Join(out, "\n")
}

func isPeerCatalogFolder(dir string) bool { return strings.HasPrefix(dir, remoteFolderPrefix) }

func peerCatalogFolder(e catalogEntry) string {
	if e.Cwd == "" {
		return ""
	}
	return remoteFolderPrefix + catalogPeerKey(e.Host) + "/" + strings.TrimPrefix(path.Clean(e.Cwd), "/")
}
