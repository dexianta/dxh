package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/discover"
)

type catalogFolderHistory struct {
	sessions  []discover.Session
	scannedAt time.Time
	loading   bool
	opened    string
}

type catalogFolderHistoryMsg struct {
	hostSeq  int
	sessions []discover.Session
}

func (m *Model) scanCatalogFolderHistory() tea.Cmd {
	history := &m.catalogFolderHistory
	if history.loading || time.Since(history.scannedAt) < time.Minute || strings.TrimSpace(string(m.catalogFolderQuery)) == "" {
		return nil
	}
	history.loading = true
	scanOpts := m.scopedDiscoverOptions(discover.Options{LimitPerProv: catalogSearchLimit, DetailLimit: 1})
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var all []discover.Session
		for _, h := range allHarnesses {
			if list, err := mgr.DiscoverProvider(ctx, h, scanOpts); err == nil {
				all = append(all, list...)
			}
		}
		return catalogFolderHistoryMsg{hostSeq: hostSeq, sessions: all}
	}
}

// Use historical discovery for folder lookup and the opened project. The inbox keeps its recent scan.
func (m *Model) catalogNativeSessions() []discover.Session {
	sessions := m.discoverRes.Sessions
	searching := len(m.catalogFolderQuery) > 0
	history := m.catalogFolderHistory
	if len(history.sessions) == 0 || (!searching && (history.opened == "" || history.opened != m.catalogFolder)) {
		return sessions
	}
	seen := make(map[string]bool, len(sessions))
	for _, session := range sessions {
		seen[sessionKeyFor(session.Harness, session.SessionID, "")] = true
	}
	sessions = slices.Clone(sessions)
	for _, session := range history.sessions {
		if !searching && projectRootForTab(session.Cwd) != history.opened {
			continue
		}
		if key := sessionKeyFor(session.Harness, session.SessionID, ""); !seen[key] {
			sessions = append(sessions, session)
			seen[key] = true
		}
	}
	return sessions
}

func (m *Model) selectCatalogFolder(folder string) tea.Cmd {
	if len(m.catalogFolderQuery) > 0 && !isVirtualFolderTab(folder) {
		m.catalogFolderHistory.opened = folder
	} else if folder != m.catalogFolderHistory.opened {
		m.catalogFolderHistory.opened = ""
	}
	if folder == catalogTabTopics {
		m.catalogSearchMode = false
		m.catalogQuery = nil
	}
	m.catalogFolder = folder
	m.catalogFolderChosen = true
	m.catalogCursor = 0
	m.briefFocus = false
	return m.ensureSelectedPeekCmd()
}

func (m *Model) selectFolderSearchMatch(keepSelection bool) tea.Cmd {
	tabs, _, _ := m.buildCatalog()
	matches := filterFolderTabs(tabs, string(m.catalogFolderQuery))
	if len(matches) == 0 || (keepSelection && slices.ContainsFunc(matches, func(tab folderTab) bool { return tab.Cwd == m.catalogFolder })) {
		return nil
	}
	return m.selectCatalogFolder(matches[0].Cwd)
}
