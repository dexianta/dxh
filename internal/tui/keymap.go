package tui

import (
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// keyBinding is one row of the per-screen keymap. The same table drives the "?" help sheet
// and the one-line footer hints, so the two can't drift apart. Keep it in sync with the
// handlers (updateCatalog / updateChat / updateSidebarFocus); keymap_test.go presses a sample
// of these keys and checks their effect.
type keyBinding struct {
	Keys string // as shown in help, e.g. "↑/↓ j/k"
	Desc string

	// Footer hint (optional): HintKey + Hint, kept by priority (lower = kept longer) when
	// the footer is narrow. Ctx restricts a hint to a sub-state ("query" / "noquery").
	HintKey string
	Hint    string
	HintPri int
	Ctx     string
}

type keySection struct {
	Title string
	Binds []keyBinding
}

func catalogKeymap() []keySection {
	return []keySection{
		{"MOVE & OPEN", []keyBinding{
			{Keys: "↑/↓ j/k", Desc: "Move (↑ at the top focuses the folder bar)"},
			{Keys: "Enter →", Desc: "Open session · delegate a parked brief", HintKey: "Enter", Hint: "open", HintPri: 0},
			{Keys: "Esc", Desc: "Clear a search or a 1/2/3 filter, then back to the open chat"},
			{Keys: "Tab ⇧Tab ] [", Desc: "Next / previous folder tab", HintKey: "Tab", Hint: "folder", HintPri: 3},
			{Keys: "← h t", Desc: "Focus the folder bar (type to filter)", HintKey: "←", Hint: "folders", HintPri: 5},
			{Keys: "0", Desc: "All folders and all harnesses", HintKey: "0", Hint: "all tools", HintPri: 0, Ctx: "filtered"},
			{Keys: "1 2 3", Desc: "Only agy / codex / claude sessions", HintKey: "1-3", Hint: "one tool", HintPri: 5, Ctx: "unfiltered"},
			{Keys: "/", Desc: "Search this folder (Tab switches folder, All searches everywhere) · Enter opens · Esc clears", HintKey: "/", Hint: "search", HintPri: 2},
		}},
		{"SELECTED SESSION", []keyBinding{
			{Keys: "Space", Desc: "Dismiss a waiting question or toggle read/unread", HintKey: "Space", Hint: "seen/dismiss", HintPri: 4},
			{Keys: "* b", Desc: "Pin / unpin 📌 (ranks first, never \"needs you\")", HintKey: "*", Hint: "pin", HintPri: 6},
			{Keys: "r", Desc: "Rename"},
			{Keys: "f", Desc: "Fork session, here or onto another harness (context + isolated worktree)"},
			{Keys: "p", Desc: "Toggle auto / ask permissions"},
			{Keys: "x d", Desc: "Kill & archive · remove parked item", HintKey: "x", Hint: "kill", HintPri: 6},
			{Keys: "o Ctrl+O", Desc: "Open in the native CLI", HintKey: "Ctrl+O", Hint: "native", HintPri: 9},
		}},
		{"FOLDERS & VIEW", []keyBinding{
			{Keys: "n", Desc: "New session in this folder", HintKey: "n", Hint: "new", HintPri: 1},
			{Keys: "Q", Desc: "Open project HQ", HintKey: "Q", Hint: "HQ", HintPri: 1},
			{Keys: "P", Desc: "Pin / unpin the current folder tab"},
			{Keys: "H -", Desc: "Archive the session's folder ⊘ (H in Archived restores)"},
			{Keys: "g", Desc: "Group by inbox → folder → provider (sub-agents stay in their own section)", HintKey: "g", Hint: "group", HintPri: 7},
			{Keys: "v", Desc: "Show / hide the Peek pane (≥116 cols)", HintKey: "v", Hint: "peek", HintPri: 8},
			{Keys: "m", Desc: "Load / hide sessions older than 3 days"},
			{Keys: "M", Desc: "Hosts page (switch, add, share, update, remove)", HintKey: "M", Hint: "hosts", HintPri: 5},
			{Keys: "Alt+P", Desc: "Notes & Parked tab"},
			{Keys: "Alt+T", Desc: "Topics across all folders"},
			{Keys: "Ctrl+R", Desc: "Rescan for sessions"},
		}},
		{"PANELS & APP", []keyBinding{
			{Keys: "B", Desc: "Brief pane for this folder tab (Esc keys to list · B in it closes)", HintKey: "B", Hint: "brief", HintPri: 2},
			{Keys: "A", Desc: "Ask a question across Catalog", HintKey: "A", Hint: "ask", HintPri: 3},
			{Keys: "u", Desc: "Usage limits (5h / weekly)", HintKey: "u", Hint: "usage", HintPri: 9},
			{Keys: "y", Desc: "Permissions & sandbox panel"},
			{Keys: "R", Desc: "Remote control from your phone"},
			{Keys: "T", Desc: "Theme picker"},
			{Keys: "L", Desc: "Message log (recent toasts & errors)"},
			{Keys: "?", Desc: "This help", HintKey: "?", Hint: "keys", HintPri: 0},
			{Keys: "Ctrl+C Ctrl+Q", Desc: "Quit (press twice)"},
		}},
		{"FOLDER BAR (focused)", catalogFolderBinds()},
	}
}

func catalogFolderBinds() []keyBinding {
	return []keyBinding{
		{Keys: "← → Tab", Desc: "Pick a folder", HintKey: "←/→", Hint: "pick folder", HintPri: 0},
		{Keys: "↑", Desc: "Leftmost tab (All folders)", HintKey: "↑", Hint: "all", HintPri: 4, Ctx: "noquery"},
		{Keys: "type", Desc: "Filter folders (prefix, substring, path, fuzzy)", HintKey: "type", Hint: "filter", HintPri: 2, Ctx: "noquery"},
		{Keys: "Backspace Ctrl+U", Desc: "Edit / clear the filter", HintKey: "Backspace", Hint: "edit", HintPri: 2, Ctx: "query"},
		{Keys: "↓ Enter", Desc: "Back to sessions (Enter on no match creates the folder)", HintKey: "↓/Enter", Hint: "sessions", HintPri: 0},
		{Keys: "+ Ctrl+N", Desc: "New session in a new folder"},
		{Keys: "*", Desc: "Pin / unpin the folder", HintKey: "*", Hint: "pin", HintPri: 3},
		{Keys: "-", Desc: "Archive the folder"},
		{Keys: "0", Desc: "All folders"},
		{Keys: "Esc", Desc: "Clear the filter, then leave the bar", HintKey: "Esc", Hint: "clear", HintPri: 1, Ctx: "query"},
		{Keys: "?", Desc: "This help", HintKey: "?", Hint: "keys", HintPri: 1},
	}
}

func chatKeymap() []keySection {
	return []keySection{
		{"NAVIGATE", []keyBinding{
			{Keys: "Esc ←", Desc: "Back to Catalog (empty input; Esc closes /btw or shell first)"},
			{Keys: "Ctrl+P", Desc: "Catalog"},
			{Keys: "→", Desc: "Focus the floating sessions box (empty input)"},
			{Keys: "Ctrl+\\", Desc: "Show / hide the floating sessions box"},
			{Keys: "Alt+↑/↓ Alt+1..9", Desc: "Switch session"},
			{Keys: "Alt+A Ctrl+]", Desc: "Jump to a session needing input"},
			{Keys: "PgUp/PgDn End", Desc: "Scroll the timeline / follow the end (when scrolled up, ← → Esc also jump to the end)"},
			{Keys: "↓", Desc: "Inspect background tasks (empty input)"},
		}},
		{"COMPOSER", []keyBinding{
			{Keys: "Enter", Desc: "Send (empty input: send queued message now)"},
			{Keys: "Alt+Enter Ctrl+J", Desc: "New line"},
			{Keys: "↑/↓", Desc: "Prompt history"},
			{Keys: "Alt+S", Desc: "Send now, interrupting the turn"},
			{Keys: "Ctrl+G", Desc: "Run composer (or queued msg) in a side sub-agent without distracting this thread"},
			{Keys: "Ctrl+X", Desc: "Clear images · cancel last queued message"},
			{Keys: "Ctrl+V", Desc: "Paste an image or text"},
			{Keys: "F6", Desc: "Browse session images"},
			{Keys: "Ctrl+S", Desc: "Save the composer as a note"},
			{Keys: "/  !  @", Desc: "Commands · run a shell command · mention file/session"},
		}},
		{"SHELL  !cmd", []keyBinding{
			{Keys: "!cmd Enter", Desc: "Run in this folder on a real terminal: its card below takes your keys (passwords, y/n)"},
			{Keys: "Ctrl+C", Desc: "Interrupt it, while it has the keys"},
			{Keys: "Esc", Desc: "Back to the chat (it keeps running) · Esc again stops it"},
			{Keys: "! Enter", Desc: "Type into the running command again (or click its card)"},
			{Keys: "Ctrl+↑/↓ wheel", Desc: "Scroll its output · /copy ! copies it"},
			{Keys: "/term", Desc: "A full-screen shell for this session that keeps running · Ctrl+] back to the chat"},
		}},
		{"PROMPTS", []keyBinding{
			{Keys: "y / n", Desc: "Allow once / deny a permission request"},
			{Keys: "a a", Desc: "Always allow (press a twice)"},
			{Keys: "1-9 ↑/↓ Enter", Desc: "Pick and send a question option"},
			{Keys: "Space", Desc: "Toggle an option (multi-select)"},
		}},
		{"SESSION & VIEW", []keyBinding{
			{Keys: "Ctrl+C", Desc: "Cancel the turn · clear input · quit (twice)"},
			{Keys: "Ctrl+Y", Desc: "Toggle auto / ask permissions"},
			{Keys: "Ctrl+T", Desc: "Full / compact thinking"},
			{Keys: "Ctrl+E", Desc: "Expand tool calls and long session messages / group them again (empty input)"},
			{Keys: "Ctrl+O", Desc: "Open in the native CLI"},
			{Keys: "Ctrl+R", Desc: "Reload this chat's history (/reload restarts dxh)"},
			{Keys: "Alt+P", Desc: "Parked & Notes drawer"},
			{Keys: "?", Desc: "This help (empty input) · /log for messages"},
		}},
		{"SESSIONS BOX (focused)", []keyBinding{
			{Keys: "↑/↓ j/k 1-9", Desc: "Switch session"},
			{Keys: "Tab →", Desc: "Sessions ↔ Notes & Parked"},
			{Keys: "n f r", Desc: "New / fork / rename"},
			{Keys: "x o p y", Desc: "Kill / native CLI / auto-ask / permissions"},
			{Keys: "c /", Desc: "Catalog"},
			{Keys: "Enter ← Esc", Desc: "Back to the composer"},
			{Keys: "q", Desc: "Hide the box"},
		}},
		{"HQ (folders · dialog · topics & agents)", []keyBinding{
			{Keys: "← Esc", Desc: "Focus folders from HQ · return to HQ from an agent"},
			{Keys: "→", Desc: "Focus topics and agents (opens the drawer when narrow)"},
			{Keys: "↑/↓ j/k Enter", Desc: "Pick a folder or inspect and open an HQ row"},
			{Keys: "* P right-click", Desc: "Pin / unpin a folder in the HQ rail or drawer"},
			{Keys: "+ Ctrl+N", Desc: "Create or open a folder from the focused HQ rail or drawer"},
			{Keys: "- H", Desc: "Archive / restore the selected HQ folder"},
			{Keys: "a", Desc: "Show / hide archived HQ folders (Enter restores and opens)"},
			{Keys: "g G", Desc: "Select the first or last row in the right pane"},
			{Keys: "Enter o Space", Desc: "Open the selected right-pane row"},
			{Keys: "Esc ← h Tab", Desc: "Leave the focused right pane"},
			{Keys: "0 c 1–9", Desc: "Open HQ or a numbered agent"},
			{Keys: "b", Desc: "Select the next blocked topic or agent"},
			{Keys: "s", Desc: "Cycle the selected topic status"},
			{Keys: "/ H", Desc: "Search HQ history (prefilled for the selected topic)"},
			{Keys: "Ctrl+P  Alt+0", Desc: "Switch to Catalog mode · return to HQ"},
			{Keys: "Alt+↑/↓ Alt+1..9", Desc: "Cycle HQ sessions / open agent directly"},
			{Keys: "Ctrl+\\ q", Desc: "Toggle HQ side panes · q hides the focused pane"},
			{Keys: "/hq clear", Desc: "Hide finished work in this window and save it to the ledger"},
			{Keys: "/hq clear --fresh", Desc: "Archive finished work and start a fresh HQ with the Topic Index"},
			{Keys: "/hq history", Desc: "Search topics and historical work"},
			{Keys: "/hq restore", Desc: "Show hidden work again"},
		}},
	}
}

// renderKeyHints packs footer hints into width: it keeps the highest-priority hints that fit
// and shows them in table order, so narrow terminals lose "group"/"peek" before "new"/"keys".
func renderKeyHints(sections []keySection, ctx string, width int) string {
	var binds []keyBinding
	for _, s := range sections {
		for _, b := range s.Binds {
			if b.Hint == "" || (b.Ctx != "" && b.Ctx != ctx) {
				continue
			}
			binds = append(binds, b)
		}
	}
	const gap = 2
	segW := func(b keyBinding) int { return lipgloss.Width(b.HintKey) + 1 + lipgloss.Width(b.Hint) }
	order := make([]int, len(binds))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return binds[order[a]].HintPri < binds[order[b]].HintPri })
	keep := make([]bool, len(binds))
	used := 0
	for _, i := range order {
		w := segW(binds[i])
		if used > 0 {
			w += gap
		}
		if used+w > width {
			continue
		}
		keep[i] = true
		used += w
	}
	var out strings.Builder
	first := true
	for i, b := range binds {
		if !keep[i] {
			continue
		}
		if !first {
			out.WriteString(strings.Repeat(" ", gap))
		}
		first = false
		out.WriteString(styleKeyHint.Render(b.HintKey) + styleMuted.Render(" "+b.Hint))
	}
	return out.String()
}

