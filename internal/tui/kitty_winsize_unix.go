//go:build unix

package tui

import (
	"os"

	"golang.org/x/sys/unix"
)

// QueryTerminalCellSize returns the terminal cell pixel dimensions (width, height)
// via TIOCGWINSZ (e.g. 18, 34 on Retina iTerm2), or (0, 0) when unavailable.
func QueryTerminalCellSize(f *os.File) (cellW, cellH int) {
	if f == nil {
		return 0, 0
	}
	ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws == nil || ws.Col == 0 || ws.Row == 0 || ws.Xpixel == 0 || ws.Ypixel == 0 {
		return 0, 0
	}
	cw := int(ws.Xpixel) / int(ws.Col)
	ch := int(ws.Ypixel) / int(ws.Row)
	if cw < 4 || ch < 8 || cw > 128 || ch > 256 {
		return 0, 0
	}
	return cw, ch
}

// QueryTerminalCellAspect returns the terminal cell height/width pixel aspect ratio
// using TIOCGWINSZ, falling back to 2.05 when pixel geometry is unavailable.
func QueryTerminalCellAspect(f *os.File) float64 {
	const fallback = 2.05
	cw, ch := QueryTerminalCellSize(f)
	if cw == 0 || ch == 0 {
		return fallback
	}
	aspect := float64(ch) / float64(cw)
	if aspect < 1.2 || aspect > 3.2 {
		return fallback
	}
	return aspect
}
