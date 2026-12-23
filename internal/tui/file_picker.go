package tui

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/manager"
)

type repoFilesMsg struct {
	hostSeq int
	Cwd     string
	Files   []string
}

type fileCacheEntry struct {
	Files    []string
	LoadedAt time.Time
	Loading  bool
	// A session on another host: when its files were asked for, and why they couldn't be.
	AskedAt time.Time
	Err     string
}

type mentionCandidate struct {
	Kind   string // "session" | "file"
	Label  string
	Detail string
	Insert string
	Score  int
}

const fileCacheTTL = 15 * time.Second

// mentionTokenAtCursor returns (active, atIdx, query) when the composer cursor sits inside
// an @mention token preceded by start-of-input or whitespace (never inside emails like a@b.com).
func mentionTokenAtCursor(runes []rune, pos int) (bool, int, string) {
	if len(runes) == 0 || pos <= 0 {
		return false, -1, ""
	}
	if pos > len(runes) {
		pos = len(runes)
	}
	// Scan backward until whitespace or '@'.
	i := pos - 1
	for i >= 0 {
		r := runes[i]
		if r == '@' {
			if i == 0 || unicode.IsSpace(runes[i-1]) {
				return true, i, string(runes[i+1 : pos])
			}
			return false, -1, ""
		}
		if unicode.IsSpace(r) {
			return false, -1, ""
		}
		i--
	}
	return false, -1, ""
}

// ensureRepoFilesCmd triggers a non-blocking async file list refresh for cwd if stale or missing.
func (m *Model) ensureRepoFilesCmd(cwd string) tea.Cmd {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return nil
	}
	if m.fileCache == nil {
		m.fileCache = make(map[string]fileCacheEntry)
	}
	cur := m.fileCache[cwd]
	if cur.Loading || (!cur.LoadedAt.IsZero() && time.Since(cur.LoadedAt) < fileCacheTTL) {
		return nil
	}
	cur.Loading = true
	m.fileCache[cwd] = cur
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		files := mgr.ListFiles(ctx, cwd)
		return repoFilesMsg{hostSeq: hostSeq, Cwd: cwd, Files: files}
	}
}

// fuzzyMatchScore scores candidate against query using case-insensitive subsequence matching
// with bonuses for basename hits, segment boundaries, and consecutive runs.
func fuzzyMatchScore(candidate, query string) (bool, int) {
	if query == "" {
		return true, 1000 - len(candidate)
	}
	candLow := strings.ToLower(candidate)
	qLow := strings.ToLower(query)

	base := filepath.Base(candLow)
	if base == qLow {
		return true, 5000 - len(candidate)
	}
	if strings.HasPrefix(base, qLow) {
		return true, 4000 - len(candidate)
	}
	if idx := strings.Index(base, qLow); idx >= 0 {
		return true, 3200 - idx*4 - len(candidate)
	}
	if idx := strings.Index(candLow, qLow); idx >= 0 {
		return true, 2600 - idx*2 - len(candidate)
	}

	// Subsequence match across full path.
	qi := 0
	score := 1500
	prevMatch := -2
	baseStart := strings.LastIndexByte(candLow, '/') + 1
	for ci := 0; ci < len(candLow) && qi < len(qLow); ci++ {
		if candLow[ci] == qLow[qi] {
			if ci == prevMatch+1 {
				score += 18
			}
			if ci == 0 || ci == baseStart || candLow[ci-1] == '/' || candLow[ci-1] == '_' || candLow[ci-1] == '-' || candLow[ci-1] == '.' {
				score += 24
			}
			if ci >= baseStart {
				score += 12
			}
			prevMatch = ci
			qi++
		}
	}
	if qi < len(qLow) {
		return false, 0
	}
	return true, score - len(candidate)
}

func (m *Model) mentionDropdownState(snap manager.TaskSnapshot) (bool, int, string, []mentionCandidate, bool) {
	if m.mentionHidden {
		return false, -1, "", nil, false
	}
	active, start, query := mentionTokenAtCursor(m.inputRunes, m.inputPos)
	if !active {
		return false, -1, "", nil, false
	}

	var out []mentionCandidate
	// At start of prompt, include matching sibling sessions first so @session relay stays instant.
	if start == 0 {
		for _, s := range m.mgr.SortedSnapshots() {
			if s.Task.ID == snap.Task.ID {
				continue
			}
			name := strings.TrimSpace(s.Task.Name)
			if name == "" || strings.ContainsAny(name, " \t") {
				continue
			}
			if ok, sc := fuzzyMatchScore(name, query); ok {
				out = append(out, mentionCandidate{
					Kind:   "session",
					Label:  name,
					Detail: string(s.Task.ActiveHarness),
					Insert: "@" + name + " ",
					Score:  sc + 600,
				})
			}
		}
	}

	entry := m.fileCache[snap.Task.Cwd]
	out = rankMentionCandidates(append(out, fileMentionCandidates(entry.Files, query)...))
	return true, start, query, out, entry.Loading
}