// --- "?" help sheet and /log (one scrollable inline sheet) ---

type helpSheetView int

const (
	helpKeys helpSheetView = iota
	helpLog
)

// openHelp opens the keys sheet for the screen the user came from.
func (m *Model) openHelp(from viewMode) {
	m.sidebarFocused = false
	m.prevMode = from
	m.mode = modeHelp
	m.helpView = helpKeys
	m.helpScroll = 0
}

// openLog opens the message log (recent toasts, newest first).
func (m *Model) openLog(from viewMode) {
	m.openHelp(from)
	m.helpView = helpLog
}

func (m *Model) updateHelp(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	page := max(1, m.helpBodyRows-1)
	closeSheet := func() {
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
		} else {
			m.mode = modeCatalog
		}
	}
	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "up", "k":
		// Like the other drawers below the composer, ↑ at the top exits back up.
		if m.helpScroll == 0 {
			closeSheet()
			return m, nil
		}
		m.helpScroll = max(0, m.helpScroll-1)
	case "down", "j":
		m.helpScroll++
	case "pgup", "b":
		m.helpScroll = max(0, m.helpScroll-page)
	case "pgdown", " ", "f":
		m.helpScroll += page
	case "home", "g":
		m.helpScroll = 0
	case "end", "G":
		m.helpScroll = 1 << 20 // clamped when rendering
	case "tab":
		if m.helpView == helpKeys {
			m.helpView = helpLog
		} else {
			m.helpView = helpKeys
		}
		m.helpScroll = 0
	case "esc", "?", "q", "enter", "L":
		closeSheet()
	}
	return m, nil
}

