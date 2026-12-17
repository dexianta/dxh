//go:build unix

package manager

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// prepareGitCmd runs git in its own session, without a controlling terminal, so nothing
// it starts (ssh, a credential helper) can prompt on the TUI's terminal. Cancelling its
// context sends SIGTERM to the whole process group, letting git remove its lock files and
// half-written objects, instead of SIGKILL to git alone; WaitDelay bounds the wait after.
func prepareGitCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = gitWaitDelay
}
