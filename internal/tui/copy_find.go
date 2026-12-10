package tui

import (
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/dexianta/dxh/internal/manager"
)

// clipboardWriter is overridable in tests so unit tests never overwrite the real OS clipboard.
var clipboardWriter = defaultWriteClipboard

func defaultWriteClipboard(text string) error {
	var candidates [][]string
	if runtime.GOOS == "darwin" {
		candidates = [][]string{{"pbcopy"}}
	} else {
		candidates = [][]string{
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		}
	}
	var lastErr error
	for _, argv := range candidates {
		path, err := exec.LookPath(argv[0])
		if err != nil {
			lastErr = err
			continue
		}
		cmd := exec.Command(path, argv[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("no clipboard tool available")
}

// replyCopyHit is where a reply's copy icon is on screen, and the reply it copies.
type replyCopyHit struct {
	y, xStart, xEnd int
	text            string
}

// chatProseTop is the screen row of the first visible timeline line (below the header and
// its divider).
const chatProseTop = 2

// replyCopyHitsFor finds the copy icons on the visible timeline lines: line i of visible is
// timeline line topIdx+i, and a pinned sticky header covers the first two rows.
func replyCopyHitsFor(visible []string, copies []replyCopyTarget, topIdx int, stickyHeader bool) []replyCopyHit {
	if len(copies) == 0 {
		return nil
	}
	text := make(map[int]string, len(copies))
	for _, c := range copies {
		text[c.line] = c.text
	}
	var hits []replyCopyHit
	for i, line := range visible {
		reply, ok := text[topIdx+i]
		if !ok || (stickyHeader && i < 2) {
			continue
		}
		plain := []rune(stripANSISimple(line))
		col, x := -1, 0
		for _, r := range plain {
			if string(r) == replyCopyIcon {
				col = x
			}
			x += runewidth.RuneWidth(r)
		}
		if col >= 0 {
			// A cell either side too, so the small icon is easy to hit.
			hits = append(hits, replyCopyHit{y: chatProseTop + i, xStart: col - 1, xEnd: col + 1, text: reply})
		}
	}
	return hits
}

func (m *Model) copyReply(text string) {
	if err := clipboardWriter(text); err != nil {
		m.setErrorToast("Copy failed: " + err.Error())
		return
	}
	m.setToast(fmt.Sprintf("%s Copied reply (%d chars)", replyCopyIcon, len([]rune(text))))
}

// extractLastAssistantText returns the most recent non-empty assistant message text.
func extractLastAssistantText(snap manager.TaskSnapshot) string {
	for i := len(snap.Timeline) - 1; i >= 0; i-- {
		it := snap.Timeline[i]
		if it.Kind == "assistant" && strings.TrimSpace(it.Text) != "" {
			return strings.TrimSpace(it.Text)
		}
	}
	return ""
}

// extractCodeBlocks extracts fenced code blocks from assistant replies, newest-first.
func extractCodeBlocks(snap manager.TaskSnapshot) []string {
	var blocks []string
	for i := len(snap.Timeline) - 1; i >= 0; i-- {
		it := snap.Timeline[i]
		if it.Kind != "assistant" || !strings.Contains(it.Text, "```") {
			continue
		}
		var msgBlocks []string
		lines := strings.Split(strings.ReplaceAll(it.Text, "\r\n", "\n"), "\n")
		inFence := false
		var cur []string
		for _, ln := range lines {
			trim := strings.TrimSpace(ln)
			if strings.HasPrefix(trim, "```") {
				if !inFence {
					inFence = true
					cur = nil
				} else {
					inFence = false
					if body := strings.TrimRight(strings.Join(cur, "\n"), "\n"); body != "" {
						msgBlocks = append(msgBlocks, body)
					}
					cur = nil
				}
				continue
			}
			if inFence {
				cur = append(cur, ln)
			}
		}
		// Append newest-first within this message too (last code block in reply is #1).
		for j := len(msgBlocks) - 1; j >= 0; j-- {
			blocks = append(blocks, msgBlocks[j])
		}
	}
	return blocks
}

func (m *Model) executeCopyCommand(snap manager.TaskSnapshot, args string) {
	q := strings.ToLower(strings.TrimSpace(args))
	if q == "!" || q == "shell" || q == "cmd" {
		st := m.activeShell()
		if st == nil || strings.TrimSpace(st.Output) == "" {
			m.setToast("No shell output to copy (run !<cmd> first)")
			return
		}
		if err := clipboardWriter(st.Output); err != nil {
			m.setErrorToast("Copy failed: " + err.Error())
			return
		}
		m.setToast(fmt.Sprintf("Copied shell output (%d chars)", len(st.Output)))
		return
	}
	if q == "" {
		text := extractLastAssistantText(snap)
		if text == "" {
			m.setToast("Nothing to copy yet — no assistant reply in this chat")
			return
		}
		if err := clipboardWriter(text); err != nil {
			m.setErrorToast("Copy error: " + err.Error())
			return
		}
		m.setToast(fmt.Sprintf("⧉ Copied last reply (%d chars)", len([]rune(text))))
		return
	}

	idx := 1
	if q != "code" {
		fields := strings.Fields(q)
		numStr := fields[len(fields)-1]
		if n, err := strconv.Atoi(numStr); err == nil && n >= 1 {
			idx = n
		} else {
			m.setToast("Usage: /copy (last reply) · /copy code · /copy 2")
			return
		}
	}
	blocks := extractCodeBlocks(snap)
	if len(blocks) == 0 {
		m.setToast("No fenced code blocks in this conversation")
		return
	}
	if idx > len(blocks) {
		m.setToast(fmt.Sprintf("Only %d code block(s) in this chat", len(blocks)))
		return
	}
	chosen := blocks[idx-1]
	if err := clipboardWriter(chosen); err != nil {
		m.setErrorToast("Copy error: " + err.Error())
		return
	}
	nLines := strings.Count(chosen, "\n") + 1
	m.setToast(fmt.Sprintf("⧉ Copied code block #%d (%d lines)", idx, nLines))
}

// --- Inline in-chat search (/find) ---

func (m *Model) openFindDrawer(initialQuery string) {
	m.prevMode = modeChat
	m.sidebarFocused = false
	m.mode = modeFind
	m.findInput = []rune(strings.TrimSpace(initialQuery))
	m.findMatchIdx = 0
	m.syncFindScroll()
}

// findMatchingLineIndices returns line indices (newest-first, i.e. descending line index)
// in the current chat timeline whose plain text contains query (case-insensitive).
func (m *Model) findMatchingLineIndices(snap manager.TaskSnapshot, query string) (proseLines []string, matches []int) {
	q := strings.ToLower(strings.TrimSpace(query))
	spin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	proseLines = renderTimeline(snap, m.width, m.showThinking, m.expandTools, spin)
	if q == "" {
		return proseLines, nil
	}
	for i := len(proseLines) - 1; i >= 0; i-- {
		plain := strings.ToLower(stripANSISimple(proseLines[i]))
		if strings.Contains(plain, q) {
			matches = append(matches, i)
		}
	}
	return proseLines, matches
}

// stripANSISimple removes CSI and OSC escape sequences for plain-text search matching.
func stripANSISimple(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\x1b' && i+1 < len(s) {
			if s[i+1] == '[' {
				j := i + 2
				for j < len(s) && !((s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= 'a' && s[j] <= 'z')) {
					j++
				}
				if j < len(s) {
					j++
				}
				i = j
				continue
			}
			if s[i+1] == ']' {
				j := i + 2
				for j < len(s) {
					if s[j] == '\x07' {
						j++
						break
					}
					if s[j] == '\x1b' && j+1 < len(s) && s[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				i = j
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func (m *Model) syncFindScroll() {
	snap, ok := m.mgr.Snapshot(m.activeTaskID)
	if !ok {
		m.findTotalMatches = 0
		return
	}
	proseLines, matches := m.findMatchingLineIndices(snap, string(m.findInput))
	m.findTotalMatches = len(matches)
	if len(matches) == 0 {
		m.findMatchIdx = 0
		return
	}
	if m.findMatchIdx < 0 {
		m.findMatchIdx = len(matches) - 1
	}
	if m.findMatchIdx >= len(matches) {
		m.findMatchIdx = 0
	}
	targetLine := matches[m.findMatchIdx]
	approxViewport := max(6, m.height-8)
	// Center targetLine in the viewport: end = total - scrollFromBottom; want targetLine ≈ end - approxViewport/2.
	wantEnd := targetLine + approxViewport/2
	if wantEnd > len(proseLines) {
		wantEnd = len(proseLines)
	}
	if wantEnd < approxViewport {
		wantEnd = min(len(proseLines), approxViewport)
	}
	m.scrollFromBottom = max(0, len(proseLines)-wantEnd)
}

func (m *Model) updateFind(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc":
		m.mode = modeChat
		return m, nil
	case "enter", "down", "ctrl+n":
		if m.findTotalMatches > 0 {
			m.findMatchIdx = (m.findMatchIdx + 1) % m.findTotalMatches
			m.syncFindScroll()
		}
		return m, nil
	case "up", "ctrl+p":
		if len(m.findInput) == 0 || m.findTotalMatches == 0 {
			m.mode = modeChat
			return m, nil
		}
		m.findMatchIdx = (m.findMatchIdx - 1 + m.findTotalMatches) % m.findTotalMatches
		m.syncFindScroll()
		return m, nil
	default:
		m.findInput = editLineBuf(m.findInput, msg)
		m.findMatchIdx = 0
		m.syncFindScroll()
		return m, nil
	}
}

func (m *Model) renderInlineFindPanel(width int) []string {
	q := strings.TrimSpace(string(m.findInput))
	status := styleDim.Render("type to search")
	if q != "" {
		if m.findTotalMatches == 0 {
			status = styleErrBadge.Render("no matches")
		} else {
			status = styleRunBadge.Render(fmt.Sprintf("%d/%d", m.findMatchIdx+1, m.findTotalMatches))
		}
	}
	prefix := "  " + styleSlashCmdBold.Render("/find") + " "
	right := "  " + status + " "
	maxBuf := max(10, width-lipgloss.Width(prefix)-lipgloss.Width(right)-2)
	buf := truncateLeft(string(m.findInput), maxBuf)
	left := prefix + styleText.Render(buf) + m.endCursor()
	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	row1 := left + right
	if gap >= 1 {
		row1 = left + strings.Repeat(" ", gap) + right
	}
	row2 := "  " + styleDim.Render(truncateDisplay("Enter/↓ older match · ↑ newer match · Esc close (keeps scroll)", max(12, width-4)))
	return []string{row1, row2}
}

// markFindMatches adds a crisp accent marker on matching timeline lines while /find is active.
func markFindMatches(lines []string, query string, activeMatchOrdinal int) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || len(lines) == 0 {
		return lines
	}
	out := make([]string, len(lines))
	copy(out, lines)
	ord := 0
	for i := len(out) - 1; i >= 0; i-- {
		plain := strings.ToLower(stripANSISimple(out[i]))
		if !strings.Contains(plain, q) {
			continue
		}
		marker := styleWarnBadge.Render("·")
		if ord == activeMatchOrdinal {
			marker = styleSelectBar.Render("▌")
		}
		if strings.HasPrefix(out[i], " ") {
			out[i] = marker + out[i][1:]
		} else {
			out[i] = marker + out[i]
		}
		ord++
	}
	return out
}