// helpPanelHeight caps the sheet so the screen above it (header, list or composer) stays visible.
func (m *Model) helpPanelHeight() int {
	h := min(m.height-9, 40)
	if m.inlinePanelMaxRows > 0 {
		h = min(h, m.inlinePanelMaxRows)
	}
	return max(4, h)
}

func (m *Model) helpForChat() bool {
	return m.prevMode == modeChat && m.activeTaskID != ""
}

// helpBodyLines renders the keymap for the current screen as plain sheet lines.
func (m *Model) helpBodyLines(width int) []string {
	sections := catalogKeymap()
	if m.helpForChat() {
		sections = chatKeymap()
	}
	keyW := 6
	for _, s := range sections {
		for _, b := range s.Binds {
			keyW = max(keyW, lipgloss.Width(b.Keys))
		}
	}
	keyW = min(keyW, 18)
	renderSection := func(s keySection, colW int) []string {
		lines := []string{"  " + styleSectionHead.Render(s.Title)}
		for _, b := range s.Binds {
			k := truncateDisplay(b.Keys, keyW)
			lines = append(lines, "  "+styleKeyHint.Render(padRightDisplay(k, keyW))+"  "+styleMuted.Render(truncateDisplay(b.Desc, max(8, colW-keyW-4))))
		}
		return lines
	}
	if width < 100 {
		var out []string
		for i, s := range sections {
			if i > 0 {
				out = append(out, "")
			}
			out = append(out, renderSection(s, width)...)
		}
		return out
	}
	// Two columns: fill the left column with whole sections up to about half the lines.
	colW := (width - 2) / 2
	total := 0
	for _, s := range sections {
		total += len(s.Binds) + 2
	}
	var left, right []string
	for _, s := range sections {
		target := &left
		if len(left) >= total/2 {
			target = &right
		}
		if len(*target) > 0 {
			*target = append(*target, "")
		}
		*target = append(*target, renderSection(s, colW)...)
	}
	out := make([]string, max(len(left), len(right)))
	for i := range out {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out[i] = padStyledWidth(l, colW) + r
	}
	return out
}

