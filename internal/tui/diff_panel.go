package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	diffSubList = iota
	diffSubPreview
)

type diffFileEntry struct {
	Status    string // M, A, D, R, ?
	Path      string
	Added     int
	Deleted   int
	Binary    bool
	Untracked bool
}

type diffLoadedMsg struct {
	hostSeq  int
	Cwd      string
	RepoRoot string
	Branch   string
	Files    []diffFileEntry
	Err      string
}

type diffPreviewMsg struct {
	hostSeq int
	Cwd     string
	Path    string
	Lines   []string
	Err     string
}

func (m *Model) openDiffPanel(cwd string) tea.Cmd {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	m.mode = modeDiff
	m.diffCwd = cwd
	m.diffSubMode = diffSubList
	m.diffCursor = 0
	m.diffPreviewScroll = 0
	m.diffPreviewPath = ""
	m.diffPreviewLines = nil
	m.diffLoading = true
	m.diffErr = ""
	return m.loadDiffListCmd(cwd)
}

func (m *Model) loadDiffListCmd(cwd string) tea.Cmd {
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		sum := mgr.GitDiffSummary(ctx, cwd)
		files := make([]diffFileEntry, len(sum.Files))
		for i, f := range sum.Files {
			files[i] = diffFileEntry{
				Status:    f.Status,
				Path:      f.Path,
				Added:     f.Added,
				Deleted:   f.Deleted,
				Binary:    f.Binary,
				Untracked: f.Untracked,
			}
		}
		return diffLoadedMsg{
			hostSeq:  hostSeq,
			Cwd:      cwd,
			RepoRoot: sum.RepoRoot,
			Branch:   sum.Branch,
			Files:    files,
			Err:      sum.Err,
		}
	}
}

func (m *Model) loadDiffPreviewCmd(repoRoot, relPath string, untracked bool) tea.Cmd {
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		lines, errStr := mgr.GitFileDiff(ctx, repoRoot, relPath, untracked)
		return diffPreviewMsg{
			hostSeq: hostSeq,
			Cwd:     repoRoot,
			Path:    relPath,
			Lines:   lines,
			Err:     errStr,
		}
	}
}

func (m *Model) updateDiff(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "q":
		if m.diffSubMode == diffSubPreview {
			m.diffSubMode = diffSubList
			m.diffPreviewScroll = 0
			return m, nil
		}
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
		} else {
			m.mode = modeCatalog
		}
		return m, nil
	case "r":
		m.diffLoading = true
		if m.diffSubMode == diffSubPreview && m.diffCursor >= 0 && m.diffCursor < len(m.diffFiles) {
			f := m.diffFiles[m.diffCursor]
			return m, m.loadDiffPreviewCmd(m.diffRepoRoot, f.Path, f.Untracked)
		}
		return m, m.loadDiffListCmd(m.diffCwd)
	}

	if m.diffSubMode == diffSubPreview {
		switch msg.String() {
		case "left", "h":
			m.diffSubMode = diffSubList
			m.diffPreviewScroll = 0
		case "up", "k":
			if m.diffPreviewScroll > 0 {
				m.diffPreviewScroll--
			}
		case "down", "j":
			if m.diffPreviewScroll+1 < len(m.diffPreviewLines) {
				m.diffPreviewScroll++
			}
		case "pgup":
			m.diffPreviewScroll = max(0, m.diffPreviewScroll-8)
		case "pgdown":
			m.diffPreviewScroll = min(max(0, len(m.diffPreviewLines)-1), m.diffPreviewScroll+8)
		}
		return m, nil
	}

	// List submode
	switch msg.String() {
	case "up", "k":
		if m.diffCursor > 0 {
			m.diffCursor--
		}
	case "down", "j":
		if m.diffCursor+1 < len(m.diffFiles) {
			m.diffCursor++
		}
	case "enter", "right", "l", "v":
		if len(m.diffFiles) > 0 && m.diffCursor < len(m.diffFiles) {
			f := m.diffFiles[m.diffCursor]
			m.diffSubMode = diffSubPreview
			m.diffPreviewPath = f.Path
			m.diffPreviewLines = nil
			m.diffPreviewScroll = 0
			m.diffLoading = true
			return m, m.loadDiffPreviewCmd(m.diffRepoRoot, f.Path, f.Untracked)
		}
	}
	return m, nil
}

