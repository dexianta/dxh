package tui

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// shellTerm is the small terminal emulator behind the !cmd card. It understands enough of
// VT100/xterm for what commands print outside a full-screen app — prompts (sudo, y/n),
// progress bars that redraw with \r or cursor moves, colours — and keeps everything as
// scrollback. The "screen" is the last rows lines; cursor addressing works inside it.
// Full-screen programs get a separate alternate screen of exactly rows lines.
//
// It is safe for concurrent use: the PTY reader writes while View reads.
type shellTerm struct {
	mu sync.Mutex

	cols, rows int
	lines      [][]shellCell // main buffer: scrollback + screen
	alt        [][]shellCell // the alternate screen while a full-screen program has it
	maxLines   int
	dropped    int // lines dropped off the top of the main buffer

	curX, curY       int // curY indexes the active buffer
	savedX, savedY   int
	pen              cellStyle
	wrapNext         bool
	cursorHidden     bool
	appCursor        bool // DECCKM: arrows send ESC O A instead of ESC [ A
	bracketedPaste   bool
	scrollTop        int // scroll region, screen rows (0-based, inclusive)
	scrollBot        int
	mainSaveX        int
	mainSaveY        int
	mainCursorHidden bool
	altSwitches      int
	modes            map[int]bool // mouse/focus reporting a program switched on
	modifyOtherKeys  int          // xterm's extended keys (CSI > 4 ; n m)
	kittyKeys        []int        // kitty keyboard protocol flags stack (CSI > f u)

	state   int
	params  []byte
	private byte
	inter   byte
	utf8buf []byte
	replies []byte // answers to DSR/DA queries, written back to the PTY by the owner
}

type shellCell struct {
	r rune // 0 = blank; -1 = second column of a wide rune
	s cellStyle
}

// cellStyle is an SGR pen. Colours: 0 default, 1..256 palette index+1, colorRGBFlag|rgb truecolor.
type cellStyle struct {
	fg, bg int32
	attrs  uint8
}

const (
	attrBold uint8 = 1 << iota
	attrDim
	attrItalic
	attrUnderline
	attrReverse
	attrStrike
)

const colorRGBFlag = int32(1 << 24)

const (
	stGround = iota
	stEsc
	stEscInter // ESC ( B and friends: one more byte
	stCSI
	stString // OSC / DCS / APC / PM / SOS: skip until BEL or ST
	stStringEsc
)

const shellTermMaxLines = 5000

func newShellTerm(cols, rows int) *shellTerm {
	t := &shellTerm{maxLines: shellTermMaxLines}
	t.cols, t.rows = max(10, cols), max(2, rows)
	t.scrollTop, t.scrollBot = 0, t.rows-1
	t.lines = [][]shellCell{nil}
	return t
}

// Write feeds PTY output. It never blocks.
func (t *shellTerm) Write(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range p {
		t.feed(b)
	}
}

// TakeReplies returns (and clears) answers owed to the program for DSR/DA queries.
func (t *shellTerm) TakeReplies() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.replies
	t.replies = nil
	return r
}

// Resize changes the screen size. Existing lines are kept as they are.
func (t *shellTerm) Resize(cols, rows int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cols, rows = max(10, cols), max(2, rows)
	if cols == t.cols && rows == t.rows {
		return
	}
	if t.alt == nil && rows < t.rows {
		// After `clear` the screen is blank padding below the cursor; shrink that
		// first so the cursor stays on screen.
		for len(t.lines)-1 > t.curY && len(trimCells(t.lines[len(t.lines)-1])) == 0 {
			t.lines = t.lines[:len(t.lines)-1]
		}
	}
	t.cols, t.rows = cols, rows
	t.scrollTop, t.scrollBot = 0, rows-1
	if t.alt != nil {
		for len(t.alt) < rows {
			t.alt = append(t.alt, nil)
		}
		if len(t.alt) > rows {
			t.alt = t.alt[len(t.alt)-rows:]
		}
		t.curY = min(t.curY, rows-1)
	}
	t.curX = min(t.curX, cols-1)
	t.wrapNext = false
}

