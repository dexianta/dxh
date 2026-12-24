//go:build unix && !(darwin || freebsd || netbsd || openbsd || dragonfly || linux)

package tui

import "golang.org/x/sys/unix"

const ioctlGetTermios = unix.TCGETS
