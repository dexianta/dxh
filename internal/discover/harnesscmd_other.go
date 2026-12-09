//go:build !unix

package discover

import (
	"os/exec"
	"syscall"
)

func ownProcessGroup(*exec.Cmd) {}

func signalProcessGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Signal(sig)
}