// Modes reports the input modes the program asked for.
func (t *shellTerm) Modes() (appCursor, bracketedPaste bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.appCursor, t.bracketedPaste
}

func (t *shellTerm) buf() *[][]shellCell {
	if t.alt != nil {
		return &t.alt
	}
	return &t.lines
}

// screenTop is the buffer index of screen row 0.
func (t *shellTerm) screenTop() int {
	if t.alt != nil {
		return 0
	}
	return max(0, len(t.lines)-t.rows)
}

func (t *shellTerm) ensureLine(y int) {
	b := t.buf()
	for len(*b) <= y {
		*b = append(*b, nil)
	}
}

func (t *shellTerm) feed(b byte) {
	switch t.state {
	case stEsc:
		t.escByte(b)
		return
	case stEscInter:
		t.state = stGround
		return
	case stCSI:
		t.csiByte(b)
		return
	case stString:
		switch b {
		case 0x07:
			t.state = stGround
		case 0x1b:
			t.state = stStringEsc
		}
		return
	case stStringEsc:
		if b == '\\' {
			t.state = stGround
		} else if b != 0x1b {
			t.state = stString
		}
		return
	}
	// Ground.
	if len(t.utf8buf) > 0 || b >= 0x80 {
		t.utf8buf = append(t.utf8buf, b)
		if !utf8.FullRune(t.utf8buf) {
			if len(t.utf8buf) < utf8.UTFMax {
				return
			}
		}
		r, _ := utf8.DecodeRune(t.utf8buf)
		t.utf8buf = t.utf8buf[:0]
		t.print(r)
		return
	}
	switch {
	case b == 0x1b:
		t.state = stEsc
	case b == '\r':
		t.curX, t.wrapNext = 0, false
	case b == '\n' || b == 0x0b || b == 0x0c:
		t.lineFeed()
	case b == '\b':
		if t.wrapNext {
			t.wrapNext = false
		} else if t.curX > 0 {
			t.curX--
		}
	case b == '\t':
		t.curX = min(t.cols-1, (t.curX/8+1)*8)
		t.wrapNext = false
	case b < 0x20 || b == 0x7f:
		// BEL, SO/SI, NUL…: nothing to draw.
	default:
		t.print(rune(b))
	}
}

func (t *shellTerm) escByte(b byte) {
	t.state = stGround
	switch b {
	case '[':
		t.state = stCSI
		t.params = t.params[:0]
		t.private, t.inter = 0, 0
	case ']', 'P', '_', '^', 'X':
		t.state = stString
	case '(', ')', '*', '+', '#', '%':
		t.state = stEscInter
	case '7':
		t.savedX, t.savedY = t.curX, t.curY-t.screenTop()
	case '8':
		t.curX = min(max(0, t.savedX), t.cols-1)
		t.curY = t.screenTop() + min(max(0, t.savedY), t.rows-1)
		t.ensureLine(t.curY)
		t.wrapNext = false
	case 'D':
		t.lineFeed()
	case 'E':
		t.curX = 0
		t.lineFeed()
	case 'M':
		t.reverseIndex()
	case 'c':
		t.reset()
	}
}

func (t *shellTerm) csiByte(b byte) {
	switch {
	case b >= '0' && b <= '9' || b == ';' || b == ':':
		if len(t.params) < 256 {
			t.params = append(t.params, b)
		}
	case b == '?' || b == '>' || b == '<' || b == '=':
		t.private = b
	case b >= 0x20 && b <= 0x2f:
		t.inter = b
	case b >= 0x40 && b <= 0x7e:
		t.state = stGround
		t.csi(b)
	case b == 0x1b:
		t.state = stEsc
	default:
		// C0 inside a CSI: ignore.
	}
}

