package tui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
	Cwd      string
	RepoRoot string
	Branch   string
	Files    []diffFileEntry
	Err      string
}

type diffPreviewMsg struct {
	Cwd   string
	Path  string
	Lines []string
	Err   string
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
	return loadDiffListCmd(cwd)
}

func loadDiffListCmd(cwd string) tea.Cmd {
	return func() tea.Msg {
		root, branch, files, errStr := inspectGitDiffSummary(cwd)
		return diffLoadedMsg{
			Cwd:      cwd,
			RepoRoot: root,
			Branch:   branch,
			Files:    files,
			Err:      errStr,
		}
	}
}

func loadDiffPreviewCmd(repoRoot, relPath string, untracked bool) tea.Cmd {
	return func() tea.Msg {
		lines, errStr := inspectGitFileDiff(repoRoot, relPath, untracked)
		return diffPreviewMsg{
			Cwd:   repoRoot,
			Path:  relPath,
			Lines: lines,
			Err:   errStr,
		}
	}
}

func runGitQuiet(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

func inspectGitDiffSummary(cwd string) (repoRoot, branch string, files []diffFileEntry, errStr string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return "", "", nil, "No working directory for this session"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	top, err := runGitQuiet(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", nil, "Not a git repository (" + shortenPath(cwd) + ")"
	}
	repoRoot = strings.TrimSpace(top)

	if br, err := runGitQuiet(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		branch = strings.TrimSpace(br)
	}

	statusOut, err := runGitQuiet(ctx, repoRoot, "status", "--porcelain=v1", "-uall")
	if err != nil {
		return repoRoot, branch, nil, "git status failed: " + err.Error()
	}

	type statPair struct {
		add, del int
		bin      bool
	}
	stats := make(map[string]statPair)
	parseNumstat := func(raw string) {
		for _, ln := range strings.Split(raw, "\n") {
			if ln == "" {
				continue
			}
			parts := strings.SplitN(ln, "\t", 3)
			if len(parts) < 3 {
				continue
			}
			p := parts[2]
			sp := stats[p]
			if parts[0] == "-" || parts[1] == "-" {
				sp.bin = true
			} else {
				a, _ := strconv.Atoi(parts[0])
				d, _ := strconv.Atoi(parts[1])
				sp.add += a
				sp.del += d
			}
			stats[p] = sp
		}
	}
	if ns, err := runGitQuiet(ctx, repoRoot, "diff", "--numstat"); err == nil {
		parseNumstat(ns)
	}
	if ns, err := runGitQuiet(ctx, repoRoot, "diff", "--cached", "--numstat"); err == nil {
		parseNumstat(ns)
	}

	for _, ln := range strings.Split(statusOut, "\n") {
		if len(ln) < 4 {
			continue
		}
		xy := ln[:2]
		pathPart := strings.TrimSpace(ln[3:])
		// Handle renamed paths: "old -> new"
		if idx := strings.LastIndex(pathPart, " -> "); idx >= 0 {
			pathPart = strings.TrimSpace(pathPart[idx+4:])
		}
		pathPart = strings.Trim(pathPart, `"`)
		if pathPart == "" {
			continue
		}

		st := "M"
		untracked := false
		switch {
		case xy == "??":
			st = "?"
			untracked = true
		case strings.ContainsRune(xy, 'A'):
			st = "A"
		case strings.ContainsRune(xy, 'D'):
			st = "D"
		case strings.ContainsRune(xy, 'R'):
			st = "R"
		}

		sp := stats[pathPart]
		if untracked {
			if b, err := os.ReadFile(filepath.Join(repoRoot, pathPart)); err == nil {
				if bytes.IndexByte(b[:min(len(b), 512)], 0) >= 0 {
					sp.bin = true
				} else if len(b) > 0 {
					sp.add = bytes.Count(b, []byte{'\n'})
					if b[len(b)-1] != '\n' {
						sp.add++
					}
				}
			}
		}

		files = append(files, diffFileEntry{
			Status:    st,
			Path:      pathPart,
			Added:     sp.add,
			Deleted:   sp.del,
			Binary:    sp.bin,
			Untracked: untracked,
		})
	}
	return repoRoot, branch, files, ""
}

func inspectGitFileDiff(repoRoot, relPath string, untracked bool) ([]string, string) {
	if repoRoot == "" || relPath == "" {
		return nil, "No file selected"
	}
	if untracked {
		full := filepath.Join(repoRoot, relPath)
		b, err := os.ReadFile(full)
		if err != nil {
			return nil, err.Error()
		}
		if bytes.IndexByte(b[:min(len(b), 512)], 0) >= 0 {
			return []string{"(binary untracked file)"}, ""
		}
		rawLines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		maxL := min(len(rawLines), 400)
		out := make([]string, 0, maxL+2)
		out = append(out, fmt.Sprintf("@@ new file: %s (%d lines) @@", relPath, len(rawLines)))
		for i := 0; i < maxL; i++ {
			out = append(out, "+"+rawLines[i])
		}
		if len(rawLines) > maxL {
			out = append(out, fmt.Sprintf("… (%d more lines)", len(rawLines)-maxL))
		}
		return out, ""
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := runGitQuiet(ctx, repoRoot, "diff", "--no-color", "HEAD", "--", relPath)
	if err != nil || strings.TrimSpace(raw) == "" {
		// Unborn HEAD (no commits yet) or staged-only fallback.
		w, _ := runGitQuiet(ctx, repoRoot, "diff", "--no-color", "--", relPath)
		c, _ := runGitQuiet(ctx, repoRoot, "diff", "--no-color", "--cached", "--", relPath)
		raw = strings.TrimSpace(c + "\n" + w)
	}
	if strings.TrimSpace(raw) == "" {
		return []string{"(no textual diff available)"}, ""
	}
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	if len(lines) > 500 {
		extra := len(lines) - 500
		lines = append(lines[:500], fmt.Sprintf("… (%d more diff lines)", extra))
	}
	return lines, ""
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
			return m, loadDiffPreviewCmd(m.diffRepoRoot, f.Path, f.Untracked)
		}
		return m, loadDiffListCmd(m.diffCwd)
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
			return m, loadDiffPreviewCmd(m.diffRepoRoot, f.Path, f.Untracked)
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
