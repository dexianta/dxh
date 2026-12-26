package tui

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

const (
	selParagraph = "The relay keeps one websocket open per phone and forwards frames both ways, so a session on the desktop can answer from anywhere without opening a port on the router, and it reconnects on its own when the network drops."
	selListItem  = "Retry each failed upload with backoff of one, two and four seconds, then park it in the dead-letter table so nothing in the batch is lost when a single upload times out."
	// At this width the code wraps just after a space, which must survive the rejoin.
	selCode   = "rsync -a --delete --exclude .git --exclude tmp ./dist/ deploy@relay.example.com:/srv/app/ && ssh deploy@relay.example.com sudo systemctl restart relay"
	selQuote  = "Never push to main without a fetch first: other sessions release from main too, and a rejected push means somebody else shipped in between."
	selPrompt = "How should the relay handle exports that fail halfway through a batch, and what should we keep around afterwards so we can retry them by hand?"
)

// selReply has a wrapped paragraph, two short lines the source broke itself, a list with a
// wrapped item, a code line too long for the screen and a wrapped quote.
var selReply = selParagraph + "\nFirst line.\nSecond line.\n\n- " + selListItem + "\n- short item\n\n```sh\n" + selCode + "\n```\n\n> " + selQuote

// selWant is selReply as copied: each source line whole, bullets kept, frames and bars gone.
var selWant = selParagraph + "\nFirst line.\nSecond line.\n\n• " + selListItem + "\n• short item\n\n" + selCode + "\n\n" + selQuote

// selectChatModel is a chat with one finished exchange: prompt, then reply.
func selectChatModel(t *testing.T, width, height int, prompt, reply string) *Model {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := mgr.CreateTask("relay", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr.Close()
	now := time.Now().Add(-10 * time.Minute)
	for i, ev := range []core.Event{
		{Type: core.EventUserMessage, Text: prompt},
		{Type: core.EventTextDelta, Text: reply},
		{Type: core.EventTurnDone},
	} {
		ev.TaskID, ev.Timestamp = task.ID, now.Add(time.Duration(i)*time.Minute)
		if _, err := st.AppendEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	mgr, err = manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	m := newTestModel(mgr)
	m.mode, m.activeTaskID, m.width, m.height = modeChat, task.ID, width, height
	m.pixelArtOff = false // the scene draws into the blank cells around the text
	return m
}

// captureClipboard records what dxh copies instead of touching the real clipboard.
func captureClipboard(t *testing.T) *[]string {
	t.Helper()
	copied := new([]string)
	orig := clipboardWriter
	clipboardWriter = func(s string) error { *copied = append(*copied, s); return nil }
	t.Cleanup(func() { clipboardWriter = orig })
	return copied
}

// rowWith is the screen row whose text contains s, or -1.
func rowWith(m *Model, s string) int {
	for y, ln := range m.lastFrameLines {
		if strings.Contains(stripANSI(ln), s) {
			return y
		}
	}
	return -1
}

// cellOf is the screen column where s starts on row y.
func cellOf(m *Model, y int, s string) int {
	plain := stripANSI(m.lastFrameLines[y])
	return lipgloss.Width(plain[:strings.Index(plain, s)])
}

func drag(m *Model, x0, y0, x1, y1 int) {
	m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: x0, Y: y0})
	m.Update(tea.MouseMsg{Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft, X: (x0 + x1) / 2, Y: (y0 + y1) / 2})
	m.Update(tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft, X: x1, Y: y1})
}

