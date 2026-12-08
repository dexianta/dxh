//go:build !unix

package tui

func initialTerminalSize() (int, int) {
	return 100, 30
}