func (m *Model) renderInlineDiffPanel(width int) []string {
	var totalAdd, totalDel int
	for _, f := range m.diffFiles {
		totalAdd += f.Added
		totalDel += f.Deleted
	}

	// Header
	title := "Git Diff"
	if m.diffBranch != "" {
		title += " · " + m.diffBranch
	}
	head := "  " + styleDrawerTitle.Render(title)
	if len(m.diffFiles) > 0 {
		summary := fmt.Sprintf("  %d files", len(m.diffFiles))
		if len(m.diffFiles) == 1 {
			summary = "  1 file"
		}
		head += styleDim.Render(summary)
		if totalAdd > 0 {
			head += " " + styleToolOK.Render(fmt.Sprintf("+%d", totalAdd))
		}
		if totalDel > 0 {
			head += " " + styleErrBadge.Render(fmt.Sprintf("-%d", totalDel))
		}
	}
	if m.diffLoading {
		head += "  " + styleDim.Render("loading…")
	}
	lines := []string{truncateANSIWidth(head, width)}

	if m.diffErr != "" {
		lines = append(lines, "  "+styleError.Render(truncateDisplay(m.diffErr, max(12, width-4))))
		lines = append(lines, styleDim.Render("  r refresh · Esc close"))
		return lines
	}

	if m.diffSubMode == diffSubPreview {
		subHead := "  " + styleRunBadge.Render(truncateLeft(m.diffPreviewPath, max(12, width-24)))
		lines = append(lines, truncateANSIWidth(subHead, width))

		const maxPreviewRows = 10
		if len(m.diffPreviewLines) == 0 {
			if m.diffLoading {
				lines = append(lines, "  "+styleDim.Render("Loading file diff…"))
			} else {
				lines = append(lines, "  "+styleDim.Render("(empty diff)"))
			}
		} else {
			start := m.diffPreviewScroll
			if start >= len(m.diffPreviewLines) {
				start = max(0, len(m.diffPreviewLines)-1)
			}
			end := min(len(m.diffPreviewLines), start+maxPreviewRows)
			for _, raw := range m.diffPreviewLines[start:end] {
				clean := strings.ReplaceAll(raw, "\t", "  ")
				trunc := truncateDisplay(clean, max(10, width-4))
				var styled string
				switch {
				case strings.HasPrefix(clean, "+++") || strings.HasPrefix(clean, "---") || strings.HasPrefix(clean, "diff --git"):
					styled = styleBold.Render(trunc)
				case strings.HasPrefix(clean, "@@"):
					styled = styleRunBadge.Render(trunc)
				case strings.HasPrefix(clean, "+"):
					styled = styleToolOK.Render(trunc)
				case strings.HasPrefix(clean, "-"):
					styled = styleError.Render(trunc)
				default:
					styled = styleMuted.Render(trunc)
				}
				lines = append(lines, "  "+styled)
			}
		}
		hint := "  ↑/↓ scroll · ← back to files · r refresh · Esc close"
		if len(m.diffPreviewLines) > maxPreviewRows {
			hint = fmt.Sprintf("  %d/%d · ↑/↓ scroll · ← back · Esc close", min(m.diffPreviewScroll+1, len(m.diffPreviewLines)), len(m.diffPreviewLines))
		}
		lines = append(lines, styleDim.Render(truncateDisplay(hint, max(12, width-2))))
		return lines
	}

	// File list view
	if len(m.diffFiles) == 0 {
		if m.diffLoading {
			lines = append(lines, "  "+styleDim.Render("Checking working tree…"))
		} else {
			lines = append(lines, "  "+styleToolOK.Render("✓")+" "+styleMuted.Render("Working tree clean — no uncommitted changes"))
		}
		lines = append(lines, styleDim.Render("  r refresh · Esc close"))
		return lines
	}

	const maxVisible = 8
	if m.diffCursor >= len(m.diffFiles) {
		m.diffCursor = len(m.diffFiles) - 1
	}
	if m.diffCursor < 0 {
		m.diffCursor = 0
	}
	start := 0
	if m.diffCursor >= maxVisible {
		start = m.diffCursor - maxVisible + 1
	}
	if start+maxVisible > len(m.diffFiles) {
		start = max(0, len(m.diffFiles)-maxVisible)
	}
	end := min(len(m.diffFiles), start+maxVisible)

	for i := start; i < end; i++ {
		f := m.diffFiles[i]
		isSel := i == m.diffCursor
		prefix := "   "
		if isSel {
			prefix = " " + styleSelectBar.Render("▌") + " "
		}
		stStyle := styleWarnBadge
		switch f.Status {
		case "A", "?":
			stStyle = styleToolOK
		case "D":
			stStyle = styleErrBadge
		case "R":
			stStyle = styleRunBadge
		}

		var statStr string
		if f.Binary {
			statStr = styleDim.Render("bin")
		} else {
			var sp []string
			if f.Added > 0 {
				sp = append(sp, styleToolOK.Render(fmt.Sprintf("+%d", f.Added)))
			}
			if f.Deleted > 0 {
				sp = append(sp, styleError.Render(fmt.Sprintf("-%d", f.Deleted)))
			}
			statStr = strings.Join(sp, " ")
		}
		statW := lipgloss.Width(statStr)
		pathBudget := max(12, width-len(prefix)-4-statW-3)
		shownPath := truncateLeft(f.Path, pathBudget)
		pathStyled := styleText.Render(shownPath)
		if isSel {
			pathStyled = styleSelectName.Render(shownPath)
		}

		row := prefix + stStyle.Render(f.Status) + " " + pathStyled
		if statStr != "" {
			gap := max(2, width-lipgloss.Width(row)-statW-2)
			row += strings.Repeat(" ", gap) + statStr
		}
		lines = append(lines, truncateANSIWidth(row, width))
	}

	hint := "  ↑/↓ select · Enter preview diff · r refresh · Esc close"
	lines = append(lines, styleDim.Render(truncateDisplay(hint, max(12, width-2))))
	return lines
}
