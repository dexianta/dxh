//go:build !unix

package peer

import "os/exec"

func detachFromTerminal(*exec.Cmd) {}
