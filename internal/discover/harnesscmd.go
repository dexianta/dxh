package discover

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// harnessCmd builds a command that runs a harness CLI (codex, agy, claude) and really ends
// when ctx does. exec.CommandContext kills only the process it started, but harness CLIs
// installed through npm are a Node launcher that runs the real binary as a child: the child
// survives, keeps our pipes open, and every read from it blocks past any deadline. That left
// the Catalog "Scanning" codex forever and the model safety net waiting on codex's model
// list. So the command gets a process group of its own, the whole group is killed when ctx
// ends, and Wait gives up on pipes a moment later.
func harnessCmd(ctx context.Context, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	ownProcessGroup(cmd)
	cmd.Cancel = func() error { return killProcessGroup(cmd) }
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// killProcessGroup kills cmd and everything it started.
func killProcessGroup(cmd *exec.Cmd) error {
	return signalProcessGroup(cmd, syscall.SIGKILL)
}
