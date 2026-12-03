package tui

import (
	"context"
	"os/exec"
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
	Cwd    string
	Branch string
	Hash   string
	Dirty  bool
}

const gitStatusTTL = 5 * time.Second

func (m *Model) ensureGitStatusCmd(cwd string) tea.Cmd {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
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

	return func() tea.Msg {
		branch, hash, dirty := probeGitStatus(clean)
		return gitStatusMsg{
			Cwd:    clean,
			Branch: branch,
			Hash:   hash,
			Dirty:  dirty,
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

func probeGitStatus(cwd string) (branch, hash string, dirty bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", cwd, "status", "--porcelain=v2", "--branch")
	out, err := cmd.Output()
	if err != nil {
		return "", "", false
	}
	return parseGitPorcelainV2(string(out))
}

func parseGitPorcelainV2(out string) (branch, hash string, dirty bool) {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "# ") {
			switch {
			case strings.HasPrefix(line, "# branch.oid "):
				oid := strings.TrimSpace(strings.TrimPrefix(line, "# branch.oid "))
				if oid != "" && oid != "(initial)" {
					if len(oid) > 7 {
						oid = oid[:7]
					}
					hash = oid
				}
			case strings.HasPrefix(line, "# branch.head "):
				head := strings.TrimSpace(strings.TrimPrefix(line, "# branch.head "))
				if head == "(detached)" || head == "HEAD" {
					branch = "detached"
				} else {
					branch = head
				}
			}
			continue
		}
		dirty = true
	}
	return branch, hash, dirty
}

func parseGitPorcelainBranch(out string) (branch string, dirty bool) {
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if i == 0 && strings.HasPrefix(line, "## ") {
			head := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			head = strings.TrimPrefix(head, "No commits yet on ")
			head = strings.TrimPrefix(head, "Initial commit on ")
			if idx := strings.Index(head, "..."); idx >= 0 {
				head = head[:idx]
			}
			if strings.HasPrefix(head, "HEAD ") || head == "HEAD" {
				branch = "detached"
			} else {
				branch = strings.TrimSpace(head)
			}
			continue
		}
		if strings.TrimSpace(line) != "" {
			dirty = true
		}
	}
	return branch, dirty
}
