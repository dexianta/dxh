package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// Topics brings itself up to date each time the tab is opened: the sessions with new activity
// since the last update (a new input, a finished turn) are folded into the current topic list,
// which keeps the model call small; with nothing new it doesn't call the model at all. r
// rebuilds from scratch.
const (
	topicsMergeMax   = 8  // more changed sessions than this, and a rebuild is simpler and cheaper
	topicsMax        = 24 // topics kept, enough that each folder's view has its own
	topicsSourcesMax = 24 // sessions a rebuild reads
)

// topicsSeenState is what the topics already account for.
type topicsSeenState struct {
	seen   map[string][32]byte // session key → fingerprint of the activity already in the topics
	active bool                // the Topics tab was showing after the last update
}

// topicFingerprint changes when a session has something new to say: a new input, a turn
// starting or finishing. Not while a turn streams, nor when its summary or prompt preview fill
// in later (Peek, rescans), nor when it's opened or marked seen.
func topicFingerprint(e catalogEntry) [32]byte {
	var activity string
	switch {
	case e.Working:
		activity = "working\x00" + e.LastUser // what the turn was asked (dxh's own sessions), not its stream
	case e.TaskID != "":
		activity = "idle\x00" + e.LastUser + "\x00" + e.LastAssistant // dxh's own sessions: their last exchange
	default:
		activity = "idle\x00" + fmt.Sprint(e.UpdatedAt.UnixNano()) // sessions from outside dxh: their last message
	}
	return sha256.Sum256([]byte(activity))
}

// scopeTopicsFrom scopes Topics to the folder tab it was opened from: a project's own topics,
// or every folder's from All. (From Notes or Archived it keeps the last scope.)
func (m *Model) scopeTopicsFrom(tab string) {
	switch {
	case tab == "":
		m.topicsFolder, m.topicsAll = "", false
	case !isVirtualFolderTab(tab):
		m.topicsFolder, m.topicsAll = tab, false
	}
}

// topicsScope is the folder Topics is showing, or "" for all of them.
func (m *Model) topicsScope() string {
	if m.topicsAll {
		return ""
	}
	return m.topicsFolder
}

// topicInFolder: a topic belongs to a folder when any session it cites is in that project
// (by the folder tabs' own rule, so a project's worktrees count as the project).
func topicInFolder(item catalogInsightItem, sources []catalogInsightSource, folder string) bool {
	for _, id := range item.Sources {
		if id > 0 && id <= len(sources) && projectRootForTab(sources[id-1].entry.Cwd) == folder {
			return true
		}
	}
	return false
}

// sessionTopics are the topics that cite this session, most pressing first, at most max.
func (m *Model) sessionTopics(key string, max int) []catalogInsightItem {
	r := m.catalogTopics.result
	var out []catalogInsightItem
	for _, item := range r.items {
		for _, id := range item.Sources {
			if id > 0 && id <= len(r.sources) && r.sources[id-1].entry.SessionKey == key {
				out = append(out, item)
				break
			}
		}
		if len(out) == max {
			break
		}
	}
	return out
}

// topicsBehind: the session has new activity the topics don't account for yet.
func (m *Model) topicsBehind(e catalogEntry) bool {
	fp, ok := m.topicsSeen.seen[e.SessionKey]
	return ok && fp != topicFingerprint(e)
}

// footerTopic is the chat footer's note of the session's topic, "Export relay (awaiting
// approval)", in room columns or not at all. If the session has moved on since Topics last
// updated, the status is shown dim, as it may no longer hold.
func (m *Model) footerTopic(snap manager.TaskSnapshot, room int) string {
	topics := m.sessionTopics(sessionKeyFor(snap.Task.ActiveHarness, snap.NativeID, snap.Task.ID), 1)
	if len(topics) == 0 || room < 16 {
		return ""
	}
	item := topics[0]
	status := "(" + strings.ToLower(item.Status) + ")"
	style := topicBadge(item.Status)
	working := snap.Task.State == core.StateRunning || (snap.Task.State == core.StateIdle && len(snap.BgTasks) > 0) || snap.RunningSubagents > 0
	now := catalogEntry{SessionKey: sessionKeyFor(snap.Task.ActiveHarness, snap.NativeID, snap.Task.ID), TaskID: snap.Task.ID, Working: working, LastUser: snap.LastUser, LastAssistant: snap.LastAssistant}
	if m.topicsBehind(now) {
		style = styleDim
	}
	title := truncateDisplay(item.Topic, max(4, room-lipgloss.Width(status)-1))
	if lipgloss.Width(title)+1+lipgloss.Width(status) > room {
		return ""
	}
	return styleMuted.Render(title) + " " + style.Render(status)
}

