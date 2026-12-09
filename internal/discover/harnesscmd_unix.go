//go:build unix

package discover

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup runs cmd in a process group of its own, so killProcessGroup can end it
// together with anything it started.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// signalProcessGroup sends sig to cmd's whole process group (falling back to cmd alone).
func signalProcessGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, sig); err == nil {
		return nil
	}
	return cmd.Process.Signal(sig)
}