func (t *shellTerm) csiParams() []int {
	if len(t.params) == 0 {
		return nil
	}
	parts := strings.FieldsFunc(string(t.params), func(r rune) bool { return r == ';' })
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		if i := strings.IndexByte(p, ':'); i >= 0 {
			p = p[:i]
		}
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

func param(ps []int, i, def int) int {
	if i < len(ps) && ps[i] > 0 {
		return ps[i]
	}
	return def
}

func (t *shellTerm) csi(final byte) {
	ps := t.csiParams()
	if t.private == '?' {
		if final == 'h' || final == 'l' {
			for _, p := range ps {
				t.privateMode(p, final == 'h')
			}
		}
		return
	}
	if t.private != 0 || t.inter != 0 {
		switch {
		case t.private == '>' && final == 'c':
			t.replies = append(t.replies, "\x1b[>0;10;1c"...)
		case t.private == '>' && final == 'm' && param(ps, 0, 0) == 4:
			t.modifyOtherKeys = param(ps, 1, 0)
		case t.private == '>' && final == 'u':
			t.kittyKeys = append(t.kittyKeys, param(ps, 0, 0))
		case t.private == '<' && final == 'u':
			t.kittyKeys = t.kittyKeys[:max(0, len(t.kittyKeys)-param(ps, 0, 1))]
		case t.private == '=' && final == 'u':
			if len(t.kittyKeys) == 0 {
				t.kittyKeys = []int{0}
			}
			top := &t.kittyKeys[len(t.kittyKeys)-1]
			switch f := param(ps, 0, 0); param(ps, 1, 1) {
			case 2:
				*top |= f
			case 3:
				*top &^= f
			default:
				*top = f
			}
		}
		return
	}
	top := t.screenTop()
	switch final {
	case 'A':
		t.moveTo(t.curX, t.curY-param(ps, 0, 1))
	case 'B', 'e':
		t.moveTo(t.curX, t.curY+param(ps, 0, 1))
	case 'C', 'a':
		t.moveTo(t.curX+param(ps, 0, 1), t.curY)
	case 'D':
		t.moveTo(t.curX-param(ps, 0, 1), t.curY)
	case 'E':
		t.moveTo(0, t.curY+param(ps, 0, 1))
	case 'F':
		t.moveTo(0, t.curY-param(ps, 0, 1))
	case 'G', '`':
		t.moveTo(param(ps, 0, 1)-1, t.curY)
	case 'd':
		t.moveTo(t.curX, top+param(ps, 0, 1)-1)
	case 'H', 'f':
		t.moveTo(param(ps, 1, 1)-1, top+param(ps, 0, 1)-1)
	case 'J':
		t.eraseDisplay(param(ps, 0, 0))
	case 'K':
		t.eraseLine(param(ps, 0, 0))
	case 'X':
		t.ensureLine(t.curY)
		line := (*t.buf())[t.curY]
		n := min(param(ps, 0, 1), t.cols)
		for x := t.curX; x < t.curX+n && x < len(line); x++ {
			line[x] = shellCell{s: t.pen}
		}
	case 'P':
		t.deleteChars(min(param(ps, 0, 1), t.cols))
	case '@':
		t.insertChars(min(param(ps, 0, 1), t.cols))
	case 'L':
		t.insertLines(min(param(ps, 0, 1), t.rows))
	case 'M':
		t.deleteLines(min(param(ps, 0, 1), t.rows))
	case 'S':
		n := min(param(ps, 0, 1), t.rows)
		for i := 0; i < n; i++ {
			t.scrollUp()
		}
	case 'T':
		n := min(param(ps, 0, 1), t.rows)
		for i := 0; i < n; i++ {
			t.scrollDown()
		}
	case 'm':
		t.sgr(ps)
	case 'r':
		tp, bt := param(ps, 0, 1)-1, param(ps, 1, t.rows)-1
		if tp < bt && bt < t.rows {
			t.scrollTop, t.scrollBot = tp, bt
		} else {
			t.scrollTop, t.scrollBot = 0, t.rows-1
		}
		t.moveTo(0, top)
	case 's':
		t.savedX, t.savedY = t.curX, t.curY-top
	case 'u':
		t.moveTo(t.savedX, top+t.savedY)
	case 'n':
		switch param(ps, 0, 0) {
		case 5:
			t.replies = append(t.replies, "\x1b[0n"...)
		case 6:
			t.replies = append(t.replies, "\x1b["+strconv.Itoa(t.curY-top+1)+";"+strconv.Itoa(t.curX+1)+"R"...)
		}
	case 'c':
		t.replies = append(t.replies, "\x1b[?62;22c"...)
	}
}

func (t *shellTerm) privateMode(p int, on bool) {
	if trackedModes[p] {
		if t.modes == nil {
			t.modes = map[int]bool{}
		}
		t.modes[p] = on
		return
	}
	switch p {
	case 1:
		t.appCursor = on
	case 25:
		t.cursorHidden = !on
	case 2004:
		t.bracketedPaste = on
	case 47, 1047, 1049:
		if on && t.alt == nil {
			t.mainSaveX, t.mainSaveY, t.mainCursorHidden = t.curX, t.curY, t.cursorHidden
			t.alt = make([][]shellCell, t.rows)
			t.curX, t.curY = 0, 0
			t.altSwitches++
		} else if !on && t.alt != nil {
			t.alt = nil
			t.altSwitches++
			top := t.screenTop()
			t.curX = min(max(0, t.mainSaveX), t.cols-1)
			t.curY = min(max(top, t.mainSaveY), top+t.rows-1)
			t.cursorHidden = t.mainCursorHidden
			t.ensureLine(t.curY)
		}
		t.scrollTop, t.scrollBot = 0, t.rows-1
		t.wrapNext = false
	}
}

// moveTo puts the cursor at column x of buffer line y, clamped to the screen.
func (t *shellTerm) moveTo(x, y int) {
	top := t.screenTop()
	t.curX = min(max(0, x), t.cols-1)
	t.curY = min(max(top, y), top+t.rows-1)
	t.ensureLine(t.curY)
	t.wrapNext = false
}

func (t *shellTerm) print(r rune) {
	w := runewidth.RuneWidth(r)
	if w == 0 {
		// Combining marks and other zero-width runes: drop rather than misplace them.
		return
	}
	if t.wrapNext || t.curX+w > t.cols {
		t.curX = 0
		t.lineFeed()
	}
	t.ensureLine(t.curY)
	b := t.buf()
	line := (*b)[t.curY]
	for len(line) < t.curX+w {
		line = append(line, shellCell{})
	}
	line[t.curX] = shellCell{r: r, s: t.pen}
	if w == 2 {
		line[t.curX+1] = shellCell{r: -1, s: t.pen}
	}
	(*b)[t.curY] = line
	t.curX += w
	if t.curX >= t.cols {
		t.curX = t.cols - 1
		t.wrapNext = true
	}
}

func (t *shellTerm) lineFeed() {
	t.wrapNext = false
	top := t.screenTop()
	if t.curY-top == t.scrollBot {
		t.scrollUp()
		return
	}
	if t.alt != nil {
		t.curY = min(t.curY+1, t.rows-1)
		return
	}
	t.curY++
	t.ensureLine(t.curY)
}

// scrollUp scrolls the scroll region up one line. In the main buffer with the region at
// the top of the screen, the line that leaves goes to scrollback, as in xterm.
func (t *shellTerm) scrollUp() {
	top := t.screenTop()
	rt, rb := top+t.scrollTop, top+t.scrollBot
	if t.alt != nil {
		copy(t.alt[rt:rb], t.alt[rt+1:rb+1])
		t.alt[rb] = nil
		return
	}
	if t.scrollTop == 0 {
		// Insert a blank line below the region: the screen moves down one line, so
		// the region's top line becomes scrollback and the rows below it stay put.
		// That needs a full-height screen first, or the screen wouldn't move.
		t.ensureLine(top + t.rows - 1)
		top = t.screenTop()
		rb = top + t.scrollBot
		at := rb + 1
		t.lines = append(t.lines, nil)
		copy(t.lines[at+1:], t.lines[at:])
		t.lines[at] = nil
		t.curY++
		t.trimScrollback()
		return
	}
	t.ensureLine(rb)
	copy(t.lines[rt:rb], t.lines[rt+1:rb+1])
	t.lines[rb] = nil
}

func (t *shellTerm) scrollDown() {
	top := t.screenTop()
	rt, rb := top+t.scrollTop, top+t.scrollBot
	t.ensureLine(rb)
	b := *t.buf()
	copy(b[rt+1:rb+1], b[rt:rb])
	b[rt] = nil
}

func (t *shellTerm) reverseIndex() {
	top := t.screenTop()
	if t.curY-top == t.scrollTop {
		t.scrollDown()
		return
	}
	t.moveTo(t.curX, t.curY-1)
}

func (t *shellTerm) insertLines(n int) {
	top := t.screenTop()
	if row := t.curY - top; row < t.scrollTop || row > t.scrollBot {
		return
	}
	saved := t.scrollTop
	t.scrollTop = t.curY - top
	for i := 0; i < n; i++ {
		t.scrollDown()
	}
	t.scrollTop = saved
	t.curX = 0
}

func (t *shellTerm) deleteLines(n int) {
	top := t.screenTop()
	row := t.curY - top
	if row < t.scrollTop || row > t.scrollBot {
		return
	}
	rt, rb := t.curY, top+t.scrollBot
	t.ensureLine(rb)
	b := *t.buf()
	for i := 0; i < n; i++ {
		copy(b[rt:rb], b[rt+1:rb+1])
		b[rb] = nil
	}
	t.curX = 0
}

func (t *shellTerm) deleteChars(n int) {
	t.ensureLine(t.curY)
	b := t.buf()
	line := (*b)[t.curY]
	if t.curX >= len(line) {
		return
	}
	end := min(len(line), t.curX+n)
	(*b)[t.curY] = append(line[:t.curX], line[end:]...)
}

func (t *shellTerm) insertChars(n int) {
	if n <= 0 {
		return
	}
	n = min(n, t.cols)
	t.ensureLine(t.curY)
	b := t.buf()
	line := (*b)[t.curY]
	if t.curX >= len(line) {
		return
	}
	ins := make([]shellCell, n)
	line = append(line[:t.curX], append(ins, line[t.curX:]...)...)
	if len(line) > t.cols {
		line = line[:t.cols]
	}
	(*b)[t.curY] = line
}

func (t *shellTerm) eraseLine(mode int) {
	t.ensureLine(t.curY)
	b := t.buf()
	line := (*b)[t.curY]
	switch mode {
	case 0:
		if t.curX < len(line) {
			line = line[:t.curX]
		}
	case 1:
		for x := 0; x <= t.curX && x < len(line); x++ {
			line[x] = shellCell{}
		}
	case 2:
		line = nil
	}
	(*b)[t.curY] = line
	t.wrapNext = false
}

func (t *shellTerm) eraseDisplay(mode int) {
	top := t.screenTop()
	b := t.buf()
	switch mode {
	case 0:
		t.eraseLine(0)
		for y := t.curY + 1; y < len(*b); y++ {
			(*b)[y] = nil
		}
	case 1:
		for y := top; y < t.curY && y < len(*b); y++ {
			(*b)[y] = nil
		}
		t.eraseLine(1)
	case 2:
		if t.alt != nil {
			for y := range t.alt {
				t.alt[y] = nil
			}
			return
		}
		// Keep what was on screen as scrollback, as terminals do on `clear`, and start a
		// fresh screen below it.
		last := t.lastUsedLine()
		if last >= top {
			for len(t.lines) < last+1+t.rows {
				t.lines = append(t.lines, nil)
			}
			t.lines = t.lines[:last+1+t.rows]
			t.curY = last + 1 + (t.curY - top)
			t.trimScrollback()
		}
	case 3:
		if t.alt == nil {
			cur := min(max(0, t.curY-top), t.rows-1)
			t.lines = make([][]shellCell, t.rows)
			t.dropped = 0
			t.curY = cur
		}
	}
}

func (t *shellTerm) lastUsedLine() int {
	for y := len(t.lines) - 1; y >= 0; y-- {
		if len(trimCells(t.lines[y])) > 0 {
			return y
		}
	}
	return -1
}

func (t *shellTerm) trimScrollback() {
	if over := len(t.lines) - t.maxLines; over > 0 {
		t.lines = append([][]shellCell(nil), t.lines[over:]...)
		t.curY = max(0, t.curY-over)
		t.dropped += over
	}
}

// reset is RIS (ESC c): a fresh screen, keeping the scrollback the way terminals do.
func (t *shellTerm) reset() {
	if t.alt != nil {
		t.alt = nil
		t.altSwitches++
	}
	t.modes, t.modifyOtherKeys, t.kittyKeys = nil, 0, nil
	t.pen = cellStyle{}
	t.wrapNext, t.cursorHidden, t.appCursor, t.bracketedPaste = false, false, false, false
	t.scrollTop, t.scrollBot = 0, t.rows-1
	t.eraseDisplay(2)
	t.curX, t.curY = 0, t.screenTop()
	t.ensureLine(t.curY)
}

func (t *shellTerm) sgr(ps []int) {
	if len(ps) == 0 {
		t.pen = cellStyle{}
		return
	}
	for i := 0; i < len(ps); i++ {
		p := ps[i]
		switch {
		case p == 0:
			t.pen = cellStyle{}
		case p == 1:
			t.pen.attrs |= attrBold
		case p == 2:
			t.pen.attrs |= attrDim
		case p == 3:
			t.pen.attrs |= attrItalic
		case p == 4:
			t.pen.attrs |= attrUnderline
		case p == 7:
			t.pen.attrs |= attrReverse
		case p == 9:
			t.pen.attrs |= attrStrike
		case p == 22:
			t.pen.attrs &^= attrBold | attrDim
		case p == 23:
			t.pen.attrs &^= attrItalic
		case p == 24:
			t.pen.attrs &^= attrUnderline
		case p == 27:
			t.pen.attrs &^= attrReverse
		case p == 29:
			t.pen.attrs &^= attrStrike
		case p >= 30 && p <= 37:
			t.pen.fg = int32(p-30) + 1
		case p == 39:
			t.pen.fg = 0
		case p >= 40 && p <= 47:
			t.pen.bg = int32(p-40) + 1
		case p == 49:
			t.pen.bg = 0
		case p >= 90 && p <= 97:
			t.pen.fg = int32(p-90+8) + 1
		case p >= 100 && p <= 107:
			t.pen.bg = int32(p-100+8) + 1
		case p == 38 || p == 48:
			var c int32
			if i+2 < len(ps) && ps[i+1] == 5 {
				c = int32(ps[i+2]&0xff) + 1
				i += 2
			} else if i+4 < len(ps) && ps[i+1] == 2 {
				c = colorRGBFlag | int32(ps[i+2]&0xff)<<16 | int32(ps[i+3]&0xff)<<8 | int32(ps[i+4]&0xff)
				i += 4
			} else {
				return
			}
			if p == 38 {
				t.pen.fg = c
			} else {
				t.pen.bg = c
			}
		}
	}
}

func trimCells(line []shellCell) []shellCell {
	end := len(line)
	for end > 0 && (line[end-1].r == 0 || line[end-1].r == ' ') && line[end-1].s.bg == 0 && line[end-1].s.attrs&attrReverse == 0 {
		end--
	}
	return line[:end]
}

func (s cellStyle) sgr() string {
	if s == (cellStyle{}) {
		return "\x1b[0m"
	}
	var b strings.Builder
	b.WriteString("\x1b[0")
	for _, a := range []struct {
		bit  uint8
		code string
	}{{attrBold, "1"}, {attrDim, "2"}, {attrItalic, "3"}, {attrUnderline, "4"}, {attrReverse, "7"}, {attrStrike, "9"}} {
		if s.attrs&a.bit != 0 {
			b.WriteString(";" + a.code)
		}
	}
	writeColor := func(c int32, base string) {
		switch {
		case c == 0:
		case c&colorRGBFlag != 0:
			b.WriteString(";" + base + "8;2;" + strconv.Itoa(int(c>>16&0xff)) + ";" + strconv.Itoa(int(c>>8&0xff)) + ";" + strconv.Itoa(int(c&0xff)))
		default:
			b.WriteString(";" + base + "8;5;" + strconv.Itoa(int(c-1)))
		}
	}
	writeColor(s.fg, "3")
	writeColor(s.bg, "4")
	b.WriteString("m")
	return b.String()
}

// shellTermView is what the card draws: rendered rows plus where they sit in the output.
type shellTermView struct {
	Rows      []string
	Total     int  // lines of output in the active buffer
	Hidden    int  // lines below the window (scrolled back from the tail)
	Alt       bool // a full-screen program has the alternate screen
	CursorRow int  // row in Rows holding the cursor, or -1
}

// View renders at most maxRows lines of width cols, scrollBack lines up from the tail.
// With cursor set, the cursor cell is drawn reversed. scrollBack is clamped in place.
func (t *shellTerm) View(cols, maxRows int, scrollBack *int, cursor bool) shellTermView {
	t.mu.Lock()
	defer t.mu.Unlock()
	buf := t.lines
	alt := t.alt != nil
	if alt {
		buf = t.alt
	}
	showCursor := cursor && !t.cursorHidden
	end := len(buf) - 1
	if !alt {
		// Blank padding below the output isn't drawn, nor the cursor's empty line
		// unless the cursor is.
		end = t.lastUsedLine()
		if showCursor {
			end = max(end, t.curY)
		}
		if end >= len(buf) {
			end = len(buf) - 1
		}
	}
	total := end + 1
	maxRows = max(1, maxRows)
	sb := 0
	if scrollBack != nil {
		sb = min(max(0, *scrollBack), max(0, total-maxRows))
		*scrollBack = sb
	}
	last := end - sb
	first := max(0, last-maxRows+1)
	v := shellTermView{Total: total, Hidden: sb, Alt: alt, CursorRow: -1}
	for y := first; y <= last; y++ {
		cx := -1
		if showCursor && y == t.curY {
			cx = t.curX
			v.CursorRow = len(v.Rows)
		}
		v.Rows = append(v.Rows, renderCells(buf[y], cols, cx))
	}
	return v
}

func renderCells(line []shellCell, cols, cursorX int) string {
	if cursorX < 0 {
		line = trimCells(line)
	}
	var b strings.Builder
	cur := cellStyle{}
	styled := false
	w := 0
	for x := 0; w < cols; x++ {
		var c shellCell
		if x < len(line) {
			c = line[x]
		} else if x > cursorX {
			break
		}
		if c.r == -1 {
			continue
		}
		s := c.s
		if x == cursorX {
			s.attrs ^= attrReverse
		}
		if s != cur {
			b.WriteString(s.sgr())
			cur, styled = s, true
		}
		r := c.r
		if r == 0 {
			r = ' '
		}
		rw := runewidth.RuneWidth(r)
		if w+rw > cols {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	if styled && cur != (cellStyle{}) {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// Text is the plain output of the main buffer, for /copy ! and the scrollback after exit.
func (t *shellTerm) Text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	last := t.lastUsedLine()
	var b strings.Builder
	for y := 0; y <= last; y++ {
		if y > 0 {
			b.WriteByte('\n')
		}
		for _, c := range trimCells(t.lines[y]) {
			switch c.r {
			case -1:
			case 0:
				b.WriteByte(' ')
			default:
				b.WriteRune(c.r)
			}
		}
	}
	return b.String()
}

// Truncated reports whether old output fell off the top of the scrollback.
func (t *shellTerm) Truncated() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dropped > 0
}
