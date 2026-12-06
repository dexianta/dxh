package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

type dockItemKind int

const (
	dockItemBgTask dockItemKind = iota
	dockItemSubagent
)

type dockItem struct {
	Kind     dockItemKind
	Key      string
	BgTask   core.BgTaskInfo
	Subagent core.SubagentInfo
}

type dockDetailLoadedMsg struct {
	key   string
	lines []string
	err   string
}

func dockInspectItems(snap manager.TaskSnapshot) []dockItem {
	var out []dockItem
	for _, bt := range snap.BgTasks {
		key := "bg:" + bt.ID
		if bt.ID == "" {
			key = "bg:" + bt.Command
		}
		out = append(out, dockItem{
			Kind:   dockItemBgTask,
			Key:    key,
			BgTask: bt,
		})
	}
	var runningSubs, otherSubs []core.SubagentInfo
	for _, s := range snap.Subagents {
		if s.Status == "running" {
			runningSubs = append(runningSubs, s)
		} else {
			otherSubs = append(otherSubs, s)
		}
	}
	subs := runningSubs
	if len(subs) == 0 && len(out) == 0 {
		subs = otherSubs
	}
	for _, s := range subs {
		key := "sub:" + s.ID
		if s.ID == "" {
			key = "sub:" + s.Role
		}
		out = append(out, dockItem{
			Kind:     dockItemSubagent,
			Key:      key,
			Subagent: s,
		})
	}
	return out
}