// TestDragCopiesCleanText: dragging over a reply copies it as text, with the scene on and
// with or without the wide-screen gutter: no braille, rail, bars or indentation, each wrapped
// line whole again, and the source's own line breaks kept.
func TestDragCopiesCleanText(t *testing.T) {
	for _, width := range []int{100, 170} {
		copied := captureClipboard(t)
		m := selectChatModel(t, width, 70, selPrompt, selReply)
		useSpinner(t, "pulse") // so that the only braille on screen is the scene's
		view := m.View()
		if !strings.ContainsFunc(stripANSI(view), isBrailleRune) {
			t.Fatalf("%d: the test needs the scene on:\n%s", width, stripANSI(view))
		}
		top, bottom := rowWith(m, "The relay keeps one"), rowWith(m, "somebody else shipped")
		if top < 0 || bottom <= top || rowWith(m, "lost when a single") < 0 {
			t.Fatalf("%d: expected the reply to wrap on screen:\n%s", width, stripANSI(view))
		}
		if y := rowWith(m, "/srv/app/"); y < 0 || !strings.HasSuffix(stripANSI(m.tlCache.lines[m.chatViewTop+y-chatProseTop]), "/srv/app/ ") {
			t.Fatalf("%d: expected the code to wrap just after a space", width)
		}
		drag(m, 0, top, width-1, bottom)
		if len(*copied) != 1 || (*copied)[0] != selWant {
			t.Fatalf("%d: copied\n%q\nwant\n%q", width, *copied, selWant)
		}
		if !strings.Contains(m.toast, "Copied") {
			t.Fatalf("%d: expected a toast, got %q", width, m.toast)
		}

		// The prompt the screen wrapped copies as the one line it was.
		first, last := rowWith(m, "How should the relay"), rowWith(m, "by hand?")
		if first < 0 || last <= first {
			t.Fatalf("%d: expected the prompt to wrap:\n%s", width, stripANSI(m.View()))
		}
		m.View()
		drag(m, 0, first, width-1, last)
		if len(*copied) != 2 || (*copied)[1] != selPrompt {
			t.Fatalf("%d: copied prompt %q, want %q", width, (*copied)[len(*copied)-1], selPrompt)
		}
	}
}

// TestDragPartOfALine copies from the cell pressed to the cell let go on, both included.
func TestDragPartOfALine(t *testing.T) {
	copied := captureClipboard(t)
	m := selectChatModel(t, 100, 60, "Hi", "Alpha beta gamma delta.")
	m.View()
	y := rowWith(m, "Alpha beta")
	x := cellOf(m, y, "beta")
	drag(m, x, y, x+len("beta gamma")-1, y)
	if len(*copied) != 1 || (*copied)[0] != "beta gamma" {
		t.Fatalf("copied %q", *copied)
	}
}

// TestSelectionHighlightStaysOutOfTheCache: while dragging, the selection shows in the frame,
// the frame keeps its size, and the cached timeline is left unmarked.
func TestSelectionHighlightStaysOutOfTheCache(t *testing.T) {
	captureClipboard(t)
	m := selectChatModel(t, 120, 30, selPrompt, selReply)
	m.View()
	if len(m.tlCache.lines) <= m.chatViewRows {
		t.Fatal("the timeline should be taller than the view, so it shows a slice of the cache")
	}
	top, bottom := rowWith(m, "Retry each failed"), rowWith(m, "short item")
	m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 0, Y: top})
	m.Update(tea.MouseMsg{Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft, X: 30, Y: bottom})
	frame := m.View()
	lines := strings.Split(frame, "\n")
	if len(lines) != m.height {
		t.Fatalf("frame has %d lines, want %d", len(lines), m.height)
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w > m.width {
			t.Fatalf("line %d is %d wide", i, w)
		}
	}
	for _, y := range []int{top, bottom} {
		on := strings.Index(lines[y], selectionOn)
		if on < 0 {
			t.Fatalf("expected row %d highlighted: %q", y, lines[y])
		}
		selected := lines[y][on+len(selectionOn):]
		selected = selected[:strings.Index(selected, selectionOff)]
		if strings.ContainsFunc(selected, isBrailleRune) || strings.Contains(selected, "│") || !strings.HasPrefix(selected, map[int]string{top: "• Retry", bottom: "• short"}[y]) {
			t.Fatalf("row %d highlights %q: just the text, from its start", y, selected)
		}
	}
	for _, ln := range m.tlCache.lines {
		if strings.Contains(ln, selectionOn) {
			t.Fatal("the highlight leaked into the cached timeline")
		}
	}
	// A key puts the shown selection away.
	m.Update(tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft, X: 30, Y: bottom})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if strings.Contains(m.View(), selectionOn) {
		t.Fatal("a key should clear the selection")
	}
}

// TestSelectionStaysOnItsTextWhileTheViewMoves: the selection is anchored to the timeline,
// so a reply streaming in below (which scrolls the view) doesn't move what's selected.
func TestSelectionStaysOnItsTextWhileTheViewMoves(t *testing.T) {
	copied := captureClipboard(t)
	m := selectChatModel(t, 100, 30, "Hi", selReply)
	m.View()
	y := rowWith(m, "Second line.")
	m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 0, Y: y})
	m.Update(tea.MouseMsg{Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft, X: 40, Y: y})
	m.chatViewTop += 3 // the view scrolled three lines while the button was down
	m.Update(tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft, X: 40, Y: y - 3})
	if len(*copied) != 1 || (*copied)[0] != "Second line." {
		t.Fatalf("copied %q, want the line the drag started and ended on", *copied)
	}
}

