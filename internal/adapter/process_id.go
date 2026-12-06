package adapter

import "os/exec"

// ProcessIdentifier is implemented by adapters backed by a local subprocess. The bridge
// uses it to attribute requests from that subprocess's descendants (e.g. a `dxh send`
// run by the agent's shell tool) to the owning task.
type ProcessIdentifier interface {
	// ProcessID returns the subprocess PID, or 0 when it is not running.
	ProcessID() int
}

func cmdPID(cmd *exec.Cmd) int {
	if cmd == nil || cmd.Process == nil {
		return 0
	}
	return cmd.Process.Pid
}

func (a *AgyAdapter) ProcessID() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cmdPID(a.cmd)
}

func (c *ClaudeAdapter) ProcessID() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cmdPID(c.cmd)
}

func (c *CodexAdapter) ProcessID() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cmdPID(c.cmd)
}
