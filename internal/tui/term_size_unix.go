//go:build unix

package tui

import (
	"os"

	"golang.org/x/sys/unix"
)

// initialTerminalSize queries stdout's real TTY dimensions so the first frame
// renders at the terminal's actual size instead of snapping from a 100×30 guess
// when Bubble Tea's initial WindowSizeMsg arrives. Falls back to 100×30 when
// stdout is not a TTY (e.g. tests or pipes).
func initialTerminalSize() (int, int) {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err == nil && ws.Col > 0 && ws.Row > 0 {
		return int(ws.Col), int(ws.Row)
	}
	return 100, 30
}
