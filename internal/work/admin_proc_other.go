//go:build !unix

package work

import "os/exec"

func setAdminSetupProcGroup(_ *exec.Cmd) {}

func killAdminSetupProcGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