func (m *Model) openDockInspect(snap manager.TaskSnapshot, cursor int) tea.Cmd {
	items := dockInspectItems(snap)
	if len(items) == 0 {
		return nil
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= len(items) {
		cursor = len(items) - 1
	}
	m.prevMode = modeChat
	m.mode = modeDockInspect
	m.sidebarFocused = false
	m.dockCursor = cursor
	m.dockScroll = 0
	m.dockExpanded = true
	m.dockRefreshTicks = 0
	return m.loadDockDetailCmd(items[cursor])
}

func (m *Model) loadDockDetailCmd(item dockItem) tea.Cmd {
	key := item.Key
	if item.Kind == dockItemBgTask {
		logPath := item.BgTask.LogPath
		if logPath == "" {
			return nil
		}
		return func() tea.Msg {
			lines, err := readTailTextFile(logPath, 32*1024, 120)
			if err != nil {
				return dockDetailLoadedMsg{key: key, err: err.Error()}
			}
			return dockDetailLoadedMsg{key: key, lines: lines}
		}
	}
	trPath := item.Subagent.Transcript
	if trPath == "" {
		return nil
	}
	return func() tea.Msg {
		lines, err := readSubagentTranscriptTail(trPath, 64*1024, 40)
		if err != nil {
			return dockDetailLoadedMsg{key: key, err: err.Error()}
		}
		return dockDetailLoadedMsg{key: key, lines: lines}
	}
}

// readTailTextFile reads the tail of a live task log file, normalizing carriage-return
// progress overwrites (\r) so terminal spinners/progress bars render cleanly.
func readTailTextFile(path string, maxBytes int64, maxLines int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	if size == 0 {
		return nil, nil
	}
	offset := int64(0)
	if size > maxBytes {
		offset = size - maxBytes
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil, err
	}
	if offset > 0 {
		if nl := bytes.IndexByte(data, '\n'); nl >= 0 && nl+1 < len(data) {
			data = data[nl+1:]
		}
	}

	rawLines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	var out []string
	for _, ln := range rawLines {
		// Keep the final segment after any bare \r progress-bar overwrite.
		if cr := strings.LastIndexByte(ln, '\r'); cr >= 0 {
			ln = ln[cr+1:]
		}
		clean := stripANSIForDock(ln)
		out = append(out, clean)
	}
	// Drop trailing empty lines caused by final newline.
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	if maxLines > 0 && len(out) > maxLines {
		out = out[len(out)-maxLines:]
	}
	return out, nil
}

// stripANSIForDock strips raw ANSI escapes from background command logs so they never
// corrupt the TUI layout or terminal state.
func stripANSIForDock(s string) string {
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
		if s[i] == '\t' {
			b.WriteString("  ")
			i++
			continue
		}
		if s[i] < 0x20 {
			i++
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// readSubagentTranscriptTail extracts recent readable tool calls / messages from a subagent's JSONL transcript.
func readSubagentTranscriptTail(path string, maxBytes int64, maxLines int) ([]string, error) {
	rawLines, err := readTailTextFile(path, maxBytes, maxLines)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ln := range rawLines {
		ln = strings.TrimSpace(ln)
		if ln == "" || ln[0] != '{' {
			continue
		}
		var row struct {
			Type      string          `json:"type"`
			Content   string          `json:"content"`
			Thinking  string          `json:"thinking"`
			Message   json.RawMessage `json:"message"`
			ToolCalls []struct {
				Name string          `json:"name"`
				Args json.RawMessage `json:"args"`
			} `json:"tool_calls"`
		}
		if json.Unmarshal([]byte(ln), &row) != nil {
			continue
		}
		if len(row.Message) > 0 && (row.Type == "assistant" || row.Type == "user") {
			// Claude Code subagent transcript (subagents/agent-<id>.jsonl).
			out = append(out, claudeTranscriptRowLines(row.Type, row.Message)...)
			continue
		}
		switch row.Type {
		case "PLANNER_RESPONSE":
			for _, tc := range row.ToolCalls {
				if tc.Name != "" {
					out = append(out, "● "+tc.Name)
				}
			}
			if txt := strings.TrimSpace(row.Content); txt != "" {
				first := strings.SplitN(txt, "\n", 2)[0]
				out = append(out, "▸ "+first)
			} else if th := strings.TrimSpace(row.Thinking); th != "" {
				first := strings.SplitN(th, "\n", 2)[0]
				out = append(out, "○ "+first)
			}
		case "USER_INPUT":
			if txt := strings.TrimSpace(row.Content); txt != "" {
				first := strings.SplitN(txt, "\n", 2)[0]
				out = append(out, "┃ "+first)
			}
		}
	}
	if len(out) > 24 {
		out = out[len(out)-24:]
	}
	return out, nil
}

// claudeTranscriptRowLines renders one Claude transcript message as compact dock lines:
// "● Tool arg" for tool calls, "▸ text" for replies, "┃ prompt" for the task prompt.
func claudeTranscriptRowLines(typ string, raw json.RawMessage) []string {
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &msg) != nil {
		return nil
	}
	firstLine := func(s string) string {
		return strings.SplitN(strings.TrimSpace(s), "\n", 2)[0]
	}
	var text string
	if json.Unmarshal(msg.Content, &text) == nil {
		if typ == "user" && strings.TrimSpace(text) != "" {
			return []string{"┃ " + firstLine(text)}
		}
		if strings.TrimSpace(text) != "" {
			return []string{"▸ " + firstLine(text)}
		}
		return nil
	}
	var blocks []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(msg.Content, &blocks) != nil {
		return nil
	}
	var out []string
	for _, b := range blocks {
		switch b.Type {
		case "tool_use":
			line := "● " + b.Name
			if arg := claudeToolArgPreview(b.Input); arg != "" {
				line += " " + arg
			}
			out = append(out, line)
		case "text":
			if strings.TrimSpace(b.Text) == "" {
				continue
			}
			if typ == "user" {
				out = append(out, "┃ "+firstLine(b.Text))
			} else {
				out = append(out, "▸ "+firstLine(b.Text))
			}
		}
	}
	return out
}

// claudeToolArgPreview picks the most telling argument of a Claude tool call.
func claudeToolArgPreview(raw json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	for _, k := range []string{"command", "file_path", "pattern", "path", "url", "query", "description", "prompt"} {
		if v, ok := in[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.SplitN(strings.TrimSpace(v), "\n", 2)[0]
		}
	}
	return ""
}

func (m *Model) updateDockInspect(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	snap, ok := m.mgr.Snapshot(m.activeTaskID)
	if !ok {
		m.mode = modeChat
		return m, nil
	}
	items := dockInspectItems(snap)
	if len(items) == 0 {
		m.mode = modeChat
		return m, nil
	}
	if m.dockCursor >= len(items) {
		m.dockCursor = len(items) - 1
	}
	if m.dockCursor < 0 {
		m.dockCursor = 0
	}

	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "q":
		m.mode = modeChat
		return m, nil
	case "up", "k":
		if m.dockCursor > 0 {
			m.dockCursor--
			m.dockScroll = 0
			return m, m.loadDockDetailCmd(items[m.dockCursor])
		}
		// At top of dock drawer -> return smoothly back up to the composer!
		m.mode = modeChat
		return m, nil
	case "down", "j":
		if m.dockCursor < len(items)-1 {
			m.dockCursor++
			m.dockScroll = 0
			return m, m.loadDockDetailCmd(items[m.dockCursor])
		}
		if m.dockExpanded && m.dockScroll > 0 {
			m.dockScroll = max(0, m.dockScroll-2)
		}
		return m, nil
	case "enter", " ":
		m.dockExpanded = !m.dockExpanded
		if m.dockExpanded {
			m.dockScroll = 0
			return m, m.loadDockDetailCmd(items[m.dockCursor])
		}
		return m, nil
	case "pgup", "ctrl+up":
		m.dockScroll += 5
		return m, nil
	case "pgdown", "ctrl+down":
		m.dockScroll = max(0, m.dockScroll-5)
		return m, nil
	case "r":
		m.setToast("Refreshed task output")
		return m, m.loadDockDetailCmd(items[m.dockCursor])
	case "o":
		it := items[m.dockCursor]
		target := ""
		if it.Kind == dockItemBgTask && it.BgTask.LogPath != "" {
			target = "file://" + it.BgTask.LogPath
		} else if it.Kind == dockItemSubagent && it.Subagent.Transcript != "" {
			target = "file://" + it.Subagent.Transcript
		}
		if target == "" {
			m.setToast("No log or transcript file available")
			return m, nil
		}
		if lbl, err := openLinkTarget(target); err != nil {
			m.setErrorToast("Open error: " + err.Error())
		} else {
			m.setToast("↗ Opened " + truncateDisplay(lbl, 36))
		}
		return m, nil
	case "c":
		it := items[m.dockCursor]
		var toCopy string
		if it.Kind == dockItemBgTask {
			if it.BgTask.FullCommand != "" {
				toCopy = it.BgTask.FullCommand
			} else {
				toCopy = it.BgTask.Command
			}
			if lines := m.dockLogs[it.Key]; len(lines) > 0 {
				toCopy += "\n\n--- log tail ---\n" + strings.Join(lines, "\n")
			}
		} else {
			toCopy = it.Subagent.Role + ": " + it.Subagent.Activity
		}
		if err := clipboardWriter(toCopy); err != nil {
			m.setErrorToast("Clipboard error: " + err.Error())
		} else {
			m.setToast("Copied task details to clipboard")
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) renderInlineDockPanel(width int) []string {
	snap, ok := m.mgr.Snapshot(m.activeTaskID)
	if !ok {
		return nil
	}
	items := dockInspectItems(snap)
	if len(items) == 0 {
		return []string{
			"  " + styleMuted.Render("All background tasks & subagents finished — press Esc or ↑ to return"),
		}
	}
	if m.dockCursor >= len(items) {
		m.dockCursor = len(items) - 1
	}
	if m.dockCursor < 0 {
		m.dockCursor = 0
	}

	spin := spinnerFrames[m.spinnerIdx]
	maxPanelLines := min(18, max(8, m.height/2))

	// Title row
	bgCount := len(snap.BgTasks)
	subCount := len(items) - bgCount
	var titleText string
	switch {
	case bgCount > 0 && subCount > 0:
		titleText = fmt.Sprintf("%d background · %d subagent", bgCount, subCount)
	case bgCount == 1:
		titleText = "1 background task"
	case bgCount > 1:
		titleText = fmt.Sprintf("%d background tasks", bgCount)
	case subCount == 1:
		titleText = "1 subagent"
	default:
		titleText = fmt.Sprintf("%d subagents", subCount)
	}
	leftHead := "  " + styleRunBadge.Render(spin+" "+titleText)
	hint := styleDim.Render("↑ back · ↑↓ pick · PgUp/Dn log · o open · c copy · Esc close")
	if width < 96 {
		hint = styleDim.Render("↑ back · PgUp/Dn log · o open · Esc")
	}
	headRow := leftHead
	if gap := width - lipgloss.Width(leftHead) - lipgloss.Width(hint) - 1; gap >= 2 {
		headRow = leftHead + strings.Repeat(" ", gap) + hint
	}

	var out []string
	out = append(out, headRow)

	// Selectable item list (capped to 4 visible rows so detail pane gets generous space).
	maxListRows := min(4, len(items))
	listStart := 0
	if m.dockCursor >= maxListRows {
		listStart = m.dockCursor - maxListRows + 1
	}
	listEnd := min(len(items), listStart+maxListRows)
	for i := listStart; i < listEnd; i++ {
		it := items[i]
		selected := i == m.dockCursor
		bg := func(st lipgloss.Style) lipgloss.Style {
			if selected {
				return st.Background(colorSelectBg)
			}
			return st
		}
		sp := func(n int) string {
			if n <= 0 {
				return ""
			}
			s := strings.Repeat(" ", n)
			if selected {
				return bg(lipgloss.NewStyle()).Render(s)
			}
			return s
		}
		bar := sp(1)
		if selected {
			bar = bg(styleSelectBar).Render("▌")
		}
		var glyph, primary, meta string
		if it.Kind == dockItemBgTask {
			glyph = bg(styleRunBadge).Render("◷")
			if it.BgTask.Summary != "" {
				primary = it.BgTask.Summary + " · " + strings.Join(strings.Fields(it.BgTask.Command), " ")
			} else {
				primary = strings.Join(strings.Fields(it.BgTask.Command), " ")
			}
			if !it.BgTask.UpdatedAt.IsZero() {
				meta = formatRelativeTime(it.BgTask.UpdatedAt, time.Now())
			}
		} else {
			glyph = bg(styleRunBadge).Render("◈")
			primary = it.Subagent.Role
			if primary == "" {
				primary = it.Subagent.Type
			}
			if it.Subagent.Activity != "" {
				primary += " · " + it.Subagent.Activity
			}
			meta = it.Subagent.Status
		}
		metaStr := ""
		metaW := 0
		if meta != "" {
			metaStr = sp(2) + bg(styleDim).Render(meta)
			metaW = lipgloss.Width(metaStr)
		}
		avail := max(10, width-8-metaW)
		lblStyle := styleText
		if selected {
			lblStyle = styleSelectName
		}
		row := sp(1) + bar + sp(1) + glyph + sp(1) + bg(lblStyle).Render(truncateDisplay(primary, avail)) + metaStr
		if rem := width - lipgloss.Width(row) - 1; rem > 0 {
			row += sp(rem)
		}
		out = append(out, row)
	}

	if !m.dockExpanded {
		return out
	}

	// Render expanded detail pane for the selected item.
	sel := items[m.dockCursor]
	out = append(out, "  "+styleDivider.Render(strings.Repeat("─", max(10, width-4))))

	detailW := max(16, width-6)
	if sel.Kind == dockItemBgTask {
		bt := sel.BgTask
		// Metadata line: short task ID + clickable log path link
		shortID := bt.ID
		if slash := strings.LastIndexByte(shortID, '/'); slash >= 0 {
			shortID = shortID[slash+1:]
		}
		var metaParts []string
		if shortID != "" {
			metaParts = append(metaParts, styleMuted.Render("Task "+shortID))
		}
		if !bt.UpdatedAt.IsZero() {
			metaParts = append(metaParts, styleDim.Render("updated "+formatRelativeTime(bt.UpdatedAt, time.Now())))
		}
		if bt.LogPath != "" {
			logLabel := filepath.Base(bt.LogPath)
			logURL := sanitizeOSC8URL("file://" + bt.LogPath)
			if logURL != "" {
				metaParts = append(metaParts, "\x1b]8;;"+logURL+"\x1b\\"+styleLink.Render(logLabel)+"\x1b]8;;\x1b\\")
			} else {
				metaParts = append(metaParts, styleDim.Render(logLabel))
			}
		}
		if len(metaParts) > 0 {
			out = append(out, "  "+strings.Join(metaParts, styleDim.Render(" · ")))
		}

		// Command preview (full command wrapped up to 3 lines)
		cmdText := strings.TrimSpace(bt.FullCommand)
		if cmdText == "" {
			cmdText = strings.TrimSpace(bt.Command)
		}
		if cmdText != "" {
			cmdLines := wrapPlain("$ "+cmdText, detailW)
			if len(cmdLines) > 3 {
				cmdLines = cmdLines[:3]
				cmdLines[2] = truncateDisplay(cmdLines[2], max(6, detailW-1)) + "…"
			}
			for _, cl := range cmdLines {
				out = append(out, "  "+styleCodeBar.Render("│ ")+styleCodeText.Render(cl))
			}
		}

		// Live log tail
		remLines := maxPanelLines - len(out)
		if remLines >= 2 {
			logLines := m.dockLogs[sel.Key]
			logErr := m.dockLogErr[sel.Key]
			switch {
			case logErr != "":
				out = append(out, "  "+styleError.Render(truncateDisplay("Log error: "+logErr, detailW)))
			case bt.LogPath == "":
				out = append(out, "  "+styleDim.Render("(no log file reported for this task)"))
			case len(logLines) == 0:
				out = append(out, "  "+styleDim.Render("(no output yet — waiting for command output…)"))
			default:
				// Wrap long log lines cleanly, then slice from bottom using m.dockScroll.
				var wrapped []string
				for _, ln := range logLines {
					if strings.TrimSpace(ln) == "" {
						wrapped = append(wrapped, "")
						continue
					}
					wrapped = append(wrapped, wrapPlain(ln, detailW)...)
				}
				maxScroll := max(0, len(wrapped)-remLines)
				if m.dockScroll > maxScroll {
					m.dockScroll = maxScroll
				}
				end := len(wrapped) - m.dockScroll
				start := max(0, end-remLines)
				for _, wl := range wrapped[start:end] {
					out = append(out, "  "+styleQuoteBar.Render("│ ")+styleMuted.Render(truncateDisplay(wl, detailW)))
				}
			}
		}
	} else {
		sub := sel.Subagent
		var metaParts []string
		if sub.Role != "" {
			metaParts = append(metaParts, styleBold.Render(sub.Role))
		}
		if sub.Type != "" {
			metaParts = append(metaParts, styleMuted.Render(sub.Type))
		}
		if sub.Status != "" {
			metaParts = append(metaParts, styleRunBadge.Render(sub.Status))
		}
		if !sub.UpdatedAt.IsZero() {
			metaParts = append(metaParts, styleDim.Render("updated "+formatRelativeTime(sub.UpdatedAt, time.Now())))
		}
		if len(metaParts) > 0 {
			out = append(out, "  "+strings.Join(metaParts, styleDim.Render(" · ")))
		}
		if act := strings.TrimSpace(sub.Activity); act != "" {
			for _, al := range wrapPlain(act, detailW) {
				out = append(out, "  "+styleText.Render(al))
			}
		}
		remLines := maxPanelLines - len(out)
		if remLines >= 2 {
			trLines := m.dockLogs[sel.Key]
			if len(trLines) > 0 {
				maxScroll := max(0, len(trLines)-remLines)
				if m.dockScroll > maxScroll {
					m.dockScroll = maxScroll
				}
				end := len(trLines) - m.dockScroll
				start := max(0, end-remLines)
				for _, tl := range trLines[start:end] {
					out = append(out, "  "+styleQuoteBar.Render("│ ")+styleMuted.Render(truncateDisplay(tl, detailW)))
				}
			} else if sub.Transcript != "" {
				out = append(out, "  "+styleDim.Render("Transcript: "+truncateLeft(shortenPath(sub.Transcript), detailW-12)))
			}
		}
	}

	return out
}
