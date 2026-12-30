//go:build !unix

package tui

import "os"

// QueryTerminalCellSize returns (0, 0) on platforms without TIOCGWINSZ.
func QueryTerminalCellSize(_ *os.File) (cellW, cellH int) { return 0, 0 }

// QueryTerminalCellAspect returns the default terminal cell height/width pixel aspect ratio
// on platforms without TIOCGWINSZ.
func QueryTerminalCellAspect(_ *os.File) float64 { return 2.05 }
