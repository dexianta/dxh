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
	"github.com/charmbracelet/x/ansi"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

type dockItemKind int

const (
	dockItemBgTask dockItemKind = iota
	dockItemSubagent
	dockItemChildTask
)

type dockItem struct {
	Kind      dockItemKind
	Key       string
	BgTask    core.BgTaskInfo
	Subagent  core.SubagentInfo
	ChildTask manager.TaskSnapshot
}

type dockRowHit struct {
	y           int
	kind        dockItemKind
	childTaskID string
	itemIndex   int
}

type dockDetailLoadedMsg struct {
	hostSeq int
	key     string
	lines   []string
	err     string
}

func (m *Model) childTasksOf(parentID string) []manager.TaskSnapshot {
	if m.mgr == nil || parentID == "" {
		return nil
	}
	return childTasksForParent(m.mgr.SortedSnapshots(), parentID)
}

func (m *Model) chatChildTasks(parentID string) []manager.TaskSnapshot {
	if m.mgr == nil || parentID == "" {
		return nil
	}
	children := hq.ChildWorkers(parentID, m.mgr.SortedSnapshots(), nil)
	visible := children[:0]
	for _, child := range children {
		if at, ok := m.hqCleared[child.Task.ID]; ok && hq.CanClear(child) && !child.LastMessageAt.After(at) {
			continue
		}
		visible = append(visible, child)
	}
	return visible
}

func (m *Model) dockInspectItems(snap manager.TaskSnapshot) []dockItem {
	return dockInspectItemsWithChildren(snap, m.chatChildTasks(snap.Task.ID))
}

func dockInspectItems(snap manager.TaskSnapshot) []dockItem {
	return dockInspectItemsWithChildren(snap, nil)
}

func dockInspectItemsWithChildren(snap manager.TaskSnapshot, children []manager.TaskSnapshot) []dockItem {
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
	var needsInputChildren, runningChildren []manager.TaskSnapshot
	for _, ch := range children {
		switch ch.Task.State {
		case core.StateNeedsInput:
			needsInputChildren = append(needsInputChildren, ch)
		case core.StateRunning:
			runningChildren = append(runningChildren, ch)
		}
	}
	var runningSubs, otherSubs []core.SubagentInfo
	for _, s := range snap.Subagents {
		if s.Status == "running" {
			runningSubs = append(runningSubs, s)
		} else {
			otherSubs = append(otherSubs, s)
		}
	}
	// Keep the exact same order as renderSubagentsDock:
	// 1. child tasks needing input, 2. running native subagents, 3. running child tasks.
	for _, ch := range needsInputChildren {
		out = append(out, dockItem{
			Kind:      dockItemChildTask,
			Key:       "child:" + ch.Task.ID,
			ChildTask: ch,
		})
	}
	addNative := func(subs []core.SubagentInfo) {
		for _, sub := range subs {
			out = append(out, dockItem{Kind: dockItemSubagent, Key: nativeDockKey(sub), Subagent: sub})
		}
	}
	addNative(runningSubs)
	for _, ch := range runningChildren {
		out = append(out, dockItem{
			Kind:      dockItemChildTask,
			Key:       "child:" + ch.Task.ID,
			ChildTask: ch,
		})
	}
	addNative(otherSubs)
	for _, ch := range children {
		if ch.Task.State != core.StateRunning && ch.Task.State != core.StateNeedsInput {
			out = append(out, dockItem{Kind: dockItemChildTask, Key: "child:" + ch.Task.ID, ChildTask: ch})
		}
	}
	return out
}

func nativeDockKey(sub core.SubagentInfo) string {
	if sub.ID != "" {
		return "sub:" + sub.ID
	}
	return "sub:" + sub.Role
}

func nativeAgentTitle(sub core.SubagentInfo) string {
	for _, label := range []string{sub.Role, sub.Type, sub.ID} {
		if title := hqOneLine(label); title != "" {
			return title
		}
	}
	return "Native sub-agent"
}

