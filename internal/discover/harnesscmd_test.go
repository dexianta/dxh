//go:build unix

package discover

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// fakeLauncher writes a stand-in for an npm-installed harness CLI: a launcher that starts the
// "real" program as a child which never answers and keeps the launcher's stdout open. It
// returns the script's path and where the child writes its PID.
func fakeLauncher(t *testing.T, name string) (bin, pidFile string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, name)
	pidFile = filepath.Join(dir, "child.pid")
	script := "#!/bin/sh\n[ \"$1\" = warm ] && exit 0\nsleep 30 &\necho $! > " + pidFile + "\nwait\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// Run it once first: macOS checks a new executable on its first launch, which can take
	// longer than the deadlines under test (about 0.5 s on some Macs), so the launcher would
	// never start and never write its child's PID.
	if err := exec.Command(bin, "warm").Run(); err != nil {
		t.Fatal(err)
	}
	return bin, pidFile
}

// requireChildGone fails unless the launcher's child process has been killed.
func requireChildGone(t *testing.T, pidFile string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		b, err := os.ReadFile(pidFile)
		if err == nil {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			if pid > 0 && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the launcher's child is still running (pid file %q: %v)", b, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A JSON-RPC call gives up at its deadline even when the CLI is a launcher whose child keeps
// our pipe open (on the old code the read blocked until the child exited: here 30 s), and
// the child is killed with it.
func TestRPCOneShotEndsWhenALaunchersChildHoldsThePipe(t *testing.T) {
	bin, pidFile := fakeLauncher(t, "codex")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := rpcOneShot(ctx, bin, []string{"app-server", "--listen", "stdio://"},
		[]any{map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"}}, 1)
	if err == nil {
		t.Fatalf("expected an error from a server that never answers")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("rpcOneShot took %v past a 300ms deadline", took)
	}
	requireChildGone(t, pidFile)
}

// The Catalog's codex scan reports back (with an error) instead of hanging, so "Scanning"
// can finish.
func TestCodexScanFinishesWhenTheCLINeverAnswers(t *testing.T) {
	bin, pidFile := fakeLauncher(t, "codex")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := One(ctx, core.HarnessCodex, Options{CodexBinary: bin})
		done <- err
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatalf("the codex scan is still running long after its deadline")
	}
	requireChildGone(t, pidFile)
}

// Plain CLI calls (agy models, agy usage) end at their deadline too, child and all.
func TestHarnessCmdOutputEndsAtItsDeadline(t *testing.T) {
	bin, pidFile := fakeLauncher(t, "agy")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := harnessCmd(ctx, bin, "models").Output(); err == nil {
		t.Fatalf("expected an error when the CLI is killed at its deadline")
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("Output took %v past a 300ms deadline", took)
	}
	requireChildGone(t, pidFile)
}
