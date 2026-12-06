package bridge

import (
	"context"
	"errors"
	"net"
)

var errNoSuchProcess = errors.New("no such process")

type peerPIDKey struct{}

// connPeerPID returns the PID of the process that opened c, or 0 if unknown.
func connPeerPID(c net.Conn) int {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0
	}
	pid := 0
	_ = raw.Control(func(fd uintptr) {
		if p, err := peerPIDFromFD(int(fd)); err == nil && p > 0 {
			pid = p
		}
	})
	return pid
}

// withPeerPID is an http.Server ConnContext hook recording the connecting process.
func withPeerPID(ctx context.Context, c net.Conn) context.Context {
	if pid := connPeerPID(c); pid > 0 {
		return context.WithValue(ctx, peerPIDKey{}, pid)
	}
	return ctx
}

func peerPIDFromContext(ctx context.Context) int {
	pid, _ := ctx.Value(peerPIDKey{}).(int)
	return pid
}

// maxAncestry bounds the parent walk (process trees are rarely deeper than ~10).
const maxAncestry = 64

// processChain returns pid followed by its ancestors, nearest first, stopping at init.
func processChain(pid int, parentOf func(int) (int, error)) []int {
	var chain []int
	seen := make(map[int]bool)
	for i := 0; pid > 1 && i < maxAncestry && !seen[pid]; i++ {
		seen[pid] = true
		chain = append(chain, pid)
		ppid, err := parentOf(pid)
		if err != nil {
			break
		}
		pid = ppid
	}
	return chain
}
