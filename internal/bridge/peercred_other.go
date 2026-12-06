//go:build !darwin && !linux

package bridge

import "errors"

func peerPIDFromFD(int) (int, error) { return 0, errors.New("peer credentials unsupported") }
func parentPID(int) (int, error)     { return 0, errors.New("process tree unsupported") }
