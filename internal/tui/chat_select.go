package tui

import (
	"fmt"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// Drag over chat text to select it: dxh highlights the selection and copies it when you let
// go. It copies what you see, cleanly: no scene, gutter, rail, bars or indentation, and a
// paragraph the screen wrapped comes out as the one line it was. A click without a drag still
// does what a click did (links, ⧉, the scene); it just happens when you let go.

// selJoin is how a rendered line joins the line above it when copied.
type selJoin uint8

const (
	joinBreak selJoin = iota // a line break: the source had one
	joinSpace                // the screen wrapped between words: one space
	joinTight                // the screen broke a long word or a code line: nothing
)

// selLine is how a timeline line copies: the cell its text starts at (-1 when the renderer
// didn't say, for headers, rails and tool rows), how it joins the line above, and whether it
// is a frame with nothing to copy.
type selLine struct {
	start int
	join  selJoin
	skip  bool
}

var unknownSelLine = selLine{start: -1}

// selPos is a cell in the timeline: its line and column. A selection anchored here stays on
// the same text when the view scrolls or a reply streams in below.
type selPos struct{ line, col int }

// chatSelection is a drag in the chat's timeline.
type chatSelection struct {
	taskID      string
	pressed     bool         // the button is down
	dragged     bool         // it moved off the cell it went down on
	press       tea.MouseMsg // the press, replayed as a click when it didn't drag
	anchor      selPos
	head        selPos
	highlighted bool // a finished drag, still shown until the next click or key
}

// Selected text shows in reverse video, as terminals show theirs, whatever the colour profile;
// the scene treats reversed cells as taken and stays out of them. A link the selection starts
// inside is closed first, so the highlight isn't part of it.
const (
	selectionOn  = "\x1b]8;;\x1b\\\x1b[0;7m"
	selectionOff = "\x1b[0m"
)

// chatTimelinePos maps a screen cell to the timeline under it, clamped to the prose rows the
// last frame drew. ok is false when there's no timeline there.
func (m *Model) chatTimelinePos(x, y int) (selPos, bool) {
	top := chatProseTop - m.chatViewShift // a frame too tall for the window loses its top rows
	first := top
	if m.chatViewSticky {
		first += 2 // the pinned prompt covers the first two prose rows
	}
	first = max(first, 0)
	last := top + m.chatViewRows - 1
	if lastLine := top + (len(m.chatViewLines) - 1 - m.chatViewTop); lastLine < last {
		last = lastLine // a short timeline leaves blank rows below it
	}
	if last < first {
		return selPos{}, false
	}
	y = max(first, min(last, y))
	return selPos{line: m.chatViewTop + (y - top), col: max(0, x-m.chatPaneXOffset())}, true
}

// inChatProse is whether a press at (x, y) lands on the timeline rather than a box over it.
func (m *Model) inChatProse(x, y int) bool {
	top := chatProseTop - m.chatViewShift
	if !m.inSessionChat() || y < top || y > m.chatProseEndY || y >= top+m.chatViewRows {
		return false
	}
	chatX0 := m.chatPaneXOffset()
	if x < chatX0 || x >= chatX0+m.chatPaneWidth() {
		return false
	}
	if m.chatViewSticky && y < top+2 {
		return false // the pinned prompt has its own clicks
	}
	if m.inHQSideRect(x, y) || m.inHQFoldersRect(x, y) {
		return false
	}
	if m.sidebarActive() && x >= m.sidebarX && x <= m.sidebarEndX && y >= m.sidebarTopY && y <= m.sidebarEndY {
		return false
	}
	if m.tipEndY >= m.tipTopY && m.tipEndX >= m.tipX && x >= m.tipX && x <= m.tipEndX && y >= m.tipTopY && y <= m.tipEndY {
		return false
	}
	return true
}

// chatSelectMouse handles the mouse for selecting: a press on the timeline waits to see
// whether it drags; a drag selects; letting go copies, or replays the press as a click if it
// never moved. It reports whether it handled msg.
func (m *Model) chatSelectMouse(msg tea.MouseMsg) (bool, tea.Cmd) {
	if m.selReplaying || m.noteDelConfirmID != "" {
		return false, nil
	}
	sel := &m.chatSel
	switch {
	case msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft:
		*sel = chatSelection{}
		if msg.Alt || msg.Ctrl || msg.Shift || !m.inChatProse(msg.X, msg.Y) {
			return false, nil
		}
		pos, ok := m.chatTimelinePos(msg.X, msg.Y)
		if !ok {
			return false, nil
		}
		*sel = chatSelection{taskID: m.chatTaskID(), pressed: true, press: msg, anchor: pos, head: pos}
		return true, nil
	case msg.Action == tea.MouseActionMotion && sel.pressed:
		if sel.taskID != m.chatTaskID() || !m.inSessionChat() {
			*sel = chatSelection{}
			return false, nil
		}
		if msg.X != sel.press.X || msg.Y != sel.press.Y {
			sel.dragged = true
		}
		if pos, ok := m.chatTimelinePos(msg.X, msg.Y); ok {
			sel.head = pos
		}
		return true, nil
	case msg.Action == tea.MouseActionRelease && sel.pressed:
		sel.pressed = false
		if sel.taskID != m.chatTaskID() || !m.inSessionChat() {
			*sel = chatSelection{}
			return false, nil
		}
		if !sel.dragged {
			// A click: do what the press would have done.
			press := sel.press
			*sel = chatSelection{}
			m.selReplaying = true
			_, cmd := m.update(press)
			m.selReplaying = false
			return true, cmd
		}
		if pos, ok := m.chatTimelinePos(msg.X, msg.Y); ok {
			sel.head = pos
		}
		sel.highlighted = true
		m.copySelection()
		return true, nil
	}
	return false, nil
}

// clearChatSelection drops a selection, half-made or shown.
func (m *Model) clearChatSelection() {
	m.chatSel = chatSelection{}
}

// selectionRange is the selection in reading order, or ok=false when there's nothing to show.
func (m *Model) selectionRange(taskID string) (from, to selPos, ok bool) {
	sel := m.chatSel
	if sel.taskID != taskID || !(sel.dragged || sel.highlighted) {
		return selPos{}, selPos{}, false
	}
	from, to = sel.anchor, sel.head
	if to.line < from.line || (to.line == from.line && to.col < from.col) {
		from, to = to, from
	}
	return from, to, true
}

// lineSelectCells is the cells [c0, c1) of timeline line i that the selection covers: from
// its text's start (past gutter, rail and bars) to its end, cut at the selection's ends.
func lineSelectCells(line string, meta selLine, i int, from, to selPos) (c0, c1 int, ok bool) {
	if meta.skip || i < from.line || i > to.line {
		return 0, 0, false
	}
	plain := ansi.Strip(line)
	start := meta.start
	if start < 0 {
		start = fallbackTextStart(plain)
	}
	// To the line's end, spaces and all: a code line the screen wrapped just after a space
	// needs it back. selectionText drops spaces that end a line of the source.
	c0, c1 = start, ansi.StringWidth(plain)
	if i == from.line {
		c0 = max(c0, from.col)
	}
	if i == to.line {
		c1 = min(c1, to.col+1) // the cell under the pointer is in
	}
	return c0, c1, c1 > c0
}

// fallbackTextStart finds where a line's text starts when the renderer didn't record it (turn
// headers, tool rows): past the gutter's and rail's spaces and box-drawing marks.
func fallbackTextStart(plain string) int {
	col := 0
	for _, r := range plain {
		if !unicode.IsSpace(r) && !strings.ContainsRune("│╭╰─·", r) {
			return col
		}
		col += ansi.StringWidth(string(r))
	}
	return col
}

// selectionText is the selected text, cleaned: each line from its text's start, wrapped lines
// rejoined as the renderer wrapped them, frames left out.
func selectionText(lines []string, metas []selLine, from, to selPos) string {
	var b strings.Builder
	wrote := false
	for i := from.line; i <= to.line && i < len(lines); i++ {
		if i < 0 {
			continue
		}
		meta := unknownSelLine
		if i < len(metas) {
			meta = metas[i]
		}
		if meta.skip {
			continue
		}
		var text string
		if c0, c1, ok := lineSelectCells(lines[i], meta, i, from, to); ok {
			text = ansi.Strip(ansi.Cut(lines[i], c0, c1))
		}
		if wrote {
			switch meta.join {
			case joinSpace:
				b.WriteByte(' ')
			case joinTight:
			default:
				b.WriteByte('\n')
			}
		}
		// Spaces at the end of a line go, unless a code line carries on after them.
		if next := i + 1; next > to.line || next >= len(metas) || metas[next].join != joinTight {
			text = strings.TrimRightFunc(text, unicode.IsSpace)
		}
		b.WriteString(text)
		wrote = true
	}
	return strings.TrimRight(b.String(), "\n")
}

// copySelection copies the finished selection to the clipboard.
func (m *Model) copySelection() {
	from, to, ok := m.selectionRange(m.chatTaskID())
	if !ok {
		return
	}
	text := selectionText(m.chatViewLines, m.chatViewSels, from, to)
	if strings.TrimSpace(text) == "" {
		return
	}
	if err := clipboardWriter(text); err != nil {
		m.setErrorToast("Copy failed: " + err.Error())
		return
	}
	n := strings.Count(text, "\n") + 1
	what := fmt.Sprintf("%d chars", len([]rune(text)))
	if n > 1 {
		what = fmt.Sprintf("%d lines", n)
	}
	m.setToast("Copied " + what)
}

// highlightSelection shows the selection on the visible timeline lines (visible[k] is
// timeline line top+k), in place: visible must be the frame's own copy, not the cache's.
func (m *Model) highlightSelection(visible []string, top int, taskID string, sticky bool) {
	from, to, ok := m.selectionRange(taskID)
	if !ok {
		return
	}
	for k := range visible {
		if sticky && k < 2 {
			continue
		}
		i := top + k
		if i < from.line || i > to.line || i >= len(m.chatViewLines) {
			continue
		}
		meta := unknownSelLine
		if i < len(m.chatViewSels) {
			meta = m.chatViewSels[i]
		}
		c0, c1, ok := lineSelectCells(m.chatViewLines[i], meta, i, from, to)
		if !ok {
			continue
		}
		line := visible[k]
		// The rest of the line replays its styles, so it carries on as it was.
		visible[k] = ansi.Truncate(line, c0, "") + selectionOn + ansi.Strip(ansi.Cut(line, c0, c1)) + selectionOff + ansi.TruncateLeft(line, c1, "")
	}
}
