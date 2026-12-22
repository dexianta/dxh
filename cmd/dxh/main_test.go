package main

import (
	"fmt"
	"os"
	"testing"
)

// TestMain gives the package's tests a home of their own, so nothing here reaches the real
// ~/.dxh: its database, its server socket, or a server it would start.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "dxh-cmd-test-home")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.Setenv("HOME", home)
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