// topicBadge is a status's colour, the same everywhere a topic shows.
func topicBadge(status string) lipgloss.Style {
	switch status {
	case "Awaiting approval":
		return styleWarnBadge
	case "In progress":
		return styleRunBadge
	case "Shipped", "Implemented":
		return styleToolOK
	}
	return styleDim
}

// topicsOpenedCmd brings Topics up to date when the tab comes into view, however it got
// there (Tab, a click, Alt+T, …). Opened during a session scan, it waits for the scan to end,
// so it works from the full, fresh session list.
func (m *Model) topicsOpenedCmd() tea.Cmd {
	active := m.catalogTopicsActive() && !m.catalogLoading
	opened := active && !m.topicsSeen.active
	m.topicsSeen.active = active
	if !opened || m.catalogTopics.loading {
		return nil
	}
	return m.startTopicsRun(m.topicsSeen.seen == nil, false)
}

// startTopicsRun builds Topics from scratch (full) or folds the sessions with new activity into
// the current list. r and Enter cancel whatever is in flight and start over; opening the tab
// leaves the cursor where it was.
func (m *Model) startTopicsRun(full, byUser bool) tea.Cmd {
	s, l := &m.catalogTopics, &m.topicsSeen
	m.pruneExpiredTopics()
	full = full || l.seen == nil
	harness, conn, err := m.selectedLLMProvider(catalogConnectionSetting)
	if harness == "" && conn.Name == "" && err == nil {
		snap, _ := m.mgr.Snapshot(m.activeTaskID)
		harness = catalogFallbackHarness(snap.Task.ActiveHarness)
	}
	now := m.currentNow()
	candidates := catalogTopicSources(m.catalogEntries(), m.mgr.ArchivedFolders(), now)
	var changed []catalogInsightSource
	for _, src := range candidates {
		if l.seen[src.entry.SessionKey] != topicFingerprint(src.entry) {
			changed = append(changed, src)
		}
	}
	if !full && len(changed) == 0 {
		return nil // nothing new since the last update
	}
	if len(changed) > topicsMergeMax {
		full = true
	}
	if full {
		changed = candidates
	}
	seen := make(map[string][32]byte, len(changed))
	for _, src := range changed {
		seen[src.entry.SessionKey] = topicFingerprint(src.entry)
	}
	s.cancelRequest()
	if byUser {
		s.cursor, s.scroll = 0, 0
	}
	backend := conn.Name
	if backend == "" {
		backend = string(harness)
	}
	msg := catalogAssistantMsg{topics: true, full: full, seen: seen, seq: s.seq, backend: backend}
	if err != nil {
		msg.err, msg.at = err, time.Now()
		m.receiveCatalogAssistant(msg)
		return nil
	}
	current, currentSources := s.result.items, s.result.sources
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
	s.cancel, s.loading, s.incremental = cancel, true, !full
	runner := m.btwRunner
	if runner == nil {
		runner = adapter.RunBtw
	}
	return func() tea.Msg {
		defer cancel()
		fresh := catalogEnrichRecent(ctx, changed, true)
		var prompt string
		switch {
		case full:
			msg.sources = fresh
			prompt = catalogSynthesisPrompt("", fresh, true)
		case len(fresh) == 0:
			msg.noop, msg.at = true, time.Now() // nothing worth telling the model; just note it seen
			return msg
		default:
			msg.sources, prompt = catalogTopicsMergePrompt(current, currentSources, fresh)
		}
		if len(msg.sources) == 0 {
			msg.at = time.Now()
			return msg
		}
		var raw string
		if conn.Name != "" {
			raw, msg.err = conn.synthesize(ctx, prompt)
		} else {
			raw, msg.backend, msg.err = runPrivateHarness(ctx, runner, harness, prompt, true)
		}
		if msg.err == nil {
			msg.items, msg.err = parseCatalogInsights(raw, len(msg.sources), false, true)
		}
		if msg.err == nil && !full {
			msg.items = mergeTopicItems(current, currentSources, msg.items, msg.sources)
		}
		msg.at = time.Now()
		return msg
	}
}

