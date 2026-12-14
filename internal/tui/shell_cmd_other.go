//go:build windows

package tui

import "os/exec"

func configureShellCmdProcessGroup(_ *exec.Cmd) {}