func (m *Model) jumpToTask(taskID string) tea.Cmd {
	m.mode = modeChat
	m.blurHQSide()
	if taskID == "" || taskID == m.activeTaskID {
		return nil
	}
	m.setActiveTask(taskID)
	if m.mgr != nil {
		if s, ok := m.mgr.Snapshot(taskID); ok {
			key := sessionKeyFor(s.Task.ActiveHarness, s.NativeID, s.Task.ID)
			seenAt := time.Now()
			if s.LastMessageAt.After(seenAt) {
				seenAt = s.LastMessageAt
			}
			if m.onRemoteHost() {
				mgr := m.mgr
				m.enqueueRemoteMetaMutation(key, func(meta *core.SessionMeta) {
					meta.LastSeenAt = seenAt
					meta.MarkedUnread = false
				}, "MarkSessionSeen", func() { mgr.MarkSessionSeen(key, seenAt) }, key, seenAt)
			} else {
				m.mgr.MarkSessionSeen(key, seenAt)
			}
			return tea.Batch(m.syncHistoryCmd(taskID, false, false), m.ensureGitStatusCmd(s.Task.Cwd))
		}
	}
	return m.syncHistoryCmd(taskID, false, false)
}

func (m *Model) openDockInspect(snap manager.TaskSnapshot, cursor int) tea.Cmd {
	items := m.dockInspectItems(snap)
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
	m.blurHQSide()
	m.dockCursor = cursor
	m.dockScroll = 0
	m.dockExpanded = true
	m.dockRefreshTicks = 0
	return m.loadDockDetailCmd(items[cursor])
}

