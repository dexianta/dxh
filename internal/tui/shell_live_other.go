//go:build !unix

package tui

import (
	"errors"

	tea "github.com/charmbracelet/bubbletea"
)

// liveShell needs a Unix pseudo-terminal; elsewhere !cmd reports that it can't run.
type liveShell struct {
	term   *shellTerm
	notify chan struct{}
	done   chan struct{}
}

func startLiveShell(_, _ string, _, _ int) (*liveShell, error) {
	return nil, errors.New("!commands need a Unix terminal")
}

func (ls *liveShell) send([]byte) bool                 { return false }
func (ls *liveShell) stop()                            {}
func (ls *liveShell) hangup()                          {}
func (ls *liveShell) lineBuffered() bool               { return false }
func (ls *liveShell) resize(int, int)                  {}
func (ls *liveShell) finished() (shellRunResult, bool) { return shellRunResult{}, true }

func startSessionTerm(string, int, int) (*liveShell, error) {
	return nil, errors.New("/term needs a Unix terminal")
}

func newTermAttach(*liveShell) tea.ExecCommand { return nil }