// receiveTopics takes a Topics result: what was folded in counts as seen. A failure keeps the
// current topics, and the same activity is tried again next time.
func (m *Model) receiveTopics(msg catalogAssistantMsg) {
	s, l := &m.catalogTopics, &m.topicsSeen
	if s.seq != msg.seq {
		return
	}
	s.cancel, s.loading, s.incremental = nil, false, false
	if msg.err != nil {
		if len(s.result.items) > 0 {
			s.result.note = "Couldn't update. Showing topics from " + s.result.at.Local().Format("Jan 2 15:04") + ". " + msg.err.Error()
		} else {
			s.result = msg
		}
		return
	}
	if msg.full || l.seen == nil {
		l.seen = make(map[string][32]byte, len(msg.seen))
	}
	for key, fp := range msg.seen {
		l.seen[key] = fp
	}
	if !msg.noop {
		s.result = msg
	}
	m.pruneExpiredTopics()
	m.saveTopics()
}

// The topics are kept in dxh's database between runs (an /update or /reload restarts dxh), so
// the folder and session views have them straight away, and the next update folds in only
// what's new since: the topics, the sessions they cite (enough to show and find them again,
// not their excerpts), and the activity of each that the topics already account for.
const (
	topicsSavedKey     = "catalog_topics"
	topicsSavedVersion = 1
)

type topicsSaved struct {
	Version int                  `json:"v"`
	At      time.Time            `json:"at"`
	Backend string               `json:"backend"`
	Items   []catalogInsightItem `json:"items"`
	Sources []topicsSavedSource  `json:"sources"`
	Seen    map[string]string    `json:"seen"`
}

type topicsSavedSource struct {
	Key      string       `json:"key"`
	Title    string       `json:"title"`
	Cwd      string       `json:"cwd"`
	Harness  core.Harness `json:"harness"`
	TaskID   string       `json:"task,omitempty"`
	NativeID string       `json:"native,omitempty"`
}

func (m *Model) saveTopics() {
	r := m.catalogTopics.result
	saved := topicsSaved{Version: topicsSavedVersion, At: r.at, Backend: r.backend, Items: r.items, Seen: make(map[string]string, len(m.topicsSeen.seen))}
	for _, src := range r.sources {
		e := src.entry
		saved.Sources = append(saved.Sources, topicsSavedSource{Key: e.SessionKey, Title: e.Title, Cwd: e.Cwd, Harness: e.Harness, TaskID: e.TaskID, NativeID: e.NativeID})
	}
	for key, fp := range m.topicsSeen.seen {
		saved.Seen[key] = hex.EncodeToString(fp[:])
	}
	if raw, err := json.Marshal(saved); err == nil {
		_ = m.mgr.SaveSetting(topicsSavedKey, string(raw))
	}
}