// fileMentionCandidates are the files matching query, for the @ dropdown.
func fileMentionCandidates(files []string, query string) []mentionCandidate {
	var out []mentionCandidate
	for _, f := range files {
		if ok, sc := fuzzyMatchScore(f, query); ok {
			out = append(out, mentionCandidate{
				Kind:   "file",
				Label:  f,
				Detail: "file",
				Insert: "@" + f + " ",
				Score:  sc,
			})
		}
	}
	return out
}

// rankMentionCandidates puts the best matches first and keeps the top 20.
func rankMentionCandidates(out []mentionCandidate) []mentionCandidate {
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Label < out[j].Label
	})
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

// mentionMenuKey handles a key while the @ dropdown is open (start and matches from its
// state): moving, inserting, or hiding it. Unhandled keys go on to the composer.
func (m *Model) mentionMenuKey(key string, start int, matches []mentionCandidate) bool {
	if m.mentionCursor >= len(matches) && len(matches) > 0 {
		m.mentionCursor = len(matches) - 1
	}
	switch key {
	case "up", "ctrl+p":
		if len(matches) > 0 {
			m.mentionCursor = (m.mentionCursor + len(matches) - 1) % len(matches)
		}
		return true
	case "down", "ctrl+n":
		if len(matches) > 0 {
			m.mentionCursor = (m.mentionCursor + 1) % len(matches)
		}
		return true
	case "tab", "enter":
		if len(matches) > 0 {
			m.applyMentionCandidate(start, matches[m.mentionCursor])
			return true
		}
	case "esc":
		m.mentionHidden = true
		return true
	}
	return false
}

func (m *Model) applyMentionCandidate(start int, cand mentionCandidate) {
	if start < 0 || start > len(m.inputRunes) || m.inputPos < start {
		return
	}
	ins := []rune(cand.Insert)
	next := make([]rune, 0, len(m.inputRunes)+len(ins))
	next = append(next, m.inputRunes[:start]...)
	next = append(next, ins...)
	next = append(next, m.inputRunes[m.inputPos:]...)
	m.inputRunes = next
	m.inputPos = start + len(ins)
	m.mentionCursor = 0
	m.mentionHidden = false
}

func renderMentionDropdown(query string, matches []mentionCandidate, cursor int, loading bool, width int) []string {
	const maxVisible = 6

	var rows []string
	if len(matches) == 0 {
		msg := "  No matching files or sessions"
		if loading {
			msg = "  Indexing workspace files…"
		} else if query != "" {
			msg = "  No files matching @" + query
		}
		rows = append(rows, styleDim.Render(truncateDisplay(msg, max(12, width-2))))
		return rows
	}

	if cursor < 0 {
		cursor = 0
	}
	if cursor >= len(matches) {
		cursor = len(matches) - 1
	}
	start := 0
	if cursor >= maxVisible {
		start = cursor - maxVisible + 1
	}
	if start+maxVisible > len(matches) {
		start = max(0, len(matches)-maxVisible)
	}
	end := min(len(matches), start+maxVisible)

	for i := start; i < end; i++ {
		c := matches[i]
		isSel := i == cursor
		prefix := "   "
		if isSel {
			prefix = " " + styleSelectBar.Render("▌") + " "
		}

		tag := "file"
		tagStyle := styleDim
		if c.Kind == "session" {
			tag = "session · " + c.Detail
			tagStyle = styleRunBadge
		}
		tagW := lipgloss.Width(tag)
		availPath := max(12, width-len(prefix)-tagW-4)

		var labelStyled string
		if c.Kind == "session" {
			name := truncateDisplay("@"+c.Label, availPath)
			if isSel {
				labelStyled = styleSelectName.Render(name)
			} else {
				labelStyled = styleSlashCmd.Render(name)
			}
		} else {
			shown := truncateLeft(c.Label, availPath)
			dir := filepath.Dir(shown)
			base := filepath.Base(shown)
			if dir == "." || dir == "/" || dir == "" {
				if isSel {
					labelStyled = styleSelectName.Render(shown)
				} else {
					labelStyled = styleText.Render(shown)
				}
			} else {
				if isSel {
					labelStyled = styleMuted.Render(dir+"/") + styleSelectName.Render(base)
				} else {
					labelStyled = styleDim.Render(dir+"/") + styleText.Render(base)
				}
			}
		}

		line := prefix + labelStyled
		gap := max(2, width-lipgloss.Width(line)-tagW-2)
		line += strings.Repeat(" ", gap) + tagStyle.Render(tag)
		rows = append(rows, truncateANSIWidth(line, width))
	}

	hint := "  ↑/↓ pick · Tab/Enter insert @file · Esc dismiss"
	rows = append(rows, styleDim.Render(truncateDisplay(hint, max(12, width-2))))
	return rows
}