// TestClicksStillClick: a press and release on the same cell is a click: links open (on
// release, so a drag that starts on one doesn't), ⧉ copies the reply, and nothing is selected.
func TestClicksStillClick(t *testing.T) {
	copied := captureClipboard(t)
	var opened []string
	orig := openLink
	openLink = func(u string) (string, error) { opened = append(opened, u); return u, nil }
	t.Cleanup(func() { openLink = orig })

	m := selectChatModel(t, 100, 40, "Hi", "See [the relay notes](https://relay.example.com/notes) for the details.")
	m.View()
	y := rowWith(m, "the relay notes")
	x := cellOf(m, y, "relay notes")
	m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: x, Y: y})
	if len(opened) != 0 {
		t.Fatal("a link should wait for the release: the press may become a drag")
	}
	m.Update(tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft, X: x, Y: y})
	if len(opened) != 1 || opened[0] != "https://relay.example.com/notes" || len(*copied) != 0 {
		t.Fatalf("a click should open the link and copy nothing: opened %v, copied %q", opened, *copied)
	}
	m.View()
	drag(m, x, y, x+15, y)
	if len(opened) != 1 || len(*copied) != 1 {
		t.Fatalf("a drag from a link should copy, not open it: opened %v, copied %q", opened, *copied)
	}

	icons := copyIcons(m.View())
	if len(icons) != 1 {
		t.Fatalf("expected one ⧉, got %v", icons)
	}
	click(m, icons[0][1], icons[0][0])
	if len(*copied) != 2 || !strings.HasPrefix((*copied)[1], "See [the relay notes]") {
		t.Fatalf("⧉ should copy the reply as written, got %q", *copied)
	}
}

// TestBlurDropsAHalfMadeSelection: a drag whose release happens in another window copies
// nothing, and the next click is just a click.
func TestBlurDropsAHalfMadeSelection(t *testing.T) {
	copied := captureClipboard(t)
	m := selectChatModel(t, 100, 40, "Hi", selReply)
	m.View()
	y := rowWith(m, "First line.")
	m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 0, Y: y})
	m.Update(tea.MouseMsg{Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft, X: 30, Y: y + 1})
	m.Update(tea.BlurMsg{})
	m.Update(tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft, X: 30, Y: y + 1})
	if len(*copied) != 0 || m.chatSel.pressed || strings.Contains(m.View(), selectionOn) {
		t.Fatalf("a drag interrupted by leaving the window should leave nothing: %q", *copied)
	}
}

// TestRawMouseBytesSelect feeds the terminal's own SGR mouse bytes for a press, a drag and a
// release through Bubble Tea, so the events this relies on are the ones terminals send.
func TestRawMouseBytesSelect(t *testing.T) {
	copied := captureClipboard(t)
	m := selectChatModel(t, 100, 40, "Hi", "Alpha beta gamma delta.")
	m.View()
	y := rowWith(m, "Alpha beta")
	x := cellOf(m, y, "Alpha")
	// SGR: button;column;row (1-based), M for press and motion, m for release; 32 marks motion.
	raw := sgrMouse(0, x, y, 'M') + sgrMouse(32, x+6, y, 'M') + sgrMouse(0, x+9, y, 'm')
	got := readMouse(t, raw, 3)
	if got[0].Action != tea.MouseActionPress || got[1].Action != tea.MouseActionMotion || got[1].Button != tea.MouseButtonLeft || got[2].Action != tea.MouseActionRelease {
		t.Fatalf("unexpected events from the terminal's bytes: %+v", got)
	}
	for _, msg := range got {
		m.Update(msg)
	}
	if len(*copied) != 1 || (*copied)[0] != "Alpha beta" {
		t.Fatalf("copied %q", *copied)
	}
}

func sgrMouse(button, x, y int, final byte) string {
	return "\x1b[<" + itoa(button) + ";" + itoa(x+1) + ";" + itoa(y+1) + string(final)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// mouseRecorder is a program that keeps the mouse events it gets until it has n.
type mouseRecorder struct {
	n   int
	got []tea.MouseMsg
}

func (r *mouseRecorder) Init() tea.Cmd { return nil }
func (r *mouseRecorder) View() string  { return "" }
func (r *mouseRecorder) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if mm, ok := msg.(tea.MouseMsg); ok {
		r.got = append(r.got, mm)
		if len(r.got) == r.n {
			return r, tea.Quit
		}
	}
	return r, nil
}

