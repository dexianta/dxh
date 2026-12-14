//go:build !windows

package tui

import (
	"os/exec"
	"syscall"
)

// configureShellCmdProcessGroup places !cmd in its own process group so Esc or timeout
// terminates the entire child process tree rather than leaving orphaned subprocesses.
func configureShellCmdProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
