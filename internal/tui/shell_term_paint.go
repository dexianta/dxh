package tui

import (
	"fmt"
	"strings"
)

// trackedModes are the input/report modes a full-screen program may switch on, kept so
// /term can switch them back on when you return to it.
var trackedModes = map[int]bool{1000: true, 1002: true, 1003: true, 1004: true, 1005: true, 1006: true, 1015: true}

// termResetModes undoes whatever a program left switched on, before dxh takes the screen
// back: mouse and focus reports, app cursor and keypad, bracketed paste, cursor shape, and
// extended keys (xterm's modifyOtherKeys, kitty's keyboard flags) that would turn dxh's own
// Ctrl keys into sequences it doesn't read.
const termResetModes = "\x1b[0m\x1b[r\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1004l\x1b[?1005l\x1b[?1006l\x1b[?1015l" +
	"\x1b[?1l\x1b>\x1b[?2004l\x1b[0 q\x1b[>4;0m\x1b[=0;1u\x1b[<99u\x1b[?25h"

// AltSwitches counts switches between the main and alternate screens.
func (t *shellTerm) AltSwitches() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.altSwitches
}

// LastLine is the newest line of output with text in it, for a one-line glance.
func (t *shellTerm) LastLine() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.alt != nil {
		return ""
	}
	for y := len(t.lines) - 1; y >= 0; y-- {
		if cells := trimCells(t.lines[y]); len(cells) > 0 {
			var b strings.Builder
			for _, c := range cells {
				switch c.r {
				case -1:
				case 0:
					b.WriteByte(' ')
				default:
					b.WriteRune(c.r)
				}
			}
			return b.String()
		}
	}
	return ""
}

// Paint redraws the screen on a real terminal of the same size — what you'd see had you
// been watching — with the cursor, scroll region and input modes the program set.
func (t *shellTerm) Paint() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	var b strings.Builder
	b.WriteString("\x1b[0m\x1b[r\x1b[H\x1b[2J")
	top := t.screenTop()
	buf := t.lines
	if t.alt != nil {
		buf = t.alt
	}
	for r := 0; r < t.rows; r++ {
		if r > 0 {
			b.WriteString("\r\n")
		}
		if y := top + r; y < len(buf) {
			b.WriteString(renderCells(buf[y], t.cols, -1))
		}
	}
	if t.scrollTop != 0 || t.scrollBot != t.rows-1 {
		fmt.Fprintf(&b, "\x1b[%d;%dr", t.scrollTop+1, t.scrollBot+1)
	}
	fmt.Fprintf(&b, "\x1b[%d;%dH", min(max(1, t.curY-top+1), t.rows), t.curX+1)
	if t.pen != (cellStyle{}) {
		b.WriteString(t.pen.sgr())
	}
	if t.cursorHidden {
		b.WriteString("\x1b[?25l")
	} else {
		b.WriteString("\x1b[?25h")
	}
	if t.appCursor {
		b.WriteString("\x1b[?1h")
	}
	if t.bracketedPaste {
		b.WriteString("\x1b[?2004h")
	}
	for p, on := range t.modes {
		if on {
			fmt.Fprintf(&b, "\x1b[?%dh", p)
		}
	}
	if t.modifyOtherKeys > 0 {
		fmt.Fprintf(&b, "\x1b[>4;%dm", t.modifyOtherKeys)
	}
	if n := len(t.kittyKeys); n > 0 && t.kittyKeys[n-1] != 0 {
		fmt.Fprintf(&b, "\x1b[>%du", t.kittyKeys[n-1])
	}
	return []byte(b.String())
}
