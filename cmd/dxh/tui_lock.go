package main

import (
	"errors"
	"os"
	"syscall"
)

// acquireTUILock takes a non-blocking exclusive flock on dbPath+".lock". It reports
// held=false when another dxh TUI already holds it (two TUIs on one database keep
// separate in-memory session state and overwrite each other's rows). The lock is
// advisory and only used to warn; release is always safe to call.
func acquireTUILock(dbPath string) (release func(), held bool) {
	rel, sole, _ := acquireExclusiveTUILock(dbPath)
	return rel, sole
}

// acquireExclusiveTUILock distinguishes advisory sole-instance warning (sole) from
// confirmed kernel LOCK_EX ownership (confirmed). Only a process with confirmed=true
// may start the peer HTTP listener.
func acquireExclusiveTUILock(dbPath string) (release func(), sole bool, confirmed bool) {
	f, err := os.OpenFile(dbPath+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return func() {}, true, false // cannot tell; don't warn, but don't confirm ownership
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return func() {}, false, false
		}
		return func() {}, true, false
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true, true
}
