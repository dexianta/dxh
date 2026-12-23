package tui

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type gitStatusInfo struct {
	Branch    string
	Hash      string
	Dirty     bool
	CheckedAt time.Time
	InFlight  bool
}

type gitStatusMsg struct {
	hostSeq int
	Cwd     string
	Branch  string
	Hash    string
	Dirty   bool
}

const gitStatusTTL = 5 * time.Second

func (m *Model) ensureGitStatusCmd(cwd string) tea.Cmd {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || m.mgr == nil {
		return nil
	}
	clean := filepath.Clean(cwd)
	if m.gitCache == nil {
		m.gitCache = make(map[string]gitStatusInfo)
	}
	if info, ok := m.gitCache[clean]; ok {
		if info.InFlight || time.Since(info.CheckedAt) < gitStatusTTL {
			return nil
		}
		info.InFlight = true
		m.gitCache[clean] = info
	} else {
		m.gitCache[clean] = gitStatusInfo{InFlight: true}
	}

	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		info := mgr.GitStatus(ctx, clean)
		return gitStatusMsg{
			hostSeq: hostSeq,
			Cwd:     clean,
			Branch:  info.Branch,
			Hash:    info.Hash,
			Dirty:   info.Dirty,
		}
	}
}

func (m *Model) cachedGitStatus(cwd string) (branch, hash string, dirty bool, ok bool) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || m.gitCache == nil {
		return "", "", false, false
	}
	info, exists := m.gitCache[filepath.Clean(cwd)]
	if !exists || info.Branch == "" {
		return "", "", false, false
	}
	return info.Branch, info.Hash, info.Dirty, true
}