func (m *Model) loadDockDetailCmd(item dockItem) tea.Cmd {
	if m.onRemoteHost() {
		return nil // background log/transcript files live on the remote host's disk
	}
	key := item.Key
	hostSeq := m.hostSwitchSeq
	switch item.Kind {
	case dockItemBgTask:
		logPath := item.BgTask.LogPath
		if logPath == "" {
			return nil
		}
		return func() tea.Msg {
			lines, err := readTailTextFile(logPath, 32*1024, 120)
			if err != nil {
				return dockDetailLoadedMsg{hostSeq: hostSeq, key: key, err: err.Error()}
			}
			return dockDetailLoadedMsg{hostSeq: hostSeq, key: key, lines: lines}
		}
	case dockItemChildTask:
		return nil
	}
	trPath := item.Subagent.Transcript
	if trPath == "" {
		return nil
	}
	return func() tea.Msg {
		lines, err := readSubagentTranscriptTail(trPath, 64*1024, 40)
		if err != nil {
			return dockDetailLoadedMsg{hostSeq: hostSeq, key: key, err: err.Error()}
		}
		return dockDetailLoadedMsg{hostSeq: hostSeq, key: key, lines: lines}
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
	s = ansi.Strip(s)
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\t':
			b.WriteString("  ")
		case c < 0x20: // other control bytes would corrupt the layout
		default:
			b.WriteByte(c)
		}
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
	items := m.dockInspectItems(snap)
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
	case "ctrl+p":
		return m, m.returnToCatalog()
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
	case "enter":
		if it := items[m.dockCursor]; it.Kind == dockItemChildTask && it.ChildTask.Task.ID != "" {
			return m, m.jumpToTask(it.ChildTask.Task.ID)
		}
		m.dockExpanded = !m.dockExpanded
		if m.dockExpanded {
			m.dockScroll = 0
			return m, m.loadDockDetailCmd(items[m.dockCursor])
		}
		return m, nil
	case " ":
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
		if it.Kind == dockItemChildTask && it.ChildTask.Task.ID != "" {
			return m, m.jumpToTask(it.ChildTask.Task.ID)
		}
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
		switch it.Kind {
		case dockItemBgTask:
			if it.BgTask.FullCommand != "" {
				toCopy = it.BgTask.FullCommand
			} else {
				toCopy = it.BgTask.Command
			}
			if lines := m.dockLogs[it.Key]; len(lines) > 0 {
				toCopy += "\n\n--- log tail ---\n" + strings.Join(lines, "\n")
			}
		case dockItemChildTask:
			ch := it.ChildTask
			if full, ok := m.mgr.Snapshot(ch.Task.ID); ok {
				ch = full
			}
			toCopy = fmt.Sprintf("%s (%s · %s): %s", ch.Task.Name, ch.Task.ActiveHarness, ch.Task.State, childTaskActivity(ch))
			if preview := childTaskPreviewLines(ch); len(preview) > 0 {
				toCopy += "\n\n" + strings.Join(preview, "\n")
			}
		default:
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

func childTaskPreviewLines(snap manager.TaskSnapshot) []string {
	var out []string
	for _, item := range snap.Timeline {
		switch item.Kind {
		case "user":
			if txt := strings.TrimSpace(item.Text); txt != "" {
				out = append(out, "┃ "+strings.SplitN(txt, "\n", 2)[0])
			}
		case "assistant":
			if txt := strings.TrimSpace(item.Text); txt != "" {
				out = append(out, "▸ "+strings.SplitN(txt, "\n", 2)[0])
			}
		case "tool":
			if item.Tool != nil && item.Tool.Name != "" {
				line := "● " + item.Tool.Name
				if info := strings.TrimSpace(item.Tool.Info); info != "" {
					line += " " + strings.SplitN(info, "\n", 2)[0]
				}
				out = append(out, line)
			}
		case "error":
			if txt := strings.TrimSpace(item.Text); txt != "" {
				out = append(out, "✗ "+strings.SplitN(txt, "\n", 2)[0])
			}
		}
	}
	if len(out) == 0 {
		if u := strings.TrimSpace(snap.LastUser); u != "" {
			out = append(out, "┃ "+strings.SplitN(u, "\n", 2)[0])
		}
		if a := strings.TrimSpace(snap.LastAssistant); a != "" {
			out = append(out, "▸ "+strings.SplitN(a, "\n", 2)[0])
		}
	}
	if len(out) > 24 {
		out = out[len(out)-24:]
	}
	return out
}

func (m *Model) renderInlineDockPanel(width int) []string {
	m.dockPanelRowHits = nil
	snap, ok := m.mgr.Snapshot(m.activeTaskID)
	if !ok {
		return nil
	}
	items := m.dockInspectItems(snap)
	if len(items) == 0 {
		return []string{
			"  " + styleMuted.Render(truncateDisplay("All background tasks & subagents finished — press Esc or ↑ to return", max(10, width-4))),
		}
	}
	if m.dockCursor >= len(items) {
		m.dockCursor = len(items) - 1
	}
	if m.dockCursor < 0 {
		m.dockCursor = 0
	}

	now := m.currentNow()
	spin := m.spinTick()
	maxPanelLines := min(18, max(8, m.height/2))
	if m.inlinePanelMaxRows > 0 && maxPanelLines > m.inlinePanelMaxRows {
		maxPanelLines = max(4, m.inlinePanelMaxRows)
	}

	// Title row
	bgCount := len(snap.BgTasks)
	subCount := len(items) - bgCount
	var titleText string
	switch {
	case bgCount > 0 && subCount > 0:
		titleText = fmt.Sprintf("%d background · %d %s", bgCount, subCount, pluralizeWord(subCount, "subagent", "subagents"))
	case bgCount == 1:
		titleText = "1 background task"
	case bgCount > 1:
		titleText = fmt.Sprintf("%d background tasks", bgCount)
	case subCount == 1:
		titleText = "1 subagent"
	default:
		titleText = fmt.Sprintf("%d subagents", subCount)
	}
	allNeedsInput := bgCount == 0 && len(items) > 0
	for _, it := range items {
		if it.Kind != dockItemChildTask || it.ChildTask.Task.State != core.StateNeedsInput {
			allNeedsInput = false
			break
		}
	}
	headStyle := styleRunBadge
	headIcon := renderSpinner(spin, "background")
	if allNeedsInput {
		headStyle = styleWarnBadge
		headIcon = stateIcon(spinBlocked, nil)
	}
	leftHead := "  " + headIcon + " " + headStyle.Render(truncateDisplay(titleText, max(8, width-3-lipgloss.Width(headIcon))))
	selIsChild := items[m.dockCursor].Kind == dockItemChildTask
	var hint string
	switch {
	case selIsChild && width >= 96:
		hint = styleDim.Render("↑ back · ↑↓ pick · Enter jump · c copy · Esc close")
	case selIsChild:
		hint = styleDim.Render("↑ back · Enter jump · Esc")
	case width >= 96:
		hint = styleDim.Render("↑ back · ↑↓ pick · PgUp/Dn log · o open · c copy · Esc close")
	default:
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
		var glyph, primary, meta, badgeStr string
		switch it.Kind {
		case dockItemBgTask:
			glyph = bg(styleRunBadge).Render("◷ ")
			if it.BgTask.Summary != "" {
				primary = it.BgTask.Summary + " · " + strings.Join(strings.Fields(it.BgTask.Command), " ")
			} else {
				primary = strings.Join(strings.Fields(it.BgTask.Command), " ")
			}
			if !it.BgTask.UpdatedAt.IsZero() {
				meta = formatRelativeTime(it.BgTask.UpdatedAt, now)
			}
		case dockItemChildTask:
			ch := it.ChildTask
			glyph = stateGlyphBg(ch.Task.State, spin, ch.Task.ID, selected)
			name := strings.Join(strings.Fields(ch.Task.Name), " ")
			if name == "" {
				name = ch.Task.ID
			}
			primary = name
			if act := childTaskActivity(ch); act != "" {
				primary += " · " + act
			}
			if h := string(ch.Task.ActiveHarness); h != "" {
				badgeStr = sp(1) + bg(harnessStyle(ch.Task.ActiveHarness)).Render(h)
			}
			el := childTaskElapsed(ch, now)
			if ch.Task.State == core.StateNeedsInput {
				if el != "" {
					meta = "needs input · " + el
				} else {
					meta = "needs input"
				}
			} else if el != "" {
				meta = el
			} else {
				meta = string(ch.Task.State)
			}
		default:
			glyph = bg(styleRunBadge).Render("◈ ")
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
			metaStyle := styleDim
			if it.Kind == dockItemChildTask && it.ChildTask.Task.State == core.StateNeedsInput {
				metaStyle = styleWarnBadge
			}
			metaStr = sp(2) + bg(metaStyle).Render(meta)
			metaW = lipgloss.Width(metaStr)
		}
		badgeW := lipgloss.Width(badgeStr)
		avail := width - 8 - metaW - badgeW
		if avail < 8 && metaW > 0 {
			metaStr = ""
			metaW = 0
			avail = width - 8 - badgeW
		}
		if avail < 6 && badgeW > 0 {
			badgeStr = ""
			badgeW = 0
			avail = width - 8
		}
		if avail < 4 {
			avail = 4
		}
		lblStyle := styleText
		if selected {
			lblStyle = styleSelectName
		}
		row := sp(1) + bar + sp(1) + glyph + sp(1) + bg(lblStyle).Render(truncateDisplay(primary, avail)) + badgeStr + metaStr
		if rem := width - lipgloss.Width(row) - 1; rem > 0 {
			row += sp(rem)
		}
		if lipgloss.Width(row) > width {
			row = clipANSIWidth(row, width)
		}
		m.dockPanelRowHits = append(m.dockPanelRowHits, dockRowHit{
			y:           len(out),
			kind:        it.Kind,
			childTaskID: it.ChildTask.Task.ID,
			itemIndex:   i,
		})
		out = append(out, row)
	}

	if !m.dockExpanded {
		return out
	}

	// Render expanded detail pane for the selected item.
	sel := items[m.dockCursor]
	out = append(out, "  "+styleDivider.Render(strings.Repeat("─", max(10, width-4))))

	detailW := max(16, width-6)
	switch sel.Kind {
	case dockItemBgTask:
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
			metaParts = append(metaParts, styleDim.Render("updated "+formatRelativeTime(bt.UpdatedAt, now)))
		}
		if bt.LogPath != "" {
			logLabel := filepath.Base(bt.LogPath)
			logURL := sanitizeOSC8URL(fileURIForAbsPath(bt.LogPath))
			if logURL != "" {
				metaParts = append(metaParts, "\x1b]8;;"+logURL+"\x1b\\"+styleLink.Render(logLabel)+"\x1b]8;;\x1b\\")
			} else {
				metaParts = append(metaParts, styleDim.Render(logLabel))
			}
		}
		if len(metaParts) > 0 {
			out = append(out, clipANSIWidth("  "+strings.Join(metaParts, styleDim.Render(" · ")), width))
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
				out = append(out, "  "+styleDim.Render(truncateDisplay("(no log file reported for this task)", detailW)))
			case len(logLines) == 0:
				out = append(out, "  "+styleDim.Render(truncateDisplay("(no output yet — waiting for command output…)", detailW)))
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
	case dockItemChildTask:
		ch := sel.ChildTask
		if full, ok := m.mgr.Snapshot(ch.Task.ID); ok {
			ch = full
		}
		var metaParts []string
		if name := strings.Join(strings.Fields(ch.Task.Name), " "); name != "" {
			metaParts = append(metaParts, styleBold.Render(truncateDisplay(name, max(12, detailW/2))))
		}
		if h := string(ch.Task.ActiveHarness); h != "" {
			metaParts = append(metaParts, harnessStyle(ch.Task.ActiveHarness).Render(h))
		}
		switch ch.Task.State {
		case core.StateNeedsInput:
			metaParts = append(metaParts, styleWarnBadge.Render("needs input"))
		case core.StateRunning:
			metaParts = append(metaParts, styleRunBadge.Render("running"))
		case core.StateError:
			metaParts = append(metaParts, styleErrBadge.Render("error"))
		default:
			metaParts = append(metaParts, styleMuted.Render(string(ch.Task.State)))
		}
		if el := childTaskElapsed(ch, now); el != "" {
			metaParts = append(metaParts, styleDim.Render(el))
		}
		if ch.Task.Cwd != "" && width >= 88 {
			metaParts = append(metaParts, styleDim.Render(truncateLeft(shortenPath(ch.Task.Cwd), max(12, width/4))))
		}
		if len(metaParts) > 0 {
			out = append(out, clipANSIWidth("  "+strings.Join(metaParts, styleDim.Render(" · ")), width))
		}
		if act := strings.TrimSpace(childTaskActivity(ch)); act != "" {
			actStyle := styleText
			switch ch.Task.State {
			case core.StateNeedsInput:
				actStyle = styleWarnBadge
			case core.StateError:
				actStyle = styleErrBadge
			}
			actLines := wrapPlain(act, detailW)
			if len(actLines) > 2 {
				actLines = actLines[:2]
				actLines[1] = truncateDisplay(actLines[1], max(6, detailW-1)) + "…"
			}
			for _, al := range actLines {
				out = append(out, "  "+actStyle.Render(al))
			}
		}
		remLines := maxPanelLines - len(out)
		if remLines >= 2 {
			preview := childTaskPreviewLines(ch)
			if len(preview) > 0 {
				maxScroll := max(0, len(preview)-remLines)
				if m.dockScroll > maxScroll {
					m.dockScroll = maxScroll
				}
				end := len(preview) - m.dockScroll
				start := max(0, end-remLines)
				for _, pl := range preview[start:end] {
					out = append(out, "  "+styleQuoteBar.Render("│ ")+styleMuted.Render(truncateDisplay(pl, detailW)))
				}
			} else {
				out = append(out, "  "+styleDim.Render(truncateDisplay("Press Enter to jump directly into this session", detailW)))
			}
		}
	default:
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
			metaParts = append(metaParts, styleDim.Render("updated "+formatRelativeTime(sub.UpdatedAt, now)))
		}
		if len(metaParts) > 0 {
			out = append(out, clipANSIWidth("  "+strings.Join(metaParts, styleDim.Render(" · ")), width))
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

func pluralizeWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}
