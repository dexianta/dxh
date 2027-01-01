package tui

import (
	"strings"
	"testing"
)

func termOf(cols, rows int, chunks ...string) *shellTerm {
	t := newShellTerm(cols, rows)
	for _, c := range chunks {
		t.Write([]byte(c))
	}
	return t
}

func TestShellTermRedrawsLikeATerminal(t *testing.T) {
	cases := []struct {
		name   string
		chunks []string
		want   string
	}{
		{"carriage return progress", []string{"10%\r50%\r100%\r\n"}, "100%"},
		{"erase to end of line", []string{"abcdef\r\x1b[Kxy"}, "xy"},
		{"backspace", []string{"ab\bc"}, "ac"},
		{"cursor up redraws two lines", []string{"a: 0\r\nb: 0\r\n\x1b[2A\ra: 1\r\nb: 1\r\n"}, "a: 1\nb: 1"},
		{"colours drop out of the text", []string{"\x1b[1;32mok\x1b[0m done"}, "ok done"},
		{"utf-8 split across reads", []string{"\xe4\xbd", "\xa0好"}, "你好"},
		{"titles and links are skipped", []string{"\x1b]0;title\x07\x1b]8;;https://x\x1b\\link\x1b]8;;\x1b\\ end"}, "link end"},
		{"clear wipes the screen", []string{"old\r\nstuff\r\n\x1b[H\x1b[2J\x1b[3Jnew"}, "new"},
		{"autowrap at the width", []string{"0123456789abcde"}, "0123456789\nabcde"},
		{"full screen app leaves main output alone", []string{"main\r\n\x1b[?1049h\x1b[Hfull\x1b[?1049l", "after"}, "main\nafter"},
		// "abcd" → delete 2 at col 0 → "cd" → overwrite with "xy" → insert 2 blanks at col 0.
		{"insert and delete chars", []string{"abcd\r\x1b[2Pxy\r\x1b[2@"}, "  xy"},
	}
	for _, c := range cases {
		if got := termOf(10, 5, c.chunks...).Text(); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestShellTermScrollRegionKeepsBottomBar(t *testing.T) {
	// apt-style: output scrolls in rows 1–3 while row 4 holds a progress bar.
	term := termOf(20, 4, "\x1b[1;3r", "l1\r\nl2\r\nl3\r\nl4\r\nl5", "\x1b7\x1b[4;1HProgress 50%\x1b8", "\r\nl6")
	if got, want := term.Text(), "l1\nl2\nl3\nl4\nl5\nl6\nProgress 50%"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	sb := 0
	v := term.View(20, 4, &sb, false)
	if got := stripANSI(strings.Join(v.Rows, "|")); got != "l4|l5|l6|Progress 50%" {
		t.Fatalf("expected the screen to show the region plus the bar, got %q", got)
	}
}

func TestShellTermAnswersCursorQueries(t *testing.T) {
	term := termOf(20, 5, "ab\x1b[6n")
	if got := string(term.TakeReplies()); got != "\x1b[1;3R" {
		t.Fatalf("expected a cursor position report, got %q", got)
	}
	if got := term.TakeReplies(); len(got) != 0 {
		t.Fatalf("replies should be taken once, got %q", got)
	}
}

func TestShellTermViewKeepsColoursCursorAndScroll(t *testing.T) {
	term := termOf(20, 3, "\x1b[1;32mok\x1b[0m done\r\npw: ")
	sb := 0
	v := term.View(20, 3, &sb, true)
	if len(v.Rows) != 2 {
		t.Fatalf("expected 2 rows (blank padding not drawn), got %q", v.Rows)
	}
	if !strings.Contains(v.Rows[0], "\x1b[0;1;38;5;2mok\x1b[0m done") {
		t.Fatalf("expected the green bold span, got %q", v.Rows[0])
	}
	if v.CursorRow != 1 || !strings.HasSuffix(v.Rows[1], "pw: \x1b[0;7m \x1b[0m") {
		t.Fatalf("expected a block cursor after the prompt, got row %d %q", v.CursorRow, v.Rows[1])
	}
	term.Write([]byte("\x1b[?25l"))
	if v := term.View(20, 3, &sb, true); v.CursorRow != -1 {
		t.Fatal("a hidden cursor should not be drawn")
	}

	many := newShellTerm(20, 3)
	for i := 0; i < 10; i++ {
		many.Write([]byte("line\r\n"))
	}
	many.Write([]byte("last"))
	sb = 100
	v = many.View(20, 3, &sb, false)
	if sb != 8 || v.Hidden != 8 || v.Total != 11 {
		t.Fatalf("expected scroll clamped to 8 of 11 lines, got sb=%d hidden=%d total=%d", sb, v.Hidden, v.Total)
	}
	sb = 0
	if v := many.View(20, 3, &sb, false); stripANSI(v.Rows[2]) != "last" {
		t.Fatalf("expected the tail at the bottom, got %q", v.Rows)
	}
}

func TestShellTermWideRunesAndScrollbackCap(t *testing.T) {
	term := termOf(10, 3, "你好x")
	sb := 0
	if v := term.View(4, 3, &sb, false); stripANSI(v.Rows[0]) != "你好" {
		t.Fatalf("expected wide runes cut on a cell boundary, got %q", v.Rows[0])
	}
	capped := newShellTerm(10, 3)
	capped.maxLines = 50
	for i := 0; i < 80; i++ {
		capped.Write([]byte("x\r\n"))
	}
	if !capped.Truncated() || strings.Count(capped.Text(), "x") > 50 {
		t.Fatalf("expected old lines dropped past the cap, truncated=%v lines=%d", capped.Truncated(), strings.Count(capped.Text(), "x"))
	}
}

func TestShellTermShrinkAfterClearKeepsTheCursorOnScreen(t *testing.T) {
	term := termOf(20, 10, "a\r\nb\r\n\x1b[H\x1b[2J$ ")
	term.Resize(20, 4)
	// The blank padding goes; the cursor stays on the prompt's row, inside the screen.
	p := string(term.Paint())
	if !strings.Contains(p, "$\r\n\x1b[3;3H") {
		t.Fatalf("expected the cursor on the prompt row after shrinking, got %q", p)
	}
	sb := 0
	if v := term.View(20, 4, &sb, true); v.CursorRow < 0 {
		t.Fatalf("expected the cursor visible, got %q", v.Rows)
	}
}

func TestShellTermAlternateScreenDrawsInPlace(t *testing.T) {
	term := termOf(10, 3, "before\r\n\x1b[?1049h\x1b[2J\x1b[H", "top\x1b[3;1Hbottom")
	sb := 0
	v := term.View(10, 3, &sb, false)
	if !v.Alt || stripANSI(strings.Join(v.Rows, "|")) != "top||bottom" {
		t.Fatalf("expected the full-screen app's screen, got alt=%v %q", v.Alt, v.Rows)
	}
	term.Write([]byte("\x1b[?1049l"))
	if v := term.View(10, 3, &sb, false); v.Alt || stripANSI(v.Rows[0]) != "before" {
		t.Fatalf("expected the main screen back, got %q", v.Rows)
	}
}

func TestShellTermHandlesHugeCSIParamsAndNarrowAltExit(t *testing.T) {
	// Huge CSI parameters must not OOM or spin under lock.
	term := newShellTerm(20, 4)
	term.Write([]byte("abcd\r\x1b[999999999@\x1b[999999999S\x1b[999999999T\x1b[999999999L\x1b[999999999M\x1b[999999999X"))
	term.Write([]byte("\x1b[" + strings.Repeat("9", 1024) + "A"))

	// Narrowing and height-shrinking resize while in alt screen must clamp restored main cursor
	// into the visible screen [screenTop, screenTop+rows-1] so CSI 6 n stays >= 1.
	wide := newShellTerm(40, 8)
	wide.Write([]byte("r0\r\nr1\r\nr2\r\nr3\r\nr4\r\nr5\x1b[2;35H"))
	wide.Write([]byte("\x1b[?1049h"))
	wide.Resize(12, 3)
	wide.Write([]byte("\x1b[?1049l"))
	wide.Write([]byte("\x1b[6n"))
	if wide.curX >= wide.cols || wide.curX < 0 || wide.curY < wide.screenTop() || wide.curY >= wide.screenTop()+wide.rows {
		t.Fatalf("restored cursor out of visible screen after alt exit: (%d,%d) top=%d in %dx%d", wide.curX, wide.curY, wide.screenTop(), wide.cols, wide.rows)
	}
	if rep := string(wide.TakeReplies()); !strings.HasPrefix(rep, "\x1b[1;") {
		t.Fatalf("expected positive row in DSR reply after shrinking alt exit, got %q", rep)
	}

	// CSI 3 J and ESC 8 must never leave curY negative or panic in View.
	wide.Write([]byte("\x1b[3J\x1b8"))
	sb := 0
	_ = wide.View(12, 4, &sb, true)
}