// loadTopics restores the topics saved by an earlier run, if any (and readable).
func (m *Model) loadTopics() {
	var saved topicsSaved
	if json.Unmarshal([]byte(m.mgr.Setting(topicsSavedKey)), &saved) != nil || saved.Version != topicsSavedVersion || saved.At.IsZero() {
		return
	}
	sources := make([]catalogInsightSource, len(saved.Sources))
	for i, s := range saved.Sources {
		sources[i] = catalogInsightSource{entry: catalogEntry{SessionKey: s.Key, Title: s.Title, Cwd: s.Cwd, Harness: s.Harness, TaskID: s.TaskID, NativeID: s.NativeID}}
	}
	var items []catalogInsightItem
	for _, item := range saved.Items {
		ok := len(item.Sources) > 0
		for _, id := range item.Sources {
			ok = ok && id > 0 && id <= len(sources)
		}
		if ok {
			items = append(items, item)
		}
	}
	seen := make(map[string][32]byte, len(saved.Seen))
	for key, h := range saved.Seen {
		var fp [32]byte
		if b, err := hex.DecodeString(h); err == nil && len(b) == len(fp) {
			copy(fp[:], b)
			seen[key] = fp
		}
	}
	m.catalogTopics.result = catalogAssistantMsg{topics: true, at: saved.At, backend: saved.Backend, items: items, sources: sources}
	m.topicsSeen.seen = seen
	m.pruneExpiredTopics()
}

func (m *Model) pruneExpiredTopics() {
	if expiredCatalogScratch(m.topicsFolder) {
		m.topicsFolder = ""
	}
	s := &m.catalogTopics
	expired := make(map[int]bool)
	for i, src := range s.result.sources {
		if expiredCatalogScratch(src.entry.Cwd) {
			expired[i+1] = true
		}
	}
	if len(expired) == 0 {
		return
	}
	// Rebuild from clean evidence. Keep showing unaffected topics while the provider runs.
	items := make([]catalogInsightItem, 0, len(s.result.items))
	for _, item := range s.result.items {
		if !slices.ContainsFunc(item.Sources, func(id int) bool { return expired[id] }) {
			items = append(items, item)
		}
	}
	s.result.items = items
	s.cursor, s.scroll = 0, 0
	m.topicsSeen.seen = nil
}

// liveCatalogEntry is the session's current Catalog entry, for a source saved by an earlier run
// (which keeps only enough to show it); the saved one if the session is gone.
func (m *Model) liveCatalogEntry(e catalogEntry) catalogEntry {
	for _, live := range m.catalogEntries() {
		if live.SessionKey == e.SessionKey {
			return live
		}
	}
	return e
}

func (m *Model) catalogTopicsActive() bool {
	return m.mode == modeCatalog && m.catalogFolder == catalogTabTopics && !m.catalogSearchMode && len(m.catalogQuery) == 0
}

func (m *Model) updateCatalogTopics(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "enter":
		if m.catalogTopics.result.at.IsZero() {
			if m.catalogTopics.loading {
				return nil, true // already building
			}
			return m.startTopicsRun(true, true), true
		}
		_, cmd := m.updateCatalogAssistant(msg)
		return cmd, true
	case "r":
		return m.startTopicsRun(true, true), true
	case "a":
		if m.topicsFolder != "" {
			m.topicsAll = !m.topicsAll
			m.catalogTopics.cursor, m.catalogTopics.scroll = 0, 0
		}
		return nil, true
	case "c", "up", "down", "j", "k", "pgup", "pgdown", "ctrl+c":
		_, cmd := m.updateCatalogAssistant(msg)
		return cmd, true
	default:
		return nil, false
	}
}

func catalogTopicSources(entries []catalogEntry, archived map[string]time.Time, now time.Time) []catalogInsightSource {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].YourTurn != entries[j].YourTurn {
			return entries[i].YourTurn
		}
		return entries[i].UpdatedAt.After(entries[j].UpdatedAt)
	})
	var sources []catalogInsightSource
	for _, e := range entries {
		if e.Parked != nil || inArchivedFolder(e.Cwd, archived) {
			continue
		}
		if e.YourTurn || e.Working || now.Sub(e.UpdatedAt) <= catalogStaleCutoff {
			sources = append(sources, catalogSource(e))
			if len(sources) == topicsSourcesMax {
				break
			}
		}
	}
	return sources
}

func catalogTopicRank(status string) int {
	switch status {
	case "Awaiting approval":
		return 0
	case "In progress":
		return 1
	case "Implemented":
		return 2
	case "Shipped":
		return 3
	case "Discussed":
		return 4
	default:
		return -1
	}
}