func readMouse(t *testing.T, raw string, n int) []tea.MouseMsg {
	t.Helper()
	rec := &mouseRecorder{n: n}
	p := tea.NewProgram(rec, tea.WithInput(bytes.NewReader([]byte(raw))), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = p.Run()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		p.Kill()
		t.Fatalf("got %d of %d mouse events", len(rec.got), n)
	}
	if len(rec.got) != n {
		t.Fatalf("got %d of %d mouse events: %+v", len(rec.got), n, rec.got)
	}
	return rec.got
}

// TestRenderedLinesSayHowTheyCopy: the renderer's own record of wraps, not a guess from how
// full a line looks, decides what rejoins.
func TestRenderedLinesSayHowTheyCopy(t *testing.T) {
	lines, metas := renderMarkdownProseSel("aaaa bbbb cccc\nshort\n"+strings.Repeat("x", 30), 12)
	var got []selJoin
	for _, md := range metas {
		got = append(got, md.join)
	}
	want := []selJoin{joinBreak, joinSpace, joinBreak, joinBreak, joinTight, joinTight}
	if len(lines) != len(want) || len(metas) != len(lines) {
		t.Fatalf("lines %q metas %+v", lines, metas)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d (%q) joins %d, want %d", i, stripANSI(lines[i]), got[i], want[i])
		}
	}
}

// TestDragCopiesAnotherSessionsMessage: a message from another session sits in its own card,
// behind a bar; its text copies like a reply's.
func TestDragCopiesAnotherSessionsMessage(t *testing.T) {
	copied := captureClipboard(t)
	m := selectChatModel(t, 100, 50, "[Message from pixel-art]: "+selParagraph+"\n\n- "+selListItem, "Thanks.")
	m.View()
	top, bottom := rowWith(m, "The relay keeps one"), rowWith(m, "lost when a single")
	if top < 0 || bottom <= top {
		t.Fatalf("expected the message to wrap:\n%s", stripANSI(m.View()))
	}
	drag(m, 0, top, 99, bottom+1)
	if want := selParagraph + "\n\n• " + selListItem; len(*copied) != 1 || (*copied)[0] != want {
		t.Fatalf("copied %q\nwant %q", *copied, want)
	}
}

// TestDragFromOutsideTheTimelineSelectsNothing: a drag that starts on the composer, not the
// timeline, isn't a selection.
func TestDragFromOutsideTheTimelineSelectsNothing(t *testing.T) {
	copied := captureClipboard(t)
	m := selectChatModel(t, 100, 40, "Hi", selReply)
	m.View()
	drag(m, 4, m.chatComposerTopY+1, 40, rowWith(m, "First line."))
	if len(*copied) != 0 || strings.Contains(m.View(), selectionOn) {
		t.Fatalf("a drag from the composer selected %q", *copied)
	}
}

// TestSelectingAboveAStreamingReply: while a reply streams, the turns above come from a
// cache; their lines still copy cleanly.
func TestSelectingAboveAStreamingReply(t *testing.T) {
	now := time.Now()
	snap := manager.TaskSnapshot{
		Task: core.Task{ID: "t", Name: "relay", ActiveHarness: core.HarnessClaude, State: core.StateRunning},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "First question", Timestamp: now},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: selParagraph, Timestamp: now},
			{Kind: "user", Text: "Second question", Timestamp: now},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: "Second answer so f", Timestamp: now},
		},
	}
	cache := &timelineRenderCache{}
	var first []selLine
	for pass := range 2 { // the second pass takes the first turn from the cache
		snap.Timeline[3].Text += "ar"
		lines, _, _, sels := renderTimelineWithSpans(snap, 100, false, false, "⠋", now, renderMarkdownCachedForTest, cache)
		if len(sels) != len(lines) {
			t.Fatalf("pass %d: %d lines but %d copy records", pass, len(lines), len(sels))
		}
		var from, to selPos
		for i, ln := range lines {
			if strings.Contains(stripANSI(ln), "The relay keeps one") {
				from = selPos{line: i}
			}
			if strings.Contains(stripANSI(ln), "network drops.") {
				to = selPos{line: i, col: 200}
			}
		}
		if got := selectionText(lines, sels, from, to); got != selParagraph {
			t.Fatalf("pass %d: copied %q", pass, got)
		}
		if pass == 0 {
			first = sels
		} else if len(first) == 0 || sels[from.line] != first[from.line] {
			t.Fatal("the cached turn lost how its lines copy")
		}
	}
	if !cache.prefixValid {
		t.Fatal("the test should exercise the cached prefix")
	}
}
