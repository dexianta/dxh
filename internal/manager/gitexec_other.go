//go:build !unix

package manager

import "os/exec"

func prepareGitCmd(cmd *exec.Cmd) {
	cmd.WaitDelay = gitWaitDelay
}
