//go:build unix

package peer

import (
	"os/exec"
	"syscall"
)

// detachFromTerminal starts cmd in its own session, without a controlling terminal, so
// nothing it runs (ssh, a credential helper) can prompt on the dxh TUI's terminal.
func detachFromTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
