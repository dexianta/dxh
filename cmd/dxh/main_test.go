package main

import (
	"fmt"
	"os"
	"testing"

	"github.com/dexianta/dxh/internal/core"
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
	// The test binary isn't dxh: never run it as one to ask its version.
	serverBinaryVersion = func(string) (string, error) { return core.Version, nil }
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
