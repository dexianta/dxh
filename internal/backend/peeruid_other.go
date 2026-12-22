//go:build !darwin && !linux

package backend

import "errors"

func peerUIDFromFD(int) (int, error) { return 0, errors.New("peer credentials unsupported") }
