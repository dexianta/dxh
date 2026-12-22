//go:build !darwin && !linux

package backend

import "errors"

func peerUIDFromFD(int) (int, error) { return 0, errors.New("peer credentials unsupported") }

// peerCredsKnown: this OS says who is on the other end of a Unix socket, so a connection it
// can't say that for is refused rather than let in.
const peerCredsKnown = false