func (m *Model) logBodyLines(width int) []string {
	if len(m.toastLog) == 0 {
		return []string{"  " + styleDim.Render("No messages yet. Toasts and errors from this run are kept here.")}
	}
	out := make([]string, 0, len(m.toastLog))
	for i := len(m.toastLog) - 1; i >= 0; i-- {
		e := m.toastLog[i]
		ts := styleDim.Render(e.At.Format("15:04:05"))
		text := truncateDisplay(e.Text, max(10, width-16))
		if e.Err {
			out = append(out, "  "+ts+"  "+styleErrBadge.Render("✗ "+text))
		} else {
			out = append(out, "  "+ts+"  "+styleMuted.Render("· "+text))
		}
	}
	return out
}

func (m *Model) renderInlineHelpPanel(width int) []string {
	var title, other string
	var body []string
	if m.helpView == helpLog {
		title, other = "Messages", "keys"
		body = m.logBodyLines(width)
	} else {
		title, other = "Keys · Catalog", "messages"
		if m.helpForChat() {
			title = "Keys · Chat"
		}
		body = m.helpBodyLines(width)
	}
	maxBody := max(1, m.helpPanelHeight()-1)
	maxScroll := max(0, len(body)-maxBody)
	if m.helpScroll > maxScroll {
		m.helpScroll = maxScroll
	}
	start := m.helpScroll
	end := min(len(body), start+maxBody)
	m.helpBodyRows = maxBody

	head := "  " + m.brandTitle() + styleDrawerTitle.Render(" · "+title)
	var cue string
	if maxScroll > 0 {
		cue = fmt.Sprintf("  %d–%d of %d · ↑↓ PgUp/PgDn scroll", start+1, end, len(body))
	}
	tail := cue + "  · Tab " + other + " · Esc close"
	if lipgloss.Width(head)+lipgloss.Width(tail) <= width {
		head += styleDim.Render(tail)
	} else if cue != "" && lipgloss.Width(head)+lipgloss.Width(cue) <= width {
		head += styleDim.Render(cue)
	}
	lines := []string{clipANSIWidth(head, width)}
	for _, ln := range body[start:end] {
		lines = append(lines, clipANSIWidth(ln, width))
	}
	if end < len(body) && len(lines) > 1 {
		lines[len(lines)-1] = "  " + styleDim.Render(fmt.Sprintf("↓ %d more · PgDn", len(body)-end))
	}
	return lines
}
