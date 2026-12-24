package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

// A clear changes this window's view only. Save short excerpts separately so
// searches still work after an idle agent is swept or the window closes.
type hqSearch struct {
	records []hq.Record
	query   []rune
	cursor  int
}

func (m *Model) clearHQ(root string) {
	snap, ok := m.mgr.Snapshot(root)
	if !ok {
		m.setErrorToast("HQ unavailable")
		return
	}
	var workers []manager.TaskSnapshot
	for _, it := range m.hqItems(root) {
		if !it.isCoordinator && it.canClear() {
			workers = append(workers, it.snap)
		}
	}
	hidden, err := hq.Clear(m.mgr, snap, workers, m.hqCleared)
	if err != nil {
		m.setErrorToast(err.Error())
		return
	}
	if len(hidden) == 0 {
		m.setToast("No completed work to clear")
		return
	}
	if m.hqCleared == nil {
		m.hqCleared = make(map[string]time.Time)
	}
	for id, at := range hidden {
		m.hqCleared[id] = at
	}
	m.resetHQViewport()
	m.setToast("View cleared · /hq history to search · /hq restore to undo")
}

func (m *Model) resetHQViewport() {
	m.tlCache = timelineRenderCache{}
	m.scrollFromBottom, m.hqSideScroll = 0, 0
	m.scrollAnchorTaskID = ""
	m.hqSelectionID = m.activeTaskID
}

func (m *Model) hqCommand(s manager.TaskSnapshot, args string) tea.Cmd {
	root := m.hqRootID(s.Task.ID)
	action, q, _ := strings.Cut(strings.TrimSpace(args), " ")
	if action == "" {
		if root != "" {
			return m.jumpToHQTask(root)
		}
		return m.openHQ(s.Task.Cwd)
	}
	if root == "" {
		m.setToast("Open an HQ with /hq first")
		return nil
	}
	switch action {
	case "history":
		records, err := hq.History(m.mgr, root)
		if err != nil {
			m.setErrorToast("Could not load HQ history")
			return nil
		}
		m.hqSearch = hqSearch{query: []rune(strings.TrimSpace(q)), records: records}
		m.toast = ""
		m.prevMode, m.mode = modeChat, modeHQHistory
	case "clear", "restore":
		if q != "" || root != s.Task.ID {
			m.setToast("Use /hq clear or /hq restore in the coordinator")
			return nil
		}
		if action == "clear" {
			m.clearHQ(root)
			return nil
		}
		for id := range m.hqCleared {
			if m.hqRootID(id) == root {
				delete(m.hqCleared, id)
			}
		}
		m.resetHQViewport()
		m.setToast("HQ restored")
	default:
		m.setToast("Use /hq, /hq clear, /hq history [text] or /hq restore")
	}
	return nil
}

func (h *hqSearch) matches() []hq.Record {
	return hq.Search(h.records, string(h.query))
}

func (m *Model) updateHQHistory(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	h := &m.hqSearch
	switch msg.String() {
	case "esc", "ctrl+c":
		m.mode = modeChat
	case "up":
		h.cursor = max(0, h.cursor-1)
	case "down":
		h.cursor = max(0, min(h.cursor+1, len(h.matches())-1))
	case "enter":
		matches := h.matches()
		if h.cursor >= len(matches) {
			return m, nil
		}
		r := matches[h.cursor]
		if _, ok := m.mgr.SnapshotMeta(r.ID); !ok {
			m.setToast("Session archived · summary retained")
			return m, nil
		}
		delete(m.hqCleared, r.ID)
		cmd := m.jumpToHQTask(r.ID)
		m.resetHQViewport()
		return m, cmd
	default:
		h.query = editLineBuf(h.query, msg)
		h.cursor = 0
	}
	return m, nil
}

func (m *Model) viewHQHistory() string {
	h := &m.hqSearch
	hits := h.matches()
	width := max(1, m.width-4)
	lines := []string{styleBrand.Render(fmt.Sprintf("  ◈ HQ HISTORY (%d)", len(hits))), "  / " + stripTerminalControl(string(h.query)) + "_", styleDivider.Render(strings.Repeat("─", m.width))}
	// Leave room for the selected request and result below the list.
	rows := max(1, (m.height-5)/2)
	start := max(0, h.cursor-rows+1)
	for i := start; i < min(start+rows, len(hits)); i++ {
		r := hits[i]
		line := r.At.Local().Format("Jan 02 15:04") + "  " + r.Name + " · " + r.Request
		if i == h.cursor {
			lines = append(lines, stylePromptCaret.Render("▸ "+line))
		} else {
			lines = append(lines, "  "+line)
		}
	}
	if len(hits) == 0 {
		lines = append(lines, "  No saved summaries match.")
	} else {
		r := hits[h.cursor]
		lines = append(lines, "")
		for _, txt := range []string{r.Result, r.Request} {
			for _, line := range wrapPlain(txt, width) {
				lines = append(lines, "  "+styleMuted.Render(line))
			}
		}
	}
	for len(lines) < m.height-1 {
		lines = append(lines, "")
	}
	lines = lines[:m.height-1]
	hint := "  ↑↓ select · Enter open session · Esc back"
	if m.toast != "" {
		hint = "  " + m.toast
	}
	lines = append(lines, styleDim.Render(hint))
	for i, line := range lines {
		lines[i] = clipANSIWidth(line, m.width)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) visibleHQTimeline(snap manager.TaskSnapshot) manager.TaskSnapshot {
	// Hide only the rendered prefix. /find still searches the full session.
	if cutoff, ok := m.hqCleared[snap.Task.ID]; ok && m.hqRootID(snap.Task.ID) == snap.Task.ID {
		for len(snap.Timeline) > 0 && !snap.Timeline[0].Timestamp.After(cutoff) {
			snap.Timeline = snap.Timeline[1:]
		}
		snap.HasOlderHistory = false
		if len(snap.Timeline) == 0 && snap.Task.State == core.StateIdle {
			snap.Timeline = []manager.TimelineItem{{Kind: "system", Text: "View cleared · /hq history to search · /hq restore to show earlier work", Timestamp: cutoff}}
		}
	}
	return snap
}
