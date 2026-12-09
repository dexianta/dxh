package tui

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
)

// Topics brings itself up to date each time the tab is opened: the sessions with new activity
// since the last update (a new input, a finished turn) are folded into the current topic list,
// which keeps the model call small; with nothing new it doesn't call the model at all. r
// rebuilds from scratch.
const topicsMergeMax = 8 // more changed sessions than this, and a rebuild is simpler and cheaper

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
			raw, msg.err = runPrivateHarness(ctx, runner, harness, prompt)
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
	if msg.noop {
		return
	}
	s.result = msg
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
			if len(sources) == 16 {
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
