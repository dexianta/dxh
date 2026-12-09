package tui

import (
	"sort"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *Model) catalogTopicsActive() bool {
	return m.mode == modeCatalog && m.catalogFolder == catalogTabTopics && !m.catalogSearchMode && len(m.catalogQuery) == 0
}

func (m *Model) updateCatalogTopics(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "enter":
		if m.catalogTopics.result.at.IsZero() {
			return m.startCatalogAssistant(""), true
		}
		_, cmd := m.updateCatalogAssistant(msg)
		return cmd, true
	case "r":
		return m.startCatalogAssistant(""), true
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
