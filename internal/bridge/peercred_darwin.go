//go:build darwin

package bridge

import "golang.org/x/sys/unix"

// peerPIDFromFD returns the PID of the process on the other end of a unix socket.
func peerPIDFromFD(fd int) (int, error) {
	return unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
}

// parentPID returns pid's parent PID.
func parentPID(pid int) (int, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0, err
	}
	if kp.Proc.P_pid != int32(pid) {
		return 0, errNoSuchProcess
	}
	return int(kp.Eproc.Ppid), nil
}
