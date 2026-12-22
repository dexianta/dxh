//go:build darwin

package backend

import "golang.org/x/sys/unix"

// peerUIDFromFD returns the user id of the process on the other end of a Unix socket.
func peerUIDFromFD(fd int) (int, error) {
	cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil {
		return 0, err
	}
	return int(cred.Uid), nil
}

// peerCredsKnown: this OS says who is on the other end of a Unix socket, so a connection it
// can't say that for is refused rather than let in.
const peerCredsKnown = true
